// Package storage keeps Relay's durable state in one local SQLite file.
package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/AMohamed0/relay/internal/events"

	_ "modernc.org/sqlite"
)

// migrations run in order, each once. The position in this list is the schema version.
var migrations = []string{
	`CREATE TABLE events (
		id INTEGER PRIMARY KEY,
		relay_session TEXT NOT NULL,
		provider TEXT NOT NULL,
		session TEXT NOT NULL,
		kind TEXT NOT NULL,
		key TEXT NOT NULL,
		digest TEXT NOT NULL,
		turn TEXT NOT NULL,
		tool TEXT NOT NULL,
		tool_use TEXT NOT NULL,
		detail TEXT NOT NULL,
		result TEXT NOT NULL,
		helper TEXT NOT NULL,
		received_ms INTEGER NOT NULL
	);
	CREATE UNIQUE INDEX events_identity ON events (provider, session, key) WHERE key <> '';
	CREATE INDEX events_by_session ON events (provider, session, id);`,
	`CREATE INDEX events_by_relay_session ON events (relay_session, id);`,
	`CREATE TABLE workspaces (
		id TEXT PRIMARY KEY,
		name TEXT NOT NULL,
		path TEXT NOT NULL UNIQUE,
		created_ms INTEGER NOT NULL
	);
	CREATE TABLE sessions (
		id TEXT PRIMARY KEY,
		workspace TEXT NOT NULL REFERENCES workspaces (id),
		provider TEXT NOT NULL,
		title TEXT NOT NULL,
		model TEXT NOT NULL,
		mode TEXT NOT NULL,
		created_ms INTEGER NOT NULL,
		ended_ms INTEGER
	);
	CREATE INDEX sessions_by_workspace ON sessions (workspace, created_ms);`,
	`ALTER TABLE sessions ADD COLUMN prompt TEXT NOT NULL DEFAULT '';`,
	`CREATE TABLE usage_readings (
		provider TEXT NOT NULL,
		account TEXT NOT NULL,
		model_group TEXT NOT NULL,
		key TEXT NOT NULL,
		label TEXT NOT NULL,
		amount REAL NOT NULL,
		verified INTEGER NOT NULL,
		reset_ms INTEGER,
		read_ms INTEGER NOT NULL,
		PRIMARY KEY (provider, account, model_group, key)
	) WITHOUT ROWID;
	CREATE TABLE usage_history (
		id INTEGER PRIMARY KEY,
		provider TEXT NOT NULL,
		account TEXT NOT NULL,
		model_group TEXT NOT NULL,
		key TEXT NOT NULL,
		amount REAL NOT NULL,
		verified INTEGER NOT NULL,
		reset_ms INTEGER,
		read_ms INTEGER NOT NULL
	);
	CREATE INDEX usage_history_by_limit ON usage_history (provider, account, model_group, key, read_ms);`,
	`CREATE TABLE tasks (
		id TEXT PRIMARY KEY,
		workspace TEXT NOT NULL REFERENCES workspaces (id),
		parent TEXT NOT NULL REFERENCES sessions (id),
		provider TEXT NOT NULL,
		text TEXT NOT NULL,
		worktree TEXT NOT NULL,
		state TEXT NOT NULL,
		attempt TEXT NOT NULL REFERENCES attempts (id) DEFERRABLE INITIALLY DEFERRED,
		created_ms INTEGER NOT NULL
	);
	CREATE INDEX tasks_by_parent ON tasks (parent, created_ms);
	CREATE TABLE attempts (
		id TEXT PRIMARY KEY,
		task TEXT NOT NULL REFERENCES tasks (id),
		session TEXT NOT NULL UNIQUE REFERENCES sessions (id),
		state TEXT NOT NULL,
		created_ms INTEGER NOT NULL
	);
	CREATE INDEX attempts_by_task ON attempts (task, created_ms);
	CREATE TABLE worktrees (
		path TEXT PRIMARY KEY,
		workspace TEXT NOT NULL REFERENCES workspaces (id),
		branch TEXT NOT NULL,
		writer TEXT NOT NULL REFERENCES sessions (id),
		reserved_ms INTEGER NOT NULL
	);
	CREATE TABLE inbox (
		id INTEGER PRIMARY KEY,
		task TEXT NOT NULL REFERENCES tasks (id),
		attempt TEXT NOT NULL REFERENCES attempts (id),
		kind TEXT NOT NULL,
		text TEXT NOT NULL,
		created_ms INTEGER NOT NULL,
		read_ms INTEGER,
		UNIQUE (task, attempt, kind)
	);`,
	`ALTER TABLE workspaces ADD COLUMN autopilot INTEGER NOT NULL DEFAULT 0;
	CREATE TABLE autopilot_log (
		id INTEGER PRIMARY KEY,
		workspace TEXT NOT NULL REFERENCES workspaces (id),
		kind TEXT NOT NULL,
		text TEXT NOT NULL,
		at_ms INTEGER NOT NULL
	);
	CREATE INDEX autopilot_log_by_workspace ON autopilot_log (workspace, id);`,
	`CREATE TABLE proposals (
		id INTEGER PRIMARY KEY,
		parent TEXT NOT NULL REFERENCES sessions (id),
		provider TEXT NOT NULL,
		model TEXT NOT NULL,
		mode TEXT NOT NULL,
		title TEXT NOT NULL,
		text TEXT NOT NULL,
		writes INTEGER NOT NULL,
		decision TEXT NOT NULL DEFAULT '',
		created_ms INTEGER NOT NULL,
		decided_ms INTEGER
	);
	CREATE INDEX proposals_undecided ON proposals (decision, id);`,
	`CREATE TABLE checkpoints (
		work TEXT NOT NULL,
		number INTEGER NOT NULL,
		session TEXT NOT NULL REFERENCES sessions (id),
		assembled INTEGER NOT NULL,
		objective TEXT NOT NULL,
		branch TEXT NOT NULL,
		baseline TEXT NOT NULL,
		files TEXT NOT NULL,
		decisions TEXT NOT NULL,
		tests TEXT NOT NULL,
		next TEXT NOT NULL,
		created_ms INTEGER NOT NULL,
		PRIMARY KEY (work, number)
	) WITHOUT ROWID;
	CREATE TABLE assignments (
		session TEXT PRIMARY KEY REFERENCES sessions (id),
		work TEXT NOT NULL,
		seen INTEGER NOT NULL,
		pending INTEGER NOT NULL
	) WITHOUT ROWID;
	CREATE TABLE holders (
		work TEXT PRIMARY KEY,
		session TEXT NOT NULL REFERENCES sessions (id)
	) WITHOUT ROWID;
	CREATE TABLE handoffs (
		id TEXT PRIMARY KEY,
		work TEXT NOT NULL,
		sender TEXT NOT NULL REFERENCES sessions (id),
		receiver TEXT NOT NULL,
		back INTEGER NOT NULL,
		attempt TEXT NOT NULL,
		provider TEXT NOT NULL,
		model TEXT NOT NULL,
		mode TEXT NOT NULL,
		title TEXT NOT NULL,
		text TEXT NOT NULL,
		branch TEXT NOT NULL,
		revision TEXT NOT NULL,
		fingerprint TEXT NOT NULL,
		checkpoint INTEGER NOT NULL,
		created_ms INTEGER NOT NULL,
		approved_ms INTEGER
	);`,
	`CREATE TABLE autopilot_work (
		task TEXT PRIMARY KEY REFERENCES tasks (id),
		role TEXT NOT NULL,
		model TEXT NOT NULL,
		moved_up INTEGER NOT NULL DEFAULT 0,
		settled INTEGER NOT NULL DEFAULT 0
	);`,
	`ALTER TABLE sessions ADD COLUMN effort TEXT NOT NULL DEFAULT '';`,
	// A removed workspace keeps its rows, so what happened in it stays on record.
	`ALTER TABLE workspaces ADD COLUMN removed_ms INTEGER;`,
	// Work that finished before Autopilot reviewed anything is left as it is.
	`ALTER TABLE autopilot_work ADD COLUMN reviews TEXT NOT NULL DEFAULT '';
	ALTER TABLE autopilot_work ADD COLUMN review TEXT NOT NULL DEFAULT '';
	ALTER TABLE autopilot_work ADD COLUMN rounds INTEGER NOT NULL DEFAULT 0;
	UPDATE autopilot_work SET settled = 1 WHERE task IN (SELECT id FROM tasks WHERE state = 'completed');
	CREATE TABLE autopilot_returns (
		handoff TEXT PRIMARY KEY REFERENCES handoffs (id),
		work TEXT NOT NULL,
		parked TEXT NOT NULL REFERENCES sessions (id),
		holder TEXT NOT NULL,
		provider TEXT NOT NULL,
		account TEXT NOT NULL,
		model_group TEXT NOT NULL,
		key TEXT NOT NULL,
		reset_ms INTEGER NOT NULL,
		status TEXT NOT NULL
	) WITHOUT ROWID;`,
	// Handoffs made before the thinking level could be chosen start at the default.
	`ALTER TABLE handoffs ADD COLUMN effort TEXT NOT NULL DEFAULT '';`,
	// When the person said they trust a workspace's folder. A workspace that
	// already had a session was trusted in its provider's own screen, which
	// asked before this column existed.
	`ALTER TABLE workspaces ADD COLUMN trusted_ms INTEGER;
	UPDATE workspaces SET trusted_ms = created_ms WHERE id IN (SELECT workspace FROM sessions);`,
	// Local-only checkpoint metadata for crash recovery, durable incident identity
	// with persisted retry limits, and GitHub pull request polling state for a
	// task, or for a session that works in a folder of its own.
	`ALTER TABLE checkpoints ADD COLUMN conversation TEXT NOT NULL DEFAULT '';
	ALTER TABLE checkpoints ADD COLUMN pending_action TEXT NOT NULL DEFAULT '';
	ALTER TABLE checkpoints ADD COLUMN uncertain_side_effects INTEGER NOT NULL DEFAULT 0;
	CREATE TABLE incidents (
		id TEXT PRIMARY KEY,
		key TEXT NOT NULL UNIQUE,
		workspace TEXT NOT NULL REFERENCES workspaces (id),
		task TEXT NOT NULL DEFAULT '',
		session TEXT NOT NULL DEFAULT '',
		kind TEXT NOT NULL,
		status TEXT NOT NULL,
		title TEXT NOT NULL,
		detail TEXT NOT NULL,
		checkpoint INTEGER NOT NULL DEFAULT 0,
		uncertain_side_effects INTEGER NOT NULL DEFAULT 0,
		pr_repo TEXT NOT NULL DEFAULT '',
		pr_number INTEGER NOT NULL DEFAULT 0,
		pr_head TEXT NOT NULL DEFAULT '',
		pr_url TEXT NOT NULL DEFAULT '',
		attempts INTEGER NOT NULL DEFAULT 0,
		handoff_tried INTEGER NOT NULL DEFAULT 0,
		next_retry_ms INTEGER NOT NULL DEFAULT 0,
		last_error TEXT NOT NULL DEFAULT '',
		created_ms INTEGER NOT NULL,
		updated_ms INTEGER NOT NULL,
		read_ms INTEGER
	);
	CREATE INDEX incidents_by_workspace ON incidents (workspace, status, updated_ms);
	CREATE INDEX incidents_by_task ON incidents (task, status);
	CREATE TABLE linked_prs (
		owner TEXT PRIMARY KEY,
		task TEXT REFERENCES tasks (id),
		session TEXT REFERENCES sessions (id),
		workspace TEXT NOT NULL REFERENCES workspaces (id),
		repo TEXT NOT NULL,
		number INTEGER NOT NULL,
		url TEXT NOT NULL,
		branch TEXT NOT NULL,
		state TEXT NOT NULL,
		draft INTEGER NOT NULL DEFAULT 0,
		head_sha TEXT NOT NULL DEFAULT '',
		title TEXT NOT NULL DEFAULT '',
		review_decision TEXT NOT NULL DEFAULT '',
		mergeable TEXT NOT NULL DEFAULT '',
		passing INTEGER NOT NULL DEFAULT 0,
		pending INTEGER NOT NULL DEFAULT 0,
		failing INTEGER NOT NULL DEFAULT 0,
		total INTEGER NOT NULL DEFAULT 0,
		checks_json TEXT NOT NULL DEFAULT '[]',
		reviews_json TEXT NOT NULL DEFAULT '[]',
		last_poll_ms INTEGER NOT NULL DEFAULT 0,
		next_poll_ms INTEGER NOT NULL DEFAULT 0,
		backoff_ms INTEGER NOT NULL DEFAULT 0,
		last_error TEXT NOT NULL DEFAULT '',
		auto_fix_rounds INTEGER NOT NULL DEFAULT 0,
		last_notified_key TEXT NOT NULL DEFAULT '',
		created_ms INTEGER NOT NULL,
		updated_ms INTEGER NOT NULL,
		CHECK ((task IS NULL) <> (session IS NULL) AND owner = COALESCE(task, session))
	);
	CREATE UNIQUE INDEX linked_prs_by_repo_number ON linked_prs (repo, number);`,
	// The commit a worktree was made from, so its changes are its own. Empty
	// for a worktree made before this column existed. The workspace's setup
	// command, and when each worktree was set up. The session a folder was
	// made for, when that is not a task's worker, and when Relay removed it.
	`ALTER TABLE worktrees ADD COLUMN base TEXT NOT NULL DEFAULT '';
	ALTER TABLE worktrees ADD COLUMN setup_ms INTEGER;
	ALTER TABLE worktrees ADD COLUMN made_for TEXT NOT NULL DEFAULT '';
	ALTER TABLE worktrees ADD COLUMN removed_ms INTEGER;
	ALTER TABLE workspaces ADD COLUMN setup TEXT NOT NULL DEFAULT '';
	CREATE INDEX worktrees_by_writer ON worktrees (writer);`,
	// When the person cleared a read report or incident from the Inbox list.
	// A cleared row stays: sessions still read their reports, and Relay
	// still acts on what a task reported.
	`ALTER TABLE inbox ADD COLUMN cleared_ms INTEGER;
	ALTER TABLE incidents ADD COLUMN cleared_ms INTEGER;`,
	// When the person last interacted with a session, so recent activity stays
	// at the top of the sidebar even after a terminal record is gone.
	`ALTER TABLE sessions ADD COLUMN updated_ms INTEGER;`,
	// Per-workspace automatic review and security gate toggles, optional
	// acceptance criteria on tasks and proposals, parent auto-delivery tracking,
	// cross-model security audits, and main-session diff gate state.
	`ALTER TABLE workspaces ADD COLUMN auto_review INTEGER NOT NULL DEFAULT 1;
	ALTER TABLE workspaces ADD COLUMN auto_security INTEGER NOT NULL DEFAULT 1;
	ALTER TABLE tasks ADD COLUMN criteria TEXT NOT NULL DEFAULT '';
	ALTER TABLE tasks ADD COLUMN parent_delivered_ms INTEGER;
	ALTER TABLE proposals ADD COLUMN criteria TEXT NOT NULL DEFAULT '';
	ALTER TABLE autopilot_work ADD COLUMN security_review TEXT NOT NULL DEFAULT '';
	ALTER TABLE autopilot_work ADD COLUMN gate_session TEXT NOT NULL DEFAULT '';
	ALTER TABLE autopilot_work ADD COLUMN gate_kind TEXT NOT NULL DEFAULT '';
	CREATE TABLE autopilot_gates (
		session TEXT NOT NULL REFERENCES sessions (id),
		kind TEXT NOT NULL,
		fingerprint TEXT NOT NULL DEFAULT '',
		task TEXT NOT NULL DEFAULT '',
		rounds INTEGER NOT NULL DEFAULT 0,
		updated_ms INTEGER NOT NULL DEFAULT 0,
		PRIMARY KEY (session, kind)
	) WITHOUT ROWID;`,
	// The models each provider's own tool last said it offers.
	`CREATE TABLE provider_models (
		provider TEXT PRIMARY KEY,
		list TEXT NOT NULL,
		read_ms INTEGER NOT NULL
	);`,
	// Whether a session's folder started from a main branch Git could not
	// fetch afresh.
	`ALTER TABLE worktrees ADD COLUMN stale INTEGER NOT NULL DEFAULT 0;`,
	// The version of the provider's program a session's host started.
	`ALTER TABLE sessions ADD COLUMN tool_version TEXT NOT NULL DEFAULT '';`,
	// What each turn used, as its provider counted it.
	`ALTER TABLE events ADD COLUMN input_tokens INTEGER NOT NULL DEFAULT 0;
	ALTER TABLE events ADD COLUMN output_tokens INTEGER NOT NULL DEFAULT 0;
	ALTER TABLE events ADD COLUMN cost_usd REAL NOT NULL DEFAULT 0;`,
	// When the person pinned a session to the top of its workspace, and
	// when they archived one out of the list.
	`ALTER TABLE sessions ADD COLUMN pinned_ms INTEGER;
	ALTER TABLE sessions ADD COLUMN archived_ms INTEGER;`,
	// Two sessions given one task on two models, from one commit of main,
	// and the session that reviews both. Kept is the one the person kept.
	`CREATE TABLE comparisons (
		id TEXT PRIMARY KEY,
		workspace TEXT NOT NULL REFERENCES workspaces(id),
		first_session TEXT NOT NULL REFERENCES sessions(id),
		second_session TEXT NOT NULL REFERENCES sessions(id),
		task TEXT NOT NULL,
		reviewer TEXT NOT NULL DEFAULT '',
		review_note TEXT NOT NULL DEFAULT '',
		review_claimed_ms INTEGER,
		kept TEXT NOT NULL DEFAULT '',
		created_ms INTEGER NOT NULL,
		settled_ms INTEGER
	);
	CREATE INDEX comparisons_first ON comparisons(first_session);
	CREATE INDEX comparisons_second ON comparisons(second_session);`,
	// What a check before a push last covered: how many lines, counted from
	// which commit of main, and the commit checked out then. A change is
	// checked again only when it is another one, or has grown a lot.
	`ALTER TABLE autopilot_gates ADD COLUMN lines INTEGER NOT NULL DEFAULT 0;
	ALTER TABLE autopilot_gates ADD COLUMN since TEXT NOT NULL DEFAULT '';
	ALTER TABLE autopilot_gates ADD COLUMN head TEXT NOT NULL DEFAULT '';`,
	// A task whose worker runs without asking the person anything.
	`ALTER TABLE tasks ADD COLUMN unattended INTEGER NOT NULL DEFAULT 0;`,
	// Whether the latest check before a push ended without a verdict.
	`ALTER TABLE autopilot_gates ADD COLUMN failed INTEGER NOT NULL DEFAULT 0;`,
	// What the provider had counted for the whole conversation when each
	// turn began.
	`ALTER TABLE events ADD COLUMN input_before INTEGER NOT NULL DEFAULT 0;
	ALTER TABLE events ADD COLUMN output_before INTEGER NOT NULL DEFAULT 0;
	ALTER TABLE events ADD COLUMN cost_before REAL NOT NULL DEFAULT 0;`,
	// Whether something a session's last turn started still ran when the turn
	// was done, so the session has not finished.
	`ALTER TABLE sessions ADD COLUMN background INTEGER NOT NULL DEFAULT 0;`,
	// Whether a session's mode, model and thinking level are only what it was
	// started with, whatever the person changed since. That is so for one from
	// before Relay kept them, until its provider confirms what it runs with.
	`ALTER TABLE sessions ADD COLUMN unkept INTEGER NOT NULL DEFAULT 1;`,
	// The goals the person asked to have checked by another model, one for
	// each session.
	`CREATE TABLE goal_checks (
		session TEXT PRIMARY KEY REFERENCES sessions (id),
		goal TEXT NOT NULL,
		since TEXT NOT NULL DEFAULT '',
		state TEXT NOT NULL,
		by_turn INTEGER NOT NULL DEFAULT 0,
		task TEXT NOT NULL DEFAULT '',
		model TEXT NOT NULL DEFAULT '',
		report TEXT NOT NULL DEFAULT '',
		told INTEGER NOT NULL DEFAULT 0,
		created_ms INTEGER NOT NULL,
		updated_ms INTEGER NOT NULL
	) WITHOUT ROWID;`,
	// A previous build could settle a task before recording the verdict.
	// Only an outstanding check for that very task may be processed again.
	`ALTER TABLE goal_checks ADD COLUMN goal_key TEXT NOT NULL DEFAULT '';
 UPDATE autopilot_work SET settled = 0 WHERE settled = 1 AND gate_kind = 'goal'
 AND EXISTS (SELECT 1 FROM goal_checks g WHERE g.session = autopilot_work.gate_session
   AND g.task = autopilot_work.task AND g.state = 'checking');`,
	// The commands each provider's own program lists, for the version read last.
	`CREATE TABLE provider_menus (
		provider TEXT PRIMARY KEY,
		menu TEXT NOT NULL,
		read_ms INTEGER NOT NULL
	);`,
	// Relay's private copy of a project without a Git commit, for a folder
	// that was made from it.
	`ALTER TABLE worktrees ADD COLUMN copied_from TEXT NOT NULL DEFAULT '';`,
	// Whether the person chose to compare the two sides themselves.
	`ALTER TABLE comparisons ADD COLUMN review_skipped INTEGER NOT NULL DEFAULT 0;`,
	// Partial indexes for session listing, recaps, spending and worktree lookup.
	`CREATE INDEX IF NOT EXISTS events_by_relay_result ON events (relay_session, id) WHERE result <> '';
	CREATE INDEX IF NOT EXISTS events_spent_by_session ON events (relay_session, session, id) WHERE input_tokens > 0 OR output_tokens > 0 OR cost_usd > 0;
	CREATE INDEX IF NOT EXISTS events_spent_by_time ON events (received_ms, relay_session) WHERE input_tokens > 0 OR output_tokens > 0 OR cost_usd > 0;
	CREATE INDEX IF NOT EXISTS worktrees_by_made_for ON worktrees (made_for) WHERE made_for <> '';
	CREATE INDEX IF NOT EXISTS tasks_by_worktree ON tasks (worktree) WHERE worktree <> '';`,
}

// Store is Relay's database. It is safe for use from several processes: the
// app and the relay command of each session open the same file.
type Store struct {
	db *sql.DB
}

// DefaultPath is where the database lives unless RELAY_DB says otherwise.
func DefaultPath() (string, error) {
	if path := os.Getenv("RELAY_DB"); path != "" {
		return path, nil
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("storage: no place for the database: %w", err)
	}
	return filepath.Join(dir, "Relay", "relay.db"), nil
}

// Open opens the database at path, creating it and bringing its schema up to date.
func Open(ctx context.Context, path string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("storage: create folder: %w", err)
	}
	// The database holds what sessions said and did. It is its owner's alone,
	// whatever the folder around it allows, and SQLite gives the files it
	// keeps beside it the same permissions.
	file, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, fmt.Errorf("storage: open: %w", err)
	}
	if err := errors.Join(file.Chmod(0o600), file.Close()); err != nil {
		return nil, fmt.Errorf("storage: open: %w", err)
	}
	// Writers wait for each other for up to five seconds instead of failing.
	// WAL with synchronous=NORMAL avoids an fsync on every commit while
	// remaining safe against app crashes, and memory temp storage + cache
	// avoid repeated page reloads during session and usage queries.
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)&_pragma=foreign_keys(1)&_pragma=temp_store(MEMORY)&_pragma=cache_size(-16000)&_pragma=mmap_size(67108864)")
	if err != nil {
		return nil, fmt.Errorf("storage: open: %w", err)
	}
	db.SetMaxIdleConns(4)
	store := &Store{db: db}
	if err := store.migrate(ctx); err != nil {
		db.Close()
		return nil, err
	}
	return store, nil
}

// Close releases the database.
func (s *Store) Close() error { return s.db.Close() }

func (s *Store) migrate(ctx context.Context) error {
	// BEGIN IMMEDIATE takes the write lock first, so two processes starting
	// together cannot both apply the same migration.
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return fmt.Errorf("storage: migrate: %w", err)
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		return fmt.Errorf("storage: migrate: %w", err)
	}
	var version int
	err = conn.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version)
	if err == nil && (version < 0 || version > len(migrations)) {
		err = fmt.Errorf("database is at version %d, this Relay knows %d", version, len(migrations))
	}
	for ; err == nil && version < len(migrations); version++ {
		if _, err = conn.ExecContext(ctx, migrations[version]); err == nil {
			_, err = conn.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d", version+1))
		}
	}
	if err != nil {
		_, rollbackErr := conn.ExecContext(ctx, "ROLLBACK")
		return fmt.Errorf("storage: migrate: %w", errors.Join(err, rollbackErr))
	}
	if _, err := conn.ExecContext(ctx, "COMMIT"); err != nil {
		return fmt.Errorf("storage: migrate: %w", err)
	}
	return nil
}

// Record stores one provider event for a Relay session and reports whether it
// was new. A repeat is recognised by the provider's own identity for the event
// or, when there is none, by being identical to the last event of its session.
//
// A message to a worker that asked something sets its task running again.
func (s *Store) Record(ctx context.Context, relaySession string, e events.Event, at time.Time) (bool, error) {
	if e.Kind == events.GoalChanged {
		// A confirmation changes the watch, not the session's last activity.
		err := s.acceptGoal(ctx, relaySession, e.Goal, at)
		return err == nil, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, fmt.Errorf("storage: record: %w", err)
	}
	defer tx.Rollback()

	key := e.Key()
	if key == "" {
		var last string
		err := tx.QueryRowContext(ctx,
			"SELECT digest FROM events WHERE provider = ? AND session = ? ORDER BY id DESC LIMIT 1",
			e.Provider, e.Session).Scan(&last)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return false, fmt.Errorf("storage: record: %w", err)
		}
		if last == e.Digest {
			return false, nil
		}
	}
	result, err := tx.ExecContext(ctx,
		`INSERT INTO events (relay_session, provider, session, kind, key, digest, turn, tool, tool_use, detail, result, helper, received_ms, input_tokens, output_tokens, cost_usd, input_before, output_before, cost_before)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT DO NOTHING`,
		relaySession, e.Provider, e.Session, string(e.Kind), key, e.Digest, e.Turn, e.Tool, e.ToolUse, e.Detail, e.Result, e.Helper, at.UnixMilli(), max(e.InputTokens, 0), max(e.OutputTokens, 0), max(e.CostUSD, 0),
		max(e.Before.InputTokens, 0), max(e.Before.OutputTokens, 0), max(e.Before.CostUSD, 0))
	if err != nil {
		return false, fmt.Errorf("storage: record: %w", err)
	}
	stored, err := result.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("storage: record: %w", err)
	}
	if e.Kind == events.PromptSubmitted {
		// A message is a worker's answer: it no longer waits for one. An answer
		// sent into a running turn carries that turn's ID, so it counts even
		// when the event itself is a repeat.
		if _, err := tx.ExecContext(ctx,
			`UPDATE tasks SET state = ? WHERE state = ? AND attempt = (SELECT id FROM attempts WHERE session = ?)`,
			string(TaskRunning), string(TaskAwaitingInput), relaySession); err != nil {
			return false, fmt.Errorf("storage: record: %w", err)
		}
	}
	if stored == 1 {
		if err := followGoal(ctx, tx, relaySession, e, at); err != nil {
			return false, fmt.Errorf("storage: record: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("storage: record: %w", err)
	}
	return stored == 1, nil
}

// Stored is an event as it sits in the database.
type Stored struct {
	ID           int64
	RelaySession string
	Received     time.Time
	events.Event
}

// Events returns a provider session's events in the order they arrived,
// starting after the given ID. Pass 0 for all of them.
func (s *Store) Events(ctx context.Context, provider, session string, after int64) ([]Stored, error) {
	return s.query(ctx, "provider = ? AND session = ? AND id > ?", provider, session, after)
}

// SessionEvents returns everything reported for one Relay session, whichever
// provider conversations it came from, in the order it arrived, starting
// after the given ID. Pass 0 for all of it.
func (s *Store) SessionEvents(ctx context.Context, relaySession string, after int64) ([]Stored, error) {
	return s.query(ctx, "relay_session = ? AND id > ?", relaySession, after)
}

// LatestEvent returns the newest event filed under a Relay session, or false
// when there is none.
func (s *Store) LatestEvent(ctx context.Context, relaySession string) (Stored, bool, error) {
	found, err := s.query(ctx, "id = (SELECT MAX(id) FROM events WHERE relay_session = ?)", relaySession)
	if err != nil || len(found) == 0 {
		return Stored{}, false, err
	}
	return found[0], true, nil
}

func (s *Store) query(ctx context.Context, where string, args ...any) ([]Stored, error) {
	// The condition is one of this file's own, never text from outside. What varies goes in args.
	//nolint:gosec
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, relay_session, provider, session, kind, digest, turn, tool, tool_use, detail, result, helper, received_ms
		 FROM events WHERE `+where+` ORDER BY id`, args...)
	if err != nil {
		return nil, fmt.Errorf("storage: events: %w", err)
	}
	defer rows.Close()
	var out []Stored
	for rows.Next() {
		var item Stored
		var kind string
		var received int64
		if err := rows.Scan(&item.ID, &item.RelaySession, &item.Provider, &item.Session, &kind, &item.Digest, &item.Turn,
			&item.Tool, &item.ToolUse, &item.Detail, &item.Result, &item.Helper, &received); err != nil {
			return nil, fmt.Errorf("storage: events: %w", err)
		}
		item.Kind = events.Kind(kind)
		item.Received = time.UnixMilli(received)
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("storage: events: %w", err)
	}
	return out, nil
}
