package desktop

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/AMohamed0/relay/internal/chat"
	"github.com/AMohamed0/relay/internal/session"
	"github.com/AMohamed0/relay/internal/storage"
	"github.com/AMohamed0/relay/internal/terminal"
)

const (
	// toolsEvery is how often each provider's program is asked its version
	// when nothing else asks: Homebrew and the tools' own updaters replace
	// them while sessions run.
	toolsEvery = 10 * time.Minute
	// toolsAgain bounds how often the window coming to the front asks again.
	toolsAgain = time.Minute
	// moveAgain is how long a session that was moved to a newer program is
	// left before it may be moved again, should the move not have taken.
	moveAgain = 10 * time.Minute
	// quietFor is how long a session must be off screen and unchanged before
	// it is moved to a newer program, so that one the person is using stays.
	quietFor = 10 * time.Minute
)

// screen is which sessions the window shows now, and when each one it no
// longer shows was last on it.
type screen struct {
	mu    sync.Mutex
	shown map[string]bool
	left  map[string]time.Time
}

// Showing tells Relay which sessions the window shows now: the panes on
// screen, or none while the window is hidden. A session on screen, or on it
// in the last ten minutes, is not moved to a newer program.
func (s *Sessions) Showing(ids []string) {
	b := s.Backend
	now := time.Now()
	b.screen.mu.Lock()
	defer b.screen.mu.Unlock()
	if b.screen.left == nil {
		b.screen.left = map[string]time.Time{}
	}
	shown := map[string]bool{}
	for _, id := range ids {
		shown[id] = true
	}
	for id := range b.screen.shown {
		if !shown[id] {
			b.screen.left[id] = now
		}
	}
	b.screen.shown = shown
}

// inUse says whether the person is using a session: it is on screen, was
// on it lately, or changed lately.
func (b *Backend) inUse(one Session, now time.Time) bool {
	quiet := b.quiet
	if quiet == 0 {
		quiet = quietFor
	}
	b.screen.mu.Lock()
	shown, left := b.screen.shown[one.ID], b.screen.left[one.ID]
	b.screen.mu.Unlock()
	return shown || now.Sub(left) < quiet || now.Sub(time.UnixMilli(one.ChangedMs)) < quiet
}

// tools are the versions of the providers' programs as installed now.
type tools struct {
	mu        sync.Mutex
	installed map[string]string
	read      time.Time
}

// installedVersion is the version of a provider's program as last read,
// or "" when it is not known.
func (b *Backend) installedVersion(provider string) string {
	b.tools.mu.Lock()
	defer b.tools.mu.Unlock()
	return b.tools.installed[provider]
}

// toolsRead says whether any provider's program has said its version.
func (b *Backend) toolsRead() bool {
	b.tools.mu.Lock()
	defer b.tools.mu.Unlock()
	return len(b.tools.installed) > 0
}

// stampUpdate marks a running session whose program is older than the one
// installed now, with the installed version. A program an older Relay
// started, before versions were recorded, counts as older.
func (b *Backend) stampUpdate(one *Session) {
	if !one.Live || one.Ended {
		return
	}
	now := b.installedVersion(one.Provider)
	if now == "" {
		return
	}
	if one.Version != "" && now != one.Version {
		one.Update = now
	}
	if one.Version == "" && !b.Opened.IsZero() && one.startedMs < b.Opened.UnixMilli() {
		one.Update = now
	}
}

// readTools asks each installed provider's program its version, and reports
// whether any is not what was read before, and which providers replaced a
// version read before with another. A program that cannot say keeps what was
// read before.
func readTools(ctx context.Context, b *Backend) (bool, map[string]bool) {
	read := map[string]string{}
	for _, p := range catalogue {
		if !b.Launcher.Installed(p.ID) {
			continue
		}
		if version, err := b.Launcher.ToolVersion(ctx, p.ID); err == nil {
			read[p.ID] = version
		}
	}
	b.tools.mu.Lock()
	defer b.tools.mu.Unlock()
	b.tools.read = time.Now()
	if b.tools.installed == nil {
		b.tools.installed = map[string]string{}
	}
	changed, replaced := false, map[string]bool{}
	for provider, version := range read {
		if before := b.tools.installed[provider]; before != version {
			b.tools.installed[provider], changed = version, true
			if before != "" {
				replaced[provider] = true
			}
		}
	}
	return changed, replaced
}

// checkTools reads the programs' versions and, when one changed, tells the
// window which sessions run an older one, and asks a program replaced by
// another version for its models again. Each time, it moves the sessions at
// rest that the person is not using: a session left on screen moves once it
// has been off it for a while.
func checkTools(ctx context.Context, b *Backend) error {
	changed, replaced := readTools(ctx, b)
	var models error
	if len(replaced) > 0 && b.ModelReaders != nil {
		models = refreshModels(ctx, b, b.ModelReaders, replaced)
	}
	s := &Sessions{Backend: b}
	all, err := s.List(ctx)
	if err != nil {
		return errors.Join(models, err)
	}
	for _, one := range all {
		if changed && b.Emit != nil && one.Live {
			b.Emit(SessionChanged, one)
		}
		if one.Update != "" && atRest(one.Status) {
			s.moveOn(ctx, one.ID)
		}
	}
	return models
}

// WatchTools reads the providers' programs' versions when the app starts and
// every ten minutes after, until the context ends.
func WatchTools(ctx context.Context, b *Backend, failed func(error)) {
	ticker := time.NewTicker(toolsEvery)
	defer ticker.Stop()
	for {
		if err := checkTools(ctx, b); err != nil && failed != nil && ctx.Err() == nil {
			failed(err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// CheckTools reads the providers' programs' versions again, as the window
// asks when it comes to the front. Within a minute of the last reading it
// does nothing.
func (p *Providers) CheckTools(ctx context.Context) error {
	b := p.Backend
	b.tools.mu.Lock()
	due := time.Since(b.tools.read) >= toolsAgain
	b.tools.mu.Unlock()
	if !due {
		return nil
	}
	return checkTools(ctx, b)
}

// atRest says whether a program says of itself that it is idle or done.
func atRest(status string) bool {
	return status == chat.StatusIdle || status == chat.StatusDone
}

// moveOn starts a session's program again, carrying on its conversation,
// when a newer version is installed and the session is at rest: nothing
// running, nothing waiting to be answered or sent, and no background task.
// A delegation's worker whose task still runs is left for the person, as
// its program stopping would count as the task's worker exiting.
func (s *Sessions) moveOn(ctx context.Context, id string) {
	b := s.Backend
	if _, busy := b.moving.LoadOrStore(id, struct{}{}); busy {
		return
	}
	defer b.moving.Delete(id)
	if last, ok := b.moved.Load(id); ok && time.Since(last.(time.Time)) < moveAgain {
		return
	}
	one, err := s.current(ctx, id)
	if err != nil || one.Update == "" || !atRest(one.Status) || one.Parked || one.Legacy || !one.Resumable || b.inUse(one, time.Now()) {
		return
	}
	n, err := b.Store.Session(ctx, id)
	if err != nil || n.Prompt != "" {
		return
	}
	unattended := false
	if attempt, err := b.Store.WorkerAttempt(ctx, id); err == nil {
		made, err := b.Store.Task(ctx, attempt.Task)
		if err != nil || attempt.State == storage.AttemptRunning {
			return
		}
		unattended = made.Unattended
	} else if !errors.Is(err, storage.ErrNotFound) {
		return
	}
	shown, err := b.hostShows(ctx, id)
	if err != nil || !atRest(shown.State.Status) || shown.State.Background || (shown.Around != nil && (len(shown.Around.Tasks) > 0 || len(shown.Around.Queue) > 0)) {
		return
	}
	client, err := terminal.Dial(ctx, b.Socket)
	if err != nil {
		return
	}
	defer client.Close()
	// Asked once more just before: a message may have been sent meanwhile.
	t, err := client.Get(ctx, one.Terminal)
	if err != nil || !t.Live() || t.Status == nil || !atRest(t.Status.State) {
		return
	}
	// The session's host keeps each change of mode. One an earlier Relay
	// started does not, so what it shows is kept before it goes. An unattended
	// session's mode is not its own.
	if shown.Modes != nil && !unattended {
		if mode := session.Again(n, *shown.Modes); mode != n.Mode || n.Unkept {
			if _, err := b.Store.KeepSettings(ctx, id, mode, n.Model, n.Effort); err != nil {
				return
			}
		}
	}
	b.moved.Store(id, time.Now())
	if _, err := client.Kill(ctx, one.Terminal); err != nil && !terminal.IsKind(err, terminal.KindNotFound) {
		return
	}
	// A program that could not be started again shows as not running, with
	// Resume, as after any exit.
	_ = b.Launcher.Resume(ctx, id)
	_, _ = s.tell(ctx, id)
}
