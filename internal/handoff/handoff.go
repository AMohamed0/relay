// Package handoff saves checkpoints of a piece of work and moves the work
// from the session that holds it to another: to a new session of another
// provider when a limit runs low, and back once the limit has refilled.
//
// Nothing moves without the person. A move is first stored as a preview,
// which holds the exact text the receiving session will be given and the Git
// state and ownership that text was computed from. Only a call that names
// that preview carries it out, and only if Git and ownership are still as
// the preview saw them and the session that held the work can be shown to
// have stopped writing.
//
// Nothing here waits on a session or types to one. The receiver is given its
// first message the way every session is, and says the rest itself through
// the relay command. A provider's own transcript is never read or rewritten.
package handoff

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/AMohamed0/relay/internal/session"
	"github.com/AMohamed0/relay/internal/storage"
	"github.com/AMohamed0/relay/internal/terminal"
)

// What can be wrong with a handoff. Each is something the person can act on,
// so it is worded for them.
var (
	// ErrStale means Git, the checkpoints or the work's holder are not as
	// the preview saw them, so the person approved something else than what
	// would now be sent. Nothing was moved.
	ErrStale = errors.New("handoff: the work changed since this preview, so it needs a fresh one")
	// ErrNotReleased means the session that holds the work could not be
	// shown to have stopped writing. Nothing was moved.
	ErrNotReleased = errors.New("handoff: the session that holds the work cannot be shown to have stopped, so nothing was moved")
	// ErrHolds means a return was asked for to the session that holds the work.
	ErrHolds = errors.New("handoff: the session holds the work already")
	// ErrEnded means a return was asked for to a session the person ended.
	ErrEnded = errors.New("handoff: the session was ended, so the work cannot go back to it: hand it to a new session instead")
)

// Handoffs saves checkpoints and moves work between sessions.
type Handoffs struct {
	Store *storage.Store
	// Launcher starts the receiving sessions, finds Git and names the core
	// that says whether a session has stopped. Reading checkpoints and
	// acknowledging one work without it.
	Launcher *session.Launcher
	// Auto says these handoffs are made by Autopilot, under the rules the
	// person switched on, and not approved one by one. The receiver is told
	// which it was.
	Auto bool
	// Summarize optionally drafts text for a handoff the person will review.
	Summarize func(context.Context, string, func() (string, error)) (decisions, next string)
}

// Request describes a handoff to a new session.
type Request struct {
	// ConfirmedOpen is set only after a person accepts the permission warning for this receiver.
	ConfirmedOpen bool
	// Session is the session that holds the work.
	Session string
	// Provider is the provider whose new session takes the work over.
	Provider string
	// Mode is how much the new session may do without asking, in its
	// provider's own terms. It has to be stated: the mode of the session
	// that hands over means nothing to another provider.
	Mode string
	// Model is the provider's own name for a model. Empty means its default.
	Model string
	// Effort is the thinking level the new session starts at. Empty means
	// the person's own default.
	Effort string
	// Title names the new session. Empty means the title of the session
	// that hands over.
	Title string
}

// Preview prepares handing the work a session holds to a new session of a
// provider, and stores what it prepared. Nothing moves: the result is for
// the person to read, and its ID is what Approve takes.
func (h *Handoffs) Preview(ctx context.Context, r Request) (storage.Handoff, error) {
	sender, err := h.Store.Session(ctx, r.Session)
	if err != nil {
		return storage.Handoff{}, err
	}
	w, err := h.Store.Work(ctx, sender.ID)
	if err != nil {
		return storage.Handoff{}, err
	}
	title := strings.TrimSpace(r.Title)
	if title == "" {
		title = sender.Title
	}
	// A provider or mode Relay cannot start is refused here, before the
	// person is shown anything to approve.
	receiver, err := h.Launcher.Prepare(ctx, session.Request{
		Open: !h.Auto && r.ConfirmedOpen && r.Provider == "codex", Workspace: sender.Workspace, Provider: r.Provider, Title: title, Model: r.Model, Mode: r.Mode, Effort: r.Effort,
	})
	if err != nil {
		return storage.Handoff{}, err
	}
	preview := storage.Handoff{
		Sender: sender.ID, Receiver: receiver.ID,
		Provider: receiver.Provider, Model: receiver.Model, Mode: receiver.Mode, Effort: receiver.Effort, Title: receiver.Title,
	}
	if w.Task != "" {
		if preview.Attempt, err = newID(); err != nil {
			return storage.Handoff{}, err
		}
	}
	return h.store(ctx, preview)
}

// Return prepares bringing work back to a session that held it before, from
// whichever session holds it now, and stores what it prepared. The session
// is told of every checkpoint it has not seen and of Git as it is now. Like
// Preview it moves nothing.
func (h *Handoffs) Return(ctx context.Context, to string) (storage.Handoff, error) {
	receiver, err := h.Store.Session(ctx, to)
	if err != nil {
		return storage.Handoff{}, err
	}
	if !receiver.Ended.IsZero() {
		return storage.Handoff{}, fmt.Errorf("session %s: %w", to, ErrEnded)
	}
	w, err := h.Store.Work(ctx, receiver.ID)
	if err != nil {
		return storage.Handoff{}, err
	}
	if w.Holder == receiver.ID {
		return storage.Handoff{}, fmt.Errorf("session %s: %w", to, ErrHolds)
	}
	preview := storage.Handoff{
		Sender: w.Holder, Receiver: receiver.ID, Return: true,
		Provider: receiver.Provider, Model: receiver.Model, Mode: receiver.Mode, Effort: receiver.Effort, Title: receiver.Title,
	}
	if w.Task != "" {
		attempt, err := h.Store.WorkerAttempt(ctx, receiver.ID)
		if err != nil {
			return storage.Handoff{}, err
		}
		preview.Attempt = attempt.ID
	}
	return h.store(ctx, preview)
}

// store composes a preview and keeps it.
func (h *Handoffs) store(ctx context.Context, preview storage.Handoff) (storage.Handoff, error) {
	preview, err := h.compose(ctx, preview)
	if err != nil {
		return storage.Handoff{}, err
	}
	if preview.ID, err = newID(); err != nil {
		return storage.Handoff{}, err
	}
	preview.Created = time.UnixMilli(h.now().UnixMilli())
	if err := h.Store.CreateHandoff(ctx, preview); err != nil {
		return storage.Handoff{}, err
	}
	return preview, nil
}

// compose reads the work, its checkpoints and Git as they are now, and
// fills in what a handoff between the preview's two sessions would send and
// what that was computed from. A preview is composed once when it is made
// and once more when it is approved: the two must agree.
func (h *Handoffs) compose(ctx context.Context, p storage.Handoff) (storage.Handoff, error) {
	w, all, err := h.held(ctx, p.Sender)
	if err != nil {
		return storage.Handoff{}, err
	}
	// A manual preview may have been cancelled. Do not give its unreviewed
	// model output to an automatic receiver.
	if h.Auto {
		for i, c := range all {
			if c.Assembled && strings.HasPrefix(c.Decisions, summaryLabel) {
				all[i].Decisions = "Auto-summary omitted from automatic handoff."
				all[i].Next = "Review the changed files before continuing."
			}
		}
	}
	t := transfer{back: p.Return, auto: h.Auto, unseen: all, reporter: h.Launcher.Reporter}
	if t.sender, err = h.Store.Session(ctx, p.Sender); err != nil {
		return storage.Handoff{}, err
	}
	if w.Task != "" {
		task, err := h.Store.Task(ctx, w.Task)
		if err != nil {
			return storage.Handoff{}, err
		}
		if task.State == storage.TaskCompleted {
			return storage.Handoff{}, fmt.Errorf("handoff: task %s: %w", task.ID, storage.ErrClosed)
		}
		t.task = &task
	}
	if p.Return {
		back, err := h.Store.Work(ctx, p.Receiver)
		if err != nil {
			return storage.Handoff{}, err
		}
		t.seen = back.Seen
		for len(t.unseen) > 0 && t.unseen[0].Number <= t.seen {
			t.unseen = t.unseen[1:]
		}
	}
	if len(all) > 0 {
		t.latest = &all[len(all)-1]
	}
	if t.objective, err = h.objective(ctx, w, all); err != nil {
		return storage.Handoff{}, err
	}
	reader, folder, err := h.folder(ctx, w)
	if err != nil {
		return storage.Handoff{}, err
	}
	if t.state, err = reader.Status(ctx, folder); err != nil {
		return storage.Handoff{}, err
	}
	if p.Fingerprint, err = reader.Fingerprint(ctx, folder); err != nil {
		return storage.Handoff{}, err
	}
	p.Work, p.Text, p.Branch, p.Revision, p.Checkpoint = w.ID, t.text(), t.state.Branch, t.state.Revision, w.Checkpoint
	return p, nil
}

// Approve carries out a stored preview. It is the only way work moves, and
// it names the preview the person saw.
//
// Git, the checkpoints and ownership are read again first. If anything
// differs from what the preview was computed from, the answer is ErrStale
// and the person needs a fresh preview. Then the core is asked about the
// session that holds the work: unless its program has gone, or is parked,
// which is to say it reports itself idle or done, the answer is
// ErrNotReleased. In both cases nothing has changed.
//
// Otherwise the receiver becomes the work's holder in one step in the
// store, and its program is started with the preview's text as its first
// message: a new session for a handoff, and for a return the session's own
// conversation again, or a new one when the provider never named it. A
// receiver whose program still runs is not started again: the text then
// waits with the session as any first message does, to be typed when the
// provider next reports itself idle. The session that handed over is never
// typed to and never stopped.
//
// When the receiver's program does not start, the work is with the receiver
// all the same, and the error says so: starting it again is then enough.
func (h *Handoffs) Approve(ctx context.Context, id string) (storage.Handoff, error) {
	stored, err := h.Store.Handoff(ctx, id)
	if err != nil {
		return storage.Handoff{}, err
	}
	if !stored.Approved.IsZero() {
		return storage.Handoff{}, fmt.Errorf("handoff %s: %w", id, storage.ErrApproved)
	}
	fresh, err := h.compose(ctx, stored)
	if errors.Is(err, storage.ErrNotHolder) {
		return storage.Handoff{}, fmt.Errorf("%w: another session holds the work now", ErrStale)
	}
	if err != nil {
		return storage.Handoff{}, err
	}
	if changed := difference(stored, fresh); changed != "" {
		return storage.Handoff{}, fmt.Errorf("%w: %s", ErrStale, changed)
	}
	if stored.Return {
		receiver, err := h.Store.Session(ctx, stored.Receiver)
		if err != nil {
			return storage.Handoff{}, err
		}
		if !receiver.Ended.IsZero() {
			return storage.Handoff{}, fmt.Errorf("session %s: %w", receiver.ID, ErrEnded)
		}
	}
	if err := h.released(ctx, stored.Sender); err != nil {
		return storage.Handoff{}, err
	}
	running, err := h.live(ctx, stored.Receiver)
	if err != nil {
		return storage.Handoff{}, err
	}

	done, err := h.Store.Transfer(ctx, id, h.now())
	if errors.Is(err, storage.ErrOutdated) {
		return storage.Handoff{}, fmt.Errorf("%w: %w", ErrStale, err)
	}
	if err != nil {
		return storage.Handoff{}, err
	}
	if !running {
		if err := h.start(ctx, done); err != nil {
			// Whether a program started is for the core to say, not this error.
			if started, asked := h.live(ctx, done.Receiver); asked != nil || !started {
				return done, fmt.Errorf("handoff: session %s holds the work now, but its program did not start: %w",
					done.Receiver, errors.Join(err, asked))
			}
		}
	}
	if done.Attempt == "" {
		return done, nil
	}
	if err := h.Store.AttemptStarted(ctx, done.Attempt); err != nil {
		if errors.Is(err, storage.ErrStale) && !running {
			// The task was given another attempt while this one started.
			// Its worker must not run beside the new one.
			return done, errors.Join(err, h.Launcher.End(ctx, done.Receiver))
		}
		return done, err
	}
	return done, nil
}

// difference says what is not as a preview saw it, or nothing.
func difference(stored, fresh storage.Handoff) string {
	switch {
	case stored.Branch != fresh.Branch:
		return "another branch is checked out"
	case stored.Revision != fresh.Revision:
		return "a commit landed"
	case stored.Fingerprint != fresh.Fingerprint:
		return "files changed"
	case stored.Checkpoint != fresh.Checkpoint:
		return "a checkpoint was saved"
	case stored.Text != fresh.Text:
		return "what the receiver would be told is different"
	}
	return ""
}

// released asks the core whether a session has stopped writing. It has when
// no program of its runs any more, or when the one that runs is parked: the
// provider itself reports that it is idle or done. A program that works,
// that waits on a prompt of its own or that has never said what it is doing
// may still write, and so may one the core cannot be asked about.
func (h *Handoffs) released(ctx context.Context, id string) error {
	client, err := terminal.Dial(ctx, h.Launcher.Socket)
	if err != nil {
		return fmt.Errorf("%w: the core could not be asked: %w", ErrNotReleased, err)
	}
	defer client.Close()
	running, err := client.List(ctx, map[string]string{terminal.LabelSession: id})
	if err != nil {
		return fmt.Errorf("%w: the core could not be asked: %w", ErrNotReleased, err)
	}
	for _, t := range running {
		switch {
		case t.Status == nil:
			return fmt.Errorf("%w: its program runs and has not said what it is doing", ErrNotReleased)
		case t.Status.State != "idle" && t.Status.State != "done":
			return fmt.Errorf("%w: its program reports itself %s", ErrNotReleased, t.Status.State)
		}
	}
	return nil
}

// live asks the core whether a session has a running program.
func (h *Handoffs) live(ctx context.Context, id string) (bool, error) {
	client, err := terminal.Dial(ctx, h.Launcher.Socket)
	if err != nil {
		return false, err
	}
	defer client.Close()
	running, err := client.List(ctx, map[string]string{terminal.LabelSession: id})
	return len(running) > 0, err
}

// start starts the receiver's program after a handoff was carried out.
func (h *Handoffs) start(ctx context.Context, done storage.Handoff) error {
	if !done.Return {
		receiver, err := h.Store.Session(ctx, done.Receiver)
		if err != nil {
			return err
		}
		return h.Launcher.Launch(ctx, receiver)
	}
	err := h.Launcher.Resume(ctx, done.Receiver)
	if errors.Is(err, session.ErrNoConversation) {
		return h.Launcher.Restart(ctx, done.Receiver)
	}
	return err
}

// now is the launcher's clock, so that one clock dates everything Relay stores.
func (h *Handoffs) now() time.Time {
	if h.Launcher != nil && h.Launcher.Now != nil {
		return h.Launcher.Now()
	}
	return time.Now()
}

// newID returns a random ID for a handoff or an attempt.
func newID() (string, error) {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("handoff: %w", err)
	}
	return hex.EncodeToString(b[:]), nil
}
