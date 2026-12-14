package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/AMohamed0/relay/internal/handoff"
	"github.com/AMohamed0/relay/internal/session"
	"github.com/AMohamed0/relay/internal/storage"
)

// checkpoint saves a checkpoint of the work the session it is called in
// holds, lists or shows that work's checkpoints, or acknowledges the one
// that came with the work when it was handed over. RELAY_SESSION names the
// session, as Relay set it when it started the session. Which work that is,
// and whether the session still holds it, is for the store to say: a session
// cannot save or acknowledge as another.
func checkpoint(ctx context.Context, verb string, args []string, stdin io.Reader, stdout io.Writer) error {
	// The command line is settled before the store is opened, so a mistyped
	// one leaves no database behind.
	var milestone handoff.Milestone
	number := 0
	switch verb {
	case "save":
		flags := flag.NewFlagSet("save", flag.ContinueOnError)
		flags.SetOutput(io.Discard)
		fields := map[string]*string{
			"objective": &milestone.Objective, "decisions": &milestone.Decisions, "tests": &milestone.Tests, "next": &milestone.Next,
		}
		for name, field := range fields {
			flags.StringVar(field, name, "", "")
		}
		if err := flags.Parse(args); err != nil || flags.NArg() > 0 {
			return errUsage
		}
		var piped *string
		for _, field := range fields {
			if *field != "-" {
				continue
			}
			if piped != nil {
				return errUsage
			}
			piped = field
		}
		if piped != nil {
			text, err := words(nil, stdin)
			if err != nil {
				return err
			}
			*piped = text
		}
	case "list":
		if len(args) != 0 {
			return errUsage
		}
	case "show", "ack":
		if len(args) > 1 || (verb == "ack" && len(args) == 0) {
			return errUsage
		}
		if len(args) == 1 {
			var err error
			if number, err = strconv.Atoi(args[0]); err != nil || number < 1 {
				return errUsage
			}
		}
	default:
		return errUsage
	}
	id := os.Getenv("RELAY_SESSION")
	if id == "" {
		return errors.New("checkpoints belong to a session Relay started: RELAY_SESSION is not set here")
	}
	store, err := open(ctx)
	if err != nil {
		return err
	}
	defer store.Close()
	// The session this runs in was given the person's PATH, where Git is.
	path := os.Getenv("PATH")
	handoffs := &handoff.Handoffs{Store: store, Launcher: &session.Launcher{
		Store: store, Executable: func(name string) (string, error) { return session.Find(path, name) },
	}}

	switch verb {
	case "save":
		saved, err := handoffs.Save(ctx, id, milestone)
		switch {
		case errors.Is(err, storage.ErrNotHolder):
			return fmt.Errorf("%w: this checkpoint was not recorded, and this session should stop working on it", err)
		case errors.Is(err, storage.ErrUnacknowledged):
			return fmt.Errorf("%w: acknowledge it first with relay checkpoint ack", err)
		case err != nil:
			return err
		}
		fmt.Fprintf(stdout, "Saved checkpoint %d.\n", saved.Number)
	case "ack":
		recorded, err := handoffs.Acknowledge(ctx, id, number)
		switch {
		case errors.Is(err, storage.ErrNotHolder):
			return fmt.Errorf("%w: nothing was recorded, and this session should stop working on it", err)
		case err != nil:
			return err
		case !recorded:
			fmt.Fprintf(stdout, "Checkpoint %d was already acknowledged. Nothing changed.\n", number)
		default:
			fmt.Fprintf(stdout, "Acknowledged checkpoint %d.\n", number)
		}
	case "list":
		return listCheckpoints(ctx, handoffs, id, stdout)
	case "show":
		all, err := handoffs.Checkpoints(ctx, id)
		if err != nil {
			return err
		}
		if number == 0 {
			number = len(all)
		}
		// Checkpoints are numbered from one without gaps.
		if number < 1 || number > len(all) {
			return fmt.Errorf("this work has no checkpoint %d: it has %d", number, len(all))
		}
		fmt.Fprintln(stdout, handoff.Describe(all[number-1]))
	}
	return nil
}

// listCheckpoints prints one line for each checkpoint of a session's work,
// and how the session stands to the work when that needs saying.
func listCheckpoints(ctx context.Context, handoffs *handoff.Handoffs, id string, stdout io.Writer) error {
	all, err := handoffs.Checkpoints(ctx, id)
	if err != nil {
		return err
	}
	w, err := handoffs.Store.Work(ctx, id)
	if err != nil {
		return err
	}
	if len(all) == 0 {
		fmt.Fprintln(stdout, "No checkpoint was saved yet.")
	}
	for _, c := range all {
		by := "saved by " + c.Provider
		if c.Assembled {
			by = "assembled by Relay for " + c.Provider
		}
		next, _, _ := strings.Cut(c.Next, "\n")
		fmt.Fprintf(stdout, "#%d %s on %s. Next: %s\n", c.Number, by, c.Created.UTC().Format("2006-01-02 15:04 UTC"), next)
	}
	switch {
	case w.Holder != id:
		fmt.Fprintln(stdout, "Another session holds this work now.")
	case w.Pending != 0:
		fmt.Fprintf(stdout, "Checkpoint %d awaits this session's acknowledgement: relay checkpoint ack %d\n", w.Pending, w.Pending)
	}
	return nil
}
