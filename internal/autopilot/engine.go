package autopilot

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/AMohamed0/relay/internal/handoff"
	"github.com/AMohamed0/relay/internal/models"
	"github.com/AMohamed0/relay/internal/storage"
	"github.com/AMohamed0/relay/internal/terminal"
	"github.com/AMohamed0/relay/internal/usage"
)

// Engine does what Autopilot may do without asking, in the workspaces where
// it is on. Settle is run when limits are read and when a delegation
// reports. Every pass looks at what is stored and acts only on what still
// needs it, so running it twice does nothing twice.
type Engine struct {
	Store    *storage.Store
	Router   *Router
	Handoffs *handoff.Handoffs
	// Socket is the core's socket, asked which sessions have a program running.
	Socket string
	// Now is the clock. Nil means time.Now.
	Now func() time.Time
	// RecoveryDelays overrides the increasing backoff schedule between automatic
	// recovery attempts (defaults to 15s, 60s, 3m).
	RecoveryDelays []time.Duration
	// CheckPull verifies a linked PR immediately before automatic work.
	CheckPull func(context.Context, storage.Incident) bool
}

// writes is the mode a session that takes over work with edits allowed is
// started in, for each provider: it may edit files in the workspace and still
// asks before anything else.
var writes = map[string]string{"claude": "acceptEdits", "codex": "workspace-write", "antigravity": "accept-edits"}

// reads are each provider's mode for work that changes no file.
var reads = map[string]string{"claude": "plan", "codex": "read-only", "antigravity": "plan"}

// careful are each provider's modes in which no file is changed without the
// person's yes. The first is the one a receiver starts in.
var careful = map[string][]string{"claude": {"manual", "dontAsk"}, "codex": {"read-only"}, "antigravity": {"default"}}

// receiverMode is the mode a handoff's receiver starts in. A session that
// could only read hands on to one that can only read, and one that asked
// before each edit to one that asks: taking over the work never gives a
// provider more than the session before it had.
func receiverMode(sender storage.Session, provider string) string {
	switch {
	case sender.Mode == reads[sender.Provider]:
		return reads[provider]
	case slices.Contains(careful[sender.Provider], sender.Mode):
		return careful[provider][0]
	}
	return writes[provider]
}

func (e *Engine) now() time.Time {
	if e.Now != nil {
		return e.Now()
	}
	return time.Now()
}

// Settle hands work on from providers that are down to their last 5%,
// brings it back once their limit has verifiably refilled, tells sessions
// what the checks before their push found, and moves failed work to the next
// list. It also has another model check each finished goal the person asked
// that for, whether or not Autopilot is on. What it could not do, it returns, after trying
// everything else.
func (e *Engine) Settle(ctx context.Context) error {
	return errors.Join(
		e.handOff(ctx),
		e.bringBack(ctx),
		e.endLostGoalChecks(ctx),
		e.readGates(ctx),
		e.checkGoals(ctx),
		e.deliverToParent(ctx),
		e.moveUp(ctx),
		e.recoverIncidents(ctx),
		e.handlePRIncidents(ctx),
	)
}

// on reports whether Autopilot is on for a workspace.
func (e *Engine) on(ctx context.Context, workspace string) (bool, error) {
	found, err := e.Store.Workspace(ctx, workspace)
	return found.Autopilot, err
}

// log writes down a step Relay took without asking.
func (e *Engine) log(ctx context.Context, workspace, kind, text string) error {
	return e.Store.LogStep(ctx, storage.Step{Workspace: workspace, Kind: kind, Text: text, At: e.now()})
}

// firstLine names a task by the line it opens with.
func firstLine(text string) string {
	name, _, _ := strings.Cut(strings.TrimSpace(text), "\n")
	return name
}

// atRest reports whether a program says of itself that it is idle or done.
// One that works, that waits on a prompt of its own or that has said nothing
// is not at rest.
func atRest(t terminal.Terminal) bool {
	return t.Status != nil && (t.Status.State == "idle" || t.Status.State == "done")
}

// ModelName returns the routing name for a session's model (e.g. "Fable",
// "Astra", "Neon"), used to skip the author when routing reviews and security
// audits.
func ModelName(session storage.Session) string {
	return modelOf(session).Name
}

// ModelOf is the routing's model for a session, or a model named after its
// provider when the lists do not name the session's model.
func ModelOf(session storage.Session) Model {
	return modelOf(session)
}

// modelOf finds the routing's model for a session, so that limits kept for a
// group of models can be told apart. A session on a model the lists do not
// name counts against its provider's limits for every model.
func modelOf(session storage.Session) Model {
	family := models.Family(session.Model)
	for _, model := range routed {
		// Antigravity's models are listed by level, and a session may name
		// the model alone: "neon" is the routing's "neon-high".
		if model.Provider == session.Provider && (model.ID == session.Model || model.Family == family || strings.HasPrefix(model.Family, family+"-")) {
			return model
		}
	}
	model := Model{Name: session.Provider, Provider: session.Provider, ID: session.Model}
	model.Group = usage.ModelGroup(session.Provider, session.Model)
	return model
}

// handOff moves each piece of work whose provider has no room left to the
// first model with room, from a checkpoint of the work as it stands.
func (e *Engine) handOff(ctx context.Context) error {
	sessions, err := e.Store.Sessions(ctx)
	if err != nil {
		return err
	}
	readings, err := e.Store.Usage(ctx)
	if err != nil {
		return err
	}
	standings := usage.Standings(readings, e.now())
	// Only work that is under way is handed on: a session whose program has
	// gone uses no allowance, and can be resumed when its provider is back.
	running, err := e.running(ctx)
	if err != nil {
		return err
	}
	on := map[string]bool{}
	var failed []error
	for _, session := range sessions {
		if _, live := running[session.ID]; !session.Ended.IsZero() || !live {
			continue
		}
		if _, known := on[session.Workspace]; !known {
			workspace, err := e.Store.Workspace(ctx, session.Workspace)
			if err != nil {
				return err
			}
			on[session.Workspace] = workspace.Autopilot
		}
		last, found, err := e.Store.LatestEvent(ctx, session.ID)
		if err != nil {
			return err
		}
		if found && last.QuotaRejected() {
			if err := e.rejected(ctx, session, standings, last, on[session.Workspace]); err != nil {
				failed = append(failed, err)
			}
			continue
		}
		if !on[session.Workspace] {
			continue
		}
		allowance := AllowanceOf(modelOf(session), standings)
		if !allowance.Known || (!allowance.Blocked && allowance.Left > room) {
			continue
		}
		if err := e.handOffOne(ctx, session, standings); err != nil {
			failed = append(failed, err)
		}
	}
	return errors.Join(failed...)
}

// running returns the live program of each session that has one, as the
// core reports it.
func (e *Engine) running(ctx context.Context) (map[string]terminal.Terminal, error) {
	client, err := terminal.Dial(ctx, e.Socket)
	if err != nil {
		return nil, err
	}
	defer client.Close()
	live, err := client.List(ctx, nil)
	if err != nil {
		return nil, err
	}
	out := map[string]terminal.Terminal{}
	for _, t := range live {
		if id := t.Labels[terminal.LabelSession]; id != "" {
			out[id] = t
		}
	}
	return out, nil
}

// charged returns the limit that decides for a model: of the verified
// limits that cover it, the one with the least left. Nil means none can be
// acted on.
func charged(model Model, standings []usage.Standing) *usage.Reading {
	var out *usage.Reading
	for _, standing := range standings {
		if standing.Provider != model.Provider || (standing.Group != "" && standing.Group != model.Group) || standing.Limit == nil {
			continue
		}
		if out == nil || standing.Limit.Left < out.Left {
			out = standing.Limit
		}
	}
	return out
}

// A live worker may be out of quota even when the last reading still shows room.
func (e *Engine) rejected(ctx context.Context, s storage.Session, standings []usage.Standing, last storage.Stored, on bool) error {
	work, err := e.Store.Work(ctx, s.ID)
	if err != nil {
		return err
	}
	key := fmt.Sprintf("quota:%s:%d", s.ID, last.ID)
	if work.Holder != s.ID {
		if inc, err := e.Store.IncidentByKey(ctx, key); err == nil && inc.Status == storage.IncidentOpen {
			return e.Store.ResolveIncident(ctx, inc.ID, e.now())
		}
		return nil
	}
	recent, err := e.Store.RecentSessionEvents(ctx, s.ID, 32)
	if err != nil {
		return err
	}
	_, uncertain := storage.InspectSideEffects(recent)
	reason := "Autopilot is off. Choose another provider to continue."
	if uncertain {
		reason = "Check whether the last external action completed before handing off."
	} else if on {
		reason = "No eligible worker could take over. Check availability and pending approvals."
	}
	inc, _, err := e.Store.RecordIncident(ctx, storage.Incident{Key: key, Workspace: s.Workspace, Session: s.ID, Kind: storage.IncidentQuotaExhausted, Title: s.Title + " · Quota reached", Detail: reason, Created: e.now(), UncertainSideEffects: uncertain})
	if err != nil || !on || uncertain || inc.Status != storage.IncidentOpen {
		return err
	}
	if err := e.transfer(ctx, s, standings, true); err != nil {
		return err
	}
	work, err = e.Store.Work(ctx, s.ID)
	if err != nil || work.Holder == s.ID {
		return err
	}
	return e.Store.ResolveIncident(ctx, inc.ID, e.now())
}

func (e *Engine) handOffOne(ctx context.Context, session storage.Session, standings []usage.Standing) error {
	return e.transfer(ctx, session, standings, false)
}
func (e *Engine) transfer(ctx context.Context, session storage.Session, standings []usage.Standing, rejected bool) error {
	work, err := e.Store.Work(ctx, session.ID)
	if err != nil {
		return err
	}
	if work.Holder != session.ID {
		// It handed its work on already and is parked.
		return nil
	}
	role := Feature
	if work.Task != "" {
		parent, err := e.Store.Task(ctx, work.Task)
		if err != nil {
			return err
		}
		if parent.State == storage.TaskCompleted || parent.State == storage.TaskFailed {
			return nil
		}
		if stays, err := e.checks(ctx, work.Task); err != nil || stays {
			return err
		}
	}
	count, err := e.Store.Handoffs(ctx, work.ID)
	if err != nil {
		return err
	}
	if count >= MaxHandoffs {
		return e.stop(ctx, session.Workspace, fmt.Sprintf("%q has been handed on %d times. Relay stopped and left it with %s", session.Title, count, session.Provider))
	}
	installed := e.Router.Tasks.Launcher.Installed
	next, err := PickAmong(role, standings, "", func(provider string) bool {
		return (!rejected || provider != session.Provider) && (installed == nil || installed(provider))
	})
	if err != nil {
		var blocked *ErrBlocked
		if errors.As(err, &blocked) {
			return e.stop(ctx, session.Workspace, fmt.Sprintf("Every model that could take over %q is out of allowance. Relay stopped and left it where it is", session.Title))
		}
		return err
	}
	next = versioned(ctx, e.Store, next)
	// The receiver starts from the work as it stands now.
	if current, err := e.Handoffs.Current(ctx, session.ID); err != nil {
		return err
	} else if !current {
		if _, err := e.Handoffs.Assemble(ctx, session.ID); err != nil {
			return err
		}
	}
	preview, err := e.Handoffs.Preview(ctx, handoff.Request{Session: session.ID, Provider: next.Provider, Model: next.ID, Mode: receiverMode(session, next.Provider)})
	if err != nil {
		return err
	}
	if enabled, err := e.on(ctx, session.Workspace); err != nil || !enabled {
		return err
	}
	done, err := e.Handoffs.Approve(ctx, preview.ID)
	if err != nil {
		if errors.Is(err, handoff.ErrNotReleased) || errors.Is(err, handoff.ErrStale) {
			// The session is still in a turn. The next pass, after its next
			// reading or report, finds it at rest.
			return nil
		}
		return err
	}
	text := fmt.Sprintf("%s was down to its last allowance on %q. %s continued from checkpoint %d", modelOf(session).Name, session.Title, next.Name, preview.Checkpoint)
	logged := e.log(ctx, session.Workspace, "handoff", text)
	// The work can come back by itself only once the limit that ran out is
	// seen to have refilled. That needs a limit Relay can name and a time it
	// was due: one for a group of models, or without a reset time, is left
	// to the person.
	limit := charged(modelOf(session), standings)
	if limit == nil || limit.Group != "" || limit.Reset.IsZero() {
		return logged
	}
	return errors.Join(logged, e.Store.WatchReturn(ctx, storage.Return{
		Handoff: done.ID, Work: done.Work, Parked: session.ID, Holder: done.Receiver,
		Provider: limit.Provider, Account: limit.Account, Group: limit.Group, Key: limit.Key, Reset: limit.Reset,
	}))
}

// checks reports whether a task is a review or a security audit. Those are
// short, and must never end up with the model whose change they check, so they
// stay with the session they were given to.
func (e *Engine) checks(ctx context.Context, task string) (bool, error) {
	routed, err := e.Store.Routed(ctx, task)
	if errors.Is(err, storage.ErrNotFound) {
		return false, nil
	}
	return routed.Role == string(Review) || routed.Role == string(Security), err
}

// stop writes down, once, why Relay stopped and asks instead of acting.
func (e *Engine) stop(ctx context.Context, workspace, text string) error {
	midnight := e.now().Add(-24 * time.Hour)
	steps, err := e.Store.Steps(ctx, workspace, midnight)
	if err != nil {
		return err
	}
	for _, step := range steps {
		if step.Kind == "stop" && step.Text == text {
			return nil
		}
	}
	return e.log(ctx, workspace, "stop", text)
}

// moveUp gives each routed task that failed to the next list, as a new
// delegation from the same session: quick work becomes a feature, and a
// feature moves up to the Hard list once. Work that fails there stays failed.
func (e *Engine) moveUp(ctx context.Context) error {
	failed, err := e.Store.FailedWork(ctx)
	if err != nil {
		return err
	}
	var problems []error
	for _, routed := range failed {
		task, err := e.Store.Task(ctx, routed.Task)
		if err != nil {
			return err
		}
		workspace, err := e.Store.Workspace(ctx, task.Workspace)
		if err != nil {
			return err
		}
		if !workspace.Autopilot {
			continue
		}
		mine, err := e.Store.SettleWork(ctx, routed.Task)
		if err != nil {
			return err
		}
		if !mine {
			continue
		}
		name, _, _ := strings.Cut(task.Text, "\n")
		after, err := After(Work{Role: Role(routed.Role), MovedUp: routed.MovedUp})
		if errors.Is(err, ErrStillFails) {
			text := fmt.Sprintf("%q still fails after moving up to the Hard list. Relay stopped and left it in the Inbox", name)
			if err := e.Store.LogStep(ctx, storage.Step{Workspace: workspace.ID, Kind: "stop", Text: text, At: e.now()}); err != nil {
				problems = append(problems, err)
			}
			continue
		}
		if err != nil {
			problems = append(problems, err)
			continue
		}
		attempt, err := e.Store.Attempt(ctx, task.Attempt)
		if err != nil {
			problems = append(problems, err)
			continue
		}
		worker, err := e.Store.Session(ctx, attempt.Session)
		if err != nil {
			problems = append(problems, err)
			continue
		}
		_, model, err := e.Router.delegate(ctx, order{parent: task.Parent, role: after.Role, text: task.Text, criteria: task.Criteria, title: worker.Title, movedUp: after.MovedUp})
		if err != nil {
			problems = append(problems, fmt.Errorf("autopilot: moving %q to the %s list: %w", name, after.Role, err))
			continue
		}
		text := fmt.Sprintf("%s could not finish %q. It moved to the %s list and went to %s", routed.Model, name, after.Role, model.Name)
		if err := e.Store.LogStep(ctx, storage.Step{Workspace: workspace.ID, Kind: "moved", Text: text, At: e.now()}); err != nil {
			problems = append(problems, err)
		}
	}
	return errors.Join(problems...)
}
