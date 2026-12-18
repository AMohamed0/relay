package chat

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"
)

// shellTime is how long a command the person typed may run.
const shellTime = 10 * time.Minute

// Shell runs a command the person typed after "!" in the message box, in
// the session's folder, with their own shell, as the provider's terminal
// would. It is the person's own command: nothing a provider or Relay itself
// writes reaches here. Its output is kept to what a conversation can show.
func Shell(ctx context.Context, dir string, env []string, command string) (output string, code int, err error) {
	if strings.TrimSpace(command) == "" {
		return "", 0, errors.New("write a command after the exclamation mark")
	}
	shell := os.Getenv("SHELL")
	if shell == "" {
		shell = "/bin/zsh"
	}
	ctx, cancel := context.WithTimeout(ctx, shellTime)
	defer cancel()
	cmd := exec.CommandContext(ctx, shell, "-c", command)
	cmd.Dir, cmd.Env = dir, env
	out := &clipped{}
	cmd.Stdout, cmd.Stderr = out, out
	cmd.WaitDelay = 2 * time.Second
	err = cmd.Run()
	var exit *exec.ExitError
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		err = errors.New("the command was stopped after " + shellTime.String())
	case ctx.Err() != nil:
		err = errors.New("the command was stopped")
	case errors.As(err, &exit):
		// A command that fails is told by its exit code, and is no failure of Relay's.
		code, err = exit.ExitCode(), nil
	}
	return out.String(), code, err
}

// clipped keeps the first part of what a command prints, up to what a
// conversation shows of a tool's output.
type clipped struct {
	mu   sync.Mutex
	text bytes.Buffer
}

func (c *clipped) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if room := outputLimit - c.text.Len(); room > 0 {
		c.text.Write(p[:min(room, len(p))])
	}
	return len(p), nil
}

func (c *clipped) String() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return strings.ToValidUTF8(c.text.String(), "")
}

// ShellStep runs a command the person typed and shows it in the conversation
// as a step of its own, from the moment it starts to what it printed. It
// returns when the command has ended, with what it printed.
func ShellStep(ctx context.Context, to Sink, dir string, env []string, command string) string {
	shown := Item{ID: "shell:" + rand.Text(), Kind: KindTool, Tool: &Tool{Verb: "!", Title: command, Status: ToolRunning}}
	to.Put(shown)
	output, code, err := Shell(ctx, dir, env, command)
	output = strings.TrimRight(output, "\n")
	tool := Tool{Verb: "!", Title: command, Output: output, Status: ToolOK}
	switch {
	case err != nil:
		tool.Status, tool.Output = ToolFailed, strings.TrimLeft(output+"\n"+err.Error(), "\n")
	case code != 0:
		tool.Status, tool.Output = ToolFailed, strings.TrimLeft(output+"\nexit code "+strconv.Itoa(code), "\n")
	}
	shown.Tool, shown.Done = &tool, true
	to.Put(shown)
	return tool.Output
}
