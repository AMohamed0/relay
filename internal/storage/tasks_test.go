package storage

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/AMohamed0/relay/internal/events"
)

var taskTime = time.UnixMilli(1_797_165_000_000)

// delegated opens a store holding one workspace, a parent session and a task
// that session delegated: the task writes in a worktree of its own when
// worktree names one.
func delegated(t *testing.T, path, worktree string) (*Store, Task) {
	t.Helper()
	ctx := context.Background()
	s := open(t, path)
	if err := s.CreateWorkspace(ctx, Workspace{ID: "w-1", Name: "Relay", Path: "/work/relay", Created: taskTime}); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateSession(ctx, Session{ID: "parent", Workspace: "w-1", Provider: "claude", Title: "Plan", Mode: "manual", Created: taskTime}); err != nil {
		t.Fatal(err)
	}
	task := Task{
		ID: "task-1", Workspace: "w-1", Parent: "parent", Provider: "codex", Text: "Review the parser",
		Worktree: worktree, Attempt: "attempt-1", Created: taskTime,
	}
	if err := s.CreateDelegation(ctx, task, worker("worker-1"), "relay/task-1"); err != nil {
		t.Fatal(err)
	}
	return s, task
}

func worker(id string) Session {
	return Session{ID: id, Workspace: "w-1", Provider: "codex", Title: "Review the parser", Mode: "read-only", Prompt: "Review the parser", Created: taskTime}
}

// report sends one report as the task's first worker would.
func report(t *testing.T, s *Store, kind ReportKind, text string) (InboxItem, bool) {
	t.Helper()
	item, stored, err := s.Report(context.Background(), Report{Session: "worker-1", Task: "task-1", Attempt: "attempt-1", Kind: kind, Text: text}, taskTime.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	return item, stored
}

func TestADelegationIsStoredWholeAndSurvivesReopening(t *testing.T) {
	path := filepath.Join(t.TempDir(), "relay.db")
	ctx := context.Background()
	first, task := delegated(t, path, "/support/worktrees/w-1/task-1")
	first.Close()

	s := open(t, path)
	task.State = TaskQueued
	if stored, err := s.Task(ctx, "task-1"); err != nil || stored != task {
		t.Fatalf("task = %+v, %v\nwant   %+v", stored, err, task)
	}
	want := Attempt{ID: "attempt-1", Task: "task-1", Session: "worker-1", State: AttemptLaunching, Created: taskTime}
	if attempt, err := s.Attempt(ctx, "attempt-1"); err != nil || attempt != want {
		t.Errorf("attempt = %+v, %v; want %+v", attempt, err, want)
	}
	if attempt, err := s.WorkerAttempt(ctx, "worker-1"); err != nil || attempt != want {
		t.Errorf("the worker's attempt = %+v, %v; want %+v", attempt, err, want)
	}
	if _, err := s.WorkerAttempt(ctx, "parent"); !errors.Is(err, ErrNotFound) {
		t.Errorf("the parent's attempt: %v, want ErrNotFound: it is nobody's worker", err)
	}
	if n, err := s.Session(ctx, "worker-1"); err != nil || n.Prompt != "Review the parser" || !n.Ended.IsZero() {
		t.Errorf("the worker's session = %+v, %v", n, err)
	}
	tree := Worktree{Path: "/support/worktrees/w-1/task-1", Workspace: "w-1", Branch: "relay/task-1", Writer: "worker-1", Reserved: taskTime}
	if stored, err := s.Worktree(ctx, tree.Path); err != nil || stored != tree {
		t.Errorf("worktree = %+v, %v; want %+v", stored, err, tree)
	}
	if uncertain, err := s.Launching(ctx); err != nil || len(uncertain) != 1 || uncertain[0] != want {
		t.Errorf("launching = %+v, %v; want the one attempt", uncertain, err)
	}
	for _, missing := range []error{
		func() error { _, err := s.Task(ctx, "task-9"); return err }(),
		func() error { _, err := s.Attempt(ctx, "attempt-9"); return err }(),
		func() error { _, err := s.Worktree(ctx, "/nowhere"); return err }(),
	} {
		if !errors.Is(missing, ErrNotFound) {
			t.Errorf("something that does not exist: %v, want ErrNotFound", missing)
		}
	}
}

func TestAWorktreeHasOneWriter(t *testing.T) {
	ctx := context.Background()
	s, task := delegated(t, filepath.Join(t.TempDir(), "relay.db"), "/support/worktrees/w-1/shared")

	second := task
	second.ID, second.Attempt = "task-2", "attempt-2"
	if err := s.CreateDelegation(ctx, second, worker("worker-2"), "relay/task-2"); !errors.Is(err, ErrOwned) {
		t.Fatalf("a second writer for one worktree: %v, want ErrOwned", err)
	}
	// The refusal left nothing of the second delegation behind.
	if _, err := s.Task(ctx, "task-2"); !errors.Is(err, ErrNotFound) {
		t.Errorf("the refused task: %v, want ErrNotFound", err)
	}
	if _, err := s.Session(ctx, "worker-2"); !errors.Is(err, ErrNotFound) {
		t.Errorf("the refused worker: %v, want ErrNotFound", err)
	}
	if tree, err := s.Worktree(ctx, task.Worktree); err != nil || tree.Writer != "worker-1" {
		t.Errorf("worktree = %+v, %v; want worker-1 still its writer", tree, err)
	}

	// Two tasks that only read share the workspace folder and reserve nothing.
	second.Worktree = ""
	if err := s.CreateDelegation(ctx, second, worker("worker-2"), ""); err != nil {
		t.Errorf("a task that only reads: %v", err)
	}
}

func TestAReportMakesOneInboxItemHoweverOftenItIsSent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "relay.db")
	ctx := context.Background()
	s, _ := delegated(t, path, "")

	first, stored := report(t, s, Result, "The parser is fine.")
	if !stored || first.ID == 0 || first.Kind != Result || first.Text != "The parser is fine." || !first.Read.IsZero() {
		t.Fatalf("first report = %+v, stored %v", first, stored)
	}
	// The worker repeats itself, at once from several processes.
	var wg sync.WaitGroup
	again := make(chan bool, 8)
	for range 8 {
		other := open(t, path)
		wg.Go(func() {
			_, stored, err := other.Report(ctx, Report{Session: "worker-1", Task: "task-1", Attempt: "attempt-1", Kind: Result, Text: "The parser is fine."}, taskTime.Add(time.Hour))
			if err != nil {
				t.Error(err)
			}
			again <- stored
		})
	}
	wg.Wait()
	close(again)
	for stored := range again {
		if stored {
			t.Error("a repeated result was stored again")
		}
	}
	// A reworded repeat is still the attempt's one result. The first stands.
	if item, stored := report(t, s, Result, "Parser OK."); stored || item != first {
		t.Errorf("a reworded result = %+v, stored %v; want the first result, unchanged", item, stored)
	}

	inbox, err := s.Inbox(ctx, "parent")
	if err != nil || len(inbox) != 1 || inbox[0] != first {
		t.Fatalf("inbox = %+v, %v; want only %+v", inbox, err, first)
	}
	if task, err := s.Task(ctx, "task-1"); err != nil || task.State != TaskCompleted {
		t.Errorf("task = %+v, %v; want it completed", task, err)
	}
	// The worker evidently ran, though nothing recorded its start.
	if attempt, err := s.Attempt(ctx, "attempt-1"); err != nil || attempt.State != AttemptRunning {
		t.Errorf("attempt = %+v, %v; want it running", attempt, err)
	}
	// The task has its outcome. The same attempt cannot add another.
	for _, kind := range []ReportKind{Failure, Question} {
		if _, _, err := s.Report(ctx, Report{Session: "worker-1", Task: "task-1", Attempt: "attempt-1", Kind: kind, Text: "On second thought"}, taskTime); !errors.Is(err, ErrClosed) {
			t.Errorf("a %s after the result: %v, want ErrClosed", kind, err)
		}
	}
	if inbox, _ := s.Inbox(ctx, ""); len(inbox) != 1 {
		t.Errorf("the inbox holds %d items after refused reports, want 1", len(inbox))
	}
}

func TestOnlyTheCurrentAttemptOfATaskMayReport(t *testing.T) {
	ctx := context.Background()
	s, task := delegated(t, filepath.Join(t.TempDir(), "relay.db"), "/support/worktrees/w-1/task-1")

	for name, r := range map[string]Report{
		"another session":       {Session: "parent", Task: "task-1", Attempt: "attempt-1"},
		"an attempt of no task": {Session: "worker-1", Task: "task-1", Attempt: "attempt-9"},
		"no attempt at all":     {Session: "worker-1", Task: "task-1", Attempt: ""},
	} {
		r.Kind, r.Text = Result, "Done."
		if _, _, err := s.Report(ctx, r, taskTime); !errors.Is(err, ErrNotWorker) {
			t.Errorf("%s: %v, want ErrNotWorker", name, err)
		}
	}
	if _, _, err := s.Report(ctx, Report{Session: "worker-1", Task: "task-9", Attempt: "attempt-1", Kind: Result, Text: "Done."}, taskTime); !errors.Is(err, ErrNotFound) {
		t.Errorf("a task that does not exist: %v, want ErrNotFound", err)
	}
	if _, _, err := s.Report(ctx, Report{Session: "worker-1", Task: "task-1", Attempt: "attempt-1", Kind: "progress", Text: "Halfway."}, taskTime); err == nil {
		t.Error("a kind of report Relay does not know was stored")
	}

	// The first worker fails. The task gets a second attempt, and only one
	// of two callers that ask for it at once can make it.
	report(t, s, Failure, "The tests do not build.")
	second := worker("worker-2")
	second.Created = taskTime.Add(time.Hour)
	if err := s.NextAttempt(ctx, "task-1", "attempt-1", "attempt-2", second); err != nil {
		t.Fatal(err)
	}
	if err := s.NextAttempt(ctx, "task-1", "attempt-1", "attempt-3", worker("worker-3")); !errors.Is(err, ErrStale) {
		t.Errorf("a second replacement of one attempt: %v, want ErrStale", err)
	}
	if _, err := s.Session(ctx, "worker-3"); !errors.Is(err, ErrNotFound) {
		t.Errorf("the refused worker: %v, want ErrNotFound", err)
	}
	moved, err := s.Task(ctx, "task-1")
	if err != nil || moved.Attempt != "attempt-2" || moved.State != TaskQueued {
		t.Fatalf("task = %+v, %v; want it queued on attempt-2", moved, err)
	}
	// The worktree went with the task: its writer is the new worker.
	if tree, err := s.Worktree(ctx, task.Worktree); err != nil || tree.Writer != "worker-2" {
		t.Errorf("worktree = %+v, %v; want worker-2 its writer", tree, err)
	}

	// The first worker reports late. Its attempt is no longer the task's.
	if _, _, err := s.Report(ctx, Report{Session: "worker-1", Task: "task-1", Attempt: "attempt-1", Kind: Result, Text: "Fixed after all."}, taskTime); !errors.Is(err, ErrStale) {
		t.Errorf("a late report from the old attempt: %v, want ErrStale", err)
	}
	if err := s.AttemptStarted(ctx, "attempt-1"); !errors.Is(err, ErrStale) {
		t.Errorf("starting the old attempt: %v, want ErrStale", err)
	}
	item, stored, err := s.Report(ctx, Report{Session: "worker-2", Task: "task-1", Attempt: "attempt-2", Kind: Result, Text: "Fixed."}, taskTime.Add(2*time.Hour))
	if err != nil || !stored {
		t.Fatalf("the new attempt's result: %+v, %v, %v", item, stored, err)
	}
	inbox, err := s.Inbox(ctx, "")
	if err != nil || len(inbox) != 2 || inbox[0].Kind != Failure || inbox[0].Attempt != "attempt-1" || inbox[1] != item {
		t.Errorf("inbox = %+v, %v; want the first attempt's failure and the second's result", inbox, err)
	}
	if err := s.NextAttempt(ctx, "task-1", "attempt-2", "attempt-3", worker("worker-3")); !errors.Is(err, ErrClosed) {
		t.Errorf("a new attempt at a completed task: %v, want ErrClosed", err)
	}
}

func TestAQuestionCanBeFollowedByAnotherAndByTheResult(t *testing.T) {
	ctx := context.Background()
	s, _ := delegated(t, filepath.Join(t.TempDir(), "relay.db"), "")

	asked, stored := report(t, s, Question, "Which parser?")
	if task, err := s.Task(ctx, "task-1"); err != nil || !stored || task.State != TaskAwaitingInput {
		t.Fatalf("after a question: %+v, stored %v, %v; want the task awaiting input", task, stored, err)
	}
	if err := s.MarkRead(ctx, asked.ID, taskTime.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	// The same question again changes nothing: it stays read.
	if again, stored := report(t, s, Question, "Which parser?"); stored || again.ID != asked.ID || again.Read.IsZero() {
		t.Errorf("the question again = %+v, stored %v; want the read item", again, stored)
	}
	if err := s.ClearRead(ctx, taskTime.Add(2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	// A new question takes its place, unread and back in the list.
	next, stored := report(t, s, Question, "And which dialect?")
	if !stored || next.ID != asked.ID || !next.Read.IsZero() {
		t.Errorf("a new question = %+v, stored %v; want it in place of the first, unread", next, stored)
	}
	result, _ := report(t, s, Result, "Both parsers pass.")
	inbox, err := s.Inbox(ctx, "parent")
	if err != nil || len(inbox) != 2 || inbox[0] != next || inbox[1] != result {
		t.Errorf("inbox = %+v, %v; want the open question and the result", inbox, err)
	}
	if task, err := s.Task(ctx, "task-1"); err != nil || task.State != TaskCompleted {
		t.Errorf("task = %+v, %v; want it completed", task, err)
	}
}

func TestAnAnsweredWorkerIsAtWorkAgain(t *testing.T) {
	ctx := context.Background()
	s, _ := delegated(t, filepath.Join(t.TempDir(), "relay.db"), "")
	state := func(want TaskState) {
		t.Helper()
		if task, err := s.Task(ctx, "task-1"); err != nil || task.State != want {
			t.Errorf("the task is %s, %v; want %s", task.State, err, want)
		}
	}
	say := func(session string, kind events.Kind, turn string) {
		t.Helper()
		if _, err := s.Record(ctx, session, events.Event{Kind: kind, Provider: "codex", Session: "conv-" + session, Turn: turn, Digest: string(kind) + turn}, taskTime); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.AttemptStarted(ctx, "attempt-1"); err != nil {
		t.Fatal(err)
	}
	say("worker-1", events.PromptSubmitted, "turn-1")
	asked, _ := report(t, s, Question, "Which parser?")
	// Only a message to the worker answers it.
	say("worker-1", events.TurnEnded, "turn-1")
	say("parent", events.PromptSubmitted, "turn-1")
	state(TaskAwaitingInput)
	say("worker-1", events.PromptSubmitted, "turn-2")
	state(TaskRunning)

	// The same question after an answer is a new one. This time the answer
	// is sent into the turn that asked.
	if again, stored := report(t, s, Question, "Which parser?"); !stored || again.ID != asked.ID {
		t.Errorf("the question again = %+v, stored %v; want it asked anew", again, stored)
	}
	state(TaskAwaitingInput)
	say("worker-1", events.PromptSubmitted, "turn-2")
	state(TaskRunning)

	// A message after the outcome changes nothing.
	report(t, s, Result, "Both parsers pass.")
	say("worker-1", events.PromptSubmitted, "turn-3")
	state(TaskCompleted)
}

func TestInboxItemsAreReadOnce(t *testing.T) {
	ctx := context.Background()
	s, _ := delegated(t, filepath.Join(t.TempDir(), "relay.db"), "")
	item, _ := report(t, s, Failure, "No network.")

	read := taskTime.Add(time.Hour)
	if err := s.MarkRead(ctx, item.ID, read); err != nil {
		t.Fatal(err)
	}
	if err := s.MarkRead(ctx, item.ID, read.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := s.MarkRead(ctx, item.ID+1, read); !errors.Is(err, ErrNotFound) {
		t.Errorf("reading an item that does not exist: %v, want ErrNotFound", err)
	}
	inbox, err := s.Inbox(ctx, "")
	if err != nil || len(inbox) != 1 || !inbox[0].Read.Equal(read) {
		t.Errorf("inbox = %+v, %v; want the item read at the first time", inbox, err)
	}
	// Another session's inbox does not hold it.
	if other, err := s.Inbox(ctx, "worker-1"); err != nil || len(other) != 0 {
		t.Errorf("the worker's own inbox = %+v, %v; want it empty", other, err)
	}
	if task, err := s.Task(ctx, "task-1"); err != nil || task.State != TaskFailed {
		t.Errorf("task = %+v, %v; want it failed", task, err)
	}
}

func TestASessionsTasksAreListedAndTheInboxIsReadAtOnce(t *testing.T) {
	ctx := context.Background()
	s, first := delegated(t, filepath.Join(t.TempDir(), "relay.db"), "")
	second := Task{ID: "task-2", Workspace: "w-1", Parent: "parent", Provider: "claude", Text: "Check the lexer", Attempt: "attempt-2", Created: taskTime.Add(time.Second)}
	if err := s.CreateDelegation(ctx, second, worker("worker-2"), ""); err != nil {
		t.Fatal(err)
	}
	tasks, err := s.Delegated(ctx, "parent")
	if err != nil || len(tasks) != 2 || tasks[0].ID != first.ID || tasks[1].ID != second.ID || tasks[1].State != TaskQueued {
		t.Errorf("the parent's tasks = %+v, %v; want both, oldest first", tasks, err)
	}
	// A worker delegated nothing.
	if none, err := s.Delegated(ctx, "worker-1"); err != nil || len(none) != 0 {
		t.Errorf("the worker's tasks = %+v, %v; want none", none, err)
	}

	early, _ := report(t, s, Question, "Which grammar?")
	read := taskTime.Add(time.Hour)
	if err := s.MarkRead(ctx, early.ID, read); err != nil {
		t.Fatal(err)
	}
	report(t, s, Result, "The parser misses empty input.")
	if err := s.MarkAllRead(ctx, read.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	inbox, err := s.Inbox(ctx, "")
	if err != nil || len(inbox) != 2 || !inbox[0].Read.Equal(read) || !inbox[1].Read.Equal(read.Add(time.Hour)) {
		t.Errorf("inbox = %+v, %v; want both read, the first at the time it was first read", inbox, err)
	}
}

func TestAnAttemptIsSettledAsStartedOrNot(t *testing.T) {
	ctx := context.Background()
	s, _ := delegated(t, filepath.Join(t.TempDir(), "relay.db"), "")

	// Nothing ran: the attempt is over and so is the session stored for it.
	ended := taskTime.Add(time.Minute)
	if err := s.AttemptNotStarted(ctx, "attempt-1", ended); err != nil {
		t.Fatal(err)
	}
	if attempt, err := s.Attempt(ctx, "attempt-1"); err != nil || attempt.State != AttemptNotStarted {
		t.Errorf("attempt = %+v, %v; want it not started", attempt, err)
	}
	if n, err := s.Session(ctx, "worker-1"); err != nil || !n.Ended.Equal(ended) {
		t.Errorf("session = %+v, %v; want it ended", n, err)
	}
	if uncertain, err := s.Launching(ctx); err != nil || len(uncertain) != 0 {
		t.Errorf("launching = %+v, %v; want none", uncertain, err)
	}
	if task, err := s.Task(ctx, "task-1"); err != nil || task.State != TaskQueued {
		t.Errorf("task = %+v, %v; want it still queued", task, err)
	}

	// Its launcher was only slow, and the worker runs after all.
	if err := s.AttemptStarted(ctx, "attempt-1"); err != nil {
		t.Fatal(err)
	}
	if attempt, err := s.Attempt(ctx, "attempt-1"); err != nil || attempt.State != AttemptRunning {
		t.Errorf("attempt = %+v, %v; want it running", attempt, err)
	}
	if n, err := s.Session(ctx, "worker-1"); err != nil || !n.Ended.IsZero() {
		t.Errorf("session = %+v, %v; want it open again", n, err)
	}
	if task, err := s.Task(ctx, "task-1"); err != nil || task.State != TaskRunning {
		t.Errorf("task = %+v, %v; want it running", task, err)
	}
	// A running attempt is not turned back.
	if err := s.AttemptNotStarted(ctx, "attempt-1", ended); err != nil {
		t.Fatal(err)
	}
	if attempt, err := s.Attempt(ctx, "attempt-1"); err != nil || attempt.State != AttemptRunning {
		t.Errorf("attempt = %+v, %v; want it still running", attempt, err)
	}
	// A report that came in first is not overwritten by the late news of the start.
	report(t, s, Question, "Which parser?")
	if err := s.AttemptStarted(ctx, "attempt-1"); err != nil {
		t.Fatal(err)
	}
	if task, err := s.Task(ctx, "task-1"); err != nil || task.State != TaskAwaitingInput {
		t.Errorf("task = %+v, %v; want it still awaiting input", task, err)
	}
}
