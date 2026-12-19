package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/AMohamed0/relay/internal/repo"
)

// What can be wrong with a checkpoint or with moving work from one session
// to another. Each is something the caller can tell the person or the
// session as it is.
var (
	// ErrNotHolder means another session holds the work now, so this one can
	// no longer save a checkpoint of it, acknowledge one or hand it on.
	ErrNotHolder = errors.New("storage: the work has moved on to another session")
	// ErrUnacknowledged means the session was handed the work with a
	// checkpoint to acknowledge, and has not done so yet.
	ErrUnacknowledged = errors.New("storage: the checkpoint that came with the work has not been acknowledged")
	// ErrNotPending means the checkpoint is not the one the session was
	// asked to acknowledge.
	ErrNotPending = errors.New("storage: that checkpoint is not awaiting acknowledgement")
)

// Work is a piece of work as one session stands to it: a delegated task, or
// what a session the person started is doing. Work outlives the session that
// began it. A handoff moves it to another session, and its checkpoints count
// on across every session that held it.
type Work struct {
	// ID names the work: the task's ID or, for work a session began on its
	// own, that session's ID.
	ID string
	// Task is the delegated task the work is. It is empty for work a session
	// began on its own.
	Task      string
	Workspace string
	// Holder is the session that holds the work now: a task's current
	// attempt, or the session the work was last handed to. Only the holder
	// may save a checkpoint, acknowledge one or hand the work on.
	Holder string
	// Checkpoint is the number of the latest checkpoint, or zero before the first.
	Checkpoint int
	// Seen is the latest checkpoint the session has seen: one it saved, one
	// Relay assembled from its own work, or one it acknowledged.
	Seen int
	// Pending is the checkpoint the session was handed with the work and has
	// yet to acknowledge, or zero.
	Pending int
}

// Checkpoint is a saved milestone of a piece of work.
type Checkpoint struct {
	Work string
	// Number counts the work's checkpoints from one, across every session
	// that held it.
	Number int
	// Session is the session whose work the checkpoint records, and Provider
	// that session's provider.
	Session  string
	Provider string
	// Assembled means Relay put the checkpoint together from Git and the
	// last saved progress, because the session could not be asked. Its
	// decisions, tests and next action are then older than its files.
	Assembled bool
	Objective string
	Branch    string
	// Baseline is the commit the folder had checked out, which the changed
	// files are compared with.
	Baseline string
	Files    []repo.File
	// Decisions, Tests and Next are in the session's own words: what it
	// decided, the tests it ran with their outcome, and what comes next.
	Decisions string
	Tests     string
	Next      string
	// Conversation is the provider's conversation identifier at the time of
	// the checkpoint, so recovery can resume it without calling a model.
	Conversation string
	// PendingAction records an unfinished or awaiting action known from local
	// metadata. UncertainSideEffects marks when an external action such as a
	// push or deployment may already have run before a crash.
	PendingAction        string
	UncertainSideEffects bool
	Created              time.Time
}

// rower is a database or a transaction, for reads that run in either.
type rower interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

// Work returns the work a session is on and how the session stands to it.
func (s *Store) Work(ctx context.Context, session string) (Work, error) {
	return work(ctx, s.db, session)
}

// work resolves a session's work. A worker's is its task, held by the task's
// current attempt. Any other session's is the work it was handed, or its own
// when it was handed none, held by whoever it was last handed to.
func work(ctx context.Context, db rower, session string) (Work, error) {
	var w Work
	err := db.QueryRowContext(ctx,
		`SELECT s.workspace, COALESCE(a.task, ''), COALESCE(a.task, n.work, s.id), COALESCE(n.seen, 0), COALESCE(n.pending, 0)
		 FROM sessions s
		 LEFT JOIN attempts a ON a.session = s.id
		 LEFT JOIN assignments n ON n.session = s.id
		 WHERE s.id = ?`, session).Scan(&w.Workspace, &w.Task, &w.ID, &w.Seen, &w.Pending)
	if errors.Is(err, sql.ErrNoRows) {
		return Work{}, fmt.Errorf("storage: session %s: %w", session, ErrNotFound)
	}
	if err != nil {
		return Work{}, fmt.Errorf("storage: work: %w", err)
	}
	if w.Task != "" {
		err = db.QueryRowContext(ctx,
			`SELECT a.session FROM tasks t JOIN attempts a ON a.id = t.attempt WHERE t.id = ?`, w.Task).Scan(&w.Holder)
	} else {
		err = db.QueryRowContext(ctx,
			`SELECT COALESCE((SELECT session FROM holders WHERE work = ?), ?)`, w.ID, w.ID).Scan(&w.Holder)
	}
	if err != nil {
		return Work{}, fmt.Errorf("storage: work: %w", err)
	}
	if err := db.QueryRowContext(ctx,
		`SELECT COALESCE(MAX(number), 0) FROM checkpoints WHERE work = ?`, w.ID).Scan(&w.Checkpoint); err != nil {
		return Work{}, fmt.Errorf("storage: work: %w", err)
	}
	return w, nil
}

// held begins a change to the work a session holds: it takes the write lock,
// so that nothing moves between the check and the change, and refuses a
// session that no longer holds its work with ErrNotHolder.
func held(ctx context.Context, tx *sql.Tx, session string) (Work, error) {
	// The update comes first so this transaction holds the write lock before it reads.
	if _, err := tx.ExecContext(ctx, `UPDATE sessions SET title = title WHERE id = ?`, session); err != nil {
		return Work{}, fmt.Errorf("storage: work: %w", err)
	}
	w, err := work(ctx, tx, session)
	if err != nil {
		return Work{}, err
	}
	if w.Holder != session {
		return Work{}, fmt.Errorf("storage: session %s: %w", session, ErrNotHolder)
	}
	return w, nil
}

// SaveCheckpoint stores the next checkpoint of the work a session holds and
// returns it with its work, number and provider filled in. The session has
// then seen it.
//
// A session that no longer holds the work is refused with ErrNotHolder: a
// checkpoint that arrives late from an attempt the task has moved on from
// would describe work that is no longer the latest. A session that was
// handed the work is refused with ErrUnacknowledged until it has
// acknowledged the checkpoint that came with it. A checkpoint Relay
// assembled is stored all the same, because it is made exactly when the
// session can do nothing, but it does not count as an acknowledgement.
func (s *Store) SaveCheckpoint(ctx context.Context, c Checkpoint) (Checkpoint, error) {
	if c.Files == nil {
		c.Files = []repo.File{}
	}
	files, err := json.Marshal(c.Files)
	if err != nil {
		return Checkpoint{}, fmt.Errorf("storage: save checkpoint: %w", err)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Checkpoint{}, fmt.Errorf("storage: save checkpoint: %w", err)
	}
	defer tx.Rollback()
	w, err := held(ctx, tx, c.Session)
	if err != nil {
		return Checkpoint{}, err
	}
	if w.Pending != 0 && !c.Assembled {
		return Checkpoint{}, fmt.Errorf("storage: checkpoint %d: %w", w.Pending, ErrUnacknowledged)
	}
	c.Work, c.Number = w.ID, w.Checkpoint+1
	c.Created = time.UnixMilli(c.Created.UnixMilli())
	if err := tx.QueryRowContext(ctx, `SELECT provider FROM sessions WHERE id = ?`, c.Session).Scan(&c.Provider); err != nil {
		return Checkpoint{}, fmt.Errorf("storage: save checkpoint: %w", err)
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO checkpoints (work, number, session, assembled, objective, branch, baseline, files, decisions, tests, next, conversation, pending_action, uncertain_side_effects, created_ms)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		c.Work, c.Number, c.Session, c.Assembled, c.Objective, c.Branch, c.Baseline, string(files), c.Decisions, c.Tests, c.Next,
		c.Conversation, c.PendingAction, c.UncertainSideEffects, c.Created.UnixMilli()); err != nil {
		return Checkpoint{}, fmt.Errorf("storage: save checkpoint: %w", err)
	}
	seen := c.Number
	if w.Pending != 0 {
		seen = w.Seen
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO assignments (session, work, seen, pending) VALUES (?, ?, ?, 0)
		 ON CONFLICT (session) DO UPDATE SET seen = excluded.seen`,
		c.Session, c.Work, seen); err != nil {
		return Checkpoint{}, fmt.Errorf("storage: save checkpoint: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return Checkpoint{}, fmt.Errorf("storage: save checkpoint: %w", err)
	}
	return c, nil
}

// Checkpoints returns a piece of work's checkpoints in order, starting after
// the given number. Pass 0 for all of them.
func (s *Store) Checkpoints(ctx context.Context, work string, after int) ([]Checkpoint, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT c.work, c.number, c.session, s.provider, c.assembled, c.objective, c.branch, c.baseline, c.files,
		        c.decisions, c.tests, c.next, c.conversation, c.pending_action, c.uncertain_side_effects, c.created_ms
		 FROM checkpoints c JOIN sessions s ON s.id = c.session
		 WHERE c.work = ? AND c.number > ? ORDER BY c.number`, work, after)
	if err != nil {
		return nil, fmt.Errorf("storage: checkpoints: %w", err)
	}
	defer rows.Close()
	out := []Checkpoint{}
	for rows.Next() {
		var c Checkpoint
		var files string
		var created int64
		if err := rows.Scan(&c.Work, &c.Number, &c.Session, &c.Provider, &c.Assembled, &c.Objective, &c.Branch, &c.Baseline, &files,
			&c.Decisions, &c.Tests, &c.Next, &c.Conversation, &c.PendingAction, &c.UncertainSideEffects, &created); err != nil {
			return nil, fmt.Errorf("storage: checkpoints: %w", err)
		}
		if err := json.Unmarshal([]byte(files), &c.Files); err != nil {
			return nil, fmt.Errorf("storage: checkpoint %d of %s: %w", c.Number, c.Work, err)
		}
		c.Created = time.UnixMilli(created)
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("storage: checkpoints: %w", err)
	}
	return out, nil
}

// Acknowledge records that a session has read the checkpoint it was handed
// with the work, which it has then seen. It reports whether this call
// recorded it: acknowledging the same checkpoint again changes nothing and
// is not an error.
//
// A session that no longer holds the work is refused with ErrNotHolder, and
// any checkpoint but the one it was handed with ErrNotPending.
func (s *Store) Acknowledge(ctx context.Context, session string, number int) (bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, fmt.Errorf("storage: acknowledge: %w", err)
	}
	defer tx.Rollback()
	w, err := held(ctx, tx, session)
	if err != nil {
		return false, err
	}
	switch {
	case w.Pending == 0 && number > 0 && number == w.Seen:
		return false, nil
	case w.Pending == 0:
		return false, fmt.Errorf("storage: checkpoint %d, when none is: %w", number, ErrNotPending)
	case w.Pending != number:
		return false, fmt.Errorf("storage: checkpoint %d, when checkpoint %d is: %w", number, w.Pending, ErrNotPending)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE assignments SET seen = ?, pending = 0 WHERE session = ?`, number, session); err != nil {
		return false, fmt.Errorf("storage: acknowledge: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("storage: acknowledge: %w", err)
	}
	return true, nil
}
