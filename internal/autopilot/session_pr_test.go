package autopilot

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/AMohamed0/relay/internal/events"
	"github.com/AMohamed0/relay/internal/session"
	"github.com/AMohamed0/relay/internal/storage"
	"github.com/AMohamed0/relay/internal/terminal"
)

// A failing check on the pull request of a session with a folder of its own
// is sent to that session, once it is at rest and only with Autopilot on,
// within the same cap of rounds as a task's. No task is made for it.
func TestPRAutopilotTellsTheSessionWhoseFolderItIs(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	b := newBench(t, ctx)
	engine := b.engine()
	folder := t.TempDir()
	n, err := b.router.Tasks.Launcher.Start(ctx, session.Request{
		Workspace: "w-1", Provider: "claude", Title: "Speed up the parser", Mode: "manual",
		Stored: func(ctx context.Context, n storage.Session) error {
			return b.store.CreateWorktree(ctx, storage.Worktree{Path: folder, Workspace: "w-1", Branch: "relay/speed-up", Writer: n.ID, Reserved: time.Now()})
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	b.atRest(t, ctx, n.ID)
	if _, err := b.store.LinkPR(ctx, storage.LinkedPR{
		Session: n.ID, Workspace: "w-1", Repo: "acme/relay", Number: 56,
		URL: "https://github.com/acme/relay/pull/56", Branch: "relay/speed-up", State: "OPEN", HeadSHA: "sha-current",
	}); err != nil {
		t.Fatal(err)
	}
	record := func(key string) storage.Incident {
		t.Helper()
		inc, _, err := b.store.RecordIncident(ctx, storage.Incident{
			Key: key, Workspace: "w-1", Session: n.ID, Kind: storage.IncidentPRFailing, Status: storage.IncidentOpen,
			Title: "PR #56 · Checks failing", Detail: "lint failed", PRRepo: "acme/relay", PRNumber: 56, PRHead: "sha-current",
		})
		if err != nil {
			t.Fatal(err)
		}
		return inc
	}
	first := record("pr:acme/relay#56:fail:sha-current:a")

	// Autopilot off: nothing is typed.
	if err := engine.Settle(ctx); err != nil {
		t.Fatal(err)
	}
	if inc, _ := b.store.Incident(ctx, first.ID); inc.Status != storage.IncidentOpen {
		t.Fatalf("with Autopilot off the incident = %s", inc.Status)
	}

	_ = b.store.SetAutopilot(ctx, "w-1", true)
	if err := engine.Settle(ctx); err != nil {
		t.Fatal(err)
	}
	b.shows(t, ctx, n.ID, "Investigate the failing CI checks")
	if inc, _ := b.store.Incident(ctx, first.ID); inc.Status != storage.IncidentResolved {
		t.Errorf("the incident sent to the session = %s, want resolved", inc.Status)
	}
	if pr, _ := b.store.LinkedPRFor(ctx, n.ID); pr.AutoFixRounds != 1 {
		t.Errorf("rounds = %d, want 1", pr.AutoFixRounds)
	}
	if id, _ := b.store.WorktreeTask(ctx, folder); id != "" {
		t.Errorf("a task, %s, was made for a session's own PR", id)
	}

	// While the session works, nothing more is typed.
	b.says(t, ctx, n.ID, "stand-in-works", "working")
	second := record("pr:acme/relay#56:fail:sha-current:b")
	if err := engine.Settle(ctx); err != nil {
		t.Fatal(err)
	}
	if inc, _ := b.store.Incident(ctx, second.ID); inc.Status != storage.IncidentOpen {
		t.Errorf("a busy session was sent a fix: %s", inc.Status)
	}
	if pr, _ := b.store.LinkedPRFor(ctx, n.ID); pr.AutoFixRounds != 1 {
		t.Errorf("rounds while busy = %d, want 1", pr.AutoFixRounds)
	}
}

// A session the person ended is not started again for its pull request, by
// Autopilot or from the Inbox. The incident stays open for them.
func TestAnEndedSessionIsNotStartedForItsPullRequest(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	b, engine := reviewing(t, ctx)
	launcher := b.router.Tasks.Launcher
	n, err := launcher.Start(ctx, session.Request{
		Workspace: "w-1", Provider: "claude", Title: "Speed up the parser", Mode: "acceptEdits",
		Stored: func(ctx context.Context, n storage.Session) error {
			return b.store.CreateWorktree(ctx, storage.Worktree{Path: t.TempDir(), Workspace: "w-1", Branch: "relay/speed-up", Writer: n.ID, Reserved: now})
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	b.atRest(t, ctx, n.ID)
	// It has a conversation to resume, so only its end keeps it from starting.
	if _, err := b.store.Record(ctx, n.ID, events.Event{Kind: events.TurnEnded, Provider: "claude", Session: "conv-1", Turn: "t-1", Digest: "t-1"}, now); err != nil {
		t.Fatal(err)
	}
	if err := launcher.End(ctx, n.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := b.store.LinkPR(ctx, storage.LinkedPR{
		Session: n.ID, Workspace: "w-1", Repo: "acme/relay", Number: 56,
		URL: "https://github.com/acme/relay/pull/56", Branch: "relay/speed-up", State: "OPEN", HeadSHA: "sha-current",
	}); err != nil {
		t.Fatal(err)
	}
	inc, _, err := b.store.RecordIncident(ctx, storage.Incident{
		Key: "pr:acme/relay#56:fail:sha-current:a", Workspace: "w-1", Session: n.ID, Kind: storage.IncidentPRFailing, Status: storage.IncidentOpen,
		Title: "PR #56 · Checks failing", Detail: "lint failed", PRRepo: "acme/relay", PRNumber: 56, PRHead: "sha-current",
	})
	if err != nil {
		t.Fatal(err)
	}
	settles(t, ctx, engine)
	if _, err := TellFolderWriter(ctx, b.store, launcher, n.ID, "Fix the checks."); !errors.Is(err, ErrEnded) {
		t.Errorf("telling the ended session: %v, want ErrEnded", err)
	}
	if live, err := b.client.List(ctx, map[string]string{terminal.LabelSession: n.ID}); err != nil || len(live) != 0 {
		t.Errorf("the ended session runs %d programs, %v; want none", len(live), err)
	}
	if after, err := b.store.Incident(ctx, inc.ID); err != nil || after.Status != storage.IncidentOpen {
		t.Errorf("the incident = %s, %v; want it left open", after.Status, err)
	}
}
