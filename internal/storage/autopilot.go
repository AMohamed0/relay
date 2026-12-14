package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/AMohamed0/relay/internal/usage"
)

// SetAutopilot turns Autopilot on or off for a workspace.
func (s *Store) SetAutopilot(ctx context.Context, workspace string, on bool) error {
	result, err := s.db.ExecContext(ctx, `UPDATE workspaces SET autopilot = ? WHERE id = ?`, on, workspace)
	if err != nil {
		return fmt.Errorf("storage: set autopilot: %w", err)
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
	// Reviews is the task whose change this work checks, when Autopilot
	// started the review itself. It is empty for all other work.
	Reviews string
	// Review is the review of this work's latest result, or empty when
	// none has been started for it.
	Review string
	// Rounds counts the reviews that found this work wanting.
	Rounds int
}

const routedColumns = `w.task, w.role, w.model, w.moved_up, w.reviews, w.review, w.rounds`

func scanRouted(row interface{ Scan(...any) error }) (RoutedWork, error) {
	var w RoutedWork
	err := row.Scan(&w.Task, &w.Role, &w.Model, &w.MovedUp, &w.Reviews, &w.Review, &w.Rounds)
	return w, err
}

// RouteWork records which kind of work a task is and which model took it,
// so that its outcome can move it to the right list or start its review.
func (s *Store) RouteWork(ctx context.Context, w RoutedWork) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO autopilot_work (task, role, model, moved_up, reviews) VALUES (?, ?, ?, ?, ?)`,
		w.Task, w.Role, w.Model, w.MovedUp, w.Reviews)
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
// yet dealt with, oldest first. A review is not among them: it moves to no
// other list.
func (s *Store) FailedWork(ctx context.Context) ([]RoutedWork, error) {
	return s.routed(ctx, "failed work", `t.state = ? AND w.role != 'review'`, string(TaskFailed))
}

// Unreviewed returns the features that reported a result no review has been
// started for, oldest first. Quick work and reviews are never reviewed.
func (s *Store) Unreviewed(ctx context.Context) ([]RoutedWork, error) {
	return s.routed(ctx, "unreviewed work",
		`t.state = ? AND w.role IN ('feature', 'hard') AND w.reviews = '' AND w.review = ''`, string(TaskCompleted))
}

// ReportedReviews returns the reviews Autopilot started that have reported
// and that it has not yet acted on, oldest first.
func (s *Store) ReportedReviews(ctx context.Context) ([]RoutedWork, error) {
	return s.routed(ctx, "reported reviews", `w.reviews != '' AND t.state IN (?, ?, ?)`,
		string(TaskCompleted), string(TaskFailed), string(TaskAwaitingInput))
}

// StartingReview stands in for a review's task while that task is being made.
const StartingReview = "starting"

// ClaimReview records that a review of a task's latest result is being
// started. It reports false when one already was, which is how two passes at
// once are kept from both starting one.
func (s *Store) ClaimReview(ctx context.Context, task string) (bool, error) {
	result, err := s.db.ExecContext(ctx, `UPDATE autopilot_work SET review = ? WHERE task = ? AND review = ''`, StartingReview, task)
	if err != nil {
		return false, fmt.Errorf("storage: claim review: %w", err)
	}
	changed, err := result.RowsAffected()
	return changed == 1, err
}

// ReleaseReviewClaims frees every review that was being started and never
// was: the app stopped between the claim and the review's task. It is for
// the app's start, before any pass runs, and returns how many were freed. The
// next pass then starts those reviews.
func (s *Store) ReleaseReviewClaims(ctx context.Context) (int64, error) {
	result, err := s.db.ExecContext(ctx, `UPDATE autopilot_work SET review = '' WHERE review = ?`, StartingReview)
	if err != nil {
		return 0, fmt.Errorf("storage: release review claims: %w", err)
	}
	return result.RowsAffected()
}

// SetReview records which task reviews a task's latest result. An empty
// review means none does, so that one can be started.
func (s *Store) SetReview(ctx context.Context, task, review string) error {
	if _, err := s.db.ExecContext(ctx, `UPDATE autopilot_work SET review = ? WHERE task = ?`, review, task); err != nil {
		return fmt.Errorf("storage: set review: %w", err)
	}
	return nil
}

// SendBack opens a task again after a review found its result wanting, all
// or nothing: the task is at work once more, the result that failed review
// is withdrawn from the inbox, and the task has one more failed review and
// no review of a result. Its worker's next report then stands in the inbox
// alone. It reports false, and changes nothing, for a task that is not
// completed.
func (s *Store) SendBack(ctx context.Context, task string) (bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, fmt.Errorf("storage: send back: %w", err)
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, `UPDATE tasks SET state = ? WHERE id = ? AND state = ?`, string(TaskRunning), task, string(TaskCompleted))
	if err != nil {
		return false, fmt.Errorf("storage: send back: %w", err)
	}
	if opened, err := result.RowsAffected(); err != nil || opened == 0 {
		return false, err
	}
	if err := withdraw(ctx, tx, task); err != nil {
		return false, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE autopilot_work SET rounds = rounds + 1, review = '' WHERE task = ?`, task); err != nil {
		return false, fmt.Errorf("storage: send back: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("storage: send back: %w", err)
	}
	return true, nil
}

// Withdraw takes the result of a task's current attempt out of the inbox,
// because a review found it wanting and other work takes its place.
func (s *Store) Withdraw(ctx context.Context, task string) error {
	return withdraw(ctx, s.db, task)
}

func withdraw(ctx context.Context, db interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}, task string) error {
	_, err := db.ExecContext(ctx,
		`DELETE FROM inbox WHERE task = ? AND kind = ? AND attempt = (SELECT attempt FROM tasks WHERE id = ?)`, task, string(Result), task)
	if err != nil {
		return fmt.Errorf("storage: withdraw the result of task %s: %w", task, err)
	}
	return nil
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
