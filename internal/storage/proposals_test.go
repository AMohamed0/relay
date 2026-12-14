package storage

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestAProposalIsDecidedOnce(t *testing.T) {
	s := open(t, filepath.Join(t.TempDir(), "relay.db"))
	ctx := context.Background()
	at := time.UnixMilli(1_797_165_000_000)
	if err := s.CreateWorkspace(ctx, Workspace{ID: "w-1", Name: "Relay", Path: "/work/relay", Created: at}); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateSession(ctx, Session{ID: "parent", Workspace: "w-1", Provider: "claude", Title: "Plan", Mode: "manual", Created: at}); err != nil {
		t.Fatal(err)
	}
	asked := Proposal{Parent: "parent", Provider: "codex", Mode: "read-only", Title: "Review the parser", Text: "Review the parser\nReport what is missing.", Created: at}
	first, err := s.Propose(ctx, asked)
	if err != nil || first.ID == 0 {
		t.Fatalf("proposed %+v, %v", first, err)
	}
	second, err := s.Propose(ctx, Proposal{Parent: "parent", Provider: "claude", Mode: "acceptEdits", Title: "Fix it", Text: "Fix it", Writes: true, Created: at})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Propose(ctx, Proposal{Parent: "nobody", Provider: "codex", Text: "x", Created: at}); err == nil {
		t.Error("a proposal from a session that does not exist was stored")
	}
	waiting, err := s.Proposals(ctx)
	asked.ID = first.ID
	if err != nil || len(waiting) != 2 || waiting[0] != asked || !waiting[1].Writes {
		t.Fatalf("waiting = %+v, %v", waiting, err)
	}

	// Eight clicks on Approve at once: exactly one of them decides.
	var once sync.WaitGroup
	won := make(chan Proposal, 8)
	for range 8 {
		once.Add(1)
		go func() {
			defer once.Done()
			if p, err := s.Decide(ctx, first.ID, Approved, at.Add(time.Minute)); err == nil {
				won <- p
			} else if !errors.Is(err, ErrDecided) {
				t.Errorf("a late click: %v, want ErrDecided", err)
			}
		}()
	}
	once.Wait()
	close(won)
	if len(won) != 1 {
		t.Fatalf("%d clicks decided the proposal, want 1", len(won))
	}
	if p := <-won; p.Decision != Approved || p.Text != asked.Text {
		t.Errorf("decided %+v", p)
	}
	if _, err := s.Decide(ctx, first.ID, Declined, at); !errors.Is(err, ErrDecided) {
		t.Errorf("declining an approved proposal: %v, want ErrDecided", err)
	}
	if _, err := s.Decide(ctx, 999, Approved, at); !errors.Is(err, ErrNotFound) {
		t.Errorf("a proposal that does not exist: %v, want ErrNotFound", err)
	}
	// A worker that could not start puts its proposal back, to be decided again.
	if err := s.Reopen(ctx, first.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Decide(ctx, second.ID, Declined, at); err != nil {
		t.Fatal(err)
	}
	if err := s.Reopen(ctx, second.ID); err != nil {
		t.Fatal(err)
	}
	waiting, err = s.Proposals(ctx)
	if err != nil || len(waiting) != 1 || waiting[0].ID != first.ID {
		t.Errorf("waiting = %+v, %v; want only the reopened one: a declined proposal stays declined", waiting, err)
	}
}
