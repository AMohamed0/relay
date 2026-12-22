package storage

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/AMohamed0/relay/internal/events"
)

func TestAGoalIsFollowedByWhatItsSessionReports(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	at := time.UnixMilli(1_760_000_000_000)
	for name, test := range map[string]struct {
		state  GoalState
		byTurn bool
		kinds  []events.Kind
		want   GoalState
	}{
		"a turn that ends short of it":      {state: GoalOpen, kinds: []events.Kind{events.TurnEnded}, want: GoalOpen},
		"the provider calls it met":         {state: GoalOpen, kinds: []events.Kind{events.GoalEnded, events.TurnEnded}, want: GoalReached},
		"the turn then fails":               {state: GoalOpen, kinds: []events.Kind{events.GoalEnded, events.TurnFailed}, want: GoalUnchecked},
		"stopped on the way":                {state: GoalOpen, kinds: []events.Kind{events.Interrupted}, want: GoalOpen},
		"a session that took over the work": {state: GoalOpen, byTurn: true, kinds: []events.Kind{events.TurnEnded}, want: GoalReached},
		"a check that ran is not run again": {state: GoalMissing, kinds: []events.Kind{events.GoalEnded, events.TurnEnded}, want: GoalMissing},
		"a check that runs is let finish":   {state: GoalChecking, kinds: []events.Kind{events.Interrupted}, want: GoalChecking},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := open(t, filepath.Join(t.TempDir(), "relay.db"))
			planned(t, s)
			if err := s.KeepGoal(ctx, GoalCheck{Session: "planner", Goal: "Ship", State: test.state, ByTurn: test.byTurn, Created: at, Updated: at}); err != nil {
				t.Fatal(err)
			}
			for i, kind := range test.kinds {
				if _, err := s.Record(ctx, "planner", events.Event{Kind: kind, Goal: events.GoalChange{Objective: "Ship"}, Provider: "claude", Session: "c-1", Digest: string(kind) + string(rune('0'+i))}, at); err != nil {
					t.Fatal(err)
				}
			}
			if g, err := s.GoalCheck(ctx, "planner"); err != nil || g.State != test.want {
				t.Errorf("the goal = %+v, %v; want it %s", g, err, test.want)
			}
		})
	}
}

func TestACheckCutShortWhileStartingIsNotStartedTwice(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	at := time.UnixMilli(1_760_000_000_000)
	s := open(t, filepath.Join(t.TempDir(), "relay.db"))
	planned(t, s)
	if err := s.KeepGoal(ctx, GoalCheck{Session: "planner", Goal: "Ship", State: GoalReached, Created: at, Updated: at}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []bool{true, false} {
		if mine, err := s.ClaimGoal(ctx, "planner", at); err != nil || mine != want {
			t.Fatalf("claimed %v, %v; want %v", mine, err, want)
		}
	}
	if err := s.ReleaseGoalClaims(ctx, at); err != nil {
		t.Fatal(err)
	}
	if g, err := s.GoalCheck(ctx, "planner"); err != nil || g.State != GoalUnchecked || g.Report == "" {
		t.Errorf("the goal = %+v, %v; want it unchecked, with why", g, err)
	}
	// One whose task was made is followed.
	if err := s.KeepGoal(ctx, GoalCheck{Session: "planner", Goal: "Ship", State: GoalStarting, Created: at, Updated: at}); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateDelegation(ctx, Task{ID: "t-1", Workspace: "w-1", Parent: "planner", Provider: "codex", Text: "Check", Attempt: "a-1", Created: at},
		Session{ID: "s-2", Workspace: "w-1", Provider: "codex", Title: "Check", Created: at}, ""); err != nil {
		t.Fatal(err)
	}
	if err := s.RouteWork(ctx, RoutedWork{Task: "t-1", Role: "review", Model: "Astra", GateSession: "planner", GateKind: GateGoal}); err != nil {
		t.Fatal(err)
	}
	if err := s.ReleaseGoalClaims(ctx, at); err != nil {
		t.Fatal(err)
	}
	if g, err := s.GoalCheck(ctx, "planner"); err != nil || g.State != GoalChecking || g.Task != "t-1" || g.Model != "Astra" {
		t.Errorf("the goal = %+v, %v; want it with the check that was made", g, err)
	}
}

func TestAGoalGoesWithTheWorkToTheSessionThatTakesItOver(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := open(t, filepath.Join(t.TempDir(), "relay.db"))
	planned(t, s)
	if err := s.KeepGoal(ctx, GoalCheck{Session: "planner", Goal: "Ship", State: GoalOpen, Created: taskTime, Updated: taskTime}); err != nil {
		t.Fatal(err)
	}
	c, err := s.SaveCheckpoint(ctx, Checkpoint{Session: "planner", Objective: "Ship", Next: "Carry on", Created: taskTime})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.CreateHandoff(ctx, Handoff{
		ID: "h-1", Work: c.Work, Checkpoint: c.Number, Sender: "planner", Receiver: "next", Provider: "codex", Title: "Plan", Mode: "workspace-write", Text: "Carry on", Created: taskTime,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Transfer(ctx, "h-1", taskTime); err != nil {
		t.Fatal(err)
	}
	// It was given the work and not the /goal command, so its turn's end is the goal's.
	if g, err := s.GoalCheck(ctx, "next"); err != nil || g.Goal != "Ship" || !g.ByTurn {
		t.Errorf("the receiver's goal = %+v, %v", g, err)
	}
}

func TestGoalSettlementSurvivesFailedEnqueue(t *testing.T) {
	ctx := context.Background()
	s := open(t, filepath.Join(t.TempDir(), "relay.db"))
	planned(t, s)
	at := taskTime
	if err := s.CreateDelegation(ctx, Task{ID: "check", Workspace: "w-1", Parent: "planner", Provider: "codex", Text: "Review", Attempt: "a-1", Created: at}, Session{ID: "checker", Workspace: "w-1", Provider: "codex", Title: "Check", Created: at}, ""); err != nil {
		t.Fatal(err)
	}
	if err := s.RouteWork(ctx, RoutedWork{Task: "check", Role: "review", Model: "Astra", GateSession: "planner", GateKind: GateGoal}); err != nil {
		t.Fatal(err)
	}
	if err := s.KeepGoal(ctx, GoalCheck{Session: "planner", Task: "check", Goal: "Ship", State: GoalChecking, Created: at, Updated: at}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, "CREATE TRIGGER fail_prompt BEFORE UPDATE OF prompt ON sessions BEGIN SELECT RAISE(ABORT,'interrupted'); END"); err != nil {
		t.Fatal(err)
	}
	settle := func() (bool, error) {
		return s.SettleGoal(ctx, "planner", "check", GoalMissing, "gap", "follow up", at)
	}
	if _, err := settle(); err == nil {
		t.Fatal("expected write failure")
	}
	if g, err := s.GoalCheck(ctx, "planner"); err != nil || g.State != GoalChecking || g.Told {
		t.Fatalf("partial settlement: %+v %v", g, err)
	}
	if _, err := s.db.ExecContext(ctx, "DROP TRIGGER fail_prompt"); err != nil {
		t.Fatal(err)
	}
	if err := s.RestorePrompt(ctx, "planner", "pending"); err != nil {
		t.Fatal(err)
	}
	if ok, err := settle(); err != nil || ok {
		t.Fatal("overwrote waiting prompt", err)
	}
	if text, err := s.TakePrompt(ctx, "planner"); err != nil || text != "pending" {
		t.Fatal(text, err)
	}
	if ok, err := settle(); err != nil || !ok {
		t.Fatal("could not retry", err)
	}
	if g, err := s.GoalCheck(ctx, "planner"); err != nil || g.State != GoalMissing || !g.Told || g.Report != "gap" {
		t.Fatal(g, err)
	}
	if text, err := s.TakePrompt(ctx, "planner"); err != nil || text != "follow up" {
		t.Fatal(text, err)
	}
	if ok, err := settle(); err != nil || ok {
		t.Fatal("duplicate settlement", err)
	}
}

func TestOnlyTheAcceptedGoalCanFinishItsCheck(t *testing.T) {
	ctx := context.Background()
	s := open(t, filepath.Join(t.TempDir(), "relay.db"))
	planned(t, s)
	accepted := events.GoalChange{Objective: "B", Check: true, Key: "thread:2"}
	for _, event := range []events.Event{
		{Kind: events.GoalChanged, Goal: accepted},
		{Kind: events.GoalEnded, Goal: events.GoalChange{Objective: "A", Key: "thread:2"}, Digest: "wrong-objective"},
		{Kind: events.GoalEnded, Goal: events.GoalChange{Objective: "B", Key: "thread:1"}, Digest: "previous"},
		{Kind: events.GoalEnded, Digest: "unknown"},
		{Kind: events.GoalEnded, Goal: accepted, Digest: "current"},
	} {
		event.Provider, event.Session = "codex", "thread"
		if _, err := s.Record(ctx, "planner", event, taskTime); err != nil {
			t.Fatal(err)
		}
		g, err := s.GoalCheck(ctx, "planner")
		want := GoalOpen
		if event.Digest == "current" {
			want = GoalReached
		}
		if err != nil || g.State != want {
			t.Fatal(event, g, err)
		}
	}
}

func TestGoalUpgradeRecoversInterruptedSettlement(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "relay.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for version, migration := range migrations {
		if strings.Contains(migration, "ADD COLUMN goal_key") {
			if _, err := db.Exec(fmt.Sprintf("PRAGMA user_version = %d", version)); err != nil {
				t.Fatal(err)
			}
			break
		}
		if _, err := db.Exec(migration); err != nil {
			t.Fatal(err)
		}
	}
	s := &Store{db: db}
	planned(t, s)
	if err := s.CreateDelegation(ctx, Task{ID: "check", Workspace: "w-1", Parent: "planner", Provider: "codex", Text: "Review", Attempt: "a-1", Created: taskTime}, Session{ID: "checker", Workspace: "w-1", Provider: "codex", Title: "Check", Created: taskTime}, ""); err != nil {
		t.Fatal(err)
	}
	if err := s.RouteWork(ctx, RoutedWork{Task: "check", Role: "review", Model: "Astra", GateSession: "planner", GateKind: GateGoal}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO goal_checks(session,goal,state,task,created_ms,updated_ms) VALUES('planner','Ship','checking','check',1,1)"); err != nil {
		t.Fatal(err)
	}
	if ok, err := s.SettleWork(ctx, "check"); err != nil || !ok {
		t.Fatal(ok, err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	reopened := open(t, path)
	if ok, err := reopened.SettleGoal(ctx, "planner", "check", GoalMet, "done", "", taskTime); err != nil || !ok {
		t.Fatal(ok, err)
	}
	if g, err := reopened.GoalCheck(ctx, "planner"); err != nil || g.State != GoalMet || g.Goal != "Ship" {
		t.Fatal(g, err)
	}
}
