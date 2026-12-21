package autopilot

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/AMohamed0/relay/internal/storage"
	"github.com/AMohamed0/relay/internal/task"
	"github.com/AMohamed0/relay/internal/terminal"
)

// reviewing is a bench in a workspace where Autopilot is on and every
// provider has room.
func reviewing(t *testing.T, ctx context.Context) (*bench, *Engine) {
	t.Helper()
	b := newBench(t, ctx)
	if err := b.store.SetAutopilot(ctx, "w-1", true); err != nil {
		t.Fatal(err)
	}
	b.left(t, ctx, "claude", "", 60)
	b.left(t, ctx, "codex", "", 70)
	return b, b.engine()
}

// worker is who reports on a task now.
func (b *bench) worker(t *testing.T, ctx context.Context, id string) task.Worker {
	t.Helper()
	made, err := b.store.Task(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	attempt, err := b.store.Attempt(ctx, made.Attempt)
	if err != nil {
		t.Fatal(err)
	}
	return task.Worker{Session: attempt.Session, Task: made.ID, Attempt: attempt.ID}
}

// reports takes in a report as a task's worker would send it, and lets
// Autopilot act on it twice, to show that the second pass adds nothing.
func (b *bench) reports(t *testing.T, ctx context.Context, engine *Engine, id string, kind storage.ReportKind, text string) {
	t.Helper()
	take := map[storage.ReportKind]func(context.Context, task.Worker, string) (storage.InboxItem, bool, error){
		storage.Result: b.router.Tasks.Complete, storage.Findings: b.router.Tasks.Findings,
		storage.Question: b.router.Tasks.Block, storage.Failure: b.router.Tasks.Fail,
	}[kind]
	if _, stored, err := take(ctx, b.worker(t, ctx, id), text); err != nil || !stored {
		t.Fatalf("the %s for task %s: stored %v, %v", kind, id, stored, err)
	}
	for range 2 {
		if err := engine.Settle(ctx); err != nil {
			t.Fatal(err)
		}
	}
}

// tasks returns what the planner delegated, oldest first, and fails unless
// there are as many as expected.
func (b *bench) tasks(t *testing.T, ctx context.Context, want int) []storage.Task {
	t.Helper()
	tasks, err := b.store.Delegated(ctx, "planner")
	if err != nil || len(tasks) != want {
		t.Fatalf("the planner delegated %d tasks, %v; want %d. The log:\n%s", len(tasks), err, want, strings.Join(b.steps(t, ctx), "\n"))
	}
	return tasks
}

// inbox lists what is in the planner's inbox as "kind of task: text", with
// "(read)" after what was read.
func (b *bench) inbox(t *testing.T, ctx context.Context) []string {
	t.Helper()
	items, err := b.store.Inbox(ctx, "planner")
	if err != nil {
		t.Fatal(err)
	}
	out := make([]string, len(items))
	for i, item := range items {
		out[i] = string(item.Kind) + ": " + item.Text
		if !item.Read.IsZero() {
			out[i] += " (read)"
		}
	}
	return out
}

func TestAFinishedFeatureIsReviewedByAnotherModel(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	b, engine := reviewing(t, ctx)
	feature, model, err := b.router.Delegate(ctx, "planner", Feature, "Restore sessions after reconnect\nKeep the same process.", "", "")
	if err != nil || model.Name != "Neon" {
		t.Fatalf("the feature went to %s, %v; want Neon", model.Name, err)
	}
	quick, _, err := b.router.Delegate(ctx, "planner", Quick, "Fix the reset label", "", "")
	if err != nil {
		t.Fatal(err)
	}
	// While the feature is at work there is nothing to review.
	if err := engine.Settle(ctx); err != nil {
		t.Fatal(err)
	}
	b.tasks(t, ctx, 2)

	// A workspace that asks first reviews nothing by itself.
	if err := b.store.SetAutopilot(ctx, "w-1", false); err != nil {
		t.Fatal(err)
	}
	b.reports(t, ctx, engine, feature.ID, storage.Result, "Sessions come back after a reconnect.")
	b.tasks(t, ctx, 2)
	if err := b.store.SetAutopilot(ctx, "w-1", true); err != nil {
		t.Fatal(err)
	}
	// Quick work is not reviewed. The feature is, once, by a model that did not write it.
	b.reports(t, ctx, engine, quick.ID, storage.Result, "The label reads Resets in.")
	review := b.tasks(t, ctx, 3)[2]
	if review.Provider != "codex" || review.Worktree != "" {
		t.Errorf("the review = %+v, want Astra, reading only", review)
	}
	if argv := b.started(t, ctx, review); !slices.Contains(argv, "gpt-6.3-astra") || !slices.Contains(argv, "read-only") {
		t.Errorf("the reviewer runs %q, want Astra in its read-only mode", argv)
	}
	for _, part := range []string{
		"Review the change made for the task below, and change no file yourself.",
		"The change is in the folder " + feature.Worktree + ", a Git worktree on branch relay/" + feature.ID + ".",
		"The task was:\nRestore sessions after reconnect\nKeep the same process.",
		"/relay' task findings \"<what must be fixed>\"",
		"Report complete only when you found nothing that must be fixed.",
	} {
		if !strings.Contains(review.Text, part) {
			t.Errorf("the reviewer is not told %q. It is told:\n%s", part, review.Text)
		}
	}

	// It finds nothing. The feature is finished, and a review is never reviewed.
	b.reports(t, ctx, engine, review.ID, storage.Result, "Read the change and ran its tests. Nothing to fix.")
	b.tasks(t, ctx, 3)
	want := []string{
		`feature: "Restore sessions after reconnect" went to Neon, alone`,
		`quick: "Fix the reset label" went to Haiku`,
		`review: "Review: Restore sessions after reconnect" went to Astra`,
		`review: Astra checked Neon's change. No findings`,
	}
	if log := b.steps(t, ctx); !slices.Equal(log, want) {
		t.Errorf("the log:\n%s\nwant:\n%s", strings.Join(log, "\n"), strings.Join(want, "\n"))
	}
	// The planner has one report for the feature. The review's is filed as read.
	inbox := []string{
		"result: Sessions come back after a reconnect.",
		"result: The label reads Resets in.",
		"result: Read the change and ran its tests. Nothing to fix. (read)",
	}
	if got := b.inbox(t, ctx); !slices.Equal(got, inbox) {
		t.Errorf("the inbox:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(inbox, "\n"))
	}
}

func TestFindingsGoBackAndTwoFailedRoundsMoveTheFeatureUp(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	b, engine := reviewing(t, ctx)
	feature, _, err := b.router.Delegate(ctx, "planner", Feature, "Restore sessions after reconnect", "", "")
	if err != nil {
		t.Fatal(err)
	}
	implementer := b.worker(t, ctx, feature.ID)
	b.atRest(t, ctx, implementer.Session)
	b.reports(t, ctx, engine, feature.ID, storage.Result, "First version.")
	first := b.tasks(t, ctx, 2)[1]
	// Its turn is over, which a provider reports as done.
	b.says(t, ctx, implementer.Session, "stand-in-rests", "done")

	// The review finds something. The implementer is told in its own session, and the feature is open again.
	b.reports(t, ctx, engine, first.ID, storage.Findings, "The reconnect path drops the last message.")
	b.shows(t, ctx, implementer.Session, "The reconnect path drops the last message.")
	b.shows(t, ctx, implementer.Session, "A review of your work on this task found something that must be fixed.")
	if open, err := b.store.Task(ctx, feature.ID); err != nil || open.State != storage.TaskRunning || open.Attempt != implementer.Attempt {
		t.Errorf("the feature = %+v, %v; want it at work again with the same worker", open, err)
	}
	// The result that failed review is withdrawn, and no second review starts before a new result.
	if got := b.inbox(t, ctx); !slices.Equal(got, []string{"findings: The reconnect path drops the last message. (read)"}) {
		t.Errorf("the inbox after the first round: %q", got)
	}
	b.tasks(t, ctx, 2)

	// Its next result is reviewed again, and fails again. That moves the feature up, once.
	b.reports(t, ctx, engine, feature.ID, storage.Result, "Second version.")
	second := b.tasks(t, ctx, 3)[2]
	b.reports(t, ctx, engine, second.ID, storage.Findings, "It still drops the last message.")
	hard := b.tasks(t, ctx, 4)[3]
	if hard.Provider != "claude" || hard.Worktree == "" || !strings.HasPrefix(hard.Text, "Restore sessions after reconnect\n") ||
		!strings.Contains(hard.Text, "The last review found:\nIt still drops the last message.") || !strings.Contains(hard.Text, "on branch relay/"+feature.ID) {
		t.Errorf("moved up as %+v, want the same work for Fable, with what the review found", hard)
	}
	if got := b.inbox(t, ctx); !slices.Equal(got, []string{
		"findings: The reconnect path drops the last message. (read)",
		"findings: It still drops the last message. (read)",
	}) {
		t.Errorf("the inbox after the feature moved up: %q", got)
	}

	// Fable's change is reviewed by another model, never by Fable.
	b.atRest(t, ctx, b.worker(t, ctx, hard.ID).Session)
	b.reports(t, ctx, engine, hard.ID, storage.Result, "Third version.")
	third := b.tasks(t, ctx, 5)[4]
	if third.Provider != "codex" {
		t.Errorf("the review of Fable's change went to %s, want Astra", third.Provider)
	}
	b.reports(t, ctx, engine, third.ID, storage.Findings, "The last message arrives twice now.")
	b.shows(t, ctx, b.worker(t, ctx, hard.ID).Session, "The last message arrives twice now.")
	b.reports(t, ctx, engine, hard.ID, storage.Result, "Fourth version.")
	fourth := b.tasks(t, ctx, 6)[5]
	// It fails on the Hard list too. Nothing is above it, so Relay stops and the person decides.
	b.reports(t, ctx, engine, fourth.ID, storage.Findings, "It arrives twice after a second reconnect.")
	b.tasks(t, ctx, 6)

	want := []string{
		`feature: "Restore sessions after reconnect" went to Neon, alone`,
		`review: "Review: Restore sessions after reconnect" went to Astra`,
		`review: Astra found problems in Neon's change. It went back to Neon, round 1 of 2`,
		`review: "Review: Restore sessions after reconnect" went to Astra`,
		`hard: "Restore sessions after reconnect" went to Fable`,
		`moved: Neon's change to "Restore sessions after reconnect" failed review twice. It moved to the hard list and went to Fable`,
		`review: "Review: Restore sessions after reconnect" went to Astra`,
		`review: Astra found problems in Fable's change. It went back to Fable, round 1 of 2`,
		`review: "Review: Restore sessions after reconnect" went to Astra`,
		`stop: "Restore sessions after reconnect" still fails after moving up to the Hard list. Relay stopped and left it in the Inbox`,
	}
	if log := b.steps(t, ctx); !slices.Equal(log, want) {
		t.Errorf("the log:\n%s\nwant:\n%s", strings.Join(log, "\n"), strings.Join(want, "\n"))
	}
	// What is left for the person: the last result and what its review found.
	inbox := []string{
		"findings: The reconnect path drops the last message. (read)",
		"findings: It still drops the last message. (read)",
		"findings: The last message arrives twice now. (read)",
		"result: Fourth version.",
		"findings: It arrives twice after a second reconnect.",
	}
	if got := b.inbox(t, ctx); !slices.Equal(got, inbox) {
		t.Errorf("the inbox:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(inbox, "\n"))
	}
}

func TestFindingsWaitForAnImplementerThatIsInATurn(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	b, engine := reviewing(t, ctx)
	feature, _, err := b.router.Delegate(ctx, "planner", Feature, "Restore sessions after reconnect", "", "")
	if err != nil {
		t.Fatal(err)
	}
	implementer := b.worker(t, ctx, feature.ID).Session
	b.atRest(t, ctx, implementer)
	b.reports(t, ctx, engine, feature.ID, storage.Result, "First version.")
	review := b.tasks(t, ctx, 2)[1]
	// The implementer went on working after it reported.
	b.says(t, ctx, implementer, "stand-in-works", "working")
	b.reports(t, ctx, engine, review.ID, storage.Findings, "The reconnect path drops the last message.")
	// Nothing is typed into a turn that is under way. The findings wait with the session.
	if strings.Contains(b.screen(t, ctx, implementer), "The reconnect path drops") {
		t.Error("the findings were typed into a session that was working")
	}
	if waiting, err := b.store.Session(ctx, implementer); err != nil || !strings.Contains(waiting.Prompt, "The review found:\nThe reconnect path drops the last message.") {
		t.Errorf("waiting for the implementer: %q, %v; want the findings", waiting.Prompt, err)
	}
}

func TestFindingsStartANewAttemptWhenTheImplementerHasGone(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	b, engine := reviewing(t, ctx)
	feature, _, err := b.router.Delegate(ctx, "planner", Feature, "Restore sessions after reconnect", "", "")
	if err != nil {
		t.Fatal(err)
	}
	gone := b.worker(t, ctx, feature.ID)
	b.reports(t, ctx, engine, feature.ID, storage.Result, "First version.")
	review := b.tasks(t, ctx, 2)[1]
	// The implementer's program ends before the review does.
	live := b.atRest(t, ctx, gone.Session)
	if _, err := b.client.Kill(ctx, live.Address); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		if still, err := b.client.List(ctx, map[string]string{terminal.LabelSession: gone.Session}); err != nil {
			t.Fatal(err)
		} else if len(still) == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the implementer's program never ended")
		}
	}

	b.reports(t, ctx, engine, review.ID, storage.Findings, "The reconnect path drops the last message.")
	again := b.worker(t, ctx, feature.ID)
	if again.Attempt == gone.Attempt || again.Session == gone.Session {
		t.Fatalf("the feature is still with %+v, want a new attempt", again)
	}
	worker, err := b.store.Session(ctx, again.Session)
	if err != nil || worker.Provider != "antigravity" || worker.Model != "gemini-4-neon-high" {
		t.Errorf("the new worker = %+v, %v; want Neon again", worker, err)
	}
	// It works in the same folder, and is told the task and what the review found.
	for _, part := range []string{"Restore sessions after reconnect\n", "An earlier attempt at this task left its work in this folder.", "The review found:\nThe reconnect path drops the last message.", "task complete"} {
		if !strings.Contains(worker.Prompt, part) {
			t.Errorf("the new worker is not told %q. It is told:\n%s", part, worker.Prompt)
		}
	}
	open, err := b.store.Task(ctx, feature.ID)
	if err != nil || open.Worktree != feature.Worktree || open.State == storage.TaskCompleted {
		t.Errorf("the feature = %+v, %v; want it open in the same worktree", open, err)
	}
	if program := b.started(t, ctx, open); !slices.Contains(program, "gemini-4-neon-high") {
		t.Errorf("the new worker runs %q", program)
	}
	if log := b.steps(t, ctx); log[len(log)-1] != `review: Astra found problems in Neon's change. It went back to Neon, round 1 of 2` {
		t.Errorf("the log ends with %q", log[len(log)-1])
	}
}

func TestAReviewWaitsForAModelThatDidNotWriteTheChange(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	b := newBench(t, ctx)
	clock := now
	engine := b.clocked(&clock)
	if err := b.store.SetAutopilot(ctx, "w-1", true); err != nil {
		t.Fatal(err)
	}
	b.left(t, ctx, "claude", "", 60)
	hard, model, err := b.router.Delegate(ctx, "planner", Hard, "Rewrite the scheduler", "", "")
	if err != nil || model.Name != "Fable" {
		t.Fatalf("the hard work went to %s, %v; want Fable", model.Name, err)
	}
	// Astra is out of allowance, and Fable wrote the change. Nobody may review it.
	b.left(t, ctx, "codex", "", 3)
	b.reports(t, ctx, engine, hard.ID, storage.Result, "The scheduler is rewritten.")
	b.tasks(t, ctx, 1)
	stop := `stop: Every model that could review "Rewrite the scheduler" is out of allowance. Relay left its result in the Inbox, not reviewed`
	if log := b.steps(t, ctx); len(log) != 2 || log[1] != stop {
		t.Errorf("the log = %q, want the stop said once", log)
	}
	// Once Astra has room again the review starts.
	clock = clock.Add(time.Minute)
	b.read(t, ctx, usageOf("codex", 70, clock), clock)
	b.read(t, ctx, usageOf("claude", 60, clock), clock)
	if err := engine.Settle(ctx); err != nil {
		t.Fatal(err)
	}
	if review := b.tasks(t, ctx, 2)[1]; review.Provider != "codex" {
		t.Errorf("the review went to %s, want Astra", review.Provider)
	}
}

func TestAReviewThatCannotBeDoneStopsTheLoop(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	b, engine := reviewing(t, ctx)
	asked, _, err := b.router.Delegate(ctx, "planner", Feature, "Restore sessions after reconnect", "", "")
	if err != nil {
		t.Fatal(err)
	}
	failed, _, err := b.router.Delegate(ctx, "planner", Feature, "Show the reset time", "", "")
	if err != nil {
		t.Fatal(err)
	}
	b.reports(t, ctx, engine, asked.ID, storage.Result, "Sessions come back.")
	b.reports(t, ctx, engine, failed.ID, storage.Result, "The reset time is shown.")
	reviews := b.tasks(t, ctx, 4)

	// One review asks the person something. Its question waits, and its answer still counts.
	b.reports(t, ctx, engine, reviews[2].ID, storage.Question, "Which branch is the change compared with?")
	// The other cannot be done at all. It is not tried again.
	b.reports(t, ctx, engine, reviews[3].ID, storage.Failure, "The folder cannot be read.")
	b.tasks(t, ctx, 4)
	b.reports(t, ctx, engine, reviews[2].ID, storage.Result, "Compared with main. Nothing to fix.")
	b.tasks(t, ctx, 4)

	log := b.steps(t, ctx)
	want := []string{
		`stop: The review of "Restore sessions after reconnect" asked a question. It waits for an answer in the Inbox`,
		`stop: The review of "Show the reset time" could not be done. Relay stopped and left it in the Inbox, with the result it was of`,
		`review: Astra checked Neon's change. No findings`,
	}
	if len(log) < 3 || !slices.Equal(log[len(log)-3:], want) {
		t.Errorf("the log:\n%s\nwant it to end with:\n%s", strings.Join(log, "\n"), strings.Join(want, "\n"))
	}
	// Both features keep the one result they gave.
	inbox := []string{
		"result: Sessions come back.",
		"result: The reset time is shown.",
		"question: Which branch is the change compared with? (read)",
		"failure: The folder cannot be read.",
		"result: Compared with main. Nothing to fix. (read)",
	}
	if got := b.inbox(t, ctx); !slices.Equal(got, inbox) {
		t.Errorf("the inbox:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(inbox, "\n"))
	}
}
