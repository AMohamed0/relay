package autopilot

import (
	"context"
	"errors"
	"fmt"

	"github.com/AMohamed0/relay/internal/handoff"
	"github.com/AMohamed0/relay/internal/session"
	"github.com/AMohamed0/relay/internal/storage"
	"github.com/AMohamed0/relay/internal/terminal"
	"github.com/AMohamed0/relay/internal/usage"
)

// back is how much of the limit in charge a provider must have left before
// work returns to it: more than the 10% at which a warning is given, so that
// work does not come back only to be handed on again.
const back = 10.0

// bringBack returns each piece of work Autopilot handed on to the session
// that ran out, once the limit that ran out is seen to have refilled.
//
// The clock never brings work back. It takes a verified reading of that very
// limit, taken after its reset and no more than ten minutes ago, with more
// than 10% left, and no other limit of the provider in the way. The work
// moves the way it does when the person asks for a return: from Git as it is
// now, and only once the session that holds it reports itself at rest.
func (e *Engine) bringBack(ctx context.Context) error {
	waiting, err := e.Store.Returns(ctx)
	if err != nil || len(waiting) == 0 {
		return err
	}
	readings, err := e.Store.Usage(ctx)
	if err != nil {
		return err
	}
	standings := usage.Standings(readings, e.now())
	running, err := e.running(ctx)
	if err != nil {
		return err
	}
	var failed []error
	for _, watch := range waiting {
		if err := e.bringBackOne(ctx, watch, readings, standings, running); err != nil {
			failed = append(failed, err)
		}
	}
	return errors.Join(failed...)
}

func (e *Engine) bringBackOne(ctx context.Context, watch storage.Return, readings []usage.Reading, standings []usage.Standing, running map[string]terminal.Terminal) error {
	parked, err := e.Store.Session(ctx, watch.Parked)
	if err != nil {
		return err
	}
	if on, err := e.on(ctx, parked.Workspace); err != nil || !on {
		return err
	}
	work, err := e.Store.Work(ctx, parked.ID)
	if err != nil {
		return err
	}
	// The watch is over once the work has moved on, is finished or has lost
	// the session it would go back to.
	over := !parked.Ended.IsZero() || work.ID != watch.Work || work.Holder != watch.Holder
	if !over && work.Task != "" {
		task, err := e.Store.Task(ctx, work.Task)
		if err != nil {
			return err
		}
		over = task.State == storage.TaskCompleted || task.State == storage.TaskFailed
	}
	if over {
		_, err := e.Store.EndReturn(ctx, watch.Handoff, storage.Overtaken)
		return err
	}

	var reading *usage.Reading
	for _, r := range readings {
		if r.Provider == watch.Provider && r.Account == watch.Account && r.Group == watch.Group && r.Key == watch.Key {
			reading = &r
		}
	}
	holds := usage.Assignment{Task: watch.Work, Attempt: watch.Holder}
	refilled := usage.ShouldPromptReturn(usage.Watch{
		Assignment: holds, Provider: watch.Provider, Account: watch.Account, Group: watch.Group, Key: watch.Key,
		Reset: watch.Reset, Status: usage.Waiting,
	}, holds, reading, e.now())
	if !refilled {
		return nil
	}
	// The limit that ran out is back. Another one of the provider's may not be.
	if allowance := AllowanceOf(modelOf(parked), standings); !allowance.Known || allowance.Blocked || allowance.Left <= back {
		return nil
	}
	// What is left is read for the account the provider reported last. If
	// that is no longer the account whose limit ran out, the two readings
	// are of different allowances, and the return is the person's to make.
	for _, standing := range standings {
		if standing.Provider == watch.Provider && standing.Account != watch.Account {
			return nil
		}
	}
	// The work moves only from a session that is running and at rest.
	holder, live := running[watch.Holder]
	if !live || !atRest(holder) {
		return nil
	}
	count, err := e.Store.Handoffs(ctx, work.ID)
	if err != nil {
		return err
	}
	if count >= MaxHandoffs {
		if mine, err := e.Store.EndReturn(ctx, watch.Handoff, storage.Stopped); err != nil || !mine {
			return err
		}
		now, err := e.Store.Session(ctx, watch.Holder)
		if err != nil {
			return err
		}
		return e.stop(ctx, parked.Workspace, fmt.Sprintf("%q has been handed on %d times. Relay stopped and left it with %s", now.Title, count, now.Provider))
	}

	// The session that takes the work back starts from the work as it stands now.
	if current, err := e.Handoffs.Current(ctx, watch.Holder); err != nil {
		return err
	} else if !current {
		if _, err := e.Handoffs.Assemble(ctx, watch.Holder); err != nil {
			return err
		}
	}
	preview, err := e.Handoffs.Return(ctx, parked.ID)
	if err != nil {
		return err
	}
	if _, err := e.Handoffs.Approve(ctx, preview.ID); err != nil {
		if errors.Is(err, handoff.ErrNotReleased) || errors.Is(err, handoff.ErrStale) {
			// The holder began a turn in between. A later pass finds it at rest.
			return nil
		}
		return err
	}
	if _, err := e.Store.EndReturn(ctx, watch.Handoff, storage.Returned); err != nil {
		return err
	}
	text := fmt.Sprintf("%q came back to %s after its %s reset", parked.Title, modelOf(parked).Name, limitName(*reading))
	logged := e.log(ctx, parked.Workspace, "return", text)
	// A session that was parked with its program running is at rest. What it
	// is told need not wait for the next time it reports.
	if program, live := running[parked.ID]; live && atRest(program) {
		return errors.Join(logged, session.Deliver(ctx, e.Store, e.Socket, parked.ID, program.Address, program.Status.State))
	}
	return logged
}

// limitName names a limit in a sentence, in the window's words.
func limitName(r usage.Reading) string {
	switch r.Key {
	case usage.FiveHour:
		return "5-hour window"
	case usage.Week:
		return "weekly limit"
	}
	return r.Label + " limit"
}
