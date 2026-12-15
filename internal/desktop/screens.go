package desktop

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"sync"
	"time"

	"github.com/AMohamed0/relay/internal/storage"
	"github.com/AMohamed0/relay/internal/terminal"
)

// Paint is the next bytes for one view of a session's terminal.
type Paint struct {
	View string `json:"view"`
	// Data is what the program printed, exactly as it printed it.
	Data []byte `json:"data"`
}

// behind is how many painted bytes the window may leave unshown before a
// view stops reading. The core then holds the rest back for that view alone.
const behind = 512 * 1024

const (
	// paintInterval is the longest painted bytes wait before the window gets them.
	paintInterval = 16 * time.Millisecond
	// paintLimit sends a batch at once when it reaches this size.
	paintLimit = 64 << 10
)

// coalesce gathers chunks into batches. A batch goes to emit once it has
// reached limit bytes, once every interval since its first chunk, or when
// chunks closes. It stops when emit returns false.
func coalesce(chunks <-chan []byte, every time.Duration, limit int, emit func([]byte) bool) {
	var batch []byte
	var timer *time.Timer
	var tick <-chan time.Time
	flush := func() bool {
		if timer != nil {
			timer.Stop()
			timer, tick = nil, nil
		}
		if len(batch) == 0 {
			return true
		}
		data := batch
		batch = nil
		return emit(data)
	}
	for {
		select {
		case chunk, open := <-chunks:
			if !open {
				flush()
				return
			}
			if timer == nil {
				timer = time.NewTimer(every)
				tick = timer.C
			}
			batch = append(batch, chunk...)
			if len(batch) >= limit && !flush() {
				return
			}
		case <-tick:
			timer, tick = nil, nil
			if !flush() {
				return
			}
		}
	}
}

// scrollback is how many earlier lines a view paints when it opens.
const scrollback = 5000

// Screens shows sessions' terminals in the window and carries typing back.
// Closing a view never stops a program.
type Screens struct {
	Backend *Backend

	mu    sync.Mutex
	views map[string]*screen
}

type screen struct {
	view *terminal.View
	// session is the Relay session the view shows.
	session string
	// unshown counts bytes sent to the window that it has not shown yet.
	unshown int
	caught  *sync.Cond
	closed  bool
}

// Open starts a view of a session's terminal at the given size in cells and
// returns the view's ID. Paint events for that ID follow at once, starting
// with the screen as it is.
func (s *Screens) Open(ctx context.Context, session string, cols, rows int) (string, error) {
	now, err := (&Sessions{Backend: s.Backend}).current(ctx, session)
	if err != nil {
		return "", err
	}
	if !now.Live {
		return "", errors.New("this session's program is not running")
	}
	view, err := terminal.Attach(ctx, s.Backend.Socket, now.Terminal, terminal.ViewOptions{Cols: cols, Rows: rows, History: scrollback})
	if err != nil {
		return "", err
	}
	var random [8]byte
	if _, err := rand.Read(random[:]); err != nil {
		view.Close()
		return "", err
	}
	id := hex.EncodeToString(random[:])
	one := &screen{view: view, session: session}
	s.mu.Lock()
	one.caught = sync.NewCond(&s.mu)
	if s.views == nil {
		s.views = map[string]*screen{}
	}
	s.views[id] = one
	s.mu.Unlock()
	go s.paint(id, one)
	return id, nil
}

// paint carries the terminal's bytes to the window until the view ends.
// Bytes are gathered into larger events, so a busy program costs the window
// a few events a frame rather than one per write.
func (s *Screens) paint(id string, one *screen) {
	chunks := make(chan []byte)
	stop := make(chan struct{})
	go func() {
		defer close(chunks)
		for {
			chunk, err := one.view.Next()
			if err != nil {
				return
			}
			select {
			case chunks <- chunk:
			case <-stop:
				return
			}
		}
	}()
	coalesce(chunks, paintInterval, paintLimit, func(data []byte) bool {
		// Only bytes already sent can hold the core back, and the window
		// acknowledges those without waiting for this batch.
		s.mu.Lock()
		for one.unshown > behind && !one.closed {
			one.caught.Wait()
		}
		closed := one.closed
		one.unshown += len(data)
		s.mu.Unlock()
		if closed {
			return false
		}
		s.Backend.Emit(ScreenPainted, Paint{View: id, Data: data})
		return true
	})
	close(stop)
	one.view.Close()
	s.mu.Lock()
	wasOpen := !one.closed
	one.closed = true
	delete(s.views, id)
	s.mu.Unlock()
	if wasOpen {
		// The window did not close this view, so it is told that it ended.
		s.Backend.Emit(ScreenEnded, id)
	}
}

// Shown says the window has put that many painted bytes on screen.
func (s *Screens) Shown(view string, bytes int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if one := s.views[view]; one != nil && bytes > 0 {
		one.unshown = max(one.unshown-bytes, 0)
		one.caught.Broadcast()
	}
}

// ErrParked means the session handed its work to another, which is now the
// only one that writes in the folder.
var ErrParked = errors.New("This session is parked: its work was handed to another session. Bring the work back before typing here.")

// Type sends what the person typed to the program, key for key. A parked
// session takes none: its screen can be read, and its program is not told to
// carry on beside the session that holds the work now.
func (s *Screens) Type(ctx context.Context, view string, keys []byte) error {
	one, err := s.find(view)
	if err != nil {
		return err
	}
	if w, err := s.Backend.Store.Work(ctx, one.session); err == nil && w.Holder != "" && w.Holder != one.session {
		return ErrParked
	} else if err != nil && !errors.Is(err, storage.ErrNotFound) {
		return err
	}
	return one.view.Type(keys)
}

// Resize tells the program its screen changed size.
func (s *Screens) Resize(view string, cols, rows int) error {
	one, err := s.find(view)
	if err != nil {
		return err
	}
	return one.view.Resize(cols, rows)
}

// Focus says whether this view has the person's attention.
func (s *Screens) Focus(view string, focused bool) error {
	one, err := s.find(view)
	if err != nil {
		return err
	}
	return one.view.Focus(focused)
}

// Close ends a view. The session's program keeps running.
func (s *Screens) Close(view string) {
	s.mu.Lock()
	one := s.views[view]
	if one != nil {
		one.closed = true
		one.caught.Broadcast()
	}
	s.mu.Unlock()
	if one != nil {
		one.view.Close()
	}
}

// ServiceShutdown closes every view when the app quits. The programs stay.
func (s *Screens) ServiceShutdown() error {
	s.mu.Lock()
	open := make([]string, 0, len(s.views))
	for id := range s.views {
		open = append(open, id)
	}
	s.mu.Unlock()
	for _, id := range open {
		s.Close(id)
	}
	return nil
}

func (s *Screens) find(view string) (*screen, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	one := s.views[view]
	if one == nil || one.closed {
		return nil, errors.New("that view is closed")
	}
	return one, nil
}
