package desktop

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/AMohamed0/relay/internal/session"
	"github.com/AMohamed0/relay/internal/storage"
	"github.com/AMohamed0/relay/internal/task"
)

// Tasks is what the window may ask about delegated tasks and the inbox their
// workers report into, and what it may do with them.
type Tasks struct {
	Backend *Backend
}

// TellInbox tells the window that the inbox or a task changed, so it reads
// them again. The app calls it when the reporter says it stored a report.
func TellInbox(b *Backend) {
	b.Emit(InboxChanged, nil)
}

func (t *Tasks) tasks() *task.Tasks {
	return &task.Tasks{Store: t.Backend.Store, Launcher: t.Backend.Launcher}
}

// DelegateRequest is what the Delegate form holds.
type DelegateRequest struct {
	// Session is the session that delegates.
	Session  string `json:"session"`
	Provider string `json:"provider"`
	// Task is the work and how its result will be judged, in the person's words.
	Task string `json:"task"`
	// Writes gives the worker a Git worktree and branch of its own to change
	// files in. Without it the worker is told only to read.
	Writes bool `json:"writes"`
	// Mode is how much the worker may do without asking, in its provider's
	// terms. Empty means the provider's mode for reading or for editing.
	Mode string `json:"mode"`
	// Model is the worker provider's own name for a model. Empty means its default.
	Model string `json:"model"`
	// Effort is the thinking level the worker starts at. Empty means the person's own default.
	Effort string `json:"effort"`
}

// Delegate hands a task from a session to a new worker and returns the
// worker's session. The worker gets the task as its first message, typed
// once when its provider is ready, and nothing else from Relay.
func (t *Tasks) Delegate(ctx context.Context, r DelegateRequest) (Session, error) {
	made, err := t.tasks().Delegate(ctx, task.Request{
		Parent: r.Session, Provider: r.Provider, Text: r.Task, Writes: r.Writes, Mode: r.Mode, Model: r.Model, Effort: r.Effort,
	})
	// A task is stored before its worker starts, so a start that failed can
	// still have left a task for the window to show.
	TellInbox(t.Backend)
	if err != nil {
		return Session{}, errors.New(plain(err))
	}
	return t.worker(ctx, made)
}

// Retry gives a task that failed, or whose worker never started, a new
// attempt with a new worker, and returns that worker's session. It is
// refused while the earlier worker still runs: a task never has two.
func (t *Tasks) Retry(ctx context.Context, id string) (Session, error) {
	made, err := t.tasks().Retry(ctx, id)
	TellInbox(t.Backend)
	if err != nil {
		return Session{}, errors.New(plain(err))
	}
	return t.worker(ctx, made)
}

// worker returns the picture of the session that works on a task now.
func (t *Tasks) worker(ctx context.Context, made storage.Task) (Session, error) {
	attempt, err := t.Backend.Store.Attempt(ctx, made.Attempt)
	if err != nil {
		return Session{}, err
	}
	return (&Sessions{Backend: t.Backend}).current(ctx, attempt.Session)
}

// plain words a refusal for the form or the item it is shown under.
func plain(err error) string {
	switch {
	case errors.Is(err, task.ErrNoRepository):
		return "This workspace is not a Git repository, so a task that writes cannot have a worktree of its own. Delegate it read-only, or run git init in the folder first."
	case errors.Is(err, task.ErrNested):
		return "A delegated session cannot delegate further."
	case errors.Is(err, task.ErrNoText):
		return "Describe the task first."
	case errors.Is(err, task.ErrRunning):
		return "The task's worker is still running. End its session, then retry."
	case errors.Is(err, storage.ErrClosed):
		return "The task already has its result, so there is nothing to retry."
	case errors.Is(err, storage.ErrDecided):
		return "This request was already answered."
	case errors.Is(err, session.ErrFolderRemoved):
		return "This session's folder was removed, so it can't go on there. Start a new session to keep working."
	}
	return err.Error()
}

// Task is one delegated task as the inspector shows it.
type Task struct {
	ID string `json:"id"`
	// Text is the task as it was delegated.
	Text     string `json:"text"`
	Provider string `json:"provider"`
	// Writes says the task has a worktree of its own to change files in.
	Writes bool `json:"writes"`
	// State is queued, running, awaiting_input, completed or failed, or
	// not_started when the task's worker never ran. A task that failed or
	// was not started can be retried.
	State string `json:"state"`
	// Worker is the session of the task's current attempt.
	Worker    string `json:"worker"`
	CreatedMs int64  `json:"createdMs"`
}

// Delegated returns the tasks a session delegated, oldest first.
func (t *Tasks) Delegated(ctx context.Context, session string) ([]Task, error) {
	stored, err := t.Backend.Store.Delegated(ctx, session)
	if err != nil {
		return nil, err
	}
	out := make([]Task, 0, len(stored))
	for _, one := range stored {
		attempt, err := t.Backend.Store.Attempt(ctx, one.Attempt)
		if err != nil {
			return nil, err
		}
		state := string(one.State)
		if one.State == storage.TaskQueued && attempt.State == storage.AttemptNotStarted {
			state = string(storage.AttemptNotStarted)
		}
		out = append(out, Task{
			ID: one.ID, Text: one.Text, Provider: one.Provider, Writes: one.Worktree != "", State: state,
			Worker: attempt.Session, CreatedMs: one.Created.UnixMilli(),
		})
	}
	return out, nil
}

// InboxItem is one report from a delegation's worker, as the Inbox lists it.
type InboxItem struct {
	ID int64 `json:"id"`
	// Kind is result, findings, question or failure.
	Kind string `json:"kind"`
	// Text is what the worker reported.
	Text string `json:"text"`
	// Task is the task the report is about, and TaskText that task as it
	// was delegated.
	Task     string `json:"task"`
	TaskText string `json:"taskText"`
	// Worker is the session that reported, Provider its provider and Parent
	// the session that delegated the task.
	Worker   string `json:"worker"`
	Provider string `json:"provider"`
	Parent   string `json:"parent"`
	Read     bool   `json:"read"`
	// CreatedMs is when the report came in, in milliseconds since 1970.
	CreatedMs int64 `json:"createdMs"`
	// Retry says the task can be given a new attempt: it failed, and this
	// failure is the last that was heard of it.
	Retry bool `json:"retry"`
}

// Inbox returns every report the person has not cleared, newest first. A
// cleared failure its task can still be retried from stays listed. The window asks when it opens
// and again whenever InboxChanged says something changed.
func (t *Tasks) Inbox(ctx context.Context) ([]InboxItem, error) {
	reports, err := t.Backend.Store.Inbox(ctx, "")
	if err != nil {
		return nil, err
	}
	// Several reports can be about one task, and come from one attempt.
	tasks, workers := map[string]storage.Task{}, map[string]string{}
	out := make([]InboxItem, 0, len(reports))
	for _, r := range reports {
		about, known := tasks[r.Task]
		if !known {
			if about, err = t.Backend.Store.Task(ctx, r.Task); err != nil {
				return nil, err
			}
			tasks[r.Task] = about
		}
		worker, known := workers[r.Attempt]
		if !known {
			attempt, err := t.Backend.Store.Attempt(ctx, r.Attempt)
			if err != nil {
				return nil, err
			}
			worker = attempt.Session
			workers[r.Attempt] = worker
		}
		retry := r.Kind == storage.Failure && about.State == storage.TaskFailed && about.Attempt == r.Attempt
		if !r.Cleared.IsZero() && !retry {
			continue
		}
		out = append(out, InboxItem{
			ID: r.ID, Kind: string(r.Kind), Text: r.Text, Task: about.ID, TaskText: about.Text,
			Worker: worker, Provider: about.Provider, Parent: about.Parent,
			Read: !r.Read.IsZero(), CreatedMs: r.Created.UnixMilli(), Retry: retry,
		})
	}
	slices.Reverse(out)
	return out, nil
}

// Proposal is a delegation a session asked for that waits for the person's yes.
type Proposal struct {
	ID int64 `json:"id"`
	// Parent is the session that asked.
	Parent   string `json:"parent"`
	Provider string `json:"provider"`
	Title    string `json:"title"`
	Text     string `json:"text"`
	// Writes means the worker would change files, in a worktree of its own.
	Writes bool `json:"writes"`
	// Mode is the provider mode the session asked for, or empty for the
	// provider's own for reading or for editing.
	Mode      string `json:"mode"`
	CreatedMs int64  `json:"createdMs"`
}

// Proposals returns the delegations that wait for the person's yes, oldest first.
func (t *Tasks) Proposals(ctx context.Context) ([]Proposal, error) {
	waiting, err := t.Backend.Store.Proposals(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]Proposal, 0, len(waiting))
	for _, p := range waiting {
		out = append(out, Proposal{ID: p.ID, Parent: p.Parent, Provider: p.Provider, Title: p.Title, Text: p.Text, Writes: p.Writes, Mode: p.Mode, CreatedMs: p.Created.UnixMilli()})
	}
	return out, nil
}

// Approve is the person's yes to a proposal. The delegation starts as it was
// asked for, and its worker's session is returned.
func (t *Tasks) Approve(ctx context.Context, id int64) (Session, error) {
	made, err := t.tasks().Approve(ctx, id)
	// Told either way: a start that failed puts the proposal back to waiting.
	TellInbox(t.Backend)
	if err != nil {
		return Session{}, errors.New(plain(err))
	}
	return t.worker(ctx, made)
}

// Decline is the person's no to a proposal. Nothing starts.
func (t *Tasks) Decline(ctx context.Context, id int64) error {
	err := t.tasks().Decline(ctx, id)
	TellInbox(t.Backend)
	return err
}

// MarkRead records that the person read one inbox item.
func (t *Tasks) MarkRead(ctx context.Context, id int64) error {
	if err := t.Backend.Store.MarkRead(ctx, id, time.Now()); err != nil {
		return err
	}
	TellInbox(t.Backend)
	return nil
}

// MarkAllRead records that the person read everything in the inbox.
func (t *Tasks) MarkAllRead(ctx context.Context) error {
	now := time.Now()
	if err := t.Backend.Store.MarkAllRead(ctx, now); err != nil {
		return err
	}
	if err := t.Backend.Store.MarkAllIncidentsRead(ctx, now); err != nil {
		return err
	}
	TellInbox(t.Backend)
	return nil
}

// ClearRead takes the read reports and alerts that wait for nothing more
// off the Inbox list. Sessions still read their reports with relay task inbox.
func (t *Tasks) ClearRead(ctx context.Context) error {
	if err := t.Backend.Store.ClearRead(ctx, time.Now()); err != nil {
		return err
	}
	TellInbox(t.Backend)
	return nil
}
