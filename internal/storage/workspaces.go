package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// ErrExists means the thing being created is already there.
var ErrExists = errors.New("storage: already exists")

// ErrNotFound means nothing has the ID that was asked for.
var ErrNotFound = errors.New("storage: not found")

// ErrInUse is returned for a workspace that still has sessions.
var ErrInUse = errors.New("storage: the workspace still has sessions")

// Workspace is a folder the person works in with Relay.
type Workspace struct {
	ID   string
	Name string
	// Path is the folder, absolute and with symbolic links resolved, so one
	// folder cannot become two workspaces.
	Path    string
	Created time.Time
	// Autopilot means Relay follows the routing in this workspace without
	// asking. New workspaces start with it off.
	Autopilot bool
	// AutoReview enables automatic cross-model review on meaningful
	// main-session edits while Autopilot is on.
	AutoReview bool
	// AutoSecurity enables automatic cross-model security audits when diffs
	// touch security-sensitive paths or patterns while Autopilot is on.
	AutoSecurity bool
	// Trusted means the person said they trust the folder, so sessions may
	// be started in it. A provider run without its screen never asks.
	Trusted bool
	// Setup is the person's command for a new worktree of this workspace,
	// run once before its session starts. Empty means none.
	Setup string
}

// Session is one conversation with a provider in a workspace. Its ID is
// Relay's own: the provider's conversation ID arrives with its reports, and
// the terminal is found by the label that carries this ID.
type Session struct {
	ID        string
	Workspace string
	Provider  string
	Title     string
	// Model and Mode are what the provider is started with: what the session
	// was created with, and from then on what the provider confirmed last. An
	// empty model means the person's own default.
	Model string
	Mode  string
	// Prompt is the first message for the provider, waiting until it is ready
	// to be typed to. It is empty once delivered.
	Prompt string
	// Effort is the thinking level the provider is started at, kept like the
	// model and the mode. Empty means the person's own default.
	Effort  string
	Created time.Time
	// Updated is when the person last messaged or interacted with the session.
	// Zero means nothing beyond creation was recorded on the row itself.
	Updated time.Time
	// Ended is when Relay stopped expecting a terminal for the session. Zero
	// means it has not ended.
	Ended time.Time
	// Version is the version of the provider's program the session's host
	// last started. Empty means it is not known.
	Version string
	// Pinned is when the person pinned the session to the top of its
	// workspace, and Archived when they took it out of the list. Zero
	// means it is not.
	Pinned, Archived time.Time
	// Background means something the session's last turn started still ran
	// when the turn was done. It says nothing once another turn has begun.
	Background bool
	// Unkept means Mode, Model and Effort are only what the session was
	// started with: it is from before Relay kept what the provider confirms.
	Unkept bool
}

// CreateWorkspace stores a new workspace. A second workspace for the same
// folder is refused with ErrExists.
func (s *Store) CreateWorkspace(ctx context.Context, w Workspace) error {
	result, err := s.db.ExecContext(ctx,
		`INSERT INTO workspaces (id, name, path, created_ms) VALUES (?, ?, ?, ?) ON CONFLICT DO NOTHING`,
		w.ID, w.Name, w.Path, w.Created.UnixMilli())
	if err != nil {
		return fmt.Errorf("storage: create workspace: %w", err)
	}
	if stored, err := result.RowsAffected(); err != nil || stored == 0 {
		return fmt.Errorf("storage: create workspace for %s: %w", w.Path, errors.Join(ErrExists, err))
	}
	return nil
}

// RestoreWorkspace brings back the workspace that was removed for a folder,
// under the name given, with Autopilot off. It reports false when the folder
// has no removed workspace.
func (s *Store) RestoreWorkspace(ctx context.Context, path, name string) (Workspace, bool, error) {
	var id string
	err := s.db.QueryRowContext(ctx,
		`UPDATE workspaces SET removed_ms = NULL, name = ? WHERE path = ? AND removed_ms IS NOT NULL RETURNING id`, name, path).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return Workspace{}, false, nil
	}
	if err != nil {
		return Workspace{}, false, fmt.Errorf("storage: restore workspace for %s: %w", path, err)
	}
	w, err := s.Workspace(ctx, id)
	return w, err == nil, err
}

// RemoveWorkspace takes a workspace out of the list. Its folder is not
// touched and its history stays stored. A workspace with a session that has
// not ended is refused with ErrInUse: sessions are ended by the person.
func (s *Store) RemoveWorkspace(ctx context.Context, id string, now time.Time) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("storage: remove workspace: %w", err)
	}
	defer tx.Rollback()
	var open int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM sessions WHERE workspace = ? AND ended_ms IS NULL`, id).Scan(&open); err != nil {
		return fmt.Errorf("storage: remove workspace: %w", err)
	}
	if open > 0 {
		return fmt.Errorf("storage: workspace %s: %w", id, ErrInUse)
	}
	result, err := tx.ExecContext(ctx, `UPDATE workspaces SET removed_ms = ?, autopilot = 0 WHERE id = ? AND removed_ms IS NULL`, now.UnixMilli(), id)
	if err != nil {
		return fmt.Errorf("storage: remove workspace: %w", err)
	}
	if changed, err := result.RowsAffected(); err != nil || changed == 0 {
		return fmt.Errorf("storage: workspace %s: %w", id, errors.Join(ErrNotFound, err))
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("storage: remove workspace: %w", err)
	}
	return nil
}

// Workspaces returns every workspace that has not been removed, oldest first.
func (s *Store) Workspaces(ctx context.Context) ([]Workspace, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, name, path, created_ms, autopilot, auto_review, auto_security, trusted_ms IS NOT NULL, setup FROM workspaces WHERE removed_ms IS NULL ORDER BY created_ms, id`)
	if err != nil {
		return nil, fmt.Errorf("storage: workspaces: %w", err)
	}
	defer rows.Close()
	out := []Workspace{}
	for rows.Next() {
		var w Workspace
		var created int64
		if err := rows.Scan(&w.ID, &w.Name, &w.Path, &created, &w.Autopilot, &w.AutoReview, &w.AutoSecurity, &w.Trusted, &w.Setup); err != nil {
			return nil, fmt.Errorf("storage: workspaces: %w", err)
		}
		w.Created = time.UnixMilli(created)
		out = append(out, w)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("storage: workspaces: %w", err)
	}
	return out, nil
}

// Workspace returns one workspace by ID.
func (s *Store) Workspace(ctx context.Context, id string) (Workspace, error) {
	w := Workspace{ID: id}
	var created int64
	err := s.db.QueryRowContext(ctx, `SELECT name, path, created_ms, autopilot, auto_review, auto_security, trusted_ms IS NOT NULL, setup FROM workspaces WHERE id = ?`, id).Scan(&w.Name, &w.Path, &created, &w.Autopilot, &w.AutoReview, &w.AutoSecurity, &w.Trusted, &w.Setup)
	if errors.Is(err, sql.ErrNoRows) {
		return Workspace{}, fmt.Errorf("storage: workspace %s: %w", id, ErrNotFound)
	}
	if err != nil {
		return Workspace{}, fmt.Errorf("storage: workspace: %w", err)
	}
	w.Created = time.UnixMilli(created)
	return w, nil
}

// SetWorkspaceSetup records the command run once in each new worktree of a
// workspace. Empty removes it.
func (s *Store) SetWorkspaceSetup(ctx context.Context, id, command string) error {
	result, err := s.db.ExecContext(ctx, `UPDATE workspaces SET setup = ? WHERE id = ? AND removed_ms IS NULL`, command, id)
	if err != nil {
		return fmt.Errorf("storage: workspace setup: %w", err)
	}
	if changed, err := result.RowsAffected(); err != nil || changed == 0 {
		return fmt.Errorf("storage: workspace %s: %w", id, errors.Join(ErrNotFound, err))
	}
	return nil
}

// TrustWorkspace records that the person said they trust a workspace's folder.
func (s *Store) TrustWorkspace(ctx context.Context, id string, at time.Time) error {
	result, err := s.db.ExecContext(ctx, `UPDATE workspaces SET trusted_ms = COALESCE(trusted_ms, ?) WHERE id = ? AND removed_ms IS NULL`, at.UnixMilli(), id)
	if err != nil {
		return fmt.Errorf("storage: trust workspace: %w", err)
	}
	if changed, err := result.RowsAffected(); err != nil || changed == 0 {
		return fmt.Errorf("storage: trust workspace %s: %w", id, errors.Join(ErrNotFound, err))
	}
	return nil
}

// CreateSession stores a new session in its workspace.
func (s *Store) CreateSession(ctx context.Context, n Session) error {
	return insertSession(ctx, s.db, n)
}

// insertSession stores a session, on its own or as part of a transaction.
func insertSession(ctx context.Context, db interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}, n Session) error {
	_, err := db.ExecContext(ctx,
		`INSERT INTO sessions (id, workspace, provider, title, model, mode, prompt, effort, created_ms, unkept) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, 0)`,
		n.ID, n.Workspace, n.Provider, n.Title, n.Model, n.Mode, n.Prompt, n.Effort, n.Created.UnixMilli())
	if err != nil {
		return fmt.Errorf("storage: create session: %w", err)
	}
	return nil
}

const sessionColumns = `id, workspace, provider, title, model, mode, prompt, effort, created_ms, updated_ms, ended_ms, tool_version, pinned_ms, archived_ms, background, unkept`

func scanSession(row interface{ Scan(...any) error }) (Session, error) {
	var n Session
	var created int64
	var updated, ended, pinned, archived sql.NullInt64
	if err := row.Scan(&n.ID, &n.Workspace, &n.Provider, &n.Title, &n.Model, &n.Mode, &n.Prompt, &n.Effort, &created, &updated, &ended, &n.Version, &pinned, &archived, &n.Background, &n.Unkept); err != nil {
		return Session{}, err
	}
	if pinned.Valid {
		n.Pinned = time.UnixMilli(pinned.Int64)
	}
	if archived.Valid {
		n.Archived = time.UnixMilli(archived.Int64)
	}
	n.Created = time.UnixMilli(created)
	if updated.Valid {
		n.Updated = time.UnixMilli(updated.Int64)
	}
	if ended.Valid {
		n.Ended = time.UnixMilli(ended.Int64)
	}
	return n, nil
}

// Sessions returns every session, ended ones included, oldest first.
func (s *Store) Sessions(ctx context.Context) ([]Session, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+sessionColumns+` FROM sessions ORDER BY created_ms, id`)
	if err != nil {
		return nil, fmt.Errorf("storage: sessions: %w", err)
	}
	defer rows.Close()
	out := []Session{}
	for rows.Next() {
		n, err := scanSession(rows)
		if err != nil {
			return nil, fmt.Errorf("storage: sessions: %w", err)
		}
		out = append(out, n)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("storage: sessions: %w", err)
	}
	return out, nil
}

// Session returns one session by ID.
func (s *Store) Session(ctx context.Context, id string) (Session, error) {
	n, err := scanSession(s.db.QueryRowContext(ctx, `SELECT `+sessionColumns+` FROM sessions WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Session{}, fmt.Errorf("storage: session %s: %w", id, ErrNotFound)
	}
	if err != nil {
		return Session{}, fmt.Errorf("storage: session: %w", err)
	}
	return n, nil
}

// RenameSession gives a session a new title.
func (s *Store) RenameSession(ctx context.Context, id, title string) error {
	return s.changeSession(ctx, id, `UPDATE sessions SET title = ? WHERE id = ?`, title, id)
}

// SuggestTitle leaves a manual rename or an ended session alone, even
// if either happened while the provider was working.
func (s *Store) SuggestTitle(ctx context.Context, id, original, title string) error {
	return s.changeSession(ctx, id, `UPDATE sessions SET title = ? WHERE id = ? AND title = ? AND ended_ms IS NULL`, title, id, original)
}

// TakePrompt hands over a session's waiting first message and clears it in
// one step, so two takers can never both deliver it. It returns an empty
// string when nothing is waiting.
func (s *Store) TakePrompt(ctx context.Context, id string) (string, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", fmt.Errorf("storage: take prompt: %w", err)
	}
	defer tx.Rollback()
	var prompt string
	// The update comes first so this transaction holds the write lock before it reads.
	err = tx.QueryRowContext(ctx, `UPDATE sessions SET prompt = prompt WHERE id = ? RETURNING prompt`, id).Scan(&prompt)
	if errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("storage: session %s: %w", id, ErrNotFound)
	}
	if err != nil {
		return "", fmt.Errorf("storage: take prompt: %w", err)
	}
	if prompt == "" {
		return "", nil
	}
	if _, err := tx.ExecContext(ctx, `UPDATE sessions SET prompt = '' WHERE id = ?`, id); err != nil {
		return "", fmt.Errorf("storage: take prompt: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return "", fmt.Errorf("storage: take prompt: %w", err)
	}
	return prompt, nil
}

// RestorePrompt puts a first message back after a delivery that failed.
func (s *Store) RestorePrompt(ctx context.Context, id, prompt string) error {
	return s.changeSession(ctx, id, `UPDATE sessions SET prompt = ? WHERE id = ?`, prompt, id)
}

// LeavePrompt leaves a message waiting for a session that has none waiting.
// It reports false, changing nothing, when one is already waiting.
func (s *Store) LeavePrompt(ctx context.Context, id, prompt string) (bool, error) {
	result, err := s.db.ExecContext(ctx, `UPDATE sessions SET prompt = ? WHERE id = ? AND prompt = ''`, prompt, id)
	if err != nil {
		return false, fmt.Errorf("storage: session %s: %w", id, err)
	}
	changed, err := result.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("storage: session %s: %w", id, err)
	}
	if changed == 0 {
		if _, err := s.Session(ctx, id); err != nil {
			return false, err
		}
	}
	return changed == 1, nil
}

// TouchSession records that a session had new activity at the given time.
// The timestamp only moves forward.
func (s *Store) TouchSession(ctx context.Context, id string, at time.Time) error {
	ms := at.UnixMilli()
	return s.changeSession(ctx, id, `UPDATE sessions SET updated_ms = CASE WHEN updated_ms IS NULL OR updated_ms < ? THEN ? ELSE updated_ms END WHERE id = ?`, ms, ms, id)
}

// EndSession records that a session is over. The first time is the one kept.
func (s *Store) EndSession(ctx context.Context, id string, at time.Time) error {
	return s.changeSession(ctx, id, `UPDATE sessions SET ended_ms = COALESCE(ended_ms, ?) WHERE id = ?`, at.UnixMilli(), id)
}

func (s *Store) changeSession(ctx context.Context, id, statement string, args ...any) error {
	result, err := s.db.ExecContext(ctx, statement, args...)
	if err != nil {
		return fmt.Errorf("storage: session %s: %w", id, err)
	}
	if changed, err := result.RowsAffected(); err != nil || changed == 0 {
		return fmt.Errorf("storage: session %s: %w", id, errors.Join(ErrNotFound, err))
	}
	return nil
}

// Conversation returns the provider's own ID for a session's conversation, as
// its latest report named it. It is empty until the provider has reported.
// Only a report from the session's own provider counts: an ID another
// provider's report named is never handed to this one's program.
func (s *Store) Conversation(ctx context.Context, session string) (string, error) {
	var conversation string
	err := s.db.QueryRowContext(ctx,
		`SELECT e.session FROM events e JOIN sessions s ON s.id = e.relay_session
		WHERE e.relay_session = ? AND e.provider = s.provider ORDER BY e.id DESC LIMIT 1`, session).Scan(&conversation)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("storage: conversation: %w", err)
	}
	return conversation, nil
}

// PinSession pins a session to the top of its workspace's list, or with a
// zero time unpins it.
func (s *Store) PinSession(ctx context.Context, id string, at time.Time) error {
	return s.markSession(ctx, `UPDATE sessions SET pinned_ms = ? WHERE id = ?`, id, at)
}

// ArchiveSession takes a session out of its workspace's list, or with a
// zero time puts it back.
func (s *Store) ArchiveSession(ctx context.Context, id string, at time.Time) error {
	return s.markSession(ctx, `UPDATE sessions SET archived_ms = ? WHERE id = ?`, id, at)
}

// markSession runs update, which sets one of a session's times, with the time
// or with null for a zero time.
func (s *Store) markSession(ctx context.Context, update, id string, at time.Time) error {
	var value any
	if !at.IsZero() {
		value = at.UnixMilli()
	}
	result, err := s.db.ExecContext(ctx, update, value, id)
	if err != nil {
		return fmt.Errorf("storage: session %s: %w", id, err)
	}
	if changed, err := result.RowsAffected(); err != nil || changed == 0 {
		return fmt.Errorf("storage: session %s: %w", id, errors.Join(ErrNotFound, err))
	}
	return nil
}

// SetSessionVersion records the version of the provider's program a
// session's host has just started.
func (s *Store) SetSessionVersion(ctx context.Context, id, version string) error {
	if _, err := s.db.ExecContext(ctx, `UPDATE sessions SET tool_version = ? WHERE id = ?`, version, id); err != nil {
		return fmt.Errorf("storage: session version: %w", err)
	}
	return nil
}

// SetSessionBackground records whether something a session's last turn
// started still runs, now that the turn is done.
func (s *Store) SetSessionBackground(ctx context.Context, id string, running bool) error {
	if _, err := s.db.ExecContext(ctx, `UPDATE sessions SET background = ? WHERE id = ?`, running, id); err != nil {
		return fmt.Errorf("storage: session background: %w", err)
	}
	return nil
}

// KeepSettings records the mode, model and thinking level a session is to be
// started with again, and reports whether that changed anything.
func (s *Store) KeepSettings(ctx context.Context, id, mode, model, effort string) (bool, error) {
	result, err := s.db.ExecContext(ctx,
		`UPDATE sessions SET mode = ?, model = ?, effort = ?, unkept = 0
		 WHERE id = ? AND (mode <> ? OR model <> ? OR effort <> ? OR unkept)`,
		mode, model, effort, id, mode, model, effort)
	if err != nil {
		return false, fmt.Errorf("storage: session settings: %w", err)
	}
	changed, err := result.RowsAffected()
	return changed > 0, err
}
