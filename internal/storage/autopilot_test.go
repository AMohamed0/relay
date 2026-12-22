package storage

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestAutopilotIsPerWorkspaceAndKeepsALog(t *testing.T) {
	s := open(t, filepath.Join(t.TempDir(), "relay.db"))
	ctx := context.Background()
	at := time.UnixMilli(1_797_165_000_000)
	for _, w := range []Workspace{{ID: "w-1", Name: "Relay", Path: "/work/relay", Created: at}, {ID: "w-2", Name: "Atlas", Path: "/work/atlas", Created: at}} {
		if err := s.CreateWorkspace(ctx, w); err != nil {
			t.Fatal(err)
		}
	}
	// New workspaces ask first.
	if w, err := s.Workspace(ctx, "w-1"); err != nil || w.Autopilot {
		t.Fatalf("a new workspace: %+v, %v; want Autopilot off", w, err)
	}
	if err := s.SetAutopilot(ctx, "w-1", true); err != nil {
		t.Fatal(err)
	}
	all, err := s.Workspaces(ctx)
	if err != nil || !all[0].Autopilot || all[1].Autopilot {
		t.Fatalf("workspaces = %+v, %v; want Autopilot on for the first only", all, err)
	}
	if err := s.SetAutopilot(ctx, "w-9", true); !errors.Is(err, ErrNotFound) {
		t.Errorf("a workspace that does not exist: %v, want ErrNotFound", err)
	}

	steps := []Step{
		{Workspace: "w-1", Kind: "feature", Text: `"Session recovery" went to Neon, alone`, At: at.Add(-25 * time.Hour)},
		{Workspace: "w-1", Kind: "review", Text: "Astra checked Neon's change. No findings", At: at.Add(time.Minute)},
		{Workspace: "w-2", Kind: "quick", Text: `"Fix the label" went to Luna`, At: at.Add(2 * time.Minute)},
	}
	for _, step := range steps {
		if err := s.LogStep(ctx, step); err != nil {
			t.Fatal(err)
		}
	}
	today, err := s.Steps(ctx, "w-1", at)
	if err != nil || len(today) != 1 || today[0].Kind != "review" || !today[0].At.Equal(at.Add(time.Minute)) {
		t.Errorf("today's steps in w-1 = %+v, %v; want only the review", today, err)
	}
	if err := s.LogStep(ctx, Step{Workspace: "w-9", Kind: "plan", Text: "x", At: at}); err == nil {
		t.Error("a step for a workspace that does not exist was logged")
	}
}

// routedTask stores a task Autopilot routed, with its worker, and returns
// who reports on it.
func planned(t *testing.T, s *Store) {
	t.Helper()
	ctx := context.Background()
	at := time.UnixMilli(1_797_165_000_000)
	if err := s.CreateWorkspace(ctx, Workspace{ID: "w-1", Name: "Relay", Path: "/work/relay", Created: at}); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateSession(ctx, Session{ID: "planner", Workspace: "w-1", Provider: "claude", Title: "Plan", Mode: "manual", Created: at}); err != nil {
		t.Fatal(err)
	}
}

func TestAFinishedFeatureGoesToItsParentWithItsCriteria(t *testing.T) {
	s := open(t, filepath.Join(t.TempDir(), "relay.db"))
	ctx := context.Background()
	at := time.UnixMilli(1_797_165_000_000)
	planned(t, s)

	// Criteria persists on tasks, and a finished feature goes to its parent at once.
	worker := Session{ID: "worker-1", Workspace: "w-1", Provider: "codex", Title: "Add login", Mode: "workspace-write", Created: at}
	if err := s.CreateDelegation(ctx, Task{
		ID: "t-1", Workspace: "w-1", Parent: "planner", Provider: "codex",
		Text: "Add login", Criteria: "Tests pass; no plaintext tokens", Attempt: "a-1", Created: at,
	}, worker, ""); err != nil {
		t.Fatal(err)
	}
	got, err := s.Task(ctx, "t-1")
	if err != nil || got.Criteria != "Tests pass; no plaintext tokens" {
		t.Fatalf("task criteria = %q, %v", got.Criteria, err)
	}
	if err := s.RouteWork(ctx, RoutedWork{Task: "t-1", Role: "feature", Model: "Sol"}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Report(ctx, Report{Session: "worker-1", Task: "t-1", Attempt: "a-1", Kind: Result, Text: "Done."}, at); err != nil {
		t.Fatal(err)
	}
	ready, err := s.DeliverableTasks(ctx)
	if err != nil || len(ready) != 1 || ready[0].ID != "t-1" {
		t.Fatalf("finished feature deliverable = %+v, %v", ready, err)
	}
	if marked, err := s.MarkParentDelivered(ctx, "t-1", at); err != nil || !marked {
		t.Fatalf("MarkParentDelivered = %v, %v", marked, err)
	}
	if ready, _ := s.DeliverableTasks(ctx); len(ready) != 0 {
		t.Fatalf("after MarkParentDelivered = %+v, want empty", ready)
	}
}

// An earlier Relay checked work before a push. A check it started and never
// read still reaches the session that waits for it, and one it read does not
// come twice.
func TestAnUnreadCheckFromAnEarlierRelayIsDelivered(t *testing.T) {
	s := open(t, filepath.Join(t.TempDir(), "relay.db"))
	ctx := context.Background()
	at := time.UnixMilli(1_797_165_000_000)
	planned(t, s)
	for name, kind := range map[string]string{"unread": "review", "read": "security", "goal": GateGoal} {
		worker := Session{ID: "worker-" + name, Workspace: "w-1", Provider: "codex", Title: name, Mode: "read-only", Created: at}
		if err := s.CreateDelegation(ctx, Task{ID: name, Workspace: "w-1", Parent: "planner", Provider: "codex", Text: name, Attempt: "a-" + name, Created: at}, worker, ""); err != nil {
			t.Fatal(err)
		}
		if err := s.RouteWork(ctx, RoutedWork{Task: name, Role: "review", Model: "Astra", GateSession: "planner", GateKind: kind}); err != nil {
			t.Fatal(err)
		}
		if _, _, err := s.Report(ctx, Report{Session: worker.ID, Task: name, Attempt: "a-" + name, Kind: Result, Text: "Done."}, at); err != nil {
			t.Fatal(err)
		}
	}
	if mine, err := s.SettleWork(ctx, "read"); err != nil || !mine {
		t.Fatalf("settling = %v, %v", mine, err)
	}
	if ready, err := s.DeliverableTasks(ctx); err != nil || len(ready) != 1 || ready[0].ID != "unread" {
		t.Errorf("to deliver = %+v, %v; want the unread check alone", ready, err)
	}
	if goals, err := s.ReportedGoalChecks(ctx); err != nil || len(goals) != 1 || goals[0].Task != "goal" {
		t.Errorf("goal checks = %+v, %v; want the goal's alone", goals, err)
	}
}

// What Autopilot delivers to a session is what finished while it was on and
// the session has not read itself. The person reading it changes nothing.
func TestOnlyReportsTheSessionHasNotHadAreDelivered(t *testing.T) {
	s := open(t, filepath.Join(t.TempDir(), "relay.db"))
	ctx := context.Background()
	at := time.UnixMilli(1_797_165_000_000)
	planned(t, s)
	finish := func(name string) InboxItem {
		t.Helper()
		worker := Session{ID: "worker-" + name, Workspace: "w-1", Provider: "codex", Title: name, Mode: "read-only", Created: at}
		if err := s.CreateDelegation(ctx, Task{ID: name, Workspace: "w-1", Parent: "planner", Provider: "codex", Text: name, Attempt: "a-" + name, Created: at}, worker, ""); err != nil {
			t.Fatal(err)
		}
		item, _, err := s.Report(ctx, Report{Session: worker.ID, Task: name, Attempt: "a-" + name, Kind: Result, Text: "Done."}, at)
		if err != nil {
			t.Fatal(err)
		}
		return item
	}
	ready := func(want ...string) {
		t.Helper()
		tasks, err := s.DeliverableTasks(ctx)
		got := []string{}
		for _, one := range tasks {
			got = append(got, one.ID)
		}
		if err != nil || !slices.Equal(got, want) {
			t.Errorf("to deliver: %q, %v; want %q", got, err, want)
		}
	}
	switchTo := func(on bool) {
		t.Helper()
		if err := s.SetAutopilot(ctx, "w-1", on); err != nil {
			t.Fatal(err)
		}
	}
	finish("before")
	switchTo(true)
	ready()

	seen, taken := finish("seen"), finish("taken")
	if err := s.MarkRead(ctx, seen.ID, at); err != nil {
		t.Fatal(err)
	}
	if err := s.MarkReadBy(ctx, "worker-seen", seen.ID, at); err != nil {
		t.Fatal(err)
	}
	if err := s.MarkReadBy(ctx, "planner", taken.ID, at); err != nil {
		t.Fatal(err)
	}
	ready("seen")
	// Switching it on when it is on already forgets nothing.
	switchTo(true)
	ready("seen")
	switchTo(false)
	finish("meanwhile")
	switchTo(true)
	ready()
}
