package autopilot

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/AMohamed0/relay/internal/events"
	"github.com/AMohamed0/relay/internal/repo"
	"github.com/AMohamed0/relay/internal/session"
	"github.com/AMohamed0/relay/internal/storage"
	"github.com/AMohamed0/relay/internal/task"
)

// checkNames are the checks before a push, as sessions and the log call them.
var checkNames = map[Role]string{Review: "review", Security: "security audit"}

// ErrWorkerPush means a delegated session asked about pushing. The session
// that gave it the work pushes, once it has the result.
var ErrWorkerPush = errors.New("autopilot: leave pushing to the session that delegated this task")

// BeforePush is what a main session asks when its work is ready to leave the
// Mac. It has a change that is large or touches something sensitive checked
// by another model, and says whether to push now or to wait. This is the only
// place Autopilot starts a review or a security audit by itself.
func (e *Engine) BeforePush(ctx context.Context, id string) (string, error) {
	if _, err := e.Store.WorkerAttempt(ctx, id); err == nil {
		return "", ErrWorkerPush
	} else if !errors.Is(err, storage.ErrNotFound) {
		return "", err
	}
	s, err := e.Store.Session(ctx, id)
	if err != nil {
		return "", err
	}
	ws, err := e.Store.Workspace(ctx, s.Workspace)
	if err != nil {
		return "", err
	}
	if !ws.Autopilot || (!ws.AutoReview && !ws.AutoSecurity) {
		return "Checks before a push are off in this workspace. Go ahead.", nil
	}
	dir, since := ws.Path, ""
	tree, err := e.Store.SessionWorktree(ctx, s.ID)
	switch {
	case err == nil && !tree.Removed.IsZero():
		return "", errors.New("autopilot: this session's folder was removed")
	case err == nil:
		dir, since = tree.Path, tree.Base
	case !errors.Is(err, storage.ErrNotFound):
		return "", err
	}
	assess, fp, err := e.inspectDir(ctx, dir, since)
	if err != nil {
		return "", err
	}
	if !assess.Repository {
		return "", fmt.Errorf("autopilot: Git could not say what changed in %s. Ask again", dir)
	}
	if ws.AutoSecurity && !assess.NeedsSecurity && assess.Unread != nil {
		return "", fmt.Errorf("autopilot: the change could not be read. Ask again: %w", assess.Unread)
	}

	// undone are the checks this change should have had and did not get.
	var waits, undone, notes []string
	for _, check := range []struct {
		role      Role
		on, needs bool
		grown     int
	}{
		{Review, ws.AutoReview, assess.NeedsReview, reviewMinLines},
		{Security, ws.AutoSecurity, assess.NeedsSecurity, securityMinLines},
	} {
		if !check.on {
			continue
		}
		name := checkNames[check.role]
		state, err := e.gate(ctx, s.ID, check.role)
		if err != nil {
			return "", err
		}
		switch {
		case state.Task != "":
			waits = append(waits, "A "+name+" is already running.")
			continue
		case !check.needs:
			continue
		case state.Failed && state.Fingerprint == fp:
			undone = append(undone, notDone(name))
			continue
		case e.covered(ctx, dir, state, assess, fp, check.grown):
			notes = append(notes, "The "+name+" of this change was done already.")
			continue
		}
		model, err := e.startCheck(ctx, s, dir, fp, check.role, assess)
		var blocked *ErrBlocked
		switch {
		case errors.As(err, &blocked):
			undone = append(undone, "This change should have a "+name+", but every model that could do it is out of allowance. Tell the person, and push only if they say so.")
		case err != nil:
			return "", err
		case model != "":
			waits = append(waits, model+" started a "+name+".")
		}
	}
	switch {
	case len(waits) > 0:
		return strings.Join(slices.Concat(waits, undone, notes), " ") + " Do not push yet: end your turn now, and Relay will send you the outcome.", nil
	case len(undone) > 0:
		return strings.Join(append(undone, notes...), " "), nil
	case len(notes) > 0:
		return strings.Join(notes, " ") + " Nothing else is needed before the push.", nil
	}
	return "This change is small and touches nothing sensitive, so it needs no check. Go ahead.", nil
}

// notDone is what a session is told of a check that failed or that asked
// something. Only the person can decide to push without it.
func notDone(name string) string {
	return "The " + name + " before your push could not be done. Tell the person, and push only if they say so."
}

// gate reads the state of one kind of check. One whose session was closed
// before it reported is forgotten, so that no push waits for it.
func (e *Engine) gate(ctx context.Context, id string, role Role) (storage.GateState, error) {
	state, err := e.Store.Gate(ctx, id, string(role))
	if err != nil || state.Task == "" || state.Task == storage.StartingReview {
		return state, err
	}
	check, err := e.Store.Task(ctx, state.Task)
	if err != nil {
		return state, err
	}
	attempt, err := e.Store.Attempt(ctx, check.Attempt)
	if err != nil {
		return state, err
	}
	checker, err := e.Store.Session(ctx, attempt.Session)
	if err != nil {
		return state, err
	}
	gone := attempt.State == storage.AttemptNotStarted || (check.State != storage.TaskCompleted && check.State != storage.TaskFailed && !checker.Ended.IsZero())
	if !gone {
		return state, nil
	}
	return storage.GateState{Session: id, Kind: string(role)}, e.Store.DropGate(ctx, id, string(role))
}

// covered reports whether the last check of a kind still stands for a change:
// it was done, on the same work, with no more than fixes and small additions since.
func (e *Engine) covered(ctx context.Context, dir string, last storage.GateState, assess DiffAssessment, fp string, grown int) bool {
	switch {
	case last.Fingerprint == "" || last.Failed:
		return false
	case last.Fingerprint == fp:
		return true
	case last.Head != "" && !(repo.Reader{Git: e.gitPath()}).Ancestor(ctx, dir, last.Head, assess.Revision):
		// Another branch, or a history written anew.
		return false
	case last.Since != assess.Since && assess.Size < last.Lines:
		// The checked work was merged, and this is what came after it.
		return false
	}
	return assess.Size < last.Lines+grown
}

// startCheck has another model check a session's change, and names the model.
// The name is empty when the check was switched off or started elsewhere meanwhile.
func (e *Engine) startCheck(ctx context.Context, s storage.Session, dir, fp string, role Role, assess DiffAssessment) (string, error) {
	kind := string(role)
	claimed, err := e.Store.ClaimGate(ctx, storage.GateState{Session: s.ID, Kind: kind, Fingerprint: fp, Lines: assess.Size, Since: assess.Since, Head: assess.Revision}, e.now())
	if err != nil || !claimed {
		return "", err
	}
	changes := "current uncommitted changes in " + dir
	if assess.Since != "" {
		changes = fmt.Sprintf("changes in %s since commit %s, committed or not", dir, assess.Since)
	}
	var text strings.Builder
	title := "Review: "
	if role == Security {
		title = "Security: "
		fmt.Fprintf(&text, "Run a read-only security audit of the %s, and change no file yourself.\n\n", changes)
		fmt.Fprintf(&text, "Triggered by: %s\n", strings.Join(assess.SecurityReasons, "; "))
	} else {
		fmt.Fprintf(&text, "Review the %s, for correctness, regressions, and edge cases, and change no file yourself.\n\n", changes)
	}
	fmt.Fprintf(&text, "Changed files (%d files, %d changed lines): %s\n", assess.CodeFiles, assess.CodeLines, quoted(assess.ChangedPaths))
	made, model, err := e.Router.delegate(ctx, order{
		parent: s.ID, role: role, text: text.String(), title: title + s.Title,
		author: modelOf(s).Name, gateSession: s.ID, gateKind: kind,
	})
	if err != nil && made.ID == "" {
		return "", errors.Join(err, e.Store.DropGate(ctx, s.ID, kind))
	}
	return model.Name, errors.Join(err, e.Store.SetGateTask(ctx, s.ID, kind, made.ID, e.now()))
}

// readGates tells each session what the checks of its work found.
func (e *Engine) readGates(ctx context.Context) error {
	if err := e.endSilentChecks(ctx); err != nil {
		return err
	}
	reported, err := e.Store.ReportedGates(ctx)
	if err != nil || len(reported) == 0 {
		return err
	}
	var problems []error
	for _, routed := range reported {
		check, err := e.Store.Task(ctx, routed.Task)
		if err != nil {
			problems = append(problems, err)
			continue
		}
		if routed.GateKind == storage.GateGoal {
			problems = append(problems, e.readGoal(ctx, routed, check))
			continue
		}
		if on, err := e.on(ctx, check.Workspace); err != nil {
			problems = append(problems, err)
			continue
		} else if !on {
			continue
		}
		if err := e.readGate(ctx, routed, check); err != nil {
			problems = append(problems, err)
		}
	}
	return errors.Join(problems...)
}

// silence is how long a checker may sit at rest without having reported.
const silence = time.Minute

// endSilentChecks fails each check whose model is out of its turn and never
// reported, however that turn came to its end, so that the session does not
// wait for good.
func (e *Engine) endSilentChecks(ctx context.Context) error {
	open, err := e.Store.OpenGates(ctx)
	if err != nil || len(open) == 0 {
		return err
	}
	running, err := e.running(ctx)
	if err != nil {
		return err
	}
	var problems []error
	for _, routed := range open {
		check, err := e.Store.Task(ctx, routed.Task)
		if err != nil {
			problems = append(problems, err)
			continue
		}
		attempt, err := e.Store.Attempt(ctx, check.Attempt)
		if err != nil {
			problems = append(problems, err)
			continue
		}
		program, live := running[attempt.Session]
		// A provider that is signed out rests in an error.
		resting := atRest(program) || (program.Status != nil && program.Status.State == "error")
		if !live || !resting || e.now().Sub(time.UnixMilli(program.StatusMS)) < silence {
			continue
		}
		last, err := e.Store.RecentSessionEvents(ctx, attempt.Session, 1)
		if err != nil {
			problems = append(problems, err)
			continue
		}
		if len(last) == 0 || !slices.Contains([]events.Kind{events.TurnEnded, events.TurnFailed, events.Interrupted}, last[0].Kind) {
			continue
		}
		_, _, err = e.Router.Tasks.Fail(ctx, task.Worker{Session: attempt.Session, Task: check.ID, Attempt: attempt.ID}, "It ended its turn without reporting.")
		problems = append(problems, err)
	}
	return errors.Join(problems...)
}

// failCheck ends a check whose program stopped and that nothing will finish
// by itself. Any other task is left as it is, for the person.
func (e *Engine) failCheck(ctx context.Context, attempt storage.Attempt) error {
	routed, err := e.Store.Routed(ctx, attempt.Task)
	if errors.Is(err, storage.ErrNotFound) || (err == nil && routed.GateSession == "") {
		return nil
	}
	if err != nil {
		return err
	}
	_, _, err = e.Router.Tasks.Fail(ctx, task.Worker{Session: attempt.Session, Task: attempt.Task, Attempt: attempt.ID}, "Its program stopped before it reported.")
	return err
}

func (e *Engine) readGate(ctx context.Context, routed storage.RoutedWork, check storage.Task) error {
	name := checkNames[Role(routed.GateKind)]
	asked, err := e.Store.Session(ctx, routed.GateSession)
	if err != nil {
		return err
	}
	running, err := e.running(ctx)
	if err != nil {
		return err
	}
	program, live := running[asked.ID]
	live = live && asked.Ended.IsZero()
	if live && asked.Prompt != "" {
		// Another message waits for this session already. The next pass tells it.
		return nil
	}
	// Nobody answers a checker's question, so one counts as not done.
	failed := check.State != storage.TaskCompleted
	var verdict storage.InboxItem
	if !failed {
		if verdict, err = e.Store.Verdict(ctx, check.ID); err != nil {
			return err
		}
	}
	if mine, err := e.Store.SettleWork(ctx, check.ID); err != nil || !mine {
		return err
	}
	if err := e.Store.FinishGate(ctx, asked.ID, routed.GateKind, failed, e.now()); err != nil {
		return err
	}

	var told, logged, kind string
	if failed {
		kind = "stop"
		told = notDone(name)
		logged = fmt.Sprintf("The %s of %q could not be done and was left in the Inbox", name, asked.Title)
	} else {
		kind = routed.GateKind
		if verdict.Kind == storage.Findings {
			told = fmt.Sprintf("The %s before your push, by %s, found something. Treat it as an outside reviewer's feedback: fix what holds up. The fixes need no new check.\n\n%s", name, routed.Model, verdict.Text)
			logged = fmt.Sprintf("%s found something in the %s of %q", routed.Model, name, asked.Title)
		} else {
			told = fmt.Sprintf("The %s before your push, by %s, found nothing to fix.", name, routed.Model)
			logged = fmt.Sprintf("%s found nothing in the %s of %q", routed.Model, name, asked.Title)
		}
	}
	if !live {
		// The report stays unread in the Inbox for the person.
		return e.log(ctx, check.Workspace, kind, logged+". Left in the Inbox, because the session is not running")
	}
	next := "No other check is running. Once you have dealt with everything the checks sent you, go on with the push you were asked for."
	for role, other := range checkNames {
		if string(role) == routed.GateKind {
			continue
		}
		if state, err := e.gate(ctx, asked.ID, role); err != nil {
			return err
		} else if state.Task != "" {
			next = "The " + other + " is still running. Do not push until Relay sends you its outcome."
		}
	}
	if err := e.Store.RestorePrompt(ctx, asked.ID, "[Relay check before push]\n"+told+"\n\n"+next); err != nil {
		return err
	}
	if atRest(program) {
		if err := session.Deliver(ctx, e.Store, e.Socket, asked.ID, program.Address, program.Status.State); err != nil {
			return err
		}
	}
	if check.State == storage.TaskCompleted {
		err = e.Store.ReadReports(ctx, check.ID, e.now())
	}
	return errors.Join(err, e.log(ctx, check.Workspace, kind, logged))
}
