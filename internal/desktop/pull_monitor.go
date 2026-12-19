package desktop

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/AMohamed0/relay/internal/integration"
	"github.com/AMohamed0/relay/internal/storage"
)

const (
	pullIntervalPending = time.Minute
	pullIntervalReview  = 5 * time.Minute
	pullBackoffBase     = time.Minute
	pullBackoffMax      = 15 * time.Minute
)

// PullSnapshot is one GitHub response for a linked PR.
type PullSnapshot struct {
	Pull    *PullRequest
	Reviews []storage.PRReview
}

// PullMonitor polls task-linked GitHub PRs in Go (one stream per PR), shares
// results with the Inspector card, enforces rate-limit backoff and records
// deduplicated Inbox incidents on state transitions without any model calls.
type PullMonitor struct {
	Backend *Backend
	// Fetch overrides live GitHub queries in tests and replays.
	Fetch func(ctx context.Context, repo string, number int) (*PullSnapshot, error)
	// Now overrides time.Now in deterministic tests.
	Now func() time.Time

	mu       sync.Mutex
	inFlight map[string]struct{}
	wake     chan struct{}
}

// NewPullMonitor builds a PullMonitor backed by the given desktop Backend.
func NewPullMonitor(b *Backend) *PullMonitor {
	return &PullMonitor{
		Backend:  b,
		inFlight: map[string]struct{}{},
		wake:     make(chan struct{}, 1),
	}
}

func (m *PullMonitor) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}

// NotifyChanged wakes the polling loop immediately (e.g. after linking a PR or
// changing GitHub settings).
func (m *PullMonitor) NotifyChanged() {
	if m == nil || m.wake == nil {
		return
	}
	select {
	case m.wake <- struct{}{}:
	default:
	}
}

// Watch runs the single Go polling loop until ctx is canceled. It stays silent
// when GitHub lookups are off, and resumes cleanly after sleep or settings
// changes. Every few minutes it also sweeps the folders Relay made.
func (m *PullMonitor) Watch(ctx context.Context) {
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	sweep := time.NewTicker(folderSweep)
	defer sweep.Stop()
	_, _ = m.PollDue(ctx)
	_ = m.SweepFolders(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-m.wake:
			_, _ = m.PollDue(ctx)
		case <-ticker.C:
			_, _ = m.PollDue(ctx)
		case <-sweep.C:
			_ = m.SweepFolders(ctx)
		}
	}
}

// PollDue polls every open linked PR whose NextPoll time has arrived, ensuring
// at most one polling stream per PR and zero calls when GitHub is off.
func (m *PullMonitor) PollDue(ctx context.Context) (int, error) {
	if m.Backend == nil || m.Backend.Store == nil {
		return 0, nil
	}
	if m.Backend.Preferences != nil && m.Backend.Preferences.Current().GitHubMode == "off" {
		return 0, nil
	}
	openPRs, err := m.Backend.Store.LinkedPRs(ctx, true)
	if err != nil {
		return 0, err
	}
	now := m.now()
	polled := 0
	var errs []error
	for _, pr := range openPRs {
		if !pr.NextPoll.IsZero() && now.Before(pr.NextPoll) {
			continue
		}
		if _, ok := m.pollOne(ctx, pr); ok {
			polled++
		}
	}
	return polled, errors.Join(errs...)
}

// PollTask polls the PR linked to one task or session immediately (used by
// Inspector Refresh).
func (m *PullMonitor) PollTask(ctx context.Context, owner string) (PullState, bool) {
	if m.Backend == nil || m.Backend.Store == nil {
		return PullState{}, false
	}
	if m.Backend.Preferences != nil && m.Backend.Preferences.Current().GitHubMode == "off" {
		return PullState{Problem: problemOff}, true
	}
	pr, err := m.Backend.Store.LinkedPRFor(ctx, owner)
	if err != nil {
		return PullState{}, false
	}
	if pr.State != "OPEN" {
		return linkedPRToState(pr), true
	}
	return m.pollOne(ctx, pr)
}

// Actionable verifies the current head and the reason for a proposed launch.
func (m *PullMonitor) Actionable(ctx context.Context, inc storage.Incident) bool {
	state, ok := m.PollTask(ctx, incidentOwner(inc))
	p := state.Pull
	if !ok || state.Problem != "" || p == nil || p.State != "OPEN" || p.Repo != inc.PRRepo || p.Number != inc.PRNumber || p.HeadSHA == "" || p.HeadSHA != inc.PRHead {
		return false
	}
	if inc.Kind == storage.IncidentPRFailing {
		return p.Failing > 0
	}
	return inc.Kind == storage.IncidentPRChangesRequested && p.Review == "CHANGES_REQUESTED"
}

func (m *PullMonitor) claim(repo string, number int) bool {
	key := fmt.Sprintf("%s#%d", repo, number)
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.inFlight == nil {
		m.inFlight = map[string]struct{}{}
	}
	if _, busy := m.inFlight[key]; busy {
		return false
	}
	m.inFlight[key] = struct{}{}
	return true
}

func (m *PullMonitor) release(repo string, number int) {
	key := fmt.Sprintf("%s#%d", repo, number)
	m.mu.Lock()
	delete(m.inFlight, key)
	m.mu.Unlock()
}

func (m *PullMonitor) pollOne(ctx context.Context, prev storage.LinkedPR) (PullState, bool) {
	if !m.claim(prev.Repo, prev.Number) {
		return linkedPRToState(prev), false
	}
	defer m.release(prev.Repo, prev.Number)

	fetch := m.Fetch
	if fetch == nil {
		repos := &Repositories{Backend: m.Backend}
		fetch = repos.fetchLinkedPR
	}
	now := m.now()
	snap, err := fetch(ctx, prev.Repo, prev.Number)
	if err != nil {
		nextBackoff := prev.Backoff * 2
		if nextBackoff < pullBackoffBase {
			nextBackoff = pullBackoffBase
		}
		if nextBackoff > pullBackoffMax {
			nextBackoff = pullBackoffMax
		}
		var statusErr *integration.HTTPStatusError
		if errors.As(err, &statusErr) && statusErr.RetryAfter > nextBackoff {
			nextBackoff = min(statusErr.RetryAfter, time.Hour)
		}
		prev.LastPoll = now
		prev.Backoff = nextBackoff
		prev.NextPoll = now.Add(nextBackoff)
		prev.LastError = problemNoAnswer
		prev.Updated = now
		_ = m.Backend.Store.UpdateLinkedPR(ctx, prev)
		state := linkedPRToState(prev)
		m.emitPull(prev, state)
		return state, true
	}
	if snap == nil || snap.Pull == nil {
		return linkedPRToState(prev), false
	}

	next := prev
	next.State = snap.Pull.State
	if next.State == "" {
		next.State = "OPEN"
	}
	next.Draft = snap.Pull.Draft
	next.Title = snap.Pull.Title
	next.ReviewDecision = snap.Pull.Review
	next.Mergeable = snap.Pull.Mergeable
	if snap.Pull.HeadSHA != "" {
		next.HeadSHA = snap.Pull.HeadSHA
	}
	next.URL = snap.Pull.URL
	next.Passing = snap.Pull.Passing
	next.Pending = snap.Pull.Pending
	next.Failing = snap.Pull.Failing
	next.Total = snap.Pull.Total
	next.Checks = make([]storage.PRCheck, 0, len(snap.Pull.Checks))
	for _, c := range snap.Pull.Checks {
		next.Checks = append(next.Checks, storage.PRCheck{Name: c.Name, State: c.State, URL: c.URL})
	}
	next.Reviews = snap.Reviews
	next.LastPoll = now
	next.Backoff = 0
	next.LastError = ""
	next.Updated = now

	switch next.State {
	case "MERGED", "CLOSED":
		next.NextPoll = time.Time{}
	default:
		if next.Pending > 0 {
			next.NextPoll = now.Add(pullIntervalPending)
		} else {
			next.NextPoll = now.Add(pullIntervalReview)
		}
	}

	if err := m.Backend.Store.UpdateLinkedPR(ctx, next); err != nil {
		return linkedPRToState(next), false
	}
	changedInbox := m.reconcileTransitions(ctx, prev, next, now)
	state := linkedPRToState(next)
	m.emitPull(next, state)
	if changedInbox {
		if m.Backend.Emit != nil {
			TellInbox(m.Backend)
		}
		if m.Backend.Read != nil {
			m.Backend.Read()
		}
	}
	return state, true
}

func (m *PullMonitor) emitPull(pr storage.LinkedPR, state PullState) {
	if m.Backend != nil && m.Backend.Emit != nil {
		m.Backend.Emit(PullChanged, PullUpdate{Workspace: pr.Workspace, Task: pr.Task, Session: pr.Session, State: state})
	}
}

// reconcileTransitions emits at most one deduplicated Inbox incident per state
// change and applies completion rules without calling any model.
func (m *PullMonitor) reconcileTransitions(ctx context.Context, prev, next storage.LinkedPR, now time.Time) bool {
	createdAny := false
	prefix := fmt.Sprintf("pr:%s#%d", next.Repo, next.Number)

	// 1. Confirmed merge: stop monitoring, resolve open PR alerts, complete task
	// only if no other work remains, and record one merged notification.
	if next.State == "MERGED" {
		_ = m.Backend.Store.ResolveOwnerIncidents(ctx, next.Owner(), []storage.IncidentKind{
			storage.IncidentPRFailing, storage.IncidentPRChangesRequested,
		}, now)
		detail := fmt.Sprintf("PR #%d (%s) was merged.", next.Number, sanitizeSnippet(next.Title, 140))
		if next.Task != "" {
			if completed, _ := m.Backend.Store.CompleteTaskFromMerge(ctx, next.Task); completed {
				detail += " Linked task marked complete."
			} else {
				detail += " Linked PR step completed; remaining task work stays open."
			}
		}
		_, created, _ := m.Backend.Store.RecordIncident(ctx, storage.Incident{
			Key:       prefix + ":merged",
			Workspace: next.Workspace,
			Task:      next.Task,
			Session:   next.Session,
			Kind:      storage.IncidentPRMerged,
			Status:    storage.IncidentResolved,
			Title:     fmt.Sprintf("PR #%d · Merged", next.Number),
			Detail:    detail,
			PRRepo:    next.Repo,
			PRNumber:  next.Number,
			PRHead:    next.HeadSHA,
			PRURL:     next.URL,
			Created:   now,
		})
		return created
	}

	// 2. Closed unmerged: stop monitoring and ask the person for a decision.
	if next.State == "CLOSED" {
		_ = m.Backend.Store.ResolveOwnerIncidents(ctx, next.Owner(), []storage.IncidentKind{
			storage.IncidentPRFailing, storage.IncidentPRChangesRequested,
		}, now)
		_, created, _ := m.Backend.Store.RecordIncident(ctx, storage.Incident{
			Key:       prefix + ":closed",
			Workspace: next.Workspace,
			Task:      next.Task,
			Session:   next.Session,
			Kind:      storage.IncidentPRClosed,
			Status:    storage.IncidentOpen,
			Title:     fmt.Sprintf("PR #%d · Closed without merging", next.Number),
			Detail:    fmt.Sprintf("PR #%d (%s) was closed unmerged. Monitoring stopped; %s", next.Number, sanitizeSnippet(next.Title, 140), closedChoice(next)),
			PRRepo:    next.Repo,
			PRNumber:  next.Number,
			PRHead:    next.HeadSHA,
			PRURL:     next.URL,
			Created:   now,
		})
		return created
	}

	// 3. Open PR check failures -> one incident per (headSHA, failing check set).
	if next.Failing > 0 {
		failingNames := failingCheckNames(next.Checks)
		fp := hashStrings(failingNames)
		detail := fmt.Sprintf("%d check(s) failed on PR #%d (%s): %s.", next.Failing, next.Number, shortSHA(next.HeadSHA), strings.Join(failingNames, ", "))
		_, created, _ := m.Backend.Store.RecordIncident(ctx, storage.Incident{
			Key:       fmt.Sprintf("%s:fail:%s:%s", prefix, next.HeadSHA, fp),
			Workspace: next.Workspace,
			Task:      next.Task,
			Session:   next.Session,
			Kind:      storage.IncidentPRFailing,
			Status:    storage.IncidentOpen,
			Title:     fmt.Sprintf("PR #%d · Checks failing", next.Number),
			Detail:    detail,
			PRRepo:    next.Repo,
			PRNumber:  next.Number,
			PRHead:    next.HeadSHA,
			PRURL:     next.URL,
			Created:   now,
		})
		if created {
			createdAny = true
		}
	} else if next.Total > 0 && next.Pending == 0 {
		// 4. All checks passing (transitioned from pending or failing) -> notify
		// once without completing the task.
		_ = m.Backend.Store.ResolveOwnerIncidents(ctx, next.Owner(), []storage.IncidentKind{storage.IncidentPRFailing}, now)
		if prev.Pending > 0 || prev.Failing > 0 || (prev.HeadSHA != "" && prev.HeadSHA != next.HeadSHA) {
			_, created, _ := m.Backend.Store.RecordIncident(ctx, storage.Incident{
				Key:       fmt.Sprintf("%s:pass:%s", prefix, next.HeadSHA),
				Workspace: next.Workspace,
				Task:      next.Task,
				Session:   next.Session,
				Kind:      storage.IncidentPRPassing,
				Status:    storage.IncidentResolved,
				Title:     fmt.Sprintf("PR #%d · Checks passing", next.Number),
				Detail:    fmt.Sprintf("All %d check(s) passed on PR #%d (%s). Waiting for review or merge.", next.Passing, next.Number, shortSHA(next.HeadSHA)),
				PRRepo:    next.Repo,
				PRNumber:  next.Number,
				PRHead:    next.HeadSHA,
				PRURL:     next.URL,
				Created:   now,
			})
			if created {
				createdAny = true
			}
		}
	}

	// 5. Formal request for changes -> one incident per review ID (or head SHA).
	if next.ReviewDecision == "CHANGES_REQUESTED" {
		reviewID, summary := latestChangeRequest(next.Reviews)
		token := reviewID
		if token == "" {
			token = next.HeadSHA
		}
		detail := fmt.Sprintf("Changes were requested on PR #%d (%s).", next.Number, shortSHA(next.HeadSHA))
		if summary != "" {
			detail += " " + summary
		}
		_, created, _ := m.Backend.Store.RecordIncident(ctx, storage.Incident{
			Key:       fmt.Sprintf("%s:changes:%s", prefix, token),
			Workspace: next.Workspace,
			Task:      next.Task,
			Session:   next.Session,
			Kind:      storage.IncidentPRChangesRequested,
			Status:    storage.IncidentOpen,
			Title:     fmt.Sprintf("PR #%d · Changes requested", next.Number),
			Detail:    detail,
			PRRepo:    next.Repo,
			PRNumber:  next.Number,
			PRHead:    next.HeadSHA,
			PRURL:     next.URL,
			Created:   now,
		})
		if created {
			createdAny = true
		}
	} else if prev.ReviewDecision == "CHANGES_REQUESTED" && next.ReviewDecision == "APPROVED" {
		_ = m.Backend.Store.ResolveOwnerIncidents(ctx, next.Owner(), []storage.IncidentKind{storage.IncidentPRChangesRequested}, now)
	}

	return createdAny
}

// closedChoice is what an unmerged close leaves for the person to decide.
func closedChoice(pr storage.LinkedPR) string {
	if pr.Task != "" {
		return "decide whether to close the task or keep working."
	}
	return "keep working in its folder, or remove the folder."
}

// incidentOwner is the task or session whose PR an incident is about.
func incidentOwner(inc storage.Incident) string {
	if inc.Task != "" {
		return inc.Task
	}
	return inc.Session
}

func pullToLinkedPR(task, session, workspace, branch string, pull *PullRequest, reviews []storage.PRReview, now time.Time) storage.LinkedPR {
	checks := make([]storage.PRCheck, 0, len(pull.Checks))
	for _, c := range pull.Checks {
		checks = append(checks, storage.PRCheck{Name: c.Name, State: c.State, URL: c.URL})
	}
	nextPoll := now.Add(pullIntervalReview)
	if pull.Pending > 0 {
		nextPoll = now.Add(pullIntervalPending)
	}
	if pull.State == "MERGED" || pull.State == "CLOSED" {
		nextPoll = time.Time{}
	}
	return storage.LinkedPR{
		Task:           task,
		Session:        session,
		Workspace:      workspace,
		Repo:           pull.Repo,
		Number:         pull.Number,
		URL:            pull.URL,
		Branch:         branch,
		State:          pull.State,
		Draft:          pull.Draft,
		HeadSHA:        pull.HeadSHA,
		Title:          pull.Title,
		ReviewDecision: pull.Review,
		Mergeable:      pull.Mergeable,
		Passing:        pull.Passing,
		Pending:        pull.Pending,
		Failing:        pull.Failing,
		Total:          pull.Total,
		Checks:         checks,
		Reviews:        reviews,
		LastPoll:       now,
		NextPoll:       nextPoll,
		Created:        now,
		Updated:        now,
	}
}

func linkedPRToState(pr storage.LinkedPR) PullState {
	checks := make([]Check, 0, len(pr.Checks))
	for _, c := range pr.Checks {
		checks = append(checks, Check{Name: c.Name, State: c.State, URL: c.URL})
	}
	return PullState{
		Pull: &PullRequest{
			Number:    pr.Number,
			Title:     pr.Title,
			State:     pr.State,
			Draft:     pr.Draft,
			Review:    pr.ReviewDecision,
			Mergeable: pr.Mergeable,
			HeadSHA:   pr.HeadSHA,
			Repo:      pr.Repo,
			Linked:    true,
			URL:       pr.URL,
			Passing:   pr.Passing,
			Pending:   pr.Pending,
			Failing:   pr.Failing,
			Total:     pr.Total,
			Checks:    checks,
		},
		Problem: pr.LastError,
	}
}

func failingCheckNames(checks []storage.PRCheck) []string {
	var names []string
	for _, c := range checks {
		switch strings.ToUpper(c.State) {
		case "FAILURE", "ERROR", "CANCELLED", "TIMED_OUT", "ACTION_REQUIRED", "STALE", "STARTUP_FAILURE":
			names = append(names, sanitizeSnippet(c.Name, 80))
		}
	}
	slices.Sort(names)
	names = slices.Compact(names)
	if len(names) == 0 {
		return []string{"check"}
	}
	if len(names) > 6 {
		names = append(names[:6], fmt.Sprintf("+%d more", len(names)-6))
	}
	return names
}

func latestChangeRequest(reviews []storage.PRReview) (id string, summary string) {
	for i := len(reviews) - 1; i >= 0; i-- {
		rev := reviews[i]
		if strings.EqualFold(rev.State, "CHANGES_REQUESTED") {
			snippet := sanitizeSnippet(rev.Body, 240)
			if rev.Author != "" && snippet != "" {
				return rev.ID, fmt.Sprintf("@%s: %s", sanitizeSnippet(rev.Author, 40), snippet)
			}
			if snippet != "" {
				return rev.ID, snippet
			}
			if rev.Author != "" {
				return rev.ID, fmt.Sprintf("Requested by @%s.", sanitizeSnippet(rev.Author, 40))
			}
			return rev.ID, ""
		}
	}
	return "", ""
}

// sanitizeSnippet removes control characters and bounds external GitHub text
// before storing it in an Inbox summary or prompt context.
func sanitizeSnippet(raw string, maxLen int) string {
	var b strings.Builder
	b.Grow(min(len(raw), maxLen))
	space := false
	for _, r := range raw {
		if r < 32 || r == 127 {
			if !space && b.Len() > 0 {
				b.WriteByte(' ')
				space = true
			}
			continue
		}
		space = r == ' '
		b.WriteRune(r)
		if b.Len() >= maxLen {
			break
		}
	}
	return strings.TrimSpace(b.String())
}

func shortSHA(sha string) string {
	if len(sha) > 7 {
		return sha[:7]
	}
	if sha == "" {
		return "head"
	}
	return sha
}

func hashStrings(items []string) string {
	h := sha256.New()
	for _, item := range items {
		h.Write([]byte(item))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))[:12]
}
