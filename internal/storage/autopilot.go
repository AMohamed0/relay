package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/AMohamed0/relay/internal/usage"
)

// SetAutopilot turns Autopilot on or off for a workspace. Reports that came
// in before it was switched on are old news: they stay in the Inbox, and
// Autopilot does not deliver them.
func (s *Store) SetAutopilot(ctx context.Context, workspace string, on bool) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("storage: set autopilot: %w", err)
	}
	defer tx.Rollback()
	if on {
		if _, err := tx.ExecContext(ctx,
			`UPDATE tasks SET parent_delivered_ms = ? WHERE workspace = ? AND state = ? AND parent_delivered_ms IS NULL
			 AND EXISTS (SELECT 1 FROM workspaces WHERE id = tasks.workspace AND NOT autopilot)`,
			time.Now().UnixMilli(), workspace, string(TaskCompleted)); err != nil {
			return fmt.Errorf("storage: set autopilot: %w", err)
		}
	}
	result, err := tx.ExecContext(ctx, `UPDATE workspaces SET autopilot = ? WHERE id = ?`, on, workspace)
	if err != nil {
		return fmt.Errorf("storage: set autopilot: %w", err)
	}
	if changed, err := result.RowsAffected(); err != nil || changed == 0 {
		return fmt.Errorf("storage: workspace %s: %w", workspace, errors.Join(ErrNotFound, err))
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("storage: set autopilot: %w", err)
	}
	return nil
}

// SetAutopilotGates updates per-workspace automatic review and security gate
// toggles. Both take effect only while Autopilot is on.
func (s *Store) SetAutopilotGates(ctx context.Context, workspace string, autoReview, autoSecurity bool) error {
	result, err := s.db.ExecContext(ctx, `UPDATE workspaces SET auto_review = ?, auto_security = ? WHERE id = ?`, autoReview, autoSecurity, workspace)
	if err != nil {
		return fmt.Errorf("storage: set autopilot gates: %w", err)
	}
	if changed, err := result.RowsAffected(); err != nil || changed == 0 {
		return fmt.Errorf("storage: workspace %s: %w", workspace, errors.Join(ErrNotFound, err))
	}
	return nil
}

// Step is one thing Relay did in a workspace without asking.
type Step struct {
	ID        int64
	Workspace string
	// Kind is the kind of work or action: plan, feature, quick, hard, review,
	// handoff, return or stop.
	Kind string
	Text string
	At   time.Time
}

// LogStep records a step Relay took without asking. The log is how the
// person sees afterwards what Autopilot did.
func (s *Store) LogStep(ctx context.Context, step Step) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO autopilot_log (workspace, kind, text, at_ms) VALUES (?, ?, ?, ?)`,
		step.Workspace, step.Kind, step.Text, step.At.UnixMilli())
	if err != nil {
		return fmt.Errorf("storage: log step: %w", err)
	}
	return nil
}

// Steps returns what Relay did in a workspace without asking since a time,
// oldest first.
func (s *Store) Steps(ctx context.Context, workspace string, since time.Time) ([]Step, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, kind, text, at_ms FROM autopilot_log WHERE workspace = ? AND at_ms >= ? ORDER BY id`,
		workspace, since.UnixMilli())
	if err != nil {
		return nil, fmt.Errorf("storage: steps: %w", err)
	}
	defer rows.Close()
	out := []Step{}
	for rows.Next() {
		step := Step{Workspace: workspace}
		var at int64
		if err := rows.Scan(&step.ID, &step.Kind, &step.Text, &at); err != nil {
			return nil, fmt.Errorf("storage: steps: %w", err)
		}
		step.At = time.UnixMilli(at)
		out = append(out, step)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("storage: steps: %w", err)
	}
	return out, nil
}

// RoutedWork is a task Autopilot gave to a model by the routing lists.
type RoutedWork struct {
	Task string
	// Role is the kind of work, and Model the routing's name for the model that took it.
	Role  string
	Model string
	// MovedUp is true once the work has moved up to the Hard list. It moves once.
	MovedUp bool
	// GateSession names the main session this task checks: before its push,
	// or once its goal is met. Empty otherwise.
	GateSession string
	// GateKind is "review", "security" or GateGoal when GateSession is set.
	GateKind string
}

// GateGoal is the kind of a check of a finished goal.
const GateGoal = "goal"

const routedColumns = `w.task, w.role, w.model, w.moved_up, w.gate_session, w.gate_kind`

func scanRouted(row interface{ Scan(...any) error }) (RoutedWork, error) {
	var w RoutedWork
	err := row.Scan(&w.Task, &w.Role, &w.Model, &w.MovedUp, &w.GateSession, &w.GateKind)
	return w, err
}

// RouteWork records which kind of work a task is and which model took it,
// so that its outcome can move it to the right list or reach the session it checks.
func (s *Store) RouteWork(ctx context.Context, w RoutedWork) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO autopilot_work (task, role, model, moved_up, gate_session, gate_kind) VALUES (?, ?, ?, ?, ?, ?)`,
		w.Task, w.Role, w.Model, w.MovedUp, w.GateSession, w.GateKind)
	if err != nil {
		return fmt.Errorf("storage: route work: %w", err)
	}
	return nil
}

// Routed returns how Autopilot routed a task. A task it did not route has
// no record, which is ErrNotFound.
func (s *Store) Routed(ctx context.Context, task string) (RoutedWork, error) {
	w, err := scanRouted(s.db.QueryRowContext(ctx, `SELECT `+routedColumns+` FROM autopilot_work w WHERE w.task = ?`, task))
	if errors.Is(err, sql.ErrNoRows) {
		return RoutedWork{}, fmt.Errorf("storage: routing of task %s: %w", task, ErrNotFound)
	}
	if err != nil {
		return RoutedWork{}, fmt.Errorf("storage: routing of task %s: %w", task, err)
	}
	return w, nil
}

// routed returns the routed tasks Autopilot has not yet dealt with that
// match a condition, oldest first.
func (s *Store) routed(ctx context.Context, what, where string, args ...any) ([]RoutedWork, error) {
	// The condition is one of this file's own, never text from outside. What varies goes in args.
	//nolint:gosec
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+routedColumns+` FROM autopilot_work w JOIN tasks t ON t.id = w.task
		 WHERE w.settled = 0 AND `+where+` ORDER BY t.created_ms, w.task`, args...)
	if err != nil {
		return nil, fmt.Errorf("storage: %s: %w", what, err)
	}
	defer rows.Close()
	out := []RoutedWork{}
	for rows.Next() {
		w, err := scanRouted(rows)
		if err != nil {
			return nil, fmt.Errorf("storage: %s: %w", what, err)
		}
		out = append(out, w)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("storage: %s: %w", what, err)
	}
	return out, nil
}

// FailedWork returns the routed tasks that failed and that Autopilot has not
// yet dealt with, oldest first. Reviews and security audits are not among
// them: they move to no other list.
func (s *Store) FailedWork(ctx context.Context) ([]RoutedWork, error) {
	return s.routed(ctx, "failed work", `t.state = ? AND w.role NOT IN ('review', 'security')`, string(TaskFailed))
}

// ReportedGates returns the checks of a main session's work that have
// reported and that Relay has not yet acted on, oldest first.
func (s *Store) ReportedGates(ctx context.Context) ([]RoutedWork, error) {
	return s.routed(ctx, "reported gates", `w.gate_session != '' AND t.state IN (?, ?, ?)`,
		string(TaskCompleted), string(TaskFailed), string(TaskAwaitingInput))
}

// OpenGates returns the checks of a main session's work that have not reported.
func (s *Store) OpenGates(ctx context.Context) ([]RoutedWork, error) {
	return s.routed(ctx, "open gates", `w.gate_session != '' AND t.state = ?`, string(TaskRunning))
}

// StartingReview stands in for a check's task while that task is being made.
const StartingReview = "starting"

// SettleWork records that Autopilot dealt with a routed task's outcome. It
// reports false when another pass had already done so, which is how two
// passes at once are kept from both acting on it.
func (s *Store) SettleWork(ctx context.Context, task string) (bool, error) {
	result, err := s.db.ExecContext(ctx, `UPDATE autopilot_work SET settled = 1 WHERE task = ? AND settled = 0`, task)
	if err != nil {
		return false, fmt.Errorf("storage: settle work: %w", err)
	}
	changed, err := result.RowsAffected()
	return changed == 1, err
}

// Handoffs returns how many times a piece of work has been handed on.
func (s *Store) Handoffs(ctx context.Context, work string) (int, error) {
	var count int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM handoffs WHERE work = ? AND approved_ms IS NOT NULL`, work).Scan(&count)
	if err != nil {
		return 0, fmt.Errorf("storage: count handoffs: %w", err)
	}
	return count, nil
}

// Return is the watch Autopilot keeps on work it handed on because a
// provider ran out: which session waits to get the work back, and which
// limit has to refill first.
type Return struct {
	// Handoff is the handoff that moved the work away.
	Handoff string
	Work    string
	// Parked is the session that handed the work on and may get it back.
	Parked string
	// Holder is the session the work went to. The watch is over once
	// another session holds the work.
	Holder string
	// Provider, Account, Group and Key name the limit that ran out.
	Provider string
	Account  string
	Group    string
	Key      string
	// Reset is when that limit was due to refill.
	Reset time.Time
	// Status is usage.Waiting until the work came back or the watch ended.
	Status string
}

// How a watch on handed-on work ends.
const (
	// Returned means Autopilot brought the work back.
	Returned = "returned"
	// Overtaken means the work moved on, finished or lost the session it
	// would go back to.
	Overtaken = "overtaken"
	// Stopped means the work has been handed on too often for another move.
	Stopped = "stopped"
)

// WatchReturn starts a watch on work that was handed on.
func (s *Store) WatchReturn(ctx context.Context, r Return) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO autopilot_returns (handoff, work, parked, holder, provider, account, model_group, key, reset_ms, status)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		r.Handoff, r.Work, r.Parked, r.Holder, r.Provider, r.Account, r.Group, r.Key, r.Reset.UnixMilli(), usage.Waiting)
	if err != nil {
		return fmt.Errorf("storage: watch return: %w", err)
	}
	return nil
}

// Returns lists the watches that still wait, oldest handoff first.
func (s *Store) Returns(ctx context.Context) ([]Return, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT r.handoff, r.work, r.parked, r.holder, r.provider, r.account, r.model_group, r.key, r.reset_ms, r.status
		 FROM autopilot_returns r JOIN handoffs h ON h.id = r.handoff
		 WHERE r.status = ? ORDER BY h.approved_ms, r.handoff`, usage.Waiting)
	if err != nil {
		return nil, fmt.Errorf("storage: returns: %w", err)
	}
	defer rows.Close()
	out := []Return{}
	for rows.Next() {
		var r Return
		var reset int64
		if err := rows.Scan(&r.Handoff, &r.Work, &r.Parked, &r.Holder, &r.Provider, &r.Account, &r.Group, &r.Key, &reset, &r.Status); err != nil {
			return nil, fmt.Errorf("storage: returns: %w", err)
		}
		r.Reset = time.UnixMilli(reset)
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("storage: returns: %w", err)
	}
	return out, nil
}

// EndReturn ends a watch that still waits. It reports false when the watch
// had ended already.
func (s *Store) EndReturn(ctx context.Context, handoff, status string) (bool, error) {
	result, err := s.db.ExecContext(ctx, `UPDATE autopilot_returns SET status = ? WHERE handoff = ? AND status = ?`, status, handoff, usage.Waiting)
	if err != nil {
		return false, fmt.Errorf("storage: end return: %w", err)
	}
	changed, err := result.RowsAffected()
	return changed == 1, err
}

// DeliverableTasks returns finished delegated tasks whose final report has not
// yet been auto-delivered back to their parent session. The checks before a
// push are excluded: Autopilot tells the session their outcome itself.
func (s *Store) DeliverableTasks(ctx context.Context) ([]Task, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT t.id, t.workspace, t.parent, t.provider, t.text, t.criteria, t.worktree, t.state, t.attempt, t.created_ms, t.parent_delivered_ms, t.unattended
		 FROM tasks t
		 LEFT JOIN autopilot_work w ON w.task = t.id
		 WHERE t.parent_delivered_ms IS NULL
		   AND t.state = ?
		   AND COALESCE(w.reviews, '') = ''
		   AND COALESCE(w.gate_session, '') = ''
		 ORDER BY t.created_ms, t.id`, string(TaskCompleted))
	if err != nil {
		return nil, fmt.Errorf("storage: deliverable tasks: %w", err)
	}
	defer rows.Close()
	out := []Task{}
	for rows.Next() {
		t, err := scanTask(rows)
		if err != nil {
			return nil, fmt.Errorf("storage: deliverable tasks: %w", err)
		}
		out = append(out, t)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("storage: deliverable tasks: %w", err)
	}
	return out, nil
}

// MarkParentDelivered records that a task's report was auto-delivered back to
// its parent session. It reports false if already marked.
func (s *Store) MarkParentDelivered(ctx context.Context, task string, at time.Time) (bool, error) {
	result, err := s.db.ExecContext(ctx, `UPDATE tasks SET parent_delivered_ms = ? WHERE id = ? AND parent_delivered_ms IS NULL`, at.UnixMilli(), task)
	if err != nil {
		return false, fmt.Errorf("storage: mark parent delivered: %w", err)
	}
	changed, err := result.RowsAffected()
	return changed == 1, err
}

// GateState is the latest check of one kind before a session's push.
type GateState struct {
	Session     string
	Kind        string
	Fingerprint string
	// Task is the check that runs now, or empty.
	Task string
	// Lines is how large the change was, Since the commit it was counted
	// from and Head the commit that was checked out.
	Lines       int
	Since, Head string
	// Failed means the check ended without a verdict, so it covers nothing.
	Failed  bool
	Updated time.Time
}

// Gate returns the gate state for a session and kind ("review" or "security").
// Missing rows return a zero GateState without error.
func (s *Store) Gate(ctx context.Context, session, kind string) (GateState, error) {
	g := GateState{Session: session, Kind: kind}
	var updated int64
	err := s.db.QueryRowContext(ctx,
		`SELECT fingerprint, task, lines, since, head, failed, updated_ms FROM autopilot_gates WHERE session = ? AND kind = ?`,
		session, kind).Scan(&g.Fingerprint, &g.Task, &g.Lines, &g.Since, &g.Head, &g.Failed, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return g, nil
	}
	if err != nil {
		return GateState{}, fmt.Errorf("storage: gate %s/%s: %w", session, kind, err)
	}
	g.Updated = time.UnixMilli(updated)
	return g, nil
}

// ClaimGate claims a check of the change g describes, so that asking twice at
// once starts one. It returns false when a check of that kind runs already,
// covered the same content, or is switched off.
func (s *Store) ClaimGate(ctx context.Context, g GateState, at time.Time) (bool, error) {
	result, err := s.db.ExecContext(ctx,
		`INSERT INTO autopilot_gates (session, kind, fingerprint, task, lines, since, head, updated_ms)
		 SELECT s.id, ?2, ?3, ?4, ?5, ?6, ?7, ?8 FROM sessions s JOIN workspaces w ON w.id = s.workspace
		 WHERE s.id = ?1 AND w.autopilot AND CASE ?2 WHEN 'security' THEN w.auto_security ELSE w.auto_review END
		 ON CONFLICT (session, kind) DO UPDATE SET fingerprint = excluded.fingerprint, task = excluded.task, lines = excluded.lines,
		   since = excluded.since, head = excluded.head, failed = 0, updated_ms = excluded.updated_ms
		 WHERE task = '' AND fingerprint != excluded.fingerprint`,
		g.Session, g.Kind, g.Fingerprint, StartingReview, g.Lines, g.Since, g.Head, at.UnixMilli())
	if err != nil {
		return false, fmt.Errorf("storage: claim gate: %w", err)
	}
	changed, err := result.RowsAffected()
	return changed == 1, err
}

// SetGateTask records the task that carries a claimed check out.
func (s *Store) SetGateTask(ctx context.Context, session, kind, task string, at time.Time) error {
	if _, err := s.db.ExecContext(ctx,
		`UPDATE autopilot_gates SET task = ?, updated_ms = ? WHERE session = ? AND kind = ?`, task, at.UnixMilli(), session, kind); err != nil {
		return fmt.Errorf("storage: set gate task: %w", err)
	}
	return nil
}

// FinishGate records that a check has ended, and whether it failed to give a
// verdict. What it looked at stays, so that the same change is not checked twice.
func (s *Store) FinishGate(ctx context.Context, session, kind string, failed bool, at time.Time) error {
	if _, err := s.db.ExecContext(ctx,
		`UPDATE autopilot_gates SET task = '', failed = ?, updated_ms = ? WHERE session = ? AND kind = ?`, failed, at.UnixMilli(), session, kind); err != nil {
		return fmt.Errorf("storage: finish gate: %w", err)
	}
	return nil
}

// DropGate forgets a check that never reported, so that it can start again.
func (s *Store) DropGate(ctx context.Context, session, kind string) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM autopilot_gates WHERE session = ? AND kind = ?`, session, kind); err != nil {
		return fmt.Errorf("storage: drop gate: %w", err)
	}
	return nil
}

// ReleaseGateClaims frees checks that were being started and never were.
func (s *Store) ReleaseGateClaims(ctx context.Context) (int64, error) {
	result, err := s.db.ExecContext(ctx, `DELETE FROM autopilot_gates WHERE task = ?`, StartingReview)
	if err != nil {
		return 0, fmt.Errorf("storage: release gate claims: %w", err)
	}
	return result.RowsAffected()
}
