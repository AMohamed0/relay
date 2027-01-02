package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// What can be wrong with a change to a task. Each is something the caller
// can tell the person or the worker as it is.
var (
	// ErrStale means the task has moved on to a newer attempt than the one
	// that was named.
	ErrStale = errors.New("storage: the task has moved on to a newer attempt")
	// ErrNotWorker means a report did not come from the session its attempt
	// was given to.
	ErrNotWorker = errors.New("storage: the attempt was not given to this session")
	// ErrClosed means the task already has its outcome, so nothing more can
	// be said about it by the same attempt.
	ErrClosed = errors.New("storage: the task already has its outcome")
	// ErrOwned means the worktree already has a writer.
	ErrOwned = errors.New("storage: the worktree already has a writer")
)

// TaskState says how far a delegated task has come. It is kept apart from the
// state of the session that works on it: a session can sit idle while its
// task is still open, and a task outlives its worker's program.
type TaskState string

const (
	// TaskQueued is a task that is stored but whose worker is not known to run yet.
	TaskQueued  TaskState = "queued"
	TaskRunning TaskState = "running"
	// TaskAwaitingInput is a task whose worker asked a question.
	TaskAwaitingInput TaskState = "awaiting_input"
	TaskCompleted     TaskState = "completed"
	TaskFailed        TaskState = "failed"
)

// Task is work one session delegated to another.
type Task struct {
	ID        string
	Workspace string
	// Parent is the session that delegated the task.
	Parent   string
	Provider string
	// Text is the task as the parent worded it.
	Text string
	// Criteria is the optional acceptance rubric passed to the worker and reviewer.
	Criteria string
	// Worktree is the folder the task's worker writes in. It is empty for a
	// task that only reads, which runs in the workspace folder.
	Worktree string
	// Unattended is a review or a security audit. Its worker never waits for
	// the person: what its provider would ask is declined.
	Unattended bool
	State      TaskState
	// Attempt is the task's current attempt. Only it may report.
	Attempt string
	Created time.Time
	// ParentDelivered is when the task's final report was delivered back to
	// its parent session automatically. Zero means not yet delivered.
	ParentDelivered time.Time
}

// AttemptState says whether an attempt's worker was started.
type AttemptState string

const (
	// AttemptLaunching is an attempt that is stored but whose worker is not
	// known to run. If Relay died here, only the core can say what happened.
	AttemptLaunching AttemptState = "launching"
	AttemptRunning   AttemptState = "running"
	// AttemptNotStarted is an attempt whose worker never ran. Its task can
	// be given a new attempt.
	AttemptNotStarted AttemptState = "not_started"
)

// Attempt is one try at a task by one worker session.
type Attempt struct {
	ID   string
	Task string
	// Session is the worker: the Relay session started for this attempt.
	Session string
	State   AttemptState
	Created time.Time
}

// Worktree records who may write in a task's folder. There is one writer per
// worktree, always.
type Worktree struct {
	Path      string
	Workspace string
	Branch    string
	// Writer is the session that owns the worktree.
	Writer   string
	Reserved time.Time
	// Base is the full ID of the commit the worktree was made from. It is
	// empty until the folder exists, and for folders older than this field.
	Base string
	// SetUp is when the workspace's setup command finished in the folder, or
	// the person chose to start without it. Zero means not yet.
	SetUp time.Time
	// MadeFor is the session the folder was made for, when that session is
	// not a delegated task's worker. It stays the same across handoffs.
	MadeFor string
	// Removed is when Relay removed the folder. Zero means it is still there.
	Removed time.Time
	// Copy is Relay's private copy of the project the folder was made from,
	// for a project without a Git commit. It is empty for a worktree of the
	// project's own repository.
	Copy string
}

// ReportKind is what a worker can say about its task.
type ReportKind string

const (
	Result   ReportKind = "result"
	Question ReportKind = "question"
	Failure  ReportKind = "failure"
	// Findings is a review's result when it found something that must be
	// fixed. Like a result it ends the review's own task.
	Findings ReportKind = "findings"
)

// Report is what a worker says about its task.
type Report struct {
	// Session, Task and Attempt are who reports: the worker session and the
	// attempt it was given when it was started.
	Session string
	Task    string
	Attempt string
	Kind    ReportKind
	Text    string
}

// InboxItem is one report waiting for the person or the parent session.
type InboxItem struct {
	ID      int64
	Task    string
	Attempt string
	Kind    ReportKind
	Text    string
	Created time.Time
	// Read is when the item was marked as read. Zero means it is unread.
	Read time.Time
	// Cleared is when the person cleared the item from the Inbox list. Zero
	// means it is listed.
	Cleared time.Time
}

// CreateDelegation stores a new task, its first attempt and the session that
// will work on it, and reserves the task's worktree for that session, all or
// nothing. The task's Attempt names the first attempt. A worktree that
// already has a writer is refused with ErrOwned.
func (s *Store) CreateDelegation(ctx context.Context, t Task, worker Session, branch string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("storage: create delegation: %w", err)
	}
	defer tx.Rollback()
	if err := insertSession(ctx, tx, worker); err != nil {
		return err
	}
	created := t.Created.UnixMilli()
	var taskErr error
	if t.Criteria != "" {
		_, taskErr = tx.ExecContext(ctx,
			`INSERT INTO tasks (id, workspace, parent, provider, text, criteria, worktree, state, attempt, created_ms) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			t.ID, t.Workspace, t.Parent, t.Provider, t.Text, t.Criteria, t.Worktree, string(TaskQueued), t.Attempt, created)
	} else {
		_, taskErr = tx.ExecContext(ctx,
			`INSERT INTO tasks (id, workspace, parent, provider, text, worktree, state, attempt, created_ms) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			t.ID, t.Workspace, t.Parent, t.Provider, t.Text, t.Worktree, string(TaskQueued), t.Attempt, created)
	}
	if taskErr == nil && t.Unattended {
		_, taskErr = tx.ExecContext(ctx, `UPDATE tasks SET unattended = 1 WHERE id = ?`, t.ID)
	}
	if taskErr != nil {
		return fmt.Errorf("storage: create delegation: %w", taskErr)
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO attempts (id, task, session, state, created_ms) VALUES (?, ?, ?, ?, ?)`,
		t.Attempt, t.ID, worker.ID, string(AttemptLaunching), created); err != nil {
		return fmt.Errorf("storage: create delegation: %w", err)
	}
	if t.Worktree != "" {
		result, err := tx.ExecContext(ctx,
			`INSERT INTO worktrees (path, workspace, branch, writer, reserved_ms) VALUES (?, ?, ?, ?, ?) ON CONFLICT DO NOTHING`,
			t.Worktree, t.Workspace, branch, worker.ID, created)
		if err != nil {
			return fmt.Errorf("storage: create delegation: %w", err)
		}
		if reserved, err := result.RowsAffected(); err != nil || reserved == 0 {
			return fmt.Errorf("storage: reserve %s: %w", t.Worktree, errors.Join(ErrOwned, err))
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("storage: create delegation: %w", err)
	}
	return nil
}

// NextAttempt gives a task a new attempt with a new worker session, and hands
// the task's worktree to that session. previous is the attempt the caller
// believes is current: if the task has moved on from it, nothing changes and
// the answer is ErrStale, so two callers can never both replace one attempt.
// A completed task is refused with ErrClosed.
func (s *Store) NextAttempt(ctx context.Context, task, previous, next string, worker Session) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("storage: next attempt: %w", err)
	}
	defer tx.Rollback()
	if err := insertSession(ctx, tx, worker); err != nil {
		return err
	}
	var current string
	var state TaskState
	err = tx.QueryRowContext(ctx, `SELECT attempt, state FROM tasks WHERE id = ?`, task).Scan(&current, &state)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return fmt.Errorf("storage: task %s: %w", task, ErrNotFound)
	case err != nil:
		return fmt.Errorf("storage: next attempt: %w", err)
	case state == TaskCompleted:
		return fmt.Errorf("storage: task %s: %w", task, ErrClosed)
	case current != previous:
		return fmt.Errorf("storage: attempt %s of task %s: %w", previous, task, ErrStale)
	}
	for _, change := range []struct {
		statement string
		args      []any
	}{
		{`INSERT INTO attempts (id, task, session, state, created_ms) VALUES (?, ?, ?, ?, ?)`,
			[]any{next, task, worker.ID, string(AttemptLaunching), worker.Created.UnixMilli()}},
		{`UPDATE tasks SET attempt = ?, state = ? WHERE id = ?`, []any{next, string(TaskQueued), task}},
		{`UPDATE worktrees SET writer = ? WHERE path = (SELECT worktree FROM tasks WHERE id = ?)`, []any{worker.ID, task}},
	} {
		if _, err := tx.ExecContext(ctx, change.statement, change.args...); err != nil {
			return fmt.Errorf("storage: next attempt: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("storage: next attempt: %w", err)
	}
	return nil
}

const taskColumns = `id, workspace, parent, provider, text, criteria, worktree, state, attempt, created_ms, parent_delivered_ms, unattended`

func scanTask(row interface{ Scan(...any) error }) (Task, error) {
	var t Task
	var state string
	var created int64
	var delivered sql.NullInt64
	if err := row.Scan(&t.ID, &t.Workspace, &t.Parent, &t.Provider, &t.Text, &t.Criteria, &t.Worktree, &state, &t.Attempt, &created, &delivered, &t.Unattended); err != nil {
		return Task{}, err
	}
	t.State, t.Created = TaskState(state), time.UnixMilli(created)
	if delivered.Valid {
		t.ParentDelivered = time.UnixMilli(delivered.Int64)
	}
	return t, nil
}

// Task returns one task by ID.
func (s *Store) Task(ctx context.Context, id string) (Task, error) {
	t, err := scanTask(s.db.QueryRowContext(ctx, `SELECT `+taskColumns+` FROM tasks WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Task{}, fmt.Errorf("storage: task %s: %w", id, ErrNotFound)
	}
	if err != nil {
		return Task{}, fmt.Errorf("storage: task: %w", err)
	}
	return t, nil
}

// Delegated returns the tasks one session delegated, oldest first.
func (s *Store) Delegated(ctx context.Context, parent string) ([]Task, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+taskColumns+` FROM tasks WHERE parent = ? ORDER BY created_ms, id`, parent)
	if err != nil {
		return nil, fmt.Errorf("storage: tasks of session %s: %w", parent, err)
	}
	defer rows.Close()
	out := []Task{}
	for rows.Next() {
		t, err := scanTask(rows)
		if err != nil {
			return nil, fmt.Errorf("storage: tasks of session %s: %w", parent, err)
		}
		out = append(out, t)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("storage: tasks of session %s: %w", parent, err)
	}
	return out, nil
}

const attemptColumns = `id, task, session, state, created_ms`

func scanAttempt(row interface{ Scan(...any) error }) (Attempt, error) {
	var a Attempt
	var state string
	var created int64
	if err := row.Scan(&a.ID, &a.Task, &a.Session, &state, &created); err != nil {
		return Attempt{}, err
	}
	a.State, a.Created = AttemptState(state), time.UnixMilli(created)
	return a, nil
}

// Attempt returns one attempt by ID.
func (s *Store) Attempt(ctx context.Context, id string) (Attempt, error) {
	a, err := scanAttempt(s.db.QueryRowContext(ctx, `SELECT `+attemptColumns+` FROM attempts WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Attempt{}, fmt.Errorf("storage: attempt %s: %w", id, ErrNotFound)
	}
	if err != nil {
		return Attempt{}, fmt.Errorf("storage: attempt: %w", err)
	}
	return a, nil
}

// WorkerAttempt returns the attempt a session was started for. A session
// that is not a delegation's worker has none, which is ErrNotFound.
func (s *Store) WorkerAttempt(ctx context.Context, session string) (Attempt, error) {
	a, err := scanAttempt(s.db.QueryRowContext(ctx, `SELECT `+attemptColumns+` FROM attempts WHERE session = ?`, session))
	if errors.Is(err, sql.ErrNoRows) {
		return Attempt{}, fmt.Errorf("storage: attempt of session %s: %w", session, ErrNotFound)
	}
	if err != nil {
		return Attempt{}, fmt.Errorf("storage: attempt: %w", err)
	}
	return a, nil
}

// Launching returns the current attempts whose workers are not known to run:
// the launches a restart has to settle with the core.
func (s *Store) Launching(ctx context.Context) ([]Attempt, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+attemptColumns+` FROM attempts WHERE state = ? AND id IN (SELECT attempt FROM tasks) ORDER BY created_ms, id`,
		string(AttemptLaunching))
	if err != nil {
		return nil, fmt.Errorf("storage: launching attempts: %w", err)
	}
	defer rows.Close()
	out := []Attempt{}
	for rows.Next() {
		a, err := scanAttempt(rows)
		if err != nil {
			return nil, fmt.Errorf("storage: launching attempts: %w", err)
		}
		out = append(out, a)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("storage: launching attempts: %w", err)
	}
	return out, nil
}

// AttemptStarted records that an attempt's worker runs. An attempt its task
// has moved on from is refused with ErrStale: its worker must not carry on.
func (s *Store) AttemptStarted(ctx context.Context, id string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("storage: attempt %s: %w", id, err)
	}
	defer tx.Rollback()
	// A worker can report before this is recorded. Its report stands.
	result, err := tx.ExecContext(ctx,
		`UPDATE tasks SET state = CASE WHEN state = ? THEN ? ELSE state END WHERE attempt = ?`,
		string(TaskQueued), string(TaskRunning), id)
	if err != nil {
		return fmt.Errorf("storage: attempt %s: %w", id, err)
	}
	if current, err := result.RowsAffected(); err != nil || current == 0 {
		return fmt.Errorf("storage: attempt %s: %w", id, errors.Join(ErrStale, err))
	}
	// A session ended as never started is open again: its program runs after all.
	for _, statement := range []string{
		`UPDATE attempts SET state = 'running' WHERE id = ?`,
		`UPDATE sessions SET ended_ms = NULL WHERE id = (SELECT session FROM attempts WHERE id = ?)`,
	} {
		if _, err := tx.ExecContext(ctx, statement, id); err != nil {
			return fmt.Errorf("storage: attempt %s: %w", id, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("storage: attempt %s: %w", id, err)
	}
	return nil
}

// AttemptNotStarted records that an attempt's worker never ran, and ends the
// session that was stored for it. It changes only an attempt that is still
// launching: one that is known to run stays as it is.
func (s *Store) AttemptNotStarted(ctx context.Context, id string, at time.Time) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("storage: attempt %s: %w", id, err)
	}
	defer tx.Rollback()
	var session string
	err = tx.QueryRowContext(ctx, `UPDATE attempts SET state = ? WHERE id = ? AND state = ? RETURNING session`,
		string(AttemptNotStarted), id, string(AttemptLaunching)).Scan(&session)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("storage: attempt %s: %w", id, err)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE sessions SET ended_ms = COALESCE(ended_ms, ?) WHERE id = ?`, at.UnixMilli(), session); err != nil {
		return fmt.Errorf("storage: attempt %s: %w", id, err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("storage: attempt %s: %w", id, err)
	}
	return nil
}

// Worktree returns the record of who writes in a folder.
func (s *Store) Worktree(ctx context.Context, path string) (Worktree, error) {
	w := Worktree{Path: path}
	var reserved int64
	var setUp, removed sql.NullInt64
	err := s.db.QueryRowContext(ctx, `SELECT workspace, branch, writer, reserved_ms, base, setup_ms, made_for, removed_ms, copied_from FROM worktrees WHERE path = ?`, path).
		Scan(&w.Workspace, &w.Branch, &w.Writer, &reserved, &w.Base, &setUp, &w.MadeFor, &removed, &w.Copy)
	if errors.Is(err, sql.ErrNoRows) {
		return Worktree{}, fmt.Errorf("storage: worktree %s: %w", path, ErrNotFound)
	}
	if err != nil {
		return Worktree{}, fmt.Errorf("storage: worktree: %w", err)
	}
	w.Reserved = time.UnixMilli(reserved)
	if setUp.Valid {
		w.SetUp = time.UnixMilli(setUp.Int64)
	}
	if removed.Valid {
		w.Removed = time.UnixMilli(removed.Int64)
	}
	return w, nil
}

// SessionWorktree returns the worktree a session writes in: the folder a
// session started on its own was given, or a delegated worker's, including
// an earlier attempt's whose task has moved on. A session that writes in its
// workspace's checkout gets ErrNotFound. A session that handed its folder on
// still gets it, with another Writer.
func (s *Store) SessionWorktree(ctx context.Context, session string) (Worktree, error) {
	var path string
	err := s.db.QueryRowContext(ctx,
		`SELECT path FROM worktrees WHERE writer = ?
		 UNION ALL
		 SELECT path FROM worktrees WHERE made_for = ?
		 UNION ALL
		 SELECT t.worktree FROM attempts a JOIN tasks t ON t.id = a.task WHERE a.session = ? AND t.worktree != ''
		 LIMIT 1`, session, session, session).Scan(&path)
	if errors.Is(err, sql.ErrNoRows) {
		return Worktree{}, fmt.Errorf("storage: worktree of %s: %w", session, ErrNotFound)
	}
	if err != nil {
		return Worktree{}, fmt.Errorf("storage: worktree of session: %w", err)
	}
	return s.Worktree(ctx, path)
}

// CreateWorktree reserves a folder for a session that is not a delegated
// task's worker. A path that is already reserved is refused.
func (s *Store) CreateWorktree(ctx context.Context, w Worktree) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO worktrees (path, workspace, branch, writer, reserved_ms, made_for, copied_from) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		w.Path, w.Workspace, w.Branch, w.Writer, w.Reserved.UnixMilli(), w.Writer, w.Copy)
	if err != nil {
		return fmt.Errorf("storage: reserve %s: %w", w.Path, errors.Join(ErrOwned, err))
	}
	return nil
}

// ForgetWorktree drops the record of a folder that was never made.
func (s *Store) ForgetWorktree(ctx context.Context, path string) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM worktrees WHERE path = ? AND path NOT IN (SELECT worktree FROM tasks)`, path); err != nil {
		return fmt.Errorf("storage: forget worktree: %w", err)
	}
	return nil
}

// WorktreeRemoved records that a worktree's folder is gone. The record stays,
// so its session and pull request still say where the work was.
func (s *Store) WorktreeRemoved(ctx context.Context, path string, at time.Time) error {
	if _, err := s.db.ExecContext(ctx, `UPDATE worktrees SET removed_ms = COALESCE(removed_ms, ?) WHERE path = ?`, at.UnixMilli(), path); err != nil {
		return fmt.Errorf("storage: worktree removed: %w", err)
	}
	return nil
}

// FolderWork is a worktree that is still there, with whose it is: the task
// it was made for, or the session.
type FolderWork struct {
	Worktree
	Task string
}

// Owner is the task or session the folder's work belongs to.
func (f FolderWork) Owner() string {
	if f.Task != "" {
		return f.Task
	}
	return f.MadeFor
}

// WorktreeTask returns the task a worktree was made for, or "" when none.
func (s *Store) WorktreeTask(ctx context.Context, path string) (string, error) {
	var id string
	err := s.db.QueryRowContext(ctx, `SELECT id FROM tasks WHERE worktree = ? LIMIT 1`, path).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("storage: worktree task: %w", err)
	}
	return id, nil
}

// Folders returns every worktree Relay reserved that it has not removed,
// oldest first, for a task or for a session started with a folder of its own.
func (s *Store) Folders(ctx context.Context) ([]FolderWork, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT w.path, w.workspace, w.branch, w.writer, w.reserved_ms, w.base, w.setup_ms, w.made_for, w.removed_ms, w.copied_from,
		        COALESCE((SELECT t.id FROM tasks t WHERE t.worktree = w.path LIMIT 1), '')
		 FROM worktrees w
		 WHERE w.removed_ms IS NULL AND (w.made_for != '' OR EXISTS (SELECT 1 FROM tasks t WHERE t.worktree = w.path))
		 ORDER BY w.reserved_ms, w.path`)
	if err != nil {
		return nil, fmt.Errorf("storage: folders: %w", err)
	}
	defer rows.Close()
	out := []FolderWork{}
	for rows.Next() {
		var f FolderWork
		var reserved int64
		var setUp, removed sql.NullInt64
		if err := rows.Scan(&f.Path, &f.Workspace, &f.Branch, &f.Writer, &reserved, &f.Base, &setUp, &f.MadeFor, &removed, &f.Copy, &f.Task); err != nil {
			return nil, fmt.Errorf("storage: folders: %w", err)
		}
		f.Reserved = time.UnixMilli(reserved)
		if setUp.Valid {
			f.SetUp = time.UnixMilli(setUp.Int64)
		}
		if removed.Valid {
			f.Removed = time.UnixMilli(removed.Int64)
		}
		out = append(out, f)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("storage: folders: %w", err)
	}
	return out, nil
}

// WorktreeSetUp records that a worktree's setup is over, so it never runs
// there again.
func (s *Store) WorktreeSetUp(ctx context.Context, path string, at time.Time) error {
	result, err := s.db.ExecContext(ctx, `UPDATE worktrees SET setup_ms = COALESCE(setup_ms, ?) WHERE path = ?`, at.UnixMilli(), path)
	if err != nil {
		return fmt.Errorf("storage: worktree setup: %w", err)
	}
	if changed, err := result.RowsAffected(); err != nil || changed == 0 {
		return fmt.Errorf("storage: worktree %s: %w", path, errors.Join(ErrNotFound, err))
	}
	return nil
}

// SetWorktreeBase records the commit a worktree was made from. It is set
// once: a folder keeps the starting point it was made with.
func (s *Store) SetWorktreeBase(ctx context.Context, path, base string) error {
	result, err := s.db.ExecContext(ctx, `UPDATE worktrees SET base = ? WHERE path = ? AND base = ''`, base, path)
	if err != nil {
		return fmt.Errorf("storage: worktree base: %w", err)
	}
	if n, err := result.RowsAffected(); err == nil && n == 0 {
		if _, err := s.Worktree(ctx, path); err != nil {
			return err
		}
	}
	return nil
}

// SetWorktreeStale records whether a worktree started from a main branch
// that could not be fetched afresh, so it may lack recent work.
func (s *Store) SetWorktreeStale(ctx context.Context, path string, stale bool) error {
	if _, err := s.db.ExecContext(ctx, `UPDATE worktrees SET stale = ? WHERE path = ?`, stale, path); err != nil {
		return fmt.Errorf("storage: worktree stale: %w", err)
	}
	return nil
}

// WorktreeStale reports whether a worktree started from a main branch that
// could not be fetched afresh.
func (s *Store) WorktreeStale(ctx context.Context, path string) (bool, error) {
	var stale bool
	if err := s.db.QueryRowContext(ctx, `SELECT stale FROM worktrees WHERE path = ?`, path).Scan(&stale); err != nil {
		return false, fmt.Errorf("storage: worktree stale: %w", err)
	}
	return stale, nil
}

// outcomes maps each kind of report to the state it leaves its task in.
var outcomes = map[ReportKind]TaskState{
	Result:   TaskCompleted,
	Findings: TaskCompleted,
	Question: TaskAwaitingInput,
	Failure:  TaskFailed,
}

// Report stores what a worker says about its task: the task's new state and
// the inbox item go into one transaction, so neither exists without the
// other. It reports whether anything was stored.
//
// An attempt has at most one inbox item of each kind, so a repeated report
// changes nothing and is not an error. A new question from the same attempt,
// or the same one again after an answer, takes the place of its earlier one,
// and is unread and listed again. A report from an attempt the task has moved
// on from is refused with ErrStale, and one that would follow the task's
// outcome with ErrClosed.
func (s *Store) Report(ctx context.Context, r Report, at time.Time) (InboxItem, bool, error) {
	next, ok := outcomes[r.Kind]
	if !ok {
		return InboxItem{}, false, fmt.Errorf("storage: no report of kind %q", r.Kind)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return InboxItem{}, false, fmt.Errorf("storage: report: %w", err)
	}
	defer tx.Rollback()
	var current string
	var state TaskState
	// The update comes first so this transaction holds the write lock before it reads.
	err = tx.QueryRowContext(ctx, `UPDATE tasks SET state = state WHERE id = ? RETURNING attempt, state`, r.Task).Scan(&current, &state)
	if errors.Is(err, sql.ErrNoRows) {
		return InboxItem{}, false, fmt.Errorf("storage: task %s: %w", r.Task, ErrNotFound)
	}
	if err != nil {
		return InboxItem{}, false, fmt.Errorf("storage: report: %w", err)
	}
	var worker string
	err = tx.QueryRowContext(ctx, `SELECT session FROM attempts WHERE id = ? AND task = ?`, r.Attempt, r.Task).Scan(&worker)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return InboxItem{}, false, fmt.Errorf("storage: report: %w", err)
	}
	if err != nil || worker != r.Session {
		return InboxItem{}, false, fmt.Errorf("storage: attempt %s of task %s: %w", r.Attempt, r.Task, ErrNotWorker)
	}
	if current != r.Attempt {
		return InboxItem{}, false, fmt.Errorf("storage: attempt %s of task %s: %w", r.Attempt, r.Task, ErrStale)
	}

	earlier, err := scanItem(tx.QueryRowContext(ctx,
		`SELECT `+itemColumns+` FROM inbox WHERE task = ? AND attempt = ? AND kind = ?`, r.Task, r.Attempt, string(r.Kind)))
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return InboxItem{}, false, fmt.Errorf("storage: report: %w", err)
	}
	if err == nil && (r.Kind != Question || (earlier.Text == r.Text && state == TaskAwaitingInput)) {
		return earlier, false, nil
	}
	if state == TaskCompleted || state == TaskFailed {
		return InboxItem{}, false, fmt.Errorf("storage: task %s is %s: %w", r.Task, state, ErrClosed)
	}

	item := InboxItem{Task: r.Task, Attempt: r.Attempt, Kind: r.Kind, Text: r.Text, Created: time.UnixMilli(at.UnixMilli())}
	err = tx.QueryRowContext(ctx,
		`INSERT INTO inbox (task, attempt, kind, text, created_ms) VALUES (?, ?, ?, ?, ?)
		 ON CONFLICT (task, attempt, kind) DO UPDATE SET text = excluded.text, created_ms = excluded.created_ms, read_ms = NULL, cleared_ms = NULL
		 RETURNING id`,
		item.Task, item.Attempt, string(item.Kind), item.Text, at.UnixMilli()).Scan(&item.ID)
	if err != nil {
		return InboxItem{}, false, fmt.Errorf("storage: report: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE tasks SET state = ? WHERE id = ?`, string(next), r.Task); err != nil {
		return InboxItem{}, false, fmt.Errorf("storage: report: %w", err)
	}
	// A worker that reports evidently runs, whatever its launch got to record.
	if _, err := tx.ExecContext(ctx, `UPDATE attempts SET state = ? WHERE id = ?`, string(AttemptRunning), r.Attempt); err != nil {
		return InboxItem{}, false, fmt.Errorf("storage: report: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return InboxItem{}, false, fmt.Errorf("storage: report: %w", err)
	}
	return item, true, nil
}

const itemColumns = `id, task, attempt, kind, text, created_ms, read_ms, cleared_ms`

func scanItem(row interface{ Scan(...any) error }) (InboxItem, error) {
	var item InboxItem
	var kind string
	var created int64
	var read, cleared sql.NullInt64
	if err := row.Scan(&item.ID, &item.Task, &item.Attempt, &kind, &item.Text, &created, &read, &cleared); err != nil {
		return InboxItem{}, err
	}
	item.Kind, item.Created = ReportKind(kind), time.UnixMilli(created)
	if read.Valid {
		item.Read = time.UnixMilli(read.Int64)
	}
	if cleared.Valid {
		item.Cleared = time.UnixMilli(cleared.Int64)
	}
	return item, nil
}

// Inbox returns the reports for the tasks one session delegated, oldest
// first, read ones included. An empty parent means every session's.
func (s *Store) Inbox(ctx context.Context, parent string) ([]InboxItem, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+itemColumns+` FROM inbox
		 WHERE ? = '' OR task IN (SELECT id FROM tasks WHERE parent = ?)
		 ORDER BY created_ms, id`, parent, parent)
	if err != nil {
		return nil, fmt.Errorf("storage: inbox: %w", err)
	}
	defer rows.Close()
	out := []InboxItem{}
	for rows.Next() {
		item, err := scanItem(rows)
		if err != nil {
			return nil, fmt.Errorf("storage: inbox: %w", err)
		}
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("storage: inbox: %w", err)
	}
	return out, nil
}

// MarkRead records that an inbox item was read. The first time is the one kept.
func (s *Store) MarkRead(ctx context.Context, id int64, at time.Time) error {
	result, err := s.db.ExecContext(ctx, `UPDATE inbox SET read_ms = COALESCE(read_ms, ?) WHERE id = ?`, at.UnixMilli(), id)
	if err != nil {
		return fmt.Errorf("storage: inbox item %d: %w", id, err)
	}
	if changed, err := result.RowsAffected(); err != nil || changed == 0 {
		return fmt.Errorf("storage: inbox item %d: %w", id, errors.Join(ErrNotFound, err))
	}
	return nil
}

// MarkReadBy records that a session read an inbox item itself. A result of
// work it delegated has then reached it, and is not delivered to it again.
// The person reading an item in the window does not count as that.
func (s *Store) MarkReadBy(ctx context.Context, session string, id int64, at time.Time) error {
	if err := s.MarkRead(ctx, id, at); err != nil {
		return err
	}
	if _, err := s.db.ExecContext(ctx,
		`UPDATE tasks SET parent_delivered_ms = COALESCE(parent_delivered_ms, ?)
		 WHERE parent = ? AND state = ? AND id = (SELECT task FROM inbox WHERE id = ? AND attempt = tasks.attempt AND kind IN (?, ?))`,
		at.UnixMilli(), session, string(TaskCompleted), id, string(Result), string(Findings)); err != nil {
		return fmt.Errorf("storage: inbox item %d: %w", id, err)
	}
	return nil
}

// MarkAllRead records that every unread inbox item was read.
func (s *Store) MarkAllRead(ctx context.Context, at time.Time) error {
	if _, err := s.db.ExecContext(ctx, `UPDATE inbox SET read_ms = ? WHERE read_ms IS NULL`, at.UnixMilli()); err != nil {
		return fmt.Errorf("storage: inbox: %w", err)
	}
	return nil
}

// ClearRead clears from the Inbox list every read report and incident that
// waits for nothing more: not a failure its task can still be retried from,
// and not an incident that is still open. They stay stored.
func (s *Store) ClearRead(ctx context.Context, at time.Time) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("storage: clear read: %w", err)
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx,
		`UPDATE inbox SET cleared_ms = ? WHERE read_ms IS NOT NULL AND cleared_ms IS NULL
		 AND NOT (kind = ? AND EXISTS (SELECT 1 FROM tasks WHERE tasks.id = inbox.task AND tasks.state = ? AND tasks.attempt = inbox.attempt))`,
		at.UnixMilli(), string(Failure), string(TaskFailed)); err != nil {
		return fmt.Errorf("storage: clear read: %w", err)
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE incidents SET cleared_ms = ? WHERE read_ms IS NOT NULL AND cleared_ms IS NULL AND status <> ?`,
		at.UnixMilli(), string(IncidentOpen)); err != nil {
		return fmt.Errorf("storage: clear read: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("storage: clear read: %w", err)
	}
	return nil
}

// Verdict returns what a task's current attempt reported when it finished:
// its result, or a review's findings. A task that has not finished has none,
// which is ErrNotFound.
func (s *Store) Verdict(ctx context.Context, task string) (InboxItem, error) {
	item, err := scanItem(s.db.QueryRowContext(ctx,
		`SELECT `+itemColumns+` FROM inbox
		 WHERE task = ? AND attempt = (SELECT attempt FROM tasks WHERE id = ?) AND kind IN (?, ?)`,
		task, task, string(Result), string(Findings)))
	if errors.Is(err, sql.ErrNoRows) {
		return InboxItem{}, fmt.Errorf("storage: outcome of task %s: %w", task, ErrNotFound)
	}
	if err != nil {
		return InboxItem{}, fmt.Errorf("storage: outcome of task %s: %w", task, err)
	}
	return item, nil
}

// ReadReports records that everything a task reported was read. Autopilot
// files a review's report this way once it has acted on it.
func (s *Store) ReadReports(ctx context.Context, task string, at time.Time) error {
	if _, err := s.db.ExecContext(ctx, `UPDATE inbox SET read_ms = COALESCE(read_ms, ?) WHERE task = ?`, at.UnixMilli(), task); err != nil {
		return fmt.Errorf("storage: reports of task %s: %w", task, err)
	}
	return nil
}
