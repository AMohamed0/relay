package storage

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/AMohamed0/relay/internal/events"
)

func open(t *testing.T, path string) *Store {
	t.Helper()
	store, err := Open(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	return store
}

func record(t *testing.T, s *Store, e events.Event) bool {
	t.Helper()
	e.Provider, e.Session = "claude", "conversation-1"
	stored, err := s.Record(context.Background(), "relay-1", e, time.UnixMilli(1_797_165_000_000))
	if err != nil {
		t.Fatal(err)
	}
	return stored
}

func TestAResultIsStoredOnce(t *testing.T) {
	s := open(t, filepath.Join(t.TempDir(), "relay.db"))
	result := events.Event{Kind: events.TurnEnded, Turn: "turn-1", Result: "The test passes.", Digest: "a"}

	if !record(t, s, result) {
		t.Fatal("the first report was not stored")
	}
	// The provider repeats the hook, here with a different payload digest.
	repeat := result
	repeat.Digest = "b"
	if record(t, s, repeat) {
		t.Error("a repeated result was stored again")
	}
	// Something else happens in between. The repeat is still recognised.
	record(t, s, events.Event{Kind: events.Attention, Detail: "idle_prompt", Digest: "c"})
	if record(t, s, result) {
		t.Error("a late repeat of the result was stored again")
	}

	got, err := s.Events(context.Background(), "claude", "conversation-1", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Result != "The test passes." || got[0].RelaySession != "relay-1" || got[1].Kind != events.Attention {
		t.Fatalf("stored = %+v, want the result once and then the notice", got)
	}
	if got[0].Received.UnixMilli() != 1_797_165_000_000 {
		t.Errorf("received = %v, want the time it was reported", got[0].Received)
	}
	later, err := s.Events(context.Background(), "claude", "conversation-1", got[0].ID)
	if err != nil || len(later) != 1 || later[0].ID != got[1].ID {
		t.Errorf("events after the first = %+v, %v; want only the second", later, err)
	}
}

func TestEventsWithoutAnIdentity(t *testing.T) {
	s := open(t, filepath.Join(t.TempDir(), "relay.db"))
	approval := events.Event{Kind: events.ApprovalRequested, Turn: "turn-1", Tool: "Bash", Detail: "make test", Digest: "same"}

	if !record(t, s, approval) {
		t.Fatal("the first approval request was not stored")
	}
	if record(t, s, approval) {
		t.Error("an immediate repeat was stored again")
	}
	// The same command asked for again later is a new request, not a repeat.
	record(t, s, events.Event{Kind: events.ToolFinished, ToolUse: "tool-1", Digest: "other"})
	if !record(t, s, approval) {
		t.Error("a second, separate request for the same command was dropped")
	}
}

func TestSessionsDoNotShareIdentities(t *testing.T) {
	s := open(t, filepath.Join(t.TempDir(), "relay.db"))
	ctx := context.Background()
	for _, session := range []string{"one", "two"} {
		e := events.Event{Kind: events.TurnEnded, Provider: "claude", Session: session, Turn: "turn-1", Digest: "d"}
		if stored, err := s.Record(ctx, "", e, time.Now()); err != nil || !stored {
			t.Errorf("session %s: stored = %v, err = %v; want its own result stored", session, stored, err)
		}
	}
}

func TestReportersWritingTogetherLoseNothing(t *testing.T) {
	path := filepath.Join(t.TempDir(), "relay.db")
	open(t, path)
	const reporters, each = 8, 25
	var wg sync.WaitGroup
	for r := range reporters {
		wg.Add(1)
		go func() {
			defer wg.Done()
			// Each hook is its own process with its own connection.
			store, err := Open(context.Background(), path)
			if err != nil {
				t.Error(err)
				return
			}
			defer store.Close()
			for i := range each {
				e := events.Event{Kind: events.ToolStarted, Provider: "claude", Session: "busy",
					ToolUse: string(rune('a'+r)) + string(rune('a'+i)), Digest: "x"}
				if _, err := store.Record(context.Background(), "relay-1", e, time.Now()); err != nil {
					t.Error(err)
					return
				}
			}
		}()
	}
	wg.Wait()
	got, err := open(t, path).Events(context.Background(), "claude", "busy", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != reporters*each {
		t.Errorf("%d events stored, want %d", len(got), reporters*each)
	}
}

func TestOpenRefusesANewerDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "relay.db")
	s := open(t, path)
	if _, err := s.db.Exec("PRAGMA user_version = 99"); err != nil {
		t.Fatal(err)
	}
	s.Close()
	if _, err := Open(context.Background(), path); err == nil {
		t.Fatal("a database from a newer Relay was opened")
	}
}

func TestARelaySessionCollectsEveryConversation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "relay.db")
	s := open(t, path)
	ctx := context.Background()
	at := time.UnixMilli(1_797_165_000_000)
	// One Relay session whose work moved from Claude Code to Antigravity, and another beside it.
	for _, e := range []struct {
		relay string
		event events.Event
	}{
		{"relay-1", events.Event{Kind: events.TurnEnded, Provider: "claude", Session: "c-1", Turn: "t-1", Digest: "a"}},
		{"relay-2", events.Event{Kind: events.TurnEnded, Provider: "claude", Session: "c-2", Turn: "t-1", Digest: "b"}},
		{"relay-1", events.Event{Kind: events.SessionStarted, Provider: "antigravity", Session: "g-1", Digest: "c"}},
	} {
		if _, err := s.Record(ctx, e.relay, e.event, at); err != nil {
			t.Fatal(err)
		}
	}
	all, err := s.SessionEvents(ctx, "relay-1", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 2 || all[0].Provider != "claude" || all[0].Session != "c-1" || all[1].Provider != "antigravity" || all[1].Session != "g-1" {
		t.Fatalf("relay-1 holds %+v, want its Claude Code result then its Antigravity start", all)
	}
	later, err := s.SessionEvents(ctx, "relay-1", all[0].ID)
	if err != nil || len(later) != 1 || later[0].Kind != events.SessionStarted {
		t.Errorf("after the first event: %+v, %v; want only the second", later, err)
	}
}

// The database holds what sessions said and did, so only its owner may read
// it, however the folder around it is set. One that already exists with wider
// permissions is closed up.
func TestTheDatabaseIsItsOwnersAlone(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "relay.db")
	open(t, path).Close()
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	s := open(t, path)
	// A write makes SQLite keep its own files beside the database.
	if err := s.CreateWorkspace(context.Background(), Workspace{ID: "w-1", Name: "Work", Path: "/work", Created: time.UnixMilli(1)}); err != nil {
		t.Fatal(err)
	}
	found, err := filepath.Glob(path + "*")
	if err != nil || len(found) < 2 {
		t.Fatalf("the database's files are %q, %v; want it and what SQLite keeps beside it", found, err)
	}
	for _, name := range found {
		if info, err := os.Stat(name); err != nil || info.Mode().Perm() != 0o600 {
			t.Errorf("%s has permissions %v, %v; want 600", filepath.Base(name), info.Mode().Perm(), err)
		}
	}
}

// A database whose version is not one this Relay could have written is
// refused with a reason, whichever way it is out of range.
func TestADatabaseWithAnImpossibleVersionIsRefused(t *testing.T) {
	for _, version := range []int{-1, len(migrations) + 1} {
		path := filepath.Join(t.TempDir(), "relay.db")
		db, err := sql.Open("sqlite", "file:"+path)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(fmt.Sprintf("PRAGMA user_version = %d", version)); err != nil {
			t.Fatal(err)
		}
		db.Close()
		if s, err := Open(context.Background(), path); err == nil {
			s.Close()
			t.Errorf("a database at version %d was opened", version)
		} else if !strings.Contains(err.Error(), "this Relay knows") {
			t.Errorf("version %d: %v; want the reason", version, err)
		}
	}
}
