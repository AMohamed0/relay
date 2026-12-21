package autopilot

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/AMohamed0/relay/internal/events"
	"github.com/AMohamed0/relay/internal/repo"
	"github.com/AMohamed0/relay/internal/session"
	"github.com/AMohamed0/relay/internal/storage"
)

func TestInspectDiffSmartTriggers(t *testing.T) {
	// Docs and lockfiles never trigger review or security.
	docsOnly := InspectDiff(repo.State{
		Repository: true,
		Files: []repo.File{
			{Path: "README.md", Kind: "modified", Added: 80, Removed: 10},
			{Path: "go.sum", Kind: "modified", Added: 200},
		},
	}, nil)
	if docsOnly.NeedsReview || docsOnly.NeedsSecurity {
		t.Fatalf("docs-only diff should not trigger gates: %+v", docsOnly)
	}

	// Small single-file non-sensitive edit stays lightweight.
	smallEdit := InspectDiff(repo.State{
		Repository: true,
		Files:      []repo.File{{Path: "internal/ui/label.go", Kind: "modified", Added: 4, Removed: 2}},
	}, map[string][]repo.Line{
		"internal/ui/label.go": {{Kind: "plus", Text: `return "Ready"`}},
	})
	if smallEdit.NeedsReview || smallEdit.NeedsSecurity {
		t.Fatalf("small non-sensitive edit should not trigger gates: %+v", smallEdit)
	}

	// Two code files trigger review without security.
	twoFiles := InspectDiff(repo.State{
		Repository: true,
		Files: []repo.File{
			{Path: "internal/ui/a.go", Kind: "modified", Added: 3},
			{Path: "internal/ui/b.go", Kind: "modified", Added: 3},
		},
	}, nil)
	if !twoFiles.NeedsReview || twoFiles.NeedsSecurity {
		t.Fatalf("two code files = %+v, want NeedsReview only", twoFiles)
	}

	// 25+ lines in one code file triggers review.
	largeFile := InspectDiff(repo.State{
		Repository: true,
		Files:      []repo.File{{Path: "internal/ui/table.go", Kind: "modified", Added: 20, Removed: 6}},
	}, nil)
	if !largeFile.NeedsReview {
		t.Fatalf("26 changed lines should trigger review: %+v", largeFile)
	}

	// Sensitive path triggers security audit even for a 2-line change.
	authPath := InspectDiff(repo.State{
		Repository: true,
		Files:      []repo.File{{Path: "internal/auth/token.go", Kind: "modified", Added: 2}},
	}, nil)
	if !authPath.NeedsSecurity || len(authPath.SecurityReasons) == 0 {
		t.Fatalf("auth path should trigger security: %+v", authPath)
	}

	// Sensitive hunk (exec.Command) triggers security audit even in neutral path.
	execHunk := InspectDiff(repo.State{
		Repository: true,
		Files:      []repo.File{{Path: "internal/util/run.go", Kind: "modified", Added: 3}},
	}, map[string][]repo.Line{
		"internal/util/run.go": {
			{Kind: "context", Text: "func run(arg string) {"},
			{Kind: "plus", Text: `cmd := exec.Command("sh", "-c", arg)`},
		},
	})
	if !execHunk.NeedsSecurity || len(execHunk.SecurityReasons) == 0 {
		t.Fatalf("exec.Command addition should trigger security: %+v", execHunk)
	}
}

func TestReviewIncludesCriteriaAndTriggersSecurityOnSensitiveWorktree(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	b, engine := reviewing(t, ctx)

	feature, _, err := b.router.DelegateWith(ctx, Delegation{
		Parent:   "planner",
		Role:     Feature,
		Text:     "Add session token verification",
		Criteria: "Reject expired tokens; never log raw secrets",
	})
	if err != nil {
		t.Fatal(err)
	}
	// Write a security-sensitive file inside the feature's worktree.
	authFile := filepath.Join(feature.Worktree, "auth_token.go")
	if err := os.WriteFile(authFile, []byte("package auth\nfunc Verify(tok string) bool { return tok != \"\" }\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	b.reports(t, ctx, engine, feature.ID, storage.Result, "Implemented token verification.")
	tasks := b.tasks(t, ctx, 2)
	review := tasks[1]
	if !strings.Contains(review.Text, "Acceptance criteria") || !strings.Contains(review.Text, "Reject expired tokens") {
		t.Fatalf("reviewer prompt missing criteria:\n%s", review.Text)
	}

	// Functional review passes -> triggers automatic cross-model security audit.
	b.reports(t, ctx, engine, review.ID, storage.Result, "Looks solid.")
	tasks = b.tasks(t, ctx, 3)
	sec := tasks[2]
	if sec.Worktree != "" {
		t.Fatalf("security audit should be read-only without worktree, got %+v", sec)
	}
	if !strings.Contains(sec.Text, "security audit") || !strings.Contains(sec.Text, "auth_token.go") {
		t.Fatalf("unexpected security audit prompt:\n%s", sec.Text)
	}
	routed, err := b.store.Routed(ctx, sec.ID)
	if err != nil || routed.Role != string(Security) || routed.Model == "Neon" {
		t.Fatalf("security routing = %+v, %v; want cross-model security role", routed, err)
	}

	// Security audit passes -> feature settles.
	b.reports(t, ctx, engine, sec.ID, storage.Result, "No security issues found.")
	b.tasks(t, ctx, 3)
	deliverable, err := b.store.DeliverableTasks(ctx)
	if err != nil || len(deliverable) != 1 || deliverable[0].ID != feature.ID {
		t.Fatalf("deliverable after security pass = %+v, %v", deliverable, err)
	}
}

func TestMainSessionSmartGateAndParentAutoDelivery(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	b, engine := reviewing(t, ctx)

	mainSession, err := b.router.Tasks.Launcher.Start(ctx, session.Request{
		Workspace: "w-1", Provider: "claude", Title: "Auth refactor", Model: "fable", Mode: "acceptEdits",
	})
	if err != nil {
		t.Fatal(err)
	}
	b.atRest(t, ctx, mainSession.ID)

	// Dirty sensitive file BEFORE any turn completes should NOT trigger gates.
	ws, err := b.store.Workspace(ctx, "w-1")
	if err != nil {
		t.Fatal(err)
	}
	authFile := filepath.Join(ws.Path, "auth_guard.go")
	if err := os.WriteFile(authFile, []byte("package main\nfunc CheckAuth(tok string) bool { return true }\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := engine.Settle(ctx); err != nil {
		t.Fatal(err)
	}
	if delegated, _ := b.store.Delegated(ctx, mainSession.ID); len(delegated) != 0 {
		t.Fatalf("gate fired before main session finished a turn: %+v", delegated)
	}

	// Record TurnEnded -> Autopilot triggers cross-model security gate (skipping Fable -> Astra).
	if _, err := b.store.Record(ctx, mainSession.ID, events.Event{
		Kind: events.TurnEnded, Provider: "claude", Session: "conv-1", Turn: "t-1", Result: "Updated auth guard.",
	}, now); err != nil {
		t.Fatal(err)
	}
	if err := engine.Settle(ctx); err != nil {
		t.Fatal(err)
	}
	delegated, err := b.store.Delegated(ctx, mainSession.ID)
	if err != nil || len(delegated) != 1 {
		t.Fatalf("expected 1 security gate task, got %d (%v)", len(delegated), err)
	}
	secTask := delegated[0]
	routed, err := b.store.Routed(ctx, secTask.ID)
	if err != nil || routed.Role != string(Security) || routed.Model == "Fable" || routed.GateSession != mainSession.ID {
		t.Fatalf("gate routing = %+v, %v; want cross-model security gate", routed, err)
	}

	// Gate reports findings -> delivered back to main session automatically.
	b.reports(t, ctx, engine, secTask.ID, storage.Findings, "CheckAuth always returns true; validate signature.")
	gateState, err := b.store.Gate(ctx, mainSession.ID, "security")
	if err != nil || gateState.Rounds != 1 || gateState.Task != "" {
		t.Fatalf("gate state after findings = %+v, %v", gateState, err)
	}

	// Delegate a quick task from mainSession and verify completed result auto-delivers to parent.
	quick, _, err := b.router.Delegate(ctx, mainSession.ID, Quick, "Add helper comment", "Helper", "")
	if err != nil {
		t.Fatal(err)
	}
	b.atRest(t, ctx, mainSession.ID)
	b.reports(t, ctx, engine, quick.ID, storage.Result, "Added the helper comment.")
	updated, err := b.store.Task(ctx, quick.ID)
	if err != nil || updated.ParentDelivered.IsZero() {
		t.Fatalf("quick task should have auto-delivered to live at-rest parent: %+v, %v", updated, err)
	}
}
