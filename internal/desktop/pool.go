package desktop

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/AMohamed0/relay/internal/terminal"
)

// corePool keeps a small set of warm Herdr Core Unix-socket clients so
// frequent lookups (List, Get, ListAll, Send) avoid repeating a dial + hello
// round trip on every call while still allowing concurrent RPCs.
type corePool struct {
	mu   sync.Mutex
	idle []*terminal.Client
}

const maxIdleCoreClients = 4

func (p *corePool) acquire(ctx context.Context, socket string) (*terminal.Client, bool, error) {
	p.mu.Lock()
	if n := len(p.idle); n > 0 {
		c := p.idle[n-1]
		p.idle[n-1] = nil
		p.idle = p.idle[:n-1]
		p.mu.Unlock()
		return c, true, nil
	}
	p.mu.Unlock()
	c, err := terminal.Dial(ctx, socket)
	return c, false, err
}

func (p *corePool) release(c *terminal.Client) {
	if c == nil {
		return
	}
	p.mu.Lock()
	if len(p.idle) < maxIdleCoreClients {
		p.idle = append(p.idle, c)
		p.mu.Unlock()
		return
	}
	p.mu.Unlock()
	_ = c.Close()
}

// withCore runs fn against a warm Herdr Core client, retrying once with a
// fresh dial if a reused idle connection was closed by the core.
func (b *Backend) withCore(ctx context.Context, fn func(*terminal.Client) error) error {
	c, reused, err := b.core.acquire(ctx, b.Socket)
	if err != nil {
		return err
	}
	err = fn(c)
	if err == nil {
		b.core.release(c)
		return nil
	}
	var rpcErr *terminal.Error
	if errors.As(err, &rpcErr) {
		// Application-level JSON-RPC errors leave the wire connection healthy.
		b.core.release(c)
		return err
	}
	_ = c.Close()
	if !reused || ctx.Err() != nil {
		return err
	}
	c, err = terminal.Dial(ctx, b.Socket)
	if err != nil {
		return err
	}
	err = fn(c)
	if err == nil {
		b.core.release(c)
		return nil
	}
	if errors.As(err, &rpcErr) {
		b.core.release(c)
		return err
	}
	_ = c.Close()
	return err
}

// flight coalesces concurrent in-flight calls for the same key so that
// simultaneous Inspector / Facts / ClashNotice / focus refreshes share one
// Git inspection instead of spawning duplicate git trees.
type flight[T any] struct {
	mu    sync.Mutex
	calls map[string]*flightCall[T]
}

type flightCall[T any] struct {
	done chan struct{}
	val  T
	err  error
}

func (f *flight[T]) Do(ctx context.Context, key string, fn func(context.Context) (T, error)) (T, error) {
	f.mu.Lock()
	if f.calls == nil {
		f.calls = map[string]*flightCall[T]{}
	}
	if c, ok := f.calls[key]; ok {
		f.mu.Unlock()
		select {
		case <-c.done:
			return c.val, c.err
		case <-ctx.Done():
			var zero T
			return zero, ctx.Err()
		}
	}
	c := &flightCall[T]{done: make(chan struct{})}
	f.calls[key] = c
	f.mu.Unlock()

	go func() {
		runCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		c.val, c.err = fn(runCtx)
		f.mu.Lock()
		delete(f.calls, key)
		f.mu.Unlock()
		close(c.done)
	}()

	select {
	case <-c.done:
		return c.val, c.err
	case <-ctx.Done():
		var zero T
		return zero, ctx.Err()
	}
}

func equalIntPtr(a, b *int) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func equalGoal(a, b *GoalCheck) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// sameSession compares every window-visible field of two Session snapshots.
func sameSession(a, b Session) bool {
	return a.ID == b.ID &&
		a.Workspace == b.Workspace &&
		a.Provider == b.Provider &&
		a.Title == b.Title &&
		a.Model == b.Model &&
		a.Group == b.Group &&
		a.Effort == b.Effort &&
		a.Mode == b.Mode &&
		a.CreatedMs == b.CreatedMs &&
		a.Ended == b.Ended &&
		a.Terminal == b.Terminal &&
		a.Live == b.Live &&
		a.Legacy == b.Legacy &&
		a.Status == b.Status &&
		a.Kind == b.Kind &&
		a.Message == b.Message &&
		a.Background == b.Background &&
		a.Asks == b.Asks &&
		a.Reason == b.Reason &&
		equalIntPtr(a.ExitCode, b.ExitCode) &&
		equalIntPtr(a.Signal, b.Signal) &&
		a.ChangedMs == b.ChangedMs &&
		a.UsedMs == b.UsedMs &&
		a.Resumable == b.Resumable &&
		a.Parked == b.Parked &&
		a.Parent == b.Parent &&
		a.Task == b.Task &&
		a.Worktree == b.Worktree &&
		a.Branch == b.Branch &&
		a.Copied == b.Copied &&
		a.Version == b.Version &&
		a.Update == b.Update &&
		a.Spent == b.Spent &&
		a.PinnedMs == b.PinnedMs &&
		a.Archived == b.Archived &&
		equalGoal(a.Goal, b.Goal)
}

// emitSession records and emits a SessionChanged event unconditionally.
func (b *Backend) emitSession(one Session) {
	b.toldMu.Lock()
	if b.lastTold == nil {
		b.lastTold = map[string]Session{}
	}
	b.lastTold[one.ID] = one
	b.toldMu.Unlock()
	if b.Emit != nil {
		b.Emit(SessionChanged, one)
	}
}

// emitSessionIfChanged emits a SessionChanged event only when the session
// differs from the last snapshot emitted to the window.
func (b *Backend) emitSessionIfChanged(one Session) {
	b.toldMu.Lock()
	if b.lastTold == nil {
		b.lastTold = map[string]Session{}
	}
	if prev, ok := b.lastTold[one.ID]; ok && sameSession(prev, one) {
		b.toldMu.Unlock()
		return
	}
	b.lastTold[one.ID] = one
	b.toldMu.Unlock()
	if b.Emit != nil {
		b.Emit(SessionChanged, one)
	}
}
