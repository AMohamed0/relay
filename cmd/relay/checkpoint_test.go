package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/AMohamed0/relay/internal/storage"
)

// working stores a workspace that is a Git repository with one edited file,
// a parent session and one task with its worker, and returns the worker's
// environment.
func working(t *testing.T, ctx context.Context) (*storage.Store, map[string]string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	db := filepath.Join(t.TempDir(), "relay.db")
	t.Setenv("RELAY_DB", db)
	store, err := storage.Open(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	work, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, "parser.go"), []byte("package parser\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"add", "."}, {"commit", "-q", "-m", "start"}} {
		git := exec.CommandContext(ctx, "git", append([]string{"-C", work, "-c", "user.name=Test", "-c", "user.email=test@example.com", "-c", "commit.gpgsign=false"}, args...)...)
		if out, err := git.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	if err := os.WriteFile(filepath.Join(work, "parser.go"), []byte("package parser\n\nfunc Parse() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := store.CreateWorkspace(ctx, storage.Workspace{ID: "w-1", Name: "Work", Path: work, Created: taskTime}); err != nil {
		t.Fatal(err)
	}
	if err := store.CreateSession(ctx, storage.Session{ID: "parent", Workspace: "w-1", Provider: "claude", Title: "Plan", Mode: "manual", Created: taskTime}); err != nil {
		t.Fatal(err)
	}
	task := storage.Task{ID: "task-1", Workspace: "w-1", Parent: "parent", Provider: "codex", Text: "Review the parser", Attempt: "attempt-1", Created: taskTime}
	if err := store.CreateDelegation(ctx, task, workerSession("worker-1"), ""); err != nil {
		t.Fatal(err)
	}
	return store, map[string]string{"RELAY_SESSION": "worker-1", "RELAY_TASK": "task-1", "RELAY_ATTEMPT": "attempt-1"}
}

func TestASessionSavesListsAndShowsItsCheckpoints(t *testing.T) {
	ctx := context.Background()
	store, worker := working(t, ctx)

	if code, stdout, _ := relay(t, worker, "", "checkpoint", "list"); code != 0 || stdout != "No checkpoint was saved yet.\n" {
		t.Errorf("relay checkpoint list before the first: exit %d, %q", code, stdout)
	}
	code, stdout, stderr := relay(t, worker, "", "checkpoint", "save",
		"--decisions", "Empty input is an error.", "--tests", "go test ./parser passed", "--next", "Check very long input.")
	if code != 0 || stdout != "Saved checkpoint 1.\n" {
		t.Fatalf("relay checkpoint save: exit %d, %q, %q", code, stdout, stderr)
	}
	// One long field can be piped in.
	code, stdout, stderr = relay(t, worker, "Long input is cut at a megabyte.\nThe cut is reported.\n", "checkpoint", "save",
		"--objective", "Review the parser for missed cases", "--decisions", "-", "--next", "Write it up.")
	if code != 0 || stdout != "Saved checkpoint 2.\n" {
		t.Fatalf("relay checkpoint save with a piped field: exit %d, %q, %q", code, stdout, stderr)
	}
	saved, err := store.Checkpoints(ctx, "task-1", 0)
	if err != nil || len(saved) != 2 {
		t.Fatalf("checkpoints = %+v, %v; want two", saved, err)
	}
	// What the session did not say is the task's text, and the rest is Git's.
	if first := saved[0]; first.Session != "worker-1" || first.Objective != "Review the parser" || first.Branch != "main" || len(first.Baseline) != 40 ||
		len(first.Files) != 1 || first.Files[0].Path != "parser.go" || first.Files[0].Added != 2 ||
		first.Decisions != "Empty input is an error." || first.Tests != "go test ./parser passed" || first.Next != "Check very long input." {
		t.Errorf("the first checkpoint = %+v", first)
	}
	if second := saved[1]; second.Objective != "Review the parser for missed cases" || second.Decisions != "Long input is cut at a megabyte.\nThe cut is reported." || second.Tests != "" {
		t.Errorf("the second checkpoint = %+v", second)
	}

	code, stdout, _ = relay(t, worker, "", "checkpoint", "list")
	lines := regexp.MustCompile(`^#1 saved by codex on \d{4}-\d\d-\d\d \d\d:\d\d UTC\. Next: Check very long input\.\n` +
		`#2 saved by codex on \d{4}-\d\d-\d\d \d\d:\d\d UTC\. Next: Write it up\.\n$`)
	if code != 0 || !lines.MatchString(stdout) {
		t.Errorf("relay checkpoint list: exit %d, %q", code, stdout)
	}
	code, stdout, _ = relay(t, worker, "", "checkpoint", "show", "1")
	shown := regexp.MustCompile(`^Checkpoint 1, saved by codex on \d{4}-\d\d-\d\d \d\d:\d\d UTC\n` +
		`Objective: Review the parser\nBranch: main\nBaseline: [0-9a-f]{40}\nChanged files against the baseline:\n- modified parser\.go \(\+2 -0\)\n` +
		`Decisions: Empty input is an error\.\nTests: go test \./parser passed\nNext action: Check very long input\.\n$`)
	if code != 0 || !shown.MatchString(stdout) {
		t.Errorf("relay checkpoint show 1: exit %d, %q", code, stdout)
	}
	// Without a number, the latest is shown.
	if code, stdout, _ := relay(t, worker, "", "checkpoint", "show"); code != 0 || !strings.HasPrefix(stdout, "Checkpoint 2, saved by codex") || !strings.Contains(stdout, "Tests: none recorded\n") {
		t.Errorf("relay checkpoint show: exit %d, %q", code, stdout)
	}
	if code, _, stderr := relay(t, worker, "", "checkpoint", "show", "3"); code != 1 || !strings.Contains(stderr, "no checkpoint 3") {
		t.Errorf("showing a checkpoint that does not exist: exit %d, %q", code, stderr)
	}
	if code, _, stderr := relay(t, worker, "", "checkpoint", "save", "--decisions", "Nothing more."); code != 1 || !strings.Contains(stderr, "needs a next action") {
		t.Errorf("a checkpoint without a next action: exit %d, %q", code, stderr)
	}
	// The parent session is on other work: its own, with no checkpoint yet.
	if code, stdout, _ := relay(t, map[string]string{"RELAY_SESSION": "parent"}, "", "checkpoint", "list"); code != 0 || stdout != "No checkpoint was saved yet.\n" {
		t.Errorf("the parent's own checkpoints: exit %d, %q", code, stdout)
	}
}

func TestALateCheckpointFromAnOldAttemptIsRefused(t *testing.T) {
	ctx := context.Background()
	store, old := working(t, ctx)
	if code, _, stderr := relay(t, old, "", "checkpoint", "save", "--next", "Check very long input."); code != 0 {
		t.Fatalf("relay checkpoint save: exit %d, %q", code, stderr)
	}
	if err := store.NextAttempt(ctx, "task-1", "attempt-1", "attempt-2", workerSession("worker-2")); err != nil {
		t.Fatal(err)
	}

	code, stdout, stderr := relay(t, old, "", "checkpoint", "save", "--next", "One more thing.")
	if code != 1 || stdout != "" || !strings.Contains(stderr, "moved on to another session") || !strings.Contains(stderr, "not recorded") {
		t.Errorf("a late checkpoint: exit %d, %q, %q; want a refusal that says why", code, stdout, stderr)
	}
	if code, _, stderr := relay(t, old, "", "checkpoint", "ack", "1"); code != 1 || !strings.Contains(stderr, "moved on to another session") {
		t.Errorf("a late acknowledgement: exit %d, %q", code, stderr)
	}
	if saved, err := store.Checkpoints(ctx, "task-1", 0); err != nil || len(saved) != 1 {
		t.Errorf("checkpoints = %+v, %v; want only the one saved in time", saved, err)
	}
	// It can still read them, and is told where it stands.
	if code, stdout, _ := relay(t, old, "", "checkpoint", "list"); code != 0 || !strings.HasSuffix(stdout, "Another session holds this work now.\n") {
		t.Errorf("the old attempt's list: exit %d, %q", code, stdout)
	}
	current := map[string]string{"RELAY_SESSION": "worker-2", "RELAY_TASK": "task-1", "RELAY_ATTEMPT": "attempt-2"}
	if code, stdout, stderr := relay(t, current, "", "checkpoint", "save", "--next", "Carry on."); code != 0 || stdout != "Saved checkpoint 2.\n" {
		t.Errorf("the current attempt's checkpoint: exit %d, %q, %q", code, stdout, stderr)
	}
}

func TestASessionAcknowledgesTheCheckpointItWasHanded(t *testing.T) {
	ctx := context.Background()
	store, first := working(t, ctx)
	if code, _, stderr := relay(t, first, "", "checkpoint", "save", "--next", "Check very long input."); code != 0 {
		t.Fatalf("relay checkpoint save: exit %d, %q", code, stderr)
	}
	// The task is handed to a second session, as an approved handoff leaves it.
	handed := storage.Handoff{
		ID: "h-1", Work: "task-1", Sender: "worker-1", Receiver: "worker-2", Attempt: "attempt-2",
		Provider: "claude", Mode: "plan", Title: "Review, carried on", Text: "Carry on.", Checkpoint: 1, Created: taskTime,
	}
	if err := store.CreateHandoff(ctx, handed); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Transfer(ctx, "h-1", taskTime); err != nil {
		t.Fatal(err)
	}
	second := map[string]string{"RELAY_SESSION": "worker-2", "RELAY_TASK": "task-1", "RELAY_ATTEMPT": "attempt-2"}

	if code, stdout, _ := relay(t, second, "", "checkpoint", "list"); code != 0 ||
		!strings.HasSuffix(stdout, "Checkpoint 1 awaits this session's acknowledgement: relay checkpoint ack 1\n") {
		t.Errorf("the receiver's list: exit %d, %q", code, stdout)
	}
	code, stdout, stderr := relay(t, second, "", "checkpoint", "save", "--next", "Too soon.")
	if code != 1 || stdout != "" || !strings.Contains(stderr, "checkpoint 1") || !strings.Contains(stderr, "has not been acknowledged") {
		t.Errorf("a checkpoint before the acknowledgement: exit %d, %q, %q", code, stdout, stderr)
	}
	if code, _, stderr := relay(t, second, "", "checkpoint", "ack", "2"); code != 1 || !strings.Contains(stderr, "checkpoint 1 is") {
		t.Errorf("acknowledging another checkpoint: exit %d, %q", code, stderr)
	}
	if code, stdout, stderr := relay(t, second, "", "checkpoint", "ack", "1"); code != 0 || stdout != "Acknowledged checkpoint 1.\n" {
		t.Fatalf("relay checkpoint ack 1: exit %d, %q, %q", code, stdout, stderr)
	}
	if w, err := store.Work(ctx, "worker-2"); err != nil || w.Seen != 1 || w.Pending != 0 {
		t.Errorf("the receiver's work = %+v, %v; want checkpoint 1 seen and nothing pending", w, err)
	}
	// A session unsure of its first acknowledgement can send it again.
	if code, stdout, _ := relay(t, second, "", "checkpoint", "ack", "1"); code != 0 || stdout != "Checkpoint 1 was already acknowledged. Nothing changed.\n" {
		t.Errorf("the same acknowledgement again: exit %d, %q", code, stdout)
	}
	if code, stdout, stderr := relay(t, second, "", "checkpoint", "save", "--next", "Write it up."); code != 0 || stdout != "Saved checkpoint 2.\n" {
		t.Errorf("a checkpoint after the acknowledgement: exit %d, %q, %q", code, stdout, stderr)
	}
}

func TestCheckpointCommandsStayOutOfSessionsRelayDidNotStart(t *testing.T) {
	db := filepath.Join(t.TempDir(), "relay.db")
	t.Setenv("RELAY_DB", db)
	for name, args := range map[string][]string{
		"saving": {"checkpoint", "save", "--next", "Carry on."}, "listing": {"checkpoint", "list"}, "acknowledging": {"checkpoint", "ack", "1"},
	} {
		if code, stdout, stderr := relay(t, nil, "", args...); code != 1 || stdout != "" || !strings.Contains(stderr, "RELAY_SESSION is not set here") {
			t.Errorf("%s outside a session: exit %d, %q, %q; want a refusal", name, code, stdout, stderr)
		}
	}
	for _, args := range [][]string{
		{"checkpoint"}, {"checkpoint", "drop", "1"}, {"checkpoint", "save", "Carry on."}, {"checkpoint", "save", "--summary", "Done."},
		{"checkpoint", "save", "--decisions", "-", "--next", "-"}, {"checkpoint", "list", "--json"},
		{"checkpoint", "show", "first"}, {"checkpoint", "show", "0"}, {"checkpoint", "show", "1", "2"}, {"checkpoint", "ack"}, {"checkpoint", "ack", "nine"},
	} {
		if code, stdout, stderr := relay(t, map[string]string{"RELAY_SESSION": "relay-7"}, "", args...); code != 2 || stdout != "" || !strings.HasPrefix(stderr, "usage: relay hook <provider>") {
			t.Errorf("relay %v: exit %d, %q, %q; want the usage", args, code, stdout, stderr)
		}
	}
	if _, err := os.Stat(db); !os.IsNotExist(err) {
		t.Errorf("refused commands left a database behind (stat: %v)", err)
	}
}
