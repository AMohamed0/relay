package storage

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/AMohamed0/relay/internal/events"
)

func TestBulkQueriesMatchSingleRowQueries(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, err := Open(ctx, filepath.Join(t.TempDir(), "bulk.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	now := time.UnixMilli(1_700_000_000_000)
	ws := Workspace{ID: "w1", Name: "repo", Path: "/tmp/repo", Created: now}
	if err := store.CreateWorkspace(ctx, ws); err != nil {
		t.Fatal(err)
	}

	// Create ordinary, handed-off, standalone-worktree, ended, and archived sessions.
	for i, id := range []string{"main", "handoff-dst", "own-wt", "ended", "archived"} {
		if err := store.CreateSession(ctx, Session{
			ID: id, Workspace: ws.ID, Provider: "claude", Title: id, Mode: "manual",
			Created: now.Add(time.Duration(i) * time.Second),
		}); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.EndSession(ctx, "ended", now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := store.ArchiveSession(ctx, "archived", now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}

	// Give "own-wt" its own copied worktree.
	if err := store.CreateWorktree(ctx, Worktree{
		Path: "/tmp/wt-own", Workspace: ws.ID, Branch: "relay/own", Writer: "own-wt", Reserved: now, Copy: "/tmp/copy-own",
	}); err != nil {
		t.Fatal(err)
	}

	// Hand off "main" to "handoff-dst" so "main" is parked.
	if _, err := store.SaveCheckpoint(ctx, Checkpoint{Session: "main", Objective: "obj", Created: now}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.db.ExecContext(ctx, `INSERT INTO assignments (session, work, seen, pending) VALUES ('handoff-dst', 'main', 1, 0)`); err != nil {
		t.Fatal(err)
	}
	if _, err := store.db.ExecContext(ctx, `INSERT INTO holders (work, session) VALUES ('main', 'handoff-dst')`); err != nil {
		t.Fatal(err)
	}

	// Delegate a task with two attempts (first attempt becomes parked).
	t1 := Task{ID: "t1", Workspace: ws.ID, Parent: "main", Provider: "codex", Text: "fix bug", Worktree: "/tmp/wt-t1", Attempt: "a1", Created: now.Add(10 * time.Second)}
	w1 := Session{ID: "worker-1", Workspace: ws.ID, Provider: "codex", Title: "worker 1", Mode: "manual", Created: now.Add(10 * time.Second)}
	if err := store.CreateDelegation(ctx, t1, w1, "relay/t1"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.Report(ctx, Report{Session: "worker-1", Task: "t1", Attempt: "a1", Kind: Failure, Text: "boom"}, now.Add(11*time.Second)); err != nil {
		t.Fatal(err)
	}
	// Delegate a second task that fails and gets cleared (must remain in InboxDetails because retryable).
	t2 := Task{ID: "t2", Workspace: ws.ID, Parent: "main", Provider: "claude", Text: "check tests", Attempt: "a2", Created: now.Add(12 * time.Second)}
	w2 := Session{ID: "worker-2", Workspace: ws.ID, Provider: "claude", Title: "worker 2", Mode: "manual", Created: now.Add(12 * time.Second)}
	if err := store.CreateDelegation(ctx, t2, w2, ""); err != nil {
		t.Fatal(err)
	}
	item2, _, err := store.Report(ctx, Report{Session: "worker-2", Task: "t2", Attempt: "a2", Kind: Failure, Text: "failed"}, now.Add(13*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if err := store.MarkRead(ctx, item2.ID, now.Add(14*time.Second)); err != nil {
		t.Fatal(err)
	}

	// Retry t1 with a new worker so worker-1 is parked and worker-1b holds t1.
	w1b := Session{ID: "worker-1b", Workspace: ws.ID, Provider: "codex", Title: "worker 1b", Mode: "manual", Created: now.Add(15 * time.Second)}
	if err := store.NextAttempt(ctx, "t1", "a1", "a1b", w1b); err != nil {
		t.Fatal(err)
	}
	item1b, _, err := store.Report(ctx, Report{Session: "worker-1b", Task: "t1", Attempt: "a1b", Kind: Result, Text: "fixed"}, now.Add(16*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if err := store.MarkRead(ctx, item1b.ID, now.Add(17*time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := store.ClearRead(ctx, now.Add(18*time.Second)); err != nil {
		t.Fatal(err)
	}

	// Add goal check on "handoff-dst" backed by task t1.
	if err := store.KeepGoal(ctx, GoalCheck{
		Session: "handoff-dst", Goal: "ship it", State: GoalChecking, Task: "t1", Model: "opus", Created: now, Updated: now,
	}); err != nil {
		t.Fatal(err)
	}

	// Record events with spending + results across sessions.
	for i, ev := range []struct {
		sess string
		e    events.Event
	}{
		{"main", events.Event{Kind: events.TurnEnded, Provider: "claude", Session: "c1", Turn: "1", Digest: "d1", Result: "first", InputTokens: 100, OutputTokens: 50, CostUSD: 0.01, Before: events.Tally{InputTokens: 20, OutputTokens: 10, CostUSD: 0.002}}},
		{"main", events.Event{Kind: events.TurnEnded, Provider: "claude", Session: "c1", Turn: "2", Digest: "d2", Result: "second", InputTokens: 200, OutputTokens: 80, CostUSD: 0.02, Before: events.Tally{InputTokens: 120, OutputTokens: 60, CostUSD: 0.012}}},
		{"main", events.Event{Kind: events.ToolFinished, Provider: "claude", Session: "c1", Turn: "3", Digest: "d3"}},
		{"own-wt", events.Event{Kind: events.TurnEnded, Provider: "claude", Session: "c2", Turn: "1", Digest: "d4", Result: "own result", InputTokens: 500, OutputTokens: 100}},
		{"ended", events.Event{Kind: events.TurnEnded, Provider: "claude", Session: "c3", Turn: "1", Digest: "d5", Result: "ended result"}},
		{"archived", events.Event{Kind: events.TurnEnded, Provider: "claude", Session: "c4", Turn: "1", Digest: "d6", Result: "archived result"}},
	} {
		if _, err := store.Record(ctx, ev.sess, ev.e, now.Add(time.Duration(i)*time.Minute)); err != nil {
			t.Fatal(err)
		}
	}

	allSessions, err := store.Sessions(ctx)
	if err != nil {
		t.Fatal(err)
	}

	// 1. ParkedSessions parity
	parked, err := store.ParkedSessions(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range allSessions {
		w, err := store.Work(ctx, s.ID)
		if err != nil {
			t.Fatal(err)
		}
		want := w.Holder != "" && w.Holder != s.ID
		if parked[s.ID] != want {
			t.Errorf("ParkedSessions[%s] = %v, want %v", s.ID, parked[s.ID], want)
		}
	}

	// 2. AllSessionSpent parity
	allSpent, err := store.AllSessionSpent(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range allSessions {
		want, err := store.SessionSpent(ctx, s.ID)
		if err != nil {
			t.Fatal(err)
		}
		got := allSpent[s.ID]
		got.Session = s.ID
		if !reflect.DeepEqual(got, want) {
			t.Errorf("AllSessionSpent[%s] = %+v, want %+v", s.ID, got, want)
		}
	}

	// 3. LatestEvents parity
	latest, err := store.LatestEvents(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range allSessions {
		want, ok, err := store.LatestEvent(ctx, s.ID)
		if err != nil {
			t.Fatal(err)
		}
		got, gotOK := latest[s.ID]
		if gotOK != ok || (ok && !reflect.DeepEqual(got, want)) {
			t.Errorf("LatestEvents[%s] = (%+v, %v), want (%+v, %v)", s.ID, got, gotOK, want, ok)
		}
	}

	// 4. AllSessionDelegations parity
	delegations, err := store.AllSessionDelegations(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range allSessions {
		var want SessionDelegation
		attempt, err := store.WorkerAttempt(ctx, s.ID)
		if errors.Is(err, ErrNotFound) {
			if tree, err := store.SessionWorktree(ctx, s.ID); err == nil {
				want = SessionDelegation{Worktree: tree.Path, Branch: tree.Branch, Copied: tree.Copy != ""}
			}
		} else if err != nil {
			t.Fatal(err)
		} else {
			tsk, err := store.Task(ctx, attempt.Task)
			if err != nil {
				t.Fatal(err)
			}
			want.Parent, want.Task = tsk.Parent, tsk.ID
			if tsk.Worktree != "" {
				tree, err := store.Worktree(ctx, tsk.Worktree)
				if err != nil {
					t.Fatal(err)
				}
				want.Worktree, want.Branch = tree.Path, tree.Branch
			}
		}
		if got := delegations[s.ID]; got != want {
			t.Errorf("AllSessionDelegations[%s] = %+v, want %+v", s.ID, got, want)
		}
	}

	// 5. AllGoalChecks parity
	goals, err := store.AllGoalChecks(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(goals) != 1 || goals["handoff-dst"].Checker != "worker-1b" {
		t.Errorf("AllGoalChecks = %+v, want handoff-dst with checker worker-1b", goals)
	}

	// 6. ActiveLastResults parity
	results, err := store.ActiveLastResults(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 2 || results[0].Session != "main" || results[0].Result != "second" || results[1].Session != "own-wt" || results[1].Result != "own result" {
		t.Errorf("ActiveLastResults = %+v", results)
	}

	// 7. DelegatedWithAttempts parity
	delTasks, err := store.DelegatedWithAttempts(ctx, "main")
	if err != nil {
		t.Fatal(err)
	}
	if len(delTasks) != 2 || delTasks[0].ID != "t1" || delTasks[0].Worker != "worker-1b" || delTasks[1].ID != "t2" || delTasks[1].Worker != "worker-2" {
		t.Errorf("DelegatedWithAttempts = %+v", delTasks)
	}

	// 8. InboxDetails parity (cleared non-retryable result omitted; unread failure & retryable failure kept, newest first)
	inbox, err := store.InboxDetails(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(inbox) != 2 || inbox[0].Task != "t2" || !inbox[0].Retry || inbox[1].Task != "t1" || inbox[1].Retry {
		t.Errorf("InboxDetails = %+v", inbox)
	}

	// 9. Folders single-query check
	folders, err := store.Folders(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(folders) != 2 || folders[0].Path != "/tmp/wt-own" || folders[0].Copy != "/tmp/copy-own" || folders[1].Path != "/tmp/wt-t1" || folders[1].Task != "t1" {
		t.Errorf("Folders = %+v", folders)
	}
}
