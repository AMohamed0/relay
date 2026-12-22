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
	s := b.pushing(t, ctx)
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
