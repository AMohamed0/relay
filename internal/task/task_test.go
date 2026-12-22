package task

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/AMohamed0/relay/internal/session"
	"github.com/AMohamed0/relay/internal/session/sessiontest"
	"github.com/AMohamed0/relay/internal/storage"
	"github.com/AMohamed0/relay/internal/terminal"
	"github.com/AMohamed0/relay/internal/terminal/coretest"
)

// standIn takes a provider's place: it prints what it was started with and
// then waits, so no subscription is used.
const standIn = "#!/bin/sh\necho \"session=$RELAY_SESSION task=$RELAY_TASK attempt=$RELAY_ATTEMPT\"\necho \"cwd=$(pwd)\"\nsleep 600\n"

// bench is a set of tasks on a throwaway core, with one workspace that is a
// Git repository and a parent session in it.
type bench struct {
	tasks     *Tasks
	store     *storage.Store
	client    *terminal.Client
	workspace storage.Workspace
	parent    storage.Session
	bin       string
	git       string
}

func newBench(t *testing.T, ctx context.Context) *bench {
	t.Helper()
	program, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git is not installed")
	}
	core := coretest.Start(t)
	dir := t.TempDir()
	store, err := storage.Open(ctx, filepath.Join(dir, "relay.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	b := &bench{store: store, bin: filepath.Join(dir, "bin"), git: program}
	if err := os.MkdirAll(b.bin, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"claude", "codex", "agy"} {
		b.install(t, name)
	}
	work, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	b.run(t, work, "init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(work, "parser.go"), []byte("package parser\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	b.run(t, work, "add", ".")
	b.run(t, work, "commit", "-q", "-m", "start")
	b.workspace = storage.Workspace{ID: "w-1", Name: "Work", Path: work, Created: time.UnixMilli(1_797_165_000_000)}
	if err := store.CreateWorkspace(ctx, b.workspace); err != nil {
		t.Fatal(err)
	}
	b.parent = storage.Session{ID: "parent", Workspace: "w-1", Provider: "claude", Title: "Plan", Mode: "manual", Created: b.workspace.Created}
	if err := store.CreateSession(ctx, b.parent); err != nil {
		t.Fatal(err)
	}
	b.tasks = &Tasks{Store: store, Launcher: &session.Launcher{
		Host:  sessiontest.Direct,
		Store: store, Socket: core.Socket,
		Reporter: "/Applications/Relay.app/Contents/Helpers/relay", Database: filepath.Join(dir, "relay.db"),
		Support: filepath.Join(dir, "support"),
		Executable: func(name string) (string, error) {
			if name == "git" {
				return program, nil
			}
			return filepath.Join(b.bin, name), nil
		},
	}}
	b.client = core.Dial(ctx, t)
	t.Cleanup(func() { b.client.Close() })
	return b
}

// install puts a provider's stand-in where the launcher looks for it.
func (b *bench) install(t *testing.T, name string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(b.bin, name), []byte(standIn), 0o755); err != nil {
		t.Fatal(err)
	}
}

// run runs a Git command while a test sets up or inspects a repository.
func (b *bench) run(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command(b.git, append([]string{"-C", dir, "-c", "user.name=Test", "-c", "user.email=test@example.com", "-c", "commit.gpgsign=false"}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// live returns the live terminals of a session.
func (b *bench) live(t *testing.T, ctx context.Context, id string) []terminal.Terminal {
	t.Helper()
	found, err := b.client.List(ctx, map[string]string{terminal.LabelSession: id})
	if err != nil {
		t.Fatal(err)
	}
	return found
}

// worker returns the session and the one live terminal of a task's current attempt.
func (b *bench) worker(t *testing.T, ctx context.Context, task storage.Task) (storage.Attempt, terminal.Terminal) {
	t.Helper()
	attempt, err := b.store.Attempt(ctx, task.Attempt)
	if err != nil {
		t.Fatal(err)
	}
	found := b.live(t, ctx, attempt.Session)
	if len(found) != 1 {
		t.Fatalf("the worker of task %s has %d live terminals, want 1", task.ID, len(found))
	}
	return attempt, found[0]
}

// screen waits for a terminal's program to print want.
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

// nothingStarted checks that a refused delegation left no task, no session
// and no terminal behind.
func (b *bench) nothingStarted(t *testing.T, ctx context.Context) {
	t.Helper()
	if sessions, err := b.store.Sessions(ctx); err != nil || len(sessions) != 1 {
		t.Errorf("sessions = %+v, %v; want only the parent", sessions, err)
	}
	if terminals, err := b.client.List(ctx, nil); err != nil || len(terminals) != 0 {
		t.Errorf("%d terminals run, %v; want none", len(terminals), err)
	}
	if inbox, err := b.tasks.Inbox(ctx, ""); err != nil || len(inbox) != 0 {
		t.Errorf("inbox = %+v, %v; want it empty", inbox, err)
	}
}

func TestDelegatingStoresTheTaskAndStartsItsWorker(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	b := newBench(t, ctx)

	task, err := b.tasks.Delegate(ctx, Request{Parent: "parent", Provider: "codex", Text: "  Review the parser for missed cases.\nList them.  "})
	if err != nil {
		t.Fatal(err)
	}
	if task.Parent != "parent" || task.Workspace != "w-1" || task.Provider != "codex" || task.Text != "Review the parser for missed cases.\nList them." ||
		task.Worktree != "" || task.State != storage.TaskRunning {
		t.Fatalf("task = %+v", task)
	}
	attempt, running := b.worker(t, ctx, task)
	if attempt.Task != task.ID || attempt.State != storage.AttemptRunning {
		t.Errorf("attempt = %+v, want it running for the task", attempt)
	}
	// The worker is a session of its own, and its first message tells it how to report.
	worker, err := b.store.Session(ctx, attempt.Session)
	if err != nil || worker.Provider != "codex" || worker.Title != "Review the parser for missed cases." || worker.Mode != "read-only" ||
		worker.Prompt != Brief(b.tasks.Launcher.Reporter, task.Text, false) {
		t.Errorf("worker = %+v, %v", worker, err)
	}
	// A task that only reads runs in the workspace folder, in the provider's read-only mode.
	if running.Cwd != b.workspace.Path || !slices.Contains(running.Argv, "read-only") {
		t.Errorf("the worker runs %q in %s, want a read-only Codex in %s", running.Argv, running.Cwd, b.workspace.Path)
	}
	shown := b.screen(t, ctx, running.Address, "cwd=")
	if want := "session=" + worker.ID + " task=" + task.ID + " attempt=" + attempt.ID; !strings.Contains(shown, want) {
		t.Errorf("the worker was not told %q; it printed:\n%s", want, shown)
	}
	// What the request says about the session is kept.
	named, err := b.tasks.Delegate(ctx, Request{Parent: "parent", Provider: "claude", Text: "Check the docs", Title: "Docs", Model: "haiku", Mode: "manual", Effort: "high"})
	if err != nil {
		t.Fatal(err)
	}
	second, _ := b.worker(t, ctx, named)
	if n, err := b.store.Session(ctx, second.Session); err != nil || n.Title != "Docs" || n.Model != "haiku" || n.Mode != "manual" || n.Effort != "high" {
		t.Errorf("the second worker = %+v, %v", n, err)
	}
}

func TestDelegatingRefusesWhatItCannotStart(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	b := newBench(t, ctx)
	for name, r := range map[string]Request{
		"no text":          {Parent: "parent", Provider: "codex", Text: " \n "},
		"no such parent":   {Parent: "nobody", Provider: "codex", Text: "Review"},
		"no such provider": {Parent: "parent", Provider: "copilot", Text: "Review"},
		"a mode that removes the provider's checks": {Parent: "parent", Provider: "claude", Text: "Review", Mode: "bypassPermissions"},
		"full access for Codex":                     {Parent: "parent", Provider: "codex", Text: "Review", Writes: true, Mode: "danger-full-access"},
	} {
		if _, err := b.tasks.Delegate(ctx, r); err == nil {
			t.Errorf("%s: the task was delegated", name)
		}
	}
	b.nothingStarted(t, ctx)
}

// A worker that only reads runs in the workspace folder itself. Whatever
// asked for it, it is never started, or put to the person as "read only", in
// a mode that would let it change files there without asking.
func TestAReadOnlyDelegationCannotBeGivenAModeThatEdits(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	b := newBench(t, ctx)
	for name, r := range map[string]Request{
		"Claude Code accepting edits": {Parent: "parent", Provider: "claude", Text: "Review", Mode: "acceptEdits"},
		"Claude Code in auto":         {Parent: "parent", Provider: "claude", Text: "Review", Mode: "auto"},
		"Codex writing":               {Parent: "parent", Provider: "codex", Text: "Review", Mode: "workspace-write"},
		"Antigravity accepting edits": {Parent: "parent", Provider: "antigravity", Text: "Review", Mode: "accept-edits"},
		"Antigravity in auto":         {Parent: "parent", Provider: "antigravity", Text: "Review", Mode: "auto"},
	} {
		if _, err := b.tasks.Delegate(ctx, r); !errors.Is(err, ErrMode) {
			t.Errorf("%s: delegating gave %v, want ErrMode", name, err)
		}
		if _, err := b.tasks.Propose(ctx, r); !errors.Is(err, ErrMode) {
			t.Errorf("%s: proposing gave %v, want ErrMode", name, err)
		}
	}
	b.nothingStarted(t, ctx)
	if waiting, err := b.store.Proposals(ctx); err != nil || len(waiting) != 0 {
		t.Errorf("proposals = %+v, %v; want none waiting", waiting, err)
	}
	// A mode that asks before each change is still a way to read.
	for _, r := range []Request{
		{Parent: "parent", Provider: "claude", Text: "Review", Mode: "manual"},
		{Parent: "parent", Provider: "codex", Text: "Review", Mode: "read-only"},
	} {
		if _, err := r.mode(); err != nil {
			t.Errorf("%s in %s: %v", r.Provider, r.Mode, err)
		}
	}
}

func TestAWritingTaskGetsAWorktreeOfItsOwn(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	b := newBench(t, ctx)

	task, err := b.tasks.Delegate(ctx, Request{Parent: "parent", Provider: "claude", Text: "Port the tests", Writes: true})
	if err != nil {
		t.Fatal(err)
	}
	support, err := filepath.EvalSymlinks(b.tasks.Launcher.Support)
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(support, "worktrees", "w-1", task.ID); task.Worktree != want {
		t.Fatalf("worktree = %s, want %s", task.Worktree, want)
	}
	attempt, running := b.worker(t, ctx, task)
	tree, err := b.store.Worktree(ctx, task.Worktree)
	if err != nil || tree.Writer != attempt.Session || tree.Branch != "relay/"+task.ID || tree.Workspace != "w-1" {
		t.Errorf("worktree = %+v, %v; want it owned by the worker", tree, err)
	}
	// It records the commit it was made from, so its changes are only its own.
	if head := b.run(t, b.workspace.Path, "rev-parse", "HEAD"); tree.Base != head {
		t.Errorf("worktree base = %q, want the workspace's commit %s", tree.Base, head)
	}
	// The folder is a real worktree of the workspace, on the task's own branch.
	if branch := b.run(t, task.Worktree, "symbolic-ref", "--short", "HEAD"); branch != "relay/"+task.ID {
		t.Errorf("the worktree is on %s, want relay/%s", branch, task.ID)
	}
	if _, err := os.Stat(filepath.Join(task.Worktree, "parser.go")); err != nil {
		t.Errorf("the worktree lacks the workspace's files: %v", err)
	}
	if branch := b.run(t, b.workspace.Path, "symbolic-ref", "--short", "HEAD"); branch != "main" {
		t.Errorf("the workspace moved to %s, want it left on main", branch)
	}
	if running.Cwd != task.Worktree || !slices.Contains(running.Argv, "acceptEdits") {
		t.Errorf("the worker runs %q in %s, want an editing Claude Code in %s", running.Argv, running.Cwd, task.Worktree)
	}
	if n, err := b.store.Session(ctx, attempt.Session); err != nil || n.Prompt != Brief(b.tasks.Launcher.Reporter, "Port the tests", true) {
		t.Errorf("the worker's first message = %q, %v", n.Prompt, err)
	}

	// A second writer beside it gets a folder and a branch of its own.
	other, err := b.tasks.Delegate(ctx, Request{Parent: "parent", Provider: "codex", Text: "Fix the lexer", Writes: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, beside := b.worker(t, ctx, other); other.Worktree == task.Worktree || beside.Cwd != other.Worktree || beside.Cwd == running.Cwd {
		t.Errorf("the second writer runs in %s; the first in %s", beside.Cwd, running.Cwd)
	}
}

func TestAWritingTaskNeedsAGitRepository(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	b := newBench(t, ctx)
	plain, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := b.store.CreateWorkspace(ctx, storage.Workspace{ID: "w-2", Name: "Notes", Path: plain, Created: b.workspace.Created}); err != nil {
		t.Fatal(err)
	}
	notes := storage.Session{ID: "notes", Workspace: "w-2", Provider: "claude", Title: "Notes", Mode: "manual", Created: b.workspace.Created}
	if err := b.store.CreateSession(ctx, notes); err != nil {
		t.Fatal(err)
	}

	_, err = b.tasks.Delegate(ctx, Request{Parent: "notes", Provider: "codex", Text: "Tidy the notes", Writes: true})
	if !errors.Is(err, ErrNoRepository) || !strings.Contains(err.Error(), "not a Git repository") {
		t.Fatalf("a writing task outside a repository: %v, want ErrNoRepository", err)
	}
	if sessions, err := b.store.Sessions(ctx); err != nil || len(sessions) != 2 {
		t.Errorf("sessions = %+v, %v; want only the two parents", sessions, err)
	}
	if terminals, _ := b.client.List(ctx, nil); len(terminals) != 0 {
		t.Errorf("the refusal left %d terminals", len(terminals))
	}
	// The same task can still be done there without writing.
	task, err := b.tasks.Delegate(ctx, Request{Parent: "notes", Provider: "codex", Text: "Read the notes"})
	if err != nil {
		t.Fatal(err)
	}
	if _, running := b.worker(t, ctx, task); running.Cwd != plain {
		t.Errorf("the reader runs in %s, want %s", running.Cwd, plain)
	}
}

func TestADelegatedSessionCannotDelegate(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	b := newBench(t, ctx)
	task, err := b.tasks.Delegate(ctx, Request{Parent: "parent", Provider: "codex", Text: "Review the parser"})
	if err != nil {
		t.Fatal(err)
	}
	attempt, _ := b.worker(t, ctx, task)

	for _, writes := range []bool{false, true} {
		if _, err := b.tasks.Delegate(ctx, Request{Parent: attempt.Session, Provider: "claude", Text: "Do my work for me", Writes: writes}); !errors.Is(err, ErrNested) {
			t.Errorf("a worker delegating (writes %v): %v, want ErrNested", writes, err)
		}
	}
	if sessions, err := b.store.Sessions(ctx); err != nil || len(sessions) != 2 {
		t.Errorf("sessions = %+v, %v; want the parent and its one worker", sessions, err)
	}
	if terminals, _ := b.client.List(ctx, nil); len(terminals) != 1 {
		t.Errorf("%d terminals run, want the one worker", len(terminals))
	}
}

func TestRetryNeverGivesATaskTwoWorkers(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	b := newBench(t, ctx)
	task, err := b.tasks.Delegate(ctx, Request{Parent: "parent", Provider: "codex", Text: "Port the tests", Writes: true})
	if err != nil {
		t.Fatal(err)
	}
	first, running := b.worker(t, ctx, task)
	old := Worker{Session: first.Session, Task: task.ID, Attempt: first.ID}

	// While the worker runs, the task cannot be given another.
	if _, err := b.tasks.Retry(ctx, task.ID); !errors.Is(err, ErrRunning) {
		t.Fatalf("retrying a task whose worker runs: %v, want ErrRunning", err)
	}
	if now, err := b.store.Task(ctx, task.ID); err != nil || now.Attempt != first.ID {
		t.Fatalf("task = %+v, %v; want it still on its first attempt", now, err)
	}
	if _, _, err := b.tasks.Fail(ctx, old, "The tests do not build."); err != nil {
		t.Fatal(err)
	}
	if _, err := b.client.Kill(ctx, running.Address); err != nil {
		t.Fatal(err)
	}

	// Two retries at once make one new attempt between them.
	var wg sync.WaitGroup
	outcomes := make(chan error, 2)
	for range 2 {
		wg.Go(func() {
			_, err := b.tasks.Retry(ctx, task.ID)
			outcomes <- err
		})
	}
	wg.Wait()
	close(outcomes)
	made := 0
	for err := range outcomes {
		switch {
		case err == nil:
			made++
		case !errors.Is(err, storage.ErrStale) && !errors.Is(err, ErrRunning):
			t.Errorf("the retry that lost: %v, want ErrStale or ErrRunning", err)
		}
	}
	if made != 1 {
		t.Fatalf("%d of two retries at once made an attempt, want 1", made)
	}
	retried, err := b.store.Task(ctx, task.ID)
	if err != nil || retried.Attempt == first.ID || retried.State != storage.TaskRunning || retried.Worktree != task.Worktree {
		t.Fatalf("task = %+v, %v; want it running on a new attempt in the same worktree", retried, err)
	}
	second, again := b.worker(t, ctx, retried)
	if again.Cwd != task.Worktree || second.Session == first.Session {
		t.Errorf("the new worker %s runs in %s, want a new session in %s", second.Session, again.Cwd, task.Worktree)
	}
	if tree, err := b.store.Worktree(ctx, task.Worktree); err != nil || tree.Writer != second.Session {
		t.Errorf("worktree = %+v, %v; want the new worker its writer", tree, err)
	}
	// One live program works on the task, whoever asks the core.
	all, err := b.client.List(ctx, nil)
	if err != nil || len(all) != 1 || all[0].Address != again.Address {
		t.Errorf("%d terminals run, %v; want only the new worker", len(all), err)
	}
	if n, err := b.store.Session(ctx, second.Session); err != nil || n.Prompt != Brief(b.tasks.Launcher.Reporter, "Port the tests", true) || n.Mode != "workspace-write" {
		t.Errorf("the new worker = %+v, %v; want the same brief and mode", n, err)
	}

	// The first worker reports late. Its attempt is no longer the task's.
	if _, _, err := b.tasks.Complete(ctx, old, "Fixed after all."); !errors.Is(err, storage.ErrStale) {
		t.Errorf("a late report from the old attempt: %v, want ErrStale", err)
	}
	if _, stored, err := b.tasks.Complete(ctx, Worker{Session: second.Session, Task: task.ID, Attempt: second.ID}, "Ported."); err != nil || !stored {
		t.Fatalf("the new attempt's result: stored %v, %v", stored, err)
	}
	inbox, err := b.tasks.Inbox(ctx, "parent")
	if err != nil || len(inbox) != 2 || inbox[0].Kind != storage.Failure || inbox[1].Kind != storage.Result || inbox[1].Text != "Ported." {
		t.Errorf("inbox = %+v, %v; want the first attempt's failure, then the result", inbox, err)
	}
	// A task with its result is not tried again, running worker or not.
	if _, err := b.tasks.Retry(ctx, task.ID); !errors.Is(err, storage.ErrClosed) {
		t.Errorf("retrying a completed task: %v, want ErrClosed", err)
	}
}

func TestReconcileSettlesALaunchThatWasCutShort(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	b := newBench(t, ctx)
	// stored puts a delegation in the database the way Delegate does, and
	// stops where a crash would: before the worker is known to run.
	stored := func(id string) (storage.Task, storage.Session) {
		t.Helper()
		worker, err := b.tasks.Launcher.Prepare(ctx, session.Request{Workspace: "w-1", Provider: "codex", Title: id, Mode: "read-only", Prompt: "Review"})
		if err != nil {
			t.Fatal(err)
		}
		task := storage.Task{ID: id, Workspace: "w-1", Parent: "parent", Provider: "codex", Text: "Review", Attempt: id + "-attempt", Created: worker.Created}
		if err := b.store.CreateDelegation(ctx, task, worker, ""); err != nil {
			t.Fatal(err)
		}
		return task, worker
	}
	// Relay died before one worker was started, and just after the other was.
	lost, never := stored("lost")
	kept, survivor := stored("kept")
	if err := b.tasks.Launcher.Launch(ctx, survivor); err != nil {
		t.Fatal(err)
	}

	if err := b.tasks.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	if attempt, err := b.store.Attempt(ctx, lost.Attempt); err != nil || attempt.State != storage.AttemptNotStarted {
		t.Errorf("the attempt that never started = %+v, %v", attempt, err)
	}
	if n, err := b.store.Session(ctx, never.ID); err != nil || n.Ended.IsZero() {
		t.Errorf("its session = %+v, %v; want it ended", n, err)
	}
	if task, err := b.store.Task(ctx, "lost"); err != nil || task.State != storage.TaskQueued {
		t.Errorf("its task = %+v, %v; want it still queued", task, err)
	}
	if attempt, err := b.store.Attempt(ctx, kept.Attempt); err != nil || attempt.State != storage.AttemptRunning {
		t.Errorf("the attempt whose worker runs = %+v, %v; want it adopted", attempt, err)
	}
	if task, err := b.store.Task(ctx, "kept"); err != nil || task.State != storage.TaskRunning {
		t.Errorf("its task = %+v, %v; want it running", task, err)
	}
	if uncertain, err := b.store.Launching(ctx); err != nil || len(uncertain) != 0 {
		t.Errorf("launching = %+v, %v; want nothing left uncertain", uncertain, err)
	}
	// Settling a second time changes nothing.
	if err := b.tasks.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}

	// The adopted worker is the task's only one: a retry is refused.
	if _, err := b.tasks.Retry(ctx, "kept"); !errors.Is(err, ErrRunning) {
		t.Errorf("retrying the adopted task: %v, want ErrRunning", err)
	}
	// The task whose worker never started gets one now.
	retried, err := b.tasks.Retry(ctx, "lost")
	if err != nil || retried.State != storage.TaskRunning || retried.Attempt == lost.Attempt {
		t.Fatalf("retried = %+v, %v; want it running on a new attempt", retried, err)
	}
	b.worker(t, ctx, retried)
	if len(b.live(t, ctx, never.ID)) != 0 || len(b.live(t, ctx, survivor.ID)) != 1 {
		t.Error("the retry started the session that never ran, or disturbed the other task's worker")
	}
	if terminals, _ := b.client.List(ctx, nil); len(terminals) != 2 {
		t.Errorf("%d terminals run, want one per task", len(terminals))
	}
}

func TestRetryReconcilesALaunchNothingSettledYet(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	b := newBench(t, ctx)
	worker, err := b.tasks.Launcher.Prepare(ctx, session.Request{Workspace: "w-1", Provider: "codex", Title: "Review", Mode: "read-only", Prompt: "Review"})
	if err != nil {
		t.Fatal(err)
	}
	task := storage.Task{ID: "task-1", Workspace: "w-1", Parent: "parent", Provider: "codex", Text: "Review", Attempt: "attempt-1", Created: worker.Created}
	if err := b.store.CreateDelegation(ctx, task, worker, ""); err != nil {
		t.Fatal(err)
	}
	// Relay died after the worker started and before saying so.
	if err := b.tasks.Launcher.Launch(ctx, worker); err != nil {
		t.Fatal(err)
	}

	if _, err := b.tasks.Retry(ctx, "task-1"); !errors.Is(err, ErrRunning) {
		t.Fatalf("retrying over a worker nobody recorded: %v, want ErrRunning", err)
	}
	if attempt, err := b.store.Attempt(ctx, "attempt-1"); err != nil || attempt.State != storage.AttemptRunning {
		t.Errorf("attempt = %+v, %v; want it adopted", attempt, err)
	}
	if terminals, _ := b.client.List(ctx, nil); len(terminals) != 1 {
		t.Errorf("%d terminals run, want the one worker", len(terminals))
	}
}

func TestAWorkerThatCannotStartLeavesATaskToRetry(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	b := newBench(t, ctx)
	// Codex has gone missing since the launcher looked for it.
	if err := os.Remove(filepath.Join(b.bin, "codex")); err != nil {
		t.Fatal(err)
	}

	_, err := b.tasks.Delegate(ctx, Request{Parent: "parent", Provider: "codex", Text: "Port the tests", Writes: true})
	if !terminal.IsKind(err, "spawn_failed") {
		t.Fatalf("a worker whose program is missing: %v, want the core's refusal", err)
	}
	if terminals, _ := b.client.List(ctx, nil); len(terminals) != 0 {
		t.Fatalf("the failed launch left %d terminals", len(terminals))
	}
	// The task is stored, and its attempt is known not to have started.
	sessions, err := b.store.Sessions(ctx)
	if err != nil || len(sessions) != 2 {
		t.Fatalf("sessions = %+v, %v; want the parent and the worker that never ran", sessions, err)
	}
	attempt, err := b.store.WorkerAttempt(ctx, sessions[1].ID)
	if err != nil || attempt.State != storage.AttemptNotStarted || sessions[1].Ended.IsZero() {
		t.Fatalf("attempt = %+v, %v, session = %+v; want it not started and its session ended", attempt, err, sessions[1])
	}
	task, err := b.store.Task(ctx, attempt.Task)
	if err != nil || task.State != storage.TaskQueued {
		t.Fatalf("task = %+v, %v; want it still queued", task, err)
	}

	// Once Codex is back, the same task starts in the worktree it already has.
	b.install(t, "codex")
	retried, err := b.tasks.Retry(ctx, task.ID)
	if err != nil || retried.State != storage.TaskRunning || retried.Worktree != task.Worktree {
		t.Fatalf("retried = %+v, %v; want it running in the same worktree", retried, err)
	}
	second, running := b.worker(t, ctx, retried)
	if running.Cwd != task.Worktree || second.ID == attempt.ID {
		t.Errorf("attempt %s runs in %s, want a new attempt in %s", second.ID, running.Cwd, task.Worktree)
	}
	if tree, err := b.store.Worktree(ctx, task.Worktree); err != nil || tree.Writer != second.Session {
		t.Errorf("worktree = %+v, %v; want the new worker its writer", tree, err)
	}
	if listed := b.run(t, b.workspace.Path, "worktree", "list", "--porcelain"); strings.Count(listed, "worktree ") != 2 {
		t.Errorf("the workspace has these worktrees, want its own and the task's:\n%s", listed)
	}
}

// The person can change a worker's mode while it runs. That is for that worker:
// the next one starts only in a mode a worker may be started in.
func TestARetryDoesNotCarryOnAModeAWorkerMayNotStartIn(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	b := newBench(t, ctx)
	for name, c := range map[string]struct {
		writes        bool
		changed, want string
	}{
		"reading, set to edit":           {changed: "workspace-write", want: "read-only"},
		"writing, set to skip checks":    {writes: true, changed: "danger-full-access", want: "workspace-write"},
		"writing, set to ask more often": {writes: true, changed: "read-only", want: "read-only"},
	} {
		t.Run(name, func(t *testing.T) {
			task, err := b.tasks.Delegate(ctx, Request{Parent: "parent", Provider: "codex", Text: "Port the tests", Writes: c.writes})
			if err != nil {
				t.Fatal(err)
			}
			first, running := b.worker(t, ctx, task)
			if _, err := b.store.KeepSettings(ctx, first.Session, c.changed, "", ""); err != nil {
				t.Fatal(err)
			}
			if _, _, err := b.tasks.Fail(ctx, Worker{Session: first.Session, Task: task.ID, Attempt: first.ID}, "The tests do not build."); err != nil {
				t.Fatal(err)
			}
			if _, err := b.client.Kill(ctx, running.Address); err != nil {
				t.Fatal(err)
			}
			retried, err := b.tasks.Retry(ctx, task.ID)
			if err != nil {
				t.Fatal(err)
			}
			second, _ := b.worker(t, ctx, retried)
			if n, err := b.store.Session(ctx, second.Session); err != nil || n.Mode != c.want {
				t.Errorf("the new worker = %+v, %v; want it in %s", n, err, c.want)
			}
		})
	}
}

func TestReportsNeedTextAndInboxItemsCanBeRead(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	b := newBench(t, ctx)
	task, err := b.tasks.Delegate(ctx, Request{Parent: "parent", Provider: "antigravity", Text: "Review the parser"})
	if err != nil {
		t.Fatal(err)
	}
	attempt, _ := b.worker(t, ctx, task)
	worker := Worker{Session: attempt.Session, Task: task.ID, Attempt: attempt.ID}

	if _, _, err := b.tasks.Block(ctx, worker, "  \n"); !errors.Is(err, ErrNoText) {
		t.Errorf("a question without words: %v, want ErrNoText", err)
	}
	asked, stored, err := b.tasks.Block(ctx, worker, " Which dialect? ")
	if err != nil || !stored || asked.Kind != storage.Question || asked.Text != "Which dialect?" {
		t.Fatalf("question = %+v, stored %v, %v", asked, stored, err)
	}
	if now, err := b.store.Task(ctx, task.ID); err != nil || now.State != storage.TaskAwaitingInput {
		t.Errorf("task = %+v, %v; want it awaiting input", now, err)
	}
	if err := b.tasks.MarkRead(ctx, asked.ID); err != nil {
		t.Fatal(err)
	}
	inbox, err := b.tasks.Inbox(ctx, "parent")
	if err != nil || len(inbox) != 1 || inbox[0].ID != asked.ID || inbox[0].Read.IsZero() {
		t.Errorf("inbox = %+v, %v; want the question, read", inbox, err)
	}
	// Relay typed nothing to the worker along the way: its first message
	// still waits for the provider to say it is ready.
	if n, err := b.store.Session(ctx, attempt.Session); err != nil || n.Prompt == "" {
		t.Errorf("the worker's first message = %q, %v; want it still waiting", n.Prompt, err)
	}
}

func TestTheBriefNamesTheCommandsToReportWith(t *testing.T) {
	got := Brief("/Users/pat/My Apps/Relay.app/Contents/Helpers/relay", "Review the parser.", false)
	want := `Review the parser.

Relay gave you this task on behalf of another session. You may only read for this task: do not change any file.
When you stop working on it, report once by running one of these commands in a shell in this session:
'/Users/pat/My Apps/Relay.app/Contents/Helpers/relay' task complete "<your result>"
'/Users/pat/My Apps/Relay.app/Contents/Helpers/relay' task block "<your question>"
'/Users/pat/My Apps/Relay.app/Contents/Helpers/relay' task fail "<what went wrong>"
Use complete when the task is done, block when you need an answer before you can go on, and fail when you cannot do it. Long text can be piped to the command on standard input instead. Do not delegate the task further.`
	if got != want {
		t.Errorf("brief =\n%s\n\nwant\n%s", got, want)
	}
	writing := Brief("/opt/relay", "Port the tests.", true)
	if !strings.Contains(writing, "You are the only writer in this folder, a Git worktree and branch made for this task.") || strings.Contains(writing, "only read") {
		t.Errorf("the brief for a writing task =\n%s", writing)
	}
	if !strings.Contains(writing, "'/opt/relay' task complete") {
		t.Errorf("the brief does not name the relay command:\n%s", writing)
	}
}

func TestAProposalStartsNothingUntilThePersonSaysYes(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	b := newBench(t, ctx)
	asked, err := b.tasks.Propose(ctx, Request{Parent: "parent", Provider: "codex", Text: " Review the parser\nReport what is missing. "})
	if err != nil || asked.Title != "Review the parser" || asked.Text != "Review the parser\nReport what is missing." {
		t.Fatalf("proposed %+v, %v", asked, err)
	}
	b.nothingStarted(t, ctx)
	for name, r := range map[string]Request{
		"no text":          {Parent: "parent", Provider: "codex", Text: "  "},
		"no such session":  {Parent: "nobody", Provider: "codex", Text: "Review"},
		"no such provider": {Parent: "parent", Provider: "copilot", Text: "Review"},
	} {
		if _, err := b.tasks.Propose(ctx, r); err == nil {
			t.Errorf("%s: the proposal was stored", name)
		}
	}

	// Yes starts the delegation exactly as it was asked for.
	made, err := b.tasks.Approve(ctx, asked.ID)
	if err != nil || made.Provider != "codex" || made.Text != asked.Text || made.Worktree != "" {
		t.Fatalf("approved into %+v, %v", made, err)
	}
	if _, running := b.worker(t, ctx, made); !running.Live() {
		t.Error("the approved delegation has no running worker")
	}
	// A second yes cannot start a second worker, and a declined proposal starts none.
	if _, err := b.tasks.Approve(ctx, asked.ID); !errors.Is(err, storage.ErrDecided) {
		t.Errorf("approving twice: %v, want ErrDecided", err)
	}
	other, err := b.tasks.Propose(ctx, Request{Parent: "parent", Provider: "claude", Text: "Port the tests", Writes: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := b.tasks.Decline(ctx, other.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := b.tasks.Approve(ctx, other.ID); !errors.Is(err, storage.ErrDecided) {
		t.Errorf("approving a declined proposal: %v, want ErrDecided", err)
	}
	if sessions, err := b.store.Sessions(ctx); err != nil || len(sessions) != 2 {
		t.Errorf("sessions = %+v, %v; want the parent and the one approved worker", sessions, err)
	}
	// A worker's own proposal is refused: only two levels exist.
	attempt, _ := b.worker(t, ctx, made)
	if _, err := b.tasks.Propose(ctx, Request{Parent: attempt.Session, Provider: "claude", Text: "Do my work"}); !errors.Is(err, ErrNested) {
		t.Errorf("a worker's proposal: %v, want ErrNested", err)
	}
}

func TestRetryWaitsForAnInFlightLaunch(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	b := newBench(t, ctx)

	task, err := b.tasks.Delegate(ctx, Request{Parent: "parent", Provider: "codex", Text: "Port the tests", Writes: true})
	if err != nil {
		t.Fatal(err)
	}
	first, running := b.worker(t, ctx, task)
	if _, _, err := b.tasks.Fail(ctx, Worker{Session: first.Session, Task: task.ID, Attempt: first.ID}, "failed"); err != nil {
		t.Fatal(err)
	}
	if _, err := b.client.Kill(ctx, running.Address); err != nil {
		t.Fatal(err)
	}

	// Pause the first retry between NextAttempt and client.Run (the second
	// Executable("codex") call in RetryWith, inside Launcher.Launch) while a
	// second retry arrives concurrently on another Tasks instance sharing Store.
	inLaunch := make(chan struct{})
	release := make(chan struct{})
	baseExec := b.tasks.Launcher.Executable
	var mu sync.Mutex
	codexCalls := 0
	b.tasks.Launcher.Executable = func(name string) (string, error) {
		if name == "codex" {
			mu.Lock()
			codexCalls++
			call := codexCalls
			mu.Unlock()
			if call == 2 {
				close(inLaunch)
				<-release
			}
		}
		return baseExec(name)
	}

	firstDone := make(chan error, 1)
	go func() {
		_, err := b.tasks.Retry(ctx, task.ID)
		firstDone <- err
	}()

	<-inLaunch

	otherLauncher := *b.tasks.Launcher
	otherLauncher.Executable = baseExec
	other := &Tasks{Store: b.store, Launcher: &otherLauncher}
	secondDone := make(chan error, 1)
	go func() {
		_, err := other.Retry(ctx, task.ID)
		secondDone <- err
	}()

	// Give the second retry time to race while the first is still launching.
	time.Sleep(100 * time.Millisecond)
	close(release)

	err1 := <-firstDone
	err2 := <-secondDone
	if err1 != nil {
		t.Fatalf("first retry: %v, want nil", err1)
	}
	if !errors.Is(err2, ErrRunning) && !errors.Is(err2, storage.ErrStale) {
		t.Fatalf("second retry: %v, want ErrRunning or ErrStale", err2)
	}
	all, err := b.client.List(ctx, nil)
	if err != nil || len(all) != 1 {
		t.Fatalf("%d terminals run (%v), want strictly 1 worker", len(all), err)
	}
}
