package antigravity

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

	"github.com/AMohamed0/relay/internal/chat"
	"github.com/AMohamed0/relay/internal/events"
	"github.com/AMohamed0/relay/internal/screen"
)

// After a command agy tells the whole conversation again. Only what the
// window does not have is added, and the person's messages keep their places.
func TestOnlyWhatACommandLeftIsAddedToTheConversation(t *testing.T) {
	item := func(kind, text string) chat.Item { return chat.Item{Kind: kind, Text: text, Done: true} }
	user, reply := func(text string) chat.Item { return item(chat.KindUser, text) }, func(text string) chat.Item { return item(chat.KindText, text) }
	known := []userMessage{{itemID: "user:a", text: "one"}, {itemID: "user:b", after: "step-1", text: "two"}}
	for name, one := range map[string]struct {
		known []userMessage
		again []chat.Item
		shown string
		mine  int
	}{
		"nothing new":           {known, []chat.Item{user("one"), reply("1"), user("two"), reply("2")}, "notice: Renamed", 2},
		"a new exchange":        {known, []chat.Item{user("one"), reply("1"), user("two"), reply("2"), user("three"), reply("3")}, "user: three|text: 3", 3},
		"a file with a message": {known, []chat.Item{user("one"), reply("1"), user("two"), user("a file"), reply("2")}, "notice: Renamed", 2},
		"after a stopped reply": {known, []chat.Item{user("one"), reply("1"), user("two"), user("Renamed"), reply("3")}, "user: Renamed|text: 3", 3},
		"another conversation":  {known, []chat.Item{user("a summary"), reply("ok")}, "notice: Renamed", 2},
		"the first exchange":    {nil, []chat.Item{user("three"), reply("3")}, "user: three|text: 3", 1},
	} {
		t.Run(name, func(t *testing.T) {
			shown := &record{}
			c := &Chat{to: shown}
			r := &recall{Sink: shown, known: slices.Clone(one.known), said: []chat.Item{{ID: "command:1", Kind: chat.KindNotice, Text: "Renamed", Done: true}}}
			for i, item := range one.again {
				item.ID = item.Kind + ":" + strconv.Itoa(i)
				r.Put(item)
				if item.Kind == chat.KindUser {
					c.userMessages = append(c.userMessages, userMessage{itemID: item.ID, after: "told-" + strconv.Itoa(i), text: item.Text})
				}
			}
			c.recollect(r)
			if got := strings.Join(shown.shown(), "|"); got != one.shown || len(c.userMessages) != one.mine {
				t.Errorf("shown %q with %d messages of the person's", got, len(c.userMessages))
			}
			if one.known != nil && (c.userMessages[0].itemID != "user:a" || c.userMessages[1].itemID != "user:b") {
				t.Errorf("the messages are now %+v", c.userMessages)
			}
		})
	}
}

// agy's terminal goes into Auto when it is not told a mode, which would ask
// the person less than their session does.
func TestTheHiddenProgramAsksAsMuchAsTheSession(t *testing.T) {
	program := filepath.Join(t.TempDir(), "agy")
	if err := os.WriteFile(program, []byte("#!/bin/sh\necho \"$@\"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, one := range []struct{ launched, now, want string }{
		{"default", "", "--settings " + askFirst},
		{"default", "default", "--settings " + askFirst},
		{"auto", "default", "--settings " + askFirst},
		{"default", "plan", "--mode plan"},
		{"default", "auto", "--mode auto"},
		{proceeding, "default", "--dangerously-skip-permissions"},
	} {
		c := &Chat{Dir: t.TempDir(), Launch: Launch{Executable: program, Mode: one.launched}, session: "mine"}
		c.menu.mode = one.now
		term, _, err := c.openVisit()
		if err != nil {
			t.Fatal(err)
		}
		<-term.Done()
		text := term.Frame().Text()
		term.Close()
		if !strings.Contains(text, one.want) || strings.Count(text, "--mode")+strings.Count(text, "--settings")+strings.Count(text, "--dangerously") != 1 {
			t.Errorf("started in %q and now in %q: %s", one.launched, one.now, text)
		}
	}
}

// live is a session on the installed Antigravity CLI, with its hidden program.
type live struct {
	*testing.T
	chat         *Chat
	host         *chat.Host
	gone         chan error
	conversation string
}

// installed opens a session on the installed agy in the folder
// RELAY_PROOF_AGY_DIR names, and deletes its conversation afterwards.
func installed(t *testing.T, launch Launch) *live {
	t.Helper()
	dir := os.Getenv("RELAY_PROOF_AGY_DIR")
	if dir == "" {
		t.Skip("set RELAY_PROOF_AGY_DIR to a folder to run the installed Antigravity CLI")
	}
	path, err := exec.LookPath("agy")
	if err != nil {
		t.Skip("the Antigravity CLI is not installed")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	// The folder is trusted for the test alone, so that agy's terminal does
	// not ask and no setting of the person's is changed.
	trust, _ := json.Marshal(map[string]any{"trustedWorkspaces": []string{dir}, "agentMode": ""})
	launch.Executable = filepath.Join(t.TempDir(), "agy")
	script := "#!/bin/sh\nfor one do\nshift\n[ \"$one\" = '" + askFirst + "' ] && one='" + string(trust) + "'\nset -- \"$@\" \"$one\"\ndone\nexec '" + path + "' \"$@\"\n"
	if err := os.WriteFile(launch.Executable, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	carriedOn := launch.Conversation != ""
	l := &live{T: t, chat: &Chat{Dir: dir, Home: home, Launch: launch, Terminal: true}, gone: make(chan error, 1)}
	began := make(chan string, 4)
	l.host = &chat.Host{Driver: l.chat, Record: func(e events.Event) {
		if e.Kind == events.SessionStarted {
			began <- e.Session
		}
	}}
	ctx, stop := context.WithCancel(context.Background())
	go func() { l.gone <- l.chat.Run(ctx, l.host) }()
	t.Cleanup(func() {
		stop()
		select {
		case <-l.gone:
		case <-time.After(15 * time.Second):
			t.Error("the session did not end")
		}
		if l.conversation != "" && !carriedOn {
			if out, err := exec.Command(path, "conversations", "clean", "--yes", l.conversation).CombinedOutput(); err != nil {
				t.Errorf("the test's conversation %s is still there: %s", l.conversation, out)
			}
		}
	})
	select {
	case l.conversation = <-began:
	case <-time.After(30 * time.Second):
		t.Fatal("agy did not open a session")
	}
	l.until("agy opening", func(s chat.Snapshot) bool { return s.State.Status == chat.StatusIdle && len(s.Commands) > 0 })
	return l
}

func (l *live) until(what string, right func(chat.Snapshot) bool) chat.Snapshot {
	l.Helper()
	for end := time.Now().Add(25 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if now := l.host.Snapshot(); right(now) {
			return now
		}
	}
	now, _ := json.MarshalIndent(l.host.Snapshot().Panel, "", " ")
	l.Fatalf("%s did not happen. The menu's problem: %q. The panel: %s\nthe conversation: %s", what, l.chat.stage.Known().Problem, now, told(l.host.Snapshot()))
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

func (l *live) open(title string, right func(*screen.Page) bool) *screen.Page {
	l.Helper()
	return l.until("the page "+title, func(s chat.Snapshot) bool {
		return s.Panel != nil && s.Panel.Page != nil && s.Panel.Page.Title == title && (right == nil || right(s.Panel.Page))
	}).Panel.Page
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
	l.until("no screen", func(s chat.Snapshot) bool { return s.Panel == nil })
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

func rests(s chat.Snapshot) bool {
	return s.State.Status == chat.StatusDone || s.State.Status == chat.StatusIdle
}

func offers(name string) func(chat.Snapshot) bool {
	return func(s chat.Snapshot) bool {
		return slices.ContainsFunc(s.Commands, func(one chat.SlashCommand) bool { return one.Name == name })
	}
}

func answers(word string) func(chat.Snapshot) bool {
	return func(s chat.Snapshot) bool {
		last := s.Items[len(s.Items)-1]
		return rests(s) && last.Kind == chat.KindText && strings.Contains(strings.ToLower(last.Text), word)
	}
}

// No prompt is sent, and no setting is changed.
func TestCommandsRunInTheInstalledAntigravity(t *testing.T) {
	t.Parallel()
	l := installed(t, Launch{Mode: "default", Model: "gemini-4-hydrogen-low"})
	now := l.until("agy's own menu", offers("rename"))
	for name, want := range map[string]bool{"config": true, "settings": true, "usage": true, "quota": true, "goal": true, "resume": false, "switch": false, "exit": false} {
		if offers(name)(now) != want {
			t.Errorf("/%s on offer = %v", name, !want)
		}
	}
	l.slash("config", "")
	all := l.open("Settings", func(p *screen.Page) bool { return p.Search != "" && len(p.Options) > 15 })
	l.press(chat.Press{Kind: chat.PressWrite, Text: "theme"})
	l.open("Settings", func(p *screen.Page) bool { return p.Query == "theme" && len(p.Options) < len(all.Options) })
	// Another command takes the place of the one that is open.
	l.slash("usage", "")
	l.open("Models & Quota", nil)
	l.shut()
	l.until("agy being back", rests)
	l.slash("permissions", "")
	l.open("Permission Config Editor", nil)
	l.shut()
	l.slash("rename", "a test of Relay")
	l.until("the new name", func(s chat.Snapshot) bool { return s.Panel == nil && strings.Contains(told(s), "a test of Relay") })
	t.Logf("the conversation:\n%s", told(l.host.Snapshot()))
}

// A turn asks once, in Relay alone, and a command that takes the
// conversation over gives it back whole. It sends a few short prompts.
func TestTurnsAndTheHiddenProgramOfTheInstalledAntigravity(t *testing.T) {
	t.Parallel()
	launch := Launch{Mode: "default", Model: "gemini-4-hydrogen-low"}
	l := installed(t, launch)
	l.until("agy's own menu", offers("rename"))
	mark := filepath.Join(l.chat.Dir, "asked-agy.txt")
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
	l.do(chat.Command{Op: chat.OpSend, Text: "The word to keep in mind is plum. Now run exactly this shell command once with your command tool and nothing else: printf 'once\\n' >> asked-agy.txt"})
	now := l.until("the approval", func(s chat.Snapshot) bool { return s.State.Status == chat.StatusBlocked && len(asks(s)) == 1 })
	// A command waits for the turn, which waits for the person.
	l.slash("usage", "")
	time.Sleep(time.Second)
	if s := l.host.Snapshot(); s.Panel == nil || s.Panel.Note == "" || asks(s)[0].Ask.Answer != "" {
		t.Fatal("the command did not wait for the approval")
	}
	l.do(chat.Command{Op: chat.OpAnswer, Ask: asks(now)[0].ID, Option: asks(now)[0].Ask.Options[0].ID})
	now = l.until("the quota", func(s chat.Snapshot) bool { return s.Panel != nil && s.Panel.Page != nil })
	if wrote, _ := os.ReadFile(mark); string(wrote) != "once\n" || len(asks(now)) != 1 {
		t.Errorf("the command wrote %q after %d approvals", wrote, len(asks(now)))
	}
	before := len(now.Items)
	// What is sent while it is open is answered afterwards.
	l.do(chat.Command{Op: chat.OpSend, Text: "Which word did I ask you to keep in mind? Answer with that word alone."})
	l.shut()
	now = l.until("the answer", answers("plum"))
	if sent := slices.DeleteFunc(slices.Clone(now.Items[before:]), func(i chat.Item) bool { return i.Kind != chat.KindUser }); len(sent) != 1 || strings.Count(told(now), "The word to keep in mind") != 1 {
		t.Errorf("the conversation was told again:\n%s", told(now))
	}

	// A reply is stopped, and the command that waited for it runs.
	l.do(chat.Command{Op: chat.OpSend, Text: "Count from 1 to 400 in words, one per line."})
	l.until("the counting", func(s chat.Snapshot) bool { return s.State.Status == chat.StatusWorking })
	l.slash("rename", "stopped for this")
	l.do(chat.Command{Op: chat.OpInterrupt})
	l.until("the new name", func(s chat.Snapshot) bool {
		return s.Panel == nil && strings.Contains(told(s), "stopped for this") && rests(s)
	})

	// One prompt runs on another model, and the choice of model is not kept.
	// It asks before it runs a command, as the session does.
	settings := filepath.Join(l.chat.Home, ".gemini", "antigravity-cli", "settings.json")
	kept, _ := os.ReadFile(settings)
	runs := func() string {
		l.chat.mu.Lock()
		defer l.chat.mu.Unlock()
		return l.chat.menu.model + " " + l.chat.menu.effort
	}
	before = len(l.host.Snapshot().Items)
	model := runs()
	l.slash("model", "gemini-4-neon-low Run exactly this shell command once with your command tool, then reply with the one word melon: printf 'twice\\n' >> asked-agy.txt")
	page := l.until("the approval of the other model", func(s chat.Snapshot) bool {
		return s.Panel != nil && s.Panel.Page != nil && len(s.Panel.Page.Options) > 1
	}).Panel.Page
	if wrote, _ := os.ReadFile(mark); string(wrote) != "once\n" {
		t.Errorf("a command ran before it was allowed: %q", wrote)
	}
	t.Logf("the approval: %+v", page)
	l.press(chat.Press{Kind: chat.PressPick, Name: page.Options[0].Label})
	l.until("the reply of the other model", func(s chat.Snapshot) bool { return s.Panel == nil && answers("melon")(s) })
	if now, _ := os.ReadFile(settings); string(now) != string(kept) {
		t.Error("a prompt on another model changed agy's settings")
	}
	if now := runs(); now != model {
		t.Errorf("the session went from %q to %q", model, now)
	}
	if first := l.host.Snapshot().Items[before]; first.Kind != chat.KindUser {
		t.Errorf("the prompt is not told as the person's: %+v", first)
	}
	if wrote, _ := os.ReadFile(mark); string(wrote) != "once\ntwice\n" {
		t.Errorf("the commands wrote %q", wrote)
	}

	// The hidden program is killed, which is told, and the session goes on.
	l.slash("usage", "")
	l.open("Models & Quota", nil)
	if err := syscall.Kill(l.started("--no-server --conversation "+l.conversation), syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	l.until("the warning", func(s chat.Snapshot) bool {
		return s.Panel == nil && strings.Contains(told(s), "closed while /usage was open")
	})
	l.do(chat.Command{Op: chat.OpSend, Text: "Reply with the one word cherry."})
	l.until("the reply", answers("cherry"))
	// agy itself is killed, and the conversation is carried on.
	l.chat.mu.Lock()
	agy := l.chat.serverPID
	l.chat.mu.Unlock()
	if err := syscall.Kill(agy, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-l.gone:
		l.gone <- err
	case <-time.After(10 * time.Second):
		t.Fatal("the session went on without agy")
	}
	launch.Conversation = l.conversation
	again := installed(t, launch)
	again.do(chat.Command{Op: chat.OpSend, Text: "Once more, which word did I ask you to keep in mind? Answer with that word alone."})
	again.until("the answer", answers("plum"))
	t.Logf("the conversation:\n%s", told(again.host.Snapshot()))
}
