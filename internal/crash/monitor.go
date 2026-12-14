// Package crash keeps scrubbed diagnostics on this Mac until acknowledged.
package crash

import (
	"io"
	"os"
	"os/exec"
	"runtime/debug"
)

// Monitor runs only in the app's private reader process. A regular exit
// closes the pipe without writing anything. Limit memory even for a huge
// panic value, but drain the pipe so the crashing process can always exit.
func Monitor() bool {
	if len(os.Args) != 2 || os.Args[1] != "--crash-monitor" {
		return false
	}
	trace, _ := io.ReadAll(io.LimitReader(os.Stdin, 256<<10))
	_, _ = io.Copy(io.Discard, os.Stdin)
	if len(trace) > 0 {
		_ = Capture(".", string(trace))
	}
	return true
}

// Start sends the runtime's fatal output, including panics in other
// goroutines, through a pipe to another copy of this executable. The
// reader survives the crash. No raw crash file is ever created.
func Start(support string) error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	reader, writer, err := os.Pipe()
	if err != nil {
		return err
	}
	defer reader.Close()
	defer writer.Close()
	cmd := exec.Command(self, "--crash-monitor")
	cmd.Dir = support
	cmd.Env = []string{}
	cmd.Stdin = reader
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	// SetCrashOutput duplicates writer. Only the runtime keeps the pipe open.
	return debug.SetCrashOutput(writer, debug.CrashOptions{})
}
