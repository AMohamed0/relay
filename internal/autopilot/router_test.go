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

	"github.com/AMohamed0/relay/internal/session"
	"github.com/AMohamed0/relay/internal/session/sessiontest"
	"github.com/AMohamed0/relay/internal/storage"
	"github.com/AMohamed0/relay/internal/task"
	"github.com/AMohamed0/relay/internal/terminal"
	"github.com/AMohamed0/relay/internal/terminal/coretest"
	"github.com/AMohamed0/relay/internal/usage"
)

// standIn is what runs in place of each provider: it reports itself idle and
// waits. Typing one of three words into it makes it report that it works, that
// it has finished a turn or that it is in an error, as a provider does.
const standIn = `#!/bin/sh
printf '\033]7501;state=idle\033\\'
while read -r line; do
	case "$line" in
	*stand-in-works*) printf '\033]7501;state=working\033\\' ;;
	*stand-in-rests*) printf '\033]7501;state=done\033\\' ;;
	*stand-in-errs*) printf '\033]7501;state=error\033\\' ;;
	esac
done
sleep 600
`

// bench is a router on a throwaway core. The providers are stand-ins that
// wait, in a workspace that is a Git repository with one commit.
type bench struct {
	router *Router
	store  *storage.Store
	client *terminal.Client
	git    string
}

func newBench(t *testing.T, ctx context.Context) *bench {
	t.Helper()
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git is not installed")
	}
	core := coretest.Start(t)
	dir := t.TempDir()
	store, err := storage.Open(ctx, filepath.Join(dir, "relay.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	bin := filepath.Join(dir, "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"claude", "codex", "agy"} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(standIn), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	work, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"commit", "-q", "--allow-empty", "-m", "start"}} {
		cmd := exec.Command(git, append([]string{"-C", work, "-c", "user.name=Test", "-c", "user.email=test@example.com", "-c", "commit.gpgsign=false"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	at := time.UnixMilli(now.UnixMilli())
	if err := store.CreateWorkspace(ctx, storage.Workspace{ID: "w-1", Name: "Relay", Path: work, Created: at}); err != nil {
		t.Fatal(err)
	}
	if err := store.CreateSession(ctx, storage.Session{ID: "planner", Workspace: "w-1", Provider: "claude", Title: "Plan", Mode: "manual", Created: at}); err != nil {
		t.Fatal(err)
	}
	b := &bench{store: store, client: core.Dial(ctx, t), git: git}
	t.Cleanup(func() { b.client.Close() })
	b.router = &Router{Store: store, Now: func() time.Time { return now }, Tasks: &task.Tasks{Store: store, Launcher: &session.Launcher{
		Host:  sessiontest.Direct,
		Store: store, Socket: core.Socket, Reporter: filepath.Join(bin, "relay"), Database: filepath.Join(dir, "relay.db"), Support: filepath.Join(dir, "support"),
		Executable: func(name string) (string, error) {
			if name == "git" {
				return git, nil
			}
			return filepath.Join(bin, name), nil
		},
	}}}
	return b
}

// left records a verified limit with that much left for a provider.
func (b *bench) left(t *testing.T, ctx context.Context, provider, group string, percent float64) {
	t.Helper()
	reading := usage.Reading{Provider: provider, Account: usage.LocalAccount, Group: group, Key: usage.Week, Label: "Weekly limit", Left: percent, Verified: true, Reset: now.Add(48 * time.Hour), Read: now}
	if err := b.store.RecordUsage(ctx, []usage.Reading{reading}, now); err != nil {
		t.Fatal(err)
	}
}

// started returns the command line of the one program a task's worker runs.
func (b *bench) started(t *testing.T, ctx context.Context, made storage.Task) []string {
	t.Helper()
	attempt, err := b.store.Attempt(ctx, made.Attempt)
	if err != nil {
		t.Fatal(err)
	}
	live, err := b.client.List(ctx, map[string]string{terminal.LabelSession: attempt.Session})
	if err != nil || len(live) != 1 {
		t.Fatalf("the worker of task %s runs %d programs, %v; want 1", made.ID, len(live), err)
	}
	return live[0].Argv
}

func TestAutopilotGivesWorkToTheFirstModelWithRoom(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	b := newBench(t, ctx)

	// A workspace that asks first routes nothing by itself.
	if _, _, err := b.router.Delegate(ctx, "planner", Feature, "Restore sessions after reconnect", "", ""); !errors.Is(err, ErrOff) {
		t.Fatalf("with Autopilot off: %v, want ErrOff", err)
	}
	if live, _ := b.client.List(ctx, nil); len(live) != 0 {
		t.Fatalf("with Autopilot off, %d programs were started", len(live))
	}
	if err := b.store.SetAutopilot(ctx, "w-1", true); err != nil {
		t.Fatal(err)
	}

	// Antigravity's Gemini models are used up, so the feature goes to the next on the list.
	b.left(t, ctx, "antigravity", "Gemini Models", 0)
	b.left(t, ctx, "claude", "", 60)
	made, model, err := b.router.Delegate(ctx, "planner", Feature, "Restore sessions after reconnect\nKeep the same process.", "", "")
	if err != nil || model.Name != "Opus" || made.Provider != "claude" || made.Worktree == "" {
		t.Fatalf("the feature: %+v to %+v, %v; want Opus with a worktree of its own", made, model, err)
	}
	if argv := b.started(t, ctx, made); !slices.Contains(argv, "opus") || !strings.HasSuffix(argv[0], "/claude") {
		t.Errorf("the worker runs %q, want Claude Code with the Opus model", argv)
	}
	// A review of that change never goes back to its author, and only reads.
	b.left(t, ctx, "codex", "", 70)
	review, reviewer, err := b.router.Delegate(ctx, "planner", Review, "Review the reconnect change", "Review reconnect", "Astra")
	if err != nil || reviewer.Name != "Fable" || review.Worktree != "" {
		t.Fatalf("the review: %+v to %+v, %v; want Fable, reading only", review, reviewer, err)
	}

	steps, err := b.store.Steps(ctx, "w-1", now.Add(-time.Hour))
	if err != nil || len(steps) != 2 {
		t.Fatalf("the log = %+v, %v; want both steps", steps, err)
	}
	if steps[0].Kind != "feature" || steps[0].Text != `"Restore sessions after reconnect" went to Opus, alone` || steps[1].Text != `"Review reconnect" went to Fable` {
		t.Errorf("the log reads %q and %q", steps[0].Text, steps[1].Text)
	}
}

func TestAutopilotStopsRatherThanGuess(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	b := newBench(t, ctx)
	if err := b.store.SetAutopilot(ctx, "w-1", true); err != nil {
		t.Fatal(err)
	}
	// Every model that may take hard work is out of allowance.
	b.left(t, ctx, "claude", "", 0)
	b.left(t, ctx, "codex", "", 3)
	var blocked *ErrBlocked
	if _, _, err := b.router.Delegate(ctx, "planner", Hard, "Rewrite the scheduler", "", ""); !errors.As(err, &blocked) {
		t.Errorf("with every Hard model blocked: %v, want a stop", err)
	}
	for name, role := range map[string]Role{"planning": Plan, "merging": "merge"} {
		if _, _, err := b.router.Delegate(ctx, "planner", role, "Do it", "", ""); !errors.Is(err, ErrUnlisted) {
			t.Errorf("%s: %v, want ErrUnlisted", name, err)
		}
	}
	if live, _ := b.client.List(ctx, nil); len(live) != 0 {
		t.Errorf("refused work started %d programs", len(live))
	}
	if steps, _ := b.store.Steps(ctx, "w-1", now.Add(-time.Hour)); len(steps) != 0 {
		t.Errorf("refused work was logged as done: %+v", steps)
	}
}
