package claude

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
	"github.com/AMohamed0/relay/internal/events"
	"github.com/AMohamed0/relay/internal/screen"
)

func TestARestartKeepsWhatThePersonChoseInTheSession(t *testing.T) {
	dir := t.TempDir()
	settings := filepath.Join(dir, "settings.json")
	made, err := ChatSettings("/tmp/relay")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(settings, made, 0o600); err != nil {
		t.Fatal(err)
	}
	c := &Chat{Home: dir, Launch: Launch{Executable: "/bin/claude", Settings: settings, Mode: "manual", Resume: "old", Fork: true}, mode: "acceptEdits"}
	c.kept = chat.Settings{Model: "claude-opus-5-6", Effort: "high"}
	c.allowed(json.RawMessage(`{"type":"addRules","behavior":"allow","destination":"session","rules":[{"toolName":"Bash","ruleContent":"go test *"},{"toolName":"WebSearch"}]}`))
	c.allowed(json.RawMessage(`{"type":"addRules","behavior":"allow","destination":"localSettings","rules":[{"toolName":"Edit"}]}`))
	c.allowed(json.RawMessage(`{"type":"addDirectories","destination":"session","directories":["/srv/notes"]}`))

	l := c.again("mine")
	if l.Mode != "acceptEdits" || l.Model != "claude-opus-5-6" || l.Effort != "high" || l.Fork || l.Resume != "" || l.SessionID != "mine" || !slices.Equal(l.AddDirs, []string{"/srv/notes"}) {
		t.Errorf("again = %+v", l)
	}
	var said struct {
		Permissions struct {
			Allow       []string
			DefaultMode string
		}
		ShowThinkingSummaries bool
	}
	if err := json.Unmarshal([]byte(l.Inline), &said); err != nil {
		t.Fatal(err)
	}
	if want := []string{"Bash('/tmp/relay' task *)", "mcp__relay__*", "Bash(go test *)", "WebSearch"}; !slices.Equal(said.Permissions.Allow, want) || said.Permissions.DefaultMode != "" || !said.ShowThinkingSummaries {
		t.Errorf("settings = %+v", said)
	}
	// Once the conversation has a file it is carried on.
	folder := filepath.Join(dir, ".claude", "projects", "-srv")
	if err := os.MkdirAll(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folder, "mine.jsonl"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if l := c.again("mine"); l.Resume != "mine" || l.SessionID != "" {
		t.Errorf("again = %+v", l)
	}
}

func TestACommandClaudeCodeAddsRunsInItsOwnProgram(t *testing.T) {
	c := &Chat{commands: []chat.SlashCommand{{Name: "rename"}, {Name: "permissions"}}, skills: []string{"/tidy"}}
	if c.staged("permissions", "") {
		t.Error("a session with nobody to answer ran a hidden program")
	}
	c.beside = &backstage.Stage{Ours: c.serves, Outside: outside, Menu: chat.Menu{Commands: []chat.SlashCommand{{Name: "brand-new"}, {Name: "rename"}, {Name: "resume"}}}}
	for name, want := range map[string]bool{"brand-new": true, "rename": false, "resume": false, "never-heard-of": false} {
		if got := c.beside.Has(name); got != want {
			t.Errorf("Has(%s) = %v", name, got)
		}
	}
	for name, want := range map[string]bool{"brand-new": true, "tidy": false, "server:prompt": false} {
		if got := c.lasts(name); got != want {
			t.Errorf("lasts(%s) = %v", name, got)
		}
	}
}

// live is a session on the installed Claude Code, with its hidden programs.
type live struct {
	*testing.T
	chat         *Chat
	host         *chat.Host
	stop         context.CancelFunc
	gone         chan error
	conversation string
}

// installed opens a session on the installed Claude Code in the folder
// RELAY_PROOF_CLAUDE_DIR names, and deletes its conversation afterwards.
func installed(t *testing.T, launch Launch) *live {
	t.Helper()
	dir := os.Getenv("RELAY_PROOF_CLAUDE_DIR")
	if dir == "" {
		t.Skip("set RELAY_PROOF_CLAUDE_DIR to a trusted folder to run the installed Claude Code")
	}
	path, err := exec.LookPath("claude")
	if err != nil {
		t.Skip("Claude Code is not installed")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	made, err := ChatSettings("/tmp/relay")
	if err != nil {
		t.Fatal(err)
	}
	// The folder's own settings may allow what the test has to be asked about.
	var asks map[string]any
	if err := json.Unmarshal(made, &asks); err != nil {
		t.Fatal(err)
	}
	asks["permissions"].(map[string]any)["ask"] = []string{"Bash(echo once*)"}
	if made, err = json.Marshal(asks); err != nil {
		t.Fatal(err)
	}
	launch.Executable, launch.Settings, launch.NoServers = path, filepath.Join(t.TempDir(), "settings.json"), true
	if err := os.WriteFile(launch.Settings, made, 0o600); err != nil {
		t.Fatal(err)
	}
	l := &live{T: t, chat: &Chat{Dir: dir, Home: home, Launch: launch, Terminal: true}, gone: make(chan error, 1)}
	began := make(chan string, 1)
	l.host = &chat.Host{Driver: l.chat, Record: func(e events.Event) {
		if e.Kind == events.SessionStarted {
			began <- e.Session
		}
	}}
	ctx, stop := context.WithCancel(context.Background())
	l.stop = stop
	go func() { l.gone <- l.chat.Run(ctx, l.host) }()
	t.Cleanup(func() {
		stop()
		select {
		case <-l.gone:
		case <-time.After(15 * time.Second):
			t.Error("the session did not end")
		}
		if file := l.chat.transcript(l.conversation); file != "" {
			_ = os.Remove(file)
			_ = os.RemoveAll(strings.TrimSuffix(file, ".jsonl"))
		}
	})
	l.conversation = <-began
	l.until("Claude Code opening", func(s chat.Snapshot) bool { return s.State.Status == chat.StatusIdle && len(s.Commands) > 0 })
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

func (l *live) slash(name, args string) {
	l.Helper()
	l.do(chat.Command{Op: chat.OpSlash, Name: name, Text: args})
}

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

func (l *live) shut() {
	l.Helper()
	l.press(chat.Press{Kind: chat.PressClose})
	l.until("no screen", closed)
}

// started returns the one program this test started whose command line has
// these words. No other program is ever looked for.
func (l *live) started(words string) int {
	l.Helper()
	for range 300 {
		out, _ := exec.Command("pgrep", "-P", strconv.Itoa(os.Getpid()), "-f", "--", words).Output()
		if pid, err := strconv.Atoi(strings.TrimSpace(string(out))); err == nil {
			return pid
		}
		time.Sleep(20 * time.Millisecond)
	}
	l.Fatalf("%q is not running once", words)
	return 0
}

func told(s chat.Snapshot) string {
	var all []string
	for _, item := range s.Items {
		all = append(all, item.Kind+": "+item.Text)
	}
	return strings.Join(all, "\n")
}

func closed(s chat.Snapshot) bool { return s.Panel == nil }

func rests(s chat.Snapshot) bool {
	return s.State.Status == chat.StatusDone || s.State.Status == chat.StatusIdle
}

func offers(name string) func(chat.Snapshot) bool {
	return func(s chat.Snapshot) bool {
		return slices.ContainsFunc(s.Commands, func(one chat.SlashCommand) bool { return one.Name == name })
	}
}

func pageOf(title string) func(*screen.Page) bool {
	return func(p *screen.Page) bool { return p.Title == title }
}

// No prompt is sent, and no setting is changed.
func TestCommandsRunInTheInstalledClaudeCode(t *testing.T) {
	t.Parallel()
	l := installed(t, Launch{Mode: "manual", Model: "haiku"})
	now := l.until("Claude Code's own menu", offers("theme"))
	for name, want := range map[string]bool{"workflows": true, "permissions": true, "rename": true, "resume": false, "exit": false} {
		if offers(name)(now) != want {
			t.Errorf("/%s on offer = %v", name, !want)
		}
	}

	l.slash("theme", "")
	page := l.open("the themes", pageOf("Theme"))
	if !page.Numbers || !slices.ContainsFunc(page.Options, func(c screen.Choice) bool { return c.Current }) {
		t.Errorf("page = %+v", page)
	}
	l.shut()
	l.slash("permissions", "")
	l.open("the permissions", func(p *screen.Page) bool { return p.Title == "Permissions" && len(p.Options) > 0 })
	l.press(chat.Press{Kind: chat.PressTab, Name: "Deny"})
	l.open("another tab", func(p *screen.Page) bool {
		return slices.ContainsFunc(p.Tabs, func(t screen.Tab) bool { return t.On && t.Label == "Deny" }) && len(p.Options) > 0
	})
	l.press(chat.Press{Kind: chat.PressPick, Name: "Add a new rule…"})
	l.open("the field", func(p *screen.Page) bool { return p.Input != nil && p.Input.Label == "Rule" })
	l.press(chat.Press{Kind: chat.PressWrite, Text: "Bash(never)"})
	l.open("what was written", func(p *screen.Page) bool { return p.Input != nil && p.Input.Value == "Bash(never)" })
	l.shut()
	l.slash("config", "")
	l.open("the settings", func(p *screen.Page) bool { return p.Title == "Settings" && len(p.Options) > 20 })
	l.press(chat.Press{Kind: chat.PressPick, Name: "Language"})
	l.open("a setting", pageOf("Language"))
	l.shut()
	l.slash("skills", "")
	all := l.open("the skills", func(p *screen.Page) bool { return p.Title == "Skills" && len(p.Options) > 0 })
	l.press(chat.Press{Kind: chat.PressKey, Name: "/"})
	l.open("the search field", func(p *screen.Page) bool { return p.Search != "" })
	l.press(chat.Press{Kind: chat.PressWrite, Text: "commit"})
	l.open("fewer skills", func(p *screen.Page) bool { return p.Query == "commit" && len(p.Options) < len(all.Options) })
	l.shut()

	// One about the conversation takes it over, though nothing was said yet.
	l.slash("workflows", "")
	l.open("the workflows", pageOf("Dynamic workflows"))
	l.shut()
	l.slash("rename", "a test of Relay")
	l.until("the new name", func(s chat.Snapshot) bool { return strings.Contains(told(s), "a test of Relay") && rests(s) })
	t.Logf("the conversation:\n%s", told(l.host.Snapshot()))
}

// A turn asks once, in Relay alone, whatever the hidden programs do, and a
// command that takes the conversation over gives it back whole. It sends a
// few short prompts.
func TestTurnsAndTheHiddenProgramsOfTheInstalledClaudeCode(t *testing.T) {
	t.Parallel()
	launch := Launch{Mode: "manual", Model: "haiku"}
	l := installed(t, launch)
	l.until("Claude Code's own menu", offers("theme"))
	mark := filepath.Join(l.chat.Dir, "asked.txt")
	_ = os.Remove(mark)
	defer func() { _ = os.Remove(mark) }()
	asks := func(s chat.Snapshot) (all []chat.Item) {
		for _, item := range s.Items {
			if item.Ask != nil {
				all = append(all, item)
			}
		}
		return all
	}
	l.do(chat.Command{Op: chat.OpSend, Text: "The word to keep in mind is plum. Now run exactly this shell command once with your Bash tool and nothing else: echo once >> asked.txt"})
	now := l.until("the approval", func(s chat.Snapshot) bool { return s.State.Status == chat.StatusBlocked && len(asks(s)) == 1 })
	// A screen can be looked at while Claude Code waits.
	l.slash("theme", "")
	l.open("the themes", pageOf("Theme"))
	l.press(chat.Press{Kind: chat.PressKey, Name: "esc"})
	l.until("no screen", closed)
	if now := l.host.Snapshot(); len(asks(now)) != 1 || asks(now)[0].Ask.Answer != "" {
		t.Fatalf("a look at a screen answered or doubled the approval: %+v", asks(now))
	}
	l.do(chat.Command{Op: chat.OpAnswer, Ask: asks(now)[0].ID, Option: asks(now)[0].Ask.Options[0].ID})
	now = l.until("the end of the turn", rests)
	if wrote, _ := os.ReadFile(mark); string(wrote) != "once\n" || len(asks(now)) != 1 {
		t.Errorf("the command wrote %q after %d approvals", wrote, len(asks(now)))
	}

	// A command about the conversation waits for the reply, which is stopped.
	// What is sent while it is open is answered afterwards.
	l.do(chat.Command{Op: chat.OpSend, Text: "Count from 1 to 400 in words, one per line."})
	l.until("the counting", func(s chat.Snapshot) bool { return s.State.Status == chat.StatusWorking })
	l.slash("workflows", "")
	l.until("the wait", func(s chat.Snapshot) bool { return s.Panel != nil && s.Panel.Note != "" })
	time.Sleep(time.Second)
	if s := l.host.Snapshot(); s.Panel == nil || s.Panel.Note == "" {
		t.Error("the command did not wait for the reply")
	}
	l.do(chat.Command{Op: chat.OpInterrupt})
	l.open("the workflows", pageOf("Dynamic workflows"))
	l.do(chat.Command{Op: chat.OpSend, Text: "Which word did I ask you to keep in mind? Answer with that word alone."})
	l.shut()
	l.until("the answer", func(s chat.Snapshot) bool {
		last := s.Items[len(s.Items)-1]
		return rests(s) && last.Kind == chat.KindText && strings.Contains(strings.ToLower(last.Text), "plum")
	})

	// What a command has Claude Code do is part of the conversation.
	l.slash("subtask", "Reply with the one word cherry and do nothing else.")
	l.until("what came of it", func(s chat.Snapshot) bool {
		return s.Panel == nil && strings.Contains(strings.ToLower(told(s)), "cherry") && rests(s)
	})

	// A hidden program that is killed is told of, and the session goes on.
	l.slash("theme", "")
	l.open("the themes", pageOf("Theme"))
	if err := syscall.Kill(l.started("--ax-screen-reader"), syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	l.until("the warning", func(s chat.Snapshot) bool {
		return s.Panel == nil && strings.Contains(told(s), "closed while /theme was open")
	})
	l.slash("workflows", "")
	l.open("the workflows", pageOf("Dynamic workflows"))
	if err := syscall.Kill(l.started("--ax-screen-reader"), syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	l.until("the warning", func(s chat.Snapshot) bool {
		return s.Panel == nil && strings.Contains(told(s), "closed while /workflows was open") && rests(s)
	})
	l.do(chat.Command{Op: chat.OpSend, Text: "Reply with the one word done."})
	l.until("the reply", func(s chat.Snapshot) bool {
		return strings.HasSuffix(strings.ToLower(strings.Trim(told(s), ". \n")), "done") && rests(s)
	})
	// Claude Code itself is killed, and the conversation is carried on.
	if err := syscall.Kill(l.started("--print"), syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-l.gone:
		l.gone <- err
	case <-time.After(10 * time.Second):
		t.Fatal("the session went on without Claude Code")
	}
	launch.Resume = l.conversation
	again := installed(t, launch)
	again.do(chat.Command{Op: chat.OpSend, Text: "Once more, which word did I ask you to keep in mind? Answer with that word alone."})
	again.until("the answer", func(s chat.Snapshot) bool {
		last := s.Items[len(s.Items)-1]
		return rests(s) && last.Kind == chat.KindText && strings.Contains(strings.ToLower(last.Text), "plum")
	})
	t.Logf("the conversation:\n%s", told(again.host.Snapshot()))
}
