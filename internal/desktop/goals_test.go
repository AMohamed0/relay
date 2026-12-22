package desktop

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/AMohamed0/relay/internal/chat"
	"github.com/AMohamed0/relay/internal/events"
	"github.com/AMohamed0/relay/internal/storage"
)

func TestAGoalIsCheckedOnlyWhenThePersonAsks(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	b, _, _ := delegating(t, ctx)
	gitIn(t, b.workspace.Path, "init", "-q", "-b", "main")
	writeIn(t, b.workspace.Path, "parser.go", "package parser\n")
	gitIn(t, b.workspace.Path, "add", ".")
	gitIn(t, b.workspace.Path, "commit", "-q", "-m", "start")
	settled := make(chan struct{}, 10)
	b.backend.Read = func() { settled <- struct{}{} }
	started, err := b.sessions.Start(ctx, StartRequest{Workspace: b.workspace.ID, Provider: "claude", Title: "Endpoints", Mode: "manual"})
	if err != nil {
		t.Fatal(err)
	}
	p := b.hosted(t, ctx, started.ID)
	p.host.Record = func(e events.Event) {
		if _, err := b.backend.Store.Record(ctx, started.ID, e, time.Now()); err != nil {
			t.Error(err)
		}
	}
	chats := &Chats{Backend: b.backend}
	defer chats.ServiceShutdown()
	view, err := chats.Open(ctx, started.ID)
	if err != nil {
		t.Fatal(err)
	}
	shown := func(want string) *GoalCheck {
		t.Helper()
		now, err := b.sessions.current(ctx, started.ID)
		if err != nil {
			t.Fatal(err)
		}
		got := ""
		if now.Goal != nil {
			got = now.Goal.State
		}
		if got != want {
			t.Fatalf("the goal's check is %q, want %q", got, want)
		}
		return now.Goal
	}

	// An ordinary goal is not.
	if err := chats.Slash(ctx, view, "goal", "Tidy up"); err != nil {
		t.Fatal(err)
	}
	shown("")
	if err := chats.SetGoal(ctx, view, "Every endpoint has a test"); err != nil {
		t.Fatal(err)
	}
	if did := p.seen(); len(did) != 2 || did[1].Op != chat.OpSlash || did[1].Name != "goal" || did[1].Text != "Every endpoint has a test" {
		t.Fatalf("the provider was told %+v", did)
	}
	if g := shown("open"); g.Goal != "Every endpoint has a test" {
		t.Errorf("the goal = %+v", g)
	}
	if g, err := b.backend.Store.GoalCheck(ctx, started.ID); err != nil || len(g.Since) != 40 {
		t.Errorf("the goal = %+v, %v; want the commit it was set at", g, err)
	}

	// Asking about it or pausing it changes nothing, a new wording is kept,
	// and a goal the provider turns down leaves the one before.
	for _, args := range []string{"", "status", "pause", "resume", "edit Every endpoint has two tests"} {
		if err := chats.Slash(ctx, view, "goal", args); err != nil {
			t.Fatal(err)
		}
	}
	if err := chats.SetGoal(ctx, view, "refused"); err == nil {
		t.Error("a goal the provider turned down was taken as set")
	}
	if g := shown("open"); g.Goal != "Every endpoint has two tests" {
		t.Errorf("the goal = %+v", g)
	}

	// Clearing it ends the matter.
	if err := chats.Slash(ctx, view, "goal", "clear"); err != nil {
		t.Fatal(err)
	}
	shown("")

	// Once met, it is being checked until the outcome is in.
	if err := chats.SetGoal(ctx, view, "Every endpoint has a test"); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []events.Kind{events.GoalEnded, events.TurnEnded} {
		if _, err := b.backend.Store.Record(ctx, started.ID, events.Event{Kind: kind, Goal: events.GoalChange{Objective: "Every endpoint has a test"}, Provider: "claude", Session: "c-1", Digest: string(kind)}, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	shown("checking")
	if err := Tell(ctx, b.sessions, started.ID); err != nil {
		t.Fatal(err)
	}
	select {
	case <-settled:
	case <-time.After(10 * time.Second):
		t.Fatal("nothing started the check")
	}
	if _, err := b.sessions.DropGoalCheck(ctx, started.ID); err == nil {
		t.Error("a check that is under way was dropped")
	}
	if _, err := b.backend.Store.FinishGoal(ctx, started.ID, "", storage.GoalMet, "All of them do.", time.Now()); err != nil {
		t.Fatal(err)
	}
	if g := shown("met"); g.Report != "All of them do." {
		t.Errorf("the goal = %+v", g)
	}
	if _, err := b.sessions.DropGoalCheck(ctx, started.ID); err != nil {
		t.Fatal(err)
	}
	shown("")
}

func TestASessionWhoseGoalIsBeingCheckedIsNotDone(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, err := storage.Open(ctx, filepath.Join(t.TempDir(), "relay.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	at := time.Now()
	if err := store.CreateWorkspace(ctx, storage.Workspace{ID: "w-1", Name: "Relay", Path: "/work", Created: at}); err != nil {
		t.Fatal(err)
	}
	if err := store.CreateSession(ctx, storage.Session{ID: "s-1", Workspace: "w-1", Provider: "claude", Title: "Plan", Mode: "manual", Created: at}); err != nil {
		t.Fatal(err)
	}
	sessions := &Sessions{Backend: &Backend{Store: store}}
	for state, still := range map[storage.GoalState]bool{
		storage.GoalOpen: false, storage.GoalReached: true, storage.GoalStarting: true, storage.GoalMet: false, storage.GoalMissing: false, storage.GoalUnchecked: false,
	} {
		if err := store.KeepGoal(ctx, storage.GoalCheck{Session: "s-1", Goal: "Ship", State: state, Created: at, Updated: at}); err != nil {
			t.Fatal(err)
		}
		one := Session{ID: "s-1", Live: true, Status: "done"}
		if err := sessions.goal(ctx, &one); err != nil {
			t.Fatal(err)
		}
		if one.Background != still {
			t.Errorf("with its goal %s the session still works: %v, want %v", state, one.Background, still)
		}
	}
}

// Command receipt is not provider acceptance. An existing Codex goal makes
// /goal B a read of A, even when the person ticked the box for B.
func TestAcknowledgingGoalCommandKeepsExistingCheck(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	b, _, _ := delegating(t, ctx)
	s, err := b.sessions.Start(ctx, StartRequest{Workspace: b.workspace.ID, Provider: "codex", Title: "Checks", Mode: "read-only"})
	if err != nil {
		t.Fatal(err)
	}
	b.hosted(t, ctx, s.ID)
	chats := &Chats{Backend: b.backend}
	defer chats.ServiceShutdown()
	view, err := chats.Open(ctx, s.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := b.backend.Store.KeepGoal(ctx, storage.GoalCheck{Session: s.ID, Goal: "A", State: storage.GoalOpen}); err != nil {
		t.Fatal(err)
	}
	for _, send := range []func() error{func() error { return chats.SetGoal(ctx, view, "B") }, func() error { return chats.Slash(ctx, view, "goal", "B") }} {
		if err := send(); err != nil {
			t.Fatal(err)
		}
		if g, err := b.backend.Store.GoalCheck(ctx, s.ID); err != nil || g.Goal != "A" {
			t.Errorf("after host receipt: %+v, %v", g, err)
		}
	}
}
