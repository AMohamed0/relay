package session

import (
	"context"
	"errors"

	"github.com/AMohamed0/relay/internal/storage"
	"github.com/AMohamed0/relay/internal/terminal"
)

// Deliver types a session's waiting message into its program, which the
// core reported to be at rest in the given state: idle or done. The message
// is taken before it is typed, so it can never be typed twice, and put back
// if it could not be typed. With nothing waiting, nothing happens.
//
// Into an idle program the core types only while it is still idle. The core
// has no such condition for a program that is done with a turn, so it is
// asked what the program reports now, and the message is typed if that is
// still done. Either way nothing is typed while the program waits on a
// prompt of its own: a message never answers a provider's question.
func Deliver(ctx context.Context, store *storage.Store, socket, id, address, state string) error {
	prompt, err := store.TakePrompt(ctx, id)
	if err != nil || prompt == "" {
		return err
	}
	client, err := terminal.Dial(ctx, socket)
	if err != nil {
		return errors.Join(err, store.RestorePrompt(ctx, id, prompt))
	}
	defer client.Close()
	if state == "done" {
		now, asked := client.Get(ctx, address)
		switch {
		case asked != nil:
			err = asked
		case !now.Live() || now.Status == nil || now.Status.State != "done":
			// It began another turn first. The next time it rests, this runs again.
			return store.RestorePrompt(ctx, id, prompt)
		default:
			err = client.Send(ctx, address, prompt)
		}
	} else {
		err = client.SendIf(ctx, address, prompt, state)
	}
	if err != nil {
		restored := store.RestorePrompt(ctx, id, prompt)
		var refused *terminal.Error
		if errors.As(err, &refused) {
			// The provider left that state first. The next time it rests, this runs again.
			return restored
		}
		return errors.Join(err, restored)
	}
	return nil
}
