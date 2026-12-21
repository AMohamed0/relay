package storage

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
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
func routedTask(t *testing.T, s *Store, id, role string) Report {
	t.Helper()
	ctx := context.Background()
	at := time.UnixMilli(1_797_165_000_000)
	worker := Session{ID: "worker-" + id, Workspace: "w-1", Provider: "codex", Title: id, Mode: "workspace-write", Created: at}
	if err := s.CreateDelegation(ctx, Task{ID: id, Workspace: "w-1", Parent: "planner", Provider: "codex", Text: id, Attempt: "attempt-" + id, Created: at}, worker, ""); err != nil {
		t.Fatal(err)
	}
	if err := s.RouteWork(ctx, RoutedWork{Task: id, Role: role, Model: "Sol"}); err != nil {
		t.Fatal(err)
	}
	return Report{Session: worker.ID, Task: id, Attempt: "attempt-" + id}
}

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

func TestAResultThatFailedReviewIsWithdrawnAndTheTaskOpenedAgain(t *testing.T) {
	s := open(t, filepath.Join(t.TempDir(), "relay.db"))
	ctx := context.Background()
	at := time.UnixMilli(1_797_165_000_000)
	planned(t, s)
	feature := routedTask(t, s, "feature", "feature")
	routedTask(t, s, "quick", "quick")

	// A task that is still at work has no result to send back.
	if opened, err := s.SendBack(ctx, "feature"); err != nil || opened {
		t.Fatalf("sending back a task at work: %v, %v; want nothing changed", opened, err)
	}
	if waiting, err := s.Unreviewed(ctx); err != nil || len(waiting) != 0 {
		t.Fatalf("unreviewed while at work = %+v, %v; want none", waiting, err)
	}
	feature.Kind, feature.Text = Result, "First version."
	if _, _, err := s.Report(ctx, feature, at); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Report(ctx, Report{Session: "worker-quick", Task: "quick", Attempt: "attempt-quick", Kind: Result, Text: "Done."}, at); err != nil {
		t.Fatal(err)
	}
	// Only the feature waits for a review, and only until one is claimed for it.
	if waiting, err := s.Unreviewed(ctx); err != nil || len(waiting) != 1 || waiting[0].Task != "feature" {
		t.Fatalf("unreviewed = %+v, %v; want the feature and not the quick fix", waiting, err)
	}
	if mine, err := s.ClaimReview(ctx, "feature"); err != nil || !mine {
		t.Fatalf("the first claim: %v, %v", mine, err)
	}
	if mine, err := s.ClaimReview(ctx, "feature"); err != nil || mine {
		t.Errorf("a second claim: %v, %v; want it refused", mine, err)
	}
	if waiting, _ := s.Unreviewed(ctx); len(waiting) != 0 {
		t.Errorf("unreviewed with a review claimed = %+v", waiting)
	}
	// The app stops before the review's task exists. At its next start the
	// claim is freed, so the result is not left without a review for good.
	if freed, err := s.ReleaseReviewClaims(ctx); err != nil || freed != 1 {
		t.Fatalf("freeing the claim: %d, %v; want the one", freed, err)
	}
	if waiting, _ := s.Unreviewed(ctx); len(waiting) != 1 || waiting[0].Task != "feature" {
		t.Errorf("unreviewed after the claim was freed = %+v, want the feature again", waiting)
	}
	if mine, err := s.ClaimReview(ctx, "feature"); err != nil || !mine {
		t.Fatalf("claiming again: %v, %v", mine, err)
	}
	// A review that has its task is not a claim, and stays.
	if err := s.SetReview(ctx, "feature", "review-1"); err != nil {
		t.Fatal(err)
	}
	if freed, err := s.ReleaseReviewClaims(ctx); err != nil || freed != 0 {
		t.Errorf("freeing with a review under way: %d, %v; want nothing freed", freed, err)
	}
	if err := s.SetReview(ctx, "feature", StartingReview); err != nil {
		t.Fatal(err)
	}

	if opened, err := s.SendBack(ctx, "feature"); err != nil || !opened {
		t.Fatalf("sending the feature back: %v, %v", opened, err)
	}
	if task, err := s.Task(ctx, "feature"); err != nil || task.State != TaskRunning {
		t.Errorf("the feature = %+v, %v; want it at work again", task, err)
	}
	if routed, err := s.Routed(ctx, "feature"); err != nil || routed.Rounds != 1 || routed.Review != "" {
		t.Errorf("the feature's routing = %+v, %v; want one failed review and none under way", routed, err)
	}
	if inbox, err := s.Inbox(ctx, "planner"); err != nil || len(inbox) != 1 || inbox[0].Task != "quick" {
		t.Errorf("the inbox = %+v, %v; want the feature's result withdrawn and the quick fix's kept", inbox, err)
	}
	// The same worker reports again, in the same words. That is its result now.
	if item, stored, err := s.Report(ctx, feature, at.Add(time.Minute)); err != nil || !stored || item.Text != "First version." {
		t.Errorf("the next result: %+v, stored %v, %v", item, stored, err)
	}
	if waiting, _ := s.Unreviewed(ctx); len(waiting) != 1 {
		t.Errorf("unreviewed after the next result = %+v, want the feature again", waiting)
	}
}

func TestWorkFinishedBeforeReviewsExistedIsLeftAlone(t *testing.T) {
	path := filepath.Join(t.TempDir(), "relay.db")
	ctx := context.Background()
	at := time.UnixMilli(1_797_165_000_000)
	// The database as the Relay before reviews left it.
	all := migrations
	migrations = all[:slices.IndexFunc(all, func(m string) bool { return strings.Contains(m, "autopilot_returns") })]
	old, err := Open(ctx, path)
	migrations = all
	if err != nil {
		t.Fatal(err)
	}
	planned(t, old)
	for id, state := range map[string]TaskState{"done": TaskCompleted, "open": TaskRunning} {
		worker := Session{ID: "worker-" + id, Workspace: "w-1", Provider: "codex", Title: id, Mode: "workspace-write", Created: at}
		if err := old.CreateDelegation(ctx, Task{ID: id, Workspace: "w-1", Parent: "planner", Provider: "codex", Text: id, Attempt: "attempt-" + id, Created: at}, worker, ""); err != nil {
			t.Fatal(err)
		}
		for _, statement := range []string{
			`INSERT INTO autopilot_work (task, role, model) VALUES ('` + id + `', 'feature', 'Sol')`,
			`UPDATE tasks SET state = '` + string(state) + `' WHERE id = '` + id + `'`,
		} {
			if _, err := old.db.ExecContext(ctx, statement); err != nil {
				t.Fatal(err)
			}
		}
	}
	old.Close()

	s := open(t, path)
	if waiting, err := s.Unreviewed(ctx); err != nil || len(waiting) != 0 {
		t.Errorf("unreviewed after the upgrade = %+v, %v; want nothing reviewed in hindsight", waiting, err)
	}
	// Work that was still open is reviewed when it finishes.
	if _, _, err := s.Report(ctx, Report{Session: "worker-open", Task: "open", Attempt: "attempt-open", Kind: Result, Text: "Done."}, at); err != nil {
		t.Fatal(err)
	}
	if waiting, err := s.Unreviewed(ctx); err != nil || len(waiting) != 1 || waiting[0].Task != "open" {
		t.Errorf("unreviewed = %+v, %v; want the task that finished after the upgrade", waiting, err)
	}
}

func TestAutopilotGatesDeliverablesAndCriteria(t *testing.T) {
	s := open(t, filepath.Join(t.TempDir(), "relay.db"))
	ctx := context.Background()
	at := time.UnixMilli(1_797_165_000_000)
	planned(t, s)

	// New workspaces default AutoReview and AutoSecurity on, and can toggle independently.
	w, err := s.Workspace(ctx, "w-1")
	if err != nil || !w.AutoReview || !w.AutoSecurity {
		t.Fatalf("workspace defaults = %+v, %v", w, err)
	}
	if err := s.SetAutopilotGates(ctx, "w-1", true, false); err != nil {
		t.Fatal(err)
	}
	w, _ = s.Workspace(ctx, "w-1")
	if !w.AutoReview || w.AutoSecurity {
		t.Fatalf("after SetAutopilotGates = %+v", w)
	}

	// Main-session gate claims deduplicate by fingerprint and track rounds.
	claimed, err := s.ClaimGate(ctx, "planner", "security", "fp-1", at)
	if err != nil || !claimed {
		t.Fatalf("first ClaimGate = %v, %v", claimed, err)
	}
	if again, err := s.ClaimGate(ctx, "planner", "security", "fp-1", at); err != nil || again {
		t.Fatalf("duplicate ClaimGate = %v, %v", again, err)
	}
	if err := s.SetGateTask(ctx, "planner", "security", "gate-1", at); err != nil {
		t.Fatal(err)
	}
	rounds, err := s.FinishGate(ctx, "planner", "security", false, at)
	if err != nil || rounds != 1 {
		t.Fatalf("FinishGate findings rounds = %d, %v", rounds, err)
	}
	// Same fingerprint stays gated until code changes; a new fingerprint claims cleanly.
	if same, _ := s.ClaimGate(ctx, "planner", "security", "fp-1", at); same {
		t.Fatal("same fingerprint should not claim again")
	}
	if next, err := s.ClaimGate(ctx, "planner", "security", "fp-2", at); err != nil || !next {
		t.Fatalf("new fingerprint ClaimGate = %v, %v", next, err)
	}
	rounds, err = s.FinishGate(ctx, "planner", "security", true, at)
	if err != nil || rounds != 0 {
		t.Fatalf("FinishGate pass rounds = %d, %v", rounds, err)
	}

	// Criteria persists on tasks and DeliverableTasks skips unsettled feature tasks until settled.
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
	if ready, err := s.DeliverableTasks(ctx); err != nil || len(ready) != 0 {
		t.Fatalf("unsettled feature should not be deliverable: %+v, %v", ready, err)
	}
	if _, err := s.SettleWork(ctx, "t-1"); err != nil {
		t.Fatal(err)
	}
	ready, err := s.DeliverableTasks(ctx)
	if err != nil || len(ready) != 1 || ready[0].ID != "t-1" {
		t.Fatalf("settled feature deliverable = %+v, %v", ready, err)
	}
	if marked, err := s.MarkParentDelivered(ctx, "t-1", at); err != nil || !marked {
		t.Fatalf("MarkParentDelivered = %v, %v", marked, err)
	}
	if ready, _ := s.DeliverableTasks(ctx); len(ready) != 0 {
		t.Fatalf("after MarkParentDelivered = %+v, want empty", ready)
	}
}
