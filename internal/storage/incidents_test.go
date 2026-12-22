package storage

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/AMohamed0/relay/internal/events"
)

func TestCheckpointAndIncidentPersistAcrossRestart(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "relay.db")
	store, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatal(err)
	}
	now := time.UnixMilli(1_800_000_000_000)
	if err := store.CreateWorkspace(ctx, Workspace{ID: "w1", Name: "Repo", Path: "/tmp/repo", Created: now}); err != nil {
		t.Fatal(err)
	}
	if err := store.CreateSession(ctx, Session{ID: "parent", Workspace: "w1", Provider: "claude", Title: "Parent", Mode: "manual", Created: now}); err != nil {
		t.Fatal(err)
	}
	worker := Session{ID: "worker1", Workspace: "w1", Provider: "claude", Title: "Fix bug", Mode: "acceptEdits", Created: now}
	if err := store.CreateDelegation(ctx, Task{ID: "t1", Workspace: "w1", Parent: "parent", Provider: "claude", Text: "Fix bug", Attempt: "a1", Created: now}, worker, ""); err != nil {
		t.Fatal(err)
	}
	if err := store.AttemptStarted(ctx, "a1"); err != nil {
		t.Fatal(err)
	}
	cp, err := store.SaveCheckpoint(ctx, Checkpoint{
		Session:              "worker1",
		Assembled:            true,
		Objective:            "Fix bug",
		Branch:               "relay/t1",
		Baseline:             "abc123",
		Conversation:         "conv-xyz",
		PendingAction:        "go test ./...",
		UncertainSideEffects: true,
		Created:              now,
	})
	if err != nil {
		t.Fatal(err)
	}
	inc, created, err := store.RecordIncident(ctx, Incident{
		Key:                  "exit:t1:a1:term1:1234",
		Workspace:            "w1",
		Task:                 "t1",
		Session:              "worker1",
		Kind:                 IncidentWorkerExit,
		Status:               IncidentOpen,
		Title:                "Fix bug · Worker exited",
		Detail:               "Worker stopped",
		Checkpoint:           cp.Number,
		UncertainSideEffects: true,
		Created:              now,
	})
	if err != nil || !created {
		t.Fatalf("RecordIncident = %+v, created=%v, err=%v", inc, created, err)
	}
	// Duplicate key must not create a second incident.
	dup, created2, err := store.RecordIncident(ctx, Incident{
		Key:       "exit:t1:a1:term1:1234",
		Workspace: "w1",
		Task:      "t1",
		Session:   "worker1",
		Kind:      IncidentWorkerExit,
		Title:     "Duplicate",
		Detail:    "Duplicate",
		Created:   now.Add(time.Second),
	})
	if err != nil || created2 || dup.ID != inc.ID {
		t.Fatalf("duplicate RecordIncident = %+v, created=%v, err=%v", dup, created2, err)
	}
	if err := store.UpdateIncidentRecovery(ctx, inc.ID, 2, false, now.Add(time.Minute), "still crashing", IncidentOpen, now); err != nil {
		t.Fatal(err)
	}
	// Close and re-open database to simulate a full Relay restart mid-task.
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()

	cps, err := reopened.Checkpoints(ctx, "t1", 0)
	if err != nil || len(cps) != 1 {
		t.Fatalf("Checkpoints after restart = %+v, %v", cps, err)
	}
	if cps[0].Conversation != "conv-xyz" || cps[0].PendingAction != "go test ./..." || !cps[0].UncertainSideEffects {
		t.Fatalf("checkpoint metadata lost across restart: %+v", cps[0])
	}
	got, err := reopened.IncidentByKey(ctx, "exit:t1:a1:term1:1234")
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != inc.ID || got.Attempts != 2 || !got.UncertainSideEffects || got.NextRetry.UnixMilli() != now.Add(time.Minute).UnixMilli() {
		t.Fatalf("incident metadata lost across restart: %+v", got)
	}
}

func TestLinkedPRPersistenceAndAutoFixCap(t *testing.T) {
	ctx := context.Background()
	store, err := Open(ctx, filepath.Join(t.TempDir(), "relay.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	now := time.UnixMilli(1_800_000_000_000)
	_ = store.CreateWorkspace(ctx, Workspace{ID: "w1", Name: "Repo", Path: "/tmp/repo", Created: now})
	_ = store.CreateSession(ctx, Session{ID: "parent", Workspace: "w1", Provider: "claude", Title: "Parent", Mode: "manual", Created: now})
	_ = store.CreateDelegation(ctx, Task{ID: "t1", Workspace: "w1", Parent: "parent", Provider: "claude", Text: "Ship", Attempt: "a1", Created: now},
		Session{ID: "worker1", Workspace: "w1", Provider: "claude", Title: "Ship", Mode: "acceptEdits", Created: now}, "")

	pr, err := store.LinkPR(ctx, LinkedPR{
		Task: "t1", Workspace: "w1", Repo: "acme/relay", Number: 42, URL: "https://github.com/acme/relay/pull/42",
		Branch: "relay/t1", State: "OPEN", HeadSHA: "sha1", Title: "Ship", Created: now, Updated: now,
	})
	if err != nil || pr.Number != 42 || pr.AutoFixRounds != 0 {
		t.Fatalf("LinkPR = %+v, %v", pr, err)
	}
	// Stale head SHA must be rejected.
	if _, ok, err := store.ClaimPRAutoFixRound(ctx, "t1", "stale-sha", 2, now); err != nil || ok {
		t.Fatalf("stale head claimed: ok=%v err=%v", ok, err)
	}
	// Rounds 1 and 2 succeed even across head SHA updates; round 3 is capped.
	if n, ok, err := store.ClaimPRAutoFixRound(ctx, "t1", "sha1", 2, now); err != nil || !ok || n != 1 {
		t.Fatalf("round 1 = %d, %v, %v", n, ok, err)
	}
	pr.HeadSHA = "sha2"
	if err := store.UpdateLinkedPR(ctx, pr); err != nil {
		t.Fatal(err)
	}
	if n, ok, err := store.ClaimPRAutoFixRound(ctx, "t1", "sha2", 2, now); err != nil || !ok || n != 2 {
		t.Fatalf("round 2 = %d, %v, %v", n, ok, err)
	}
	if n, ok, err := store.ClaimPRAutoFixRound(ctx, "t1", "sha2", 2, now); err != nil || ok || n != 2 {
		t.Fatalf("round 3 should be capped: %d, %v, %v", n, ok, err)
	}
}

func TestOnlyAnUnfinishedPushIsUncertain(t *testing.T) {
	began := events.Event{Kind: events.ToolStarted, Tool: "Bash", ToolUse: "u1", Detail: "git push"}
	asked := events.Event{Kind: events.ApprovalRequested, Tool: "Bash", ToolUse: "u1", Detail: "git push origin main"}
	finished := events.Event{Kind: events.ToolFinished, Tool: "Bash", ToolUse: "u1"}
	failed := events.Event{Kind: events.ToolFailed, Tool: "Bash", ToolUse: "u1"}
	tests := events.Event{Kind: events.ToolStarted, Tool: "Bash", ToolUse: "u2"}
	for name, c := range map[string]struct {
		recent    []events.Event // newest first
		pending   string
		uncertain bool
	}{
		"a push that ran without asking":   {[]events.Event{began}, "Bash git push", true},
		"a push that was asked about":      {[]events.Event{asked, began}, "git push origin main", true},
		"a push that finished":             {[]events.Event{finished, asked, began}, "", false},
		"a push that may have half worked": {[]events.Event{failed, began}, "Bash git push", true},
		"another step after the push":      {[]events.Event{tests, finished, asked, began}, "Bash", false},
	} {
		if pending, uncertain := InspectSideEffects(c.recent); pending != c.pending || uncertain != c.uncertain {
			t.Errorf("%s: pending %q, uncertain %v; want %q, %v", name, pending, uncertain, c.pending, c.uncertain)
		}
	}
}
