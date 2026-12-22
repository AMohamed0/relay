package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// What can be wrong with carrying out a handoff.
var (
	// ErrApproved means the handoff was already carried out. It is never
	// carried out twice.
	ErrApproved = errors.New("storage: the handoff was already approved")
	// ErrOutdated means the work is not as the preview saw it: it has
	// another holder or a newer checkpoint.
	ErrOutdated = errors.New("storage: the work is no longer as the preview saw it")
)

// Handoff is a move of a piece of work from the session that holds it to
// another. It is stored first as a preview, with the exact text the receiver
// will be given and what that text was computed from, and carried out only
// when it is approved.
type Handoff struct {
	ID   string
	Work string
	// Sender is the session that held the work when the preview was made.
	Sender string
	// Receiver is the session the work goes to. For a return it is a session
	// that held the work before. Otherwise it is a new session, which is
	// stored only once the handoff is approved.
	Receiver string
	Return   bool
	// Attempt is the task attempt the receiver works under: a new one for a
	// new session, its own for a return. It is empty for work that is not a
	// delegated task.
	Attempt string
	// Provider, Model, Mode, Effort and Title are the receiver's, as a session.
	Provider string
	Model    string
	Mode     string
	Effort   string
	Title    string
	// Text is the receiver's first message, exactly as it will be typed.
	Text string
	// Branch, Revision and Fingerprint are the Git state the text was
	// computed from, and Checkpoint the latest checkpoint at that time.
	Branch      string
	Revision    string
	Fingerprint string
	Checkpoint  int
	Created     time.Time
	// Approved is when the handoff was carried out. Zero means it is still
	// only a preview.
	Approved time.Time
}

const handoffColumns = `id, work, sender, receiver, back, attempt, provider, model, mode, effort, title, text,
	branch, revision, fingerprint, checkpoint, created_ms, approved_ms`

func scanHandoff(row interface{ Scan(...any) error }) (Handoff, error) {
	var h Handoff
	var created int64
	var approved sql.NullInt64
	if err := row.Scan(&h.ID, &h.Work, &h.Sender, &h.Receiver, &h.Return, &h.Attempt, &h.Provider, &h.Model, &h.Mode, &h.Effort, &h.Title, &h.Text,
		&h.Branch, &h.Revision, &h.Fingerprint, &h.Checkpoint, &created, &approved); err != nil {
		return Handoff{}, err
	}
	h.Created = time.UnixMilli(created)
	if approved.Valid {
		h.Approved = time.UnixMilli(approved.Int64)
	}
	return h, nil
}

// CreateHandoff stores a preview. It moves nothing.
func (s *Store) CreateHandoff(ctx context.Context, h Handoff) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO handoffs (id, work, sender, receiver, back, attempt, provider, model, mode, effort, title, text,
		                       branch, revision, fingerprint, checkpoint, created_ms)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		h.ID, h.Work, h.Sender, h.Receiver, h.Return, h.Attempt, h.Provider, h.Model, h.Mode, h.Effort, h.Title, h.Text,
		h.Branch, h.Revision, h.Fingerprint, h.Checkpoint, h.Created.UnixMilli())
	if err != nil {
		return fmt.Errorf("storage: create handoff: %w", err)
	}
	return nil
}

// Handoff returns one handoff by ID, approved or not.
func (s *Store) Handoff(ctx context.Context, id string) (Handoff, error) {
	h, err := scanHandoff(s.db.QueryRowContext(ctx, `SELECT `+handoffColumns+` FROM handoffs WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Handoff{}, fmt.Errorf("storage: handoff %s: %w", id, ErrNotFound)
	}
	if err != nil {
		return Handoff{}, fmt.Errorf("storage: handoff: %w", err)
	}
	return h, nil
}

// Transfer carries out a stored handoff, all or nothing: the receiver
// becomes the work's holder with the handoff's text as its first message,
// and has the latest checkpoint to acknowledge unless it has seen it. A
// first message still waiting for the sender is dropped. For a
// delegated task the receiver's attempt becomes the task's current one,
// which ends the sender's right to report, and the task's worktree gets the
// receiver as its one writer. For a session's own work, what it delegated and
// the checks before its push go along, so that reports and outcomes reach the
// session that holds the work.
//
// Ownership is checked again here, under the write lock: when the sender no
// longer holds the work, or the work has a newer checkpoint than the preview
// saw, nothing changes and the answer is ErrOutdated. A handoff that was
// already carried out is refused with ErrApproved, and one of a completed
// task with ErrClosed.
func (s *Store) Transfer(ctx context.Context, id string, at time.Time) (Handoff, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Handoff{}, fmt.Errorf("storage: transfer: %w", err)
	}
	defer tx.Rollback()
	// The update comes first so this transaction holds the write lock before it reads.
	h, err := scanHandoff(tx.QueryRowContext(ctx,
		`UPDATE handoffs SET approved_ms = approved_ms WHERE id = ? RETURNING `+handoffColumns, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Handoff{}, fmt.Errorf("storage: handoff %s: %w", id, ErrNotFound)
	}
	if err != nil {
		return Handoff{}, fmt.Errorf("storage: transfer: %w", err)
	}
	if !h.Approved.IsZero() {
		return Handoff{}, fmt.Errorf("storage: handoff %s: %w", id, ErrApproved)
	}
	w, err := work(ctx, tx, h.Sender)
	if err != nil {
		return Handoff{}, err
	}
	if w.ID != h.Work || w.Holder != h.Sender || w.Checkpoint != h.Checkpoint {
		return Handoff{}, fmt.Errorf("storage: handoff %s: %w", id, ErrOutdated)
	}
	seen := 0
	if h.Return {
		// A return goes only to a session that is on this very work.
		back, err := work(ctx, tx, h.Receiver)
		if err != nil {
			return Handoff{}, err
		}
		if back.ID != w.ID {
			return Handoff{}, fmt.Errorf("storage: handoff %s: %w", id, ErrOutdated)
		}
		seen = back.Seen
	}
	if w.Task != "" {
		var state TaskState
		if err := tx.QueryRowContext(ctx, `SELECT state FROM tasks WHERE id = ?`, w.Task).Scan(&state); err != nil {
			return Handoff{}, fmt.Errorf("storage: transfer: %w", err)
		}
		if state == TaskCompleted {
			return Handoff{}, fmt.Errorf("storage: task %s: %w", w.Task, ErrClosed)
		}
	}

	type change struct {
		statement string
		args      []any
	}
	// A first message the sender never received must not reach it now: it
	// would set a session to work that no longer holds the work.
	changes := []change{{`UPDATE sessions SET prompt = '' WHERE id = ?`, []any{h.Sender}}}
	if h.Return {
		changes = append(changes, change{`UPDATE sessions SET prompt = ? WHERE id = ?`, []any{h.Text, h.Receiver}})
	} else if err := insertSession(ctx, tx, Session{
		ID: h.Receiver, Workspace: w.Workspace, Provider: h.Provider, Title: h.Title, Model: h.Model, Mode: h.Mode,
		Effort: h.Effort, Prompt: h.Text, Created: at,
	}); err != nil {
		return Handoff{}, err
	}
	switch {
	case w.Task == "":
		changes = append(changes, change{
			`INSERT INTO holders (work, session) VALUES (?, ?) ON CONFLICT (work) DO UPDATE SET session = excluded.session`,
			[]any{w.ID, h.Receiver}},
			// A session's own folder goes with its work, so the receiver
			// carries on where the sender left the files.
			change{`UPDATE worktrees SET writer = ? WHERE writer = ?`, []any{h.Receiver, h.Sender}},
			change{`UPDATE tasks SET parent = ? WHERE parent = ?`, []any{h.Receiver, h.Sender}},
			change{`UPDATE proposals SET parent = ? WHERE parent = ? AND decision = ''`, []any{h.Receiver, h.Sender}},
			change{`UPDATE OR REPLACE autopilot_gates SET session = ? WHERE session = ?`, []any{h.Receiver, h.Sender}},
			change{`UPDATE autopilot_work SET gate_session = ? WHERE gate_session = ?`, []any{h.Receiver, h.Sender}},
			// The receiver was given the work, not the goal command, so it is
			// done when its turn is.
			change{`UPDATE OR REPLACE goal_checks SET session = ?, by_turn = 1 WHERE session = ?`, []any{h.Receiver, h.Sender}})
	case h.Return:
		// The receiver's own attempt is current again. Its program is not
		// known to run yet, as with any attempt that was just given a task.
		changes = append(changes, change{`UPDATE attempts SET state = ? WHERE id = ?`, []any{string(AttemptLaunching), h.Attempt}})
	default:
		changes = append(changes, change{
			`INSERT INTO attempts (id, task, session, state, created_ms) VALUES (?, ?, ?, ?, ?)`,
			[]any{h.Attempt, w.Task, h.Receiver, string(AttemptLaunching), at.UnixMilli()}})
	}
	if w.Task != "" {
		changes = append(changes,
			change{`UPDATE tasks SET attempt = ?, provider = ?, state = ? WHERE id = ?`, []any{h.Attempt, h.Provider, string(TaskQueued), w.Task}},
			change{`UPDATE worktrees SET writer = ? WHERE path = (SELECT worktree FROM tasks WHERE id = ?)`, []any{h.Receiver, w.Task}})
	}
	pending := 0
	if h.Checkpoint > seen {
		pending = h.Checkpoint
	}
	changes = append(changes,
		change{
			`INSERT INTO assignments (session, work, seen, pending) VALUES (?, ?, 0, ?)
			 ON CONFLICT (session) DO UPDATE SET pending = excluded.pending`,
			[]any{h.Receiver, w.ID, pending}},
		change{`UPDATE handoffs SET approved_ms = ? WHERE id = ?`, []any{at.UnixMilli(), id}})
	for _, c := range changes {
		if _, err := tx.ExecContext(ctx, c.statement, c.args...); err != nil {
			return Handoff{}, fmt.Errorf("storage: transfer: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return Handoff{}, fmt.Errorf("storage: transfer: %w", err)
	}
	h.Approved = time.UnixMilli(at.UnixMilli())
	return h, nil
}
