package storage

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/AMohamed0/relay/internal/events"
)

// ParkedSessions returns the set of session IDs whose work is currently held
// by another session, matching Work(ctx, id).Holder != "" && != id.
func (s *Store) ParkedSessions(ctx context.Context) (map[string]bool, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT s.id
		 FROM sessions s
		 LEFT JOIN attempts a ON a.session = s.id
		 LEFT JOIN tasks t ON t.id = a.task
		 LEFT JOIN attempts cur ON cur.id = t.attempt
		 LEFT JOIN assignments n ON n.session = s.id
		 LEFT JOIN holders h ON h.work = COALESCE(n.work, s.id)
		 WHERE CASE
		     WHEN a.task IS NOT NULL THEN COALESCE(cur.session, '')
		     ELSE COALESCE(h.session, COALESCE(n.work, s.id))
		 END NOT IN ('', s.id)`)
	if err != nil {
		return nil, fmt.Errorf("storage: parked sessions: %w", err)
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("storage: parked sessions: %w", err)
		}
		out[id] = true
	}
	return out, rows.Err()
}

// AllSessionSpent returns each session's total recorded usage in one pass,
// matching SessionSpent for every session that has recorded usage.
func (s *Store) AllSessionSpent(ctx context.Context) (map[string]Spent, error) {
	rows, err := s.db.QueryContext(ctx,
		`WITH turns AS (
			SELECT relay_session, session, input_tokens, output_tokens, cost_usd,
				input_before - SUM(input_tokens) OVER earlier + input_tokens AS input_missed,
				output_before - SUM(output_tokens) OVER earlier + output_tokens AS output_missed,
				cost_before - SUM(cost_usd) OVER earlier + cost_usd AS cost_missed
			FROM events WHERE `+spentRows+`
			WINDOW earlier AS (PARTITION BY relay_session, session ORDER BY id)
		), conversations AS (
			SELECT relay_session,
				SUM(input_tokens) + MAX(0, MAX(input_missed)) AS input,
				SUM(output_tokens) + MAX(0, MAX(output_missed)) AS output,
				SUM(cost_usd) + MAX(0, MAX(cost_missed)) AS cost,
				SUM(CASE WHEN cost_usd = 0 THEN input_tokens ELSE 0 END) + MAX(0, MAX(input_missed)) AS unpriced_in,
				SUM(CASE WHEN cost_usd = 0 THEN output_tokens ELSE 0 END) + MAX(0, MAX(output_missed)) AS unpriced_out,
				COUNT(*) AS turns
			FROM turns GROUP BY relay_session, session
		)
		SELECT relay_session,
			COALESCE(SUM(input), 0), COALESCE(SUM(output), 0), COALESCE(SUM(cost), 0),
			COALESCE(SUM(turns), 0), COALESCE(SUM(unpriced_in), 0), COALESCE(SUM(unpriced_out), 0)
		FROM conversations
		GROUP BY relay_session`)
	if err != nil {
		return nil, fmt.Errorf("storage: all session spent: %w", err)
	}
	defer rows.Close()
	out := map[string]Spent{}
	for rows.Next() {
		var one Spent
		if err := rows.Scan(&one.Session, &one.InputTokens, &one.OutputTokens, &one.CostUSD, &one.Turns, &one.UnpricedInput, &one.UnpricedOutput); err != nil {
			return nil, fmt.Errorf("storage: all session spent: %w", err)
		}
		out[one.Session] = one
	}
	return out, rows.Err()
}

// LatestEvents returns the newest event filed under each Relay session in one
// pass, keyed by relay_session.
func (s *Store) LatestEvents(ctx context.Context) (map[string]Stored, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT e.id, e.relay_session, e.provider, e.session, e.kind, e.digest, e.turn,
		        e.tool, e.tool_use, e.detail, e.result, e.helper, e.received_ms
		 FROM events e
		 JOIN (SELECT MAX(id) AS max_id FROM events GROUP BY relay_session) m
		   ON e.id = m.max_id`)
	if err != nil {
		return nil, fmt.Errorf("storage: latest events: %w", err)
	}
	defer rows.Close()
	out := map[string]Stored{}
	for rows.Next() {
		var item Stored
		var kind string
		var received int64
		if err := rows.Scan(&item.ID, &item.RelaySession, &item.Provider, &item.Session, &kind, &item.Digest, &item.Turn,
			&item.Tool, &item.ToolUse, &item.Detail, &item.Result, &item.Helper, &received); err != nil {
			return nil, fmt.Errorf("storage: latest events: %w", err)
		}
		item.Kind = events.Kind(kind)
		item.Received = time.UnixMilli(received)
		out[item.RelaySession] = item
	}
	return out, rows.Err()
}

// SessionDelegation is the task and worktree ownership metadata for one session.
type SessionDelegation struct {
	Parent   string
	Task     string
	Worktree string
	Branch   string
	Copied   bool
}

// AllSessionDelegations loads delegation and worktree metadata for every
// session in two queries, matching WorkerAttempt + Task + Worktree and
// SessionWorktree precedence.
func (s *Store) AllSessionDelegations(ctx context.Context) (map[string]SessionDelegation, error) {
	out := map[string]SessionDelegation{}
	workers := map[string]bool{}

	rows, err := s.db.QueryContext(ctx,
		`SELECT a.session, t.parent, t.id, COALESCE(w.path, ''), COALESCE(w.branch, '')
		 FROM attempts a
		 JOIN tasks t ON t.id = a.task
		 LEFT JOIN worktrees w ON w.path = t.worktree AND t.worktree != ''`)
	if err != nil {
		return nil, fmt.Errorf("storage: all session delegations: %w", err)
	}
	for rows.Next() {
		var sessionID string
		var d SessionDelegation
		if err := rows.Scan(&sessionID, &d.Parent, &d.Task, &d.Worktree, &d.Branch); err != nil {
			rows.Close()
			return nil, fmt.Errorf("storage: all session delegations: %w", err)
		}
		workers[sessionID] = true
		out[sessionID] = d
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, fmt.Errorf("storage: all session delegations: %w", err)
	}
	rows.Close()

	// Standalone session worktrees: writer takes precedence over made_for,
	// matching SessionWorktree's UNION ALL order.
	wtRows, err := s.db.QueryContext(ctx,
		`SELECT path, branch, writer, made_for, copied_from FROM worktrees`)
	if err != nil {
		return nil, fmt.Errorf("storage: all session worktrees: %w", err)
	}
	defer wtRows.Close()
	type wtRow struct {
		path, branch, writer, madeFor string
		copied                        bool
	}
	var trees []wtRow
	for wtRows.Next() {
		var r wtRow
		var copyFrom string
		if err := wtRows.Scan(&r.path, &r.branch, &r.writer, &r.madeFor, &copyFrom); err != nil {
			return nil, fmt.Errorf("storage: all session worktrees: %w", err)
		}
		r.copied = copyFrom != ""
		trees = append(trees, r)
	}
	if err := wtRows.Err(); err != nil {
		return nil, fmt.Errorf("storage: all session worktrees: %w", err)
	}
	for _, r := range trees {
		if r.writer == "" || workers[r.writer] {
			continue
		}
		if _, exists := out[r.writer]; !exists {
			out[r.writer] = SessionDelegation{Worktree: r.path, Branch: r.branch, Copied: r.copied}
		}
	}
	for _, r := range trees {
		if r.madeFor == "" || workers[r.madeFor] {
			continue
		}
		if _, exists := out[r.madeFor]; !exists {
			out[r.madeFor] = SessionDelegation{Worktree: r.path, Branch: r.branch, Copied: r.copied}
		}
	}
	return out, nil
}

// GoalCheckWithChecker pairs a goal check with its checker session ID, if any.
type GoalCheckWithChecker struct {
	GoalCheck
	Checker string
}

// AllGoalChecks returns every goal check together with its checker session in
// one query, keyed by session ID.
func (s *Store) AllGoalChecks(ctx context.Context) (map[string]GoalCheckWithChecker, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT g.session, g.goal, g.goal_key, g.since, g.state, g.by_turn, g.task, g.model, g.report, g.told, g.created_ms, g.updated_ms,
		        COALESCE(a.session, '')
		 FROM goal_checks g
		 LEFT JOIN tasks t ON t.id = g.task AND g.task != ''
		 LEFT JOIN attempts a ON a.id = t.attempt`)
	if err != nil {
		return nil, fmt.Errorf("storage: all goal checks: %w", err)
	}
	defer rows.Close()
	out := map[string]GoalCheckWithChecker{}
	for rows.Next() {
		var item GoalCheckWithChecker
		var created, updated int64
		if err := rows.Scan(&item.Session, &item.Goal, &item.Key, &item.Since, &item.State, &item.ByTurn, &item.Task, &item.Model, &item.Report, &item.Told, &created, &updated, &item.Checker); err != nil {
			return nil, fmt.Errorf("storage: all goal checks: %w", err)
		}
		item.Created, item.Updated = time.UnixMilli(created), time.UnixMilli(updated)
		out[item.Session] = item
	}
	return out, rows.Err()
}

// SessionResult is the latest non-empty closing message of one active session.
type SessionResult struct {
	Session string
	Result  string
	At      time.Time
}

// ActiveLastResults returns the latest non-empty turn result for every
// non-ended, non-archived session, ordered like Sessions().
func (s *Store) ActiveLastResults(ctx context.Context) ([]SessionResult, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT e.relay_session, e.result, e.received_ms
		 FROM events e
		 JOIN (
			SELECT ev.relay_session, MAX(ev.id) AS max_id
			FROM events ev
			JOIN sessions s ON s.id = ev.relay_session
			WHERE s.ended_ms IS NULL AND s.archived_ms IS NULL AND ev.result <> ''
			GROUP BY ev.relay_session
		 ) m ON e.id = m.max_id
		 JOIN sessions s ON s.id = e.relay_session
		 ORDER BY s.created_ms, s.id`)
	if err != nil {
		return nil, fmt.Errorf("storage: active last results: %w", err)
	}
	defer rows.Close()
	out := []SessionResult{}
	for rows.Next() {
		var r SessionResult
		var at int64
		if err := rows.Scan(&r.Session, &r.Result, &at); err != nil {
			return nil, fmt.Errorf("storage: active last results: %w", err)
		}
		r.At = time.UnixMilli(at)
		out = append(out, r)
	}
	return out, rows.Err()
}

// DelegatedTask pairs a delegated task with its current attempt's session and state.
type DelegatedTask struct {
	Task
	Worker       string
	AttemptState AttemptState
}

// DelegatedWithAttempts returns the tasks one session delegated together with
// each task's current attempt details, oldest first.
func (s *Store) DelegatedWithAttempts(ctx context.Context, parent string) ([]DelegatedTask, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT t.id, t.workspace, t.parent, t.provider, t.text, t.criteria, t.worktree, t.state, t.attempt, t.created_ms, t.parent_delivered_ms, t.unattended,
		        a.session, a.state
		 FROM tasks t
		 JOIN attempts a ON a.id = t.attempt
		 WHERE t.parent = ?
		 ORDER BY t.created_ms, t.id`, parent)
	if err != nil {
		return nil, fmt.Errorf("storage: delegated tasks of %s: %w", parent, err)
	}
	defer rows.Close()
	out := []DelegatedTask{}
	for rows.Next() {
		var d DelegatedTask
		var state, attemptState string
		var created int64
		var delivered sql.NullInt64
		if err := rows.Scan(&d.ID, &d.Workspace, &d.Parent, &d.Provider, &d.Text, &d.Criteria, &d.Worktree, &state, &d.Attempt, &created, &delivered, &d.Unattended, &d.Worker, &attemptState); err != nil {
			return nil, fmt.Errorf("storage: delegated tasks of %s: %w", parent, err)
		}
		d.State, d.AttemptState, d.Created = TaskState(state), AttemptState(attemptState), time.UnixMilli(created)
		if delivered.Valid {
			d.ParentDelivered = time.UnixMilli(delivered.Int64)
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// InboxDetail is one listed inbox item joined with its task and worker session.
type InboxDetail struct {
	InboxItem
	TaskText string
	Provider string
	Parent   string
	Worker   string
	Retry    bool
}

// InboxDetails returns every inbox item that is either not cleared or is a
// retryable failure, newest first, joined with its task and worker session.
func (s *Store) InboxDetails(ctx context.Context) ([]InboxDetail, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT i.id, i.task, i.attempt, i.kind, i.text, i.created_ms, i.read_ms, i.cleared_ms,
		        t.text, t.provider, t.parent, t.state, t.attempt,
		        a.session
		 FROM inbox i
		 JOIN tasks t ON t.id = i.task
		 JOIN attempts a ON a.id = i.attempt
		 WHERE i.cleared_ms IS NULL
		    OR (i.kind = ? AND t.state = ? AND t.attempt = i.attempt)
		 ORDER BY i.created_ms DESC, i.id DESC`,
		string(Failure), string(TaskFailed))
	if err != nil {
		return nil, fmt.Errorf("storage: inbox details: %w", err)
	}
	defer rows.Close()
	out := []InboxDetail{}
	for rows.Next() {
		var d InboxDetail
		var kind, taskState, currentAttempt string
		var created int64
		var read, cleared sql.NullInt64
		if err := rows.Scan(&d.ID, &d.Task, &d.Attempt, &kind, &d.Text, &created, &read, &cleared,
			&d.TaskText, &d.Provider, &d.Parent, &taskState, &currentAttempt, &d.Worker); err != nil {
			return nil, fmt.Errorf("storage: inbox details: %w", err)
		}
		d.Kind, d.Created = ReportKind(kind), time.UnixMilli(created)
		if read.Valid {
			d.Read = time.UnixMilli(read.Int64)
		}
		if cleared.Valid {
			d.Cleared = time.UnixMilli(cleared.Int64)
		}
		d.Retry = d.Kind == Failure && TaskState(taskState) == TaskFailed && currentAttempt == d.Attempt
		out = append(out, d)
	}
	return out, rows.Err()
}
