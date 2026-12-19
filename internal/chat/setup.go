package chat

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"sync"
	"syscall"
	"time"
)

// Setup is the workspace's own command, run once in a session's new folder
// before the provider starts. The person wrote it in Settings: neither the
// provider nor anything in the folder chose it.
type Setup struct {
	Command string
	Dir     string
	// Done records that the folder is set up, or that the person chose to
	// start without it. It is not run again for the folder either way.
	Done func() error
	// Limit is how long the command may run. Zero means ten minutes.
	Limit time.Duration
}

// Items and answers of the setup step.
const (
	setupItem  = "setup"
	setupAsk   = "setup:ask"
	setupRetry = "retry"
	setupSkip  = "skip"
)

// setupState is what a running setup listens to: the answer to its ask,
// and a stop from the window.
type setupState struct {
	mu      sync.Mutex
	waiting bool
	answers chan string
	cancel  context.CancelFunc
}

// prepare runs the setup command and, when it fails, asks the person to
// retry or start anyway. It returns once the provider may start.
func (h *Host) prepare(ctx context.Context, s Setup) error {
	limit := s.Limit
	if limit <= 0 {
		limit = 10 * time.Minute
	}
	h.mu.Lock()
	h.setup = &setupState{answers: make(chan string, 1)}
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		h.setup = nil
		h.mu.Unlock()
	}()
	for attempt := 1; ; attempt++ {
		problem := h.runSetup(ctx, s, limit, attempt)
		if problem == "" {
			return s.Done()
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		h.Put(Item{ID: setupAsk, Kind: KindAsk, Ask: &Ask{
			Kind: AskQuestion, Title: "Setup didn’t finish", Detail: problem,
			Options: []Option{
				{ID: setupRetry, Label: "Retry", Style: StyleAllow, Default: true},
				{ID: setupSkip, Label: "Start anyway", Style: StyleDeny},
			},
		}})
		h.State(State{Status: StatusBlocked, Kind: AskQuestion})
		h.setup.mu.Lock()
		h.setup.waiting = true
		h.setup.mu.Unlock()
		var answer string
		select {
		case answer = <-h.setup.answers:
		case <-ctx.Done():
			return ctx.Err()
		}
		label := "Retry"
		if answer == setupSkip {
			label = "Start anyway"
		}
		h.Put(Item{ID: setupAsk, Kind: KindAsk, Done: true, Ask: &Ask{Kind: AskQuestion, Title: "Setup didn’t finish", Detail: problem, Answer: label}})
		if answer == setupSkip {
			return s.Done()
		}
	}
}

// runSetup runs the command once, its output shown as one step of the chat.
// It returns why it failed, in the person's words, or nothing.
func (h *Host) runSetup(ctx context.Context, s Setup, limit time.Duration, attempt int) string {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	h.mu.Lock()
	h.setup.cancel = cancel
	h.mu.Unlock()
	id := setupItem
	if attempt > 1 {
		id = fmt.Sprintf("%s:%d", setupItem, attempt)
	}
	h.Put(Item{ID: id, Kind: KindTool, Tool: &Tool{Verb: "Setup", Title: s.Command, Status: ToolRunning}})
	h.State(State{Status: StatusWorking})
	started := h.now()
	// The person's own command, as they would type it in a terminal.
	cmd := exec.CommandContext(ctx, "/bin/sh", "-c", s.Command)
	cmd.Dir = s.Dir
	cmd.Env = os.Environ()
	cmd.Stdin = nil
	// The command and whatever it starts stop together.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	out := &setupOutput{host: h, id: id}
	cmd.Stdout, cmd.Stderr = out, out
	err := cmd.Run()
	problem := ""
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		problem = fmt.Sprintf("Setup ran longer than %s and was stopped.", limit)
	case ctx.Err() != nil:
		problem = "Setup was stopped."
	case err != nil:
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			problem = fmt.Sprintf("Setup ended with exit code %d.", exit.ExitCode())
		} else {
			problem = "Setup could not run: " + err.Error()
		}
	}
	status := ToolOK
	if problem != "" {
		status = ToolFailed
	}
	h.mu.Lock()
	at := h.index[id]
	tool := *h.items[at].Tool
	h.mu.Unlock()
	tool.Status = status
	h.Put(Item{ID: id, Kind: KindTool, Done: true, Tool: &tool, TookMs: max(h.now().Sub(started).Milliseconds(), 1)})
	return problem
}

// setupOutput shows what the setup command prints as it prints it.
type setupOutput struct {
	host *Host
	id   string
	mu   sync.Mutex
}

func (o *setupOutput) Write(p []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.host.Output(o.id, string(bytes.ToValidUTF8(p, []byte("\uFFFD"))))
	return len(p), nil
}

var _ io.Writer = (*setupOutput)(nil)

// setupCommand takes the window's answer to the setup ask, or its stop,
// while setup runs. It reports whether the command was for setup.
func (h *Host) setupCommand(c Command) (bool, error) {
	h.mu.Lock()
	s := h.setup
	h.mu.Unlock()
	if s == nil {
		return false, nil
	}
	switch {
	case c.Op == OpInterrupt:
		h.mu.Lock()
		cancel := s.cancel
		h.mu.Unlock()
		if cancel != nil {
			cancel()
		}
		return true, nil
	case c.Op == OpAnswer && c.Ask == setupAsk:
		s.mu.Lock()
		defer s.mu.Unlock()
		if !s.waiting || (c.Option != setupRetry && c.Option != setupSkip) {
			return true, errors.New("chat: no such answer to setup")
		}
		s.waiting = false
		s.answers <- c.Option
		return true, nil
	case c.Op == OpSend || c.Op == OpDraft || c.Op == OpSlash || c.Op == OpShell:
		return true, errors.New("the session starts once setup is done")
	}
	return false, nil
}
