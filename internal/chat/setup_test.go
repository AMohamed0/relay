package chat

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// item returns the host's item with this ID.
func (h *Host) item(id string) (Item, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	at, ok := h.index[id]
	if !ok {
		return Item{}, false
	}
	return h.items[at], true
}

// waitFor polls until the item exists and passes the check.
func waitFor(t *testing.T, h *Host, id string, ok func(Item) bool) Item {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if it, found := h.item(id); found && ok(it) {
			return it
		}
		time.Sleep(10 * time.Millisecond)
	}
	got, _ := h.item(id)
	t.Fatalf("item %s never settled: %+v", id, got)
	return Item{}
}

func TestSetupRunsOnceAndItsOutputIsOneStep(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	var done atomic.Int32
	h := &Host{Driver: &driver{}}
	err := h.prepare(context.Background(), Setup{Command: "pwd; echo installed > marker", Dir: dir, Done: func() error { done.Add(1); return nil }})
	if err != nil {
		t.Fatal(err)
	}
	it, _ := h.item(setupItem)
	real, _ := filepath.EvalSymlinks(dir)
	if !it.Done || it.Tool == nil || it.Tool.Status != ToolOK || it.Tool.Verb != "Setup" || !strings.Contains(it.Tool.Output, real) {
		t.Errorf("the setup step = %+v, want it done in the folder", it.Tool)
	}
	if _, err := os.Stat(filepath.Join(dir, "marker")); err != nil {
		t.Errorf("the command did not run in the folder: %v", err)
	}
	if done.Load() != 1 {
		t.Errorf("Done was called %d times, want once", done.Load())
	}
	if _, asked := h.item(setupAsk); asked {
		t.Error("a setup that worked asked the person something")
	}
}

func TestAFailedSetupAsksToRetryOrStartAnyway(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	var done atomic.Int32
	h := &Host{Driver: &driver{}}
	// Fails the first time, works the second.
	command := "if [ -e tried ]; then echo second; else touch tried; echo first >&2; exit 3; fi"
	result := make(chan error, 1)
	go func() {
		result <- h.prepare(context.Background(), Setup{Command: command, Dir: dir, Done: func() error { done.Add(1); return nil }})
	}()
	ask := waitFor(t, h, setupAsk, func(it Item) bool { return it.Ask != nil && it.Ask.Answer == "" })
	if !strings.Contains(ask.Ask.Detail, "exit code 3") {
		t.Errorf("the ask says %q, want the exit code", ask.Ask.Detail)
	}
	first, _ := h.item(setupItem)
	if first.Tool.Status != ToolFailed || !strings.Contains(first.Tool.Output, "first") {
		t.Errorf("the failed step = %+v", first.Tool)
	}
	// Nothing reaches the provider while setup is unsettled.
	if err := h.Do(Command{Op: OpSend, Text: "hello"}); err == nil {
		t.Error("a message was taken before setup finished")
	}
	if err := h.Do(Command{Op: OpAnswer, Ask: setupAsk, Option: "always"}); err == nil {
		t.Error("an answer setup does not offer was taken")
	}
	if err := h.Do(Command{Op: OpAnswer, Ask: setupAsk, Option: setupRetry}); err != nil {
		t.Fatal(err)
	}
	if err := <-result; err != nil {
		t.Fatal(err)
	}
	second, _ := h.item(setupItem + ":2")
	if second.Tool == nil || second.Tool.Status != ToolOK || !strings.Contains(second.Tool.Output, "second") {
		t.Errorf("the retried step = %+v", second.Tool)
	}
	if answered, _ := h.item(setupAsk); answered.Ask.Answer != "Retry" || !answered.Done {
		t.Errorf("the ask = %+v, want it answered Retry", answered.Ask)
	}
	if done.Load() != 1 {
		t.Errorf("Done was called %d times, want once", done.Load())
	}
	// With setup over, messages go to the provider again.
	if err := h.Do(Command{Op: OpSend, Text: "hello"}); err != nil {
		t.Errorf("a message after setup: %v", err)
	}
}

func TestStartAnywayAndStopEndSetup(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	var done atomic.Int32
	h := &Host{Driver: &driver{}}
	result := make(chan error, 1)
	go func() {
		result <- h.prepare(context.Background(), Setup{Command: "sleep 30", Dir: dir, Done: func() error { done.Add(1); return nil }})
	}()
	waitFor(t, h, setupItem, func(it Item) bool { return it.Tool != nil && it.Tool.Status == ToolRunning })
	// Stop ends the command and whatever it started, and the person is asked.
	if err := h.Do(Command{Op: OpInterrupt}); err != nil {
		t.Fatal(err)
	}
	ask := waitFor(t, h, setupAsk, func(it Item) bool { return it.Ask != nil && it.Ask.Answer == "" })
	if ask.Ask.Detail != "Setup was stopped." {
		t.Errorf("the ask says %q", ask.Ask.Detail)
	}
	if err := h.Do(Command{Op: OpAnswer, Ask: setupAsk, Option: setupSkip}); err != nil {
		t.Fatal(err)
	}
	if err := <-result; err != nil {
		t.Fatal(err)
	}
	if done.Load() != 1 {
		t.Errorf("Done was called %d times after Start anyway, want once", done.Load())
	}
}

func TestSetupGivesUpAtItsLimitAndWhenTheSessionEnds(t *testing.T) {
	t.Parallel()
	h := &Host{Driver: &driver{}}
	ctx, cancel := context.WithCancel(context.Background())
	result := make(chan error, 1)
	go func() {
		result <- h.prepare(ctx, Setup{Command: "sleep 30", Dir: t.TempDir(), Limit: 200 * time.Millisecond, Done: func() error { return nil }})
	}()
	ask := waitFor(t, h, setupAsk, func(it Item) bool { return it.Ask != nil })
	if !strings.Contains(ask.Ask.Detail, "longer than 200ms") {
		t.Errorf("the ask says %q", ask.Ask.Detail)
	}
	cancel()
	if err := <-result; !errors.Is(err, context.Canceled) {
		t.Errorf("prepare = %v, want it to end with the session", err)
	}
}
