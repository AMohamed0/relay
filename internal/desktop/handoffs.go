package desktop

import (
	"context"
	"errors"
	"time"

	"github.com/AMohamed0/relay/internal/handoff"
	"github.com/AMohamed0/relay/internal/storage"
)

// Checkpoint is a saved milestone of a piece of work, as the window shows it.
type Checkpoint struct {
	Number   int    `json:"number"`
	Provider string `json:"provider"`
	// Assembled means Relay put it together from Git and the last saved
	// progress, because the session could not be asked.
	Assembled bool   `json:"assembled"`
	Objective string `json:"objective"`
	Branch    string `json:"branch"`
	Decisions string `json:"decisions"`
	Tests     string `json:"tests"`
	Next      string `json:"next"`
	// Files is how many files differed from the last commit.
	Files     int   `json:"files"`
	CreatedMs int64 `json:"createdMs"`
}

// Work is where a session stands with the work it does or did.
type Work struct {
	// Holds means this session is the one that may change the work now.
	Holds bool `json:"holds"`
	// Holder is the session that holds the work.
	Holder string `json:"holder"`
	// Seen is the latest checkpoint this session has seen, and Pending one
	// it was handed with the work and has yet to acknowledge, or zero.
	Seen    int `json:"seen"`
	Pending int `json:"pending"`
	// Checkpoints are the work's checkpoints, oldest first.
	Checkpoints []Checkpoint `json:"checkpoints"`
}

// HandoffRequest asks for a preview of handing a session's work to a new
// session of a provider.
type HandoffRequest struct {
	ConfirmedOpen bool   `json:"confirmedOpen"`
	Session       string `json:"session"`
	Provider      string `json:"provider"`
	// Mode is how much the new session may do without asking, in the
	// receiving provider's own terms.
	Mode string `json:"mode"`
	// Model is the receiving provider's own name for a model. Empty means its default.
	Model string `json:"model"`
	// Effort is the thinking level the new session starts at. Empty means the person's own default.
	Effort string `json:"effort"`
	// Title names the new session. Empty means the title of the session that hands over.
	Title string `json:"title"`
}

// CheckpointRequest is what the window sends to save a checkpoint of the work
// a session holds. Next is required; the others may be empty.
type CheckpointRequest struct {
	Session   string `json:"session"`
	Objective string `json:"objective"`
	Decisions string `json:"decisions"`
	Tests     string `json:"tests"`
	Next      string `json:"next"`
}

// HandoffPreview is what a handoff would send, for the person to read before
// anything moves.
type HandoffPreview struct {
	ID string `json:"id"`
	// Return means the work goes back to a session that held it before.
	Return bool `json:"return"`
	// Sender is the session that holds the work now.
	Sender string `json:"sender"`
	// Provider is the provider that receives the work.
	Provider string `json:"provider"`
	Title    string `json:"title"`
	// Text is the receiver's first message, exactly as it will be typed.
	Text       string `json:"text"`
	Branch     string `json:"branch"`
	Checkpoint int    `json:"checkpoint"`
}

// Handoffs shows checkpoints and moves work between sessions, each move
// only after the person has read and approved exactly what is sent.
type Handoffs struct {
	Backend *Backend
}

func (h *Handoffs) handoffs() *handoff.Handoffs {
	return &handoff.Handoffs{Store: h.Backend.Store, Launcher: h.Backend.Launcher, Summarize: h.Backend.Preferences.Summary}
}

// Work returns where a session stands with its work, and the work's checkpoints.
func (h *Handoffs) Work(ctx context.Context, session string) (Work, error) {
	w, err := h.Backend.Store.Work(ctx, session)
	if err != nil {
		return Work{}, err
	}
	points, err := h.Backend.Store.Checkpoints(ctx, w.ID, 0)
	if err != nil {
		return Work{}, err
	}
	out := Work{Holds: w.Holder == session, Holder: w.Holder, Seen: w.Seen, Pending: w.Pending, Checkpoints: make([]Checkpoint, 0, len(points))}
	for _, c := range points {
		out.Checkpoints = append(out.Checkpoints, checkpointOf(c))
	}
	return out, nil
}

// SaveCheckpoint saves a checkpoint of the work the session holds and returns
// it. Relay reads the branch, commit and changed files from Git itself.
func (h *Handoffs) SaveCheckpoint(ctx context.Context, r CheckpointRequest) (Checkpoint, error) {
	saved, err := h.handoffs().Save(ctx, r.Session, handoff.Milestone{
		Objective: r.Objective, Decisions: r.Decisions, Tests: r.Tests, Next: r.Next,
	})
	if err != nil {
		return Checkpoint{}, errors.New(say(err))
	}
	return checkpointOf(saved), nil
}

// Acknowledge records that a session has read the checkpoint it was handed
// with the work. Only the first acknowledgement of a checkpoint counts.
func (h *Handoffs) Acknowledge(ctx context.Context, session string, number int) error {
	recorded, err := h.handoffs().Acknowledge(ctx, session, number)
	if err != nil {
		return errors.New(say(err))
	}
	if !recorded {
		return errors.New("nothing changed: that checkpoint was already acknowledged, or it is not one handed to this session")
	}
	return nil
}

// checkpointOf is a stored checkpoint as the window shows it.
func checkpointOf(c storage.Checkpoint) Checkpoint {
	return Checkpoint{
		Number: c.Number, Provider: c.Provider, Assembled: c.Assembled, Objective: c.Objective, Branch: c.Branch,
		Decisions: c.Decisions, Tests: c.Tests, Next: c.Next, Files: len(c.Files), CreatedMs: c.Created.UnixMilli(),
	}
}

// Preview prepares handing a session's work to a new session of a provider.
// Nothing moves. When the latest checkpoint does not describe the folder as
// it is now, Relay first puts a checkpoint together from Git and the last
// saved progress, so the receiver starts from the work as it stands.
func (h *Handoffs) Preview(ctx context.Context, r HandoffRequest) (HandoffPreview, error) {
	handoffs := h.handoffs()
	current, err := handoffs.Current(ctx, r.Session)
	if err != nil {
		return HandoffPreview{}, errors.New(say(err))
	}
	if !current {
		if _, err := handoffs.Assemble(ctx, r.Session); err != nil {
			return HandoffPreview{}, errors.New(say(err))
		}
	}
	made, err := handoffs.Preview(ctx, handoff.Request{
		ConfirmedOpen: r.ConfirmedOpen, Session: r.Session, Provider: r.Provider, Mode: r.Mode, Model: r.Model, Effort: r.Effort, Title: r.Title,
	})
	if err != nil {
		return HandoffPreview{}, errors.New(say(err))
	}
	return previewOf(made), nil
}

// PreviewReturn prepares bringing work back to a session that held it
// before, with every checkpoint that session has not seen. Nothing moves.
func (h *Handoffs) PreviewReturn(ctx context.Context, to string) (HandoffPreview, error) {
	handoffs := h.handoffs()
	w, err := h.Backend.Store.Work(ctx, to)
	if err != nil {
		return HandoffPreview{}, err
	}
	target, err := h.Backend.Store.Session(ctx, to)
	if err != nil {
		return HandoffPreview{}, err
	}
	if !target.Ended.IsZero() {
		return HandoffPreview{}, errors.New(say(handoff.ErrEnded))
	}
	if w.Holder == to {
		return HandoffPreview{}, errors.New(say(handoff.ErrHolds))
	}
	// The session that holds the work now is the one whose progress goes back.
	if current, err := handoffs.Current(ctx, w.Holder); err != nil {
		return HandoffPreview{}, errors.New(say(err))
	} else if !current {
		if _, err := handoffs.Assemble(ctx, w.Holder); err != nil {
			return HandoffPreview{}, errors.New(say(err))
		}
	}
	made, err := handoffs.Return(ctx, to)
	if err != nil {
		return HandoffPreview{}, errors.New(say(err))
	}
	return previewOf(made), nil
}

func previewOf(made storage.Handoff) HandoffPreview {
	return HandoffPreview{
		ID: made.ID, Return: made.Return, Sender: made.Sender, Provider: made.Provider, Title: made.Title,
		Text: made.Text, Branch: made.Branch, Checkpoint: made.Checkpoint,
	}
}

// Approve carries out a previewed handoff: the receiving session becomes the
// only one that may change the work, and is given the approved text as its
// first message. If anything changed since the preview, nothing moves and a
// fresh preview is needed. The receiver's session is returned.
func (h *Handoffs) Approve(ctx context.Context, id string) (Session, error) {
	done, err := h.handoffs().Approve(ctx, id)
	if err != nil {
		return Session{}, errors.New(say(err))
	}
	sessions := &Sessions{Backend: h.Backend}
	_ = h.Backend.Store.TouchSession(ctx, done.Receiver, time.Now())
	if _, err := sessions.tell(ctx, done.Sender); err != nil {
		return Session{}, err
	}
	receiver, err := sessions.tell(ctx, done.Receiver)
	if err != nil {
		return Session{}, err
	}
	// What the sender delegated is the receiver's now, and the window lists
	// each worker under the session it reports to.
	delegated, err := (&Tasks{Backend: h.Backend}).Delegated(ctx, done.Receiver)
	if err != nil {
		return Session{}, err
	}
	for _, one := range delegated {
		if _, err := sessions.tell(ctx, one.Worker); err != nil {
			return Session{}, err
		}
	}
	// A session that was parked with its program still running is at rest
	// now. Its message need not wait for the next time it reports.
	var deliverErr error
	if receiver.Live && (receiver.Status == "idle" || receiver.Status == "done") {
		deliverErr = sessions.deliver(ctx, receiver.ID, receiver.Terminal, receiver.Status)
	}
	TellInbox(h.Backend)
	if deliverErr != nil {
		return Session{}, deliverErr
	}
	return receiver, nil
}

// say puts a refusal in words fit for the dialog that asked.
func say(err error) string {
	switch {
	case errors.Is(err, handoff.ErrStale):
		return "The work changed since this preview, so what you read is no longer what would be sent. Preview it again."
	case errors.Is(err, handoff.ErrNotReleased):
		return "The session that holds the work is still busy, or cannot be shown to have stopped. Wait until it is idle or end its program, then approve again. Nothing was moved."
	case errors.Is(err, handoff.ErrHolds):
		return "This session holds the work already."
	case errors.Is(err, handoff.ErrEnded):
		return "This session was ended, so the work cannot go back to it. Hand it to a new session instead."
	case errors.Is(err, storage.ErrNotHolder):
		return "This session no longer holds the work, so it cannot hand it on or save a checkpoint of it."
	case errors.Is(err, storage.ErrApproved):
		return "This handoff was already carried out."
	case errors.Is(err, handoff.ErrNoNext):
		return "Say what should happen next before saving the checkpoint."
	case errors.Is(err, storage.ErrNotPending):
		return "That checkpoint is not waiting for this session to acknowledge it."
	case errors.Is(err, storage.ErrUnacknowledged):
		return "This session was handed the work and must acknowledge the checkpoint that came with it before it saves one."
	}
	return err.Error()
}
