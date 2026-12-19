package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// PRCheck is one status check or GitHub Actions check run stored on a linked PR.
type PRCheck struct {
	Name  string `json:"name"`
	State string `json:"state"`
	URL   string `json:"url"`
}

// PRReview is a formal review snapshot stored on a linked PR.
type PRReview struct {
	ID          string `json:"id"`
	State       string `json:"state"`
	Author      string `json:"author"`
	Association string `json:"association"`
	Body        string `json:"body"`
	SubmittedAt string `json:"submittedAt"`
	CommitOID   string `json:"commitOid"`
}

// LinkedPR tracks one GitHub pull request linked to a delegated task, or to
// a session that works in a folder of its own, along with its latest polled
// state, backoff schedule and auto-fix cap. Exactly one of Task and Session is set.
type LinkedPR struct {
	Task            string
	Session         string
	Workspace       string
	Repo            string
	Number          int
	URL             string
	Branch          string
	State           string // OPEN, MERGED, CLOSED
	Draft           bool
	HeadSHA         string
	Title           string
	ReviewDecision  string
	Mergeable       string
	Passing         int
	Pending         int
	Failing         int
	Total           int
	Checks          []PRCheck
	Reviews         []PRReview
	LastPoll        time.Time
	NextPoll        time.Time
	Backoff         time.Duration
	LastError       string
	AutoFixRounds   int
	LastNotifiedKey string
	Created         time.Time
	Updated         time.Time
}

const linkedPRColumns = `task, session, workspace, repo, number, url, branch, state, draft, head_sha, title,
	review_decision, mergeable, passing, pending, failing, total, checks_json, reviews_json,
	last_poll_ms, next_poll_ms, backoff_ms, last_error, auto_fix_rounds, last_notified_key,
	created_ms, updated_ms`

func scanLinkedPR(row interface{ Scan(...any) error }) (LinkedPR, error) {
	var pr LinkedPR
	var task, session sql.NullString
	var checksJSON, reviewsJSON string
	var lastPoll, nextPoll, backoffMS, created, updated int64
	if err := row.Scan(
		&task, &session, &pr.Workspace, &pr.Repo, &pr.Number, &pr.URL, &pr.Branch, &pr.State,
		&pr.Draft, &pr.HeadSHA, &pr.Title, &pr.ReviewDecision, &pr.Mergeable,
		&pr.Passing, &pr.Pending, &pr.Failing, &pr.Total, &checksJSON, &reviewsJSON,
		&lastPoll, &nextPoll, &backoffMS, &pr.LastError, &pr.AutoFixRounds, &pr.LastNotifiedKey,
		&created, &updated,
	); err != nil {
		return LinkedPR{}, err
	}
	pr.Task, pr.Session = task.String, session.String
	if checksJSON != "" {
		_ = json.Unmarshal([]byte(checksJSON), &pr.Checks)
	}
	if pr.Checks == nil {
		pr.Checks = []PRCheck{}
	}
	if reviewsJSON != "" {
		_ = json.Unmarshal([]byte(reviewsJSON), &pr.Reviews)
	}
	if pr.Reviews == nil {
		pr.Reviews = []PRReview{}
	}
	if lastPoll > 0 {
		pr.LastPoll = time.UnixMilli(lastPoll)
	}
	if nextPoll > 0 {
		pr.NextPoll = time.UnixMilli(nextPoll)
	}
	pr.Backoff = time.Duration(backoffMS) * time.Millisecond
	pr.Created = time.UnixMilli(created)
	pr.Updated = time.UnixMilli(updated)
	return pr, nil
}

// Owner is the task or session the PR belongs to.
func (pr LinkedPR) Owner() string {
	if pr.Task != "" {
		return pr.Task
	}
	return pr.Session
}

func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// LinkPR links a task or session to a GitHub PR (or updates its metadata while
// preserving existing auto_fix_rounds and last_notified_key when already linked
// to the same PR).
func (s *Store) LinkPR(ctx context.Context, pr LinkedPR) (LinkedPR, error) {
	if (pr.Task == "") == (pr.Session == "") {
		return LinkedPR{}, errors.New("storage: link pr: a pr belongs to one task or one session")
	}
	if pr.Checks == nil {
		pr.Checks = []PRCheck{}
	}
	if pr.Reviews == nil {
		pr.Reviews = []PRReview{}
	}
	checksJSON, err := json.Marshal(pr.Checks)
	if err != nil {
		return LinkedPR{}, fmt.Errorf("storage: link pr checks: %w", err)
	}
	reviewsJSON, err := json.Marshal(pr.Reviews)
	if err != nil {
		return LinkedPR{}, fmt.Errorf("storage: link pr reviews: %w", err)
	}
	now := time.Now()
	if pr.Created.IsZero() {
		pr.Created = now
	}
	if pr.Updated.IsZero() {
		pr.Updated = now
	}
	var lastPoll, nextPoll int64
	if !pr.LastPoll.IsZero() {
		lastPoll = pr.LastPoll.UnixMilli()
	}
	if !pr.NextPoll.IsZero() {
		nextPoll = pr.NextPoll.UnixMilli()
	}
	_, err = s.db.ExecContext(ctx,
		`INSERT INTO linked_prs (owner, `+linkedPRColumns+`)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT (owner) DO UPDATE SET
			repo = excluded.repo,
			number = excluded.number,
			url = excluded.url,
			branch = CASE WHEN excluded.branch <> '' THEN excluded.branch ELSE linked_prs.branch END,
			state = excluded.state,
			draft = excluded.draft,
			head_sha = excluded.head_sha,
			title = excluded.title,
			review_decision = excluded.review_decision,
			mergeable = excluded.mergeable,
			passing = excluded.passing,
			pending = excluded.pending,
			failing = excluded.failing,
			total = excluded.total,
			checks_json = excluded.checks_json,
			reviews_json = excluded.reviews_json,
			last_poll_ms = excluded.last_poll_ms,
			next_poll_ms = excluded.next_poll_ms,
			backoff_ms = excluded.backoff_ms,
			last_error = excluded.last_error,
			auto_fix_rounds = CASE WHEN linked_prs.repo = excluded.repo AND linked_prs.number = excluded.number THEN linked_prs.auto_fix_rounds ELSE 0 END,
			last_notified_key = CASE WHEN linked_prs.repo = excluded.repo AND linked_prs.number = excluded.number THEN (CASE WHEN excluded.last_notified_key <> '' THEN excluded.last_notified_key ELSE linked_prs.last_notified_key END) ELSE excluded.last_notified_key END,
			updated_ms = excluded.updated_ms WHERE (linked_prs.repo = excluded.repo AND linked_prs.number = excluded.number) OR linked_prs.state IN ('MERGED', 'CLOSED')`,
		pr.Owner(), nullable(pr.Task), nullable(pr.Session), pr.Workspace, pr.Repo, pr.Number, pr.URL, pr.Branch, pr.State,
		pr.Draft, pr.HeadSHA, pr.Title, pr.ReviewDecision, pr.Mergeable,
		pr.Passing, pr.Pending, pr.Failing, pr.Total, string(checksJSON), string(reviewsJSON),
		lastPoll, nextPoll, pr.Backoff.Milliseconds(), pr.LastError, pr.AutoFixRounds, pr.LastNotifiedKey,
		pr.Created.UnixMilli(), pr.Updated.UnixMilli(),
	)
	if err != nil {
		return LinkedPR{}, fmt.Errorf("storage: link pr: %w", err)
	}
	saved, err := s.LinkedPRFor(ctx, pr.Owner())
	if err == nil && (saved.Repo != pr.Repo || saved.Number != pr.Number) {
		return LinkedPR{}, errors.New("task already linked")
	}
	return saved, err
}

// PullOwner returns the task or session a PR is linked to, or "" when none.
func (s *Store) PullOwner(ctx context.Context, repo string, number int) (string, error) {
	var owner string
	err := s.db.QueryRowContext(ctx, "SELECT owner FROM linked_prs WHERE repo=? COLLATE NOCASE AND number=?", repo, number).Scan(&owner)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return owner, err
}

// LinkedPRByTask returns the PR linked to a task.
func (s *Store) LinkedPRByTask(ctx context.Context, task string) (LinkedPR, error) {
	if task == "" {
		return LinkedPR{}, fmt.Errorf("storage: linked pr: %w", ErrNotFound)
	}
	return s.LinkedPRFor(ctx, task)
}

// LinkedPRFor returns the PR linked to a task or session.
func (s *Store) LinkedPRFor(ctx context.Context, owner string) (LinkedPR, error) {
	pr, err := scanLinkedPR(s.db.QueryRowContext(ctx, `SELECT `+linkedPRColumns+` FROM linked_prs WHERE owner = ?`, owner))
	if errors.Is(err, sql.ErrNoRows) {
		return LinkedPR{}, fmt.Errorf("storage: linked pr for %s: %w", owner, ErrNotFound)
	}
	if err != nil {
		return LinkedPR{}, fmt.Errorf("storage: linked pr: %w", err)
	}
	return pr, nil
}

// LinkedPRs returns all linked PRs (or only OPEN ones when openOnly is true).
func (s *Store) LinkedPRs(ctx context.Context, openOnly bool) ([]LinkedPR, error) {
	var (
		rows *sql.Rows
		err  error
	)
	if openOnly {
		rows, err = s.db.QueryContext(ctx, `SELECT `+linkedPRColumns+` FROM linked_prs WHERE state = 'OPEN' ORDER BY created_ms, owner`)
	} else {
		rows, err = s.db.QueryContext(ctx, `SELECT `+linkedPRColumns+` FROM linked_prs ORDER BY created_ms, owner`)
	}
	if err != nil {
		return nil, fmt.Errorf("storage: linked prs: %w", err)
	}
	defer rows.Close()
	out := []LinkedPR{}
	for rows.Next() {
		pr, err := scanLinkedPR(rows)
		if err != nil {
			return nil, fmt.Errorf("storage: linked prs: %w", err)
		}
		out = append(out, pr)
	}
	return out, rows.Err()
}

// UpdateLinkedPR persists the latest polled snapshot, schedule and backoff for a linked PR.
func (s *Store) UpdateLinkedPR(ctx context.Context, pr LinkedPR) error {
	if pr.Checks == nil {
		pr.Checks = []PRCheck{}
	}
	if pr.Reviews == nil {
		pr.Reviews = []PRReview{}
	}
	checksJSON, err := json.Marshal(pr.Checks)
	if err != nil {
		return fmt.Errorf("storage: update linked pr checks: %w", err)
	}
	reviewsJSON, err := json.Marshal(pr.Reviews)
	if err != nil {
		return fmt.Errorf("storage: update linked pr reviews: %w", err)
	}
	if pr.Updated.IsZero() {
		pr.Updated = time.Now()
	}
	var lastPoll, nextPoll int64
	if !pr.LastPoll.IsZero() {
		lastPoll = pr.LastPoll.UnixMilli()
	}
	if !pr.NextPoll.IsZero() {
		nextPoll = pr.NextPoll.UnixMilli()
	}
	_, err = s.db.ExecContext(ctx,
		`UPDATE linked_prs SET
			state = ?, draft = ?, head_sha = ?, title = ?, review_decision = ?, mergeable = ?,
			passing = ?, pending = ?, failing = ?, total = ?, checks_json = ?, reviews_json = ?,
			last_poll_ms = ?, next_poll_ms = ?, backoff_ms = ?, last_error = ?,
			last_notified_key = ?, updated_ms = ?
		 WHERE owner = ?`,
		pr.State, pr.Draft, pr.HeadSHA, pr.Title, pr.ReviewDecision, pr.Mergeable,
		pr.Passing, pr.Pending, pr.Failing, pr.Total, string(checksJSON), string(reviewsJSON),
		lastPoll, nextPoll, pr.Backoff.Milliseconds(), pr.LastError,
		pr.LastNotifiedKey, pr.Updated.UnixMilli(), pr.Owner(),
	)
	if err != nil {
		return fmt.Errorf("storage: update linked pr: %w", err)
	}
	return nil
}

// ClaimPRAutoFixRound atomically increments auto_fix_rounds if the PR is still OPEN,
// still on expectedHead (when non-empty), and strictly below maxRounds.
// Returns (newCount, claimed, err).
func (s *Store) ClaimPRAutoFixRound(ctx context.Context, owner, expectedHead string, maxRounds int, now time.Time) (int, bool, error) {
	if now.IsZero() {
		now = time.Now()
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, false, fmt.Errorf("storage: claim pr auto-fix: %w", err)
	}
	defer tx.Rollback()
	var state, head string
	var rounds int
	err = tx.QueryRowContext(ctx, `SELECT state, head_sha, auto_fix_rounds FROM linked_prs WHERE owner = ?`, owner).Scan(&state, &head, &rounds)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, fmt.Errorf("storage: claim pr auto-fix: %w", err)
	}
	if state != "OPEN" || rounds >= maxRounds || (expectedHead != "" && head != "" && head != expectedHead) {
		return rounds, false, nil
	}
	rounds++
	if _, err := tx.ExecContext(ctx, `UPDATE linked_prs SET auto_fix_rounds = ?, updated_ms = ? WHERE owner = ?`, rounds, now.UnixMilli(), owner); err != nil {
		return 0, false, fmt.Errorf("storage: claim pr auto-fix: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return 0, false, fmt.Errorf("storage: claim pr auto-fix: %w", err)
	}
	return rounds, true, nil
}
