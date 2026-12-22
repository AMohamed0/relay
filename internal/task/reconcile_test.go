package task

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/AMohamed0/relay/internal/events"
	"github.com/AMohamed0/relay/internal/session"
	"github.com/AMohamed0/relay/internal/storage"
	"github.com/AMohamed0/relay/internal/terminal"
)

func TestReconcileExitsRecordsKilledWorkerAndAvoidsFalseAlarms(t *testing.T) {
	ctx := context.Background()
	b := newBench(t, ctx)

	// 1. Kill a running worker -> creates one worker_exit incident with a saved local checkpoint.
	killedTask, err := b.tasks.Delegate(ctx, Request{
		Parent: b.parent.ID, Provider: "claude", Text: "Fix crash recovery", Writes: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	attempt, err := b.store.Attempt(ctx, killedTask.Attempt)
	if err != nil {
		t.Fatal(err)
	}
	// Record a provider conversation ID and an unfinished push tool event locally.
	if _, err := b.store.Record(ctx, attempt.Session, events.Event{
		Kind: events.ToolStarted, Provider: "claude", Session: "conv-crash-1",
		Tool: "Bash", ToolUse: "tu1", Detail: "git push origin relay/fix",
	}, time.Now()); err != nil {
		t.Fatal(err)
	}
	// Disconnect from Core must NEVER raise a false alarm.
	disconnected := &Tasks{Store: b.store, Launcher: &session.Launcher{Socket: filepath.Join(t.TempDir(), "missing.sock")}}
	if n, err := disconnected.ReconcileExits(ctx); err == nil || n != 0 {
		t.Fatalf("disconnect should error without incidents: n=%d err=%v", n, err)
	}
	if list, _ := b.store.Incidents(ctx, ""); len(list) != 0 {
		t.Fatalf("disconnect created false incidents: %+v", list)
	}

	// While worker is live, ReconcileExits creates 0 incidents and persists a local checkpoint.
	terms, err := b.client.List(ctx, map[string]string{terminal.LabelSession: attempt.Session})
	if err != nil || len(terms) != 1 {
		t.Fatalf("expected 1 live terminal, got %d (%v)", len(terms), err)
	}
	if n, err := b.tasks.ReconcileExits(ctx); err != nil || n != 0 {
		t.Fatalf("live worker raised incident: n=%d err=%v", n, err)
	}
	if cps, err := b.store.Checkpoints(ctx, killedTask.ID, 0); err != nil || len(cps) != 1 || cps[0].Conversation != "conv-crash-1" || !cps[0].UncertainSideEffects {
		t.Fatalf("expected local checkpoint with conversation and side-effect flag, got %+v (%v)", cps, err)
	}

	// Kill the worker through Core, wait until non-live, then reconcile.
	if _, err := b.client.Kill(ctx, terms[0].Address); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		got, err := b.client.Get(ctx, terms[0].Address)
		if err == nil && !got.Live() {
			break
		}
		time.Sleep(30 * time.Millisecond)
	}
	if n, err := b.tasks.ReconcileExits(ctx); err != nil || n != 1 {
		t.Fatalf("killed worker reconcile: n=%d err=%v", n, err)
	}
	// Second pass is idempotent: zero duplicates.
	if n, err := b.tasks.ReconcileExits(ctx); err != nil || n != 0 {
		t.Fatalf("second reconcile created duplicate: n=%d err=%v", n, err)
	}
	incs, err := b.store.Incidents(ctx, storage.IncidentOpen)
	if err != nil || len(incs) != 1 || incs[0].Kind != storage.IncidentWorkerExit || incs[0].Task != killedTask.ID || !incs[0].UncertainSideEffects {
		t.Fatalf("unexpected incidents: %+v (%v)", incs, err)
	}

	// 2. Deliberate user stop (Launcher.End) must NOT create a false alarm.
	stoppedTask, err := b.tasks.Delegate(ctx, Request{
		Parent: b.parent.ID, Provider: "claude", Text: "User stopped task", Writes: false,
	})
	if err != nil {
		t.Fatal(err)
	}
	stoppedAttempt, _ := b.store.Attempt(ctx, stoppedTask.Attempt)
	if err := b.tasks.Launcher.End(ctx, stoppedAttempt.Session); err != nil {
		t.Fatal(err)
	}
	if n, err := b.tasks.ReconcileExits(ctx); err != nil || n != 0 {
		t.Fatalf("user stop created false alarm: n=%d err=%v", n, err)
	}

	// 3. Normal completion (Complete + process exit) must NOT create a false alarm.
	doneTask, err := b.tasks.Delegate(ctx, Request{
		Parent: b.parent.ID, Provider: "claude", Text: "Complete normally", Writes: false,
	})
	if err != nil {
		t.Fatal(err)
	}
	doneAttempt, _ := b.store.Attempt(ctx, doneTask.Attempt)
	if _, _, err := b.tasks.Complete(ctx, Worker{Session: doneAttempt.Session, Task: doneTask.ID, Attempt: doneAttempt.ID}, "All done"); err != nil {
		t.Fatal(err)
	}
	doneTerms, _ := b.client.List(ctx, map[string]string{terminal.LabelSession: doneAttempt.Session})
	for _, dt := range doneTerms {
		_, _ = b.client.Kill(ctx, dt.Address)
	}
	if n, err := b.tasks.ReconcileExits(ctx); err != nil || n != 0 {
		t.Fatalf("normal completion created false alarm: n=%d err=%v", n, err)
	}
}

// A worker that was answered is at work again, so its crash is noticed.
func TestACrashAfterAnAnswerIsNoticed(t *testing.T) {
	ctx := context.Background()
	b := newBench(t, ctx)
	made, err := b.tasks.Delegate(ctx, Request{Parent: b.parent.ID, Provider: "claude", Text: "Port the parser"})
	if err != nil {
		t.Fatal(err)
	}
	attempt, err := b.store.Attempt(ctx, made.Attempt)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := b.tasks.Block(ctx, Worker{Session: attempt.Session, Task: made.ID, Attempt: attempt.ID}, "Which dialect?"); err != nil {
		t.Fatal(err)
	}
	if _, err := b.store.Record(ctx, attempt.Session, events.Event{Kind: events.PromptSubmitted, Provider: "claude", Session: "conv-1", Turn: "t-2", Digest: "t-2"}, time.Now()); err != nil {
		t.Fatal(err)
	}
	live, err := b.client.List(ctx, map[string]string{terminal.LabelSession: attempt.Session})
	if err != nil || len(live) != 1 {
		t.Fatalf("the worker runs %d programs, %v; want 1", len(live), err)
	}
	if _, err := b.client.Kill(ctx, live[0].Address); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if got, err := b.client.Get(ctx, live[0].Address); err == nil && !got.Live() {
			break
		}
		time.Sleep(30 * time.Millisecond)
	}
	if n, err := b.tasks.ReconcileExits(ctx); err != nil || n != 1 {
		t.Errorf("the crash was recorded %d times, %v; want once", n, err)
	}
}
