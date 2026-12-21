package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/AMohamed0/relay/internal/notify"
	"github.com/AMohamed0/relay/internal/storage"
	"github.com/AMohamed0/relay/internal/terminal"
	"github.com/AMohamed0/relay/internal/terminal/coretest"
)

var taskTime = time.UnixMilli(1_797_165_000_000)

// relay runs one command in this process, as the session the environment
// names would, and returns its exit code and what it printed.
func relay(t *testing.T, env map[string]string, stdin string, args ...string) (int, string, string) {
	t.Helper()
	for _, name := range []string{"RELAY_SESSION", "RELAY_TASK", "RELAY_ATTEMPT", "RELAY_SOCKET"} {
		t.Setenv(name, env[name])
	}
	var stdout, stderr bytes.Buffer
	code := run(args, strings.NewReader(stdin), &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

// listed returns the inbox as "relay inbox --json" prints it for a session.
func listed(t *testing.T, session string) []item {
	t.Helper()
	code, stdout, stderr := relay(t, map[string]string{"RELAY_SESSION": session}, "", "inbox", "--json")
	if code != 0 {
		t.Fatalf("relay inbox --json: exit %d: %s", code, stderr)
	}
	var items []item
	if err := json.Unmarshal([]byte(stdout), &items); err != nil {
		t.Fatalf("relay inbox --json printed %q: %v", stdout, err)
	}
	return items
}

// delegated stores a workspace, a parent session and one task with its
// worker, as "relay task delegate" leaves them, and returns the worker's
// environment.
func delegated(t *testing.T, ctx context.Context) (*storage.Store, map[string]string) {
	t.Helper()
	db := filepath.Join(t.TempDir(), "relay.db")
	t.Setenv("RELAY_DB", db)
	store, err := storage.Open(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	if err := store.CreateWorkspace(ctx, storage.Workspace{ID: "w-1", Name: "Work", Path: "/work", Created: taskTime}); err != nil {
		t.Fatal(err)
	}
	if err := store.CreateSession(ctx, storage.Session{ID: "parent", Workspace: "w-1", Provider: "claude", Title: "Plan", Mode: "manual", Created: taskTime}); err != nil {
		t.Fatal(err)
	}
	task := storage.Task{ID: "task-1", Workspace: "w-1", Parent: "parent", Provider: "codex", Text: "Review the parser", Attempt: "attempt-1", Created: taskTime}
	if err := store.CreateDelegation(ctx, task, workerSession("worker-1"), ""); err != nil {
		t.Fatal(err)
	}
	return store, map[string]string{"RELAY_SESSION": "worker-1", "RELAY_TASK": "task-1", "RELAY_ATTEMPT": "attempt-1"}
}

func workerSession(id string) storage.Session {
	return storage.Session{ID: id, Workspace: "w-1", Provider: "codex", Title: "Review the parser", Mode: "read-only", Created: taskTime}
}

func TestAWorkerReportsThroughTheCommandWithNoWindowOpen(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	core := coretest.Start(t)
	dir := t.TempDir()
	reporter := buildReporter(t, ctx, dir)
	db := filepath.Join(dir, "relay.db")
	t.Setenv("RELAY_DB", db)
	store, err := storage.Open(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	work, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := store.CreateWorkspace(ctx, storage.Workspace{ID: "w-1", Name: "Work", Path: work, Created: taskTime}); err != nil {
		t.Fatal(err)
	}
	if err := store.CreateSession(ctx, storage.Session{ID: "parent", Workspace: "w-1", Provider: "claude", Title: "Plan", Mode: "manual", Created: taskTime}); err != nil {
		t.Fatal(err)
	}
	// The stand-in for Codex does its task at once and reports the result
	// twice, as a worker unsure of its first report would. The stand-in for
	// Claude Code only waits. Neither uses a subscription. Each runs under
	// Relay's own host, as a real provider does. The host reads what its
	// provider prints as the provider's side of a conversation, so the
	// stand-in says what it has to say on standard error, which the host
	// leaves on the session's terminal.
	bin := filepath.Join(dir, "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	// Each says a version when asked, as the real programs do.
	reports := "#!/bin/sh\n[ \"$1\" = --version ] && { echo 0.1.0; exit 0; }\n" +
		"'" + reporter + "' task complete 'The parser misses empty input.' >&2\n" +
		"'" + reporter + "' task complete 'The parser misses empty input.' >&2\n" +
		"echo reported >&2\nsleep 600\n"
	for name, script := range map[string]string{"codex": reports, "claude": "#!/bin/sh\n[ \"$1\" = --version ] && { echo 0.1.0; exit 0; }\necho waiting\nsleep 600\n"} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// command runs the built relay as the parent session would from its shell.
	command := func(args ...string) string {
		t.Helper()
		cmd := exec.CommandContext(ctx, reporter, args...)
		cmd.Env = append(os.Environ(), "RELAY_SESSION=parent", "RELAY_SOCKET="+core.Socket, "RELAY_CHATS="+chats(t), "PATH="+bin+":/usr/bin:/bin")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("relay %s: %v\n%s", strings.Join(args, " "), err, out)
		}
		return string(out)
	}

	// The workspace asks first, as every workspace does to begin with: the
	// session's request waits for the person and starts nothing.
	if out := command("task", "delegate", "--provider", "codex", "Review", "the", "parser"); !strings.HasPrefix(out, "Asked the person to approve this delegation.") {
		t.Fatalf("in a workspace that asks first, relay task delegate printed %q", out)
	}
	waiting, err := store.Proposals(ctx)
	if err != nil || len(waiting) != 1 || waiting[0].Provider != "codex" || waiting[0].Text != "Review the parser" {
		t.Fatalf("waiting for approval: %+v, %v; want the one request", waiting, err)
	}
	if sessions, err := store.Sessions(ctx); err != nil || len(sessions) != 1 {
		t.Fatalf("before any approval, sessions = %+v, %v; want only the parent", sessions, err)
	}
	// The person declines that one and switches Autopilot on, which is their standing yes.
	if _, err := store.Decide(ctx, waiting[0].ID, storage.Declined, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := store.SetAutopilot(ctx, "w-1", true); err != nil {
		t.Fatal(err)
	}

	// The parent delegates and is told at once. No window is open: nothing
	// here follows the core's events or serves a page.
	if out := command("task", "delegate", "--provider", "codex", "Review", "the", "parser"); !strings.HasPrefix(out, "Delegated task ") {
		t.Fatalf("relay task delegate printed %q", out)
	}
	sessions, err := store.Sessions(ctx)
	if err != nil || len(sessions) != 2 {
		t.Fatalf("sessions = %+v, %v; want the parent and one worker", sessions, err)
	}
	// What started without asking is written down for the person to see.
	if steps, err := store.Steps(ctx, "w-1", time.Now().Add(-time.Minute)); err != nil || len(steps) != 1 || steps[0].Text != `"Review the parser" went to codex, as its session asked` {
		t.Errorf("the log = %+v, %v; want the one delegation", steps, err)
	}
	worker := sessions[1]
	client := core.Dial(ctx, t)
	defer client.Close()
	running, err := client.List(ctx, map[string]string{terminal.LabelSession: worker.ID})
	if err != nil || len(running) != 1 {
		t.Fatalf("the worker has %d live terminals, %v; want 1", len(running), err)
	}
	deadline := time.Now().Add(30 * time.Second)
	for {
		read, err := client.Read(ctx, running[0].Address)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(read.Text, "reported") {
			if !strings.Contains(read.Text, "Recorded the result for task ") || !strings.Contains(read.Text, " already has this result. Nothing changed.") {
				t.Errorf("the worker's two reports printed:\n%s", read.Text)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the worker never reported; screen:\n%s", read.Text)
		}
		time.Sleep(50 * time.Millisecond)
	}

	// Reopening finds one inbox item for the two reports.
	inbox := listed(t, "parent")
	if len(inbox) != 1 || inbox[0].Kind != "result" || inbox[0].Text != "The parser misses empty input." || inbox[0].Read {
		t.Fatalf("inbox = %+v, want the one unread result", inbox)
	}
	attempt, err := store.WorkerAttempt(ctx, worker.ID)
	if err != nil || inbox[0].Task != attempt.Task || inbox[0].Attempt != attempt.ID {
		t.Errorf("the item is filed under %s and %s, want the worker's %+v, %v", inbox[0].Task, inbox[0].Attempt, attempt, err)
	}
	if task, err := store.Task(ctx, attempt.Task); err != nil || task.State != storage.TaskCompleted || task.Text != "Review the parser" || task.Worktree != "" {
		t.Errorf("task = %+v, %v; want the read-only task completed", task, err)
	}
	// Relay typed nothing to the worker: its first message still waits. It
	// names the relay that delegated, by its real path.
	resolved, err := filepath.EvalSymlinks(reporter)
	if err != nil {
		t.Fatal(err)
	}
	if now, err := store.Session(ctx, worker.ID); err != nil || !strings.Contains(now.Prompt, "'"+resolved+"' task complete") {
		t.Errorf("the worker's first message = %q, %v; want it waiting, naming this relay", now.Prompt, err)
	}

	// A second worker reports, and its reporter is killed after the report is
	// committed and before it prints. The worker saw nothing, so it reports
	// again: the storage layer stands in for the reporter that died.
	command("task", "delegate", "--provider", "claude", "--title", "Docs", "Check the docs")
	sessions, err = store.Sessions(ctx)
	if err != nil || len(sessions) != 3 || sessions[2].Title != "Docs" {
		t.Fatalf("sessions = %+v, %v; want a second worker", sessions, err)
	}
	second, err := store.WorkerAttempt(ctx, sessions[2].ID)
	if err != nil {
		t.Fatal(err)
	}
	died := storage.Report{Session: second.Session, Task: second.Task, Attempt: second.ID, Kind: storage.Result, Text: "The docs are current."}
	if _, stored, err := store.Report(ctx, died, time.Now()); err != nil || !stored {
		t.Fatalf("the report that was committed: stored %v, %v", stored, err)
	}
	env := map[string]string{"RELAY_SESSION": second.Session, "RELAY_TASK": second.Task, "RELAY_ATTEMPT": second.ID}
	code, stdout, stderr := relay(t, env, "", "task", "complete", "The docs are current.")
	if code != 0 || !strings.Contains(stdout, "already has this result") {
		t.Errorf("reporting again after the crash: exit %d, %q, %q; want success and no change", code, stdout, stderr)
	}
	inbox = listed(t, "parent")
	if len(inbox) != 2 || inbox[1].Task != second.Task || inbox[1].Text != "The docs are current." {
		t.Fatalf("inbox = %+v, want one item per task", inbox)
	}

	// Reading an item is remembered.
	if code, _, stderr := relay(t, map[string]string{"RELAY_SESSION": "parent"}, "", "inbox", "read", "1"); code != 0 {
		t.Fatalf("relay inbox read: exit %d: %s", code, stderr)
	}
	if inbox = listed(t, "parent"); !inbox[0].Read || inbox[1].Read {
		t.Errorf("inbox = %+v, want only the first item read", inbox)
	}
	if terminals, _ := client.List(ctx, nil); len(terminals) != 2 {
		t.Errorf("%d terminals run, want one worker per task", len(terminals))
	}

	// A task that writes is refused while the workspace is a plain folder,
	// and gets a worktree of its own once Git tracks it.
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	cmd := exec.CommandContext(ctx, reporter, "task", "delegate", "--provider", "claude", "--write", "Port the tests")
	cmd.Env = append(os.Environ(), "RELAY_SESSION=parent", "RELAY_SOCKET="+core.Socket, "RELAY_CHATS="+chats(t), "PATH="+bin+":/usr/bin:/bin")
	if out, err := cmd.CombinedOutput(); err == nil || !strings.Contains(string(out), "not a Git repository") {
		t.Fatalf("a writing task in a plain folder: %v, %q; want a refusal that says why", err, out)
	}
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"commit", "-q", "--allow-empty", "-m", "start"}} {
		git := exec.CommandContext(ctx, "git", append([]string{"-C", work, "-c", "user.name=Test", "-c", "user.email=test@example.com", "-c", "commit.gpgsign=false"}, args...)...)
		if out, err := git.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	command("task", "delegate", "--provider", "claude", "--write", "Port the tests")
	sessions, err = store.Sessions(ctx)
	if err != nil || len(sessions) != 4 {
		t.Fatalf("sessions = %+v, %v; want a third worker", sessions, err)
	}
	writer, err := client.List(ctx, map[string]string{terminal.LabelSession: sessions[3].ID})
	if err != nil || len(writer) != 1 {
		t.Fatalf("the writer has %d live terminals, %v; want 1", len(writer), err)
	}
	support, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	if tree, err := store.Worktree(ctx, writer[0].Cwd); err != nil || tree.Writer != sessions[3].ID || filepath.Dir(tree.Path) != filepath.Join(support, "worktrees", "w-1") {
		t.Errorf("the writer runs in %s, owned as %+v, %v; want a worktree of its own under %s", writer[0].Cwd, tree, err, support)
	}
}

func TestALateReportFromAnOldAttemptIsRefused(t *testing.T) {
	ctx := context.Background()
	store, old := delegated(t, ctx)
	if err := store.NextAttempt(ctx, "task-1", "attempt-1", "attempt-2", workerSession("worker-2")); err != nil {
		t.Fatal(err)
	}

	code, stdout, stderr := relay(t, old, "", "task", "complete", "Done after all.")
	if code != 1 || stdout != "" || !strings.Contains(stderr, "moved on to a newer attempt") || !strings.Contains(stderr, "not recorded") {
		t.Errorf("a late report: exit %d, %q, %q; want a refusal that says why", code, stdout, stderr)
	}
	if inbox := listed(t, "parent"); len(inbox) != 0 {
		t.Errorf("inbox = %+v, want it empty", inbox)
	}
	// A worker cannot report as another attempt than the one it was given.
	forged := map[string]string{"RELAY_SESSION": "worker-1", "RELAY_TASK": "task-1", "RELAY_ATTEMPT": "attempt-2"}
	if code, _, stderr := relay(t, forged, "", "task", "complete", "Done."); code != 1 || !strings.Contains(stderr, "not given to this session") {
		t.Errorf("a report under another session's attempt: exit %d, %q", code, stderr)
	}

	current := map[string]string{"RELAY_SESSION": "worker-2", "RELAY_TASK": "task-1", "RELAY_ATTEMPT": "attempt-2"}
	if code, stdout, stderr := relay(t, current, "", "task", "complete", "Done."); code != 0 || stdout != "Recorded the result for task task-1.\n" {
		t.Errorf("the current attempt's report: exit %d, %q, %q", code, stdout, stderr)
	}
	if inbox := listed(t, "parent"); len(inbox) != 1 || inbox[0].Attempt != "attempt-2" || inbox[0].Text != "Done." {
		t.Errorf("inbox = %+v, want the current attempt's result", inbox)
	}
}

func TestQuestionsAndFailuresReachTheInbox(t *testing.T) {
	ctx := context.Background()
	store, worker := delegated(t, ctx)

	// A long question is piped in.
	code, stdout, stderr := relay(t, worker, "Which dialect should the parser accept?\nThe tests use two.\n", "task", "block")
	if code != 0 || stdout != "Recorded the question for task task-1.\n" {
		t.Fatalf("relay task block: exit %d, %q, %q", code, stdout, stderr)
	}
	if task, err := store.Task(ctx, "task-1"); err != nil || task.State != storage.TaskAwaitingInput {
		t.Errorf("task = %+v, %v; want it awaiting input", task, err)
	}
	if code, _, stderr := relay(t, worker, "", "task", "fail", "The", "tests", "do", "not", "build."); code != 0 {
		t.Fatalf("relay task fail: exit %d, %q", code, stderr)
	}
	if task, err := store.Task(ctx, "task-1"); err != nil || task.State != storage.TaskFailed {
		t.Errorf("task = %+v, %v; want it failed", task, err)
	}
	// The task has its outcome, so the same attempt cannot add a result to it.
	if code, _, stderr := relay(t, worker, "", "task", "complete", "Fixed."); code != 1 || !strings.Contains(stderr, "already has its outcome") {
		t.Errorf("a result after the failure: exit %d, %q", code, stderr)
	}
	if code, _, stderr := relay(t, worker, " \n", "task", "complete"); code != 1 || !strings.Contains(stderr, "no text") {
		t.Errorf("a report without words: exit %d, %q", code, stderr)
	}

	code, stdout, _ = relay(t, map[string]string{"RELAY_SESSION": "parent"}, "", "inbox")
	want := "#1 question for task task-1 (unread)\nWhich dialect should the parser accept?\nThe tests use two.\n\n" +
		"#2 failure for task task-1 (unread)\nThe tests do not build.\n\n"
	if code != 0 || stdout != want {
		t.Errorf("relay inbox printed %q, want %q", stdout, want)
	}
	// Outside a session the inbox is everyone's. Inside the worker's it is empty.
	if all := listed(t, ""); len(all) != 2 {
		t.Errorf("the inbox outside a session = %+v, want both items", all)
	}
	if code, stdout, _ := relay(t, worker, "", "inbox"); code != 0 || stdout != "The inbox is empty.\n" {
		t.Errorf("the worker's own inbox printed %q", stdout)
	}
	if code, _, stderr := relay(t, nil, "", "inbox", "read", "9"); code != 1 || !strings.Contains(stderr, "not found") {
		t.Errorf("reading an item that does not exist: exit %d, %q", code, stderr)
	}
}

func TestAReportTellsTheAppOfTheInboxOnce(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	_, worker := delegated(t, ctx)
	// A socket's path must be short, so it gets a folder of its own.
	dir, err := os.MkdirTemp("", "rly")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	socket := filepath.Join(dir, "n.sock")
	t.Setenv("RELAY_NOTIFY", socket)
	heard := make(chan string, 4)
	go notify.Listen(ctx, socket, func(topic string) { heard <- topic })
	for i := 0; ; i++ {
		if _, err := os.Stat(socket); err == nil {
			break
		}
		if i > 200 {
			t.Fatal("the listener never started")
		}
		time.Sleep(10 * time.Millisecond)
	}
	// next returns the note the app hears, or nothing when it hears none.
	next := func() string {
		select {
		case got := <-heard:
			return got
		case <-time.After(300 * time.Millisecond):
			return ""
		}
	}

	// The worker repeats its report. Only the one that was stored is announced.
	for range 2 {
		if code, _, stderr := relay(t, worker, "", "task", "complete", "The parser misses empty input."); code != 0 {
			t.Fatalf("relay task complete: exit %d, %q", code, stderr)
		}
	}
	if got := next(); got != notify.Inbox {
		t.Errorf("after a report the app heard %q, want the note for the inbox", got)
	}
	if again := next(); again != "" {
		t.Errorf("a repeated report was announced again: %q", again)
	}
	// A report that is refused changes nothing, so nothing is announced.
	if code, _, _ := relay(t, worker, "", "task", "fail", "Too late."); code != 1 {
		t.Errorf("a failure after the result: exit %d, want it refused", code)
	}
	if got := next(); got != "" {
		t.Errorf("a refused report was announced: %q", got)
	}
	if code, _, stderr := relay(t, nil, "", "inbox", "read", "1"); code != 0 {
		t.Fatalf("relay inbox read: exit %d, %q", code, stderr)
	}
	if got := next(); got != notify.Inbox {
		t.Errorf("after reading an item the app heard %q, want the note for the inbox", got)
	}
}

func TestADelegatedSessionCannotDelegateThroughTheCommand(t *testing.T) {
	ctx := context.Background()
	store, worker := delegated(t, ctx)
	// The refusal comes before anything asks for the core.
	worker["RELAY_SOCKET"] = filepath.Join(t.TempDir(), "no-core.sock")

	for _, args := range [][]string{
		{"task", "delegate", "--provider", "claude", "Do my work for me"},
		{"task", "delegate", "--provider", "claude", "--write", "Do my work for me"},
	} {
		code, stdout, stderr := relay(t, worker, "", args...)
		if code != 1 || stdout != "" || !strings.Contains(stderr, "a delegated session cannot delegate further") {
			t.Errorf("%v: exit %d, %q, %q; want a refusal", args, code, stdout, stderr)
		}
	}
	if sessions, err := store.Sessions(ctx); err != nil || len(sessions) != 2 {
		t.Errorf("sessions = %+v, %v; want only the parent and its worker", sessions, err)
	}
}

func TestTaskCommandsStayOutOfSessionsRelayDidNotStart(t *testing.T) {
	db := filepath.Join(t.TempDir(), "relay.db")
	t.Setenv("RELAY_DB", db)
	for name, args := range map[string][]string{
		"a report":     {"task", "complete", "Done."},
		"a delegation": {"task", "delegate", "--provider", "codex", "Review"},
	} {
		if code, stdout, stderr := relay(t, nil, "", args...); code != 1 || stdout != "" || stderr == "" {
			t.Errorf("%s outside a session: exit %d, %q, %q; want a refusal", name, code, stdout, stderr)
		}
	}
	// A session that is not a worker has no task to report on.
	if code, _, stderr := relay(t, map[string]string{"RELAY_SESSION": "relay-7"}, "", "task", "fail", "No."); code != 1 || !strings.Contains(stderr, "not started for a task") {
		t.Errorf("a report from a session without a task: exit %d, %q", code, stderr)
	}
	for _, args := range [][]string{
		{}, {"task"}, {"task", "finish", "Done."}, {"task", "delegate", "Review"}, {"task", "delegate", "--bypass", "--provider", "codex", "Review"},
		{"inbox", "--yaml"}, {"inbox", "read", "first"}, {"hook"},
	} {
		if code, stdout, stderr := relay(t, nil, "", args...); code != 2 || stdout != "" || !strings.HasPrefix(stderr, "usage: relay host <provider>") {
			t.Errorf("relay %v: exit %d, %q, %q; want the usage", args, code, stdout, stderr)
		}
	}
	if _, err := os.Stat(db); !os.IsNotExist(err) {
		t.Errorf("refused commands left a database behind (stat: %v)", err)
	}
}

func TestDelegatingByKindOfWorkNeedsAutopilot(t *testing.T) {
	ctx := context.Background()
	store, _ := delegated(t, ctx)
	// The refusals come before anything asks for the core.
	parent := map[string]string{"RELAY_SESSION": "parent", "RELAY_SOCKET": filepath.Join(t.TempDir(), "no-core.sock")}

	// A workspace that asks first does not route by itself, and says what to do instead.
	code, stdout, stderr := relay(t, parent, "", "task", "delegate", "--role", "feature", "Restore sessions after reconnect")
	if code != 1 || stdout != "" || !strings.Contains(stderr, "asks before each delegation") {
		t.Errorf("with Autopilot off: exit %d, %q, %q; want a refusal that says why", code, stdout, stderr)
	}
	// Naming both a provider and a kind of work, or neither, is not a command relay knows.
	for _, args := range [][]string{
		{"task", "delegate", "--role", "feature", "--provider", "claude", "Do it"},
		{"task", "delegate", "Do it"},
	} {
		if code, _, stderr := relay(t, parent, "", args...); code != 2 || !strings.HasPrefix(stderr, "usage: relay host <provider>") {
			t.Errorf("%v: exit %d, %q; want the usage", args, code, stderr)
		}
	}
	// With Autopilot on, work that is not on the lists is still refused.
	if err := store.SetAutopilot(ctx, "w-1", true); err != nil {
		t.Fatal(err)
	}
	if code, _, stderr := relay(t, parent, "", "task", "delegate", "--role", "merge", "Merge it"); code != 1 || !strings.Contains(stderr, "not on the routing lists") {
		t.Errorf("work that is not on the lists: exit %d, %q; want a refusal", code, stderr)
	}
	if sessions, err := store.Sessions(ctx); err != nil || len(sessions) != 2 {
		t.Errorf("sessions = %+v, %v; want nothing new started", sessions, err)
	}
}

func TestAReviewReportsFindingsWithACommandOfItsOwn(t *testing.T) {
	ctx := context.Background()
	store, worker := delegated(t, ctx)
	code, stdout, stderr := relay(t, worker, "", "task", "findings", "The parser accepts an unterminated string.")
	if code != 0 || stdout != "Recorded the findings for task task-1.\n" {
		t.Fatalf("relay task findings: exit %d, %q, %q", code, stdout, stderr)
	}
	// Findings end the review's own task, and are kept apart from a result.
	if task, err := store.Task(ctx, "task-1"); err != nil || task.State != storage.TaskCompleted {
		t.Errorf("task = %+v, %v; want the review completed", task, err)
	}
	if verdict, err := store.Verdict(ctx, "task-1"); err != nil || verdict.Kind != storage.Findings || verdict.Text != "The parser accepts an unterminated string." {
		t.Errorf("the review's outcome = %+v, %v; want its findings", verdict, err)
	}
	if all := listed(t, "parent"); len(all) != 1 || all[0].Kind != "findings" {
		t.Errorf("the parent's inbox = %+v, want the findings", all)
	}
	// It has its outcome. A result cannot follow.
	if code, _, stderr := relay(t, worker, "", "task", "complete", "Nothing to fix after all."); code != 1 || !strings.Contains(stderr, "already has its outcome") {
		t.Errorf("a result after the findings: exit %d, %q", code, stderr)
	}
}

// chats is a folder for the sockets of the sessions a test starts, as the app
// gives every session one. Its path is short: macOS takes a socket's path
// only up to about a hundred characters, and a test's own folder is longer.
func chats(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "relay-chats-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return dir
}
