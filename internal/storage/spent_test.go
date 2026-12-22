package storage

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/AMohamed0/relay/internal/events"
)

func TestWhatEachTurnUsedAddsUpBySession(t *testing.T) {
	ctx := context.Background()
	s, err := Open(ctx, filepath.Join(t.TempDir(), "relay.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	week := time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC)
	record := func(session, turn string, in, out int64, cost float64, at time.Time) {
		t.Helper()
		e := events.Event{Kind: events.TurnEnded, Provider: "claude", Session: "conv-" + session, Turn: turn, Digest: turn, InputTokens: in, OutputTokens: out, CostUSD: cost}
		if _, err := s.Record(ctx, session, e, at); err != nil {
			t.Fatal(err)
		}
	}
	record("parser", "t1", 5_000, 300, 0.12, week.Add(time.Hour))
	record("parser", "t2", 7_000, 500, 0.30, week.Add(2*time.Hour))
	// The same report twice is one turn.
	record("parser", "t2", 7_000, 500, 0.30, week.Add(2*time.Hour))
	record("lexer", "t3", 90_000, 2_000, 0, week.Add(3*time.Hour))
	record("old", "t4", 1_000, 10, 0.01, week.Add(-48*time.Hour))
	if _, err := s.Record(ctx, "parser", events.Event{Kind: events.SessionStarted, Provider: "claude", Session: "conv-parser", Digest: "start"}, week); err != nil {
		t.Fatal(err)
	}

	got, err := s.SessionSpent(ctx, "parser")
	if err != nil || got.InputTokens != 12_000 || got.OutputTokens != 800 || got.Turns != 2 || got.CostUSD < 0.419 || got.CostUSD > 0.421 {
		t.Errorf("the parser session spent %+v, %v; want 12000 in, 800 out, $0.42 over 2 turns", got, err)
	}
	since, err := s.SpentSince(ctx, week)
	if err != nil {
		t.Fatal(err)
	}
	if len(since) != 2 || since[0].Session != "parser" || since[1].Session != "lexer" || since[1].InputTokens != 90_000 {
		t.Errorf("this week's spending is %+v; want parser, which cost most, then lexer, and nothing from before", since)
	}
	if none, err := s.SessionSpent(ctx, "quiet"); err != nil || none.Turns != 0 || none.InputTokens != 0 {
		t.Errorf("a session that said nothing spent %+v, %v; want nothing", none, err)
	}
}

// A session's total takes in what its provider counted before Relay did, once.
func TestASessionsTotalIncludesTurnsRelayNeverSaw(t *testing.T) {
	ctx := context.Background()
	s, err := Open(ctx, t.TempDir()+"/relay.db")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	at := time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)
	turn := func(conversation, id string, cost, before float64) {
		t.Helper()
		e := events.Event{Kind: events.TurnEnded, Provider: "claude", Session: conversation, Turn: id, Digest: id, InputTokens: int64(cost * 1000), OutputTokens: 1, CostUSD: cost,
			Before: events.Tally{InputTokens: int64(before * 1000), CostUSD: before}}
		if _, err := s.Record(ctx, "parser", e, at); err != nil {
			t.Fatal(err)
		}
	}
	turn("one", "t1", 2, 50) // $50 was used in a terminal.
	turn("one", "t2", 3, 52)
	turn("one", "t3", 1, 60) // Another $5 was, between these turns.
	turn("two", "t4", 4, 0)  // A new conversation in the same session.
	got, err := s.SessionSpent(ctx, "parser")
	if err != nil || got.CostUSD != 65 || got.InputTokens != 65_000 || got.OutputTokens != 4 || got.Turns != 4 {
		t.Errorf("the session spent %+v, %v; want $65 and 65000 in over 4 turns", got, err)
	}
	week, err := s.SpentSince(ctx, at.Add(-time.Hour))
	if err != nil || len(week) != 1 || week[0].CostUSD != 10 {
		t.Errorf("the week spent %+v, %v; want only the recorded turns' $10", week, err)
	}
}
