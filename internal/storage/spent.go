package storage

import (
	"context"
	"fmt"
	"time"
)

// Spent is what a session's turns used, as its provider counted them.
type Spent struct {
	Session                   string
	InputTokens, OutputTokens int64
	// CostUSD is at API prices, for the turns whose provider said.
	CostUSD float64
	// Turns counts the turns that said what they used.
	Turns int
}

// spentRows are the events that say what a turn used.
const spentRows = `(input_tokens > 0 OR output_tokens > 0 OR cost_usd > 0)`

// SessionSpent is what one session's turns used.
func (s *Store) SessionSpent(ctx context.Context, session string) (Spent, error) {
	out := Spent{Session: session}
	err := s.db.QueryRowContext(ctx,
		`SELECT COALESCE(SUM(input_tokens), 0), COALESCE(SUM(output_tokens), 0), COALESCE(SUM(cost_usd), 0), COUNT(*)
		 FROM events WHERE relay_session = ? AND `+spentRows, session).
		Scan(&out.InputTokens, &out.OutputTokens, &out.CostUSD, &out.Turns)
	if err != nil {
		return Spent{}, fmt.Errorf("storage: session spent: %w", err)
	}
	return out, nil
}

// SpentSince is what each session's turns used since a time, the sessions
// that cost most first, then those that used most tokens. A session whose
// turns said nothing is left out.
func (s *Store) SpentSince(ctx context.Context, since time.Time) ([]Spent, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT relay_session, SUM(input_tokens), SUM(output_tokens), SUM(cost_usd), COUNT(*)
		 FROM events WHERE received_ms >= ? AND `+spentRows+`
		 GROUP BY relay_session
		 ORDER BY SUM(cost_usd) DESC, SUM(input_tokens) + SUM(output_tokens) DESC, relay_session`, since.UnixMilli())
	if err != nil {
		return nil, fmt.Errorf("storage: spent: %w", err)
	}
	defer rows.Close()
	out := []Spent{}
	for rows.Next() {
		var one Spent
		if err := rows.Scan(&one.Session, &one.InputTokens, &one.OutputTokens, &one.CostUSD, &one.Turns); err != nil {
			return nil, fmt.Errorf("storage: spent: %w", err)
		}
		out = append(out, one)
	}
	return out, rows.Err()
}
