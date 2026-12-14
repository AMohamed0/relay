package terminal

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// ErrNoCore means Herdr Core is not installed anywhere Relay looks for it.
var ErrNoCore = errors.New("terminal: Herdr Core is not installed")

// FindCore returns the Herdr Core executable. RELAY_HC names one explicitly.
// Otherwise PATH is searched, then the official installer's location under the
// home folder, which a Finder-launched app would not have on its PATH.
func FindCore(ctx context.Context) (string, error) {
	if path := os.Getenv("RELAY_HC"); path != "" {
		if !isCore(ctx, path) {
			return "", fmt.Errorf("terminal: RELAY_HC does not name Herdr Core: %w", ErrNoCore)
		}
		return path, nil
	}
	var candidates []string
	for _, name := range []string{"herdr-core", "hc"} {
		if path, err := exec.LookPath(name); err == nil {
			candidates = append(candidates, path)
		}
	}
	if home, err := os.UserHomeDir(); err == nil {
		candidates = append(candidates, filepath.Join(home, ".local", "bin", "herdr-core"))
	}
	for _, path := range candidates {
		if isCore(ctx, path) {
			return path, nil
		}
	}
	return "", ErrNoCore
}

// isCore tells Herdr Core apart from other tools that ship a command named hc.
func isCore(ctx context.Context, path string) bool {
	out, err := exec.CommandContext(ctx, path, "--version").Output()
	return err == nil && strings.HasPrefix(string(out), "hc ")
}

// Runtime is Relay's own Herdr Core: a core session with its socket, state
// and settings in one folder, apart from any core the person runs themselves.
type Runtime struct {
	// Bin is the Herdr Core executable.
	Bin string
	// Dir holds the socket, state and settings. Keep it short: the core puts
	// helper sockets beside its own, and a socket path may be about 100 bytes.
	Dir string
	// Session names the core session, so two Relay installs cannot share one.
	Session string
}

// socketLimit leaves room in the 104 bytes macOS allows a socket path for the
// suffix the core adds to its helper sockets.
const socketLimit = 80

// Socket is where the core listens.
func (r Runtime) Socket() string { return filepath.Join(r.Dir, "c.sock") }

// Command prepares an hc command against this runtime. The core it may start
// inherits this environment and nothing else, so base should carry only what
// every session needs.
func (r Runtime) Command(ctx context.Context, base []string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, r.Bin, args...)
	cmd.Env = append(append([]string{}, base...),
		"HC_SESSION="+r.Session,
		"HC_SOCKET="+r.Socket(),
		"XDG_STATE_HOME="+filepath.Join(r.Dir, "state"),
		"XDG_CONFIG_HOME="+filepath.Join(r.Dir, "config"),
	)
	return cmd
}

// Start makes sure the core is running. A core that is already running is
// left alone, with every terminal it holds.
func (r Runtime) Start(ctx context.Context, base []string) error {
	if len(r.Socket()) > socketLimit {
		return fmt.Errorf("terminal: the core's folder %s is too long for a socket path", r.Dir)
	}
	if err := os.MkdirAll(r.Dir, 0o700); err != nil {
		return fmt.Errorf("terminal: create the core's folder: %w", err)
	}
	if out, err := r.Command(ctx, base, "server", "start", "--json").CombinedOutput(); err != nil {
		return fmt.Errorf("terminal: start the core: %w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// Stop ends the core and every program in its terminals.
func (r Runtime) Stop(ctx context.Context, base []string) error {
	if out, err := r.Command(ctx, base, "server", "stop", "--json").CombinedOutput(); err != nil {
		return fmt.Errorf("terminal: stop the core: %w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}
