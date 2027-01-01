// Package coretest runs a real Herdr Core in a throwaway session, so tests
// can prove behaviour against the runtime without touching the user's own
// terminals. Tests that use it are skipped when Herdr Core is not installed.
package coretest

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/AMohamed0/relay/internal/terminal"
)

// Pinned is the Herdr Core release Relay's client was written against.
const Pinned = "0.1.23"

// Core is a running throwaway core.
type Core struct {
	Bin    string
	Socket string
	// Env is the bare environment the core and its programs run in.
	Env     []string
	runtime terminal.Runtime
}

// Start launches a core with its own socket, state and config, and stops it
// when the test ends. Its environment is as bare as an app opened from Finder
// has, so nothing leaks in from the shell that runs the tests.
func Start(t *testing.T) *Core {
	t.Helper()
	bin, err := terminal.FindCore(context.Background())
	if err != nil {
		t.Skipf("%v: set RELAY_HC or install hc to run this proof", err)
	}
	// Cleanups run last to first. Claim the test's temporary folder before the
	// core starts, so that it is deleted only once the core's programs, which
	// write in it, have stopped.
	t.TempDir()
	// Helper sockets sit beside the core's and add a suffix, so keep this short.
	dir, err := os.MkdirTemp("", "rly")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })

	core := &Core{Bin: bin, runtime: terminal.Runtime{Bin: bin, Dir: dir, Session: "relay-proof"}}
	core.Socket = core.runtime.Socket()
	for _, name := range []string{"HOME", "USER", "LOGNAME", "SHELL", "TMPDIR", "LANG"} {
		if value, ok := os.LookupEnv(name); ok {
			core.Env = append(core.Env, name+"="+value)
		}
	}
	core.Env = append(core.Env, "PATH=/usr/bin:/bin:/usr/sbin:/sbin", "TERM=xterm-256color")

	version := strings.TrimSpace(strings.TrimPrefix(core.HC(t, "--version"), "hc "))
	if version != Pinned {
		t.Logf("testing Herdr Core %s; the client is pinned to %s", version, Pinned)
	}
	if err := core.runtime.Start(context.Background(), core.Env); err != nil {
		t.Fatal(err)
	}
	// Registered after RemoveAll, so the core stops before its state is deleted.
	t.Cleanup(func() { core.HC(t, "server", "stop") })
	return core
}

// HC runs one hc command against the throwaway session.
func (c *Core) HC(t *testing.T, args ...string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	out, err := c.Command(ctx, args...).CombinedOutput()
	if err != nil {
		t.Fatalf("hc %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return string(out)
}

// Command prepares an hc command against the throwaway session, for a test
// that needs to keep one running.
func (c *Core) Command(ctx context.Context, args ...string) *exec.Cmd {
	return c.runtime.Command(ctx, c.Env, args...)
}

// Dial connects, allowing a moment for a core that is still starting.
func (c *Core) Dial(ctx context.Context, t *testing.T) *terminal.Client {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		client, err := terminal.Dial(ctx, c.Socket)
		if err == nil {
			return client
		}
		if time.Now().After(deadline) {
			t.Fatalf("core did not accept a connection: %v", err)
		}
		time.Sleep(100 * time.Millisecond)
	}
}
