// Package delegation proves milestone 3 end to end against a real core: one
// task is delegated, its worker is told how to report by its first message
// alone, the window closes, the worker reports through the relay command,
// and reopening finds exactly one inbox item.
package delegation

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/AMohamed0/relay/internal/desktop"
	"github.com/AMohamed0/relay/internal/session"
	"github.com/AMohamed0/relay/internal/session/sessiontest"
	"github.com/AMohamed0/relay/internal/storage"
	"github.com/AMohamed0/relay/internal/task"
	"github.com/AMohamed0/relay/internal/terminal"
	"github.com/AMohamed0/relay/internal/terminal/coretest"
)

// worker takes a provider's place, so no subscription is used. It reports its
// status to the core as the real providers do. It knows nothing about Relay:
// when a message names a command to report a result with, it waits for the
// gate file, then runs that command as it was typed, twice.
const worker = `#!/bin/sh
say() { printf '\033]7501;state=%s\033\\' "$1"; }
say idle
while IFS= read -r line; do
  case "$line" in
    *" task complete "*)
      say working
      while [ ! -e "$GATE" ]; do sleep 0.1; done
      eval "${line%% task complete*} task complete 'The parser misses empty input.'"
      eval "${line%% task complete*} task complete 'The parser misses empty input.'"
      echo reported
      say idle;;
  esac
done
`

func TestOneDelegationBringsBackOneResult(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	core := coretest.Start(t)
	dir := t.TempDir()
	reporter := filepath.Join(dir, "relay")
	if out, err := exec.CommandContext(ctx, "go", "build", "-o", reporter, "github.com/AMohamed0/relay/cmd/relay").CombinedOutput(); err != nil {
		t.Fatalf("build relay: %v\n%s", err, out)
	}
	database := filepath.Join(dir, "relay.db")
	store, err := storage.Open(ctx, database)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	bin := filepath.Join(dir, "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "codex"), []byte(worker), 0o755); err != nil {
		t.Fatal(err)
	}
	work, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	created := time.UnixMilli(1_797_165_000_000)
	if err := store.CreateWorkspace(ctx, storage.Workspace{ID: "w-1", Name: "Work", Path: work, Created: created}); err != nil {
		t.Fatal(err)
	}
	if err := store.CreateSession(ctx, storage.Session{ID: "parent", Workspace: "w-1", Provider: "claude", Title: "Plan", Mode: "manual", Created: created}); err != nil {
		t.Fatal(err)
	}
	gate := filepath.Join(dir, "window-closed")
	launcher := &session.Launcher{
		Host:  sessiontest.Direct,
		Store: store, Socket: core.Socket, Reporter: reporter, Database: database, Support: dir,
		Env:        map[string]string{"GATE": gate},
		Executable: func(name string) (string, error) { return filepath.Join(bin, name), nil },
	}
	tasks := &task.Tasks{Store: store, Launcher: launcher}

	// The window is open: it follows the core and types each first message once.
	sessions := &desktop.Sessions{Backend: &desktop.Backend{
		Store: store, Launcher: launcher, Socket: core.Socket, Emit: func(string, any) {},
	}}
	open, closeWindow := context.WithCancel(ctx)
	closed := make(chan error, 1)
	go func() { closed <- desktop.Watch(open, sessions) }()

	delegated, err := tasks.Delegate(ctx, task.Request{Parent: "parent", Provider: "codex", Text: "Review the parser."})
	if err != nil {
		closeWindow()
		t.Fatal(err)
	}
	attempt, err := store.Attempt(ctx, delegated.Attempt)
	if err != nil {
		closeWindow()
		t.Fatal(err)
	}
	client := core.Dial(ctx, t)
	defer client.Close()
	// until waits for the worker's terminal to settle a question.
	until := func(what string, done func(terminal.Terminal, string) bool) {
		t.Helper()
		deadline := time.Now().Add(30 * time.Second)
		for {
			found, err := client.ListAll(ctx, map[string]string{terminal.LabelSession: attempt.Session})
			if err != nil || len(found) != 1 {
				t.Fatalf("the worker has %d terminals, %v; want 1", len(found), err)
			}
			read, err := client.Read(ctx, found[0].Address)
			if err != nil {
				t.Fatal(err)
			}
			if done(found[0], read.Text) {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("the worker never %s; status %+v, screen:\n%s", what, found[0].Status, read.Text)
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
	// The worker got its first message and works on it. Then the parent's
	// turn is over and the window closes.
	until("started on its task", func(now terminal.Terminal, _ string) bool {
		return now.Status != nil && now.Status.State == "working"
	})
	closeWindow()
	<-closed
	if n, err := store.Session(ctx, attempt.Session); err != nil || n.Prompt != "" {
		t.Fatalf("the worker's first message = %q, %v; want it delivered", n.Prompt, err)
	}
	if inbox, err := tasks.Inbox(ctx, "parent"); err != nil || len(inbox) != 0 {
		t.Fatalf("inbox = %+v, %v; want nothing before the worker reports", inbox, err)
	}

	// With nothing of Relay's running, the worker reports twice.
	if err := os.WriteFile(gate, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	until("reported", func(_ terminal.Terminal, screen string) bool { return strings.Contains(screen, "reported") })

	// Reopening reconciles and reads the inbox: one item for the task.
	reopened, err := storage.Open(ctx, database)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	again := &task.Tasks{Store: reopened, Launcher: launcher}
	if err := again.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	inbox, err := again.Inbox(ctx, "parent")
	if err != nil || len(inbox) != 1 {
		t.Fatalf("inbox = %+v, %v; want exactly one item", inbox, err)
	}
	if got := inbox[0]; got.Task != delegated.ID || got.Attempt != attempt.ID || got.Kind != storage.Result || got.Text != "The parser misses empty input." || !got.Read.IsZero() {
		t.Errorf("the item = %+v, want the task's unread result", got)
	}
	if now, err := reopened.Task(ctx, delegated.ID); err != nil || now.State != storage.TaskCompleted {
		t.Errorf("task = %+v, %v; want it completed", now, err)
	}
	// The worker was typed to once, and is still there to be taken over.
	until("stayed alive", func(now terminal.Terminal, screen string) bool {
		if count := strings.Count(screen, "Relay gave you this task"); count != 1 {
			t.Errorf("the worker was typed to %d times, want once; screen:\n%s", count, screen)
		}
		return now.Live()
	})
}
