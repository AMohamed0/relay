package autopilot

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/AMohamed0/relay/internal/handoff"
	"github.com/AMohamed0/relay/internal/session"
	"github.com/AMohamed0/relay/internal/storage"
	"github.com/AMohamed0/relay/internal/task"
	"github.com/AMohamed0/relay/internal/terminal"
)

func (b *bench) engine() *Engine {
	return &Engine{Store: b.store, Router: b.router, Now: b.router.Now, Socket: b.router.Tasks.Launcher.Socket, Handoffs: &handoff.Handoffs{Store: b.store, Launcher: b.router.Tasks.Launcher, Auto: true}}
}

// atRest waits until a session's program has told the core it is idle.
func (b *bench) atRest(t *testing.T, ctx context.Context, id string) terminal.Terminal {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		live, err := b.client.List(ctx, map[string]string{terminal.LabelSession: id})
		if err != nil {
			t.Fatal(err)
		}
		if len(live) == 1 && live[0].Status != nil && live[0].Status.State == "idle" {
			return live[0]
		}
		if time.Now().After(deadline) {
			t.Fatalf("session %s never came to rest: %+v", id, live)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// ready is a bench in a workspace where Autopilot is on and every
// provider has room.
func ready(t *testing.T, ctx context.Context) (*bench, *Engine) {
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

// settles lets Autopilot act twice, to show that the second pass adds nothing.
func settles(t *testing.T, ctx context.Context, engine *Engine) {
	t.Helper()
	for range 2 {
		if err := engine.Settle(ctx); err != nil {
			t.Fatal(err)
		}
	}
}

// reports takes in a report as a task's worker would send it.
func (b *bench) reports(t *testing.T, ctx context.Context, engine *Engine, id string, kind storage.ReportKind, text string) {
	t.Helper()
	take := map[storage.ReportKind]func(context.Context, task.Worker, string) (storage.InboxItem, bool, error){
		storage.Result: b.router.Tasks.Complete, storage.Findings: b.router.Tasks.Findings,
		storage.Question: b.router.Tasks.Block, storage.Failure: b.router.Tasks.Fail,
	}[kind]
	if _, stored, err := take(ctx, b.worker(t, ctx, id), text); err != nil || !stored {
		t.Fatalf("the %s for task %s: stored %v, %v", kind, id, stored, err)
	}
	settles(t, ctx, engine)
}

// resting is a session at rest in the workspace's checkout, on Fable.
func (b *bench) resting(t *testing.T, ctx context.Context) storage.Session {
	t.Helper()
	s, err := b.router.Tasks.Launcher.Start(ctx, session.Request{
		Workspace: "w-1", Provider: "claude", Title: "Table", Model: "fable", Mode: "acceptEdits",
	})
	if err != nil {
		t.Fatal(err)
	}
	b.atRest(t, ctx, s.ID)
	return s
}

func (b *bench) steps(t *testing.T, ctx context.Context) []string {
	t.Helper()
	steps, err := b.store.Steps(ctx, "w-1", now.Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	out := make([]string, len(steps))
	for i, step := range steps {
		out[i] = step.Kind + ": " + step.Text
	}
	return out
}

func TestAutopilotHandsWorkOnWhenItsProviderRunsOut(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	b := newBench(t, ctx)
	engine := b.engine()
	working, err := b.router.Tasks.Launcher.Start(ctx, session.Request{Workspace: "w-1", Provider: "claude", Title: "Session recovery", Model: "opus", Mode: "acceptEdits"})
	if err != nil {
		t.Fatal(err)
	}
	b.atRest(t, ctx, working.ID)
	b.left(t, ctx, "claude", "", 4)
	b.left(t, ctx, "antigravity", "Gemini Models", 0)
	b.left(t, ctx, "codex", "", 70)

	// The workspace asks first: nothing moves by itself.
	if err := engine.Settle(ctx); err != nil {
		t.Fatal(err)
	}
	if sessions, _ := b.store.Sessions(ctx); len(sessions) != 2 {
		t.Fatalf("with Autopilot off there are %d sessions, want the planner and the one at work", len(sessions))
	}
	if err := b.store.SetAutopilot(ctx, "w-1", true); err != nil {
		t.Fatal(err)
	}
	if err := engine.Settle(ctx); err != nil {
		t.Fatal(err)
	}
	sessions, err := b.store.Sessions(ctx)
	if err != nil || len(sessions) != 3 {
		t.Fatalf("after the handoff there are %d sessions, %v; want one more", len(sessions), err)
	}
	receiver := sessions[2]
	if receiver.Provider != "codex" || receiver.Model != "gpt-6.2-sol" || receiver.Mode != "workspace-write" || receiver.Title != "Session recovery" {
		t.Errorf("the work went to %+v, want Sol: Neon is used up and Opus is the one that ran out", receiver)
	}
	if work, err := b.store.Work(ctx, working.ID); err != nil || work.Holder != receiver.ID || work.Checkpoint != 1 {
		t.Errorf("the work = %+v, %v; want it with the receiver, from a checkpoint", work, err)
	}
	// The session that ran out is parked, not stopped.
	if still := b.atRest(t, ctx, working.ID); !still.Live() {
		t.Error("the session that handed off was stopped")
	}
	if log := b.steps(t, ctx); len(log) != 1 || log[0] != `handoff: Opus was down to its last allowance on "Session recovery". Sol continued from checkpoint 1` {
		t.Errorf("the log = %q", log)
	}
	// Another pass finds nothing left to do.
	if err := engine.Settle(ctx); err != nil {
		t.Fatal(err)
	}
	if again, _ := b.store.Sessions(ctx); len(again) != 3 || len(b.steps(t, ctx)) != 1 {
		t.Errorf("a second pass acted again: %d sessions, log %q", len(again), b.steps(t, ctx))
	}
}

// A session that may only read stays that way when its work is handed on:
// the receiver starts in its own provider's mode for reading.
func TestAHandoffGivesTheReceiverNoMoreThanTheSenderHad(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	b := newBench(t, ctx)
	engine := b.engine()
	reading, err := b.router.Tasks.Launcher.Start(ctx, session.Request{Workspace: "w-1", Provider: "claude", Title: "Read the parser", Model: "opus", Mode: "plan"})
	if err != nil {
		t.Fatal(err)
	}
	b.atRest(t, ctx, reading.ID)
	b.left(t, ctx, "claude", "", 4)
	b.left(t, ctx, "antigravity", "Gemini Models", 0)
	b.left(t, ctx, "codex", "", 70)
	if err := b.store.SetAutopilot(ctx, "w-1", true); err != nil {
		t.Fatal(err)
	}
	if err := engine.Settle(ctx); err != nil {
		t.Fatal(err)
	}
	sessions, err := b.store.Sessions(ctx)
	if err != nil || len(sessions) != 3 {
		t.Fatalf("after the handoff there are %d sessions, %v; want one more", len(sessions), err)
	}
	if receiver := sessions[2]; receiver.Provider != "codex" || receiver.Mode != "read-only" {
		t.Errorf("the work went to %s in mode %q, want Codex reading only", receiver.Provider, receiver.Mode)
	}
}

// A session that asks before each edit hands on to one that asks as well, in
// a mode its own provider can start in.
func TestAHandoffKeepsAskingBeforeEdits(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ from, mode, to, want string }{
		{"claude", "manual", "antigravity", "default"},
		{"claude", "manual", "codex", "read-only"},
		{"claude", "dontAsk", "codex", "read-only"},
		{"antigravity", "default", "claude", "manual"},
		{"claude", "plan", "antigravity", "plan"},
		{"codex", "read-only", "claude", "plan"},
		{"claude", "acceptEdits", "codex", "workspace-write"},
		{"claude", "auto", "antigravity", "accept-edits"},
	} {
		if got := receiverMode(storage.Session{Provider: c.from, Mode: c.mode}, c.to); got != c.want {
			t.Errorf("%s in %s hands on to %s in %q, want %q", c.from, c.mode, c.to, got, c.want)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	b := newBench(t, ctx)
	engine := b.engine()
	if err := b.store.SetAutopilot(ctx, "w-1", true); err != nil {
		t.Fatal(err)
	}
	asking, err := b.router.Tasks.Launcher.Start(ctx, session.Request{Workspace: "w-1", Provider: "claude", Title: "Session recovery", Model: "opus", Mode: "manual"})
	if err != nil {
		t.Fatal(err)
	}
	b.atRest(t, ctx, asking.ID)
	b.left(t, ctx, "claude", "", 4)
	if err := engine.Settle(ctx); err != nil {
		t.Fatal(err)
	}
	if receiver, err := b.store.Session(ctx, b.holder(t, ctx, asking.ID)); err != nil || receiver.Provider != "antigravity" || receiver.Mode != "default" {
		t.Errorf("the work went to %s in mode %q, %v; want Antigravity asking before edits", receiver.Provider, receiver.Mode, err)
	}
}

func TestAutopilotStopsWhenNobodyCanTakeOver(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	b := newBench(t, ctx)
	engine := b.engine()
	if err := b.store.SetAutopilot(ctx, "w-1", true); err != nil {
		t.Fatal(err)
	}
	working, err := b.router.Tasks.Launcher.Start(ctx, session.Request{Workspace: "w-1", Provider: "claude", Title: "Session recovery", Model: "opus", Mode: "acceptEdits"})
	if err != nil {
		t.Fatal(err)
	}
	b.atRest(t, ctx, working.ID)
	b.left(t, ctx, "claude", "", 0)
	b.left(t, ctx, "antigravity", "Gemini Models", 2)
	b.left(t, ctx, "codex", "", 5)
	for range 2 {
		if err := engine.Settle(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if sessions, _ := b.store.Sessions(ctx); len(sessions) != 2 {
		t.Errorf("with every model out there are %d sessions, want nothing new", len(sessions))
	}
	// It says so once, however often it looks.
	if log := b.steps(t, ctx); len(log) != 1 || !strings.HasPrefix(log[0], "stop: Every model that could take over") {
		t.Errorf("the log = %q, want one stop", log)
	}
}

func TestAFeatureThatCannotBeFinishedMovesUpOnce(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	b := newBench(t, ctx)
	engine := b.engine()
	if err := b.store.SetAutopilot(ctx, "w-1", true); err != nil {
		t.Fatal(err)
	}
	b.left(t, ctx, "claude", "", 60)
	feature, model, err := b.router.Delegate(ctx, "planner", Feature, "Restore sessions after reconnect", "", "")
	if err != nil || model.Name != "Neon" {
		t.Fatalf("the feature went to %s, %v; want Neon", model.Name, err)
	}
	// fail reports, as the task's worker would, that it cannot finish.
	fail := func(made storage.Task) {
		t.Helper()
		attempt, err := b.store.Attempt(ctx, made.Attempt)
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := b.router.Tasks.Fail(ctx, task.Worker{Session: attempt.Session, Task: made.ID, Attempt: attempt.ID}, "The reconnect path needs a redesign."); err != nil {
			t.Fatal(err)
		}
	}
	// While it is at work there is nothing to move.
	if err := engine.Settle(ctx); err != nil {
		t.Fatal(err)
	}
	fail(feature)
	for range 2 {
		if err := engine.Settle(ctx); err != nil {
			t.Fatal(err)
		}
	}
	tasks, err := b.store.Delegated(ctx, "planner")
	if err != nil || len(tasks) != 2 {
		t.Fatalf("tasks = %d, %v; want the failed feature and the one that moved up", len(tasks), err)
	}
	hard := tasks[1]
	if hard.Provider != "claude" || hard.Text != feature.Text || hard.Worktree == "" {
		t.Errorf("moved up as %+v, want the same work on the Hard list's first model with room, Fable", hard)
	}
	if argv := b.started(t, ctx, hard); !slices.Contains(argv, "fable") {
		t.Errorf("the Hard list's worker runs %q, want the Fable model", argv)
	}
	// It fails there too. Nothing is above the Hard list, so Relay stops.
	fail(hard)
	for range 2 {
		if err := engine.Settle(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if tasks, _ := b.store.Delegated(ctx, "planner"); len(tasks) != 2 {
		t.Errorf("after failing on the Hard list there are %d tasks, want no third", len(tasks))
	}
	log := b.steps(t, ctx)
	want := []string{
		`feature: "Restore sessions after reconnect" went to Neon, alone`,
		`hard: "Restore sessions after reconnect" went to Fable`,
		`moved: Neon could not finish "Restore sessions after reconnect". It moved to the hard list and went to Fable`,
		`stop: "Restore sessions after reconnect" still fails after moving up to the Hard list. Relay stopped and left it in the Inbox`,
	}
	if !slices.Equal(log, want) {
		t.Errorf("the log:\n%s\nwant:\n%s", strings.Join(log, "\n"), strings.Join(want, "\n"))
	}
}

// A finished feature goes to its parent, and nothing is started to check it.
func TestAFinishedFeatureGoesToItsParentUnchecked(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	b, engine := ready(t, ctx)
	main := b.resting(t, ctx)
	feature, _, err := b.router.Delegate(ctx, main.ID, Feature, "Add sign-in", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if feature.Unattended {
		t.Error("a worker that writes runs unattended")
	}
	b.reports(t, ctx, engine, feature.ID, storage.Result, "Sign-in is added.")
	b.shows(t, ctx, main.ID, "Sign-in is added.")
	if made, err := b.store.Delegated(ctx, main.ID); err != nil || len(made) != 1 {
		t.Errorf("%d tasks, %v; want the feature alone", len(made), err)
	}
}

// Work that moves up is held to the same criteria, under the same name.
func TestWorkThatMovesUpKeepsItsCriteria(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	b, engine := ready(t, ctx)
	const criteria = "Quote every field that holds a comma."
	feature, _, err := b.router.DelegateWith(ctx, Delegation{Parent: "planner", Role: Feature, Text: "Export the table as CSV", Criteria: criteria, Title: "CSV export"})
	if err != nil {
		t.Fatal(err)
	}
	b.reports(t, ctx, engine, feature.ID, storage.Failure, "The writer needs a redesign.")
	tasks, err := b.store.Delegated(ctx, "planner")
	if err != nil || len(tasks) != 2 {
		t.Fatalf("tasks = %d, %v; want the failed feature and the one that moved up", len(tasks), err)
	}
	hard, err := b.store.Session(ctx, b.worker(t, ctx, tasks[1].ID).Session)
	if err != nil || tasks[1].Criteria != criteria || hard.Title != "CSV export" || !strings.Contains(hard.Prompt, criteria) {
		t.Errorf("moved up with criteria %q to %q, %v, told:\n%s", tasks[1].Criteria, hard.Title, err, hard.Prompt)
	}
}

// Switching Autopilot on starts no turns over reports from before.
func TestReportsFromBeforeAutopilotAreNotTyped(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	b := newBench(t, ctx)
	engine := b.engine()
	main := b.resting(t, ctx)
	report := func(text string) {
		t.Helper()
		made, err := b.router.Tasks.Delegate(ctx, task.Request{Parent: main.ID, Provider: "codex", Text: "Look at the parser"})
		if err != nil {
			t.Fatal(err)
		}
		b.reports(t, ctx, engine, made.ID, storage.Result, text)
	}
	report("The old report.")
	if err := b.store.SetAutopilot(ctx, "w-1", true); err != nil {
		t.Fatal(err)
	}
	settles(t, ctx, engine)
	report("The new report.")
	b.shows(t, ctx, main.ID, "The new report.")
	if screen := b.screen(t, ctx, main.ID); strings.Contains(screen, "The old report.") {
		t.Errorf("the old report was typed as well:\n%s", screen)
	}
}

func TestQuickWorkStartsAtMediumThinking(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	b := newBench(t, ctx)
	if err := b.store.SetAutopilot(ctx, "w-1", true); err != nil {
		t.Fatal(err)
	}
	// Haiku is out, so the quick fix goes to the next on its list, a Codex model.
	b.left(t, ctx, "claude", "", 2)
	quick, model, err := b.router.Delegate(ctx, "planner", Quick, "Fix the reset label", "", "")
	if err != nil || model.Name != "Luna" {
		t.Fatalf("the quick fix went to %s, %v; want Luna", model.Name, err)
	}
	if argv := b.started(t, ctx, quick); !slices.Contains(argv, "medium") || !slices.Contains(argv, "gpt-6-luna") {
		t.Errorf("the quick fix runs %q, want Luna at medium thinking", argv)
	}
	// Other work keeps the provider's own level.
	feature, _, err := b.router.Delegate(ctx, "planner", Feature, "Restore sessions", "", "")
	if err != nil {
		t.Fatal(err)
	}
	for _, arg := range b.started(t, ctx, feature) {
		if strings.Contains(arg, "effort") {
			t.Errorf("a feature was started with a thinking level of Relay's choosing: %q", arg)
		}
	}
}
