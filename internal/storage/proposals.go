package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// ErrDecided means a proposal was already approved or declined.
var ErrDecided = errors.New("storage: already decided")

// Decisions on a proposal. An empty decision means it still waits.
const (
	Approved = "approved"
	Declined = "declined"
)

// Proposal is a delegation a session asked for in a workspace that asks the
// person first. Nothing starts until it is approved.
type Proposal struct {
	ID int64
	// Parent is the session that asked.
	Parent   string
	Provider string
	Model    string
	Mode     string
	Title    string
	Text     string
	Criteria string
	Writes   bool
	Created  time.Time
	// Decision is empty while the proposal waits, then Approved or Declined.
	Decision string
}

// Propose stores a delegation that waits for the person's yes.
func (s *Store) Propose(ctx context.Context, p Proposal) (Proposal, error) {
	result, err := s.db.ExecContext(ctx,
		`INSERT INTO proposals (parent, provider, model, mode, title, text, criteria, writes, created_ms) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		p.Parent, p.Provider, p.Model, p.Mode, p.Title, p.Text, p.Criteria, p.Writes, p.Created.UnixMilli())
	if err != nil {
		return Proposal{}, fmt.Errorf("storage: propose: %w", err)
	}
	if p.ID, err = result.LastInsertId(); err != nil {
		return Proposal{}, fmt.Errorf("storage: propose: %w", err)
	}
	return p, nil
}

const proposalColumns = `id, parent, provider, model, mode, title, text, criteria, writes, decision, created_ms`

func scanProposal(row interface{ Scan(...any) error }) (Proposal, error) {
	var p Proposal
	var created int64
	if err := row.Scan(&p.ID, &p.Parent, &p.Provider, &p.Model, &p.Mode, &p.Title, &p.Text, &p.Criteria, &p.Writes, &p.Decision, &created); err != nil {
		return Proposal{}, err
	}
	p.Created = time.UnixMilli(created)
	return p, nil
}

// Proposals returns the proposals that still wait, oldest first.
func (s *Store) Proposals(ctx context.Context) ([]Proposal, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+proposalColumns+` FROM proposals WHERE decision = '' ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("storage: proposals: %w", err)
	}
	defer rows.Close()
	out := []Proposal{}
	for rows.Next() {
		p, err := scanProposal(rows)
		if err != nil {
			return nil, fmt.Errorf("storage: proposals: %w", err)
		}
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("storage: proposals: %w", err)
	}
	return out, nil
}

// Decide records the person's answer to a proposal that still waits and
// returns it. A proposal is decided once: a second answer gets ErrDecided,
// so two clicks can never start two workers.
func (s *Store) Decide(ctx context.Context, id int64, decision string, at time.Time) (Proposal, error) {
	p, err := scanProposal(s.db.QueryRowContext(ctx,
		`UPDATE proposals SET decision = ?, decided_ms = ? WHERE id = ? AND decision = '' RETURNING `+proposalColumns,
		decision, at.UnixMilli(), id))
	if errors.Is(err, sql.ErrNoRows) {
		var known int
		if s.db.QueryRowContext(ctx, `SELECT 1 FROM proposals WHERE id = ?`, id).Scan(&known) != nil {
			return Proposal{}, fmt.Errorf("storage: proposal %d: %w", id, ErrNotFound)
		}
		return Proposal{}, fmt.Errorf("storage: proposal %d: %w", id, ErrDecided)
	}
	if err != nil {
		return Proposal{}, fmt.Errorf("storage: decide: %w", err)
	}
	return p, nil
}

// Reopen puts an approved proposal back to waiting, after its worker could
// not be started. The person can then approve it again or decline it.
func (s *Store) Reopen(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, `UPDATE proposals SET decision = '', decided_ms = NULL WHERE id = ? AND decision = ?`, id, Approved)
	if err != nil {
		return fmt.Errorf("storage: reopen proposal: %w", err)
	}
	return nil
}
