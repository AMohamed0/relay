package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/AMohamed0/relay/internal/usage"
)

// RecordUsage stores what a provider just reported about its limits. Each
// limit keeps its own latest reading, so a report that carries only some of a
// provider's limits leaves the others, and the times they were read, alone.
//
// A reading older than the one already stored is dropped: a report that
// arrives late cannot undo a newer one. The history gains a row only when a
// limit's amount or reset time changes, which keeps it small however often a
// provider repeats itself.
func (s *Store) RecordUsage(ctx context.Context, readings []usage.Reading, now time.Time) error {
	named := map[[4]string]bool{}
	for _, r := range readings {
		if err := r.Check(now); err != nil {
			return fmt.Errorf("storage: record usage: %w", err)
		}
		id := [4]string{r.Provider, r.Account, r.Group, r.Key}
		if named[id] {
			return fmt.Errorf("storage: record usage: %s names the limit %q twice", r.Provider, r.Key)
		}
		named[id] = true
	}
	if len(readings) == 0 {
		return nil
	}
	// Every session's reporter writes here. BEGIN IMMEDIATE takes the write
	// lock before the stored reading is looked at, so two of them cannot both
	// decide from the same old row.
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return fmt.Errorf("storage: record usage: %w", err)
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		return fmt.Errorf("storage: record usage: %w", err)
	}
	for _, r := range readings {
		if err = recordReading(ctx, conn, r); err != nil {
			break
		}
	}
	if err != nil {
		// The connection goes back to the pool, so the transaction must end
		// even when the caller has stopped waiting.
		_, rollbackErr := conn.ExecContext(context.WithoutCancel(ctx), "ROLLBACK")
		return fmt.Errorf("storage: record usage: %w", errors.Join(err, rollbackErr))
	}
	if _, err := conn.ExecContext(ctx, "COMMIT"); err != nil {
		return fmt.Errorf("storage: record usage: %w", err)
	}
	return nil
}

func recordReading(ctx context.Context, conn *sql.Conn, r usage.Reading) error {
	reset := sql.NullInt64{Int64: r.Reset.UnixMilli(), Valid: !r.Reset.IsZero()}
	var amount float64
	var verified bool
	var lastReset sql.NullInt64
	var lastRead int64
	err := conn.QueryRowContext(ctx,
		`SELECT amount, verified, reset_ms, read_ms FROM usage_readings
		 WHERE provider = ? AND account = ? AND model_group = ? AND key = ?`,
		r.Provider, r.Account, r.Group, r.Key).Scan(&amount, &verified, &lastReset, &lastRead)
	known := err == nil
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if known && lastRead >= r.Read.UnixMilli() {
		return nil
	}
	// A provider can leave the reset time out for a window it gave one for a
	// moment ago. The time holds while it is ahead, unless more is left than
	// before, which means that another window has begun.
	if known && !reset.Valid && lastReset.Valid && lastReset.Int64 > r.Read.UnixMilli() && verified == r.Verified && r.Left <= amount {
		reset = lastReset
	}
	if _, err := conn.ExecContext(ctx,
		`INSERT INTO usage_readings (provider, account, model_group, key, label, amount, verified, reset_ms, read_ms)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT (provider, account, model_group, key) DO UPDATE SET label = excluded.label, amount = excluded.amount, verified = excluded.verified,
		 	reset_ms = excluded.reset_ms, read_ms = excluded.read_ms`,
		r.Provider, r.Account, r.Group, r.Key, r.Label, r.Left, r.Verified, reset, r.Read.UnixMilli()); err != nil {
		return err
	}
	if known && amount == r.Left && verified == r.Verified && lastReset == reset {
		return nil
	}
	_, err = conn.ExecContext(ctx,
		`INSERT INTO usage_history (provider, account, model_group, key, amount, verified, reset_ms, read_ms)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		r.Provider, r.Account, r.Group, r.Key, r.Left, r.Verified, reset, r.Read.UnixMilli())
	return err
}

// Usage returns the latest reading of every limit Relay has been told about,
// for every provider and account. What each one means now is for the rules in
// internal/usage to say: an old reading is kept, and read as stale.
func (s *Store) Usage(ctx context.Context) ([]usage.Reading, error) {
	return s.readings(ctx,
		`SELECT provider, account, model_group, key, label, amount, verified, reset_ms, read_ms
		 FROM usage_readings ORDER BY provider, account, model_group, key`)
}

// UsageHistory returns how one provider's limits have moved since the given
// time, oldest first. Each entry is the first reading that showed a new
// amount or a new reset time.
func (s *Store) UsageHistory(ctx context.Context, provider string, since time.Time) ([]usage.Reading, error) {
	return s.readings(ctx,
		`SELECT h.provider, h.account, h.model_group, h.key, r.label, h.amount, h.verified, h.reset_ms, h.read_ms
		 FROM usage_history h JOIN usage_readings r USING (provider, account, model_group, key)
		 WHERE h.provider = ? AND h.read_ms >= ? ORDER BY h.read_ms, h.id`, provider, since.UnixMilli())
}

func (s *Store) readings(ctx context.Context, query string, args ...any) ([]usage.Reading, error) {
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("storage: usage: %w", err)
	}
	defer rows.Close()
	out := []usage.Reading{}
	for rows.Next() {
		var r usage.Reading
		var reset sql.NullInt64
		var read int64
		if err := rows.Scan(&r.Provider, &r.Account, &r.Group, &r.Key, &r.Label, &r.Left, &r.Verified, &reset, &read); err != nil {
			return nil, fmt.Errorf("storage: usage: %w", err)
		}
		if reset.Valid {
			r.Reset = time.UnixMilli(reset.Int64)
		}
		r.Read = time.UnixMilli(read)
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("storage: usage: %w", err)
	}
	return out, nil
}
