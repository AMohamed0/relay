package antigravity

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/AMohamed0/relay/internal/chat"
)

// While a command of the person's runs the session is at work, so that it
// can be stopped, and agy, which is at rest, is asked nothing.
func TestAShellCommandCanBeStopped(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	c, _, typed := resting(t, 3)
	told := &chat.Host{}
	c.to, c.running, c.Dir, c.rest = told, t.Context(), t.TempDir(), chat.State{Status: chat.StatusDone}
	until := func(what string, is func() bool) {
		t.Helper()
		for deadline := time.Now().Add(10 * time.Second); !is(); time.Sleep(10 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("waited in vain for %s", what)
			}
		}
	}
	if err := c.Shell("echo listening; touch up; exec sleep 60"); err != nil {
		t.Fatal(err)
	}
	if status := told.Snapshot().State.Status; status != chat.StatusWorking {
		t.Errorf("while the command runs the session says it is %q", status)
	}
	until("the command to run", func() bool { _, err := os.Stat(filepath.Join(c.Dir, "up")); return err == nil })
	c.mu.Lock()
	c.rested(chat.State{Status: chat.StatusDone})
	c.mu.Unlock()
	if status := told.Snapshot().State.Status; status != chat.StatusWorking {
		t.Errorf("a turn that ends while the command runs leaves the session %q", status)
	}
	if err := c.Interrupt(); err != nil {
		t.Fatal(err)
	}
	until("the session to be at rest", func() bool { return told.Snapshot().State.Status == chat.StatusDone })
	if step := told.Snapshot().Items[0]; !step.Done || step.Tool.Output != "listening\nthe command was stopped" {
		t.Errorf("the stopped command is shown as %+v", step.Tool)
	}
	if typed.Len() != 0 {
		t.Errorf("agy was sent %s", typed)
	}
}
