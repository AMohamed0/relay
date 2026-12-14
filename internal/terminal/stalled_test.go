package terminal_test

import (
	"context"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"testing"
	"time"

	. "github.com/AMohamed0/relay/internal/terminal"
	"github.com/AMohamed0/relay/internal/terminal/coretest"
)

// TestStalledViewerCannotHoldUpASession attaches a viewer that stops reading
// the screen and a subscriber that never reads its events, then makes the
// session print far more than either can buffer. The session must finish its
// work regardless, and everyone else must still be served.
func TestStalledViewerCannotHoldUpASession(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("the viewer is given a terminal with the macOS script command")
	}
	core := coretest.Start(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	client := core.Dial(ctx, t)
	defer client.Close()

	// About 12 MB of output, held back until the viewers are in place.
	const program = `read go; i=0; while [ $i -lt 200000 ]; do echo "line $i of a session that prints a great deal"; i=$((i+1)); done; echo printed-everything; sleep 600`
	work := t.TempDir()
	session, err := client.Run(ctx, RunParams{Argv: []string{"/bin/sh", "-c", program}, Cwd: work})
	if err != nil {
		t.Fatal(err)
	}

	// The screen viewer: hc attach on a terminal of its own, whose output goes
	// into a pipe. The test reads the first paint and then never reads again.
	viewer := exec.CommandContext(ctx, "/usr/bin/script", "-q", "/dev/null", core.Bin, "attach", session.Address)
	viewer.Env = core.Command(ctx).Env
	keyboard, err := viewer.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	defer keyboard.Close()
	screen, unread, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer screen.Close()
	viewer.Stdout, viewer.Stderr = unread, unread
	if err := viewer.Start(); err != nil {
		t.Fatal(err)
	}
	unread.Close()
	exited := make(chan error, 1)
	go func() { exited <- viewer.Wait() }()
	t.Cleanup(func() { viewer.Process.Kill() })
	screen.SetReadDeadline(time.Now().Add(15 * time.Second))
	if n, err := screen.Read(make([]byte, 1)); n == 0 {
		t.Fatalf("the viewer never painted the session: %v", err)
	}

	// The event subscriber: connected and subscribed, never read.
	deaf, err := Subscribe(ctx, core.Socket, Filter{})
	if err != nil {
		t.Fatal(err)
	}
	defer deaf.Close()

	begun := time.Now()
	if err := client.Send(ctx, session.Address, "go"); err != nil {
		t.Fatal(err)
	}
	// Sixty short sessions come and go meanwhile: more events than the deaf
	// subscriber's connection can hold, and proof that others are still served.
	for i := 0; i < 60; i++ {
		short, err := client.Run(ctx, RunParams{Argv: []string{"/usr/bin/true"}, Cwd: work})
		if err != nil {
			t.Fatalf("starting session %d beside a stalled viewer: %v", i, err)
		}
		if short.Address == session.Address {
			t.Fatalf("session %d took the printing session's address", i)
		}
	}
	for {
		read, err := client.Read(ctx, session.Address)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(read.Text, "printed-everything") {
			break
		}
		if time.Since(begun) > time.Minute {
			t.Fatalf("the session was still printing after a minute behind a stalled viewer; screen ends:\n%s", tail(read.Text, 5))
		}
		time.Sleep(100 * time.Millisecond)
	}
	took := time.Since(begun)

	select {
	case err := <-exited:
		t.Fatalf("the viewer left before the session finished printing, so it was never stalled: %v", err)
	default:
	}
	// A second client and a fresh subscriber are served as if nothing happened.
	other := core.Dial(ctx, t)
	defer other.Close()
	found, err := other.Get(ctx, session.Address)
	if err != nil || !found.Live() || found.PID != session.PID {
		t.Fatalf("after the stall: %+v, %v; want the same live session", found, err)
	}
	fresh, err := Subscribe(ctx, core.Socket, Filter{Terminal: session.Address})
	if err != nil {
		t.Fatal(err)
	}
	defer fresh.Close()
	if len(fresh.Snapshot()) != 1 {
		t.Errorf("a fresh subscriber sees %d sessions, want the one it asked for", len(fresh.Snapshot()))
	}
	t.Logf("12 MB printed in %s with a stalled viewer and a deaf subscriber attached", took.Round(100*time.Millisecond))
}

// tail returns the last n lines of text.
func tail(text string, n int) string {
	lines := strings.Split(strings.TrimRight(text, "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}
