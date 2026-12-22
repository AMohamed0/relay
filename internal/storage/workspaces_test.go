package storage

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/AMohamed0/relay/internal/events"
)

func TestWorkspacesAndSessionsSurviveReopening(t *testing.T) {
	path := filepath.Join(t.TempDir(), "relay.db")
	ctx := context.Background()
	at := time.UnixMilli(1_797_165_000_000)
	first := open(t, path)
	relay := Workspace{ID: "w-1", Name: "Relay", Path: "/work/relay", Created: at, AutoReview: true, AutoSecurity: true}
	if err := first.CreateWorkspace(ctx, relay); err != nil {
		t.Fatal(err)
	}
	// The same folder cannot become a second workspace.
	if err := first.CreateWorkspace(ctx, Workspace{ID: "w-2", Name: "Again", Path: "/work/relay", Created: at}); !errors.Is(err, ErrExists) {
		t.Errorf("a second workspace for one folder: %v, want ErrExists", err)
	}
	fix := Session{ID: "s-1", Workspace: "w-1", Provider: "claude", Title: "Fix the parser", Mode: "manual", Created: at}
	review := Session{ID: "s-2", Workspace: "w-1", Provider: "codex", Title: "Review", Model: "gpt-6.3-astra", Mode: "workspace-write", Created: at.Add(time.Minute)}
	for _, n := range []Session{fix, review} {
		if err := first.CreateSession(ctx, n); err != nil {
			t.Fatal(err)
		}
	}
	if err := first.CreateSession(ctx, Session{ID: "s-3", Workspace: "nowhere", Provider: "claude", Created: at}); err == nil {
		t.Error("a session in a workspace that does not exist was stored")
	}
	if err := first.RenameSession(ctx, "s-1", "Fix the date parser"); err != nil {
		t.Fatal(err)
	}
	ended := at.Add(time.Hour)
	if err := first.EndSession(ctx, "s-2", ended); err != nil {
		t.Fatal(err)
	}
	if err := first.EndSession(ctx, "s-2", ended.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := first.RenameSession(ctx, "s-9", "Nothing"); !errors.Is(err, ErrNotFound) {
		t.Errorf("renaming a session that does not exist: %v, want ErrNotFound", err)
	}
	first.Close()

	second := open(t, path)
	workspaces, err := second.Workspaces(ctx)
	if err != nil || len(workspaces) != 1 || workspaces[0] != relay {
		t.Fatalf("workspaces = %+v, %v; want only %+v", workspaces, err, relay)
	}
	if found, err := second.Workspace(ctx, "w-1"); err != nil || found != relay {
		t.Errorf("workspace w-1 = %+v, %v", found, err)
	}
	if _, err := second.Workspace(ctx, "w-9"); !errors.Is(err, ErrNotFound) {
		t.Errorf("a workspace that does not exist: %v, want ErrNotFound", err)
	}
	sessions, err := second.Sessions(ctx)
	if err != nil || len(sessions) != 2 {
		t.Fatalf("sessions = %+v, %v; want two", sessions, err)
	}
	fix.Title = "Fix the date parser"
	review.Ended = ended
	if sessions[0] != fix || sessions[1] != review {
		t.Errorf("sessions = %+v\nwant       %+v", sessions, []Session{fix, review})
	}
	if found, err := second.Session(ctx, "s-2"); err != nil || found != review {
		t.Errorf("session s-2 = %+v, %v", found, err)
	}
}

func TestConversationIsTheOneTheProviderLastNamed(t *testing.T) {
	s := open(t, filepath.Join(t.TempDir(), "relay.db"))
	ctx := context.Background()
	if got, err := s.Conversation(ctx, "s-1"); err != nil || got != "" {
		t.Errorf("before any report: %q, %v; want none", got, err)
	}
	at := time.UnixMilli(1_797_165_000_000)
	if err := s.CreateWorkspace(ctx, Workspace{ID: "w-1", Name: "Work", Path: "/work", Created: at}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"s-1", "s-2"} {
		if err := s.CreateSession(ctx, Session{ID: id, Workspace: "w-1", Provider: "claude", Title: id, Mode: "manual", Created: at}); err != nil {
			t.Fatal(err)
		}
	}
	// A session that was resumed under a new conversation, and another beside it.
	for _, e := range []struct {
		relay, provider, conversation string
	}{{"s-1", "claude", "c-old"}, {"s-2", "claude", "c-other"}, {"s-1", "claude", "c-new"}} {
		event := events.Event{Kind: events.SessionStarted, Provider: e.provider, Session: e.conversation, Digest: e.conversation}
		if _, err := s.Record(ctx, e.relay, event, at); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := s.Conversation(ctx, "s-1"); err != nil || got != "c-new" {
		t.Errorf("conversation = %q, %v; want c-new", got, err)
	}
	// A report that claims to be from another provider names nothing this
	// session's own program will ever be given.
	other := events.Event{Kind: events.SessionStarted, Provider: "codex", Session: "x-forged", Digest: "x-forged"}
	if _, err := s.Record(ctx, "s-1", other, at); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Conversation(ctx, "s-1"); err != nil || got != "c-new" {
		t.Errorf("after another provider's report: %q, %v; want c-new still", got, err)
	}
}

func TestTouchSessionUpdatesMonotonicallyAndSurvivesReopening(t *testing.T) {
	path := filepath.Join(t.TempDir(), "relay.db")
	ctx := context.Background()
	at := time.UnixMilli(1_797_165_000_000)
	first := open(t, path)
	if err := first.CreateWorkspace(ctx, Workspace{ID: "w-1", Name: "Work", Path: "/work", Created: at}); err != nil {
		t.Fatal(err)
	}
	if err := first.CreateSession(ctx, Session{ID: "s-1", Workspace: "w-1", Provider: "claude", Title: "Fix", Mode: "manual", Created: at}); err != nil {
		t.Fatal(err)
	}
	newer := at.Add(5 * time.Minute)
	if err := first.TouchSession(ctx, "s-1", newer); err != nil {
		t.Fatal(err)
	}
	// An earlier timestamp must never move the recorded update backwards.
	if err := first.TouchSession(ctx, "s-1", at.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := first.TouchSession(ctx, "missing", newer); !errors.Is(err, ErrNotFound) {
		t.Errorf("touching a missing session: %v, want ErrNotFound", err)
	}
	first.Close()

	second := open(t, path)
	got, err := second.Session(ctx, "s-1")
	if err != nil {
		t.Fatal(err)
	}
	if !got.Updated.Equal(newer) {
		t.Errorf("Updated = %v, want %v", got.Updated, newer)
	}
}

// What a session is started again with follows its provider. A session from an
// earlier Relay says that it does not, until its provider confirms something.
func TestASessionsSettingsAreKept(t *testing.T) {
	ctx := context.Background()
	s, err := Open(ctx, filepath.Join(t.TempDir(), "relay.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.CreateWorkspace(ctx, Workspace{ID: "w-1", Name: "Work", Path: "/work", Created: time.UnixMilli(1)}); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateSession(ctx, Session{ID: "s-1", Workspace: "w-1", Provider: "claude", Mode: "acceptEdits", Model: "haiku", Effort: "low", Created: time.UnixMilli(1)}); err != nil {
		t.Fatal(err)
	}
	if n, err := s.Session(ctx, "s-1"); err != nil || n.Unkept {
		t.Fatalf("a new session = %+v, %v; want its settings kept", n, err)
	}
	if changed, err := s.KeepSettings(ctx, "s-1", "acceptEdits", "haiku", "low"); err != nil || changed {
		t.Errorf("keeping what is stored already: changed %v, %v", changed, err)
	}
	if changed, err := s.KeepSettings(ctx, "s-1", "manual", "opus", ""); err != nil || !changed {
		t.Errorf("keeping a change: changed %v, %v", changed, err)
	}
	if n, err := s.Session(ctx, "s-1"); err != nil || n.Mode != "manual" || n.Model != "opus" || n.Effort != "" {
		t.Errorf("the session = %+v, %v; want what was kept", n, err)
	}

	// As the database's upgrade leaves a session that was there before.
	if _, err := s.db.Exec("UPDATE sessions SET unkept = 1"); err != nil {
		t.Fatal(err)
	}
	if n, err := s.Session(ctx, "s-1"); err != nil || !n.Unkept {
		t.Errorf("an earlier Relay's session = %+v, %v; want it to say nothing was kept", n, err)
	}
	if changed, err := s.KeepSettings(ctx, "s-1", "manual", "opus", ""); err != nil || !changed {
		t.Errorf("the first confirmation: changed %v, %v", changed, err)
	}
	if n, err := s.Session(ctx, "s-1"); err != nil || n.Unkept {
		t.Errorf("once confirmed = %+v, %v; want it kept", n, err)
	}
}
