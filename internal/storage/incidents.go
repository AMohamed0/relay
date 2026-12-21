package storage

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/AMohamed0/relay/internal/events"
)

// IncidentKind names why Relay raised an Inbox incident.
type IncidentKind string

const (
	IncidentWorkerExit         IncidentKind = "worker_exit"
	IncidentQuotaExhausted     IncidentKind = "quota_exhausted"
	IncidentPRFailing          IncidentKind = "pr_failing"
	IncidentPRChangesRequested IncidentKind = "pr_changes_requested"
	IncidentPRPassing          IncidentKind = "pr_passing"
	IncidentPRMerged           IncidentKind = "pr_merged"
	IncidentPRClosed           IncidentKind = "pr_closed"
	IncidentRecoveryStopped    IncidentKind = "recovery_stopped"
	// IncidentFolderKept says a merged pull request's folder was left where
	// it is, because it holds work the pull request does not.
	IncidentFolderKept IncidentKind = "folder_kept"
)

// IncidentStatus tracks whether an incident still needs attention.
type IncidentStatus string

const (
	IncidentOpen      IncidentStatus = "open"
	IncidentResolved  IncidentStatus = "resolved"
	IncidentDismissed IncidentStatus = "dismissed"
)

// Incident is a durable, deduplicated recovery or PR event surfaced in Inbox.
// Key gives every incident a stable identity across reconnects and restarts.
type Incident struct {
	ID                   string
	Key                  string
	Workspace            string
	Task                 string
	Session              string
	Kind                 IncidentKind
	Status               IncidentStatus
	Title                string
	Detail               string
	Checkpoint           int
	UncertainSideEffects bool
	PRRepo               string
	PRNumber             int
	PRHead               string
	PRURL                string
	Attempts             int
	HandoffTried         bool
	NextRetry            time.Time
	LastError            string
	Created              time.Time
	Updated              time.Time
	Read                 time.Time
	// Cleared is when the person cleared the incident from the Inbox list.
	Cleared time.Time
}

// incidentColumns are the columns an incident is recorded with, and
// listedColumns those it is read back with.
const incidentColumns = `id, key, workspace, task, session, kind, status, title, detail, checkpoint,
	uncertain_side_effects, pr_repo, pr_number, pr_head, pr_url, attempts, handoff_tried,
	next_retry_ms, last_error, created_ms, updated_ms, read_ms`

const listedColumns = incidentColumns + `, cleared_ms`

func scanIncident(row interface{ Scan(...any) error }) (Incident, error) {
	var inc Incident
	var kind, status string
	var nextRetry, created, updated int64
	var read, cleared sql.NullInt64
	if err := row.Scan(
		&inc.ID, &inc.Key, &inc.Workspace, &inc.Task, &inc.Session, &kind, &status,
		&inc.Title, &inc.Detail, &inc.Checkpoint, &inc.UncertainSideEffects,
		&inc.PRRepo, &inc.PRNumber, &inc.PRHead, &inc.PRURL,
		&inc.Attempts, &inc.HandoffTried, &nextRetry, &inc.LastError,
		&created, &updated, &read, &cleared,
	); err != nil {
		return Incident{}, err
	}
	inc.Kind = IncidentKind(kind)
	inc.Status = IncidentStatus(status)
	if nextRetry > 0 {
		inc.NextRetry = time.UnixMilli(nextRetry)
	}
	inc.Created = time.UnixMilli(created)
	inc.Updated = time.UnixMilli(updated)
	if read.Valid {
		inc.Read = time.UnixMilli(read.Int64)
	}
	if cleared.Valid {
		inc.Cleared = time.UnixMilli(cleared.Int64)
	}
	return inc, nil
}

func newIncidentID() (string, error) {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

// RecordIncident inserts an incident once per deterministic Key. If an incident
// with the same Key already exists, it returns the stored incident with created=false.
func (s *Store) RecordIncident(ctx context.Context, inc Incident) (Incident, bool, error) {
	if strings.TrimSpace(inc.Key) == "" {
		return Incident{}, false, errors.New("storage: incident key is required")
	}
	if inc.ID == "" {
		id, err := newIncidentID()
		if err != nil {
			return Incident{}, false, fmt.Errorf("storage: incident id: %w", err)
		}
		inc.ID = id
	}
	if inc.Status == "" {
		inc.Status = IncidentOpen
	}
	now := time.Now()
	if inc.Created.IsZero() {
		inc.Created = now
	}
	if inc.Updated.IsZero() {
		inc.Updated = inc.Created
	}
	var nextRetry int64
	if !inc.NextRetry.IsZero() {
		nextRetry = inc.NextRetry.UnixMilli()
	}
	var read any
	if !inc.Read.IsZero() {
		read = inc.Read.UnixMilli()
	}
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO incidents (`+incidentColumns+`)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT (key) DO NOTHING`,
		inc.ID, inc.Key, inc.Workspace, inc.Task, inc.Session, string(inc.Kind), string(inc.Status),
		inc.Title, inc.Detail, inc.Checkpoint, inc.UncertainSideEffects,
		inc.PRRepo, inc.PRNumber, inc.PRHead, inc.PRURL,
		inc.Attempts, inc.HandoffTried, nextRetry, inc.LastError,
		inc.Created.UnixMilli(), inc.Updated.UnixMilli(), read,
	)
	if err != nil {
		return Incident{}, false, fmt.Errorf("storage: record incident: %w", err)
	}
	rows, err := res.RowsAffected()
	if err != nil {
		return Incident{}, false, fmt.Errorf("storage: record incident: %w", err)
	}
	stored, err := s.IncidentByKey(ctx, inc.Key)
	if err != nil {
		return Incident{}, false, err
	}
	return stored, rows > 0, nil
}

// Incident returns one incident by ID.
func (s *Store) Incident(ctx context.Context, id string) (Incident, error) {
	inc, err := scanIncident(s.db.QueryRowContext(ctx, `SELECT `+listedColumns+` FROM incidents WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Incident{}, fmt.Errorf("storage: incident %s: %w", id, ErrNotFound)
	}
	if err != nil {
		return Incident{}, fmt.Errorf("storage: incident: %w", err)
	}
	return inc, nil
}

// IncidentByKey returns one incident by its deterministic deduplication key.
func (s *Store) IncidentByKey(ctx context.Context, key string) (Incident, error) {
	inc, err := scanIncident(s.db.QueryRowContext(ctx, `SELECT `+listedColumns+` FROM incidents WHERE key = ?`, key))
	if errors.Is(err, sql.ErrNoRows) {
		return Incident{}, fmt.Errorf("storage: incident %s: %w", key, ErrNotFound)
	}
	if err != nil {
		return Incident{}, fmt.Errorf("storage: incident by key: %w", err)
	}
	return inc, nil
}

// Incidents returns stored incidents newest first. Empty status returns all.
func (s *Store) Incidents(ctx context.Context, status IncidentStatus) ([]Incident, error) {
	var (
		rows *sql.Rows
		err  error
	)
	if status == "" {
		rows, err = s.db.QueryContext(ctx, `SELECT `+listedColumns+` FROM incidents ORDER BY created_ms DESC, id DESC`)
	} else {
		rows, err = s.db.QueryContext(ctx, `SELECT `+listedColumns+` FROM incidents WHERE status = ? ORDER BY created_ms DESC, id DESC`, string(status))
	}
	if err != nil {
		return nil, fmt.Errorf("storage: incidents: %w", err)
	}
	defer rows.Close()
	out := []Incident{}
	for rows.Next() {
		inc, err := scanIncident(rows)
		if err != nil {
			return nil, fmt.Errorf("storage: incidents: %w", err)
		}
		out = append(out, inc)
	}
	return out, rows.Err()
}

// UpdateIncidentRecovery persists recovery attempts, handoff state, backoff
// deadline, last error and status so limits survive Relay restarts.
func (s *Store) UpdateIncidentRecovery(ctx context.Context, id string, attempts int, handoffTried bool, nextRetry time.Time, lastErr string, status IncidentStatus, now time.Time) error {
	var retryMS int64
	if !nextRetry.IsZero() {
		retryMS = nextRetry.UnixMilli()
	}
	if now.IsZero() {
		now = time.Now()
	}
	res, err := s.db.ExecContext(ctx,
		`UPDATE incidents SET attempts = ?, handoff_tried = ?, next_retry_ms = ?, last_error = ?, status = ?, updated_ms = ? WHERE id = ?`,
		attempts, handoffTried, retryMS, lastErr, string(status), now.UnixMilli(), id)
	if err != nil {
		return fmt.Errorf("storage: update incident recovery: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("storage: incident %s: %w", id, ErrNotFound)
	}
	return nil
}

// ResolveIncident marks an incident resolved.
func (s *Store) ResolveIncident(ctx context.Context, id string, now time.Time) error {
	if now.IsZero() {
		now = time.Now()
	}
	_, err := s.db.ExecContext(ctx, `UPDATE incidents SET status = ?, next_retry_ms = 0, updated_ms = ? WHERE id = ?`,
		string(IncidentResolved), now.UnixMilli(), id)
	if err != nil {
		return fmt.Errorf("storage: resolve incident: %w", err)
	}
	return nil
}

// ResolveOwnerIncidents marks open incidents of the given kinds resolved for
// a task, or for a session's own work outside any task.
func (s *Store) ResolveOwnerIncidents(ctx context.Context, owner string, kinds []IncidentKind, now time.Time) error {
	if owner == "" || len(kinds) == 0 {
		return nil
	}
	if now.IsZero() {
		now = time.Now()
	}
	encoded, err := json.Marshal(kinds)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx,
		`UPDATE incidents SET status = ?, next_retry_ms = 0, updated_ms = ? WHERE (task = ? OR (task = '' AND session = ?)) AND status = ? AND kind IN (SELECT value FROM json_each(?))`,
		IncidentResolved, now.UnixMilli(), owner, owner, IncidentOpen, string(encoded))
	if err != nil {
		return fmt.Errorf("storage: resolve incidents: %w", err)
	}
	return nil
}

// MarkIncidentRead marks one incident as read.
func (s *Store) MarkIncidentRead(ctx context.Context, id string, at time.Time) error {
	if at.IsZero() {
		at = time.Now()
	}
	_, err := s.db.ExecContext(ctx, `UPDATE incidents SET read_ms = COALESCE(read_ms, ?) WHERE id = ?`, at.UnixMilli(), id)
	if err != nil {
		return fmt.Errorf("storage: mark incident read: %w", err)
	}
	return nil
}

// MarkAllIncidentsRead marks every unread incident as read.
func (s *Store) MarkAllIncidentsRead(ctx context.Context, at time.Time) error {
	if at.IsZero() {
		at = time.Now()
	}
	_, err := s.db.ExecContext(ctx, `UPDATE incidents SET read_ms = ? WHERE read_ms IS NULL`, at.UnixMilli())
	if err != nil {
		return fmt.Errorf("storage: mark all incidents read: %w", err)
	}
	return nil
}

// NextIncidentRetry returns the earliest scheduled recovery backoff time among
// open incidents, or zero if none are waiting on backoff.
func (s *Store) NextIncidentRetry(ctx context.Context) (time.Time, error) {
	var next sql.NullInt64
	err := s.db.QueryRowContext(ctx,
		`SELECT MIN(next_retry_ms) FROM incidents WHERE status = ? AND next_retry_ms > 0`,
		string(IncidentOpen)).Scan(&next)
	if err != nil {
		return time.Time{}, fmt.Errorf("storage: next incident retry: %w", err)
	}
	if !next.Valid || next.Int64 <= 0 {
		return time.Time{}, nil
	}
	return time.UnixMilli(next.Int64), nil
}

// ActiveTasks returns all tasks that have not completed or failed yet.
func (s *Store) ActiveTasks(ctx context.Context) ([]Task, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+taskColumns+` FROM tasks WHERE state IN (?, ?, ?) ORDER BY created_ms, id`,
		string(TaskQueued), string(TaskRunning), string(TaskAwaitingInput))
	if err != nil {
		return nil, fmt.Errorf("storage: active tasks: %w", err)
	}
	defer rows.Close()
	out := []Task{}
	for rows.Next() {
		t, err := scanTask(rows)
		if err != nil {
			return nil, fmt.Errorf("storage: active tasks: %w", err)
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// RecentSessionEvents returns up to limit newest events recorded for a Relay session.
func (s *Store) RecentSessionEvents(ctx context.Context, session string, limit int) ([]events.Event, error) {
	if limit <= 0 {
		limit = 20
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT provider, session, kind, digest, turn, tool, tool_use, detail, result, helper
		 FROM events WHERE relay_session = ? ORDER BY id DESC LIMIT ?`, session, limit)
	if err != nil {
		return nil, fmt.Errorf("storage: recent events: %w", err)
	}
	defer rows.Close()
	out := []events.Event{}
	for rows.Next() {
		var ev events.Event
		var kind string
		if err := rows.Scan(&ev.Provider, &ev.Session, &kind, &ev.Digest, &ev.Turn, &ev.Tool, &ev.ToolUse, &ev.Detail, &ev.Result, &ev.Helper); err != nil {
			return nil, fmt.Errorf("storage: recent events: %w", err)
		}
		ev.Kind = events.Kind(kind)
		out = append(out, ev)
	}
	return out, rows.Err()
}

// externalSideEffectMarkers identify tool commands whose completion may have
// caused an irreversible external side effect (push, publish, deploy, merge)
// that Relay must not automatically repeat after an interrupted session.
var externalSideEffectMarkers = []string{
	"git push",
	"gh pr merge",
	"gh pr create",
	"gh release",
	"npm publish",
	"pnpm publish",
	"cargo publish",
	"docker push",
	"kubectl apply",
	"kubectl delete",
	"terraform apply",
	"terraform destroy",
	"helm upgrade",
	"fly deploy",
	"vercel --prod",
	"wrangler deploy",
}

// InspectSideEffects reports whether recent local session events indicate an
// unfinished pending action or a potentially irreversible external side effect.
func InspectSideEffects(recent []events.Event) (pendingAction string, uncertain bool) {
	finished := map[string]bool{}
	for _, ev := range recent {
		if ev.Kind == events.ToolFinished && ev.ToolUse != "" {
			finished[ev.ToolUse] = true
		}
	}
	for _, ev := range recent {
		detail := strings.ToLower(strings.TrimSpace(ev.Tool + " " + ev.Detail))
		for _, marker := range externalSideEffectMarkers {
			if strings.Contains(detail, marker) {
				if ev.Kind == events.ToolStarted || ev.Kind == events.ApprovalRequested || ev.Result != "ok" {
					uncertain = true
				}
			}
		}
		if pendingAction == "" {
			switch ev.Kind {
			case events.ApprovalRequested:
				pendingAction = strings.TrimSpace(ev.Detail)
			case events.ToolStarted:
				if ev.ToolUse == "" || !finished[ev.ToolUse] {
					pendingAction = strings.TrimSpace(strings.TrimSpace(ev.Tool + " " + ev.Detail))
				}
			}
		}
	}
	return pendingAction, uncertain
}

// CompleteTaskFromMerge marks a task completed after a confirmed PR merge only
// when no other work remains (not awaiting input and no open blocking incidents).
func (s *Store) CompleteTaskFromMerge(ctx context.Context, taskID string) (bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, fmt.Errorf("storage: complete task from merge: %w", err)
	}
	defer tx.Rollback()
	var state string
	err = tx.QueryRowContext(ctx, `SELECT state FROM tasks WHERE id = ?`, taskID).Scan(&state)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("storage: complete task from merge: %w", err)
	}
	if TaskState(state) == TaskCompleted || TaskState(state) == TaskAwaitingInput {
		return false, nil
	}
	var blocking int
	if err := tx.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM incidents WHERE task = ? AND status = ? AND kind IN (?, ?, ?)`,
		taskID, string(IncidentOpen), string(IncidentWorkerExit), string(IncidentQuotaExhausted), string(IncidentRecoveryStopped),
	).Scan(&blocking); err != nil {
		return false, fmt.Errorf("storage: complete task from merge: %w", err)
	}
	if blocking > 0 {
		return false, nil
	}
	res, err := tx.ExecContext(ctx, `UPDATE tasks SET state = ? WHERE id = ? AND state <> ?`, string(TaskCompleted), taskID, string(TaskCompleted))
	if err != nil {
		return false, fmt.Errorf("storage: complete task from merge: %w", err)
	}
	changed, _ := res.RowsAffected()
	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("storage: complete task from merge: %w", err)
	}
	return changed > 0, nil
}
