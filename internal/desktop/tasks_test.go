package desktop

import (
	"context"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/AMohamed0/relay/internal/storage"
	"github.com/AMohamed0/relay/internal/task"
)

// delegating is a bench with a parent session to delegate from and the
// Tasks service the window would call.
func delegating(t *testing.T, ctx context.Context) (*bench, *Tasks, Session) {
	t.Helper()
	b := newBench(t, ctx)
	// The providers are stand-ins. Git is the real one.
	standIns := b.backend.Launcher.Executable
	b.backend.Launcher.Executable = func(name string) (string, error) {
		if name == "git" {
			return exec.LookPath("git")
		}
		return standIns(name)
	}
	parent, err := b.sessions.Start(ctx, StartRequest{Workspace: b.workspace.ID, Provider: "claude", Title: "Plan the parser", Mode: "manual"})
	if err != nil {
		t.Fatal(err)
	}
	return b, &Tasks{Backend: b.backend}, parent
}

// told waits for the window to be told that the inbox or a task changed.
func (b *bench) told(t *testing.T, after string) {
	t.Helper()
	timeout := time.After(15 * time.Second)
	for {
		select {
		case e := <-b.window:
			if e.event == InboxChanged {
				if e.data != nil {
					t.Errorf("InboxChanged carried %v, want nothing", e.data)
				}
				return
			}
		case <-timeout:
			t.Fatalf("the window was never told of the inbox after %s", after)
		}
	}
}

// reports takes in a report as the relay command does for a worker.
func (b *bench) reports(t *testing.T, ctx context.Context, worker Session, kind storage.ReportKind, text string) {
	t.Helper()
	attempt, err := b.backend.Store.WorkerAttempt(ctx, worker.ID)
	if err != nil {
		t.Fatal(err)
	}
	who := task.Worker{Session: worker.ID, Task: attempt.Task, Attempt: attempt.ID}
	tasks := &task.Tasks{Store: b.backend.Store}
	take := map[storage.ReportKind]func(context.Context, task.Worker, string) (storage.InboxItem, bool, error){
		storage.Result: tasks.Complete, storage.Question: tasks.Block, storage.Failure: tasks.Fail,
	}[kind]
	if _, stored, err := take(ctx, who, text); err != nil || !stored {
		t.Fatalf("the %s was stored: %v, %v", kind, stored, err)
	}
	TellInbox(b.backend)
}

func TestTheWindowDelegatesATaskAndReadsItsReport(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	b, tasks, parent := delegating(t, ctx)
	if parent.Parent != "" || parent.Task != "" {
		t.Errorf("an ordinary session = %+v, want no parent and no task", parent)
	}

	worker, err := tasks.Delegate(ctx, DelegateRequest{Session: parent.ID, Provider: "codex", Task: "  Review the parser.\nReport what it misses.  "})
	if err != nil {
		t.Fatal(err)
	}
	b.told(t, "a delegation")
	if worker.Parent != parent.ID || worker.Task == "" || worker.Provider != "codex" || worker.Title != "Review the parser." || worker.Mode != "read-only" || !worker.Live {
		t.Errorf("the worker = %+v, want a live read-only Codex session for the parent's task", worker)
	}
	all, err := b.sessions.List(ctx)
	if err != nil || len(all) != 2 || all[0].Parent != "" || all[1].Parent != parent.ID || all[1].Task != worker.Task {
		t.Errorf("sessions = %+v, %v; want the parent and its worker", all, err)
	}
	delegated, err := tasks.Delegated(ctx, parent.ID)
	if err != nil || len(delegated) != 1 {
		t.Fatalf("the parent's tasks = %+v, %v; want one", delegated, err)
	}
	if got := delegated[0]; got.ID != worker.Task || got.Worker != worker.ID || got.State != "running" || got.Writes || got.Provider != "codex" || got.Text != "Review the parser.\nReport what it misses." {
		t.Errorf("the task = %+v, want it running, read-only, with its worker", got)
	}
	if none, err := tasks.Delegated(ctx, worker.ID); err != nil || len(none) != 0 {
		t.Errorf("the worker's tasks = %+v, %v; want none", none, err)
	}
	if inbox, err := tasks.Inbox(ctx); err != nil || len(inbox) != 0 {
		t.Errorf("inbox = %+v, %v; want it empty before the worker reports", inbox, err)
	}

	// The worker asks, then answers. Both arrive, newest first.
	b.reports(t, ctx, worker, storage.Question, "Which grammar?")
	b.told(t, "a question")
	b.reports(t, ctx, worker, storage.Result, "It misses empty input.")
	b.told(t, "a result")
	inbox, err := tasks.Inbox(ctx)
	if err != nil || len(inbox) != 2 {
		t.Fatalf("inbox = %+v, %v; want the question and the result", inbox, err)
	}
	result, question := inbox[0], inbox[1]
	if result.Kind != "result" || result.Text != "It misses empty input." || result.Task != worker.Task || result.TaskText != delegated[0].Text ||
		result.Worker != worker.ID || result.Provider != "codex" || result.Parent != parent.ID || result.Read || result.Retry || result.CreatedMs == 0 {
		t.Errorf("the result = %+v, want it unread with its task, worker and parent", result)
	}
	if question.Kind != "question" || question.Text != "Which grammar?" || question.Read {
		t.Errorf("the question = %+v, want it unread", question)
	}
	if now, err := tasks.Delegated(ctx, parent.ID); err != nil || now[0].State != "completed" {
		t.Errorf("the task = %+v, %v; want it completed", now, err)
	}

	if err := tasks.MarkRead(ctx, question.ID); err != nil {
		t.Fatal(err)
	}
	b.told(t, "reading one item")
	if inbox, err = tasks.Inbox(ctx); err != nil || inbox[0].Read || !inbox[1].Read {
		t.Errorf("inbox = %+v, %v; want only the question read", inbox, err)
	}
	if err := tasks.MarkAllRead(ctx); err != nil {
		t.Fatal(err)
	}
	b.told(t, "reading everything")
	if inbox, err = tasks.Inbox(ctx); err != nil || !inbox[0].Read || !inbox[1].Read {
		t.Errorf("inbox = %+v, %v; want everything read", inbox, err)
	}
	if err := tasks.MarkRead(ctx, question.ID+100); err == nil {
		t.Error("an item that does not exist was marked as read")
	}

	// Clearing read messages empties the list, and the parent still has its reports.
	if err := tasks.ClearRead(ctx); err != nil {
		t.Fatal(err)
	}
	b.told(t, "clearing what was read")
	if inbox, err = tasks.Inbox(ctx); err != nil || len(inbox) != 0 {
		t.Errorf("inbox = %+v, %v; want the read reports cleared", inbox, err)
	}
	if own, err := b.backend.Store.Inbox(ctx, parent.ID); err != nil || len(own) != 2 {
		t.Errorf("the parent's reports = %+v, %v; want both still there", own, err)
	}
}

func TestADelegationThatCannotBeMadeIsRefusedInPlainWords(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	_, tasks, parent := delegating(t, ctx)

	// The workspace is a plain folder, so nothing can write in a worktree of it.
	_, err := tasks.Delegate(ctx, DelegateRequest{Session: parent.ID, Provider: "codex", Task: "Fix the parser.", Writes: true})
	if err == nil || !strings.HasPrefix(err.Error(), "This workspace is not a Git repository") {
		t.Errorf("a writing task outside a repository: %v, want it refused in plain words", err)
	}
	if _, err := tasks.Delegate(ctx, DelegateRequest{Session: parent.ID, Provider: "codex", Task: "  "}); err == nil || err.Error() != "Describe the task first." {
		t.Errorf("a task without words: %v", err)
	}
	if left, err := tasks.Delegated(ctx, parent.ID); err != nil || len(left) != 0 {
		t.Errorf("the refusals left tasks behind: %+v, %v", left, err)
	}

	worker, err := tasks.Delegate(ctx, DelegateRequest{Session: parent.ID, Provider: "codex", Task: "Review the parser."})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tasks.Delegate(ctx, DelegateRequest{Session: worker.ID, Provider: "claude", Task: "Review it for me."}); err == nil || err.Error() != "A delegated session cannot delegate further." {
		t.Errorf("a worker that delegates: %v", err)
	}
}

func TestAWritingWorkerIsShownInItsOwnWorktree(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	b, tasks, parent := delegating(t, ctx)
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"commit", "-q", "--allow-empty", "-m", "start"}} {
		git := exec.Command("git", append([]string{"-C", b.workspace.Path, "-c", "user.name=Test", "-c", "user.email=test@example.com", "-c", "commit.gpgsign=false"}, args...)...)
		if out, err := git.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	writer, err := tasks.Delegate(ctx, DelegateRequest{Session: parent.ID, Provider: "claude", Task: "Fix the parser."})
	if err != nil {
		t.Fatal(err)
	}
	if writer.Worktree != "" || writer.Branch != "" || writer.Mode != "plan" {
		t.Errorf("a worker that only reads = %+v, want it in the workspace folder, planning", writer)
	}
	writer, err = tasks.Delegate(ctx, DelegateRequest{Session: parent.ID, Provider: "claude", Task: "Fix the parser.", Writes: true})
	if err != nil {
		t.Fatal(err)
	}
	if writer.Branch != "relay/"+writer.Task || !strings.HasSuffix(writer.Worktree, "/"+writer.Task) || writer.Mode != "acceptEdits" {
		t.Errorf("the writing worker = %+v, want it on a branch and in a folder named after its task", writer)
	}
	// Finder is shown the folder the inspector names: the worker's worktree, not the workspace.
	workspaces := &Workspaces{Backend: b.backend}
	if folder, err := workspaces.folder(ctx, b.workspace.ID, writer.Task); err != nil || folder != writer.Worktree {
		t.Errorf("the writing worker's folder = %q, %v; want its worktree %q", folder, err, writer.Worktree)
	}
	if folder, err := workspaces.folder(ctx, b.workspace.ID, ""); err != nil || folder != b.workspace.Path {
		t.Errorf("the workspace's folder = %q, %v; want %q", folder, err, b.workspace.Path)
	}
	if _, err := workspaces.folder(ctx, "another", writer.Task); err == nil {
		t.Error("a task was shown from a workspace it does not belong to")
	}
	delegated, err := tasks.Delegated(ctx, parent.ID)
	if err != nil || len(delegated) != 2 || delegated[0].Writes || !delegated[1].Writes {
		t.Errorf("the parent's tasks = %+v, %v; want a reading one and a writing one", delegated, err)
	}
}

func TestAFailedTaskCanBeRetriedOnceItsWorkerHasGone(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	b, tasks, parent := delegating(t, ctx)
	first, err := tasks.Delegate(ctx, DelegateRequest{Session: parent.ID, Provider: "codex", Task: "Review the parser."})
	if err != nil {
		t.Fatal(err)
	}
	b.reports(t, ctx, first, storage.Failure, "The folder holds no parser.")
	inbox, err := tasks.Inbox(ctx)
	if err != nil || len(inbox) != 1 || inbox[0].Kind != "failure" || !inbox[0].Retry {
		t.Fatalf("inbox = %+v, %v; want one failure that can be retried", inbox, err)
	}
	if now, err := tasks.Delegated(ctx, parent.ID); err != nil || now[0].State != "failed" {
		t.Errorf("the task = %+v, %v; want it failed", now, err)
	}

	// The worker's program still runs. A second worker beside it is refused.
	if _, err := tasks.Retry(ctx, first.Task); err == nil || err.Error() != "The task's worker is still running. End its session, then retry." {
		t.Errorf("a retry beside a running worker: %v", err)
	}
	if _, err := b.sessions.End(ctx, first.ID); err != nil {
		t.Fatal(err)
	}
	second, err := tasks.Retry(ctx, first.Task)
	if err != nil {
		t.Fatal(err)
	}
	if second.ID == first.ID || second.Task != first.Task || second.Parent != parent.ID || !second.Live {
		t.Errorf("the new worker = %+v, want a new live session on the same task", second)
	}
	now, err := tasks.Delegated(ctx, parent.ID)
	if err != nil || len(now) != 1 || now[0].Worker != second.ID || now[0].State != "running" {
		t.Errorf("the task = %+v, %v; want it running with the new worker", now, err)
	}
	// The earlier failure stays in the inbox, and no longer offers a retry.
	if inbox, err = tasks.Inbox(ctx); err != nil || len(inbox) != 1 || inbox[0].Retry || inbox[0].Worker != first.ID {
		t.Errorf("inbox = %+v, %v; want the first worker's failure, settled", inbox, err)
	}
	// The earlier worker is still known as that task's.
	if earlier, err := b.sessions.current(ctx, first.ID); err != nil || earlier.Parent != parent.ID || earlier.Task != first.Task || !earlier.Ended {
		t.Errorf("the earlier worker = %+v, %v; want it ended and still tied to its task", earlier, err)
	}
}

func TestARequestToDelegateWaitsForApproval(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	b := newBench(t, ctx)
	tasks := &Tasks{Backend: b.backend}
	parent, err := b.sessions.Start(ctx, StartRequest{Workspace: b.workspace.ID, Provider: "claude", Title: "Plan", Mode: "manual"})
	if err != nil {
		t.Fatal(err)
	}
	// What "relay task delegate" stores in a workspace that asks first.
	asked, err := tasks.tasks().Propose(ctx, task.Request{Parent: parent.ID, Provider: "codex", Text: "Review the parser", Mode: "read-only"})
	if err != nil {
		t.Fatal(err)
	}
	// The mode it asked for by name is shown with the request: it is part of what the yes is given to.
	waiting, err := tasks.Proposals(ctx)
	if err != nil || len(waiting) != 1 || waiting[0].ID != asked.ID || waiting[0].Title != "Review the parser" || waiting[0].Writes || waiting[0].Mode != "read-only" {
		t.Fatalf("waiting = %+v, %v", waiting, err)
	}
	worker, err := tasks.Approve(ctx, asked.ID)
	if err != nil || worker.Parent != parent.ID || !worker.Live || worker.Provider != "codex" {
		t.Fatalf("approved into %+v, %v; want a running Codex worker under its parent", worker, err)
	}
	if _, err := tasks.Approve(ctx, asked.ID); err == nil || err.Error() != "This request was already answered." {
		t.Errorf("a second yes: %v, want a plain refusal", err)
	}
	// A declined request starts nothing and leaves the list.
	other, err := tasks.tasks().Propose(ctx, task.Request{Parent: parent.ID, Provider: "claude", Text: "Port the tests"})
	if err != nil {
		t.Fatal(err)
	}
	if err := tasks.Decline(ctx, other.ID); err != nil {
		t.Fatal(err)
	}
	if waiting, err := tasks.Proposals(ctx); err != nil || len(waiting) != 0 {
		t.Errorf("after both were answered: %+v, %v; want nothing waiting", waiting, err)
	}
	if all, err := b.sessions.List(ctx); err != nil || len(all) != 2 {
		t.Errorf("sessions = %d, %v; want the parent and the one approved worker", len(all), err)
	}
}
