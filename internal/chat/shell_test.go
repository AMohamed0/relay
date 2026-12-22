package chat

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// The person's command runs in the session's folder with their shell, and
// is shown from the moment it starts to what it printed.
func TestAShellCommandIsShownFromStartToWhatItPrinted(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	h := &Host{}
	output := ShellStep(t.Context(), h, dir, append(os.Environ(), "RELAY_WORD=kept"), `pwd; echo "$RELAY_WORD" | tr a-z A-Z; echo oops >&2`)
	if want := dir + "\nKEPT\noops"; output != want {
		t.Errorf("printed %q, want %q", output, want)
	}
	items := h.Snapshot().Items
	if len(items) != 1 || items[0].Tool == nil || items[0].Tool.Verb != "!" || items[0].Tool.Status != ToolOK || !items[0].Done || items[0].Tool.Output != output {
		t.Fatalf("shown as %+v", items)
	}
	// A command that fails says so, with its exit code.
	failed := ShellStep(t.Context(), h, dir, nil, "echo before; exit 3")
	if last := h.Snapshot().Items[1]; failed != "before\nexit code 3" || last.Tool.Status != ToolFailed {
		t.Errorf("a failing command printed %q and is shown as %+v", failed, last.Tool)
	}
	if _, _, err := Shell(t.Context(), dir, nil, "  "); err == nil {
		t.Error("an empty command was run")
	}
}

// What a command prints is kept to what a conversation shows of a step.
func TestALongOutputIsCutShort(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	output, code, err := Shell(t.Context(), t.TempDir(), nil, "yes relay | head -c 200000")
	if err != nil || code != 0 || len(output) != outputLimit || !strings.HasPrefix(output, "relay\n") {
		t.Errorf("kept %d bytes, code %d, %v, want %d", len(output), code, err, outputLimit)
	}
}

// A command that is stopped takes with it whatever it started.
func TestAStoppedShellCommandLeavesNothingRunning(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	dir := t.TempDir()
	var shells Shells
	ctx, done := shells.Begin(t.Context())
	defer done()
	ended := make(chan error, 1)
	go func() {
		_, _, err := Shell(ctx, dir, os.Environ(), "sleep 60 & echo $! > started; mv started pid; wait")
		ended <- err
	}()
	var pid int
	for deadline := time.Now().Add(10 * time.Second); pid == 0 && time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		raw, _ := os.ReadFile(filepath.Join(dir, "pid"))
		pid, _ = strconv.Atoi(strings.TrimSpace(string(raw)))
	}
	if pid == 0 {
		t.Fatal("the command did not start")
	}
	defer func() { _ = syscall.Kill(pid, syscall.SIGKILL) }()
	if !shells.Stop() {
		t.Error("no command was running to stop")
	}
	if err := <-ended; err == nil || err.Error() != "the command was stopped" {
		t.Errorf("the command says %v", err)
	}
	// It is gone once its new parent has taken note of its end.
	for deadline := time.Now().Add(5 * time.Second); syscall.Kill(pid, 0) == nil; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("the program it started (%d) still runs", pid)
		}
	}
}
