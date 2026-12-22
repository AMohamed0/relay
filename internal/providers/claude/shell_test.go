package claude

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/AMohamed0/relay/internal/chat"
)

// until waits for something another goroutine brings about.
func until(t *testing.T, what string, is func() bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); !is(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("waited in vain for %s", what)
		}
	}
}

// While a command of the person's runs the session is at work, so that it
// can be stopped. Stopped at rest, it is all that stops: Claude Code is told
// what it printed, and neither interrupted nor asked to begin a turn.
func TestAShellCommandCanBeStopped(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	told, typed := &chat.Host{}, &locked{}
	c := &Chat{to: told, stdin: typed, Dir: t.TempDir(), running: t.Context(), resting: true}
	status := func() string { return told.Snapshot().State.Status }
	if err := c.Shell("echo listening; touch up; exec sleep 60"); err != nil {
		t.Fatal(err)
	}
	if status() != chat.StatusWorking {
		t.Errorf("while the command runs the session says it is %q", status())
	}
	// A turn that ends meanwhile does not end the command.
	c.stirred()
	c.asks, c.shown, c.steps = map[string]request{}, map[string]chat.Item{}, map[string]chat.Item{}
	c.read("s", []byte(`{"type":"result","subtype":"success","uuid":"r1"}`))
	if status() != chat.StatusWorking {
		t.Errorf("after a turn, with the command running, the session says it is %q", status())
	}
	until(t, "the command to run", func() bool { _, err := os.Stat(filepath.Join(c.Dir, "up")); return err == nil })
	if err := c.Interrupt(); err != nil {
		t.Fatal(err)
	}
	until(t, "the session to be at rest", func() bool { return status() == chat.StatusDone })
	step := told.Snapshot().Items[0]
	if !step.Done || step.Tool.Status != chat.ToolFailed || step.Tool.Output != "listening\nthe command was stopped" {
		t.Errorf("the stopped command is shown as %+v", step.Tool)
	}
	if sent := typed.text(); !strings.Contains(sent, `"shouldQuery":false`) || !strings.Contains(sent, "the command was stopped") || strings.Contains(sent, `"subtype":"interrupt"`) {
		t.Errorf("Claude Code was sent %s", sent)
	}
	if c.stopping {
		t.Error("the next turn would be told as stopped")
	}
}

// A command of the person's ends with the session it was typed in.
func TestAShellCommandEndsWithTheSession(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	dir := t.TempDir()
	bin := filepath.Join(dir, "claude")
	// The stand-in leaves by itself once the command runs.
	if err := os.WriteFile(bin, []byte("#!/bin/sh\nuntil [ -e running ]; do sleep 0.05; done\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	told := &chat.Host{}
	c := &Chat{Dir: dir, Home: dir, Launch: Launch{Executable: bin, Settings: "/tmp/s.json", Mode: "manual"}}
	ended := make(chan error, 1)
	go func() { ended <- c.Run(context.Background(), told) }()
	until(t, "Claude Code to run", func() bool { return told.Snapshot().State.Status == chat.StatusIdle })
	if err := c.Shell("touch running; exec sleep 60"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ended:
	case <-time.After(20 * time.Second):
		t.Fatal("the session did not end")
	}
	for _, item := range told.Snapshot().Items {
		if item.Tool != nil && !item.Done {
			t.Errorf("the session ended with the command still running: %+v", item.Tool)
		}
	}
}
