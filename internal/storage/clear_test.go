package storage

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

// Clearing read messages takes only those that wait for nothing more off the
// Inbox list, and keeps every one stored for the sessions that read them.
func TestClearingReadMessagesKeepsWhatStillWaits(t *testing.T) {
	ctx := context.Background()
	s, _ := delegated(t, filepath.Join(t.TempDir(), "relay.db"), "")
	at := taskTime.Add(time.Hour)

	failed, _ := report(t, s, Failure, "The tests do not build.")
	if err := s.MarkRead(ctx, failed.ID, at); err != nil {
		t.Fatal(err)
	}
	cleared := func(id int64) bool {
		t.Helper()
		inbox, err := s.Inbox(ctx, "")
		if err != nil {
			t.Fatal(err)
		}
		for _, item := range inbox {
			if item.ID == id {
				return !item.Cleared.IsZero()
			}
		}
		t.Fatalf("report %d is no longer stored", id)
		return false
	}
	// A failure the task can still be retried from stays, read or not.
	if err := s.ClearRead(ctx, at); err != nil || cleared(failed.ID) {
		t.Fatalf("the retryable failure was cleared: %v", err)
	}
	// Once the task moved on to another attempt, it waits for nothing.
	if err := s.NextAttempt(ctx, "task-1", "attempt-1", "attempt-2", worker("worker-2")); err != nil {
		t.Fatal(err)
	}
	result, _, err := s.Report(ctx, Report{Session: "worker-2", Task: "task-1", Attempt: "attempt-2", Kind: Result, Text: "Fixed."}, at)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.ClearRead(ctx, at); err != nil || !cleared(failed.ID) {
		t.Fatalf("the old read failure stayed listed: %v", err)
	}
	if cleared(result.ID) {
		t.Error("an unread result was cleared")
	}
	if inbox, err := s.Inbox(ctx, "parent"); err != nil || len(inbox) != 2 {
		t.Errorf("the parent's own inbox = %+v, %v; want both reports still there", inbox, err)
	}

	record := func(key string, status IncidentStatus, read bool) Incident {
		t.Helper()
		inc := Incident{Key: key, Workspace: "w-1", Task: "task-1", Kind: IncidentPRClosed, Status: status, Title: key, Detail: key, Created: taskTime}
		if read {
			inc.Read = taskTime
		}
		stored, _, err := s.RecordIncident(ctx, inc)
		if err != nil {
			t.Fatal(err)
		}
		return stored
	}
	open, resolved, unread := record("open", IncidentOpen, true), record("resolved", IncidentResolved, true), record("unread", IncidentResolved, false)
	if err := s.ClearRead(ctx, at); err != nil {
		t.Fatal(err)
	}
	for _, want := range []struct {
		inc     Incident
		cleared bool
	}{{open, false}, {resolved, true}, {unread, false}} {
		if got, err := s.Incident(ctx, want.inc.ID); err != nil || got.Cleared.IsZero() == want.cleared {
			t.Errorf("incident %q cleared = %v, want %v (%v)", want.inc.Key, !got.Cleared.IsZero(), want.cleared, err)
		}
	}
}
