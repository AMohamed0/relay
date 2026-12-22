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
	// GateSession names the main session whose goal this task checks, and is
	// empty otherwise.
	GateSession string
	// GateKind is GateGoal when GateSession is set. An earlier Relay also
	// checked work before a push, as "review" and "security".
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

// ReportedGoalChecks returns the checks of goals that have reported and that
// Relay has not yet acted on, oldest first.
func (s *Store) ReportedGoalChecks(ctx context.Context) ([]RoutedWork, error) {
	return s.routed(ctx, "reported goal checks", `w.gate_kind = ? AND t.state IN (?, ?, ?)`,
		GateGoal, string(TaskCompleted), string(TaskFailed), string(TaskAwaitingInput))
}

// OpenGoalChecks returns the checks of goals that have not reported.
func (s *Store) OpenGoalChecks(ctx context.Context) ([]RoutedWork, error) {
	return s.routed(ctx, "open goal checks", `w.gate_kind = ? AND t.state = ?`, GateGoal, string(TaskRunning))
}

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
// yet been auto-delivered back to their parent session. A goal's check is
// excluded: Relay tells the session its outcome itself. A check before a push
// that an earlier Relay started and never read is delivered like any other
// report, because its session still waits for it.
func (s *Store) DeliverableTasks(ctx context.Context) ([]Task, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT t.id, t.workspace, t.parent, t.provider, t.text, t.criteria, t.worktree, t.state, t.attempt, t.created_ms, t.parent_delivered_ms, t.unattended
		 FROM tasks t
		 LEFT JOIN autopilot_work w ON w.task = t.id
		 WHERE t.parent_delivered_ms IS NULL
		   AND t.state = ?
		   AND COALESCE(w.reviews, '') = ''
		   AND (COALESCE(w.gate_kind, '') = '' OR (w.gate_kind != ? AND w.settled = 0))
		 ORDER BY t.created_ms, t.id`, string(TaskCompleted), GateGoal)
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
