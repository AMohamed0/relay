package desktop

import (
	"context"
	"testing"
	"time"

	"github.com/AMohamed0/relay/internal/events"
	"github.com/AMohamed0/relay/internal/storage"
)

func TestASessionSaysWhatItsTurnsUsed(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	b := newBench(t, ctx)
	now := time.Now()
	for _, n := range []storage.Session{
		{ID: "parser", Workspace: b.workspace.ID, Provider: "claude", Title: "Parser", Mode: "manual", Created: now.Add(-time.Hour)},
		{ID: "lexer", Workspace: b.workspace.ID, Provider: "codex", Title: "Lexer", Mode: "read-only", Created: now.Add(-time.Hour)},
	} {
		if err := b.backend.Store.CreateSession(ctx, n); err != nil {
			t.Fatal(err)
		}
	}
	turn := func(session, provider, id string, in, out int64, cost float64, at time.Time) {
		t.Helper()
		e := events.Event{Kind: events.TurnEnded, Provider: provider, Session: "conv-" + session, Turn: id, Digest: id, InputTokens: in, OutputTokens: out, CostUSD: cost}
		if _, err := b.backend.Store.Record(ctx, session, e, at); err != nil {
			t.Fatal(err)
		}
	}
	turn("parser", "claude", "t1", 40_000, 1_200, 0.31, now.Add(-30*time.Minute))
	turn("parser", "claude", "t2", 52_000, 800, 0.12, now.Add(-10*time.Minute))
	turn("lexer", "codex", "t3", 120_000, 3_000, 0, now.Add(-20*time.Minute))
	turn("lexer", "codex", "t0", 9_000, 100, 0, now.Add(-9*24*time.Hour))

	one, err := b.sessions.current(ctx, "parser")
	if err != nil {
		t.Fatal(err)
	}
	if got := one.Spent; got.InputTokens != 92_000 || got.OutputTokens != 2_000 || got.Turns != 2 || got.CostUSD < 0.429 || got.CostUSD > 0.431 {
		t.Errorf("the parser session spent %+v; want 92000 in, 2000 out, $0.43 over 2 turns", got)
	}
	week, err := (&Usage{Backend: b.backend}).Spending(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(week) != 2 || week[0].Title != "Parser" || week[1].Title != "Lexer" || week[1].Spent.InputTokens != 120_000 || week[1].Provider != "codex" {
		t.Errorf("the week's spending is %+v; want Parser, which cost most, then Lexer's turn from this week only", week)
	}
}

func TestSpendingIsWordedForTheWindow(t *testing.T) {
	for _, c := range []struct {
		spent        storage.Spent
		tokens, cost string
	}{
		{storage.Spent{InputTokens: 92_000, OutputTokens: 2_000, CostUSD: 0.4299}, "92K in · 2K out", "$0.43"},
		{storage.Spent{InputTokens: 1_250_000, OutputTokens: 950}, "1.2M in · 950 out", ""},
		{storage.Spent{InputTokens: 5_298, OutputTokens: 3, CostUSD: 0.0009}, "5.2K in · 3 out", "under $0.01"},
		{storage.Spent{}, "", ""},
	} {
		if got := spending(c.spent); got.Tokens != c.tokens || got.Cost != c.cost {
			t.Errorf("%+v is worded %q and %q, want %q and %q", c.spent, got.Tokens, got.Cost, c.tokens, c.cost)
		}
	}
}

func TestSessionPriceIncludesHistoricalTokensOnce(t *testing.T) {
	ctx := context.Background()
	store, err := storage.Open(ctx, t.TempDir()+"/prices.db")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	now := time.Now()
	for _, e := range []events.Event{
		{Kind: events.TurnEnded, Provider: "codex", Session: "thread", Turn: "one", Digest: "one", InputTokens: 500000},
		{Kind: events.TurnEnded, Provider: "codex", Session: "thread", Turn: "two", Digest: "two", InputTokens: 1000, CostUSD: .008, Before: events.Tally{InputTokens: 1000000}},
	} {
		if _, err = store.Record(ctx, "session", e, now); err != nil {
			t.Fatal(err)
		}
	}
	s, err := store.SessionSpent(ctx, "session")
	if err != nil {
		t.Fatal(err)
	}
	if got := sessionSpending(s, "codex", "gpt-6.3-astra"); got.Cost != "≈$0.41–$8.01" {
		t.Errorf("session: %+v", got)
	}
	if got := sessionSpending(s, "codex", "unknown"); got.Cost != "" {
		t.Errorf("unknown rate shows a partial total: %+v", got)
	}
	week, err := store.SpentSince(ctx, now.Add(-time.Hour))
	if err != nil || len(week) != 1 {
		t.Fatalf("week %v: %v", week, err)
	}
	if got := sessionSpending(week[0], "codex", "gpt-6.3-astra"); got.Cost != "≈$0.21–$4.01" {
		t.Errorf("week: %+v", got)
	}
}
