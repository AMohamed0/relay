// Package roundtrip proves milestone 4 end to end against a real core and a
// real Git repository: one provider takes a task to checkpoint 7 and is
// interrupted before it can summarise, a second provider is handed the task
// and takes it to checkpoint 9, and the task returns to the first, which is
// told what changed since 7 and has to acknowledge 9. Every move is
// previewed and approved, and what the session left behind says afterwards
// is refused.
package roundtrip

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/AMohamed0/relay/internal/desktop"
	"github.com/AMohamed0/relay/internal/handoff"
	"github.com/AMohamed0/relay/internal/session"
	"github.com/AMohamed0/relay/internal/session/sessiontest"
	"github.com/AMohamed0/relay/internal/storage"
	"github.com/AMohamed0/relay/internal/task"
	"github.com/AMohamed0/relay/internal/terminal"
	"github.com/AMohamed0/relay/internal/terminal/coretest"
)

// The stand-ins take the providers' places, so no subscription is used. They
// report their status to the core as the real providers do. All they know of
// Relay is what their first message says: they keep the commands it names,
// and act once its last line has arrived. Typing "work" or "rest" to one, as
// the person could, makes it report that state.
const preamble = `#!/bin/sh
say() { printf '\033]7501;state=%s\033\\' "$1"; }
say idle
while IFS= read -r line; do
  case "$line" in
    work) say working;;
    rest) say idle;;
    *" checkpoint ack "*) ack=$line;;
    *" task complete "*) relay=${line%% task complete*};;
    *"Do not delegate the task further."*)
      say working
`

// first stands in for Claude Code. Given the task, it saves six checkpoints,
// works on and never gets to summarise: the test interrupts it there. Given
// the task back, it waits for the gate file, then acknowledges as it was told.
const first = preamble + `
      if [ -n "$ack" ]; then
        while [ ! -e "$GATE" ]; do sleep 0.1; done
        eval "$ack"
        echo "first: acknowledged"
        say idle
      else
        n=1
        while [ $n -le 6 ]; do
          echo "// step $n" >> recovery.go
          eval "$relay checkpoint save --objective 'Restore live sessions.' --decisions 'Guard step $n.' --tests 'step $n passed' --next 'Do step $((n+1)).'"
          n=$((n+1))
        done
        echo "// step 7, not summarised" >> recovery.go
        echo "first: working on"
      fi;;
  esac
done
`

// second stands in for Codex. It acknowledges what it was handed, saves
// checkpoint 8, commits, saves checkpoint 9 and edits once more after it.
const second = preamble + `
      eval "$ack"
      echo "// step 8" >> recovery.go
      eval "$relay checkpoint save --decisions 'Serialise the subscription.' --tests 'go test -race passed' --next 'Add a concurrent case.'"
      git add -A
      git -c user.name=Test -c user.email=test@example.com -c commit.gpgsign=false commit -q -m serialise
      echo "// step 9" > recovery_test.go
      eval "$relay checkpoint save --tests 'go test -race passed' --next 'Verify recovery after a forced exit.'"
      echo "// a later edit" >> recovery.go
      echo "second: at checkpoint nine"
      say idle;;
  esac
done
`

func TestATaskGoesToAnotherProviderAndComesBack(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git is not installed")
	}
	core := coretest.Start(t)
	dir := t.TempDir()
	reporter := filepath.Join(dir, "relay")
	if out, err := exec.CommandContext(ctx, "go", "build", "-o", reporter, "github.com/AMohamed0/relay/cmd/relay").CombinedOutput(); err != nil {
		t.Fatalf("build relay: %v\n%s", err, out)
	}
	database := filepath.Join(dir, "relay.db")
	store, err := storage.Open(ctx, database)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	bin := filepath.Join(dir, "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, script := range map[string]string{"claude": first, "codex": second} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// run runs a Git command as the person would, outside any session.
	run := func(folder string, args ...string) string {
		t.Helper()
		cmd := exec.CommandContext(ctx, git, append([]string{"-C", folder, "-c", "user.name=Test", "-c", "user.email=test@example.com", "-c", "commit.gpgsign=false"}, args...)...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	work, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	run(work, "init", "-q", "-b", "main")
	run(work, "commit", "-q", "--allow-empty", "-m", "start")
	created := time.UnixMilli(1_797_165_000_000)
	if err := store.CreateWorkspace(ctx, storage.Workspace{ID: "w-1", Name: "Work", Path: work, Created: created}); err != nil {
		t.Fatal(err)
	}
	if err := store.CreateSession(ctx, storage.Session{ID: "parent", Workspace: "w-1", Provider: "claude", Title: "Plan", Mode: "manual", Created: created}); err != nil {
		t.Fatal(err)
	}
	gate := filepath.Join(dir, "acknowledge-now")
	path := filepath.Dir(git) + ":/usr/bin:/bin"
	launcher := &session.Launcher{
		Host:  sessiontest.Direct,
		Store: store, Socket: core.Socket, Reporter: reporter, Database: database, Support: dir,
		Env: map[string]string{"GATE": gate, "PATH": path},
		Executable: func(name string) (string, error) {
			if name == "git" {
				return git, nil
			}
			return filepath.Join(bin, name), nil
		},
	}
	tasks := &task.Tasks{Store: store, Launcher: launcher}
	handoffs := &handoff.Handoffs{Store: store, Launcher: launcher}

	// The window is open: it follows the core and types each first message once.
	sessions := &desktop.Sessions{Backend: &desktop.Backend{
		Store: store, Launcher: launcher, Socket: core.Socket, Emit: func(string, any) {},
	}}
	open, closeWindow := context.WithCancel(ctx)
	closed := make(chan error, 1)
	go func() { closed <- desktop.Watch(open, sessions) }()
	defer func() {
		closeWindow()
		<-closed
	}()
	client := core.Dial(ctx, t)
	defer client.Close()

	// live returns the running programs of a session.
	live := func(id string) []terminal.Terminal {
		t.Helper()
		found, err := client.List(ctx, map[string]string{terminal.LabelSession: id})
		if err != nil {
			t.Fatal(err)
		}
		return found
	}
	// until waits for a session's one running program to settle a question.
	until := func(id, what string, done func(terminal.Terminal, string) bool) {
		t.Helper()
		deadline := time.Now().Add(45 * time.Second)
		for {
			found := live(id)
			if len(found) != 1 {
				t.Fatalf("session %s has %d running programs, want 1", id, len(found))
			}
			read, err := client.Read(ctx, found[0].Address)
			if err != nil {
				t.Fatal(err)
			}
			if done(found[0], read.Text) {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("session %s never %s; status %+v, screen:\n%s", id, what, found[0].Status, read.Text)
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
	printed := func(text string) func(terminal.Terminal, string) bool {
		return func(_ terminal.Terminal, screen string) bool { return strings.Contains(screen, text) }
	}
	reports := func(state string) func(terminal.Terminal, string) bool {
		return func(now terminal.Terminal, _ string) bool { return now.Status != nil && now.Status.State == state }
	}
	// command runs the built relay as a session would from its shell, and
	// returns what it printed and whether it succeeded.
	command := func(attempt storage.Attempt, args ...string) (string, bool) {
		t.Helper()
		cmd := exec.CommandContext(ctx, reporter, args...)
		cmd.Env = append(os.Environ(), "RELAY_DB="+database, "RELAY_SESSION="+attempt.Session, "RELAY_TASK="+attempt.Task, "RELAY_ATTEMPT="+attempt.ID, "PATH="+path)
		out, err := cmd.CombinedOutput()
		return string(out), err == nil
	}

	// Claude Code is delegated a task that writes, and takes it to checkpoint
	// 6 in a worktree of its own. It works on from there.
	delegated, err := tasks.Delegate(ctx, task.Request{Parent: "parent", Provider: "claude", Text: "Restore live sessions after a reconnect.", Writes: true})
	if err != nil {
		t.Fatal(err)
	}
	a, err := store.Attempt(ctx, delegated.Attempt)
	if err != nil {
		t.Fatal(err)
	}
	// owned checks who holds the task and its worktree. There is one holder
	// by construction: this checks that it is the right one, and that the
	// other session, if its program still runs, has no say left.
	owned := func(holder storage.Attempt, others ...storage.Attempt) {
		t.Helper()
		if tree, err := store.Worktree(ctx, delegated.Worktree); err != nil || tree.Writer != holder.Session {
			t.Errorf("worktree = %+v, %v; want %s as its one writer", tree, err, holder.Session)
		}
		if now, err := store.Task(ctx, delegated.ID); err != nil || now.Attempt != holder.ID {
			t.Errorf("task = %+v, %v; want attempt %s current", now, err, holder.ID)
		}
		for _, other := range others {
			if w, err := store.Work(ctx, other.Session); err != nil || w.Holder != holder.Session {
				t.Errorf("work as %s sees it = %+v, %v; want it held by %s", other.Session, w, err, holder.Session)
			}
			for _, running := range live(other.Session) {
				if running.Status == nil || running.Status.State != "idle" {
					t.Errorf("session %s, which does not hold the worktree, runs with status %+v; want it parked", other.Session, running.Status)
				}
			}
			if _, err := handoffs.Save(ctx, other.Session, handoff.Milestone{Next: "Write on."}); !errors.Is(err, storage.ErrNotHolder) {
				t.Errorf("a checkpoint from %s, which does not hold the work: %v, want ErrNotHolder", other.Session, err)
			}
		}
	}
	until(a.Session, "got to work past its sixth checkpoint", printed("first: working on"))
	owned(a)
	if saved, err := handoffs.Checkpoints(ctx, a.Session); err != nil || len(saved) != 6 || saved[5].Next != "Do step 7." || saved[5].Session != a.Session {
		t.Fatalf("checkpoints = %+v, %v; want the six Claude Code saved", saved, err)
	}

	// It is interrupted before it can summarise checkpoint 7. Relay assembles
	// that checkpoint from Git and the last one it did save.
	if _, err := client.Kill(ctx, live(a.Session)[0].Address); err != nil {
		t.Fatal(err)
	}
	seventh, err := handoffs.Assemble(ctx, a.Session)
	if err != nil {
		t.Fatal(err)
	}
	if seventh.Number != 7 || !seventh.Assembled || seventh.Objective != "Restore live sessions." || seventh.Branch != "relay/"+delegated.ID ||
		len(seventh.Files) != 1 || seventh.Files[0].Path != "recovery.go" || seventh.Files[0].Added != 7 ||
		!strings.Contains(seventh.Decisions, "Carried over from checkpoint 6") || !strings.Contains(seventh.Next, "The files have changed since then.") ||
		!strings.HasSuffix(seventh.Next, "Do step 7.") {
		t.Fatalf("checkpoint 7 = %+v; want it assembled from Git and checkpoint 6", seventh)
	}
	if w, err := store.Work(ctx, a.Session); err != nil || w.Checkpoint != 7 || w.Seen != 7 {
		t.Fatalf("Claude Code's work = %+v, %v; want checkpoint 7, seen", w, err)
	}

	// A handoff to Codex is previewed. An edit before the approval outdates
	// the preview, and the fresh one goes through.
	request := handoff.Request{Session: a.Session, Provider: "codex", Mode: "workspace-write"}
	stale, err := handoffs.Preview(ctx, request)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(delegated.Worktree, "notes.md"), []byte("Check the guard.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := handoffs.Approve(ctx, stale.ID); !errors.Is(err, handoff.ErrStale) {
		t.Fatalf("approving a preview made before an edit: %v, want ErrStale", err)
	}
	owned(a)
	out, err := handoffs.Preview(ctx, request)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"Relay is handing you work that is under way.", "Objective\nRestore live sessions.\n", "Branch: relay/" + delegated.ID + "\n",
		"- untracked notes.md (+1 -0)\n- untracked recovery.go (+7 -0)\n", "Checkpoint 1, saved by claude on ", "Checkpoint 7, assembled by Relay for claude on ",
		"The folder has changed since checkpoint 7", "' checkpoint ack 7\n", "Restore live sessions after a reconnect.\n\nRelay gave you this task",
	} {
		if !strings.Contains(out.Text, want) {
			t.Errorf("the handoff's text lacks %q:\n%s", want, out.Text)
		}
	}
	if _, err := handoffs.Approve(ctx, out.ID); err != nil {
		t.Fatal(err)
	}
	b, err := store.WorkerAttempt(ctx, out.Receiver)
	if err != nil || b.ID != out.Attempt {
		t.Fatalf("Codex's attempt = %+v, %v; want the one the preview named", b, err)
	}

	// Codex is given the approved text, acknowledges checkpoint 7 and takes
	// the task to checkpoint 9 in the same worktree, with a commit on the way.
	until(b.Session, "got to checkpoint nine", printed("second: at checkpoint nine"))
	until(b.Session, "came to rest", reports("idle"))
	owned(b, a)
	if running := live(b.Session)[0]; running.Cwd != delegated.Worktree {
		t.Errorf("Codex runs in %s, want the task's worktree %s", running.Cwd, delegated.Worktree)
	}
	if n, err := store.Session(ctx, b.Session); err != nil || n.Prompt != "" {
		t.Errorf("Codex's first message = %q, %v; want it delivered", n.Prompt, err)
	}
	saved, err := handoffs.Checkpoints(ctx, b.Session)
	if err != nil || len(saved) != 9 || saved[7].Session != b.Session || saved[8].Session != b.Session || saved[8].Next != "Verify recovery after a forced exit." {
		t.Fatalf("checkpoints = %+v, %v; want nine, the last two by Codex", saved, err)
	}
	head := run(delegated.Worktree, "rev-parse", "HEAD")
	if saved[7].Baseline == head || saved[8].Baseline != head || saved[8].Objective != "Restore live sessions." {
		t.Errorf("checkpoints 8 and 9 = %+v and %+v; want the commit between them, and the objective kept", saved[7], saved[8])
	}
	if w, err := store.Work(ctx, b.Session); err != nil || w.Seen != 9 || w.Pending != 0 {
		t.Errorf("Codex's work = %+v, %v; want checkpoint 9 seen and nothing to acknowledge", w, err)
	}
	// Claude Code's session cannot be carried on in the worktree meanwhile.
	if err := launcher.Restart(ctx, a.Session); !errors.Is(err, session.ErrNotWriter) {
		t.Errorf("starting Claude Code again beside Codex: %v, want ErrNotWriter", err)
	}

	// Claude Code is available again, and a return is previewed. It tells
	// of everything since checkpoint 7 and of nothing before it.
	back, err := handoffs.Return(ctx, a.Session)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"Relay is bringing back work you held before.", "The last checkpoint you saw is 7.", "Baseline: " + head + "\n",
		"- modified recovery.go (+1 -0)\n- untracked recovery_test.go (+1 -0)\n",
		"Checkpoint 8, saved by codex on ", "Decisions: Serialise the subscription.\nTests: go test -race passed\nNext action: Add a concurrent case.\n",
		"Checkpoint 9, saved by codex on ", "Next action: Verify recovery after a forced exit.\n",
		"The folder has changed since checkpoint 9: the changed files are not the ones it lists.",
		"Before you change anything, acknowledge checkpoint 9 by running this command in a shell in this session:\n'" + reporter + "' checkpoint ack 9\n",
	} {
		if !strings.Contains(back.Text, want) {
			t.Errorf("the return's text lacks %q:\n%s", want, back.Text)
		}
	}
	for _, seen := range []string{"Checkpoint 6,", "Checkpoint 7,"} {
		if strings.Contains(back.Text, seen) {
			t.Errorf("the return's text repeats %q, which Claude Code has seen:\n%s", seen, back.Text)
		}
	}

	// While Codex is in the middle of a turn it cannot be shown to have
	// stopped writing, so the approval pauses and changes nothing.
	if err := client.Send(ctx, live(b.Session)[0].Address, "work"); err != nil {
		t.Fatal(err)
	}
	until(b.Session, "went to work", reports("working"))
	if _, err := handoffs.Approve(ctx, back.ID); !errors.Is(err, handoff.ErrNotReleased) {
		t.Fatalf("approving while the writer works: %v, want ErrNotReleased", err)
	}
	if tree, err := store.Worktree(ctx, delegated.Worktree); err != nil || tree.Writer != b.Session {
		t.Errorf("worktree = %+v, %v; want Codex still its writer", tree, err)
	}
	if len(live(a.Session)) != 0 {
		t.Error("Claude Code was started although the return was not carried out")
	}
	if err := client.Send(ctx, live(b.Session)[0].Address, "rest"); err != nil {
		t.Fatal(err)
	}
	until(b.Session, "came to rest", reports("idle"))

	// Approved, the return starts Claude Code's own session again in the
	// worktree, under its first attempt, with the approved text.
	if _, err := handoffs.Approve(ctx, back.ID); err != nil {
		t.Fatal(err)
	}
	until(a.Session, "started on the return", reports("working"))
	owned(a, b)
	if running := live(a.Session)[0]; running.Cwd != delegated.Worktree {
		t.Errorf("Claude Code runs in %s, want the task's worktree %s", running.Cwd, delegated.Worktree)
	}
	// Until it acknowledges, its work says that checkpoint 9 is pending.
	if w, err := store.Work(ctx, a.Session); err != nil || w.Seen != 7 || w.Pending != 9 {
		t.Errorf("Claude Code's work = %+v, %v; want checkpoint 7 seen and 9 pending", w, err)
	}
	if err := os.WriteFile(gate, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	until(a.Session, "acknowledged", printed("first: acknowledged"))
	if w, err := store.Work(ctx, a.Session); err != nil || w.Seen != 9 || w.Pending != 0 {
		t.Errorf("Claude Code's work = %+v, %v; want checkpoint 9 seen and nothing pending", w, err)
	}

	// What Codex's attempt says now is late, whichever command it uses.
	if out, ok := command(b, "checkpoint", "save", "--next", "One more thing."); ok || !strings.Contains(out, "moved on to another session") || !strings.Contains(out, "not recorded") {
		t.Errorf("a late checkpoint from Codex: succeeded %v, %q; want a refusal", ok, out)
	}
	if out, ok := command(b, "task", "complete", "Done after all."); ok || !strings.Contains(out, "moved on to a newer attempt") || !strings.Contains(out, "not recorded") {
		t.Errorf("a late result from Codex: succeeded %v, %q; want a refusal", ok, out)
	}
	if saved, err := handoffs.Checkpoints(ctx, a.Session); err != nil || len(saved) != 9 {
		t.Errorf("checkpoints = %+v, %v; want still nine", saved, err)
	}
	if inbox, err := tasks.Inbox(ctx, "parent"); err != nil || len(inbox) != 0 {
		t.Errorf("inbox = %+v, %v; want nothing from the attempt that was left behind", inbox, err)
	}
	if now, err := store.Task(ctx, delegated.ID); err != nil || now.State != storage.TaskRunning || now.Provider != "claude" {
		t.Errorf("task = %+v, %v; want it running with Claude Code", now, err)
	}
	// Claude Code, which holds the task again, can say both.
	if out, ok := command(a, "checkpoint", "save", "--tests", "forced exit recovered", "--next", "Hand it in."); !ok || out != "Saved checkpoint 10.\n" {
		t.Errorf("Claude Code's next checkpoint: succeeded %v, %q", ok, out)
	}
	if out, ok := command(a, "task", "complete", "Sessions survive a reconnect."); !ok || !strings.HasPrefix(out, "Recorded the result for task ") {
		t.Errorf("Claude Code's result: succeeded %v, %q", ok, out)
	}

	// Each session was typed to once, with its first message. Codex heard
	// nothing of the return and was not stopped.
	until(b.Session, "stayed as it was", func(now terminal.Terminal, screen string) bool {
		if count := strings.Count(screen, "second: at checkpoint nine"); count != 1 {
			t.Errorf("Codex acted on %d messages, want one; screen:\n%s", count, screen)
		}
		return now.Live()
	})
	until(a.Session, "stayed as it was", func(now terminal.Terminal, screen string) bool {
		if count := strings.Count(screen, "first: acknowledged"); count != 1 {
			t.Errorf("Claude Code acted on %d messages after the return, want one; screen:\n%s", count, screen)
		}
		return now.Live()
	})
	for _, id := range []string{a.Session, b.Session} {
		if n, err := store.Session(ctx, id); err != nil || n.Prompt != "" {
			t.Errorf("session %s has %q waiting, %v; want nothing left to type", id, n.Prompt, err)
		}
	}
}
