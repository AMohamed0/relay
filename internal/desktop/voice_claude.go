package desktop

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/AMohamed0/relay/internal/integration"
	"github.com/AMohamed0/relay/internal/providers/claude"
)

// The two that can listen, as the window names them.
const (
	voiceClaude = "claude"
	voiceApple  = "apple"
)

// deafFor is how long Apple's dictation is used without trying Claude Code's
// again, once that could not listen.
const deafFor = 5 * time.Minute

// mostFolders is how many folders are tried for one that Claude Code trusts.
const mostFolders = 4

// claudeFirst has Claude Code listen, and macOS when Claude Code cannot or
// the person chose so. It says which of the two it is, and why.
type claudeFirst struct {
	apple voiceBackend
	// wanted reports whether Claude Code is installed and chosen.
	wanted func() bool
	// permit asks for the microphone, and says what is wrong when it is refused.
	permit func() string
	listen func(ctx context.Context, dir, locale string, stop <-chan struct{}, hear func(claude.Heard)) (string, error)

	mu      sync.Mutex
	current *hearing
	// trusted is a folder Claude Code listened in before.
	trusted string
	deaf    time.Time
	why     string
}

// hearing is one dictation.
type hearing struct {
	token   int
	stop    chan struct{}
	stopped bool
	// apple means macOS has taken it over.
	apple bool
}

func (c *claudeFirst) available() bool { return c.apple.available() }

func (c *claudeFirst) start(ask voiceAsk, emit func(voiceUpdate)) error {
	h := &hearing{token: ask.token, stop: make(chan struct{})}
	c.mu.Lock()
	c.current = h
	c.mu.Unlock()
	if !c.wanted() {
		return c.hand(h, ask, emit, "")
	}
	go c.run(h, ask, emit)
	return nil
}

func (c *claudeFirst) run(h *hearing, ask voiceAsk, emit func(voiceUpdate)) {
	tell := func(u voiceUpdate) {
		u.token, u.by = ask.token, voiceClaude
		emit(u)
	}
	apple := func(why string) {
		if err := c.hand(h, ask, emit, why); err != nil {
			tell(voiceUpdate{kind: voiceError, text: err.Error()})
		}
	}
	if refused := c.permit(); refused != "" {
		tell(voiceUpdate{kind: voiceError, text: refused})
		return
	}
	c.mu.Lock()
	folders, deaf, why := ask.folders, time.Now().Before(c.deaf), c.why
	if c.trusted != "" {
		// The session's own folder comes first: Claude Code listens for its name.
		folders = slices.Insert(slices.Clone(folders), min(1, len(folders)), c.trusted)
	}
	c.mu.Unlock()
	if deaf {
		apple(why)
		return
	}
	tried := map[string]bool{}
	for _, dir := range folders {
		if tried[dir] || len(tried) == mostFolders {
			continue
		}
		tried[dir] = true
		ready := false
		words, err := c.listen(context.Background(), dir, ask.locale, h.stop, func(heard claude.Heard) {
			if !ready {
				ready = true
				c.mu.Lock()
				c.trusted = dir
				c.mu.Unlock()
				tell(voiceUpdate{kind: voiceReady})
			}
			tell(voiceUpdate{kind: voiceInterim, text: heard.Words, level: heard.Level})
		})
		var cannot claude.Deaf
		switch {
		case errors.Is(err, claude.ErrUntrusted):
			continue
		case errors.As(err, &cannot):
			c.mu.Lock()
			c.deaf, c.why = time.Now().Add(deafFor), cannot.Why
			c.mu.Unlock()
			apple(cannot.Why)
		case err != nil:
			tell(voiceUpdate{kind: voiceError, words: words, text: err.Error()})
		case ready:
			tell(voiceUpdate{kind: voiceFinal, text: words})
			tell(voiceUpdate{kind: voiceDone})
		default:
			tell(voiceUpdate{kind: voiceDone})
		}
		return
	}
	apple("Claude Code trusts none of your Relay folders yet. Open one in Claude Code once to dictate with it.")
}

// hand has macOS listen instead.
func (c *claudeFirst) hand(h *hearing, ask voiceAsk, emit func(voiceUpdate), why string) error {
	c.mu.Lock()
	stopped := h.stopped
	h.apple = !stopped
	c.mu.Unlock()
	if stopped {
		emit(voiceUpdate{token: ask.token, kind: voiceDone})
		return nil
	}
	return c.apple.start(ask, func(u voiceUpdate) {
		u.by, u.note = voiceApple, why
		emit(u)
	})
}

func (c *claudeFirst) stop(token int) {
	c.mu.Lock()
	h := c.current
	if h == nil || h.token != token || h.stopped {
		c.mu.Unlock()
		return
	}
	h.stopped = true
	close(h.stop)
	apple := h.apple
	c.mu.Unlock()
	if apple {
		c.apple.stop(token)
	}
}

// listenClaude is claudeFirst with the installed Claude Code.
func (b *Backend) listenClaude(apple voiceBackend) voiceBackend {
	program := func() (string, error) {
		if b == nil || b.Launcher == nil || b.Launcher.Executable == nil {
			return "", errors.New("Claude Code is not installed.")
		}
		return b.Launcher.Executable("claude")
	}
	return &claudeFirst{apple: apple, permit: microphone,
		wanted: func() bool {
			_, err := program()
			return err == nil && b.Preferences.Current().Dictation != integration.DictationApple
		},
		listen: func(ctx context.Context, dir, locale string, stop <-chan struct{}, hear func(claude.Heard)) (string, error) {
			executable, err := program()
			if err != nil {
				return "", claude.Deaf{Why: "Claude Code is not installed."}
			}
			return claude.Dictation{Executable: executable, Dir: dir, Locale: locale}.Listen(ctx, stop, hear)
		}}
}

// voiceFolders are where Claude Code may be started to listen: the folder of
// the session or workspace that is spoken to, and then the others the person
// trusts.
func (b *Backend) voiceFolders(ctx context.Context, workspace, session string) []string {
	if b == nil || b.Store == nil {
		return nil
	}
	var folders []string
	if workspace != "" || session != "" {
		if dir, err := b.composerRoot(ctx, workspace, session); err == nil {
			folders = append(folders, dir)
		}
	}
	all, _ := b.Store.Workspaces(ctx)
	for _, w := range all {
		if w.Trusted {
			folders = append(folders, w.Path)
		}
	}
	return folders
}
