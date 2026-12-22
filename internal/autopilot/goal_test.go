package autopilot

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/AMohamed0/relay/internal/events"
	"github.com/AMohamed0/relay/internal/storage"
)

// aiming is a session at rest on Fable with a goal to be checked, in a
// workspace where Autopilot is off.
func aiming(t *testing.T, ctx context.Context, codex float64) (*bench, *Engine, storage.Session) {
	t.Helper()
	b := newBench(t, ctx)
	b.left(t, ctx, "claude", "", 60)
	b.left(t, ctx, "codex", "", codex)
	s := b.resting(t, ctx)
	b.aims(t, ctx, s.ID, "Every endpoint has a test")
	return b, b.engine(), s
}

func (b *bench) aims(t *testing.T, ctx context.Context, id, goal string) {
	t.Helper()
	if err := b.store.KeepGoal(ctx, storage.GoalCheck{Session: id, Goal: goal, Since: "c0ffee", State: storage.GoalOpen, Created: now, Updated: now}); err != nil {
		t.Fatal(err)
	}
}

// says it met its goal, and ends its turn.
func (b *bench) arrives(t *testing.T, ctx context.Context, id, turn string) {
	t.Helper()
	b.completesGoal(t, ctx, id, turn, "Every endpoint has a test")
}
func (b *bench) completesGoal(t *testing.T, ctx context.Context, id, turn, objective string) {
	t.Helper()
	for _, e := range []events.Event{
		{Kind: events.GoalEnded, Goal: events.GoalChange{Objective: objective}, Digest: "goal-" + turn},
		{Kind: events.TurnEnded, Turn: turn, Result: "All endpoints are tested.", Digest: turn},
	} {
		e.Provider, e.Session = "claude", "conv-1"
		if _, err := b.store.Record(ctx, id, e, now); err != nil {
			t.Fatal(err)
		}
	}
}

func (b *bench) goal(t *testing.T, ctx context.Context, id string, want storage.GoalState) storage.GoalCheck {
	t.Helper()
	g, err := b.store.GoalCheck(ctx, id)
	if err != nil || g.State != want {
		t.Fatalf("the goal = %+v, %v; want it %s", g, err, want)
	}
	return g
}

func (b *bench) checks(t *testing.T, ctx context.Context, id string, want int) []storage.Task {
	t.Helper()
	made, err := b.store.Delegated(ctx, id)
	if err != nil || len(made) != want {
		t.Fatalf("%d checks, %v; want %d", len(made), err, want)
	}
	return made
}

func TestAFinishedGoalIsCheckedOnceByAnotherTool(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	b, engine, s := aiming(t, ctx, 70)
	// A turn that ends short of the goal starts nothing.
	if _, err := b.store.Record(ctx, s.ID, events.Event{Kind: events.TurnEnded, Provider: "claude", Session: "conv-1", Turn: "t-0", Digest: "t-0"}, now); err != nil {
		t.Fatal(err)
	}
	settles(t, ctx, engine)
	b.checks(t, ctx, s.ID, 0)

	// Something the turn started still runs, so the check waits for it.
	if err := b.store.SetSessionBackground(ctx, s.ID, true); err != nil {
		t.Fatal(err)
	}
	b.arrives(t, ctx, s.ID, "t-1")
	settles(t, ctx, engine)
	b.checks(t, ctx, s.ID, 0)
	if err := b.store.SetSessionBackground(ctx, s.ID, false); err != nil {
		t.Fatal(err)
	}
	settles(t, ctx, engine)
	check := b.checks(t, ctx, s.ID, 1)[0]
	if check.Provider != "codex" || check.Worktree != "" || !check.Unattended {
		t.Errorf("the check = %+v, want another tool that reads only and asks nothing", check)
	}
	for _, part := range []string{"Every endpoint has a test", "c0ffee", "All endpoints are tested.", "a claim to check"} {
		if !strings.Contains(check.Text, part) {
			t.Errorf("the checker is not told %q:\n%s", part, check.Text)
		}
	}
	if g := b.goal(t, ctx, s.ID, storage.GoalChecking); g.Task != check.ID || g.Model != "Astra" {
		t.Errorf("the goal = %+v, want it with its check", g)
	}

	b.reports(t, ctx, engine, check.ID, storage.Findings, "The export endpoint has no test.")
	if g := b.goal(t, ctx, s.ID, storage.GoalMissing); g.Report != "The export endpoint has no test." || !g.Told {
		t.Errorf("the goal = %+v, want the report, and the session told", g)
	}
	b.shows(t, ctx, s.ID, "The export endpoint has no test.")
	b.shows(t, ctx, s.ID, "not a message from the person")

	// The session puts it right. That is the end of it.
	b.says(t, ctx, s.ID, "stand-in-rests", "done")
	b.arrives(t, ctx, s.ID, "t-2")
	settles(t, ctx, engine)
	b.checks(t, ctx, s.ID, 1)
	b.goal(t, ctx, s.ID, storage.GoalMissing)
}

func TestAGoalFoundMetCostsTheSessionNothingMore(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	b, engine, s := aiming(t, ctx, 70)
	b.arrives(t, ctx, s.ID, "t-1")
	settles(t, ctx, engine)
	check := b.checks(t, ctx, s.ID, 1)[0]
	b.reports(t, ctx, engine, check.ID, storage.Result, "All nine endpoints have one.")
	if g := b.goal(t, ctx, s.ID, storage.GoalMet); g.Report != "All nine endpoints have one." {
		t.Errorf("the report = %q", g.Report)
	}
	if told, err := b.store.Session(ctx, s.ID); err != nil || told.Prompt != "" {
		t.Errorf("the session was sent %q, %v; want nothing", told.Prompt, err)
	}
	if log := b.steps(t, ctx); !slices.Contains(log, `review: Astra found nothing missing from the goal of "Table"`) {
		t.Errorf("the log = %q", log)
	}
}

func TestAGoalNobodyCanCheckSaysSoAndIsNotTriedAgain(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	b, engine, s := aiming(t, ctx, 3)
	b.arrives(t, ctx, s.ID, "t-1")
	settles(t, ctx, engine)
	b.checks(t, ctx, s.ID, 0)
	if g := b.goal(t, ctx, s.ID, storage.GoalUnchecked); !strings.Contains(g.Report, "allowance") {
		t.Errorf("the reason = %q", g.Report)
	}
	later := now.Add(time.Minute)
	b.read(t, ctx, usageOf("codex", 70, later), later)
	settles(t, ctx, engine)
	b.checks(t, ctx, s.ID, 0)
}

func TestAGoalsCheckThatWasClosedLeavesNothingWaiting(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	b, engine, s := aiming(t, ctx, 70)
	b.arrives(t, ctx, s.ID, "t-1")
	settles(t, ctx, engine)
	check := b.checks(t, ctx, s.ID, 1)[0]
	if err := b.router.Tasks.Launcher.End(ctx, b.worker(t, ctx, check.ID).Session); err != nil {
		t.Fatal(err)
	}
	settles(t, ctx, engine)
	if g := b.goal(t, ctx, s.ID, storage.GoalUnchecked); !strings.Contains(g.Report, "Astra stopped") {
		t.Errorf("the reason = %q", g.Report)
	}
	b.checks(t, ctx, s.ID, 1)
}

func TestTheOutcomeForAnEarlierGoalIsNotShownForTheNext(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	b, engine, s := aiming(t, ctx, 70)
	b.arrives(t, ctx, s.ID, "t-1")
	settles(t, ctx, engine)
	check := b.checks(t, ctx, s.ID, 1)[0]
	b.aims(t, ctx, s.ID, "The docs are up to date")
	b.reports(t, ctx, engine, check.ID, storage.Findings, "The export endpoint has no test.")
	if g := b.goal(t, ctx, s.ID, storage.GoalOpen); g.Report != "" {
		t.Errorf("the new goal shows %q", g.Report)
	}
	if told, err := b.store.Session(ctx, s.ID); err != nil || told.Prompt != "" {
		t.Errorf("the session was sent %q, %v; want nothing", told.Prompt, err)
	}
	// A session that is closed has nobody waiting for its goal.
	b.arrives(t, ctx, s.ID, "stale")
	b.goal(t, ctx, s.ID, storage.GoalOpen)
	b.completesGoal(t, ctx, s.ID, "t-2", "The docs are up to date")
	b.goal(t, ctx, s.ID, storage.GoalReached)
	if err := b.router.Tasks.Launcher.End(ctx, s.ID); err != nil {
		t.Fatal(err)
	}
	settles(t, ctx, engine)
	b.checks(t, ctx, s.ID, 1)
	if _, err := b.store.GoalCheck(ctx, s.ID); !errors.Is(err, storage.ErrNotFound) {
		t.Errorf("a closed session's goal: %v, want it forgotten", err)
	}
}

// However a checker's turn comes to its end, and whatever its provider then
// says of itself, a goal is not shown as being checked for good.
func TestACheckerThatNeverReportsLeavesTheGoalUnchecked(t *testing.T) {
	t.Parallel()
	for name, end := range map[string]struct {
		rests string
		event events.Event
	}{
		"usage limit": {"done", events.Event{Kind: events.TurnFailed, Turn: "t-1", Detail: "You've hit your usage limit."}},
		"API error":   {"done", events.Event{Kind: events.TurnFailed, Turn: "t-1", Detail: "API Error: 500 internal error"}},
		"signed out":  {"error", events.Event{Kind: events.TurnFailed, Turn: "t-1", Detail: "Codex is signed out."}},
		"stopped":     {"done", events.Event{Kind: events.Interrupted, Detail: "stopped by the person"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			defer cancel()
			b, engine, s := aiming(t, ctx, 70)
			b.arrives(t, ctx, s.ID, "t-1")
			settles(t, ctx, engine)
			check := b.checks(t, ctx, s.ID, 1)[0]
			checker := b.worker(t, ctx, check.ID).Session
			b.atRest(t, ctx, checker)
			word := map[string]string{"done": "stand-in-rests", "error": "stand-in-errs"}[end.rests]
			b.says(t, ctx, checker, word, end.rests)
			end.event.Provider, end.event.Session, end.event.Digest = "codex", "conv-2", "t-1"
			if _, err := b.store.Record(ctx, checker, end.event, now); err != nil {
				t.Fatal(err)
			}
			late := *engine
			late.Now = func() time.Time { return time.Now().Add(2 * silence) }
			settles(t, ctx, &late)
			b.goal(t, ctx, s.ID, storage.GoalUnchecked)
			b.checks(t, ctx, s.ID, 1)
		})
	}
}

// A check stays with the model that began it when that model runs low: the
// lists would hand it to another, which may be the one that did the work.
func TestAGoalsCheckIsNotHandedOn(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	b, _, s := aiming(t, ctx, 70)
	if err := b.store.SetAutopilot(ctx, "w-1", true); err != nil {
		t.Fatal(err)
	}
	clock := now
	engine := b.clocked(&clock)
	b.arrives(t, ctx, s.ID, "t-1")
	settles(t, ctx, engine)
	check := b.checks(t, ctx, s.ID, 1)[0]
	checker := b.worker(t, ctx, check.ID).Session
	b.atRest(t, ctx, checker)
	clock = clock.Add(time.Minute)
	b.read(t, ctx, usageOf("codex", 4, clock), clock)
	settles(t, ctx, engine)
	if after := b.worker(t, ctx, check.ID).Session; after != checker {
		t.Fatalf("the check was handed on: %q", b.steps(t, ctx))
	}

	// Its program then stops, with too little left to start it again. The
	// check still goes to nobody else, and the goal does not wait for it.
	if _, err := b.store.Record(ctx, checker, events.Event{Kind: events.SessionStarted, Provider: "codex", Session: "conv-2", Digest: "s-1"}, clock); err != nil {
		t.Fatal(err)
	}
	killAndWait(t, ctx, b.client, checker)
	if n, err := b.router.Tasks.ReconcileExits(ctx); err != nil || n != 1 {
		t.Fatalf("the exit was recorded %d times, %v; want once", n, err)
	}
	settles(t, ctx, engine)
	if after := b.worker(t, ctx, check.ID).Session; after != checker {
		t.Fatalf("the check was handed on after its program stopped: %q", b.steps(t, ctx))
	}
	b.goal(t, ctx, s.ID, storage.GoalUnchecked)
}
