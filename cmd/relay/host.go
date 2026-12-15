package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"golang.org/x/term"

	"github.com/AMohamed0/relay/internal/chat"
	"github.com/AMohamed0/relay/internal/events"
	"github.com/AMohamed0/relay/internal/notify"
	"github.com/AMohamed0/relay/internal/providers/claude"
	"github.com/AMohamed0/relay/internal/usage"
)

// host runs one session's provider without its screen. Relay's core starts
// it in the session's terminal, where the provider's own program used to
// run, so to the core it is that program: it reports the provider's status
// the way a provider does, and what the core types into it is passed on as a
// message. The window follows the conversation on a socket of the session's own.
//
// RELAY_SESSION names the session and RELAY_CHATS the folder its socket goes
// in, as Relay set them when it started the session.
func host(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return errUsage
	}
	flags := flag.NewFlagSet("host", flag.ContinueOnError)
	flags.SetOutput(os.Stderr)
	executable := flags.String("executable", "", "the provider's program")
	settings := flags.String("settings", "", "a settings file for the provider")
	mode := flags.String("mode", "", "how much the provider may do without asking")
	model := flags.String("model", "", "the provider's model")
	effort := flags.String("effort", "", "the thinking level")
	resume := flags.String("resume", "", "a conversation to carry on")
	if err := flags.Parse(args[1:]); err != nil || flags.NArg() != 0 {
		return errUsage
	}
	session, chats := os.Getenv("RELAY_SESSION"), os.Getenv("RELAY_CHATS")
	if session == "" || chats == "" {
		return errors.New("host: this is not a session Relay started")
	}
	dir, err := os.Getwd()
	if err != nil {
		return err
	}
	home, _ := os.UserHomeDir()
	var driver chat.Driver
	switch provider := args[0]; provider {
	case claude.Provider:
		driver = &claude.Chat{Dir: dir, Home: home, Launch: claude.Launch{
			Executable: *executable, Settings: *settings, Mode: *mode, Model: *model, Effort: *effort, Resume: *resume,
		}}
	default:
		return fmt.Errorf("host: no provider named %q", provider)
	}

	store, err := open(ctx)
	if err != nil {
		return err
	}
	defer store.Close()
	told := os.Getenv("RELAY_NOTIFY")
	// The window is the only thing let in. RELAY_APP names the app's own
	// program, as the app set it when it started this session.
	app, _ := filepath.EvalSymlinks(os.Getenv("RELAY_APP"))
	one := &chat.Host{
		Driver:   driver,
		Terminal: os.Stdout,
		Allow: func(conn net.Conn) bool {
			from, err := chat.PeerProgram(conn)
			if err != nil || app == "" {
				return false
			}
			from, err = filepath.EvalSymlinks(from)
			return err == nil && from == app
		},
		Record: func(e events.Event) {
			// Stored, the ID is given back to the provider when the session is resumed.
			if !events.SafeID(e.Session) {
				return
			}
			if stored, err := store.Record(context.WithoutCancel(ctx), session, e, time.Now()); err != nil {
				fmt.Fprintln(os.Stderr, "relay host:", err)
			} else if stored {
				notify.Send(told, session)
			}
		},
		Limits: func(readings []usage.Reading) {
			// A provider speaks for its own limits only, and only while its
			// session is open.
			from, err := store.Session(ctx, session)
			if err != nil || !from.Ended.IsZero() {
				return
			}
			own := readings[:0]
			for _, r := range readings {
				if r.Provider == from.Provider {
					own = append(own, r)
				}
			}
			if len(own) == 0 {
				return
			}
			if err := store.RecordUsage(ctx, own, time.Now()); err != nil {
				fmt.Fprintln(os.Stderr, "relay host:", err)
				return
			}
			notify.Send(told, notify.Usage)
		},
	}

	path := chat.Socket(chats, session)
	if err := os.MkdirAll(chats, 0o700); err != nil {
		return err
	}
	// A socket left by a host that was killed is in the way of this one.
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	listener, err := net.Listen("unix", path)
	if err != nil {
		return err
	}
	defer os.Remove(path)
	if err := os.Chmod(path, 0o600); err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(ctx, syscall.SIGTERM, syscall.SIGHUP, os.Interrupt)
	defer stop()
	go func() {
		if err := one.Serve(ctx, listener); err != nil {
			fmt.Fprintln(os.Stderr, "relay host:", err)
		}
	}()

	// What the core types arrives as it is typed, not a line at a time, and
	// is not echoed back. A paste is marked, so its line breaks stay in it.
	if fd := int(os.Stdin.Fd()); term.IsTerminal(fd) {
		if was, err := term.MakeRaw(fd); err == nil {
			defer term.Restore(fd, was)
		}
		fmt.Fprint(os.Stdout, chat.AskForPaste)
	}
	go chat.Typed(os.Stdin, func(text string) {
		if err := driver.Send(text); err != nil {
			fmt.Fprintln(os.Stderr, "relay host:", err)
		}
	})
	return driver.Run(ctx, one)
}
