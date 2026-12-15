// Package task delegates work from one session to another and collects what
// the worker reports into the inbox.
//
// Nothing here waits on a worker or asks it how it is getting on. A worker
// says so itself, through the relay command, and Relay never types anything
// to it beyond its first message.
package task

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/AMohamed0/relay/internal/providers/antigravity"
	"github.com/AMohamed0/relay/internal/providers/claude"
	"github.com/AMohamed0/relay/internal/providers/codex"
	"github.com/AMohamed0/relay/internal/session"
	"github.com/AMohamed0/relay/internal/storage"
	"github.com/AMohamed0/relay/internal/terminal"
)

// What can be wrong with a delegation. Each is something the person or the
// delegating session can act on, so it is worded for them.
var (
	// ErrNested means a delegation's own session asked to delegate. Only two
	// levels exist: a main session and its delegations.
	ErrNested = errors.New("task: a delegated session cannot delegate further")
	// ErrNoRepository means a task that writes was asked for in a workspace
	// Git does not track, where it cannot have a worktree of its own.
	ErrNoRepository = errors.New("task: the workspace is not a Git repository, so a task that writes cannot have a worktree of its own")
	// ErrRunning means the task's worker still runs, so a second one would
	// work beside it.
	ErrRunning = errors.New("task: the task's worker still runs")
	// ErrMode means a delegation that only reads asked for a mode in which
	// its worker could change files without the person being asked.
	ErrMode = errors.New("task: a delegation that only reads cannot run in a mode that edits")
	// ErrNoText means a task or a report was given without any words.
	ErrNoText = errors.New("task: there is no text")
)

type taskKey struct {
	store *storage.Store
	task  string
}

type taskLock struct {
	mu   sync.Mutex
	refs int
}

var (
	taskLocksMu sync.Mutex
	taskLocks   = map[taskKey]*taskLock{}
)

// lockTask serialises launches, retries and reconciliation of the same task
// within this process so a concurrent retry cannot mistake an in-flight launch
// for a dead worker.
func lockTask(store *storage.Store, id string) func() {
	key := taskKey{store: store, task: id}
	taskLocksMu.Lock()
	entry := taskLocks[key]
	if entry == nil {
		entry = &taskLock{}
		taskLocks[key] = entry
	}
	entry.refs++
	taskLocksMu.Unlock()

	entry.mu.Lock()
	return func() {
		entry.mu.Unlock()
		taskLocksMu.Lock()
		entry.refs--
		if entry.refs == 0 {
			delete(taskLocks, key)
		}
		taskLocksMu.Unlock()
	}
}

// Tasks delegates tasks and takes in what their workers report.
type Tasks struct {
	Store *storage.Store
	// Launcher starts the workers. Taking in reports and reading the inbox
	// work without one.
	Launcher *session.Launcher
}

// Request describes a task to delegate.
type Request struct {
	// Parent is the session that delegates.
	Parent   string
	Provider string
	// Text is the task in the parent's words.
	Text string
	// Writes gives the worker a Git worktree and branch of its own to change
	// files in. Without it the worker runs in the workspace folder and is
	// told only to read.
	Writes bool
	// Title names the worker's session. Empty means the task's first line.
	Title string
	// Model is the provider's own name for a model. Empty means its default.
	Model string
	// Mode is how much the worker may do without asking, in its provider's
	// terms. Empty means the provider's mode for reading or for editing.
	Mode string
	// Effort is the thinking level the worker starts at. Empty means the
	// person's own default.
	Effort string
}

// modes are what a worker may do without asking when a request does not say,
// in each provider's own terms. None of them removes the provider's checks.
var modes = map[string]struct{ reads, writes string }{
	claude.Provider:      {reads: "plan", writes: "acceptEdits"},
	codex.Provider:       {reads: "read-only", writes: "workspace-write"},
	antigravity.Provider: {reads: "plan", writes: "accept-edits"},
}

// asking are the modes in which a provider changes no file without asking the
// person first. A worker that only reads runs in the workspace folder itself,
// beside whoever writes there, so these are the only modes it may be given.
var asking = map[string][]string{
	claude.Provider:      {"plan", "manual"},
	codex.Provider:       {"read-only"},
	antigravity.Provider: {"plan"},
}

// mode returns the mode a request's worker runs in: the one it names, or its
// provider's own for reading or for editing. What the request says about
// writing decides, never the mode: a worker that only reads is refused a
// mode that edits, whoever asked for it.
func (r Request) mode() (string, error) {
	switch {
	case r.Mode == "" && r.Writes:
		return modes[r.Provider].writes, nil
	case r.Mode == "":
		return modes[r.Provider].reads, nil
	case !r.Writes && !slices.Contains(asking[r.Provider], r.Mode):
		return "", fmt.Errorf("%w: %s", ErrMode, r.Mode)
	}
	return r.Mode, nil
}

// Delegate stores a task for the parent session and starts a worker on it.
// The task, its attempt, the worker's session and the worktree it will write
// in are all stored before anything is started, so a crash at any point
// leaves a record that Reconcile can settle.
func (t *Tasks) Delegate(ctx context.Context, r Request) (storage.Task, error) {
	text := strings.TrimSpace(r.Text)
	if text == "" {
		return storage.Task{}, fmt.Errorf("task: delegate: %w", ErrNoText)
	}
	parent, err := t.Store.Session(ctx, r.Parent)
	if err != nil {
		return storage.Task{}, err
	}
	if _, err := t.Store.WorkerAttempt(ctx, parent.ID); err == nil {
		return storage.Task{}, fmt.Errorf("session %s: %w", parent.ID, ErrNested)
	} else if !errors.Is(err, storage.ErrNotFound) {
		return storage.Task{}, err
	}
	workspace, err := t.Store.Workspace(ctx, parent.Workspace)
	if err != nil {
		return storage.Task{}, err
	}
	mode, err := r.mode()
	if err != nil {
		return storage.Task{}, fmt.Errorf("task: delegate: %w", err)
	}
	id, err := newID()
	if err != nil {
		return storage.Task{}, err
	}
	attempt, err := newID()
	if err != nil {
		return storage.Task{}, err
	}
	task := storage.Task{ID: id, Workspace: workspace.ID, Parent: parent.ID, Provider: r.Provider, Text: text, Attempt: attempt}
	branch := ""
	if r.Writes {
		if task.Worktree, err = t.reserve(ctx, workspace, id); err != nil {
			return storage.Task{}, err
		}
		branch = "relay/" + id
	}
	title := strings.TrimSpace(r.Title)
	if title == "" {
		title = firstLine(text)
	}
	worker, err := t.Launcher.Prepare(ctx, session.Request{
		Workspace: workspace.ID, Provider: r.Provider, Title: title, Model: r.Model, Mode: mode, Effort: r.Effort,
		Prompt: Brief(t.Launcher.Reporter, text, r.Writes),
	})
	if err != nil {
		return storage.Task{}, err
	}
	task.Created = worker.Created
	unlock := lockTask(t.Store, id)
	defer unlock()
	if err := t.Store.CreateDelegation(ctx, task, worker, branch); err != nil {
		return storage.Task{}, err
	}
	if err := t.start(ctx, task, worker); err != nil {
		return storage.Task{}, err
	}
	return t.Store.Task(ctx, id)
}

// Retry gives a task a new attempt with a new worker, in the same worktree.
// It reconciles first: when the current attempt's worker turns out to run,
// that attempt is kept and the retry is refused with ErrRunning, so a task
// never has two workers. The earlier attempt can no longer report.
func (t *Tasks) Retry(ctx context.Context, id string) (storage.Task, error) {
	return t.RetryWith(ctx, id, "")
}

// RetryWith is Retry with a note for the new worker, which it is given
// after the task: what a review found wrong with the earlier attempt.
func (t *Tasks) RetryWith(ctx context.Context, id, note string) (storage.Task, error) {
	unlock := lockTask(t.Store, id)
	defer unlock()
	task, err := t.Store.Task(ctx, id)
	if err != nil {
		return storage.Task{}, err
	}
	if task.State == storage.TaskCompleted {
		return storage.Task{}, fmt.Errorf("task: retry %s: %w", id, storage.ErrClosed)
	}
	previous, err := t.Store.Attempt(ctx, task.Attempt)
	if err != nil {
		return storage.Task{}, err
	}
	if live, err := t.settle(ctx, previous); err != nil {
		return storage.Task{}, err
	} else if live {
		return storage.Task{}, fmt.Errorf("task: retry %s: %w", id, ErrRunning)
	}
	earlier, err := t.Store.Session(ctx, previous.Session)
	if err != nil {
		return storage.Task{}, err
	}
	worker, err := t.Launcher.Prepare(ctx, session.Request{
		Workspace: task.Workspace, Provider: task.Provider, Title: earlier.Title, Model: earlier.Model, Mode: earlier.Mode, Effort: earlier.Effort,
		Prompt: Brief(t.Launcher.Reporter, task.Text+note, task.Worktree != ""),
	})
	if err != nil {
		return storage.Task{}, err
	}
	if task.Attempt, err = newID(); err != nil {
		return storage.Task{}, err
	}
	if err := t.Store.NextAttempt(ctx, task.ID, previous.ID, task.Attempt, worker); err != nil {
		return storage.Task{}, err
	}
	if err := t.start(ctx, task, worker); err != nil {
		return storage.Task{}, err
	}
	return t.Store.Task(ctx, id)
}

// Reconcile settles every launch that was stored but never confirmed, as
// happens when Relay dies between storing a task and starting its worker.
// Run it when Relay starts. Each such attempt is adopted when the core has a
// live terminal for its session, and marked as not started otherwise, which
// leaves its task free to be retried.
func (t *Tasks) Reconcile(ctx context.Context) error {
	uncertain, err := t.Store.Launching(ctx)
	if err != nil {
		return err
	}
	for _, attempt := range uncertain {
		unlock := lockTask(t.Store, attempt.Task)
		_, err := t.settle(ctx, attempt)
		unlock()
		if err != nil && !errors.Is(err, storage.ErrStale) {
			return err
		}
	}
	return nil
}

// settle asks the core whether an attempt's worker runs and records the
// answer. The core is the only one who knows: Relay may have died, or lost
// its connection, at any point of a launch.
func (t *Tasks) settle(ctx context.Context, attempt storage.Attempt) (bool, error) {
	client, err := terminal.Dial(ctx, t.Launcher.Socket)
	if err != nil {
		return false, err
	}
	defer client.Close()
	terminals, err := client.List(ctx, map[string]string{terminal.LabelSession: attempt.Session})
	if err != nil {
		return false, err
	}
	for _, found := range terminals {
		if found.Live() {
			return true, t.Store.AttemptStarted(ctx, attempt.ID)
		}
	}
	return false, t.Store.AttemptNotStarted(ctx, attempt.ID, time.Now())
}

// start gives a stored attempt its worktree and its worker.
func (t *Tasks) start(ctx context.Context, task storage.Task, worker storage.Session) error {
	err := t.worktree(ctx, task)
	if err == nil {
		err = t.Launcher.Launch(ctx, worker)
	}
	if err != nil {
		// Whether a program started is for the core to say, not this error.
		// If the core cannot be asked either, the attempt stays uncertain
		// until Reconcile or a retry asks again.
		live, unsettled := t.settle(ctx, storage.Attempt{ID: task.Attempt, Session: worker.ID})
		if live && unsettled == nil {
			return nil
		}
		return errors.Join(err, unsettled)
	}
	if err := t.Store.AttemptStarted(ctx, task.Attempt); err != nil {
		if errors.Is(err, storage.ErrStale) {
			// The task was given another attempt while this one started.
			// Its worker must not run beside the new one.
			return errors.Join(err, t.Launcher.End(ctx, worker.ID))
		}
		return err
	}
	return nil
}

// reserve works out the folder a writing task will have to itself: a path
// under Relay's own folder that nothing else can name. The workspace has to
// be a Git repository, because the folder will be a worktree of it.
func (t *Tasks) reserve(ctx context.Context, workspace storage.Workspace, task string) (string, error) {
	program, err := t.Launcher.Executable("git")
	if err != nil {
		return "", err
	}
	inside, err := git(ctx, program, workspace.Path, "rev-parse", "--is-inside-work-tree")
	var refused *exec.ExitError
	if errors.As(err, &refused) || (err == nil && inside != "true") {
		return "", fmt.Errorf("%w: delegate it without writing, or run git init in %s first", ErrNoRepository, workspace.Path)
	}
	if err != nil {
		return "", err
	}
	// Symbolic links are resolved so that one folder has one name, and with
	// it one owner.
	dir := filepath.Join(t.Launcher.Support, "worktrees", workspace.ID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("task: %w", err)
	}
	if dir, err = filepath.EvalSymlinks(dir); err != nil {
		return "", fmt.Errorf("task: %w", err)
	}
	return filepath.Join(dir, task), nil
}

// worktree makes a writing task's folder on a branch of its own, unless an
// earlier attempt already did. A task that only reads has none.
func (t *Tasks) worktree(ctx context.Context, task storage.Task) error {
	if task.Worktree == "" {
		return nil
	}
	if _, err := os.Stat(filepath.Join(task.Worktree, ".git")); err == nil {
		return nil
	}
	tree, err := t.Store.Worktree(ctx, task.Worktree)
	if err != nil {
		return err
	}
	workspace, err := t.Store.Workspace(ctx, task.Workspace)
	if err != nil {
		return err
	}
	program, err := t.Launcher.Executable("git")
	if err != nil {
		return err
	}
	_, err = git(ctx, program, workspace.Path, "worktree", "add", "-b", tree.Branch, tree.Path)
	return err
}

// git runs one Git command in a folder and returns what it printed. The
// arguments go to Git as they are: no shell reads them.
func git(ctx context.Context, program, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, program, append([]string{"-C", dir}, args...)...)
	// Never wait for a password or an editor.
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("task: git %s: %w: %s", args[0], err, strings.TrimSpace(stderr.String()))
	}
	return strings.TrimSpace(string(out)), nil
}

// Brief is the first message a worker receives: the task, then how to report
// on it. It is the only thing Relay ever types to a worker, so everything
// the worker has to know about reporting is here. reporter is the absolute
// path of the relay command.
func Brief(reporter, text string, writes bool) string {
	relay := shellQuote(reporter)
	access := "You may only read for this task: do not change any file."
	if writes {
		access = "You are the only writer in this folder, a Git worktree and branch made for this task."
	}
	return text + "\n\n" +
		"Relay gave you this task on behalf of another session. " + access + "\n" +
		"When you stop working on it, report once by running one of these commands in a shell in this session:\n" +
		relay + " task complete \"<your result>\"\n" +
		relay + " task block \"<your question>\"\n" +
		relay + " task fail \"<what went wrong>\"\n" +
		"Use complete when the task is done, block when you need an answer before you can go on, and fail when you cannot do it. " +
		"Long text can be piped to the command on standard input instead. Do not delegate the task further."
}

// ReviewNote is added to the task of a review: how its worker says that it
// found something to fix. The answer has to be a command of its own, because
// Relay never reads a result to judge what it means. reporter is the
// absolute path of the relay command.
func ReviewNote(reporter string) string {
	return "\n\nThis is a review. If you find something that must be fixed before the change is done, report it with this command and not with complete:\n" +
		shellQuote(reporter) + " task findings \"<what must be fixed>\"\n" +
		"Report complete only when you found nothing that must be fixed."
}

// shellQuote makes a path safe as one word of a POSIX shell command.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// firstLine names a worker's session after the start of its task.
func firstLine(text string) string {
	line, _, _ := strings.Cut(text, "\n")
	if runes := []rune(strings.TrimSpace(line)); len(runes) > 60 {
		return strings.TrimSpace(string(runes[:59])) + "…"
	}
	return strings.TrimSpace(line)
}

// Worker is who reports on a task: the session a worker runs in, with the
// task and attempt it was given when it was started.
type Worker struct {
	Session string
	Task    string
	Attempt string
}

// Complete takes in a worker's result. Like Block and Fail it returns the
// inbox item and whether this call stored it: a report that was already
// taken in changes nothing and is not an error.
func (t *Tasks) Complete(ctx context.Context, w Worker, result string) (storage.InboxItem, bool, error) {
	return t.report(ctx, w, storage.Result, result)
}

// Block takes in a question the worker needs answered before it can go on.
func (t *Tasks) Block(ctx context.Context, w Worker, question string) (storage.InboxItem, bool, error) {
	return t.report(ctx, w, storage.Question, question)
}

// Findings takes in what a review found that must be fixed. It ends the
// review's task as a result does, and says in so many words that the change
// it reviewed is not done.
func (t *Tasks) Findings(ctx context.Context, w Worker, findings string) (storage.InboxItem, bool, error) {
	return t.report(ctx, w, storage.Findings, findings)
}

// Fail takes in the reason a worker could not do its task.
func (t *Tasks) Fail(ctx context.Context, w Worker, reason string) (storage.InboxItem, bool, error) {
	return t.report(ctx, w, storage.Failure, reason)
}

func (t *Tasks) report(ctx context.Context, w Worker, kind storage.ReportKind, text string) (storage.InboxItem, bool, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return storage.InboxItem{}, false, fmt.Errorf("task: report a %s: %w", kind, ErrNoText)
	}
	return t.Store.Report(ctx, storage.Report{Session: w.Session, Task: w.Task, Attempt: w.Attempt, Kind: kind, Text: text}, time.Now())
}

// Inbox returns the reports for the tasks one session delegated, oldest
// first. An empty parent means every session's.
func (t *Tasks) Inbox(ctx context.Context, parent string) ([]storage.InboxItem, error) {
	return t.Store.Inbox(ctx, parent)
}

// MarkRead records that an inbox item was read.
func (t *Tasks) MarkRead(ctx context.Context, id int64) error {
	return t.Store.MarkRead(ctx, id, time.Now())
}

// newID returns a random ID for a task or an attempt.
func newID() (string, error) {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("task: %w", err)
	}
	return hex.EncodeToString(b[:]), nil
}
