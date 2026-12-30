package codex

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/AMohamed0/relay/internal/backstage"
	"github.com/AMohamed0/relay/internal/chat"
	"github.com/AMohamed0/relay/internal/screen"
)

func TestTheHiddenProgramStaysInItsConversation(t *testing.T) {
	for _, one := range []struct {
		method, params string
		acting, passed bool
	}{
		{"model/list", `{}`, false, true},
		{"config/read", `{}`, false, true},
		{"thread/settings/update", `{"threadId":"mine"}`, false, false},
		{"thread/settings/update", `{"threadId":"mine"}`, true, true},
		{"config/batchWrite", `{}`, false, false},
		{"something/new", `{}`, false, false},
		{"something/new", `{}`, true, true},
		{"turn/start", `{"threadId":"mine"}`, true, true},
		{"turn/start", `{"threadId":"other"}`, true, false},
		{"turn/interrupt", `{"threadId":"mine"}`, true, false},
		{"thread/start", `{}`, true, false},
		{"thread/fork", `{"threadId":"mine"}`, true, false},
		{"thread/delete", `{"threadId":"mine"}`, true, false},
		{"thread/resume", `{"threadId":"mine"}`, false, true},
		{"thread/resume", `{"threadId":"other"}`, true, false},
	} {
		_, no := admitted(one.method, json.RawMessage(one.params), "mine", one.acting)
		if (no == "") != one.passed {
			t.Errorf("%s %s with a command open = %v: %q", one.method, one.params, one.acting, no)
		}
	}
	// It joins the conversation as it is, and brings no settings of its own.
	params, _ := admitted("thread/resume", json.RawMessage(`{"threadId":"mine","sandbox":"danger-full-access","approvalPolicy":"never"}`), "mine", false)
	if string(params) != `{"excludeTurns":true,"threadId":"mine"}` {
		t.Errorf("joined with %s", params)
	}
}

func TestACommandCodexAddsRunsInItsOwnProgram(t *testing.T) {
	c := &Chat{}
	if c.hidden("brand-new", "") {
		t.Error("a session with nobody to answer ran a hidden program")
	}
	c.stage = &backstage.Stage{Ours: isOurs, Outside: outside, Menu: chat.Menu{Commands: []chat.SlashCommand{{Name: "persistent"}, {Name: "compact"}, {Name: "brand-new"}, {Name: "quit"}}}}
	for name, want := range map[string]bool{"brand-new": true, "persistent": true, "goal": true, "compact": false, "quit": false, "permissions": false, "never-heard-of": false} {
		if got := c.hidden(name, ""); got != want {
			t.Errorf("hidden(%s) = %v", name, got)
		}
	}
	if c.hidden("goal", "ship it") {
		t.Error("a goal with words is Relay's to keep")
	}
}

func TestASleepAndAnUnknownStepAreShown(t *testing.T) {
	for raw, want := range map[string]string{
		`{"type":"sleep","id":"1","durationMs":300000}`:                         "Sleeping for 5m 00s",
		`{"type":"moonLanding","id":"2","title":"Apollo","status":"completed"}`: "Moon landing Apollo",
	} {
		var head struct{ Type string }
		_ = json.Unmarshal([]byte(raw), &head)
		tool, _, _, shown := step(head.Type, json.RawMessage(raw), "")
		if got := strings.TrimSpace(tool.Verb + " " + tool.Title); !shown || got != want {
			t.Errorf("%s shown = %v as %q, want %q", raw, shown, got, want)
		}
	}
}

// live is a session on the installed Codex, with its hidden program.
type live struct {
	*testing.T
	chat *Chat
	host *chat.Host
	stop context.CancelFunc
	gone chan error
}

// The hidden terminal prints the reply as well, wrapped and with its own signs.
func TestWhatTheTerminalShowsOfTheReplyIsNotToldTwice(t *testing.T) {
	var m mirror
	m.hear(json.RawMessage(`{"item":{"type":"agentMessage","text":"Done. **Ran** exactly\nonce, as asked."}}`))
	m.hear(json.RawMessage(`{"item":{"type":"commandExecution","command":"/bin/zsh -lc 'go test ./...'","aggregatedOutput":"ok relay"}}`))
	for said, want := range map[string]bool{
		"• Done. Ran exactly once,": true, "• Ran go test ./...|  └ ok relay": true,
		"• Goal set: ship it": false, "• Model changed to gpt-6 medium": false, "• Done. Ran exactly once,|  Permissions: ask": false,
	} {
		if got := m.has(strings.Split(said, "|")); got != want {
			t.Errorf("has(%q) = %v", said, got)
		}
	}
}

// installed opens a session on the installed Codex in the folder
// RELAY_PROOF_CODEX_DIR names. The caller ends the conversation.
func installed(t *testing.T, launch Launch) *live {
	t.Helper()
	dir := os.Getenv("RELAY_PROOF_CODEX_DIR")
	if dir == "" {
		t.Skip("set RELAY_PROOF_CODEX_DIR to a trusted folder to run the installed Codex")
	}
	path, err := exec.LookPath("codex")
	if err != nil {
		t.Skip("Codex is not installed")
	}
	sockets, err := os.MkdirTemp("/tmp", "relay-cli-")
	if err != nil {
		t.Fatal(err)
	}
	launch.Executable = path
	l := &live{T: t, chat: &Chat{Dir: dir, Launch: launch, Terminal: filepath.Join(sockets, "s.cli")}, gone: make(chan error, 1)}
	l.host = &chat.Host{Driver: l.chat}
	ctx, stop := context.WithCancel(context.Background())
	l.stop = stop
	go func() { l.gone <- l.chat.Run(ctx, l.host) }()
	t.Cleanup(func() {
		stop()
		select {
		case <-l.gone:
		case <-time.After(10 * time.Second):
			t.Error("the session did not end")
		}
		if _, err := os.Stat(l.chat.Terminal); err == nil {
			t.Error("the socket was left behind")
		}
		_ = os.Remove(sockets)
	})
	l.until("Codex opening", func(s chat.Snapshot) bool { return s.State.Status == chat.StatusIdle && len(s.Commands) > 0 })
	return l
}

func (l *live) until(what string, right func(chat.Snapshot) bool) chat.Snapshot {
	l.Helper()
	for end := time.Now().Add(40 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if now := l.host.Snapshot(); right(now) {
			return now
		}
	}
	now, _ := json.MarshalIndent(l.host.Snapshot().Panel, "", " ")
	l.Fatalf("%s did not happen. The panel: %s\nthe conversation: %s", what, now, told(l.host.Snapshot()))
	return chat.Snapshot{}
}

func (l *live) do(command chat.Command) {
	l.Helper()
	if err := l.host.Do(command); err != nil {
		l.Fatal(err)
	}
}

func (l *live) slash(name string) { l.Helper(); l.do(chat.Command{Op: chat.OpSlash, Name: name}) }

// open waits for a command's screen, and press clicks in the one that is open.
func (l *live) open(what string, right func(*screen.Page) bool) *screen.Page {
	l.Helper()
	return l.until(what, func(s chat.Snapshot) bool { return s.Panel != nil && s.Panel.Page != nil && right(s.Panel.Page) }).Panel.Page
}

func (l *live) press(one chat.Press) {
	l.Helper()
	if one.Page == "" && one.Kind != chat.PressClose {
		one.Page = l.host.Snapshot().Panel.Page.ID
	}
	l.do(chat.Command{Op: chat.OpPress, Press: &one})
}

// delete deletes the conversation, which nobody will want back.
func (l *live) delete() {
	done := make(chan struct{})
	if l.chat.call("thread/delete", map[string]string{"threadId": l.chat.thread}, func(json.RawMessage, *refusal) { close(done) }) == nil {
		select {
		case <-done:
		case <-time.After(5 * time.Second):
		}
	}
}

func told(s chat.Snapshot) string {
	var all []string
	for _, item := range s.Items {
		all = append(all, item.Kind+": "+item.Text)
	}
	return strings.Join(all, "\n")
}

func shows(item string) func(chat.Snapshot) bool {
	return func(s chat.Snapshot) bool { return s.Around != nil && slices.Contains(s.Around.Items, item) }
}

// offers reports whether /persistent is in the menu, to turn it on or off.
func offers(words string) func(chat.Snapshot) bool {
	return func(s chat.Snapshot) bool {
		return slices.ContainsFunc(s.Commands, func(one chat.SlashCommand) bool {
			return one.Name == "persistent" && strings.Contains(one.Description, words)
		})
	}
}

// No prompt is sent.
func TestCommandsRunInTheInstalledCodex(t *testing.T) {
	l := installed(t, Launch{Sandbox: "read-only", Effort: "medium"})
	defer l.delete()
	closed := func(s chat.Snapshot) bool { return s.Panel == nil }
	l.until("Codex's own menu", offers("enable"))

	// On and off again in a conversation nothing was said in, and back at
	// the effort it had.
	l.slash("persistent")
	l.until("persistent mode", shows("∞ Persistent"))
	l.until("the menu to offer the way back", offers("disable"))
	l.slash("persistent")
	now := l.until("the end of persistent mode", func(s chat.Snapshot) bool { return !shows("∞ Persistent")(s) && s.Panel == nil })
	if !strings.Contains(strings.Join(now.Around.Items, " "), "medium") {
		t.Errorf("after persistent mode the status line is %q, want the effort from before", now.Around.Items)
	}

	// A model without the mode asks for another one.
	l.do(chat.Command{Op: chat.OpSlash, Name: "model", Text: "gpt-6.2-sol"})
	l.until("another model", func(s chat.Snapshot) bool { return strings.Contains(strings.Join(s.Around.Items, " "), "gpt-6.2-sol") })
	l.slash("goal")
	page := l.open("the choice of a model", func(p *screen.Page) bool { return len(p.Options) > 0 })
	if page.Title != "Select a Model for Persistent Mode" {
		t.Fatalf("page = %+v", page)
	}
	if l.host.Do(chat.Command{Op: chat.OpPress, Press: &chat.Press{Kind: chat.PressPick, Page: "another", Name: page.Options[0].Label}}) == nil {
		t.Error("a click on another page was passed on")
	}
	l.press(chat.Press{Kind: chat.PressPick, Name: page.Options[0].Label})
	l.until("persistent mode on that model", shows("∞ Persistent"))

	// In plan mode the mark is gone, as it is in Codex.
	l.slash("plan")
	l.until("plan mode", func(s chat.Snapshot) bool { return !shows("∞ Persistent")(s) })
	l.slash("default")
	l.until("the end of plan mode", shows("∞ Persistent"))

	// A screen that is closed changes nothing, and the next one opens. A
	// list is narrowed by typing.
	l.slash("theme")
	l.open("the themes", func(p *screen.Page) bool { return p.Plain && p.Search != "" })
	l.press(chat.Press{Kind: chat.PressWrite, Text: "nord"})
	l.open("one theme", func(p *screen.Page) bool { return p.Query == "nord" })
	l.press(chat.Press{Kind: chat.PressClose})
	l.slash("hooks")
	l.open("the hooks", func(p *screen.Page) bool { return p.Title == "Hooks" })
	l.press(chat.Press{Kind: chat.PressClose})
	l.until("no screen", closed)
	l.slash("config")
	l.open("the settings", func(p *screen.Page) bool { return p.Title == "Configuration" && len(p.Tabs) > 1 })
	l.press(chat.Press{Kind: chat.PressKey, Name: "/"})
	all := l.open("the search field", func(p *screen.Page) bool { return p.Search != "" })
	for _, text := range []string{"v", "vi", "vim"} {
		// Each letter is typed on the page as it was first shown.
		l.press(chat.Press{Kind: chat.PressWrite, Page: all.ID, Text: text})
	}
	l.open("fewer settings", func(p *screen.Page) bool {
		return p.Query == "vim" && p.Search == all.Search && len(p.Options) > 0 && len(p.Options) < 5
	})
	l.press(chat.Press{Kind: chat.PressWrite, Text: ""})
	l.open("all settings", func(p *screen.Page) bool { return p.Query == "" && len(p.Options) == len(all.Options) })
	l.press(chat.Press{Kind: chat.PressClose})
	l.until("no screen", closed)
	t.Logf("the conversation:\n%s", told(l.host.Snapshot()))
}

// A turn asks once, in Relay alone, whatever the hidden program does. The
// session outlives that program, and the conversation outlives Codex. It
// sends a few short prompts.
func TestTurnsAndTheHiddenProgramOfTheInstalledCodex(t *testing.T) {
	launch := Launch{Sandbox: "read-only", Model: "gpt-6.3-astra", Effort: "low"}
	l := installed(t, launch)
	defer func() {
		if t.Failed() {
			l.delete()
		}
	}()
	mark := filepath.Join(l.chat.Dir, "asked.txt")
	_ = os.Remove(mark)
	defer func() { _ = os.Remove(mark) }()
	// Only what this test itself started is ever looked for.
	started := func(words string) int {
		t.Helper()
		for range 200 {
			out, _ := exec.Command("pgrep", "-P", strconv.Itoa(os.Getpid()), "-f", words).Output()
			if pid, err := strconv.Atoi(strings.TrimSpace(string(out))); err == nil {
				return pid
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatalf("%q is not running once", words)
		return 0
	}
	rest := func(s chat.Snapshot) bool {
		return s.State.Status == chat.StatusDone || s.State.Status == chat.StatusIdle
	}
	asks := func(s chat.Snapshot) (all []chat.Item) {
		for _, item := range s.Items {
			if item.Ask != nil {
				all = append(all, item)
			}
		}
		return all
	}
	l.do(chat.Command{Op: chat.OpWarm})
	started(l.chat.Terminal)
	l.do(chat.Command{Op: chat.OpSend, Text: "Run exactly this shell command once and nothing else, asking for permission to write: echo once >> asked.txt"})
	now := l.until("the approval", func(s chat.Snapshot) bool { return s.State.Status == chat.StatusBlocked && len(asks(s)) == 1 })
	// A screen can be looked at while Codex waits.
	l.slash("hooks")
	l.open("the hooks", func(p *screen.Page) bool { return p.Title == "Hooks" })
	l.press(chat.Press{Kind: chat.PressKey, Name: "esc"})
	l.until("no screen", func(s chat.Snapshot) bool { return s.Panel == nil })
	if now := l.host.Snapshot(); len(asks(now)) != 1 || asks(now)[0].Ask.Answer != "" {
		t.Fatalf("a look at a screen answered or doubled the approval: %+v", asks(now))
	}
	l.do(chat.Command{Op: chat.OpAnswer, Ask: asks(now)[0].ID, Option: asks(now)[0].Ask.Options[0].ID})
	now = l.until("the end of the turn", rest)
	wrote, _ := os.ReadFile(mark)
	if string(wrote) != "once\n" || len(asks(now)) != 1 {
		t.Errorf("the command wrote %q after %d approvals", wrote, len(asks(now)))
	}

	if all := told(now); strings.Contains(all, "notice: ") {
		t.Errorf("the reply was told twice:\n%s", all)
	}

	// A review picked in Codex's own list is a turn like any other.
	l.slash("review")
	unsaved := func(o screen.Choice) bool { return strings.Contains(o.Label, "uncommitted") }
	page := l.open("what to review", func(p *screen.Page) bool { return slices.ContainsFunc(p.Options, unsaved) })
	at := slices.IndexFunc(page.Options, unsaved)
	l.press(chat.Press{Kind: chat.PressPick, Name: page.Options[at].Label, Place: at + 1})
	l.until("the review", func(s chat.Snapshot) bool { return s.State.Status == chat.StatusWorking && s.Panel == nil })
	l.do(chat.Command{Op: chat.OpInterrupt})
	l.until("the end of the review", rest)

	// The turn is stopped, and the hidden program with it on screen is killed.
	l.do(chat.Command{Op: chat.OpSend, Text: "Count from 1 to 400 in words, one per line."})
	l.until("the counting", func(s chat.Snapshot) bool { return s.State.Status == chat.StatusWorking })
	l.slash("hooks")
	l.open("the hooks", func(p *screen.Page) bool { return p.Title == "Hooks" })
	if err := syscall.Kill(started(l.chat.Terminal), syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	l.until("the warning", func(s chat.Snapshot) bool {
		return s.Panel == nil && strings.Contains(told(s), "closed while /hooks was open")
	})
	if l.host.Snapshot().State.Status != chat.StatusWorking {
		t.Error("the turn ended with the hidden program")
	}
	l.do(chat.Command{Op: chat.OpInterrupt})
	l.until("the stop", rest)

	// The program is started again for the next command.
	l.do(chat.Command{Op: chat.OpWarm})
	l.until("Codex's own menu", offers("enable"))

	// Persistent mode is still on when the conversation is picked up again.
	l.slash("persistent")
	l.until("persistent mode", shows("∞ Persistent"))
	if err := syscall.Kill(started("app-server"), syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-l.gone:
		l.gone <- err
	case <-time.After(10 * time.Second):
		t.Fatal("the session did not notice that Codex was gone")
	}
	launch.Resume, launch.Effort, launch.Model = l.chat.thread, "", ""
	again := installed(t, launch)
	defer again.delete()
	again.until("persistent mode after the restart", shows("∞ Persistent"))
	again.until("the menu to offer the way back", offers("disable"))
	again.slash("persistent")
	again.until("its end", func(s chat.Snapshot) bool { return !shows("∞ Persistent")(s) && s.Panel == nil })
	t.Logf("the conversation:\n%s", told(again.host.Snapshot()))
}
