package storage

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/AMohamed0/relay/internal/repo"
)

// save stores a checkpoint for a session, a minute after the task was made.
func save(t *testing.T, s *Store, session, next string) Checkpoint {
	t.Helper()
	c, err := s.SaveCheckpoint(context.Background(), Checkpoint{
		Session: session, Objective: "Review the parser", Branch: "relay/task-1", Baseline: "0a1b2c",
		Files:     []repo.File{{Path: "parser.go", Kind: "modified", Added: 4, Removed: 1}},
		Decisions: "Empty input is an error.", Tests: "go test ./parser passed", Next: next, Created: taskTime.Add(time.Minute),
	})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// handOn stores a preview that moves the task from one session to another
// and carries it out.
func handOn(t *testing.T, s *Store, h Handoff) Handoff {
	t.Helper()
	ctx := context.Background()
	h.Work, h.Text, h.Created = "task-1", "Carry on from checkpoint "+h.ID, taskTime.Add(2*time.Minute)
	if err := s.CreateHandoff(ctx, h); err != nil {
		t.Fatal(err)
	}
	done, err := s.Transfer(ctx, h.ID, taskTime.Add(3*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	return done
}

func TestCheckpointsCountOnAndSurviveReopening(t *testing.T) {
	path := filepath.Join(t.TempDir(), "relay.db")
	ctx := context.Background()
	first, _ := delegated(t, path, "/support/worktrees/w-1/task-1")
	if w, err := first.Work(ctx, "worker-1"); err != nil || w != (Work{ID: "task-1", Task: "task-1", Workspace: "w-1", Holder: "worker-1"}) {
		t.Fatalf("the worker's work = %+v, %v; want its task with no checkpoint yet", w, err)
	}
	one := save(t, first, "worker-1", "Check empty input")
	two := save(t, first, "worker-1", "Check very long input")
	if one.Number != 1 || two.Number != 2 || one.Work != "task-1" || two.Provider != "codex" {
		t.Fatalf("checkpoints = %+v and %+v; want the task's first and second, by codex", one, two)
	}
	first.Close()

	s := open(t, path)
	stored, err := s.Checkpoints(ctx, "task-1", 0)
	if err != nil || !reflect.DeepEqual(stored, []Checkpoint{one, two}) {
		t.Fatalf("checkpoints = %+v, %v\nwant        %+v", stored, err, []Checkpoint{one, two})
	}
	if later, err := s.Checkpoints(ctx, "task-1", 1); err != nil || len(later) != 1 || later[0].Number != 2 {
		t.Errorf("checkpoints after the first = %+v, %v; want only the second", later, err)
	}
	// The session that saved them has seen them. Nobody else has.
	if w, err := s.Work(ctx, "worker-1"); err != nil || w.Checkpoint != 2 || w.Seen != 2 || w.Pending != 0 {
		t.Errorf("the worker's work = %+v, %v; want checkpoint 2, seen", w, err)
	}
	if _, err := s.Work(ctx, "nobody"); !errors.Is(err, ErrNotFound) {
		t.Errorf("the work of a session that does not exist: %v", err)
	}
	if _, err := s.SaveCheckpoint(ctx, Checkpoint{Session: "nobody", Next: "Nothing"}); !errors.Is(err, ErrNotFound) {
		t.Errorf("a checkpoint from a session that does not exist: %v", err)
	}
}

func TestOnlyTheCurrentAttemptSavesACheckpoint(t *testing.T) {
	ctx := context.Background()
	s, _ := delegated(t, filepath.Join(t.TempDir(), "relay.db"), "")
	save(t, s, "worker-1", "Check empty input")
	if err := s.NextAttempt(ctx, "task-1", "attempt-1", "attempt-2", worker("worker-2")); err != nil {
		t.Fatal(err)
	}

	_, err := s.SaveCheckpoint(ctx, Checkpoint{Session: "worker-1", Next: "Too late", Created: taskTime})
	if !errors.Is(err, ErrNotHolder) {
		t.Fatalf("a checkpoint from the attempt the task moved on from: %v, want ErrNotHolder", err)
	}
	if w, err := s.Work(ctx, "worker-1"); err != nil || w.Holder != "worker-2" || w.Checkpoint != 1 {
		t.Errorf("the task's work = %+v, %v; want it held by the new worker, still at checkpoint 1", w, err)
	}
	// The new attempt counts on from where the task was. It has seen nothing before its own.
	if w, err := s.Work(ctx, "worker-2"); err != nil || w.Seen != 0 {
		t.Errorf("the new worker's work = %+v, %v; want nothing seen", w, err)
	}
	if next := save(t, s, "worker-2", "Carry on"); next.Number != 2 {
		t.Errorf("the new attempt's first checkpoint is number %d, want 2", next.Number)
	}
}

func TestAHandoffGivesATaskToANewAttemptInOneStep(t *testing.T) {
	ctx := context.Background()
	s, _ := delegated(t, filepath.Join(t.TempDir(), "relay.db"), "/support/worktrees/w-1/task-1")
	save(t, s, "worker-1", "Check empty input")
	preview := Handoff{
		ID: "h-1", Work: "task-1", Sender: "worker-1", Receiver: "worker-2", Attempt: "attempt-2",
		Provider: "claude", Model: "opus", Mode: "acceptEdits", Title: "Parser, carried on",
		Text: "Carry on from checkpoint 1.", Branch: "relay/task-1", Revision: "0a1b2c", Fingerprint: "f-1", Checkpoint: 1,
		Created: taskTime.Add(2 * time.Minute),
	}
	if err := s.CreateHandoff(ctx, preview); err != nil {
		t.Fatal(err)
	}
	// A preview moves nothing.
	if stored, err := s.Handoff(ctx, "h-1"); err != nil || stored != preview {
		t.Fatalf("the preview = %+v, %v\nwant          %+v", stored, err, preview)
	}
	if task, err := s.Task(ctx, "task-1"); err != nil || task.Attempt != "attempt-1" {
		t.Fatalf("task = %+v, %v; want it untouched by a preview", task, err)
	}
	if _, err := s.Session(ctx, "worker-2"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("the receiver before approval: %v, want no session yet", err)
	}

	at := taskTime.Add(3 * time.Minute)
	done, err := s.Transfer(ctx, "h-1", at)
	preview.Approved = at
	if err != nil || done != preview {
		t.Fatalf("the handoff = %+v, %v\nwant          %+v", done, err, preview)
	}
	if task, err := s.Task(ctx, "task-1"); err != nil || task.Attempt != "attempt-2" || task.Provider != "claude" || task.State != TaskQueued {
		t.Errorf("task = %+v, %v; want it queued for the new attempt, with claude", task, err)
	}
	if attempt, err := s.WorkerAttempt(ctx, "worker-2"); err != nil || attempt.ID != "attempt-2" || attempt.Task != "task-1" || attempt.State != AttemptLaunching {
		t.Errorf("the receiver's attempt = %+v, %v", attempt, err)
	}
	if tree, err := s.Worktree(ctx, "/support/worktrees/w-1/task-1"); err != nil || tree.Writer != "worker-2" {
		t.Errorf("worktree = %+v, %v; want the receiver as its one writer", tree, err)
	}
	want := Session{ID: "worker-2", Workspace: "w-1", Provider: "claude", Title: "Parser, carried on", Model: "opus", Mode: "acceptEdits",
		Prompt: "Carry on from checkpoint 1.", Created: at}
	if receiver, err := s.Session(ctx, "worker-2"); err != nil || receiver != want {
		t.Errorf("the receiver = %+v, %v\nwant           %+v", receiver, err, want)
	}
	// The sender's own first message, which it never received, is gone.
	if sender, err := s.Session(ctx, "worker-1"); err != nil || sender.Prompt != "" {
		t.Errorf("the sender = %+v, %v; want no first message left for it", sender, err)
	}
	if w, err := s.Work(ctx, "worker-2"); err != nil || w.Holder != "worker-2" || w.Seen != 0 || w.Pending != 1 {
		t.Errorf("the receiver's work = %+v, %v; want it held, with checkpoint 1 to acknowledge", w, err)
	}
	if stored, err := s.Handoff(ctx, "h-1"); err != nil || stored != preview {
		t.Errorf("the handoff as stored = %+v, %v", stored, err)
	}

	// It is carried out once.
	if _, err := s.Transfer(ctx, "h-1", at); !errors.Is(err, ErrApproved) {
		t.Errorf("approving it again: %v, want ErrApproved", err)
	}
	if _, err := s.Transfer(ctx, "h-9", at); !errors.Is(err, ErrNotFound) {
		t.Errorf("approving a preview that does not exist: %v", err)
	}
	// The sender's reports are now late.
	late := Report{Session: "worker-1", Task: "task-1", Attempt: "attempt-1", Kind: Result, Text: "Done after all."}
	if _, _, err := s.Report(ctx, late, at); !errors.Is(err, ErrStale) {
		t.Errorf("a report from the sender: %v, want ErrStale", err)
	}
}

func TestAHandoffIsRefusedWhenTheWorkIsNotAsThePreviewSawIt(t *testing.T) {
	ctx := context.Background()
	s, _ := delegated(t, filepath.Join(t.TempDir(), "relay.db"), "/support/worktrees/w-1/task-1")
	save(t, s, "worker-1", "Check empty input")
	previews := []Handoff{
		{ID: "h-1", Work: "task-1", Sender: "worker-1", Receiver: "worker-2", Attempt: "attempt-2", Provider: "claude", Mode: "plan", Checkpoint: 1},
		{ID: "h-2", Work: "task-1", Sender: "worker-1", Receiver: "worker-3", Attempt: "attempt-3", Provider: "claude", Mode: "plan", Checkpoint: 1},
	}
	for _, preview := range previews {
		if err := s.CreateHandoff(ctx, preview); err != nil {
			t.Fatal(err)
		}
	}
	// unchanged checks that a refusal left everything as it was.
	unchanged := func(attempt, writer string) {
		t.Helper()
		if task, err := s.Task(ctx, "task-1"); err != nil || task.Attempt != attempt {
			t.Errorf("task = %+v, %v; want attempt %s", task, err, attempt)
		}
		if tree, err := s.Worktree(ctx, "/support/worktrees/w-1/task-1"); err != nil || tree.Writer != writer {
			t.Errorf("worktree = %+v, %v; want writer %s", tree, err, writer)
		}
		if sessions, err := s.Sessions(ctx); err != nil || len(sessions) != 2 {
			t.Errorf("sessions = %+v, %v; want only the parent and the first worker", sessions, err)
		}
	}

	// A checkpoint saved after the preview makes it outdated.
	save(t, s, "worker-1", "Check very long input")
	if _, err := s.Transfer(ctx, "h-1", taskTime); !errors.Is(err, ErrOutdated) {
		t.Fatalf("a handoff previewed before the latest checkpoint: %v, want ErrOutdated", err)
	}
	unchanged("attempt-1", "worker-1")
	if stored, err := s.Handoff(ctx, "h-1"); err != nil || !stored.Approved.IsZero() {
		t.Errorf("the refused preview = %+v, %v; want it not approved", stored, err)
	}

	// So does another writer: of two previews, the second to be approved is refused.
	fresh := Handoff{ID: "h-3", Work: "task-1", Sender: "worker-1", Receiver: "worker-4", Attempt: "attempt-4", Provider: "claude", Mode: "plan", Checkpoint: 2}
	if err := s.CreateHandoff(ctx, fresh); err != nil {
		t.Fatal(err)
	}
	if err := s.NextAttempt(ctx, "task-1", "attempt-1", "attempt-9", worker("worker-9")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Transfer(ctx, "h-3", taskTime); !errors.Is(err, ErrOutdated) {
		t.Fatalf("a handoff from a session that no longer holds the work: %v, want ErrOutdated", err)
	}
	if task, err := s.Task(ctx, "task-1"); err != nil || task.Attempt != "attempt-9" {
		t.Errorf("task = %+v, %v; want the attempt it was given meanwhile", task, err)
	}

	// A completed task is not handed on.
	done := Report{Session: "worker-9", Task: "task-1", Attempt: "attempt-9", Kind: Result, Text: "Done."}
	if _, _, err := s.Report(ctx, done, taskTime); err != nil {
		t.Fatal(err)
	}
	closed := Handoff{ID: "h-4", Work: "task-1", Sender: "worker-9", Receiver: "worker-5", Attempt: "attempt-5", Provider: "claude", Mode: "plan", Checkpoint: 2}
	if err := s.CreateHandoff(ctx, closed); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Transfer(ctx, "h-4", taskTime); !errors.Is(err, ErrClosed) {
		t.Errorf("a handoff of a completed task: %v, want ErrClosed", err)
	}
}

func TestAReturnMakesTheEarlierAttemptCurrentAndAsksForAnAcknowledgement(t *testing.T) {
	ctx := context.Background()
	s, _ := delegated(t, filepath.Join(t.TempDir(), "relay.db"), "/support/worktrees/w-1/task-1")
	save(t, s, "worker-1", "Check empty input")
	handOn(t, s, Handoff{ID: "h-1", Sender: "worker-1", Receiver: "worker-2", Attempt: "attempt-2", Provider: "claude", Mode: "acceptEdits", Checkpoint: 1})

	// The receiver cannot save before it has acknowledged what it was handed.
	_, err := s.SaveCheckpoint(ctx, Checkpoint{Session: "worker-2", Next: "Carry on", Created: taskTime})
	if !errors.Is(err, ErrUnacknowledged) {
		t.Fatalf("a checkpoint before the acknowledgement: %v, want ErrUnacknowledged", err)
	}
	if _, err := s.Acknowledge(ctx, "worker-2", 2); !errors.Is(err, ErrNotPending) {
		t.Errorf("acknowledging a checkpoint that was not handed over: %v, want ErrNotPending", err)
	}
	if recorded, err := s.Acknowledge(ctx, "worker-2", 1); err != nil || !recorded {
		t.Fatalf("the acknowledgement: recorded %v, %v", recorded, err)
	}
	if recorded, err := s.Acknowledge(ctx, "worker-2", 1); err != nil || recorded {
		t.Errorf("the same acknowledgement again: recorded %v, %v; want no change and no error", recorded, err)
	}
	save(t, s, "worker-2", "Check very long input")
	save(t, s, "worker-2", "Write it up")

	// The work goes back to the session that held it first, under its own attempt.
	back := handOn(t, s, Handoff{ID: "h-2", Sender: "worker-2", Receiver: "worker-1", Return: true, Attempt: "attempt-1", Provider: "codex", Checkpoint: 3})
	if task, err := s.Task(ctx, "task-1"); err != nil || task.Attempt != "attempt-1" || task.Provider != "codex" || task.State != TaskQueued {
		t.Errorf("task = %+v, %v; want the first attempt current again", task, err)
	}
	if tree, err := s.Worktree(ctx, "/support/worktrees/w-1/task-1"); err != nil || tree.Writer != "worker-1" {
		t.Errorf("worktree = %+v, %v; want the first worker as its one writer", tree, err)
	}
	if attempt, err := s.Attempt(ctx, "attempt-1"); err != nil || attempt.State != AttemptLaunching {
		t.Errorf("the first attempt = %+v, %v; want it waiting for its program", attempt, err)
	}
	if first, err := s.Session(ctx, "worker-1"); err != nil || first.Prompt != back.Text {
		t.Errorf("the first worker = %+v, %v; want the return's text as its first message", first, err)
	}
	if sessions, err := s.Sessions(ctx); err != nil || len(sessions) != 3 {
		t.Errorf("sessions = %+v, %v; want no new session for a return", sessions, err)
	}
	// It saw checkpoint 1 and has checkpoint 3 to acknowledge.
	if w, err := s.Work(ctx, "worker-1"); err != nil || w.Holder != "worker-1" || w.Checkpoint != 3 || w.Seen != 1 || w.Pending != 3 {
		t.Errorf("the first worker's work = %+v, %v; want checkpoint 1 seen and 3 pending", w, err)
	}

	// Whatever the session it came back from says now is late.
	if _, err := s.SaveCheckpoint(ctx, Checkpoint{Session: "worker-2", Next: "One more thing", Created: taskTime}); !errors.Is(err, ErrNotHolder) {
		t.Errorf("a late checkpoint: %v, want ErrNotHolder", err)
	}
	if _, err := s.Acknowledge(ctx, "worker-2", 3); !errors.Is(err, ErrNotHolder) {
		t.Errorf("a late acknowledgement: %v, want ErrNotHolder", err)
	}
	late := Report{Session: "worker-2", Task: "task-1", Attempt: "attempt-2", Kind: Result, Text: "Done after all."}
	if _, _, err := s.Report(ctx, late, taskTime); !errors.Is(err, ErrStale) {
		t.Errorf("a late report: %v, want ErrStale", err)
	}
	if all, err := s.Checkpoints(ctx, "task-1", 0); err != nil || len(all) != 3 {
		t.Errorf("checkpoints = %+v, %v; want the three that were saved in time", all, err)
	}

	if recorded, err := s.Acknowledge(ctx, "worker-1", 3); err != nil || !recorded {
		t.Fatalf("the acknowledgement of checkpoint 3: recorded %v, %v", recorded, err)
	}
	if w, err := s.Work(ctx, "worker-1"); err != nil || w.Seen != 3 || w.Pending != 0 {
		t.Errorf("the first worker's work = %+v, %v; want checkpoint 3 seen and nothing pending", w, err)
	}
	if next := save(t, s, "worker-1", "Hand it in"); next.Number != 4 {
		t.Errorf("the checkpoint after the return is number %d, want 4", next.Number)
	}
}

func TestWorkASessionBeganOnItsOwnIsHandedOnAndBack(t *testing.T) {
	ctx := context.Background()
	s, _ := delegated(t, filepath.Join(t.TempDir(), "relay.db"), "")
	// The parent session is nobody's worker: its work is its own.
	if w, err := s.Work(ctx, "parent"); err != nil || w != (Work{ID: "parent", Workspace: "w-1", Holder: "parent"}) {
		t.Fatalf("the session's work = %+v, %v; want its own, held by itself", w, err)
	}
	if first := save(t, s, "parent", "Split the plan"); first.Work != "parent" || first.Number != 1 || first.Provider != "claude" {
		t.Fatalf("checkpoint = %+v; want the session's own first", first)
	}
	move := func(h Handoff) {
		t.Helper()
		h.Work, h.Created = "parent", taskTime
		if err := s.CreateHandoff(ctx, h); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Transfer(ctx, h.ID, taskTime); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.Propose(ctx, Proposal{Parent: "parent", Provider: "codex", Title: "Docs", Text: "Update the docs", Created: taskTime}); err != nil {
		t.Fatal(err)
	}
	// leads says which session the delegated task and the waiting proposal belong to.
	leads := func(want string) {
		t.Helper()
		if tasks, err := s.Delegated(ctx, want); err != nil || len(tasks) != 1 {
			t.Errorf("%s has %d delegated tasks, %v; want the one that goes with the work", want, len(tasks), err)
		}
		if waiting, err := s.Proposals(ctx); err != nil || len(waiting) != 1 || waiting[0].Parent != want {
			t.Errorf("the proposals = %+v, %v; want one of %s", waiting, err, want)
		}
	}
	move(Handoff{ID: "h-1", Sender: "parent", Receiver: "next", Provider: "codex", Mode: "workspace-write", Title: "Plan", Text: "Carry on.", Checkpoint: 1})

	leads("next")
	// The new session is on the same work and holds it. No task or attempt is involved.
	if w, err := s.Work(ctx, "next"); err != nil || w != (Work{ID: "parent", Workspace: "w-1", Holder: "next", Checkpoint: 1, Pending: 1}) {
		t.Fatalf("the receiver's work = %+v, %v", w, err)
	}
	if _, err := s.WorkerAttempt(ctx, "next"); !errors.Is(err, ErrNotFound) {
		t.Errorf("the receiver's attempt: %v, want none", err)
	}
	if _, err := s.SaveCheckpoint(ctx, Checkpoint{Session: "parent", Next: "Too late", Created: taskTime}); !errors.Is(err, ErrNotHolder) {
		t.Errorf("a checkpoint from the session that handed the work on: %v, want ErrNotHolder", err)
	}
	if _, err := s.Acknowledge(ctx, "next", 1); err != nil {
		t.Fatal(err)
	}
	if second := save(t, s, "next", "Write the first part"); second.Work != "parent" || second.Number != 2 || second.Provider != "codex" {
		t.Errorf("the receiver's checkpoint = %+v; want the same work's second", second)
	}

	move(Handoff{ID: "h-2", Sender: "next", Receiver: "parent", Return: true, Provider: "claude", Text: "Welcome back.", Checkpoint: 2})
	leads("parent")
	if w, err := s.Work(ctx, "parent"); err != nil || w != (Work{ID: "parent", Workspace: "w-1", Holder: "parent", Checkpoint: 2, Seen: 1, Pending: 2}) {
		t.Errorf("the first session's work = %+v, %v; want it back, with checkpoint 2 to acknowledge", w, err)
	}
	if first, err := s.Session(ctx, "parent"); err != nil || first.Prompt != "Welcome back." {
		t.Errorf("the first session = %+v, %v; want the return's text as its message", first, err)
	}
	if _, err := s.SaveCheckpoint(ctx, Checkpoint{Session: "next", Next: "Too late", Created: taskTime}); !errors.Is(err, ErrNotHolder) {
		t.Errorf("a checkpoint from the session the work came back from: %v, want ErrNotHolder", err)
	}
	// A return to a session that never held this work is refused.
	if err := s.CreateHandoff(ctx, Handoff{ID: "h-3", Work: "parent", Sender: "parent", Receiver: "worker-1", Return: true, Provider: "codex", Checkpoint: 2}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Transfer(ctx, "h-3", taskTime); !errors.Is(err, ErrOutdated) {
		t.Errorf("a return to a session on other work: %v, want ErrOutdated", err)
	}
}

func TestAnAssembledCheckpointDoesNotCountAsAnAcknowledgement(t *testing.T) {
	ctx := context.Background()
	s, _ := delegated(t, filepath.Join(t.TempDir(), "relay.db"), "")
	save(t, s, "worker-1", "Check empty input")
	handOn(t, s, Handoff{ID: "h-1", Sender: "worker-1", Receiver: "worker-2", Attempt: "attempt-2", Provider: "claude", Mode: "plan", Checkpoint: 1})

	// The receiver is interrupted before it acknowledged. Relay can still
	// record where its work stands.
	assembled, err := s.SaveCheckpoint(ctx, Checkpoint{Session: "worker-2", Assembled: true, Next: "Check the files", Created: taskTime})
	if err != nil || assembled.Number != 2 || !assembled.Assembled {
		t.Fatalf("the assembled checkpoint = %+v, %v", assembled, err)
	}
	if w, err := s.Work(ctx, "worker-2"); err != nil || w.Seen != 0 || w.Pending != 1 || w.Checkpoint != 2 {
		t.Errorf("the receiver's work = %+v, %v; want checkpoint 1 still to acknowledge and nothing seen", w, err)
	}
	// With nothing to acknowledge, a session has seen what was assembled from its own work.
	if err := s.NextAttempt(ctx, "task-1", "attempt-2", "attempt-3", worker("worker-3")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveCheckpoint(ctx, Checkpoint{Session: "worker-3", Assembled: true, Next: "Check the files", Created: taskTime}); err != nil {
		t.Fatal(err)
	}
	if w, err := s.Work(ctx, "worker-3"); err != nil || w.Seen != 3 || w.Pending != 0 {
		t.Errorf("the next worker's work = %+v, %v; want checkpoint 3 seen", w, err)
	}
}
