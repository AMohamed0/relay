package session

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/AMohamed0/relay/internal/events"
	"github.com/AMohamed0/relay/internal/storage"
	"github.com/AMohamed0/relay/internal/terminal"
	"github.com/AMohamed0/relay/internal/terminal/coretest"
)

// bench is a launcher on a throwaway core, with stand-ins for the providers:
// each prints what it was started with and then waits.
type bench struct {
	launcher  *Launcher
	client    *terminal.Client
	workspace storage.Workspace
}

func newBench(t *testing.T, ctx context.Context) *bench {
	t.Helper()
	core := coretest.Start(t)
	dir := t.TempDir()
	store, err := storage.Open(ctx, filepath.Join(dir, "relay.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	bin := filepath.Join(dir, "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	const standIn = "#!/bin/sh\necho \"session=$RELAY_SESSION db=$RELAY_DB tool=$TOOLS\"\necho \"task=$RELAY_TASK attempt=$RELAY_ATTEMPT\"\necho \"core=$RELAY_SOCKET\"\necho \"cwd=$(pwd)\"\nsleep 600\n"
	// The relay command is a stand-in too: every session's program is its host.
	for _, name := range []string{"claude", "codex", "agy", "relay"} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(standIn), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	work, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	b := &bench{workspace: storage.Workspace{ID: "w-1", Name: "Work", Path: work, Created: time.UnixMilli(1_797_165_000_000)}}
	if err := store.CreateWorkspace(ctx, b.workspace); err != nil {
		t.Fatal(err)
	}
	b.launcher = &Launcher{
		Store: store, Socket: core.Socket,
		Reporter: filepath.Join(bin, "relay"), Database: filepath.Join(dir, "relay.db"),
		Support: filepath.Join(dir, "support"),
		Env:     map[string]string{"TOOLS": "from-the-login-shell"},
		Executable: func(name string) (string, error) {
			if name == "missing" {
				return "", errors.New("not installed")
			}
			return filepath.Join(bin, name), nil
		},
	}
	b.client = core.Dial(ctx, t)
	t.Cleanup(func() { b.client.Close() })
	return b
}

// terminalOf returns the one terminal that carries the session's label.
func (b *bench) terminalOf(t *testing.T, ctx context.Context, id string) terminal.Terminal {
	t.Helper()
	found, err := b.client.List(ctx, map[string]string{terminal.LabelSession: id})
	if err != nil {
		t.Fatal(err)
	}
	if len(found) != 1 {
		t.Fatalf("session %s has %d live terminals, want 1", id, len(found))
	}
	return found[0]
}

// screen waits for the session's program to print want.
func (b *bench) screen(t *testing.T, ctx context.Context, address, want string) string {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		read, err := b.client.Read(ctx, address)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(read.Text, want) {
			return read.Text
		}
		if time.Now().After(deadline) {
			t.Fatalf("the program never printed %q; screen:\n%s", want, read.Text)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestStartRunsTheProviderInItsWorkspace(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	b := newBench(t, ctx)

	n, err := b.launcher.Start(ctx, Request{Workspace: "w-1", Provider: "claude", Title: "Fix the parser", Model: "haiku", Mode: "manual"})
	if err != nil {
		t.Fatal(err)
	}
	stored, err := b.launcher.Store.Session(ctx, n.ID)
	if err != nil || stored.Provider != "claude" || stored.Title != "Fix the parser" || stored.Mode != "manual" || !stored.Ended.IsZero() {
		t.Fatalf("stored session = %+v, %v", stored, err)
	}
	running := b.terminalOf(t, ctx, n.ID)
	program, _ := b.launcher.Executable("claude")
	settings := filepath.Join(b.launcher.Support, "claude-settings.json")
	// What the core starts is Relay's host, which is told how to run Claude Code.
	want := []string{b.launcher.Reporter, "host", "claude", "--executable", program, "--mode", "manual", "--settings", settings, "--model", "haiku"}
	if !slices.Equal(running.Argv, want) || running.Cwd != b.workspace.Path {
		t.Errorf("started %q in %s\nwant    %q in %s", running.Argv, running.Cwd, want, b.workspace.Path)
	}
	// The program is told which session it is and where to report, and has the person's PATH.
	shown := b.screen(t, ctx, running.Address, "cwd=")
	// It is nobody's worker, so it is given no task.
	for _, part := range []string{"session=" + n.ID, "db=" + b.launcher.Database, "tool=from-the-login-shell", "task= attempt=", "cwd=" + b.workspace.Path} {
		if !strings.Contains(shown, part) {
			t.Errorf("the program was not given %q; it printed:\n%s", part, shown)
		}
	}
	if info, err := os.Stat(settings); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("settings file: %v, %v; want a file only its owner can read", info, err)
	}

	// A second session beside it is its own program.
	other, err := b.launcher.Start(ctx, Request{Workspace: "w-1", Provider: "antigravity", Title: "Review", Mode: "plan"})
	if err != nil {
		t.Fatal(err)
	}
	if beside := b.terminalOf(t, ctx, other.ID); beside.Address == running.Address || beside.Argv[2] != "antigravity" || beside.Argv[len(beside.Argv)-1] != "plan" {
		t.Errorf("the second session runs %q on %s", beside.Argv, beside.Address)
	}
}

func TestStartRefusesWhatItCannotRun(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	b := newBench(t, ctx)
	for name, r := range map[string]Request{
		"no such workspace":                {Workspace: "w-9", Provider: "claude", Mode: "manual"},
		"no such provider":                 {Workspace: "w-1", Provider: "copilot", Mode: "manual"},
		"a mode Claude Code does not have": {Workspace: "w-1", Provider: "claude", Mode: "yes"},
		// A mode in which the provider asks for nothing is started only
		// for the person's own pick, which these requests do not carry.
		"bypass permissions nobody picked":  {Workspace: "w-1", Provider: "claude", Mode: "bypassPermissions"},
		"full access nobody picked":         {Workspace: "w-1", Provider: "codex", Mode: "danger-full-access"},
		"skipped permissions nobody picked": {Workspace: "w-1", Provider: "antigravity", Mode: "always-proceed"},
	} {
		_, err := b.launcher.Start(ctx, r)
		if err == nil {
			t.Errorf("%s: the session was started", name)
		}
		if strings.HasSuffix(name, "nobody picked") && !errors.Is(err, ErrOpen) {
			t.Errorf("%s: refused with %v, want ErrOpen", name, err)
		}
	}
	sessions, err := b.launcher.Store.Sessions(ctx)
	if err != nil || len(sessions) != 0 {
		t.Errorf("refused sessions left %+v behind, %v", sessions, err)
	}
	if terminals, _ := b.client.List(ctx, nil); len(terminals) != 0 {
		t.Errorf("refused sessions left %d terminals behind", len(terminals))
	}
}

// The person's own pick of a mode that skips the provider's checks starts
// the session in it, and the session is kept as one.
func TestThePersonsOwnPickStartsASessionThatSkipsChecks(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	b := newBench(t, ctx)
	n, err := b.launcher.Start(ctx, Request{Workspace: "w-1", Provider: "codex", Title: "Rebuild the cache", Mode: "danger-full-access", Open: true})
	if err != nil {
		t.Fatal(err)
	}
	if running := b.terminalOf(t, ctx, n.ID); !slices.Contains(running.Argv, "danger-full-access") {
		t.Errorf("started %q, want the sandbox the person picked", running.Argv)
	}
}

// A session is started again in the mode, model and thinking level kept for it.
// For one from before Relay kept them, only what it was started with is known.
// The person may have left a mode that skips checks since, so that one asks.
func TestASessionStartsAgainInWhatWasKeptForIt(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	b := newBench(t, ctx)
	database, err := sql.Open("sqlite", "file:"+b.launcher.Database)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	for name, c := range map[string]struct {
		provider, started, kept, want string
		earlier                       bool
	}{
		"left a mode that skips checks":              {provider: "claude", started: "bypassPermissions", kept: "plan", want: "plan"},
		"picked a mode that skips checks":            {provider: "claude", started: "manual", kept: "bypassPermissions", want: "bypassPermissions"},
		"Claude Code from an earlier Relay":          {provider: "claude", started: "bypassPermissions", want: "manual", earlier: true},
		"Codex from an earlier Relay":                {provider: "codex", started: "danger-full-access", want: "read-only", earlier: true},
		"Antigravity from an earlier Relay":          {provider: "antigravity", started: "always-proceed", want: "default", earlier: true},
		"an asking mode from an earlier Relay stays": {provider: "claude", started: "acceptEdits", want: "acceptEdits", earlier: true},
	} {
		t.Run(name, func(t *testing.T) {
			n, err := b.launcher.Start(ctx, Request{Workspace: "w-1", Provider: c.provider, Title: "Port the tests", Mode: c.started, Model: "first", Effort: "low", Open: true})
			if err != nil {
				t.Fatal(err)
			}
			model, effort := "first", "low"
			if c.earlier {
				if _, err := database.ExecContext(ctx, "UPDATE sessions SET unkept = 1 WHERE id = ?", n.ID); err != nil {
					t.Fatal(err)
				}
			} else {
				model, effort = "second", "high"
				if _, err := b.launcher.Store.KeepSettings(ctx, n.ID, c.kept, model, effort); err != nil {
					t.Fatal(err)
				}
			}
			first := b.terminalOf(t, ctx, n.ID)
			if _, err := b.client.Kill(ctx, first.Address); err != nil {
				t.Fatal(err)
			}
			if err := b.launcher.Restart(ctx, n.ID); err != nil {
				t.Fatal(err)
			}
			running := mustList(t, ctx, b.client, n.ID)
			at := slices.IndexFunc(running, func(one terminal.Terminal) bool { return one.Live() })
			if at < 0 {
				t.Fatal("nothing was started again")
			}
			argv := running[at].Argv
			for flag, want := range map[string]string{"--mode": c.want, "--model": model, "--effort": effort} {
				if i := slices.Index(argv, flag); i < 0 || argv[i+1] != want {
					t.Errorf("started again with %q, want %s %s", argv, flag, want)
				}
			}
		})
	}
}

// A session can carry on a conversation the person had with the provider
// before, by the provider's own name for it. A name that could be taken for
// anything but a name is refused before anything starts.
func TestASessionCarriesOnAnEarlierConversation(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	b := newBench(t, ctx)
	earlier := "10000000-0000-4000-8000-000000000042"
	n, err := b.launcher.Start(ctx, Request{Workspace: "w-1", Provider: "claude", Title: "Port the tests", Mode: "manual", Resume: earlier})
	if err != nil {
		t.Fatal(err)
	}
	if argv := b.terminalOf(t, ctx, n.ID).Argv; !slices.Equal(argv[len(argv)-2:], []string{"--resume", earlier}) {
		t.Errorf("started %q, want the earlier conversation resumed", argv)
	}
	if _, err := b.launcher.Start(ctx, Request{Workspace: "w-1", Provider: "codex", Title: "x", Mode: "read-only", Resume: "--help"}); err == nil {
		t.Error("a conversation name that is no name was taken")
	}
	// A fork carries the conversation on as a copy, and needs one to copy.
	copied, err := b.launcher.Start(ctx, Request{Workspace: "w-1", Provider: "codex", Title: "Port the tests (fork)", Mode: "read-only", Resume: earlier, Fork: true})
	if err != nil {
		t.Fatal(err)
	}
	if argv := b.terminalOf(t, ctx, copied.ID).Argv; !slices.Equal(argv[len(argv)-3:], []string{"--resume", earlier, "--fork"}) {
		t.Errorf("started %q, want a copy of the earlier conversation", argv)
	}
	if _, err := b.launcher.Start(ctx, Request{Workspace: "w-1", Provider: "codex", Title: "x", Mode: "read-only", Fork: true}); err == nil {
		t.Error("a fork of nothing was started")
	}
}

func TestEndStopsTheProgramAndResumeCarriesOn(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	b := newBench(t, ctx)
	n, err := b.launcher.Start(ctx, Request{Workspace: "w-1", Provider: "codex", Title: "Port the tests", Mode: "workspace-write"})
	if err != nil {
		t.Fatal(err)
	}
	first := b.terminalOf(t, ctx, n.ID)

	// While its program runs, a session cannot be started a second time.
	if err := b.launcher.Resume(ctx, n.ID); !errors.Is(err, ErrNoConversation) {
		t.Errorf("resuming before the provider reported: %v, want ErrNoConversation", err)
	}
	report := events.Event{Kind: events.SessionStarted, Provider: "codex", Session: "0199-conversation", Digest: "a"}
	if _, err := b.launcher.Store.Record(ctx, n.ID, report, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := b.launcher.Resume(ctx, n.ID); !errors.Is(err, ErrRunning) {
		t.Errorf("resuming a session that still runs: %v, want ErrRunning", err)
	}

	// The program dies without Relay's doing. The session is not over: it can carry on.
	if _, err := b.client.Kill(ctx, first.Address); err != nil {
		t.Fatal(err)
	}
	if err := b.launcher.Resume(ctx, n.ID); err != nil {
		t.Fatal(err)
	}
	var second terminal.Terminal
	for _, candidate := range mustList(t, ctx, b.client, n.ID) {
		if candidate.Live() {
			second = candidate
		}
	}
	if second.Address == "" || second.Address == first.Address {
		t.Fatalf("after resuming, the live terminal is %+v", second)
	}
	if n := len(second.Argv); second.Argv[2] != "codex" || second.Argv[n-2] != "--resume" || second.Argv[n-1] != "0199-conversation" {
		t.Errorf("resumed with %q, want the host for codex with --resume 0199-conversation", second.Argv)
	}

	if err := b.launcher.End(ctx, n.ID); err != nil {
		t.Fatal(err)
	}
	for _, left := range mustList(t, ctx, b.client, n.ID) {
		if left.Live() {
			t.Errorf("ending the session left %s running", left.Address)
		}
	}
	if stored, err := b.launcher.Store.Session(ctx, n.ID); err != nil || stored.Ended.IsZero() {
		t.Errorf("after ending: %+v, %v; want it recorded as over", stored, err)
	}
}

func TestAWorkerRunsInItsTasksWorktreeWhileItIsTheWriter(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	b := newBench(t, ctx)
	store := b.launcher.Store
	parent, err := b.launcher.Start(ctx, Request{Workspace: "w-1", Provider: "claude", Title: "Plan", Mode: "manual"})
	if err != nil {
		t.Fatal(err)
	}
	tree, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	// A delegation stores its worker before anything starts, then launches it.
	prepare := func() storage.Session {
		t.Helper()
		n, err := b.launcher.Prepare(ctx, Request{Workspace: "w-1", Provider: "codex", Title: "Port the tests", Mode: "workspace-write", Prompt: "Port the tests"})
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	first := prepare()
	if terminals, _ := b.client.List(ctx, map[string]string{terminal.LabelSession: first.ID}); len(terminals) != 0 {
		t.Fatalf("preparing a session started %d terminals", len(terminals))
	}
	if _, err := store.Session(ctx, first.ID); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("preparing a session stored it: %v", err)
	}
	task := storage.Task{ID: "task-1", Workspace: "w-1", Parent: parent.ID, Provider: "codex", Text: "Port the tests", Worktree: tree, Attempt: "attempt-1", Created: first.Created}
	if err := store.CreateDelegation(ctx, task, first, "relay/task-1"); err != nil {
		t.Fatal(err)
	}
	if err := b.launcher.Launch(ctx, first); err != nil {
		t.Fatal(err)
	}
	running := b.terminalOf(t, ctx, first.ID)
	shown := b.screen(t, ctx, running.Address, "cwd=")
	for _, part := range []string{"session=" + first.ID, "task=task-1 attempt=attempt-1", "core=" + b.launcher.Socket, "cwd=" + tree} {
		if !strings.Contains(shown, part) {
			t.Errorf("the worker was not given %q; it printed:\n%s", part, shown)
		}
	}
	if err := b.launcher.Launch(ctx, first); !errors.Is(err, ErrRunning) {
		t.Errorf("launching a worker that runs: %v, want ErrRunning", err)
	}

	// The worker dies and the task moves on to a second attempt.
	if _, err := b.client.Kill(ctx, running.Address); err != nil {
		t.Fatal(err)
	}
	second := prepare()
	if err := store.NextAttempt(ctx, "task-1", "attempt-1", "attempt-2", second); err != nil {
		t.Fatal(err)
	}
	if err := b.launcher.Launch(ctx, second); err != nil {
		t.Fatal(err)
	}
	if shown := b.screen(t, ctx, b.terminalOf(t, ctx, second.ID).Address, "cwd="); !strings.Contains(shown, "task=task-1 attempt=attempt-2") || !strings.Contains(shown, "cwd="+tree) {
		t.Errorf("the second worker printed:\n%s", shown)
	}
	// The first worker cannot be carried on beside it: the worktree has one writer.
	report := events.Event{Kind: events.SessionStarted, Provider: "codex", Session: "0199-conversation", Digest: "a"}
	if _, err := store.Record(ctx, first.ID, report, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := b.launcher.Resume(ctx, first.ID); !errors.Is(err, ErrNotWriter) {
		t.Errorf("resuming the old worker in a worktree that moved on: %v, want ErrNotWriter", err)
	}
	if left := mustList(t, ctx, b.client, first.ID); len(left) != 0 {
		t.Errorf("the old worker has %d live terminals, want none", len(left))
	}
}

func mustList(t *testing.T, ctx context.Context, c *terminal.Client, id string) []terminal.Terminal {
	t.Helper()
	found, err := c.List(ctx, map[string]string{terminal.LabelSession: id})
	if err != nil {
		t.Fatal(err)
	}
	return found
}
