package terminal_test

import (
	"context"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	. "github.com/AMohamed0/relay/internal/terminal"
	"github.com/AMohamed0/relay/internal/terminal/coretest"
)

var beat = regexp.MustCompile(`beat-(\d+)`)

// waitForBeat reads the terminal until its program has printed a beat past
// after, proving it kept running, and returns the newest beat.
func waitForBeat(t *testing.T, ctx context.Context, c *Client, terminal string, after int) int {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		read, err := c.Read(ctx, terminal)
		if err != nil {
			t.Fatal(err)
		}
		newest := 0
		for _, m := range beat.FindAllStringSubmatch(read.Text, -1) {
			if n, _ := strconv.Atoi(m[1]); n > newest {
				newest = n
			}
		}
		if newest > after {
			return newest
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s made no progress past beat %d; screen:\n%s", terminal, after, read.Text)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// nextFinished waits for the terminal's finished event.
func nextFinished(t *testing.T, ctx context.Context, s *Subscription, terminal string) End {
	t.Helper()
	for {
		event, err := s.Next(ctx)
		if err != nil {
			t.Fatalf("waiting for %s to finish: %v", terminal, err)
		}
		if event.Type == EventFinished && event.Terminal == terminal {
			end, err := event.End()
			if err != nil {
				t.Fatal(err)
			}
			return end
		}
	}
}

// TestCoreRecovery is the session recovery proof for the runtime itself: a
// program started through the API survives ten viewer close and reopen cycles
// and a core restart as the same process, and its exits are reported as what
// they were. A stand-in program is used so no provider or model is involved.
func TestCoreRecovery(t *testing.T) {
	core := coretest.Start(t)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	work, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	session := map[string]string{LabelSession: "proof-1"}
	argv := []string{"/bin/sh", "-c", `n=0; while :; do n=$((n+1)); echo "beat-$n"; sleep 0.2; done`}

	first := core.Dial(ctx, t)
	if got := first.Hello().Version; !strings.Contains(core.HC(t, "--version"), got) {
		t.Errorf("core reports version %q, the binary says %q", got, core.HC(t, "--version"))
	}
	coreID := first.Hello().Core.ID
	started, err := first.Run(ctx, RunParams{Argv: argv, Cwd: work, Labels: session})
	if err != nil {
		t.Fatal(err)
	}
	first.Close()

	if !started.Live() || started.PID <= 0 {
		t.Fatalf("started terminal = %+v, want a live program with a pid", started)
	}
	if gotCwd, _ := filepath.EvalSymlinks(started.Cwd); gotCwd != work {
		t.Errorf("program started in %q, want %q", started.Cwd, work)
	}
	if !slices.Equal(started.Argv, argv) {
		t.Errorf("program argv = %q, want %q", started.Argv, argv)
	}

	// sameSession finds the session by its label alone, as a reopened Relay
	// would, and checks it is still the process that was started.
	sameSession := func(c *Client, when string) {
		t.Helper()
		if got := c.Hello().Core.ID; got != coreID {
			t.Fatalf("%s: core id = %q, want %q", when, got, coreID)
		}
		found, err := c.List(ctx, session)
		if err != nil {
			t.Fatalf("%s: %v", when, err)
		}
		if len(found) != 1 {
			t.Fatalf("%s: %d terminals carry the session label, want 1", when, len(found))
		}
		got := found[0]
		if got.Address != started.Address || got.PID != started.PID || got.CreatedMS != started.CreatedMS || !got.Live() {
			t.Fatalf("%s: terminal = %+v\nwant live %s with pid %d", when, got, started.Address, started.PID)
		}
	}

	newest := 0
	for cycle := 1; cycle <= 10; cycle++ {
		c := core.Dial(ctx, t)
		sameSession(c, "reopen "+strconv.Itoa(cycle))
		newest = waitForBeat(t, ctx, c, started.Address, newest)
		c.Close()
	}

	core.HC(t, "server", "restart")
	c := core.Dial(ctx, t)
	defer c.Close()
	sameSession(c, "after core restart")
	waitForBeat(t, ctx, c, started.Address, newest)

	// An unexpected exit is reported as one, never as a clean finish.
	events, err := Subscribe(ctx, core.Socket, Filter{Labels: session})
	if err != nil {
		t.Fatal(err)
	}
	defer events.Close()
	if err := syscall.Kill(started.PID, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	end := nextFinished(t, ctx, events, started.Address)
	t.Logf("unexpected exit reported as reason=%q exit_code=%v signal=%v", end.Reason, deref(end.ExitCode), deref(end.Signal))
	if end.ExitCode != nil && *end.ExitCode == 0 {
		t.Errorf("a killed program was reported as a clean exit: %+v", end)
	}
	if got, err := c.Get(ctx, started.Address); err != nil || got.Live() {
		t.Errorf("after the exit: terminal = %+v, err = %v; want finished", got, err)
	}

	// An explicit kill is reported as a kill.
	second, err := c.Run(ctx, RunParams{Argv: argv, Cwd: work, Labels: map[string]string{LabelSession: "proof-2"}})
	if err != nil {
		t.Fatal(err)
	}
	killEvents, err := Subscribe(ctx, core.Socket, Filter{Terminal: second.Address})
	if err != nil {
		t.Fatal(err)
	}
	defer killEvents.Close()
	if _, err := c.Kill(ctx, second.Address); err != nil {
		t.Fatal(err)
	}
	if end := nextFinished(t, ctx, killEvents, second.Address); end.Reason != "killed" {
		t.Errorf("explicit kill reported as %+v, want reason killed", end)
	}
}

func deref(p *int) any {
	if p == nil {
		return nil
	}
	return *p
}
