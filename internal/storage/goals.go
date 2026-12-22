package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/AMohamed0/relay/internal/events"
)

// GoalCheck is the one check of a session's goal by another model that the
// person asked for when they set it.
type GoalCheck struct {
	Session string
	// Goal is what the person wrote, and Since the commit their folder was
	// at when they did, or empty where Git could not say.
	Goal  string
	Key   string
	Since string
	State GoalState
	// ByTurn means the session has no goal of its own to meet: it took over
	// work with a goal, and its next finished turn is the end of it.
	ByTurn bool
	// Task is the check's own task, and Model the routing's name for the
	// model that has it, once it was started.
	Task  string
	Model string
	// Report is what the checking model said or, when nothing was checked, why.
	Report string
	// Told means the session was sent the report.
	Told    bool
	Created time.Time
	Updated time.Time
}

// GoalState is where a goal's check stands.
type GoalState string

const (
	// GoalOpen means the session still works towards the goal.
	GoalOpen GoalState = "open"
	// GoalReached means the session says it is there, and the check is due.
	GoalReached GoalState = "reached"
	// GoalStarting means the check is being started.
	GoalStarting GoalState = "starting"
	// GoalChecking means another model is checking.
	GoalChecking GoalState = "checking"
	// GoalMet means the check found nothing missing.
	GoalMet GoalState = "met"
	// GoalMissing means the check found something missing.
	GoalMissing GoalState = "missing"
	// GoalUnchecked means no model could say.
	GoalUnchecked GoalState = "unchecked"
)

// Due reports whether a finished goal still waits for its check's outcome.
func (g GoalState) Due() bool {
	return g == GoalReached || g == GoalStarting || g == GoalChecking
}

const goalColumns = `session, goal, goal_key, since, state, by_turn, task, model, report, told, created_ms, updated_ms`

func scanGoalCheck(row interface{ Scan(...any) error }) (GoalCheck, error) {
	var g GoalCheck
	var created, updated int64
	if err := row.Scan(&g.Session, &g.Goal, &g.Key, &g.Since, &g.State, &g.ByTurn, &g.Task, &g.Model, &g.Report, &g.Told, &created, &updated); err != nil {
		return GoalCheck{}, err
	}
	g.Created, g.Updated = time.UnixMilli(created), time.UnixMilli(updated)
	return g, nil
}

// KeepGoal keeps that a session's goal is to be checked once it is met. It
// replaces what was kept about the goal before.
func (s *Store) KeepGoal(ctx context.Context, g GoalCheck) error {
	if _, err := s.db.ExecContext(ctx,
		`INSERT OR REPLACE INTO goal_checks (`+goalColumns+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		g.Session, g.Goal, g.Key, g.Since, string(g.State), g.ByTurn, g.Task, g.Model, g.Report, g.Told, g.Created.UnixMilli(), g.Updated.UnixMilli()); err != nil {
		return fmt.Errorf("storage: keep goal: %w", err)
	}
	return nil
}

func (s *Store) acceptGoal(ctx context.Context, session string, goal events.GoalChange, at time.Time) error {
	switch {
	case goal.Objective == "":
		return s.ForgetGoal(ctx, session)
	case goal.Check:
		return s.KeepGoal(ctx, GoalCheck{Session: session, Goal: goal.Objective, Key: goal.Key, Since: goal.Since, State: GoalOpen, Created: at, Updated: at})
	case goal.Edit:
		return s.rewordGoal(ctx, session, goal, at)
	default:
		return s.ForgetGoal(ctx, session)
	}
}

// rewordGoal changes the words of a goal the session still works towards.
func (s *Store) rewordGoal(ctx context.Context, session string, goal events.GoalChange, at time.Time) error {
	if _, err := s.db.ExecContext(ctx, `UPDATE goal_checks SET goal = ?, goal_key = ?, updated_ms = ? WHERE session = ? AND state = ?`,
		goal.Objective, goal.Key, at.UnixMilli(), session, string(GoalOpen)); err != nil {
		return fmt.Errorf("storage: reword goal: %w", err)
	}
	return nil
}

// ForgetGoal drops what is kept about a session's goal: nothing is checked
// any more, and an outcome is no longer shown.
func (s *Store) ForgetGoal(ctx context.Context, session string) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM goal_checks WHERE session = ?`, session); err != nil {
		return fmt.Errorf("storage: forget goal: %w", err)
	}
	return nil
}

// GoalCheck returns what is kept about a session's goal, or ErrNotFound when
// the person asked for no check.
func (s *Store) GoalCheck(ctx context.Context, session string) (GoalCheck, error) {
	g, err := scanGoalCheck(s.db.QueryRowContext(ctx, `SELECT `+goalColumns+` FROM goal_checks WHERE session = ?`, session))
	if errors.Is(err, sql.ErrNoRows) {
		return GoalCheck{}, fmt.Errorf("storage: goal check of %s: %w", session, ErrNotFound)
	}
	if err != nil {
		return GoalCheck{}, fmt.Errorf("storage: goal check of %s: %w", session, err)
	}
	return g, nil
}

// DueGoals returns the finished goals that wait for a check or its outcome,
// oldest first.
func (s *Store) DueGoals(ctx context.Context) ([]GoalCheck, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+goalColumns+` FROM goal_checks WHERE state IN (?, ?) ORDER BY updated_ms, session`, string(GoalReached), string(GoalChecking))
	if err != nil {
		return nil, fmt.Errorf("storage: due goals: %w", err)
	}
	defer rows.Close()
	var out []GoalCheck
	for rows.Next() {
		g, err := scanGoalCheck(rows)
		if err != nil {
			return nil, fmt.Errorf("storage: due goals: %w", err)
		}
		out = append(out, g)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("storage: due goals: %w", err)
	}
	return out, nil
}

// ClaimGoal claims the check of a finished goal, so that it is started once.
// It returns false when it was started already or is no longer wanted.
func (s *Store) ClaimGoal(ctx context.Context, session string, at time.Time) (bool, error) {
	result, err := s.db.ExecContext(ctx, `UPDATE goal_checks SET state = ?, updated_ms = ? WHERE session = ? AND state = ?`,
		string(GoalStarting), at.UnixMilli(), session, string(GoalReached))
	if err != nil {
		return false, fmt.Errorf("storage: claim goal: %w", err)
	}
	changed, err := result.RowsAffected()
	return changed == 1, err
}

// SetGoalTask records the task that carries a claimed check out, and its model.
func (s *Store) SetGoalTask(ctx context.Context, session, task, model string, at time.Time) error {
	if _, err := s.db.ExecContext(ctx, `UPDATE goal_checks SET state = ?, task = ?, model = ?, updated_ms = ? WHERE session = ? AND state = ?`,
		string(GoalChecking), task, model, at.UnixMilli(), session, string(GoalStarting)); err != nil {
		return fmt.Errorf("storage: set goal task: %w", err)
	}
	return nil
}

// FinishGoal records how the check a task carried out ended. An empty task
// means none was started. It returns false when the goal has changed or was
// dropped since, and the outcome is about nothing that is shown.
func (s *Store) FinishGoal(ctx context.Context, session, task string, state GoalState, report string, at time.Time) (bool, error) {
	result, err := s.db.ExecContext(ctx, `UPDATE goal_checks SET state = ?, report = ?, updated_ms = ? WHERE session = ? AND task = ? AND state IN (?, ?, ?)`,
		string(state), report, at.UnixMilli(), session, task, string(GoalReached), string(GoalStarting), string(GoalChecking))
	if err != nil {
		return false, fmt.Errorf("storage: finish goal: %w", err)
	}
	changed, err := result.RowsAffected()
	return changed == 1, err
}

// GoalUnfinished is said of a goal whose session stopped short of it.
const GoalUnfinished = "The session stopped before it finished, so nothing was checked."

// SettleGoal commits the verdict and the optional follow-up with the work
// claim. An occupied prompt leaves everything retryable. Obsolete work can
// settle, but cannot write to a replacement goal or send it a message.
func (s *Store) SettleGoal(ctx context.Context, session, task string, state GoalState, report, prompt string, at time.Time) (bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var id string
	err = tx.QueryRowContext(ctx, `UPDATE autopilot_work SET settled = 1
		WHERE task = ? AND gate_session = ? AND gate_kind = ? AND settled = 0 RETURNING task`, task, session, GateGoal).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("storage: settle goal work: %w", err)
	}
	err = tx.QueryRowContext(ctx, `UPDATE goal_checks SET state = ?, report = ?, told = ?, updated_ms = ?
		WHERE session = ? AND task = ? AND state = ? RETURNING session`, state, report, prompt != "", at.UnixMilli(), session, task, GoalChecking).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return false, tx.Commit()
	}
	if err != nil {
		return false, fmt.Errorf("storage: settle goal verdict: %w", err)
	}
	if prompt != "" {
		err = tx.QueryRowContext(ctx, `UPDATE sessions SET prompt = ? WHERE id = ? AND prompt = '' AND ended_ms IS NULL RETURNING id`, prompt, session).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			return false, nil
		}
		if err != nil {
			return false, fmt.Errorf("storage: enqueue goal report: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	return true, nil
}

// ReleaseGoalClaims settles checks that were being started when the app
// stopped. One whose task was made is followed. Any other is not started
// again, because it cannot be told whether it already used allowance.
func (s *Store) ReleaseGoalClaims(ctx context.Context, at time.Time) error {
	for _, change := range []struct {
		query string
		args  []any
	}{
		{`UPDATE goal_checks SET state = ?1, updated_ms = ?2, (task, model) = (
			SELECT w.task, w.model FROM autopilot_work w WHERE w.gate_session = goal_checks.session AND w.gate_kind = ?3 AND w.settled = 0)
		  WHERE state = ?4 AND EXISTS (
			SELECT 1 FROM autopilot_work w WHERE w.gate_session = goal_checks.session AND w.gate_kind = ?3 AND w.settled = 0)`,
			[]any{string(GoalChecking), at.UnixMilli(), GateGoal, string(GoalStarting)}},
		{`UPDATE goal_checks SET state = ?, report = ?, updated_ms = ? WHERE state = ?`,
			[]any{string(GoalUnchecked), "Relay closed while the check was starting, so nothing was checked.", at.UnixMilli(), string(GoalStarting)}},
	} {
		if _, err := s.db.ExecContext(ctx, change.query, change.args...); err != nil {
			return fmt.Errorf("storage: release goal claims: %w", err)
		}
	}
	return nil
}

// followGoal keeps a goal's check in step with what its session reports, in
// the same transaction, so that no reader sees the session finished without
// also seeing that its goal still has to be checked.
func followGoal(ctx context.Context, tx *sql.Tx, session string, e events.Event, at time.Time) error {
	var err error
	switch e.Kind {
	case events.GoalEnded:
		_, err = tx.ExecContext(ctx, `UPDATE goal_checks SET state = ?, updated_ms = ? WHERE session = ? AND state = ? AND NOT by_turn AND goal = ? AND goal != '' AND (goal_key = '' OR goal_key = ?)`,
			string(GoalReached), at.UnixMilli(), session, string(GoalOpen), e.Goal.Objective, e.Goal.Key)
	case events.TurnEnded:
		_, err = tx.ExecContext(ctx, `UPDATE goal_checks SET state = ?, updated_ms = ? WHERE session = ? AND state = ? AND by_turn`,
			string(GoalReached), at.UnixMilli(), session, string(GoalOpen))
	case events.TurnFailed, events.Interrupted:
		_, err = tx.ExecContext(ctx, `UPDATE goal_checks SET state = ?, report = ?, updated_ms = ? WHERE session = ? AND state = ?`,
			string(GoalUnchecked), GoalUnfinished, at.UnixMilli(), session, string(GoalReached))
	}
	return err
}
