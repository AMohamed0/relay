package session

import (
	"context"
	"errors"

	"github.com/AMohamed0/relay/internal/terminal"
)

// ErrBusy means a session cannot be given a message now: it is in a turn,
// waits on a question of its own, or already has a message waiting. Try again
// once it is at rest.
var ErrBusy = errors.New("session: busy")

// Tell gives a session a message from Relay. A session whose program runs is
// typed to only while it is at rest; one with no program running is resumed
// with the message as its next turn. program is what the core reports for the
// session, and live says whether it reported one.
func (l *Launcher) Tell(ctx context.Context, id, message string, program terminal.Terminal, live bool) error {
	if live && program.Live() && (program.Status == nil || (program.Status.State != "idle" && program.Status.State != "done")) {
		return ErrBusy
	}
	left, err := l.Store.LeavePrompt(ctx, id, message)
	if err != nil {
		return err
	}
	if !left {
		return ErrBusy
	}
	if live && program.Live() {
		return Deliver(ctx, l.Store, l.Socket, id, program.Address, program.Status.State)
	}
	if err := l.Resume(ctx, id); err != nil {
		// Nothing was waiting before, so nothing is left waiting now.
		return errors.Join(err, l.Store.RestorePrompt(ctx, id, ""))
	}
	return nil
}

// Program returns what the core reports for a session's program, if anything.
func Program(ctx context.Context, socket, id string) (terminal.Terminal, bool, error) {
	client, err := terminal.Dial(ctx, socket)
	if err != nil {
		return terminal.Terminal{}, false, err
	}
	defer client.Close()
	live, err := client.List(ctx, map[string]string{terminal.LabelSession: id})
	if err != nil {
		return terminal.Terminal{}, false, err
	}
	for _, t := range live {
		if t.Labels[terminal.LabelSession] == id {
			return t, true, nil
		}
	}
	return terminal.Terminal{}, false, nil
}
