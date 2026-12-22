package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// SessionConversations names the provider conversations a session has had,
// the first first: one, unless it was forked or started anew.
func (s *Store) SessionConversations(ctx context.Context, session string) ([]string, error) {
	return s.strings(ctx, "session conversations",
		`SELECT session FROM events WHERE relay_session = ? AND session <> '' GROUP BY session ORDER BY MIN(id)`, session)
}

// TurnResults are the closing messages a session's turns ended with, the
// only words of a conversation Relay keeps.
func (s *Store) TurnResults(ctx context.Context, session string) ([]string, error) {
	return s.strings(ctx, "turn results",
		`SELECT result FROM events WHERE relay_session = ? AND result <> '' ORDER BY id`, session)
}

// strings runs a query of one text column.
func (s *Store) strings(ctx context.Context, what, query string, args ...any) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("storage: %s: %w", what, err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var one string
		if err := rows.Scan(&one); err != nil {
			return nil, fmt.Errorf("storage: %s: %w", what, err)
		}
		out = append(out, one)
	}
	return out, rows.Err()
}

// LastResult is the closing message of a session's latest turn that had one,
// and when it arrived. It is empty when no turn has had one.
func (s *Store) LastResult(ctx context.Context, session string) (string, time.Time, error) {
	var result string
	var at int64
	err := s.db.QueryRowContext(ctx,
		`SELECT result, received_ms FROM events WHERE relay_session = ? AND result <> '' ORDER BY id DESC LIMIT 1`, session).Scan(&result, &at)
	if errors.Is(err, sql.ErrNoRows) {
		return "", time.Time{}, nil
	}
	if err != nil {
		return "", time.Time{}, fmt.Errorf("storage: last result: %w", err)
	}
	return result, time.UnixMilli(at), nil
}
