package handoff

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/AMohamed0/relay/internal/repo"
	"github.com/AMohamed0/relay/internal/storage"
)

// ErrNoNext means a checkpoint was given without a next action, the one
// thing whoever carries the work on cannot do without.
var ErrNoNext = errors.New("handoff: a checkpoint needs a next action")

// Milestone is what a session says when it saves a checkpoint. Relay reads
// the rest from Git: the branch, the commit that is checked out and the
// changed files.
type Milestone struct {
	// Objective is what the work is for. Empty means as it was: the last
	// checkpoint's objective, or failing that the task's own text or the
	// title of the session that began the work.
	Objective string
	Decisions string
	// Tests are the tests that were run and how they came out.
	Tests string
	// Next is what whoever carries the work on should do first.
	Next string
}

// Save stores a checkpoint of the work a session holds. Only the holder may:
// a session whose work has moved on, such as an attempt its task has left
// behind, is refused with storage.ErrNotHolder, and one that was handed the
// work is refused with storage.ErrUnacknowledged until it has acknowledged
// the checkpoint that came with it.
func (h *Handoffs) Save(ctx context.Context, session string, m Milestone) (storage.Checkpoint, error) {
	next := strings.TrimSpace(m.Next)
	if next == "" {
		return storage.Checkpoint{}, ErrNoNext
	}
	w, earlier, err := h.held(ctx, session)
	if err != nil {
		return storage.Checkpoint{}, err
	}
	if w.Pending != 0 {
		return storage.Checkpoint{}, fmt.Errorf("handoff: checkpoint %d: %w", w.Pending, storage.ErrUnacknowledged)
	}
	objective := strings.TrimSpace(m.Objective)
	if objective == "" {
		if objective, err = h.objective(ctx, w, earlier); err != nil {
			return storage.Checkpoint{}, err
		}
	}
	reader, folder, err := h.folder(ctx, w)
	if err != nil {
		return storage.Checkpoint{}, err
	}
	state, err := reader.Status(ctx, folder)
	if err != nil {
		return storage.Checkpoint{}, err
	}
	return h.Store.SaveCheckpoint(ctx, storage.Checkpoint{
		Session: session, Objective: objective, Branch: state.Branch, Baseline: state.Revision, Files: state.Files,
		Decisions: strings.TrimSpace(m.Decisions), Tests: strings.TrimSpace(m.Tests), Next: next, Created: h.now(),
	})
}

const summaryLabel = "Auto-summarized - review before handoff: "

// Assemble stores a checkpoint for work whose session cannot be asked for
// one, because it was interrupted or ran into its limit. Relay puts it
// together itself, from the last checkpoint the session saved and from Git
// as it is now. See Assembled for what it says.
func (h *Handoffs) Assemble(ctx context.Context, session string) (storage.Checkpoint, error) {
	w, earlier, err := h.held(ctx, session)
	if err != nil {
		return storage.Checkpoint{}, err
	}
	objective, err := h.objective(ctx, w, earlier)
	if err != nil {
		return storage.Checkpoint{}, err
	}
	// What a session said is only in the checkpoints it saved itself. One
	// that Relay assembled repeats an earlier one.
	var last *storage.Checkpoint
	for i := range earlier {
		if !earlier[i].Assembled {
			last = &earlier[i]
		}
	}
	reader, folder, err := h.folder(ctx, w)
	if err != nil {
		return storage.Checkpoint{}, err
	}
	state, err := reader.Status(ctx, folder)
	if err != nil {
		return storage.Checkpoint{}, err
	}
	c := Assembled(objective, last, state)
	if !h.Auto && h.Summarize != nil && state.Repository {
		decisions, next := h.Summarize(ctx, c.Objective, func() (string, error) { return reader.Patch(ctx, folder) })
		if decisions != "" && next != "" {
			c.Decisions, c.Next = summaryLabel+decisions, summaryLabel+next
		}
	}
	c.Session, c.Created = session, h.now()
	return h.Store.SaveCheckpoint(ctx, c)
}

// Assembled builds the checkpoint Relay writes when a session cannot be
// asked. The same progress and the same Git state always give the same
// checkpoint: no model is involved.
//
// The branch, the baseline and the changed files are Git's, as they are now.
// The decisions, the tests and the next action are the ones of last, the
// latest checkpoint the session saved itself, and each says so, because the
// files may have moved on since. Without one, objective is used and the rest
// says that nothing was recorded. It never claims the work is further than
// the session said.
func Assembled(objective string, last *storage.Checkpoint, now repo.State) storage.Checkpoint {
	c := storage.Checkpoint{
		Assembled: true, Objective: objective, Branch: now.Branch, Baseline: now.Revision, Files: now.Files,
		Decisions: "None recorded: the session saved no checkpoint of its own.",
		Tests:     "None recorded.",
		Next: "Read the changed files to see how far the work got. Relay assembled this checkpoint from Git alone, " +
			"because the session could not be asked.",
	}
	if last == nil {
		return c
	}
	if last.Objective != "" {
		c.Objective = last.Objective
	}
	c.Decisions = fmt.Sprintf("None recorded at checkpoint %d, the last one the session saved itself.", last.Number)
	if last.Decisions != "" {
		c.Decisions = fmt.Sprintf("Carried over from checkpoint %d, the last one the session saved itself: %s", last.Number, last.Decisions)
	}
	c.Tests = fmt.Sprintf("Not known for the files as they are now. None were recorded at checkpoint %d.", last.Number)
	if last.Tests != "" {
		c.Tests = fmt.Sprintf("Not known for the files as they are now. At checkpoint %d: %s", last.Number, last.Tests)
	}
	moved := "The files are as they were then."
	if last.Branch != now.Branch || last.Baseline != now.Revision || !slices.Equal(last.Files, now.Files) {
		moved = "The files have changed since then."
	}
	c.Next = fmt.Sprintf("Compare the changed files with checkpoint %d before going on. Relay assembled this checkpoint from Git, "+
		"because the session could not be asked. %s The next action recorded then: %s", last.Number, moved, last.Next)
	return c
}

// Checkpoints returns every checkpoint of the work a session is on, oldest
// first. A session that no longer holds the work can still read them.
func (h *Handoffs) Checkpoints(ctx context.Context, session string) ([]storage.Checkpoint, error) {
	w, err := h.Store.Work(ctx, session)
	if err != nil {
		return nil, err
	}
	return h.Store.Checkpoints(ctx, w.ID, 0)
}

// Acknowledge records that a session has read the checkpoint it was handed
// with the work. It reports whether this call recorded it: a repeat changes
// nothing. Until it is recorded, the session's work says which checkpoint is
// pending, and the session cannot save one of its own.
func (h *Handoffs) Acknowledge(ctx context.Context, session string, number int) (bool, error) {
	return h.Store.Acknowledge(ctx, session, number)
}

// Current reports whether the work's latest checkpoint describes its folder
// as it is now: the same branch, commit and changed files. When it does not,
// or there is none, a handoff should start from a freshly assembled one.
func (h *Handoffs) Current(ctx context.Context, session string) (bool, error) {
	w, earlier, err := h.held(ctx, session)
	if err != nil {
		return false, err
	}
	if len(earlier) == 0 {
		return false, nil
	}
	reader, folder, err := h.folder(ctx, w)
	if err != nil {
		return false, err
	}
	state, err := reader.Status(ctx, folder)
	if err != nil {
		return false, err
	}
	latest := earlier[len(earlier)-1]
	return latest.Branch == state.Branch && latest.Baseline == state.Revision && slices.Equal(latest.Files, state.Files), nil
}

// held returns the work a session holds, with its checkpoints so far. It
// refuses a session that does not hold its work before anything is read from
// Git for it. The store checks again when it writes.
func (h *Handoffs) held(ctx context.Context, session string) (storage.Work, []storage.Checkpoint, error) {
	w, err := h.Store.Work(ctx, session)
	if err != nil {
		return storage.Work{}, nil, err
	}
	if w.Holder != session {
		return storage.Work{}, nil, fmt.Errorf("handoff: session %s: %w", session, storage.ErrNotHolder)
	}
	earlier, err := h.Store.Checkpoints(ctx, w.ID, 0)
	if err != nil {
		return storage.Work{}, nil, err
	}
	return w, earlier, nil
}

// objective says what a piece of work is for when nobody says so afresh: as
// its latest checkpoint has it, or else the task's own text, or else the
// title of the session that began it.
func (h *Handoffs) objective(ctx context.Context, w storage.Work, earlier []storage.Checkpoint) (string, error) {
	if len(earlier) > 0 && earlier[len(earlier)-1].Objective != "" {
		return earlier[len(earlier)-1].Objective, nil
	}
	if w.Task != "" {
		task, err := h.Store.Task(ctx, w.Task)
		return task.Text, err
	}
	began, err := h.Store.Session(ctx, w.ID)
	return began.Title, err
}

// folder returns the folder the work is written in, a task's own worktree or
// the session's, or else the workspace folder, with a reader for what Git
// knows about it. The reader only reads.
func (h *Handoffs) folder(ctx context.Context, w storage.Work) (repo.Reader, string, error) {
	workspace, err := h.Store.Workspace(ctx, w.Workspace)
	if err != nil {
		return repo.Reader{}, "", err
	}
	folder := workspace.Path
	if w.Task != "" {
		task, err := h.Store.Task(ctx, w.Task)
		if err != nil {
			return repo.Reader{}, "", err
		}
		if task.Worktree != "" {
			folder = task.Worktree
		}
	} else if tree, err := h.Store.SessionWorktree(ctx, w.Holder); err == nil && tree.Removed.IsZero() {
		folder = tree.Path
	} else if err != nil && !errors.Is(err, storage.ErrNotFound) {
		return repo.Reader{}, "", err
	}
	program, err := h.Launcher.Executable("git")
	if err != nil {
		return repo.Reader{}, "", err
	}
	return repo.Reader{Git: program}, folder, nil
}
