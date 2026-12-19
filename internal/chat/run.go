package chat

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"golang.org/x/term"
)

// socketLimit is the longest path macOS takes for a Unix socket.
const socketLimit = 103

// Run is a host's whole life as the program Relay's core starts for a
// session: it listens for the window on the session's socket in dir, passes
// on what the core types as messages, runs the Driver and returns when the
// provider has gone.
//
// app is the path of the app's own program. It is the only program let in:
// the answer to an ask is the person's alone to give, and anything else that
// could connect, the provider least of all, could give it for them.
func (h *Host) Run(ctx context.Context, dir, session, app string) error {
	app, _ = filepath.EvalSymlinks(app)
	h.Allow = func(conn net.Conn) bool {
		from, err := PeerProgram(conn)
		if err != nil || app == "" {
			return false
		}
		from, err = filepath.EvalSymlinks(from)
		return err == nil && from == app
	}
	if h.Terminal == nil {
		h.Terminal = os.Stdout
	}
	path := Socket(dir, session)
	if len(path) > socketLimit {
		return fmt.Errorf("chat: the path of this session's socket is longer than macOS allows (%d characters): %s", socketLimit, path)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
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
		_ = listener.Close()
		return err
	}

	ctx, stop := signal.NotifyContext(ctx, syscall.SIGTERM, syscall.SIGHUP, os.Interrupt)
	defer stop()
	go func() {
		if err := h.Serve(ctx, listener); err != nil {
			fmt.Fprintln(os.Stderr, "relay host:", err)
		}
	}()

	// What the core types arrives as it is typed, not a line at a time, and
	// is not echoed back. A paste is marked, so its line breaks stay in it.
	if fd := int(os.Stdin.Fd()); term.IsTerminal(fd) {
		if was, err := term.MakeRaw(fd); err == nil {
			defer func() { _ = term.Restore(fd, was) }()
		}
		fmt.Fprint(h.Terminal, AskForPaste)
	}
	go Typed(os.Stdin, func(text string) {
		if err := h.Driver.Send(text); err != nil {
			fmt.Fprintln(os.Stderr, "relay host:", err)
		}
	})
	if h.Setup != nil {
		if err := h.prepare(ctx, *h.Setup); err != nil {
			return err
		}
	}
	return h.Driver.Run(ctx, h)
}
