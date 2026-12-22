package autopilot

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/AMohamed0/relay/internal/events"
	"github.com/AMohamed0/relay/internal/session"
	"github.com/AMohamed0/relay/internal/storage"
	"github.com/AMohamed0/relay/internal/task"
)

// reviewing is a bench in a workspace where Autopilot is on and every
// provider has room.
func reviewing(t *testing.T, ctx context.Context) (*bench, *Engine) {
	t.Helper()
	b := newBench(t, ctx)
	if err := b.store.SetAutopilot(ctx, "w-1", true); err != nil {
		t.Fatal(err)
	}
	b.left(t, ctx, "claude", "", 60)
	b.left(t, ctx, "codex", "", 70)
	return b, b.engine()
}

// worker is who reports on a task now.
func (b *bench) worker(t *testing.T, ctx context.Context, id string) task.Worker {
	t.Helper()
	made, err := b.store.Task(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	attempt, err := b.store.Attempt(ctx, made.Attempt)
	if err != nil {
		t.Fatal(err)
	}
	return task.Worker{Session: attempt.Session, Task: made.ID, Attempt: attempt.ID}
}

// settles lets Autopilot act twice, to show that the second pass adds nothing.
func settles(t *testing.T, ctx context.Context, engine *Engine) {
	t.Helper()
	for range 2 {
		if err := engine.Settle(ctx); err != nil {
			t.Fatal(err)
		}
	}
}

// reports takes in a report as a task's worker would send it.
func (b *bench) reports(t *testing.T, ctx context.Context, engine *Engine, id string, kind storage.ReportKind, text string) {
	t.Helper()
	take := map[storage.ReportKind]func(context.Context, task.Worker, string) (storage.InboxItem, bool, error){
		storage.Result: b.router.Tasks.Complete, storage.Findings: b.router.Tasks.Findings,
		storage.Question: b.router.Tasks.Block, storage.Failure: b.router.Tasks.Fail,
	}[kind]
	if _, stored, err := take(ctx, b.worker(t, ctx, id), text); err != nil || !stored {
		t.Fatalf("the %s for task %s: stored %v, %v", kind, id, stored, err)
	}
	settles(t, ctx, engine)
}

// pushing is a session at rest in the workspace's checkout, on Fable.
func (b *bench) pushing(t *testing.T, ctx context.Context) storage.Session {
	t.Helper()
	s, err := b.router.Tasks.Launcher.Start(ctx, session.Request{
		Workspace: "w-1", Provider: "claude", Title: "Table", Model: "fable", Mode: "acceptEdits",
	})
	if err != nil {
		t.Fatal(err)
	}
	b.atRest(t, ctx, s.ID)
	return s
}

// writes puts a Go file of a size in the workspace.
func (b *bench) writes(t *testing.T, ctx context.Context, name string, lines int) {
	t.Helper()
	ws, err := b.store.Workspace(ctx, "w-1")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws.Path, name), rows("", lines), 0o600); err != nil {
		t.Fatal(err)
	}
}

// asks asks whether a session may push, and fails unless the answer holds
// said and the session has as many checks as expected.
func (b *bench) asks(t *testing.T, ctx context.Context, engine *Engine, id, said string, want int) []storage.Task {
	t.Helper()
	answer, err := engine.BeforePush(ctx, id)
	if err != nil || !strings.Contains(answer, said) {
		t.Fatalf("before the push: %q, %v; want %q", answer, err, said)
	}
	made, err := b.store.Delegated(ctx, id)
	if err != nil || len(made) != want {
		t.Fatalf("%d checks, %v; want %d", len(made), err, want)
	}
	return made
}

const (
	waits = "Do not push yet"
	goes  = "Go ahead"
)

func TestNothingIsCheckedUntilASessionIsAboutToPush(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	b, engine := reviewing(t, ctx)
	main := b.pushing(t, ctx)
	b.writes(t, ctx, "auth.go", 260)
	if _, err := b.store.Record(ctx, main.ID, events.Event{Kind: events.TurnEnded, Provider: "claude", Session: "conv-1", Turn: "t-1", Digest: "t-1"}, now); err != nil {
		t.Fatal(err)
	}
	settles(t, ctx, engine)
	if made, err := b.store.Delegated(ctx, main.ID); err != nil || len(made) != 0 {
		t.Fatalf("the end of a turn started %d checks, %v", len(made), err)
	}

	// The change is large and touches sign-in: one review, one audit, neither by its author.
	made := b.asks(t, ctx, engine, main.ID, waits, 2)
	for _, check := range made {
		routed, err := b.store.Routed(ctx, check.ID)
		if err != nil || routed.Model == "Fable" || routed.GateSession != main.ID {
			t.Errorf("the check = %+v, %v; want another model than the author's", routed, err)
		}
		if check.Worktree != "" || !check.Unattended {
			t.Errorf("the check = %+v, want it to read only and ask nothing", check)
		}
	}
	// Asked again meanwhile, it waits for the same two.
	b.asks(t, ctx, engine, main.ID, waits, 2)

	// One passes. The session is told to wait for the other.
	b.reports(t, ctx, engine, made[0].ID, storage.Result, "Looks solid.")
	b.shows(t, ctx, main.ID, "found nothing to fix")
	b.shows(t, ctx, main.ID, "Do not push until Relay sends you its outcome")
	b.says(t, ctx, main.ID, "stand-in-rests", "done")
	// The other finds something, which goes to the session with the word to go on.
	b.reports(t, ctx, engine, made[1].ID, storage.Findings, "Check always returns true.")
	b.shows(t, ctx, main.ID, "Check always returns true.")
	b.shows(t, ctx, main.ID, "No other check is running.")

	// The fixes are not checked again.
	b.writes(t, ctx, "auth.go", 280)
	b.asks(t, ctx, engine, main.ID, "was done already", 2)
	// A change that grew by as much again is.
	b.writes(t, ctx, "auth.go", 330)
	b.asks(t, ctx, engine, main.ID, waits, 3)
}

func TestASmallChangeGoesStraightOut(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	b, engine := reviewing(t, ctx)
	main := b.pushing(t, ctx)
	b.writes(t, ctx, "table.go", 30)
	b.asks(t, ctx, engine, main.ID, goes, 0)

	b.writes(t, ctx, "table.go", 240)
	if err := b.store.SetAutopilotGates(ctx, "w-1", false, true); err != nil {
		t.Fatal(err)
	}
	b.asks(t, ctx, engine, main.ID, goes, 0)
	if err := b.store.SetAutopilotGates(ctx, "w-1", true, true); err != nil {
		t.Fatal(err)
	}
	if err := b.store.SetAutopilot(ctx, "w-1", false); err != nil {
		t.Fatal(err)
	}
	b.asks(t, ctx, engine, main.ID, goes, 0)
}

func TestAFinishedFeatureGoesToItsParentUnchecked(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	b, engine := reviewing(t, ctx)
	main := b.pushing(t, ctx)
	feature, _, err := b.router.Delegate(ctx, main.ID, Feature, "Add sign-in", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(feature.Worktree, "auth.go"), rows("", 400), 0o600); err != nil {
		t.Fatal(err)
	}
	if feature.Unattended {
		t.Error("a worker that writes runs unattended")
	}
	if _, err := engine.BeforePush(ctx, b.worker(t, ctx, feature.ID).Session); !errors.Is(err, ErrWorkerPush) {
		t.Errorf("a worker asked to push: %v, want it left to its parent", err)
	}
	b.reports(t, ctx, engine, feature.ID, storage.Result, "Sign-in is added.")
	b.shows(t, ctx, main.ID, "Sign-in is added.")
	if made, err := b.store.Delegated(ctx, main.ID); err != nil || len(made) != 1 {
		t.Errorf("%d tasks, %v; want the feature alone", len(made), err)
	}
}

func TestWorkAfterAMergeIsCheckedAfresh(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	b, engine := reviewing(t, ctx)
	main := b.pushing(t, ctx)
	ws, err := b.store.Workspace(ctx, "w-1")
	if err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) {
		t.Helper()
		cmd := exec.CommandContext(ctx, b.git, append([]string{"-C", ws.Path, "-c", "user.name=Test", "-c", "user.email=test@example.com", "-c", "commit.gpgsign=false"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	run("update-ref", "refs/remotes/origin/main", "HEAD")
	b.writes(t, ctx, "first.go", 300)
	run("add", ".")
	run("commit", "-q", "-m", "first")
	made := b.asks(t, ctx, engine, main.ID, waits, 1)
	b.reports(t, ctx, engine, made[0].ID, storage.Result, "Looks solid.")

	run("update-ref", "refs/remotes/origin/main", "HEAD")
	b.asks(t, ctx, engine, main.ID, goes, 1)
	b.writes(t, ctx, "second.go", 220)
	b.asks(t, ctx, engine, main.ID, waits, 2)
}

func TestACheckThatCannotBeDoneNeverHoldsThePushForGood(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	b, engine := reviewing(t, ctx)
	main := b.pushing(t, ctx)
	b.writes(t, ctx, "table.go", 240)

	// Its session was closed before it reported. The next push starts another.
	made := b.asks(t, ctx, engine, main.ID, waits, 1)
	if err := b.router.Tasks.Launcher.End(ctx, b.worker(t, ctx, made[0].ID).Session); err != nil {
		t.Fatal(err)
	}
	made = b.asks(t, ctx, engine, main.ID, waits, 2)

	// This one ends its turn and never reports.
	checker := b.worker(t, ctx, made[1].ID).Session
	b.atRest(t, ctx, checker)
	settles(t, ctx, engine)
	if open, err := b.store.Task(ctx, made[1].ID); err != nil || open.State != storage.TaskRunning {
		t.Fatalf("a checker that has not begun = %+v, %v; want it left alone", open, err)
	}
	if _, err := b.store.Record(ctx, checker, events.Event{Kind: events.TurnEnded, Provider: "codex", Session: "conv-2", Turn: "t-1", Digest: "t-1"}, now); err != nil {
		t.Fatal(err)
	}
	late := *engine
	late.Now = func() time.Time { return time.Now().Add(2 * silence) }
	settles(t, ctx, &late)
	b.shows(t, ctx, main.ID, "could not be done")
	if log := b.steps(t, ctx); !slices.Contains(log, `stop: The review of "Table" could not be done and was left in the Inbox`) {
		t.Errorf("the log = %q", log)
	}
	// Nobody checked this change, so asking again never makes it a go-ahead.
	b.asks(t, ctx, engine, main.ID, "could not be done", 2)
	// Another change gets a check of its own, however little was added.
	b.writes(t, ctx, "table.go", 241)
	b.asks(t, ctx, engine, main.ID, waits, 3)
}

// An audit that failed, or that asked something nobody answers, is no audit.
func TestAnAuditThatWasNotDoneIsNeverReportedAsDone(t *testing.T) {
	t.Parallel()
	for _, kind := range []storage.ReportKind{storage.Failure, storage.Question} {
		t.Run(string(kind), func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			defer cancel()
			b, engine := reviewing(t, ctx)
			main := b.pushing(t, ctx)
			b.writes(t, ctx, "auth.go", 60)
			made := b.asks(t, ctx, engine, main.ID, waits, 1)
			b.reports(t, ctx, engine, made[0].ID, kind, "The folder cannot be read.")
			b.shows(t, ctx, main.ID, "could not be done")
			b.asks(t, ctx, engine, main.ID, "could not be done", 1)
			b.writes(t, ctx, "auth.go", 61)
			b.asks(t, ctx, engine, main.ID, waits, 2)
		})
	}
}

func TestACheckNobodyCanDoIsLeftToThePerson(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	b := newBench(t, ctx)
	clock := now
	engine := b.clocked(&clock)
	if err := b.store.SetAutopilot(ctx, "w-1", true); err != nil {
		t.Fatal(err)
	}
	b.left(t, ctx, "claude", "", 60)
	b.left(t, ctx, "codex", "", 3)
	main := b.pushing(t, ctx)
	// Antigravity has room for an audit, but would ask the person.
	b.writes(t, ctx, "auth.go", 240)
	b.asks(t, ctx, engine, main.ID, "push only if they say so", 0)
	if answer, err := engine.BeforePush(ctx, main.ID); err != nil || strings.Contains(answer, "Nothing else is needed") {
		t.Errorf("before the push: %q, %v; want no go-ahead", answer, err)
	}
	// Nothing is remembered of it, so both start once there is room.
	clock = clock.Add(time.Minute)
	b.read(t, ctx, usageOf("codex", 70, clock), clock)
	b.asks(t, ctx, engine, main.ID, waits, 2)
}

func TestFindingsWaitForASessionThatIsGone(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	b, engine := reviewing(t, ctx)
	main := b.pushing(t, ctx)
	b.writes(t, ctx, "table.go", 240)
	made := b.asks(t, ctx, engine, main.ID, waits, 1)
	killAndWait(t, ctx, b.client, main.ID)
	b.reports(t, ctx, engine, made[0].ID, storage.Findings, "Rows are dropped.")
	if log := b.steps(t, ctx); !strings.Contains(log[len(log)-1], "Left in the Inbox") {
		t.Errorf("the log ends with %q", log[len(log)-1])
	}
	if items, err := b.store.Inbox(ctx, main.ID); err != nil || len(items) != 1 || !items[0].Read.IsZero() {
		t.Errorf("the inbox = %+v, %v; want the findings unread", items, err)
	}
}

func TestAChangeGitCannotReadIsNotWavedThrough(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	b, engine := reviewing(t, ctx)
	main := b.pushing(t, ctx)
	ws, err := b.store.Workspace(ctx, "w-1")
	if err != nil {
		t.Fatal(err)
	}
	// What the file adds is the only sign that it needs an audit.
	if err := os.WriteFile(filepath.Join(ws.Path, "main.go"), rows("var run = exec.Command(\"ls\")", 60), 0o600); err != nil {
		t.Fatal(err)
	}
	// A Git that fails the command ending in the word the marker holds.
	launcher := b.router.Tasks.Launcher
	find := launcher.Executable
	dir := t.TempDir()
	failing, broken := filepath.Join(dir, "git"), filepath.Join(dir, "broken")
	script := "#!/bin/sh\nfor last; do :; done\nif [ -e '" + broken + "' ] && [ \"$last\" = \"$(cat '" + broken + "')\" ]; then exit 128; fi\nexec '" + b.git + "' \"$@\"\n"
	if err := os.WriteFile(failing, []byte(script), 0o700); err != nil { //nolint:gosec // it has to run
		t.Fatal(err)
	}
	launcher.Executable = func(name string) (string, error) {
		if name == "git" {
			return failing, nil
		}
		return find(name)
	}
	for _, last := range []string{"--is-inside-work-tree", "main.go"} {
		if err := os.WriteFile(broken, []byte(last), 0o600); err != nil {
			t.Fatal(err)
		}
		if answer, err := engine.BeforePush(ctx, main.ID); err == nil {
			t.Errorf("with %s failing the session was told %q", last, answer)
		}
	}
	if err := os.Remove(broken); err != nil {
		t.Fatal(err)
	}
	made := b.asks(t, ctx, engine, main.ID, waits, 1)
	if routed, err := b.store.Routed(ctx, made[0].ID); err != nil || routed.Role != string(Security) {
		t.Errorf("the check = %+v, %v; want a security audit", routed, err)
	}
}

// However a checker's turn comes to its end, and whatever its provider then
// says of itself, a check that never reported does not hold the push.
func TestAFailedCheckerDoesNotHoldThePush(t *testing.T) {
	t.Parallel()
	for name, end := range map[string]struct {
		rests string
		event events.Event
	}{
		"usage limit": {"done", events.Event{Kind: events.TurnFailed, Turn: "t-1", Detail: "You've hit your usage limit."}},
		"API error":   {"done", events.Event{Kind: events.TurnFailed, Turn: "t-1", Detail: "API Error: 500 internal error"}},
		"signed out":  {"error", events.Event{Kind: events.TurnFailed, Turn: "t-1", Detail: "Codex is signed out."}},
		"stopped":     {"done", events.Event{Kind: events.Interrupted, Detail: "stopped by the person"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			defer cancel()
			b, engine := reviewing(t, ctx)
			main := b.pushing(t, ctx)
			b.writes(t, ctx, "table.go", 240)
			made := b.asks(t, ctx, engine, main.ID, waits, 1)
			checker := b.worker(t, ctx, made[0].ID).Session
			b.atRest(t, ctx, checker)
			word := map[string]string{"done": "stand-in-rests", "error": "stand-in-errs"}[end.rests]
			b.says(t, ctx, checker, word, end.rests)
			end.event.Provider, end.event.Session, end.event.Digest = "codex", "conv-2", "t-1"
			if _, err := b.store.Record(ctx, checker, end.event, now); err != nil {
				t.Fatal(err)
			}
			late := *engine
			late.Now = func() time.Time { return time.Now().Add(2 * silence) }
			settles(t, ctx, &late)
			b.shows(t, ctx, main.ID, "could not be done")
			b.asks(t, ctx, engine, main.ID, "could not be done", 1)
		})
	}
}

// An audit stays with the model that began it when that model runs low: the
// lists would hand it to Neon, which wrote the change.
func TestAnAuditIsNotHandedOn(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	b, _ := reviewing(t, ctx)
	clock := now
	engine := b.clocked(&clock)
	main, err := b.router.Tasks.Launcher.Start(ctx, session.Request{
		Workspace: "w-1", Provider: "antigravity", Title: "Sign-in", Model: "gemini-4-neon-high", Mode: "accept-edits",
	})
	if err != nil {
		t.Fatal(err)
	}
	b.atRest(t, ctx, main.ID)
	b.writes(t, ctx, "auth.go", 60)
	made := b.asks(t, ctx, engine, main.ID, waits, 1)
	checker := b.worker(t, ctx, made[0].ID).Session
	b.atRest(t, ctx, checker)
	clock = clock.Add(time.Minute)
	b.read(t, ctx, usageOf("claude", 4, clock), clock)
	settles(t, ctx, engine)
	if after := b.worker(t, ctx, made[0].ID).Session; after != checker {
		t.Fatalf("the audit was handed on: %q", b.steps(t, ctx))
	}

	// Its program then stops, with too little left to start it again. The
	// audit still goes to nobody else, and the push does not wait for it.
	if _, err := b.store.Record(ctx, checker, events.Event{Kind: events.SessionStarted, Provider: "claude", Session: "conv-2", Digest: "s-1"}, clock); err != nil {
		t.Fatal(err)
	}
	killAndWait(t, ctx, b.client, checker)
	if n, err := b.router.Tasks.ReconcileExits(ctx); err != nil || n != 1 {
		t.Fatalf("the exit was recorded %d times, %v; want once", n, err)
	}
	settles(t, ctx, engine)
	if after := b.worker(t, ctx, made[0].ID).Session; after != checker {
		t.Fatalf("the audit was handed on after its program stopped: %q", b.steps(t, ctx))
	}
	b.shows(t, ctx, main.ID, "could not be done")
	b.asks(t, ctx, engine, main.ID, "could not be done", 1)
}
