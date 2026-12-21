package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// Comparison is one task given to two sessions on two models, each in a
// folder of its own made from the same commit of main, and the session that
// reviews what both did.
type Comparison struct {
	ID        string
	Workspace string
	// First and Second are the two sessions, in the order the person picked
	// their models. A review calls them A and B.
	First  string
	Second string
	// Task is the first message both sessions were given.
	Task string
	// Reviewer is the session reviewing both, once one is started.
	// ReviewNote says why none could be, when none could.
	Reviewer   string
	ReviewNote string
	// Claimed is when a review was claimed, so only one is ever started.
	Claimed time.Time
	// Kept is the session the person kept. Settled is when they did.
	Kept    string
	Created time.Time
	Settled time.Time
}

const comparisonColumns = `id, workspace, first_session, second_session, task, reviewer, review_note,
	review_claimed_ms, kept, created_ms, settled_ms`

func scanComparison(row interface{ Scan(...any) error }) (Comparison, error) {
	var c Comparison
	var claimed, settled sql.NullInt64
	var created int64
	if err := row.Scan(&c.ID, &c.Workspace, &c.First, &c.Second, &c.Task, &c.Reviewer, &c.ReviewNote,
		&claimed, &c.Kept, &created, &settled); err != nil {
		return Comparison{}, err
	}
	c.Created = time.UnixMilli(created)
	if claimed.Valid {
		c.Claimed = time.UnixMilli(claimed.Int64)
	}
	if settled.Valid {
		c.Settled = time.UnixMilli(settled.Int64)
	}
	return c, nil
}

// CreateComparison records two sessions as compared.
func (s *Store) CreateComparison(ctx context.Context, c Comparison) error {
	if c.First == c.Second {
		return errors.New("storage: a comparison needs two sessions")
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO comparisons (id, workspace, first_session, second_session, task, created_ms)
		VALUES (?, ?, ?, ?, ?, ?)`, c.ID, c.Workspace, c.First, c.Second, c.Task, c.Created.UnixMilli())
	if err != nil {
		return fmt.Errorf("storage: create comparison: %w", err)
	}
	return nil
}

// Comparison returns one comparison.
func (s *Store) Comparison(ctx context.Context, id string) (Comparison, error) {
	c, err := scanComparison(s.db.QueryRowContext(ctx, `SELECT `+comparisonColumns+` FROM comparisons WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Comparison{}, fmt.Errorf("storage: comparison %s: %w", id, ErrNotFound)
	}
	if err != nil {
		return Comparison{}, fmt.Errorf("storage: comparison: %w", err)
	}
	return c, nil
}

// OpenComparisons returns every comparison the person has not settled yet,
// the newest first.
func (s *Store) OpenComparisons(ctx context.Context) ([]Comparison, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+comparisonColumns+` FROM comparisons WHERE settled_ms IS NULL ORDER BY created_ms DESC, id`)
	if err != nil {
		return nil, fmt.Errorf("storage: open comparisons: %w", err)
	}
	defer rows.Close()
	var out []Comparison
	for rows.Next() {
		c, err := scanComparison(rows)
		if err != nil {
			return nil, fmt.Errorf("storage: open comparisons: %w", err)
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// ClaimComparisonReview reports whether the caller is the one to start a
// comparison's review. Only the first claim of an open comparison wins.
func (s *Store) ClaimComparisonReview(ctx context.Context, id string, at time.Time) (bool, error) {
	result, err := s.db.ExecContext(ctx, `UPDATE comparisons SET review_claimed_ms = ?
		WHERE id = ? AND review_claimed_ms IS NULL AND settled_ms IS NULL`, at.UnixMilli(), id)
	if err != nil {
		return false, fmt.Errorf("storage: claim comparison review: %w", err)
	}
	claimed, err := result.RowsAffected()
	return claimed == 1, err
}

// SetComparisonReview records the session reviewing a comparison, or why
// none could be started.
func (s *Store) SetComparisonReview(ctx context.Context, id, reviewer, note string) error {
	if _, err := s.db.ExecContext(ctx, `UPDATE comparisons SET reviewer = ?, review_note = ? WHERE id = ?`, reviewer, note, id); err != nil {
		return fmt.Errorf("storage: comparison review: %w", err)
	}
	return nil
}

// SettleComparison records the session the person kept. A comparison is
// settled once.
func (s *Store) SettleComparison(ctx context.Context, id, kept string, at time.Time) (bool, error) {
	result, err := s.db.ExecContext(ctx, `UPDATE comparisons SET kept = ?, settled_ms = ?
		WHERE id = ? AND settled_ms IS NULL AND ? IN (first_session, second_session)`, kept, at.UnixMilli(), id, kept)
	if err != nil {
		return false, fmt.Errorf("storage: settle comparison: %w", err)
	}
	settled, err := result.RowsAffected()
	return settled == 1, err
}
