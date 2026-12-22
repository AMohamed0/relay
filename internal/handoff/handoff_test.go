package handoff

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/AMohamed0/relay/internal/repo"
	"github.com/AMohamed0/relay/internal/session"
	"github.com/AMohamed0/relay/internal/session/sessiontest"
	"github.com/AMohamed0/relay/internal/storage"
	"github.com/AMohamed0/relay/internal/task"
	"github.com/AMohamed0/relay/internal/terminal"
	"github.com/AMohamed0/relay/internal/terminal/coretest"
)

// standIn takes a provider's place, so no subscription is used. It reports
// its status to the core as the real providers do, and changes it when the
// person, who is the test here, types "work" or "rest".
const standIn = `#!/bin/sh
say() { printf '\033]7501;state=%s\033\\' "$1"; }
echo "session=$RELAY_SESSION attempt=$RELAY_ATTEMPT"
say idle
while IFS= read -r line; do
  case "$line" in
    work) say working;;
    rest) say idle;;
  esac
done
`

// silent takes the place of a provider that never says what it is doing.
const silent = "#!/bin/sh\necho started\nsleep 600\n"

// reporter is where the relay command would be in an installed app.
const reporter = "/Applications/Relay.app/Contents/Helpers/relay"

// clock is the time everything in these tests is dated.
var clock = time.Date(2026, 12, 14, 14, 2, 0, 0, time.UTC)

// bench is a set of handoffs on a throwaway core, with one workspace that
// is a Git repository. Claude Code and Codex have stand-ins that report
// their status. Antigravity's never does.
type bench struct {
	handoffs  *Handoffs
	tasks     *task.Tasks
	store     *storage.Store
	client    *terminal.Client
	workspace storage.Workspace
	git       string
}

func newBench(t *testing.T, ctx context.Context) *bench {
	t.Helper()
	program, err := exec.LookPath("git")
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
	b := &bench{store: store, git: program}
	bin := filepath.Join(dir, "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, script := range map[string]string{"claude": standIn, "codex": standIn, "agy": silent} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	work, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	b.run(t, work, "init", "-q", "-b", "main")
	b.write(t, work, "session.go", "package session\n")
	b.run(t, work, "add", ".")
	b.run(t, work, "commit", "-q", "-m", "start")
	b.workspace = storage.Workspace{ID: "w-1", Name: "Work", Path: work, Created: clock}
	if err := store.CreateWorkspace(ctx, b.workspace); err != nil {
		t.Fatal(err)
	}
	launcher := &session.Launcher{
		Host:  sessiontest.Direct,
		Store: store, Socket: core.Socket, Reporter: reporter, Database: filepath.Join(dir, "relay.db"),
		Support: filepath.Join(dir, "support"),
		Executable: func(name string) (string, error) {
			if name == "git" {
				return program, nil
			}
			return filepath.Join(bin, name), nil
		},
		Now: func() time.Time { return clock },
	}
	b.handoffs = &Handoffs{Store: store, Launcher: launcher}
	b.tasks = &task.Tasks{Store: store, Launcher: launcher}
	b.client = core.Dial(ctx, t)
	t.Cleanup(func() { b.client.Close() })
	return b
}

// run runs a Git command while a test sets up or changes a repository.
func (b *bench) run(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command(b.git, append([]string{"-C", dir, "-c", "user.name=Test", "-c", "user.email=test@example.com", "-c", "commit.gpgsign=false"}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func (b *bench) write(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// start begins a session the person started themselves, and waits until its
// provider says it is ready.
func (b *bench) start(t *testing.T, ctx context.Context, provider, title string) storage.Session {
	t.Helper()
	mode := map[string]string{"claude": "acceptEdits", "codex": "workspace-write", "antigravity": "accept-edits"}[provider]
	n, err := b.handoffs.Launcher.Start(ctx, session.Request{Workspace: "w-1", Provider: provider, Title: title, Mode: mode})
	if err != nil {
		t.Fatal(err)
	}
	if provider != "antigravity" {
		b.reports(t, ctx, n.ID, "idle")
	}
	return n
}

// live returns the one running terminal of a session.
func (b *bench) live(t *testing.T, ctx context.Context, id string) terminal.Terminal {
	t.Helper()
	found, err := b.client.List(ctx, map[string]string{terminal.LabelSession: id})
	if err != nil || len(found) != 1 {
		t.Fatalf("session %s has %d running terminals, %v; want 1", id, len(found), err)
	}
	return found[0]
}

// reports waits until a session's provider reports a state.
func (b *bench) reports(t *testing.T, ctx context.Context, id, state string) terminal.Terminal {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for {
		now := b.live(t, ctx, id)
		if now.Status != nil && now.Status.State == state {
			return now
		}
		if time.Now().After(deadline) {
			t.Fatalf("session %s never reported %s; status %+v", id, state, now.Status)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// says types to a session as the person would, and waits for the state its
// stand-in then reports.
func (b *bench) says(t *testing.T, ctx context.Context, id, word, state string) {
	t.Helper()
	if err := b.client.Send(ctx, b.live(t, ctx, id).Address, word); err != nil {
		t.Fatal(err)
	}
	b.reports(t, ctx, id, state)
}

// kill ends a session's program, as running into a limit or a crash would.
func (b *bench) kill(t *testing.T, ctx context.Context, id string) {
	t.Helper()
	if _, err := b.client.Kill(ctx, b.live(t, ctx, id).Address); err != nil {
		t.Fatal(err)
	}
}

// running counts the terminals with a running program.
func (b *bench) running(t *testing.T, ctx context.Context) int {
	t.Helper()
	found, err := b.client.List(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	return len(found)
}

// milestone is a checkpoint as a session would word it.
func milestone(next string) Milestone {
	return Milestone{Decisions: "Guard the reattach.", Tests: "TestReattach passed", Next: next}
}

func TestAnAssembledCheckpointSaysWhatIsGitsAndWhatIsOld(t *testing.T) {
	t.Parallel()
	now := repo.State{Repository: true, Branch: "fix/recovery", Revision: "9f8e7d", Files: []repo.File{
		{Path: "session.go", Kind: "modified", Added: 9, Removed: 1}, {Path: "session_test.go", Kind: "untracked", Added: 32},
	}}
	last := &storage.Checkpoint{
		Number: 6, Objective: "Restore live sessions without duplicate output.", Branch: "fix/recovery", Baseline: "9f8e7d",
		Files:     []repo.File{{Path: "session.go", Kind: "modified", Added: 4, Removed: 1}},
		Decisions: "Guard the reattach.", Tests: "TestReattach passed", Next: "Check simultaneous connections.",
	}

	got := Assembled("Session recovery", last, now)
	want := storage.Checkpoint{
		Assembled: true, Objective: "Restore live sessions without duplicate output.",
		Branch: "fix/recovery", Baseline: "9f8e7d", Files: now.Files,
		Decisions: "Carried over from checkpoint 6, the last one the session saved itself: Guard the reattach.",
		Tests:     "Not known for the files as they are now. At checkpoint 6: TestReattach passed",
		Next: "Compare the changed files with checkpoint 6 before going on. Relay assembled this checkpoint from Git, " +
			"because the session could not be asked. The files have changed since then. The next action recorded then: Check simultaneous connections.",
	}
	if !sameCheckpoint(got, want) {
		t.Errorf("assembled =\n%+v\nwant\n%+v", got, want)
	}
	// The same progress and the same Git state give the same checkpoint.
	if again := Assembled("Session recovery", last, now); !sameCheckpoint(again, got) {
		t.Errorf("a second assembly =\n%+v\nwant\n%+v", again, got)
	}
	// It says so when nothing moved since the session's own checkpoint.
	still := repo.State{Repository: true, Branch: last.Branch, Revision: last.Baseline, Files: last.Files}
	if got := Assembled("", last, still); !strings.Contains(got.Next, "The files are as they were then.") {
		t.Errorf("with the files unchanged, next = %q", got.Next)
	}
	// A session that said little is not made to have said more.
	quiet := &storage.Checkpoint{Number: 2, Next: "Carry on."}
	if got := Assembled("Session recovery", quiet, now); got.Objective != "Session recovery" ||
		got.Decisions != "None recorded at checkpoint 2, the last one the session saved itself." ||
		got.Tests != "Not known for the files as they are now. None were recorded at checkpoint 2." {
		t.Errorf("from a checkpoint with only a next action: %+v", got)
	}

	// With no checkpoint at all, Git is everything there is.
	bare := Assembled("Session recovery", nil, now)
	want = storage.Checkpoint{
		Assembled: true, Objective: "Session recovery", Branch: "fix/recovery", Baseline: "9f8e7d", Files: now.Files,
		Decisions: "None recorded: the session saved no checkpoint of its own.",
		Tests:     "None recorded.",
		Next: "Read the changed files to see how far the work got. Relay assembled this checkpoint from Git alone, " +
			"because the session could not be asked.",
	}
	if !sameCheckpoint(bare, want) {
		t.Errorf("assembled from Git alone =\n%+v\nwant\n%+v", bare, want)
	}
}

// sameCheckpoint compares two checkpoints, which hold a list and so cannot
// be compared with ==.
func sameCheckpoint(a, b storage.Checkpoint) bool {
	if len(a.Files) != len(b.Files) {
		return false
	}
	for i := range a.Files {
		if a.Files[i] != b.Files[i] {
			return false
		}
	}
	a.Files, b.Files = nil, nil
	return a.Work == b.Work && a.Number == b.Number && a.Session == b.Session && a.Provider == b.Provider &&
		a.Assembled == b.Assembled && a.Objective == b.Objective && a.Branch == b.Branch && a.Baseline == b.Baseline &&
		a.Decisions == b.Decisions && a.Tests == b.Tests && a.Next == b.Next && a.Created.Equal(b.Created)
}

func TestSavingACheckpointReadsTheRestFromGit(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	b := newBench(t, ctx)
	main := b.start(t, ctx, "claude", "Session recovery")
	head := b.run(t, b.workspace.Path, "rev-parse", "HEAD")
	b.write(t, b.workspace.Path, "session.go", "package session\n\nfunc Reattach() {}\n")
	b.write(t, b.workspace.Path, "notes.md", "Guard first.\n")

	first, err := b.handoffs.Save(ctx, main.ID, Milestone{Decisions: " Guard the reattach. ", Tests: "TestReattach passed", Next: "Check for races.\n"})
	if err != nil {
		t.Fatal(err)
	}
	want := storage.Checkpoint{
		Work: main.ID, Number: 1, Session: main.ID, Provider: "claude",
		// Nobody said what the work is for, so it goes by the session's title.
		Objective: "Session recovery", Branch: "main", Baseline: head,
		Files: []repo.File{
			{Path: "session.go", Kind: "modified", Added: 2}, {Path: "notes.md", Kind: "untracked", Added: 1},
		},
		Decisions: "Guard the reattach.", Tests: "TestReattach passed", Next: "Check for races.", Created: clock,
	}
	if !sameCheckpoint(first, want) {
		t.Fatalf("checkpoint =\n%+v\nwant\n%+v", first, want)
	}
	// An objective that is stated is kept by the checkpoints after it.
	if _, err := b.handoffs.Save(ctx, main.ID, Milestone{Objective: "Restore live sessions.", Next: "Add the test."}); err != nil {
		t.Fatal(err)
	}
	b.run(t, b.workspace.Path, "add", ".")
	b.run(t, b.workspace.Path, "commit", "-q", "-m", "guard")
	third, err := b.handoffs.Save(ctx, main.ID, milestone("Verify a forced exit."))
	if err != nil || third.Number != 3 || third.Objective != "Restore live sessions." || len(third.Files) != 0 ||
		third.Baseline == head || third.Baseline != b.run(t, b.workspace.Path, "rev-parse", "HEAD") {
		t.Errorf("the checkpoint after a commit = %+v, %v; want the new commit as its baseline and no changed files", third, err)
	}
	all, err := b.handoffs.Checkpoints(ctx, main.ID)
	if err != nil || len(all) != 3 || !sameCheckpoint(all[0], first) || !sameCheckpoint(all[2], third) {
		t.Errorf("checkpoints = %+v, %v; want the three that were saved", all, err)
	}

	if _, err := b.handoffs.Save(ctx, main.ID, Milestone{Decisions: "Guard the reattach.", Next: " \n"}); !errors.Is(err, ErrNoNext) {
		t.Errorf("a checkpoint without a next action: %v, want ErrNoNext", err)
	}
	if _, err := b.handoffs.Save(ctx, "nobody", milestone("Carry on.")); !errors.Is(err, storage.ErrNotFound) {
		t.Errorf("a checkpoint from a session that does not exist: %v", err)
	}

	// A task's checkpoint goes by the task's text and reads the task's own worktree.
	delegated, err := b.tasks.Delegate(ctx, task.Request{Parent: main.ID, Provider: "codex", Text: "Port the tests", Writes: true})
	if err != nil {
		t.Fatal(err)
	}
	attempt, err := b.store.Attempt(ctx, delegated.Attempt)
	if err != nil {
		t.Fatal(err)
	}
	b.write(t, delegated.Worktree, "port.go", "package session\n")
	ported, err := b.handoffs.Save(ctx, attempt.Session, milestone("Port the second file."))
	if err != nil || ported.Work != delegated.ID || ported.Number != 1 || ported.Objective != "Port the tests" || ported.Branch != "relay/"+delegated.ID ||
		len(ported.Files) != 1 || ported.Files[0] != (repo.File{Path: "port.go", Kind: "untracked", Added: 1}) {
		t.Errorf("the task's checkpoint = %+v, %v", ported, err)
	}
}

func TestAPreviewHoldsTheExactTextAndMovesNothing(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	b := newBench(t, ctx)
	main := b.start(t, ctx, "claude", "Session recovery")
	head := b.run(t, b.workspace.Path, "rev-parse", "HEAD")
	b.write(t, b.workspace.Path, "session.go", "package session\n\nfunc Reattach() {}\n")
	if _, err := b.handoffs.Save(ctx, main.ID, Milestone{
		Objective: "Restore live sessions without duplicate output.", Decisions: "Guard the reattach.", Tests: "TestReattach passed",
		Next: "Check for races during simultaneous reconnects.",
	}); err != nil {
		t.Fatal(err)
	}
	// An edit after the checkpoint is in the preview too, as Git has it now.
	b.write(t, b.workspace.Path, "notes.md", "Guard first.\n")

	preview, err := b.handoffs.Preview(ctx, Request{Session: main.ID, Provider: "codex", Mode: "workspace-write", Model: "gpt-5.2", Effort: "high"})
	if err != nil {
		t.Fatal(err)
	}
	if preview.Effort != "high" {
		t.Errorf("the preview's effort = %q, want the one the person chose", preview.Effort)
	}
	text := `Relay is handing you work that is under way. The claude session "Session recovery" held it until now and no longer writes. The person approved this handoff, and you hold the work from here.

Objective
Restore live sessions without duplicate output.

Git now
Branch: main
Baseline: ` + head + `
Changed files against the baseline:
- modified session.go (+2 -0)
- untracked notes.md (+1 -0)

Checkpoints you have not seen
Checkpoint 1, saved by claude on 2026-12-14 14:02 UTC
Objective: Restore live sessions without duplicate output.
Branch: main
Baseline: ` + head + `
Changed files against the baseline:
- modified session.go (+2 -0)
Decisions: Guard the reattach.
Tests: TestReattach passed
Next action: Check for races during simultaneous reconnects.

The folder has changed since checkpoint 1: the changed files are not the ones it lists. Git now, above, is the later reading.

Before you change anything, acknowledge checkpoint 1 by running this command in a shell in this session:
'/Applications/Relay.app/Contents/Helpers/relay' checkpoint ack 1
At each milestone, save a checkpoint, so that the work can be handed on again:
'/Applications/Relay.app/Contents/Helpers/relay' checkpoint save --decisions "<what you decided>" --tests "<tests you ran and their outcome>" --next "<what comes next>"
To read an earlier checkpoint in full, run '/Applications/Relay.app/Contents/Helpers/relay' checkpoint show <number>.`
	if preview.Text != text {
		t.Errorf("the text =\n%s\n\nwant\n%s", preview.Text, text)
	}
	if preview.Work != main.ID || preview.Sender != main.ID || preview.Return || preview.Attempt != "" ||
		preview.Provider != "codex" || preview.Mode != "workspace-write" || preview.Model != "gpt-5.2" || preview.Title != "Session recovery" ||
		preview.Branch != "main" || preview.Revision != head || len(preview.Fingerprint) != 64 || preview.Checkpoint != 1 ||
		!preview.Created.Equal(clock) || !preview.Approved.IsZero() {
		t.Errorf("the preview = %+v", preview)
	}
	// It is stored as it was shown, and nothing else has happened.
	if stored, err := b.store.Handoff(ctx, preview.ID); err != nil || stored != preview {
		t.Errorf("the stored preview = %+v, %v\nwant                 %+v", stored, err, preview)
	}
	if sessions, err := b.store.Sessions(ctx); err != nil || len(sessions) != 1 {
		t.Errorf("sessions = %+v, %v; want only the one that holds the work", sessions, err)
	}
	if w, err := b.store.Work(ctx, main.ID); err != nil || w.Holder != main.ID {
		t.Errorf("work = %+v, %v; want it still held by its session", w, err)
	}
	if n := b.running(t, ctx); n != 1 {
		t.Errorf("%d programs run, want only the session's own", n)
	}

	// What Relay could not start is refused before there is anything to approve.
	for name, r := range map[string]Request{
		"no such session":  {Session: "nobody", Provider: "codex", Mode: "workspace-write"},
		"no such provider": {Session: main.ID, Provider: "copilot", Mode: "auto"},
		"no mode":          {Session: main.ID, Provider: "codex"},
		"a mode that removes the provider's checks": {Session: main.ID, Provider: "claude", Mode: "bypassPermissions"},
	} {
		if _, err := b.handoffs.Preview(ctx, r); err == nil {
			t.Errorf("%s: a preview was made", name)
		}
	}
}

func TestApprovalStartsTheNewSessionAsTheOnlyWriter(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	b := newBench(t, ctx)
	parent := b.start(t, ctx, "claude", "Plan")
	delegated, err := b.tasks.Delegate(ctx, task.Request{Parent: parent.ID, Provider: "claude", Text: "Port the tests", Writes: true})
	if err != nil {
		t.Fatal(err)
	}
	first, err := b.store.Attempt(ctx, delegated.Attempt)
	if err != nil {
		t.Fatal(err)
	}
	b.reports(t, ctx, first.Session, "idle")
	b.write(t, delegated.Worktree, "port.go", "package session\n")
	if _, err := b.handoffs.Save(ctx, first.Session, milestone("Port the second file.")); err != nil {
		t.Fatal(err)
	}

	preview, err := b.handoffs.Preview(ctx, Request{Session: first.Session, Provider: "codex", Mode: "workspace-write", Title: "Port, carried on", Effort: "high"})
	if err != nil {
		t.Fatal(err)
	}
	if preview.Attempt == "" || preview.Attempt == first.ID || !strings.HasSuffix(preview.Text, task.Brief(reporter, "Port the tests", true)) {
		t.Fatalf("the preview = %+v; want a new attempt and the task's own brief at the end of the text", preview)
	}
	done, err := b.handoffs.Approve(ctx, preview.ID)
	if err != nil {
		t.Fatal(err)
	}
	preview.Approved = time.UnixMilli(clock.UnixMilli())
	if done != preview {
		t.Errorf("the handoff = %+v\nwant          %+v", done, preview)
	}

	if n, err := b.store.Session(ctx, done.Receiver); err != nil || n.Effort != "high" {
		t.Errorf("the receiving session = %+v, %v; want the effort the handoff was previewed with", n, err)
	}

	// The new session runs in the task's worktree as its one writer, under the new attempt.
	receiver := b.live(t, ctx, done.Receiver)
	if receiver.Cwd != delegated.Worktree {
		t.Errorf("the receiver runs in %s, want the task's worktree %s", receiver.Cwd, delegated.Worktree)
	}
	if tree, err := b.store.Worktree(ctx, delegated.Worktree); err != nil || tree.Writer != done.Receiver {
		t.Errorf("worktree = %+v, %v; want the receiver as its one writer", tree, err)
	}
	if now, err := b.store.Task(ctx, delegated.ID); err != nil || now.Attempt != done.Attempt || now.Provider != "codex" || now.State != storage.TaskRunning {
		t.Errorf("task = %+v, %v; want it running under the receiver's attempt", now, err)
	}
	if attempt, err := b.store.WorkerAttempt(ctx, done.Receiver); err != nil || attempt.ID != done.Attempt || attempt.State != storage.AttemptRunning {
		t.Errorf("the receiver's attempt = %+v, %v", attempt, err)
	}
	// Its first message is the text that was approved, and it has checkpoint 1 to acknowledge.
	if n, err := b.store.Session(ctx, done.Receiver); err != nil || n.Prompt != preview.Text || n.Provider != "codex" || n.Title != "Port, carried on" || n.Mode != "workspace-write" {
		t.Errorf("the receiver = %+v, %v", n, err)
	}
	if w, err := b.store.Work(ctx, done.Receiver); err != nil || w.Holder != done.Receiver || w.Pending != 1 {
		t.Errorf("the receiver's work = %+v, %v; want it held, with checkpoint 1 to acknowledge", w, err)
	}

	// The sender was neither stopped nor typed to. It is parked, and has lost its say.
	if sender := b.live(t, ctx, first.Session); sender.Status == nil || sender.Status.State != "idle" {
		t.Errorf("the sender = %+v; want it still running, idle", sender)
	}
	if _, err := b.handoffs.Save(ctx, first.Session, milestone("One more thing.")); !errors.Is(err, storage.ErrNotHolder) {
		t.Errorf("a checkpoint from the sender: %v, want ErrNotHolder", err)
	}
	if _, _, err := b.tasks.Complete(ctx, task.Worker{Session: first.Session, Task: delegated.ID, Attempt: first.ID}, "Done."); !errors.Is(err, storage.ErrStale) {
		t.Errorf("a result from the sender: %v, want ErrStale", err)
	}
	// Were its program to end, it could not be carried on in the worktree.
	b.kill(t, ctx, first.Session)
	if err := b.handoffs.Launcher.Restart(ctx, first.Session); !errors.Is(err, session.ErrNotWriter) {
		t.Errorf("starting the sender again in the worktree: %v, want ErrNotWriter", err)
	}

	// A preview is carried out once.
	if _, err := b.handoffs.Approve(ctx, preview.ID); !errors.Is(err, storage.ErrApproved) {
		t.Errorf("approving again: %v, want ErrApproved", err)
	}
	if _, err := b.handoffs.Approve(ctx, "no-such-preview"); !errors.Is(err, storage.ErrNotFound) {
		t.Errorf("approving a preview that does not exist: %v", err)
	}
	if n := b.running(t, ctx); n != 2 {
		t.Errorf("%d programs run, want the parent and the receiver", n)
	}
}

func TestAPreviewGoesStaleWhenTheWorkChangesBeforeApproval(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	b := newBench(t, ctx)
	main := b.start(t, ctx, "claude", "Session recovery")
	b.write(t, b.workspace.Path, "session.go", "package session\n\nfunc Reattach() {}\n")
	if _, err := b.handoffs.Save(ctx, main.ID, milestone("Check for races.")); err != nil {
		t.Fatal(err)
	}
	preview := func() storage.Handoff {
		t.Helper()
		p, err := b.handoffs.Preview(ctx, Request{Session: main.ID, Provider: "codex", Mode: "workspace-write"})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	// refused approves a preview that was made before a change, and checks
	// that the approval is refused for that reason and moves nothing.
	refused := func(p storage.Handoff, reason string) {
		t.Helper()
		_, err := b.handoffs.Approve(ctx, p.ID)
		if !errors.Is(err, ErrStale) || !strings.Contains(err.Error(), reason) {
			t.Errorf("approval after %s: %v; want ErrStale saying so", reason, err)
		}
		if w, err := b.store.Work(ctx, main.ID); err != nil || w.Holder != main.ID {
			t.Errorf("work = %+v, %v; want it still held by its session", w, err)
		}
		if sessions, err := b.store.Sessions(ctx); err != nil || len(sessions) != 1 {
			t.Errorf("sessions = %+v, %v; want no new session", sessions, err)
		}
		if n := b.running(t, ctx); n != 1 {
			t.Errorf("%d programs run, want only the session's own", n)
		}
		if stored, err := b.store.Handoff(ctx, p.ID); err != nil || !stored.Approved.IsZero() {
			t.Errorf("the preview = %+v, %v; want it not approved", stored, err)
		}
	}

	// A file changes, with every line count as it was.
	stale := preview()
	b.write(t, b.workspace.Path, "session.go", "package session\n\nfunc Reattachd() {}\n")
	refused(stale, "files changed")

	// A commit lands.
	stale = preview()
	b.run(t, b.workspace.Path, "commit", "-q", "-a", "-m", "guard")
	refused(stale, "a commit landed")

	// The session saves another checkpoint.
	stale = preview()
	if _, err := b.handoffs.Save(ctx, main.ID, milestone("Verify a forced exit.")); err != nil {
		t.Fatal(err)
	}
	refused(stale, "a checkpoint was saved")

	// Another branch is checked out.
	stale = preview()
	b.run(t, b.workspace.Path, "checkout", "-q", "-b", "fix/recovery")
	refused(stale, "another branch is checked out")

	// A fresh preview of the work as it is now goes through, and outdates the others.
	fresh, other := preview(), preview()
	done, err := b.handoffs.Approve(ctx, fresh.ID)
	if err != nil {
		t.Fatal(err)
	}
	if w, err := b.store.Work(ctx, main.ID); err != nil || w.Holder != done.Receiver {
		t.Errorf("work = %+v, %v; want it held by the receiver", w, err)
	}
	if _, err := b.handoffs.Approve(ctx, other.ID); !errors.Is(err, ErrStale) || !strings.Contains(err.Error(), "another session holds the work now") {
		t.Errorf("approving a second preview of work that has moved: %v, want ErrStale", err)
	}
	if n := b.running(t, ctx); n != 2 {
		t.Errorf("%d programs run, want the sender and one receiver", n)
	}
}

func TestApprovalChangesNothingUnlessTheWriterIsShownToHaveStopped(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	b := newBench(t, ctx)
	parent := b.start(t, ctx, "claude", "Plan")
	delegated, err := b.tasks.Delegate(ctx, task.Request{Parent: parent.ID, Provider: "claude", Text: "Port the tests", Writes: true})
	if err != nil {
		t.Fatal(err)
	}
	first, err := b.store.Attempt(ctx, delegated.Attempt)
	if err != nil {
		t.Fatal(err)
	}
	b.reports(t, ctx, first.Session, "idle")
	preview, err := b.handoffs.Preview(ctx, Request{Session: first.Session, Provider: "codex", Mode: "workspace-write"})
	if err != nil {
		t.Fatal(err)
	}
	// paused approves and checks that the approval is refused and nothing moved.
	paused := func(h *Handoffs, id, holder, reason string) {
		t.Helper()
		_, err := h.Approve(ctx, id)
		if !errors.Is(err, ErrNotReleased) || !strings.Contains(err.Error(), reason) {
			t.Errorf("approval: %v; want ErrNotReleased because %s", err, reason)
		}
		if w, err := b.store.Work(ctx, holder); err != nil || w.Holder != holder {
			t.Errorf("work = %+v, %v; want it still held by %s", w, err, holder)
		}
		if stored, err := b.store.Handoff(ctx, id); err != nil || !stored.Approved.IsZero() {
			t.Errorf("the preview = %+v, %v; want it not approved", stored, err)
		}
	}
	untouched := func() {
		t.Helper()
		if now, err := b.store.Task(ctx, delegated.ID); err != nil || now.Attempt != first.ID || now.Provider != "claude" || now.State != storage.TaskRunning {
			t.Errorf("task = %+v, %v; want it as it was", now, err)
		}
		if tree, err := b.store.Worktree(ctx, delegated.Worktree); err != nil || tree.Writer != first.Session {
			t.Errorf("worktree = %+v, %v; want the sender still its writer", tree, err)
		}
		if sessions, err := b.store.Sessions(ctx); err != nil || len(sessions) != 2 {
			t.Errorf("sessions = %+v, %v; want only the parent and the worker", sessions, err)
		}
		if n := b.running(t, ctx); n != 2 {
			t.Errorf("%d programs run, want only the parent and the worker", n)
		}
	}

	// The writer is in the middle of a turn.
	b.says(t, ctx, first.Session, "work", "working")
	paused(b.handoffs, preview.ID, first.Session, "its program reports itself working")
	untouched()

	// The core cannot be asked.
	deaf := *b.handoffs.Launcher
	deaf.Socket = filepath.Join(t.TempDir(), "no-core.sock")
	b.says(t, ctx, first.Session, "rest", "idle")
	paused(&Handoffs{Store: b.store, Launcher: &deaf}, preview.ID, first.Session, "the core could not be asked")
	untouched()

	// A writer that never says what it is doing cannot be shown to have stopped either.
	quiet := b.start(t, ctx, "antigravity", "Notes")
	unknown, err := b.handoffs.Preview(ctx, Request{Session: quiet.ID, Provider: "codex", Mode: "workspace-write"})
	if err != nil {
		t.Fatal(err)
	}
	paused(b.handoffs, unknown.ID, quiet.ID, "has not said what it is doing")
	// Once its program has gone, it has.
	b.kill(t, ctx, quiet.ID)
	if _, err := b.handoffs.Approve(ctx, unknown.ID); err != nil {
		t.Errorf("approval after the writer's program ended: %v", err)
	}

	// The same preview goes through once the writer is parked: nothing else changed.
	done, err := b.handoffs.Approve(ctx, preview.ID)
	if err != nil {
		t.Fatal(err)
	}
	if tree, err := b.store.Worktree(ctx, delegated.Worktree); err != nil || tree.Writer != done.Receiver {
		t.Errorf("worktree = %+v, %v; want the receiver as its one writer", tree, err)
	}
}

func TestAReturnTellsTheSessionWhatItHasNotSeen(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	b := newBench(t, ctx)
	first := b.start(t, ctx, "claude", "Session recovery")
	b.write(t, b.workspace.Path, "session.go", "package session\n\nfunc Reattach() {}\n")
	if _, err := b.handoffs.Save(ctx, first.ID, Milestone{Objective: "Restore live sessions.", Decisions: "Guard the reattach.", Next: "Check for races."}); err != nil {
		t.Fatal(err)
	}
	if _, err := b.handoffs.Return(ctx, first.ID); !errors.Is(err, ErrHolds) {
		t.Errorf("a return to the session that holds the work: %v, want ErrHolds", err)
	}
	out, err := b.handoffs.Preview(ctx, Request{Session: first.ID, Provider: "codex", Mode: "workspace-write"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.handoffs.Approve(ctx, out.ID); err != nil {
		t.Fatal(err)
	}
	second := out.Receiver
	b.reports(t, ctx, second, "idle")

	// The receiver acknowledges what it was handed, and takes the work two checkpoints on.
	if _, err := b.handoffs.Save(ctx, second, milestone("Too soon.")); !errors.Is(err, storage.ErrUnacknowledged) {
		t.Errorf("a checkpoint before the acknowledgement: %v, want ErrUnacknowledged", err)
	}
	if recorded, err := b.handoffs.Acknowledge(ctx, second, 1); err != nil || !recorded {
		t.Fatalf("the acknowledgement: recorded %v, %v", recorded, err)
	}
	b.write(t, b.workspace.Path, "session.go", "package session\n\nimport \"sync\"\n\nvar mu sync.Mutex\n\nfunc Reattach() {}\n")
	if _, err := b.handoffs.Save(ctx, second, Milestone{Decisions: "Serialise the subscription.", Tests: "go test -race passed", Next: "Add a concurrent case."}); err != nil {
		t.Fatal(err)
	}
	b.run(t, b.workspace.Path, "commit", "-q", "-a", "-m", "serialise")
	head := b.run(t, b.workspace.Path, "rev-parse", "HEAD")
	if _, err := b.handoffs.Save(ctx, second, Milestone{Tests: "go test -race passed", Next: "Verify a forced exit."}); err != nil {
		t.Fatal(err)
	}
	// And edits once more after its last checkpoint.
	b.write(t, b.workspace.Path, "late.md", "One more thing.\n")

	// The first session's program is still there, parked. The work comes
	// back to it without a second program.
	back, err := b.handoffs.Return(ctx, first.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !back.Return || back.Sender != second || back.Receiver != first.ID || back.Provider != "claude" || back.Checkpoint != 3 || back.Revision != head {
		t.Errorf("the return = %+v", back)
	}
	for _, want := range []string{
		`Relay is bringing back work you held before. The codex session "Session recovery" carried it on meanwhile and no longer writes.`,
		"The last checkpoint you saw is 1.",
		"Baseline: " + head + "\nChanged files against the baseline:\n- untracked late.md (+1 -0)\n",
		"Checkpoint 2, saved by codex on 2026-12-14 14:02 UTC\nObjective: Restore live sessions.\n",
		"Decisions: Serialise the subscription.\nTests: go test -race passed\nNext action: Add a concurrent case.\n",
		"Checkpoint 3, saved by codex on 2026-12-14 14:02 UTC\n",
		"Changed files against the baseline: none\nDecisions: none recorded\nTests: go test -race passed\nNext action: Verify a forced exit.\n",
		"The folder has changed since checkpoint 3: the changed files are not the ones it lists.",
		"acknowledge checkpoint 3 by running this command in a shell in this session:\n'" + reporter + "' checkpoint ack 3\n",
	} {
		if !strings.Contains(back.Text, want) {
			t.Errorf("the return's text lacks %q:\n%s", want, back.Text)
		}
	}
	if strings.Contains(back.Text, "Checkpoint 1, saved") {
		t.Errorf("the return's text repeats a checkpoint the session has seen:\n%s", back.Text)
	}
	if _, err := b.handoffs.Approve(ctx, back.ID); err != nil {
		t.Fatal(err)
	}
	if w, err := b.store.Work(ctx, first.ID); err != nil || w.Holder != first.ID || w.Seen != 1 || w.Pending != 3 {
		t.Errorf("the first session's work = %+v, %v; want it back, with checkpoint 3 to acknowledge", w, err)
	}
	if n, err := b.store.Session(ctx, first.ID); err != nil || n.Prompt != back.Text {
		t.Errorf("the first session's waiting message = %q, %v; want the return's text", n.Prompt, err)
	}
	if n := b.running(t, ctx); n != 2 {
		t.Errorf("%d programs run, want the two sessions and no third", n)
	}
	// What the session it came back from says now is late.
	if _, err := b.handoffs.Save(ctx, second, milestone("One more thing.")); !errors.Is(err, storage.ErrNotHolder) {
		t.Errorf("a late checkpoint: %v, want ErrNotHolder", err)
	}
	if _, err := b.handoffs.Acknowledge(ctx, second, 3); !errors.Is(err, storage.ErrNotHolder) {
		t.Errorf("a late acknowledgement: %v, want ErrNotHolder", err)
	}
	if recorded, err := b.handoffs.Acknowledge(ctx, first.ID, 3); err != nil || !recorded {
		t.Errorf("the acknowledgement of checkpoint 3: recorded %v, %v", recorded, err)
	}
	if fourth, err := b.handoffs.Save(ctx, first.ID, milestone("Hand it in.")); err != nil || fourth.Number != 4 {
		t.Errorf("the checkpoint after the return = %+v, %v; want number 4", fourth, err)
	}

	// A session whose program has gone is started again for a return, in a
	// new conversation when its provider never named the old one.
	again, err := b.handoffs.Preview(ctx, Request{Session: first.ID, Provider: "codex", Mode: "workspace-write"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.handoffs.Approve(ctx, again.ID); err != nil {
		t.Fatal(err)
	}
	b.kill(t, ctx, first.ID)
	back, err = b.handoffs.Return(ctx, first.ID)
	if err != nil {
		t.Fatal(err)
	}
	// The third session reports itself idle a moment after it starts.
	b.reports(t, ctx, again.Receiver, "idle")
	if _, err := b.handoffs.Approve(ctx, back.ID); err != nil {
		t.Fatal(err)
	}
	if restarted := b.live(t, ctx, first.ID); restarted.Cwd != b.workspace.Path {
		t.Errorf("the first session runs again in %s, want %s", restarted.Cwd, b.workspace.Path)
	}
	if strings.Contains(back.Text, "acknowledge checkpoint") || !strings.Contains(back.Text, "You have seen every checkpoint. The latest is 4, and its next action is: Hand it in.") {
		t.Errorf("a return with nothing new asks for an acknowledgement:\n%s", back.Text)
	}
	if w, err := b.store.Work(ctx, first.ID); err != nil || w.Holder != first.ID || w.Pending != 0 {
		t.Errorf("the first session's work = %+v, %v; want it back with nothing to acknowledge", w, err)
	}

	// Work does not go back to a session the person ended.
	if err := b.handoffs.Launcher.End(ctx, second); err != nil {
		t.Fatal(err)
	}
	if _, err := b.handoffs.Return(ctx, second); !errors.Is(err, ErrEnded) {
		t.Errorf("a return to an ended session: %v, want ErrEnded", err)
	}
}

// A receiver is told who decided. Autopilot's handoff never claims that a
// person approved it, and a person cannot approve one in Autopilot's name.
func TestTheReceiverIsToldWhetherAPersonOrAutopilotDecided(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	b := newBench(t, ctx)
	main := b.start(t, ctx, "claude", "Session recovery")
	request := Request{Session: main.ID, Provider: "codex", Mode: "workspace-write"}

	asked, err := b.handoffs.Preview(ctx, request)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(asked.Text, "The person approved this handoff, and you hold the work from here.") || strings.Contains(asked.Text, "Autopilot") {
		t.Errorf("a person's handoff says:\n%s", asked.Text)
	}
	auto := *b.handoffs
	auto.Auto = true
	routed, err := auto.Preview(ctx, request)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(routed.Text, "Autopilot is on for this workspace, and Relay made this handoff under its rules, and you hold the work from here.") || strings.Contains(routed.Text, "person approved") {
		t.Errorf("Autopilot's handoff says:\n%s", routed.Text)
	}
	// What Autopilot prepared is not what a person's approval would send.
	b.reports(t, ctx, main.ID, "idle")
	if _, err := b.handoffs.Approve(ctx, routed.ID); !errors.Is(err, ErrStale) {
		t.Errorf("a person approving Autopilot's preview: %v, want ErrStale", err)
	}
}

// A worker that takes a task over is told what the task is checked against.
func TestAHandoffOfATaskNamesItsCriteria(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	b := newBench(t, ctx)
	parent := b.start(t, ctx, "claude", "Plan")
	const criteria = "Quote every field that holds a comma."
	made, err := b.tasks.Delegate(ctx, task.Request{Parent: parent.ID, Provider: "claude", Text: "Export the table as CSV", Criteria: criteria, Writes: true})
	if err != nil {
		t.Fatal(err)
	}
	attempt, err := b.store.Attempt(ctx, made.Attempt)
	if err != nil {
		t.Fatal(err)
	}
	preview, err := b.handoffs.Preview(ctx, Request{Session: attempt.Session, Provider: "codex", Mode: "workspace-write"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(preview.Text, criteria) {
		t.Errorf("the receiver is not told the criteria:\n%s", preview.Text)
	}
}

func TestOnlyManualPreviewsIncludeGeneratedSummaries(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	b := newBench(t, ctx)
	s := b.start(t, ctx, "claude", "Recover sessions")
	b.write(t, b.workspace.Path, "session.go", "package session\n// tracked change\n")
	b.write(t, b.workspace.Path, "untracked", "private")
	b.handoffs.Summarize = func(_ context.Context, objective string, patch func() (string, error)) (string, string) {
		diff, err := patch()
		if err != nil || objective != s.Title || !strings.Contains(diff, "+// tracked change") || strings.Contains(diff, "private") {
			t.Fatalf("objective %q, patch %q: %v", objective, diff, err)
		}
		return "Generated decision", "Generated action"
	}
	c, err := b.handoffs.Assemble(ctx, s.ID)
	if err != nil || !c.Assembled || c.Decisions != summaryLabel+"Generated decision" || c.Next != summaryLabel+"Generated action" || c.Tests != "None recorded." {
		t.Fatalf("checkpoint %+v, %v", c, err)
	}
	request := Request{Session: s.ID, Provider: "codex", Mode: "read-only"}
	preview, err := b.handoffs.Preview(ctx, request)
	if err != nil || !strings.Contains(preview.Text, summaryLabel+"Generated action") {
		t.Fatalf("missing review: %v", err)
	}
	b.handoffs.Auto = true
	auto, err := b.handoffs.Preview(ctx, request)
	if err != nil || strings.Contains(auto.Text, "Generated") {
		t.Fatalf("unreviewed summary in automatic handoff: %v", err)
	}
}

func TestCodexFullAccessRequiresManualConfirmation(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	b := newBench(t, ctx)
	main := b.start(t, ctx, "claude", "Permissions")
	if _, err := b.handoffs.Assemble(ctx, main.ID); err != nil {
		t.Fatal(err)
	}
	request := Request{Session: main.ID, Provider: "codex", Mode: "danger-full-access"}
	if _, err := b.handoffs.Preview(ctx, request); err == nil {
		t.Fatal("unconfirmed full access")
	}
	request.ConfirmedOpen = true
	b.handoffs.Auto = true
	if _, err := b.handoffs.Preview(ctx, request); err == nil {
		t.Fatal("automatic full access")
	}
	b.handoffs.Auto = false
	p, err := b.handoffs.Preview(ctx, request)
	if err != nil || p.Mode != request.Mode {
		t.Fatalf("confirmed mode=%q err=%v", p.Mode, err)
	}
}

// A session started with a folder of its own hands that folder on with its
// work. The receiver runs there as its one writer, and the sender can no
// longer be started in it.
func TestAHandoffCarriesASessionsOwnFolder(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	b := newBench(t, ctx)
	var folder string
	first, err := b.handoffs.Launcher.Start(ctx, session.Request{
		Workspace: b.workspace.ID, Provider: "claude", Title: "Own folder", Mode: "acceptEdits",
		Stored: func(ctx context.Context, n storage.Session) error {
			path, err := task.FolderFor(b.handoffs.Launcher.Support, b.workspace.ID, n.ID)
			if err != nil {
				return err
			}
			folder = path
			tree := storage.Worktree{Path: path, Workspace: b.workspace.ID, Branch: "relay/own-folder", Writer: n.ID, Reserved: clock}
			if err := b.store.CreateWorktree(ctx, tree); err != nil {
				return err
			}
			return task.MakeWorktree(ctx, b.store, b.git, b.workspace.Path, tree, "")
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if sender := b.live(t, ctx, first.ID); sender.Cwd != folder {
		t.Fatalf("the session runs in %s, want its own folder %s", sender.Cwd, folder)
	}
	b.reports(t, ctx, first.ID, "idle")
	b.write(t, folder, "own.go", "package session\n")
	// The checkout has changes of the person's own, which are no part of this work.
	b.write(t, b.workspace.Path, "elsewhere.go", "package session\n")
	saved, err := b.handoffs.Save(ctx, first.ID, milestone("Finish it."))
	if err != nil {
		t.Fatal(err)
	}
	if saved.Branch != "relay/own-folder" || len(saved.Files) != 1 || saved.Files[0].Path != "own.go" {
		t.Errorf("the checkpoint = %+v, want the session's own branch and file", saved)
	}
	request := Request{Session: first.ID, Provider: "codex", Mode: "workspace-write", Title: "Own folder, carried on"}
	early, err := b.handoffs.Preview(ctx, request)
	if err != nil {
		t.Fatal(err)
	}
	if early.Branch != "relay/own-folder" || !strings.Contains(early.Text, "own.go") || strings.Contains(early.Text, "elsewhere.go") {
		t.Errorf("the receiver would be told of the checkout, not of the session's folder:\n%s", early.Text)
	}
	// Work in the folder outdates a preview, and work in the checkout does not.
	b.write(t, folder, "later.go", "package session\n")
	if _, err := b.handoffs.Approve(ctx, early.ID); !errors.Is(err, ErrStale) {
		t.Fatalf("approved after the session's folder changed: %v, want ErrStale", err)
	}
	preview, err := b.handoffs.Preview(ctx, request)
	if err != nil {
		t.Fatal(err)
	}
	b.write(t, b.workspace.Path, "elsewhere.go", "package session\n\nvar moved = true\n")
	done, err := b.handoffs.Approve(ctx, preview.ID)
	if err != nil {
		t.Fatal(err)
	}
	if receiver := b.live(t, ctx, done.Receiver); receiver.Cwd != folder {
		t.Errorf("the receiver runs in %s, want the sender's folder %s", receiver.Cwd, folder)
	}
	if tree, err := b.store.SessionWorktree(ctx, done.Receiver); err != nil || tree.Path != folder || tree.Writer != done.Receiver {
		t.Errorf("the receiver's folder = %+v, %v; want it as the one writer", tree, err)
	}
	b.kill(t, ctx, first.ID)
	if err := b.handoffs.Launcher.Restart(ctx, first.ID); !errors.Is(err, session.ErrNotWriter) {
		t.Errorf("starting the sender again: %v, want ErrNotWriter", err)
	}
}
