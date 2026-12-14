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
	"github.com/AMohamed0/relay/internal/storage"
	"github.com/AMohamed0/relay/internal/task"
	"github.com/AMohamed0/relay/internal/terminal"
	"github.com/AMohamed0/relay/internal/terminal/coretest"
)

// TestARealWorkerReportsWithoutThePerson delegates one small task to a real
// provider's worker, the way the window does, and waits for its result in
// the inbox. Nothing answers the worker's own prompts: a worker that stops to
// ask before it may run the report command fails the proof, and the failure
// shows what it asked.
//
// What it showed on 14 December 2026, with Claude Code 2.1.346, Codex and
// Antigravity CLI 1.5.30:
//   - A Claude Code worker that only reads reported by itself, on a Mac where
//     plan mode follows auto mode.
//   - A Claude Code worker that writes made its change, then stopped at Claude
//     Code's own prompt for the report command. Later that day Relay's
//     settings for Claude Code began to allow that one command, and the same
//     worker reported by itself. A worker that only reads then stopped once
//     at plan mode's own "Would you like to proceed?".
//   - A Codex worker stopped at Codex's "Trust this folder?" prompt in a
//     folder Codex did not know, and the core reported no status for it.
//   - An Antigravity worker did the task, then stopped at Antigravity's own
//     "Run this command?" prompt for the report command.
//
// So a real worker reports by itself only where the person's own provider
// settings let it run the report command. Relay answers none of these prompts.
//
// Each case sends one small prompt on the person's subscription, so a
// provider's cases run only when its variable names a Git folder that
// provider already trusts: RELAY_PROOF_DIR for Claude Code,
// RELAY_PROOF_CODEX_DIR for Codex and RELAY_PROOF_AGY_DIR for Antigravity.
func TestARealWorkerReportsWithoutThePerson(t *testing.T) {
	for _, c := range []struct {
		provider, program, model, folder string
		writes                           bool
		text                             string
	}{
		{"claude", "claude", "haiku", "RELAY_PROOF_DIR", false, "Read README.md and report its first line, word for word."},
		{"claude", "claude", "haiku", "RELAY_PROOF_DIR", true, "Add a file named done.txt that holds the single word done, then report that you did."},
		{"codex", "codex", "gpt-6-luna", "RELAY_PROOF_CODEX_DIR", false, "Read README.md and report its first line, word for word."},
		{"antigravity", "agy", "gemini-4-hydrogen-medium", "RELAY_PROOF_AGY_DIR", false, "Read README.md and report its first line, word for word."},
	} {
		kind := "reads"
		if c.writes {
			kind = "writes"
		}
		t.Run(c.provider+" "+kind, func(t *testing.T) {
			work := os.Getenv(c.folder)
			if work == "" {
				t.Skipf("set %s to a Git folder the provider trusts to run this proof", c.folder)
			}
			if _, err := exec.LookPath(c.program); err != nil {
				t.Skipf("%s is not installed", c.program)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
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
			created := time.Now()
			if err := store.CreateWorkspace(ctx, storage.Workspace{ID: "w-1", Name: "Work", Path: work, Created: created}); err != nil {
				t.Fatal(err)
			}
			if err := store.CreateSession(ctx, storage.Session{ID: "parent", Workspace: "w-1", Provider: "claude", Title: "Plan", Mode: "manual", Created: created}); err != nil {
				t.Fatal(err)
			}
			launcher := &session.Launcher{
				Store: store, Socket: core.Socket, Reporter: reporter, Database: database, Support: dir,
				Env:        map[string]string{"PATH": os.Getenv("PATH")},
				Executable: exec.LookPath,
			}
			tasks := &task.Tasks{Store: store, Launcher: launcher}
			sessions := &desktop.Sessions{Backend: &desktop.Backend{Store: store, Launcher: launcher, Socket: core.Socket, Emit: func(string, any) {}}}
			open, closeWindow := context.WithCancel(ctx)
			closed := make(chan error, 1)
			go func() { closed <- desktop.Watch(open, sessions) }()
			defer func() { closeWindow(); <-closed }()

			delegated, err := tasks.Delegate(ctx, task.Request{Parent: "parent", Provider: c.provider, Model: c.model, Writes: c.writes, Text: c.text})
			if err != nil {
				t.Fatal(err)
			}
			attempt, err := store.Attempt(ctx, delegated.Attempt)
			if err != nil {
				t.Fatal(err)
			}
			worker, err := store.Session(ctx, attempt.Session)
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("the worker runs in mode %q", worker.Mode)
			client := core.Dial(ctx, t)
			defer client.Close()
			defer func() {
				// The worker is this proof's own. It is stopped when the proof is over.
				if found, err := client.ListAll(context.Background(), map[string]string{terminal.LabelSession: attempt.Session}); err == nil {
					for _, one := range found {
						_, _ = client.Kill(context.Background(), one.Address)
					}
				}
			}()
			deadline := time.Now().Add(4 * time.Minute)
			for {
				inbox, err := tasks.Inbox(ctx, "parent")
				if err != nil {
					t.Fatal(err)
				}
				if len(inbox) == 1 {
					t.Logf("the worker reported %s: %q", inbox[0].Kind, inbox[0].Text)
					if inbox[0].Kind != storage.Result {
						t.Errorf("the report is a %s, want a result", inbox[0].Kind)
					}
					return
				}
				found, err := client.ListAll(ctx, map[string]string{terminal.LabelSession: attempt.Session})
				if err != nil || len(found) != 1 {
					t.Fatalf("the worker has %d terminals, %v; want 1", len(found), err)
				}
				screen := func() string {
					read, err := client.Read(ctx, found[0].Address)
					if err != nil {
						return "unreadable: " + err.Error()
					}
					return strings.TrimSpace(read.Text)
				}
				if status := found[0].Status; status != nil && status.State == "blocked" {
					// Give a prompt that clears by itself a moment, then look again.
					time.Sleep(3 * time.Second)
					again, err := client.Get(ctx, found[0].Address)
					if err == nil && again.Status != nil && again.Status.State == "blocked" {
						t.Fatalf("the worker stopped to ask the person (%s) and did not report. Its screen:\n%s", again.Status.Kind, screen())
					}
				}
				if !found[0].Live() {
					t.Fatalf("the worker's program ended without a report. Its screen:\n%s", screen())
				}
				if time.Now().After(deadline) {
					t.Fatalf("the worker never reported; status %+v. Its screen:\n%s", found[0].Status, screen())
				}
				time.Sleep(500 * time.Millisecond)
			}
		})
	}
}
