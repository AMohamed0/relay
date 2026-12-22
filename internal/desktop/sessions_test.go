package desktop

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/AMohamed0/relay/internal/events"
	"github.com/AMohamed0/relay/internal/models"
	"github.com/AMohamed0/relay/internal/session"
	"github.com/AMohamed0/relay/internal/session/sessiontest"
	"github.com/AMohamed0/relay/internal/storage"
	"github.com/AMohamed0/relay/internal/terminal"
	"github.com/AMohamed0/relay/internal/terminal/coretest"
	"github.com/AMohamed0/relay/internal/usage"
)

// emitted is one event sent to the window.
type emitted struct {
	event string
	data  any
}

// bench is a backend on a throwaway core. Its providers are stand-ins: a
// shell loop that answers each line it is sent, so no subscription is used.
type bench struct {
	backend   *Backend
	sessions  *Sessions
	window    chan emitted
	workspace Workspace
	home      string
}

const standIn = `#!/bin/sh
echo "ready in $(pwd)"
while read line; do
  echo "heard $line"
done
`

// reporting is a stand-in that reports its status to the core as a session's
// host does. It opens on a question of its own. Nothing typed answers it: a
// real provider is answered through its host, and this one when the test
// leaves a file where the session's host would listen. A turn ends idle, or
// done when the line asks for that.
const reporting = `#!/bin/sh
say() { printf '\033]7501;state=%s\033\\' "$1"; }
echo "Trust this folder?"
say blocked:kind=permission
while [ ! -e "$RELAY_CHATS/$RELAY_SESSION.answered" ]; do sleep 0.05; done
say idle
while read line; do
  say working
  echo "heard $line"
  case "$line" in
    *"and finish"*) say done;;
    *) say idle;;
  esac
done
`

func newBench(t *testing.T, ctx context.Context) *bench {
	t.Helper()
	// The folders come before the core, so that cleanup, which runs in reverse,
	// stops the core and the programs it runs before their folders are removed.
	dir := t.TempDir()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	core := coretest.Start(t)
	database := filepath.Join(dir, "relay.db")
	store, err := storage.Open(ctx, database)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	bin := filepath.Join(dir, "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, script := range map[string]string{"claude": standIn, "codex": standIn, "agy": reporting} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	b := &bench{window: make(chan emitted, 4096), home: home}
	b.backend = &Backend{
		Store: store, Socket: core.Socket, Home: home,
		Launcher: &session.Launcher{
			Host:  sessiontest.Direct,
			Store: store, Socket: core.Socket, Reporter: filepath.Join(bin, "relay"), Database: database,
			Support:    filepath.Join(dir, "support"),
			Executable: func(name string) (string, error) { return filepath.Join(bin, name), nil },
		},
		Emit: func(event string, data any) { b.window <- emitted{event, data} },
	}
	b.sessions = &Sessions{Backend: b.backend}
	made, err := (&Workspaces{Backend: b.backend}).Add(ctx, WorkspaceRequest{Folder: "~", Create: true, Name: "Atlas"})
	if err != nil {
		t.Fatal(err)
	}
	// The person says they trust the folder, as the New session screen asks them to.
	if made, err = (&Workspaces{Backend: b.backend}).Trust(ctx, made.ID); err != nil || !made.Trusted {
		t.Fatalf("trusting the workspace: %+v, %v", made, err)
	}
	b.workspace = made
	return b
}

// change waits for a SessionChanged event that settles the question.
func (b *bench) change(t *testing.T, what string, settles func(Session) bool) Session {
	t.Helper()
	timeout := time.After(15 * time.Second)
	for {
		select {
		case e := <-b.window:
			if s, ok := e.data.(Session); ok && e.event == SessionChanged && settles(s) {
				return s
			}
		case <-timeout:
			t.Fatalf("the window was never told %s", what)
		}
	}
}

// answer gives the reporting stand-in the person's answer to its question.
func (b *bench) answer(t *testing.T, session string) {
	t.Helper()
	dir := b.backend.Launcher.Chats()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, session+".answered"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestTheWindowFollowsASessionFromStartToEnd(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	b := newBench(t, ctx)
	watching, stop := context.WithCancel(ctx)
	stopped := make(chan error, 1)
	go func() { stopped <- Watch(watching, b.sessions) }()
	// A terminal that is not Relay's must never reach the window.
	stranger := terminal.RunParams{Argv: []string{"/bin/sleep", "600"}, Cwd: b.home}
	client, err := terminal.Dial(ctx, b.backend.Socket)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if _, err := client.Run(ctx, stranger); err != nil {
		t.Fatal(err)
	}

	if _, err := b.sessions.Start(ctx, StartRequest{Workspace: b.workspace.ID, Provider: "claude", Title: "  ", Mode: "manual"}); err == nil {
		t.Error("a session without a title was started")
	}
	started, err := b.sessions.Start(ctx, StartRequest{Workspace: b.workspace.ID, Provider: "claude", Title: " Fix the parser ", Mode: "manual"})
	if err != nil {
		t.Fatal(err)
	}
	if !started.Live || started.Title != "Fix the parser" || started.Workspace != b.workspace.ID || started.Terminal == "" || started.Ended {
		t.Fatalf("started %+v", started)
	}
	b.change(t, "that the session is live", func(s Session) bool { return s.ID == started.ID && s.Live })

	// A message from the window reaches the program.
	if err := b.sessions.Send(ctx, started.ID, "hello from the window"); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		read, err := client.Read(ctx, started.Terminal)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(read.Text, "heard hello from the window") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the message never reached the program; screen:\n%s", read.Text)
		}
		time.Sleep(50 * time.Millisecond)
	}

	renamed, err := b.sessions.Rename(ctx, started.ID, "Fix the date parser")
	if err != nil || renamed.Title != "Fix the date parser" {
		t.Fatalf("renamed %+v, %v", renamed, err)
	}
	b.change(t, "the new title", func(s Session) bool { return s.Title == "Fix the date parser" })

	// The program dies on its own. The session is not over, and can carry on.
	running, err := client.Get(ctx, started.Terminal)
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.Kill(running.PID, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	died := b.change(t, "that the program died", func(s Session) bool { return s.ID == started.ID && !s.Live })
	if died.Ended || died.Reason != "exited" || died.Signal == nil || *died.Signal != int(syscall.SIGKILL) {
		t.Errorf("after the program died: %+v, want an open session whose program exited on signal 9", died)
	}
	if err := b.sessions.Send(ctx, started.ID, "anyone there"); err == nil {
		t.Error("a message was accepted for a program that is not running")
	}

	all, err := b.sessions.List(ctx)
	if err != nil || len(all) != 1 || all[0].ID != started.ID || all[0].Live {
		t.Fatalf("List = %+v, %v; want the one session, not live", all, err)
	}
	ended, err := b.sessions.End(ctx, started.ID)
	if err != nil || !ended.Ended {
		t.Fatalf("ended %+v, %v", ended, err)
	}
	b.change(t, "that the session ended", func(s Session) bool { return s.ID == started.ID && s.Ended })

	stop()
	if err := <-stopped; err == nil {
		t.Error("Watch returned no error after its context ended")
	}
}

func TestWorkspacePreviewSpeaksPlainly(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	b := newBench(t, ctx)
	workspaces := &Workspaces{Backend: b.backend}
	if got := workspaces.Preview(WorkspaceRequest{Folder: "~/Developer", Create: true, Name: "Relay"}); got.Path != filepath.Join(b.home, "Developer", "Relay") || got.Name != "Relay" || got.Problem != "" {
		t.Errorf("preview = %+v", got)
	}
	if got := workspaces.Preview(WorkspaceRequest{Folder: "Developer", Create: true, Name: "Relay"}); got.Problem != "Use an absolute folder path starting with ~/ or /." {
		t.Errorf("problem = %q", got.Problem)
	}
	if _, err := workspaces.Add(ctx, WorkspaceRequest{Folder: "~", Create: true, Name: "atlas"}); err == nil || err.Error() != "That name or folder is already in Workspaces." {
		t.Errorf("a second Atlas: %v", err)
	}
	all, err := workspaces.List(ctx)
	if err != nil || len(all) != 1 || all[0] != b.workspace {
		t.Errorf("List = %+v, %v; want only %+v", all, err, b.workspace)
	}
}

func TestTheFirstMessageWaitsUntilTheProviderIsReady(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	b := newBench(t, ctx)
	watching, stop := context.WithCancel(ctx)
	defer stop()
	go Watch(watching, b.sessions)
	client, err := terminal.Dial(ctx, b.backend.Socket)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	started, err := b.sessions.Start(ctx, StartRequest{Workspace: b.workspace.ID, Provider: "antigravity", Title: "Review", Mode: "plan", Prompt: " check the reconnect test "})
	if err != nil {
		t.Fatal(err)
	}
	// The provider opens on a prompt of its own. Nothing may be typed into it.
	asking := b.change(t, "that the provider is asking", func(s Session) bool { return s.ID == started.ID && s.Status == "blocked" })
	if asking.Kind != "permission" {
		t.Errorf("the provider asks for %q, want permission", asking.Kind)
	}
	if err := b.sessions.Send(ctx, started.ID, "do something else"); err == nil || !strings.Contains(err.Error(), "answer it in the session first") {
		t.Errorf("a message sent while the provider asks: %v, want a refusal that says why", err)
	}
	if read, _ := client.Read(ctx, started.Terminal); strings.Contains(read.Text, "heard") {
		t.Fatalf("something was typed into the provider's own prompt:\n%s", read.Text)
	}
	if waiting, err := b.backend.Store.Session(ctx, started.ID); err != nil || waiting.Prompt != "check the reconnect test" {
		t.Fatalf("while the provider asks, the first message is %q, %v; want it kept", waiting.Prompt, err)
	}

	// The person answers. Only then is the message typed.
	b.answer(t, started.ID)
	deadline := time.Now().Add(15 * time.Second)
	for {
		read, err := client.Read(ctx, started.Terminal)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(read.Text, "heard check the reconnect test") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the first message never arrived; screen:\n%s", read.Text)
		}
		time.Sleep(50 * time.Millisecond)
	}
	// Later turns come and go. The first message is never typed again.
	if err := b.sessions.Send(ctx, started.ID, "and the timeout case"); err != nil {
		t.Fatal(err)
	}
	b.change(t, "that the second turn is over", func(s Session) bool { return s.ID == started.ID && s.Status == "idle" })
	time.Sleep(300 * time.Millisecond)
	read, err := client.Read(ctx, started.Terminal)
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(read.Text, "heard check the reconnect test"); n != 1 {
		t.Errorf("the first message was typed %d times, want once; screen:\n%s", n, read.Text)
	}
	if delivered, err := b.backend.Store.Session(ctx, started.ID); err != nil || delivered.Prompt != "" {
		t.Errorf("after delivery the first message is still kept as %q, %v", delivered.Prompt, err)
	}
}

func TestAMessageThatWaitsIsTypedWhenATurnEnds(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	b := newBench(t, ctx)
	watching, stop := context.WithCancel(ctx)
	stopped := make(chan error, 1)
	go func() { stopped <- Watch(watching, b.sessions) }()
	defer func() { stop(); <-stopped }()
	client, err := terminal.Dial(ctx, b.backend.Socket)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	started, err := b.sessions.Start(ctx, StartRequest{Workspace: b.workspace.ID, Provider: "antigravity", Title: "Review", Mode: "plan"})
	if err != nil {
		t.Fatal(err)
	}
	b.change(t, "that the provider is asking", func(s Session) bool { return s.ID == started.ID && s.Status == "blocked" })
	b.answer(t, started.ID)
	b.change(t, "that the provider is ready", func(s Session) bool { return s.ID == started.ID && s.Status == "idle" })

	// Something is left for the session while it is in a turn, as a review's
	// findings are. It is typed when the turn is over, which a provider
	// reports as done.
	if err := b.sessions.Send(ctx, started.ID, "write the test and finish"); err != nil {
		t.Fatal(err)
	}
	b.change(t, "that the turn is over", func(s Session) bool { return s.ID == started.ID && s.Status == "done" })
	// Nothing waited then. What arrives now is typed at the end of the next turn.
	time.Sleep(300 * time.Millisecond)
	if err := b.backend.Store.RestorePrompt(ctx, started.ID, "fix what the review found"); err != nil {
		t.Fatal(err)
	}
	if err := b.sessions.Send(ctx, started.ID, "run it again and finish"); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(15 * time.Second)
	for {
		read, err := client.Read(ctx, started.Terminal)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(read.Text, "heard fix what the review found") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("what waited for the session was never typed; screen:\n%s", read.Text)
		}
		time.Sleep(50 * time.Millisecond)
	}
	if delivered, err := b.backend.Store.Session(ctx, started.ID); err != nil || delivered.Prompt != "" {
		t.Errorf("after delivery the message is still kept as %q, %v", delivered.Prompt, err)
	}
}

func TestEveryListedModeIsOneTheLaunchAccepts(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	b := newBench(t, ctx)
	providers := (&Providers{Backend: b.backend}).List(ctx)
	if len(providers) != 3 {
		t.Fatalf("providers = %+v, want three", providers)
	}
	for _, p := range providers {
		if !p.Installed || len(p.Modes) == 0 {
			t.Errorf("%s: installed %v with %d modes", p.Name, p.Installed, len(p.Modes))
		}
		for _, mode := range p.Modes {
			started, err := b.sessions.Start(ctx, StartRequest{Workspace: b.workspace.ID, Provider: p.ID, Title: mode.Label, Mode: mode.ID})
			if err != nil {
				t.Errorf("%s in mode %q: %v", p.Name, mode.ID, err)
				continue
			}
			if _, err := b.sessions.End(ctx, started.ID); err != nil {
				t.Error(err)
			}
		}
	}
	b.backend.Launcher.Executable = func(string) (string, error) { return "", os.ErrNotExist }
	for _, p := range (&Providers{Backend: b.backend}).List(ctx) {
		if p.Installed {
			t.Errorf("%s is listed as installed when its program cannot be found", p.Name)
		}
	}
}

func TestTheWindowIsToldWhatAProviderAsksToDo(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	b := newBench(t, ctx)
	watching, stop := context.WithCancel(ctx)
	defer stop()
	go Watch(watching, b.sessions)
	started, err := b.sessions.Start(ctx, StartRequest{Workspace: b.workspace.ID, Provider: "antigravity", Title: "Push the fix", Mode: "plan"})
	if err != nil {
		t.Fatal(err)
	}
	b.change(t, "that the provider is asking", func(s Session) bool { return s.ID == started.ID && s.Status == "blocked" })

	// The provider's own report names the command. The reporter then says so, and the window is told.
	asked := events.Event{Kind: events.ApprovalRequested, Provider: "codex", Session: "c-1", Tool: "Bash", Detail: "git push origin feat/usage", Digest: "a"}
	if _, err := b.backend.Store.Record(ctx, started.ID, asked, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := Tell(ctx, b.sessions, started.ID); err != nil {
		t.Fatal(err)
	}
	told := b.change(t, "what the provider asks", func(s Session) bool { return s.ID == started.ID && s.Asks != "" })
	if told.Asks != "git push origin feat/usage" || !told.Resumable {
		t.Errorf("told %+v, want the command and a conversation to resume", told)
	}
	// Any later report means the question was answered.
	next := events.Event{Kind: events.Interrupted, Provider: "codex", Session: "c-1", Digest: "b"}
	if _, err := b.backend.Store.Record(ctx, started.ID, next, time.Now()); err != nil {
		t.Fatal(err)
	}
	if now, err := b.sessions.current(ctx, started.ID); err != nil || now.Asks != "" {
		t.Errorf("after a later report: %+v, %v; want nothing asked", now, err)
	}
	if err := Tell(ctx, b.sessions, "no-such-session"); err != nil {
		t.Errorf("a note about a session Relay does not know: %v", err)
	}
}

// An earlier Relay put an entry in the person's Antigravity hooks file.
// Antigravity is ready without it, and the entry is only ever taken out.
func TestAnEarlierHookIsOnlyEverTakenOut(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	b := newBench(t, ctx)
	providers := &Providers{Backend: b.backend}
	find := func(list []Provider) Provider {
		for _, p := range list {
			if p.ID == "antigravity" {
				return p
			}
		}
		t.Fatal("Antigravity is not listed")
		return Provider{}
	}
	file := filepath.Join(b.home, ".gemini", "config", "hooks.json")
	if before := find(providers.List(ctx)); !before.Installed || before.Hooked {
		t.Fatalf("with no hooks file: %+v, want Antigravity ready and nothing to take out", before)
	}
	// Listing never writes, and neither does disconnecting with nothing there.
	if _, err := providers.DisconnectAntigravity(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatalf("a hooks file was made that nobody asked for: %v", err)
	}
	if started, err := b.sessions.Start(ctx, StartRequest{Workspace: b.workspace.ID, Provider: "antigravity", Title: "No hook", Mode: "plan"}); err != nil || !started.Live {
		t.Errorf("a session without the hook: %+v, %v; want it started", started, err)
	}

	// The entry as an earlier Relay wrote it, beside one of the person's own.
	const earlier = `{"my-linter": {"Stop": [{"type": "command", "command": "./lint.sh"}]},
		"relay": {"Stop": [{"type": "command", "command": "'/Applications/Relay.app/Contents/Helpers/relay' hook antigravity", "timeout": 10}]}}`
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(earlier), 0o600); err != nil {
		t.Fatal(err)
	}
	if with := find(providers.List(ctx)); !with.Installed || !with.Hooked {
		t.Fatalf("with the earlier entry: %+v, want it found in the person's own hooks file", with)
	}
	// Disconnecting takes Relay's entry out and leaves the rest of the file.
	disconnected, err := providers.DisconnectAntigravity(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if after := find(disconnected); !after.Installed || after.Hooked {
		t.Errorf("after disconnecting: %+v, want nothing left to take out", after)
	}
	if raw, err := os.ReadFile(file); err != nil || strings.Contains(string(raw), "hook antigravity") || !strings.Contains(string(raw), "./lint.sh") {
		t.Errorf("the hooks file holds %q, %v; want Relay's entry gone and the person's own kept", raw, err)
	}
	for _, p := range providers.List(ctx) {
		if p.ID != "antigravity" && p.Hooked {
			t.Errorf("%s never had a hook of Relay's, but lists %+v", p.Name, p)
		}
	}
}

func TestProvidersListTheModelsAndEffortsTheyTake(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	b := newBench(t, ctx)
	// Before a tool has said what it offers, a provider lists no models,
	// and the window offers only its default.
	for _, p := range (&Providers{Backend: b.backend}).List(ctx) {
		if p.Models == nil || len(p.Models) != 0 || p.DefaultModel != "" || len(p.Efforts) == 0 {
			t.Errorf("%s lists %+v, default %q and %d efforts before its tool said; want no models and some efforts", p.Name, p.Models, p.DefaultModel, len(p.Efforts))
		}
	}
	said := models.List{Provider: "claude", Default: "claude-opus-5-5", Models: []models.Model{
		{ID: "claude-opus-5-5", Label: "Opus 5.5", Exact: "claude-opus-5-5"},
		{ID: "claude-fable-5-2", Label: "Fable 5.2", Exact: "claude-fable-5-2"},
		{ID: "claude-fable-5-1", Label: "Fable 5.1", Exact: "claude-fable-5-1", Older: true},
	}}
	if err := b.backend.Store.SetModels(ctx, said); err != nil {
		t.Fatal(err)
	}
	for _, p := range (&Providers{Backend: b.backend}).List(ctx) {
		if p.ID != "claude" {
			continue
		}
		// Claude Code names no levels for a model, so each takes all of them.
		want := []ModelOption{{ID: "claude-opus-5-5", Name: "Opus 5.5", Exact: "claude-opus-5-5", Efforts: p.Efforts}, {ID: "claude-fable-5-2", Name: "Fable 5.2", Exact: "claude-fable-5-2", Efforts: p.Efforts}, {ID: "claude-fable-5-1", Name: "Fable 5.1", Exact: "claude-fable-5-1", Older: true, Efforts: p.Efforts}}
		if !reflect.DeepEqual(p.Models, want) || p.DefaultModel != "Opus 5.5" {
			t.Errorf("Claude Code lists %+v with default %q; want the tool's own list %+v with default Opus 5.5", p.Models, p.DefaultModel, want)
		}
	}
	// agy lists a model once for each level. The window lists it once, with the levels it can run at.
	var listed []models.Model
	for _, id := range []string{"gemini-4-neon-high", "gemini-4-neon-xhigh", "gemini-4-neon-low", "claude-opus-5-5-low", "claude-opus-5-5-high", "gemini-pro-orchestrator"} {
		listed = append(listed, models.Model{ID: id, Label: id, Exact: id})
	}
	if err := b.backend.Store.SetModels(ctx, models.List{Provider: "antigravity", Models: listed}); err != nil {
		t.Fatal(err)
	}
	for _, p := range (&Providers{Backend: b.backend}).List(ctx) {
		if p.ID != "antigravity" {
			continue
		}
		got := map[string][]string{}
		for _, m := range p.Models {
			got[m.ID] = m.Efforts
		}
		want := map[string][]string{"gemini-4-neon": {"low", "high", "xhigh"}, "claude-opus-5-5": {"low", "high"}, "gemini-pro-orchestrator": {}}
		if !reflect.DeepEqual(got, want) || !slices.Equal(p.Efforts, []string{"low", "high"}) {
			t.Errorf("Antigravity lists %+v, and %v for its default; want %+v, and the levels every model has", got, p.Efforts, want)
		}
	}
	if s := picture(storage.Session{Provider: "antigravity", Model: "gemini-4-neon-high"}, nil); s.Model != "gemini-4-neon" || s.Effort != "high" {
		t.Errorf("a session on a model named with its level shows %q at %q", s.Model, s.Effort)
	}
	started, err := b.sessions.Start(ctx, StartRequest{Workspace: b.workspace.ID, Provider: "claude", Title: "Think harder", Model: "opus", Effort: "high", Mode: "manual"})
	if err != nil {
		t.Fatal(err)
	}
	if started.Model != "opus" || started.Effort != "high" {
		t.Errorf("started with model %q and effort %q, want opus and high", started.Model, started.Effort)
	}
	if _, err := b.sessions.End(ctx, started.ID); err != nil {
		t.Error(err)
	}
}

func TestAutopilotShowsWhoWouldTakeTheWorkNow(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	b := newBench(t, ctx)
	pilot := &Autopilot{Backend: b.backend}
	find := func(routes []Route, role string) Route {
		for _, r := range routes {
			if r.Role == role {
				return r
			}
		}
		t.Fatalf("no %s route in %+v", role, routes)
		return Route{}
	}
	// With nothing read yet, no number is shown and the first model is next.
	routes, err := pilot.Routes(ctx)
	if err != nil || len(routes) != 6 {
		t.Fatalf("routes = %+v, %v", routes, err)
	}
	feature := find(routes, "Feature")
	if len(feature.Models) != 3 || !feature.Models[0].Next || feature.Models[0].Known || feature.Hint == "" {
		t.Errorf("with no readings: %+v, want Neon next and no allowance known", feature)
	}
	// Antigravity's Gemini models are used up, and Claude Code is running low.
	now := time.Now()
	readings := []usage.Reading{
		{Provider: "antigravity", Account: usage.LocalAccount, Group: "Gemini Models", Key: usage.Week, Label: "Weekly limit", Left: 0, Verified: true, Reset: now.Add(48 * time.Hour), Read: now},
		{Provider: "claude", Account: usage.LocalAccount, Key: usage.FiveHour, Label: "5-hour window", Left: 8, Verified: true, Reset: now.Add(time.Hour), Read: now},
	}
	if err := b.backend.Store.RecordUsage(ctx, readings, now); err != nil {
		t.Fatal(err)
	}
	routes, err = pilot.Routes(ctx)
	if err != nil {
		t.Fatal(err)
	}
	feature = find(routes, "Feature")
	neon, opus, sol := feature.Models[0], feature.Models[1], feature.Models[2]
	if !neon.Blocked || neon.Next || !opus.Next || !opus.Low || opus.Left != 8 || sol.Known || sol.Next {
		t.Errorf("Feature = %+v, want Neon blocked, Opus next and low at 8%%, Sol unknown", feature.Models)
	}

	// Autopilot is off until the person turns it on, for one workspace.
	on, err := pilot.Set(ctx, b.workspace.ID, true)
	if err != nil || !on.Autopilot || !on.AutoReview || !on.AutoSecurity {
		t.Fatalf("turning Autopilot on: %+v, %v", on, err)
	}
	gated, err := pilot.SetGates(ctx, b.workspace.ID, true, false)
	if err != nil || !gated.AutoReview || gated.AutoSecurity {
		t.Fatalf("updating Autopilot gates: %+v, %v", gated, err)
	}
	if err := b.backend.Store.LogStep(ctx, storage.Step{Workspace: b.workspace.ID, Kind: "feature", Text: `"Session recovery" went to Opus, alone`, At: now}); err != nil {
		t.Fatal(err)
	}
	steps, err := pilot.Steps(ctx, b.workspace.ID)
	if err != nil || len(steps) != 1 || steps[0].Kind != "feature" {
		t.Errorf("today's steps = %+v, %v", steps, err)
	}
	if _, err := pilot.Set(ctx, "no-such-workspace", true); err == nil {
		t.Error("Autopilot was turned on for a workspace that does not exist")
	}
}

func TestNothingStartsInAFolderThePersonHasNotTrusted(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	b := newBench(t, ctx)
	workspaces := &Workspaces{Backend: b.backend}
	fresh, err := workspaces.Add(ctx, WorkspaceRequest{Folder: "~", Create: true, Name: "Unknown"})
	if err != nil || fresh.Trusted {
		t.Fatalf("a new workspace = %+v, %v; want it not yet trusted", fresh, err)
	}
	request := StartRequest{Workspace: fresh.ID, Provider: "claude", Title: "Look around", Mode: "manual"}
	if _, err := b.sessions.Start(ctx, request); err == nil || !strings.Contains(err.Error(), "trust") {
		t.Fatalf("starting in a folder nobody trusted: %v, want a refusal that says why", err)
	}
	if all, err := b.sessions.List(ctx); err != nil || len(all) != 0 {
		t.Errorf("the refused start left %d sessions, %v", len(all), err)
	}
	if _, err := workspaces.Trust(ctx, fresh.ID); err != nil {
		t.Fatal(err)
	}
	if started, err := b.sessions.Start(ctx, request); err != nil || !started.Live {
		t.Errorf("starting once the folder is trusted: %+v, %v", started, err)
	}
}

func TestAStoredConversationCanMoveFromTheOldTerminalToChat(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	b := newBench(t, ctx)
	started, err := b.sessions.Start(ctx, StartRequest{Workspace: b.workspace.ID, Title: "Older conversation", Provider: "claude", Mode: "manual"})
	if err != nil || !started.Legacy || !started.Live {
		t.Fatalf("legacy session was not identified: %+v, %v", started, err)
	}
	if _, err := b.sessions.RecoverLegacy(ctx, started.ID, started.Terminal); !errors.Is(err, session.ErrNoConversation) {
		t.Fatalf("recovery without a conversation: %v", err)
	}
	const conversation = "0fda5d61-890e-4f1a-b6b2-c2c3db935c46"
	if _, err := b.backend.Store.Record(ctx, started.ID, events.Event{Kind: events.SessionStarted, Provider: "claude", Session: conversation, Digest: "stored-conversation"}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := b.sessions.RecoverLegacy(ctx, started.ID, "wrong-terminal"); err == nil {
		t.Fatal("recovery accepted a different terminal")
	}
	if current, err := b.sessions.current(ctx, started.ID); err != nil || !current.Live || !current.Legacy || !current.Resumable {
		t.Fatalf("a refused recovery stopped the session: %+v, %v", current, err)
	}
	var argv []string
	b.backend.Launcher.Host = func(_ string, flags []string) []string {
		argv = flags
		return []string{"/bin/sleep", "600"}
	}
	resumed, err := b.sessions.RecoverLegacy(ctx, started.ID, started.Terminal)
	if err != nil || !resumed.Live || resumed.Legacy || resumed.Ended || resumed.ID != started.ID || resumed.Terminal == started.Terminal {
		t.Fatalf("recovered session = %+v, %v", resumed, err)
	}
	if !slices.Contains(argv, conversation) {
		t.Fatalf("recovery did not use the saved conversation: %v", argv)
	}
	if _, err := b.sessions.RecoverLegacy(ctx, resumed.ID, resumed.Terminal); err == nil {
		t.Fatal("recovery tried to replace a current host")
	}
}

func TestSessionChangedMsTracksMessagesAndEvents(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	b := newBench(t, ctx)

	// A session with no live terminal still reflects its latest stored event.
	created := time.UnixMilli(1_797_165_000_000)
	if err := b.backend.Store.CreateSession(ctx, storage.Session{
		ID: "s-old", Workspace: b.workspace.ID, Provider: "claude", Title: "Older", Mode: "manual", Created: created,
	}); err != nil {
		t.Fatal(err)
	}
	eventAt := created.Add(2 * time.Hour)
	if _, err := b.backend.Store.Record(ctx, "s-old", events.Event{
		Kind: events.TurnEnded, Provider: "claude", Session: "conv-1", Digest: "turn-1",
	}, eventAt); err != nil {
		t.Fatal(err)
	}
	got, err := b.sessions.current(ctx, "s-old")
	if err != nil {
		t.Fatal(err)
	}
	if got.ChangedMs != eventAt.UnixMilli() {
		t.Fatalf("ChangedMs with stored event = %d, want %d", got.ChangedMs, eventAt.UnixMilli())
	}

	// What it did by itself does not count as the person using it, so it
	// does not move the session in the list.
	if got.UsedMs != created.UnixMilli() {
		t.Fatalf("UsedMs after an event = %d, want %d", got.UsedMs, created.UnixMilli())
	}

	// Messaging a session in chat immediately advances ChangedMs and emits SessionChanged.
	started, err := b.sessions.Start(ctx, StartRequest{Workspace: b.workspace.ID, Provider: "claude", Title: "Active chat", Mode: "manual"})
	if err != nil {
		t.Fatal(err)
	}
	_ = b.hosted(t, ctx, started.ID)
	chats := &Chats{Backend: b.backend}
	defer chats.ServiceShutdown()
	view, err := chats.Open(ctx, started.ID)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(5 * time.Millisecond)
	if err := chats.Send(ctx, view, "follow up"); err != nil {
		t.Fatal(err)
	}
	updated := b.change(t, "ChangedMs after sending a chat message", func(s Session) bool {
		return s.ID == started.ID && s.ChangedMs > started.ChangedMs
	})
	stored, err := b.backend.Store.Session(ctx, started.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.Updated.UnixMilli() != updated.UsedMs {
		t.Errorf("stored Updated = %d, emitted UsedMs = %d", stored.Updated.UnixMilli(), updated.UsedMs)
	}
	if stored.Updated.UnixMilli() != updated.ChangedMs {
		t.Errorf("stored Updated = %d, emitted ChangedMs = %d", stored.Updated.UnixMilli(), updated.ChangedMs)
	}
}

func TestASessionWithSomethingStillRunningHasNotFinished(t *testing.T) {
	n := storage.Session{ID: "s", Background: true}
	at := func(state, status string) bool {
		return picture(n, &terminal.Terminal{State: state, Status: &terminal.Status{State: status}}).Background
	}
	if !at(terminal.StateLive, "done") {
		t.Error("a done turn that left something running reads as finished")
	}
	// What the last turn left running says nothing once another has begun, or once the program has gone.
	if at(terminal.StateLive, "working") || at(terminal.StateLive, "idle") || at(terminal.StateFinished, "done") {
		t.Error("a session is called busy in the background by what an earlier turn left")
	}
}
