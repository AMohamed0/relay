package desktop

import (
	"context"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/AMohamed0/relay/internal/integration"
	"github.com/AMohamed0/relay/internal/storage"
)

func setupPRTest(t *testing.T) (*storage.Store, *Backend, *PullMonitor, *time.Time) {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()
	store, err := storage.Open(ctx, filepath.Join(dir, "relay.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	now := time.UnixMilli(1_800_000_000_000)
	if err := store.CreateWorkspace(ctx, storage.Workspace{ID: "w1", Name: "Repo", Path: dir, Created: now}); err != nil {
		t.Fatal(err)
	}
	if err := store.CreateSession(ctx, storage.Session{ID: "parent", Workspace: "w1", Provider: "claude", Title: "Parent", Mode: "manual", Created: now}); err != nil {
		t.Fatal(err)
	}
	if err := store.CreateDelegation(ctx,
		storage.Task{ID: "t1", Workspace: "w1", Parent: "parent", Provider: "claude", Text: "Ship PR", Attempt: "a1", Created: now},
		storage.Session{ID: "worker1", Workspace: "w1", Provider: "claude", Title: "Ship PR", Mode: "acceptEdits", Created: now}, "",
	); err != nil {
		t.Fatal(err)
	}
	_ = store.AttemptStarted(ctx, "a1")

	prefs := integration.Load(dir, nil)
	cfg := prefs.Current()
	cfg.GitHubMode = "api"
	if err := prefs.Save(cfg); err != nil {
		t.Fatal(err)
	}
	backend := &Backend{
		Store:       store,
		Preferences: prefs,
		Emit:        func(string, any) {},
	}
	mon := NewPullMonitor(backend)
	mon.Now = func() time.Time { return now }
	backend.PullMonitor = mon
	return store, backend, mon, &now
}

func TestPullMonitorSharesCacheHonorsOffAndDeduplicatesStream(t *testing.T) {
	ctx := context.Background()
	store, backend, mon, now := setupPRTest(t)

	if _, err := store.LinkPR(ctx, storage.LinkedPR{
		Task: "t1", Workspace: "w1", Repo: "acme/relay", Number: 19,
		URL: "https://github.com/acme/relay/pull/19", Branch: "relay/t1",
		State: "OPEN", HeadSHA: "sha1", Title: "Ship PR", Created: *now, Updated: *now,
	}); err != nil {
		t.Fatal(err)
	}

	var calls atomic.Int32
	block := make(chan struct{})
	started := make(chan struct{}, 2)
	mon.Fetch = func(ctx context.Context, repo string, number int) (*PullSnapshot, error) {
		calls.Add(1)
		started <- struct{}{}
		<-block
		return &PullSnapshot{Pull: &PullRequest{
			Number: 19, Title: "Ship PR", State: "OPEN", Repo: "acme/relay", HeadSHA: "sha1",
			URL: "https://github.com/acme/relay/pull/19", Pending: 1, Total: 1,
			Checks: []Check{{Name: "ci", State: "IN_PROGRESS"}},
		}}, nil
	}

	// Single stream per PR: two concurrent polls issue only one GitHub fetch.
	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); _, _ = mon.PollDue(ctx) }()
	<-started
	go func() { defer wg.Done(); _, _ = mon.PollDue(ctx) }()
	time.Sleep(30 * time.Millisecond)
	close(block)
	wg.Wait()
	if calls.Load() != 1 {
		t.Fatalf("concurrent polls made %d calls, want 1", calls.Load())
	}

	// Inspector reads shared Go result without making another GitHub call.
	repos := &Repositories{Backend: backend}
	got := repos.PullRequest(ctx, "w1", "t1")
	if got.Pull == nil || got.Pull.Number != 19 || !got.Pull.Linked || got.Pull.Pending != 1 {
		t.Fatalf("inspector PullRequest = %+v", got)
	}
	if calls.Load() != 1 {
		t.Fatalf("inspector triggered extra GitHub call (%d)", calls.Load())
	}

	// GitHub off -> zero polls even when NextPoll has passed.
	*now = now.Add(10 * time.Minute)
	cfg := backend.Preferences.Current()
	cfg.GitHubMode = "off"
	if err := backend.Preferences.Save(cfg); err != nil {
		t.Fatal(err)
	}
	if n, err := mon.PollDue(ctx); err != nil || n != 0 || calls.Load() != 1 {
		t.Fatalf("GitHub off still polled: n=%d calls=%d err=%v", n, calls.Load(), err)
	}
	if state := repos.PullRequest(ctx, "w1", "t1"); state.Pull != nil || state.Problem != problemOff {
		t.Fatalf("GitHub off inspector = %+v", state)
	}
}

func TestPullMonitorReplaysLifecycleTransitionsAndBackoff(t *testing.T) {
	ctx := context.Background()
	store, _, mon, now := setupPRTest(t)

	if _, err := store.LinkPR(ctx, storage.LinkedPR{
		Task: "t1", Workspace: "w1", Repo: "acme/relay", Number: 7,
		URL: "https://github.com/acme/relay/pull/7", Branch: "relay/t1",
		State: "OPEN", HeadSHA: "sha1", Title: "Feature", Created: *now, Updated: *now,
	}); err != nil {
		t.Fatal(err)
	}

	var current *PullSnapshot
	var fetchErr error
	mon.Fetch = func(context.Context, string, int) (*PullSnapshot, error) {
		return current, fetchErr
	}

	// 1. Pending checks -> 1m interval, 0 incidents.
	current = &PullSnapshot{Pull: &PullRequest{
		Number: 7, Title: "Feature", State: "OPEN", Repo: "acme/relay", HeadSHA: "sha1",
		URL: "https://github.com/acme/relay/pull/7", Pending: 2, Total: 2,
		Checks: []Check{{Name: "test", State: "IN_PROGRESS"}},
	}}
	if _, err := mon.PollDue(ctx); err != nil {
		t.Fatal(err)
	}
	pr, _ := store.LinkedPRByTask(ctx, "t1")
	if pr.NextPoll.Sub(*now) != time.Minute {
		t.Fatalf("pending next poll = %v, want 1m", pr.NextPoll.Sub(*now))
	}
	if incs, _ := store.Incidents(ctx, ""); len(incs) != 0 {
		t.Fatalf("pending created incidents: %+v", incs)
	}

	// 2. Failure -> 1 incident; replaying same failure creates 0 duplicates.
	*now = now.Add(time.Minute)
	current = &PullSnapshot{Pull: &PullRequest{
		Number: 7, Title: "Feature", State: "OPEN", Repo: "acme/relay", HeadSHA: "sha1",
		URL: "https://github.com/acme/relay/pull/7", Failing: 1, Passing: 1, Total: 2,
		Checks: []Check{{Name: "unit-tests", State: "FAILURE"}},
	}}
	_, _ = mon.PollDue(ctx)
	*now = now.Add(5 * time.Minute)
	_, _ = mon.PollDue(ctx)
	incs, _ := store.Incidents(ctx, "")
	if len(incs) != 1 || incs[0].Kind != storage.IncidentPRFailing {
		t.Fatalf("failure incidents = %+v", incs)
	}

	// 3. Review requests changes -> 1 additional incident.
	*now = now.Add(5 * time.Minute)
	current.Pull.Review = "CHANGES_REQUESTED"
	current.Reviews = []storage.PRReview{{ID: "rev-1", State: "CHANGES_REQUESTED", Author: "reviewer", Body: "Please handle nil"}}
	_, _ = mon.PollDue(ctx)
	incs, _ = store.Incidents(ctx, "")
	if len(incs) != 2 || incs[0].Kind != storage.IncidentPRChangesRequested {
		t.Fatalf("review incidents = %+v", incs)
	}

	// 4. Rate limit backoff -> honors RetryAfter and skips polls until backoff expires.
	*now = now.Add(5 * time.Minute)
	fetchErr = &integration.HTTPStatusError{Status: 429, RetryAfter: 3 * time.Minute}
	_, _ = mon.PollDue(ctx)
	pr, _ = store.LinkedPRByTask(ctx, "t1")
	if pr.Backoff != 3*time.Minute || pr.NextPoll.Sub(*now) != 3*time.Minute {
		t.Fatalf("backoff = %v, next=%v, want 3m", pr.Backoff, pr.NextPoll.Sub(*now))
	}
	*now = now.Add(2 * time.Minute)
	if n, _ := mon.PollDue(ctx); n != 0 {
		t.Fatalf("polled during rate-limit backoff: %d", n)
	}

	// 5. Passing checks -> notifies once WITHOUT completing the task; 5m review interval.
	*now = now.Add(2 * time.Minute)
	fetchErr = nil
	current = &PullSnapshot{Pull: &PullRequest{
		Number: 7, Title: "Feature", State: "OPEN", Repo: "acme/relay", HeadSHA: "sha2",
		URL: "https://github.com/acme/relay/pull/7", Passing: 2, Total: 2, Review: "APPROVED",
		Checks: []Check{{Name: "unit-tests", State: "SUCCESS"}},
	}}
	_, _ = mon.PollDue(ctx)
	taskNow, _ := store.Task(ctx, "t1")
	if taskNow.State == storage.TaskCompleted {
		t.Fatal("passing checks must not complete the task")
	}
	pr, _ = store.LinkedPRByTask(ctx, "t1")
	if pr.NextPoll.Sub(*now) != 5*time.Minute || pr.Backoff != 0 {
		t.Fatalf("after passing: interval=%v backoff=%v", pr.NextPoll.Sub(*now), pr.Backoff)
	}
	incs, _ = store.Incidents(ctx, "")
	if len(incs) != 3 || incs[0].Kind != storage.IncidentPRPassing {
		t.Fatalf("passing incidents = %+v", incs)
	}

	// 6. Confirmed merge -> stops monitoring and completes task (when no blocking incidents remain).
	*now = now.Add(5 * time.Minute)
	current.Pull.State = "MERGED"
	_, _ = mon.PollDue(ctx)
	taskNow, _ = store.Task(ctx, "t1")
	if taskNow.State != storage.TaskCompleted {
		t.Fatalf("merged PR should complete task with no remaining work, got %s", taskNow.State)
	}
	pr, _ = store.LinkedPRByTask(ctx, "t1")
	if !pr.NextPoll.IsZero() {
		t.Fatal("merged PR should stop polling")
	}
	// Open PRs list is now empty -> zero future polls.
	if open, _ := store.LinkedPRs(ctx, true); len(open) != 0 {
		t.Fatalf("merged PR still in open list: %+v", open)
	}
}

func TestPullMonitorClosedUnmergedStopsAndAsks(t *testing.T) {
	ctx := context.Background()
	store, _, mon, now := setupPRTest(t)

	_, _ = store.LinkPR(ctx, storage.LinkedPR{
		Task: "t1", Workspace: "w1", Repo: "acme/relay", Number: 8,
		URL: "https://github.com/acme/relay/pull/8", Branch: "relay/t1",
		State: "OPEN", HeadSHA: "sha1", Title: "Closed PR", Created: *now, Updated: *now,
	})
	mon.Fetch = func(context.Context, string, int) (*PullSnapshot, error) {
		return &PullSnapshot{Pull: &PullRequest{
			Number: 8, Title: "Closed PR", State: "CLOSED", Repo: "acme/relay", HeadSHA: "sha1",
			URL: "https://github.com/acme/relay/pull/8",
		}}, nil
	}
	_, _ = mon.PollDue(ctx)
	taskNow, _ := store.Task(ctx, "t1")
	if taskNow.State == storage.TaskCompleted {
		t.Fatal("closed unmerged PR must not complete the task")
	}
	incs, _ := store.Incidents(ctx, storage.IncidentOpen)
	if len(incs) != 1 || incs[0].Kind != storage.IncidentPRClosed {
		t.Fatalf("expected open pr_closed decision incident, got %+v", incs)
	}
	if open, _ := store.LinkedPRs(ctx, true); len(open) != 0 {
		t.Fatal("closed PR should stop monitoring")
	}
}
