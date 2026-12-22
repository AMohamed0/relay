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
	// CostUSD is at API prices, for turns with a reported or estimated price.
	CostUSD float64
	// Earlier versions saved token counts without cache or price data.
	UnpricedInput, UnpricedOutput int64
	// Turns counts the recorded turns that said what they used.
	Turns int
}

// spentRows are the events that say what a turn used.
const spentRows = `(input_tokens > 0 OR output_tokens > 0 OR cost_usd > 0)`

// SessionSpent is what one session used in all: the turns recorded here, and
// whatever its provider counted for the conversation that no recorded turn
// accounts for. Such turns were made in a terminal, or before Relay kept
// count.
func (s *Store) SessionSpent(ctx context.Context, session string) (Spent, error) {
	out := Spent{Session: session}
	err := s.db.QueryRowContext(ctx,
		`WITH turns AS (
			SELECT session, input_tokens, output_tokens, cost_usd,
				input_before - SUM(input_tokens) OVER earlier + input_tokens AS input_missed,
				output_before - SUM(output_tokens) OVER earlier + output_tokens AS output_missed,
				cost_before - SUM(cost_usd) OVER earlier + cost_usd AS cost_missed
			FROM events WHERE relay_session = ? AND `+spentRows+`
			WINDOW earlier AS (PARTITION BY session ORDER BY id)
		), conversations AS (
			SELECT SUM(input_tokens) + MAX(0, MAX(input_missed)) AS input,
				SUM(output_tokens) + MAX(0, MAX(output_missed)) AS output,
				SUM(cost_usd) + MAX(0, MAX(cost_missed)) AS cost,
				SUM(CASE WHEN cost_usd = 0 THEN input_tokens ELSE 0 END) + MAX(0, MAX(input_missed)) AS unpriced_in,
				SUM(CASE WHEN cost_usd = 0 THEN output_tokens ELSE 0 END) + MAX(0, MAX(output_missed)) AS unpriced_out,
				COUNT(*) AS turns
			FROM turns GROUP BY session
		)
		SELECT COALESCE(SUM(input), 0), COALESCE(SUM(output), 0), COALESCE(SUM(cost), 0), COALESCE(SUM(turns), 0), COALESCE(SUM(unpriced_in), 0), COALESCE(SUM(unpriced_out), 0)
		FROM conversations`, session).
		Scan(&out.InputTokens, &out.OutputTokens, &out.CostUSD, &out.Turns, &out.UnpricedInput, &out.UnpricedOutput)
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
		`SELECT relay_session, SUM(input_tokens), SUM(output_tokens), SUM(cost_usd), COUNT(*),
		 SUM(CASE WHEN cost_usd = 0 THEN input_tokens ELSE 0 END),
		 SUM(CASE WHEN cost_usd = 0 THEN output_tokens ELSE 0 END)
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
		if err := rows.Scan(&one.Session, &one.InputTokens, &one.OutputTokens, &one.CostUSD, &one.Turns, &one.UnpricedInput, &one.UnpricedOutput); err != nil {
			return nil, fmt.Errorf("storage: spent: %w", err)
		}
		out = append(out, one)
	}
	return out, rows.Err()
}
