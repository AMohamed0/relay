package app

import (
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// The window's first size, and the smallest a saved one may be. The
// minimum matches the window's own limit.
const (
	defaultWidth  = 1440
	defaultHeight = 900
	minWidth      = 720
	minHeight     = 480
	// maxSide keeps a damaged file from asking for a window no screen holds.
	maxSide = 20000
	// onScreenSide is how much of the frame must show on a screen to count as on it.
	onScreenSide = 100
	// placementDelay waits for a drag or resize to settle before the place is saved.
	placementDelay = 500 * time.Millisecond
)

const windowFile = "window.json"

// frame is where the window was, in points.
type frame struct {
	X      int `json:"x"`
	Y      int `json:"y"`
	Width  int `json:"width"`
	Height int `json:"height"`
}

// plausible says whether a frame can be a real window. It is not a check
// that the frame is on a screen: see onScreen.
func (f frame) plausible() bool {
	return f.Width >= minWidth && f.Height >= minHeight && f.Width <= maxSide && f.Height <= maxSide
}

// loadFrame reads the saved frame. A missing, unreadable or implausible file
// reports false, and the window opens at its default size.
func loadFrame(support string) (frame, bool) {
	data, err := os.ReadFile(filepath.Join(support, windowFile))
	if err != nil {
		return frame{}, false
	}
	var f frame
	if json.Unmarshal(data, &f) != nil || !f.plausible() {
		return frame{}, false
	}
	return f, true
}

// saveFrame writes the frame atomically, so a crash mid-write keeps the old one.
func saveFrame(support string, f frame) error {
	data, err := json.Marshal(f)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(support, ".window-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), filepath.Join(support, windowFile))
}

// onScreen says whether enough of the frame is on one screen to reach it.
func onScreen(f frame, screens []*application.Screen) bool {
	for _, s := range screens {
		if s == nil {
			continue
		}
		b := s.Bounds
		w := min(f.X+f.Width, b.X+b.Width) - max(f.X, b.X)
		h := min(f.Y+f.Height, b.Y+b.Height) - max(f.Y, b.Y)
		if w >= onScreenSide && h >= onScreenSide {
			return true
		}
	}
	return false
}

// placement saves where the window is after it moves or resizes, once the
// changes settle, and again when Relay quits.
type placement struct {
	support string
	window  *application.WebviewWindow

	mu    sync.Mutex
	timer *time.Timer
}

// changed is called on every move or resize. It only arms a timer, so the
// window's own event thread is never kept waiting.
func (p *placement) changed() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.timer != nil {
		p.timer.Stop()
	}
	p.timer = time.AfterFunc(placementDelay, p.save)
}

// flush saves now, for quitting with a change still waiting to be saved.
func (p *placement) flush() {
	p.mu.Lock()
	if p.timer != nil {
		p.timer.Stop()
		p.timer = nil
	}
	p.mu.Unlock()
	p.save()
}

func (p *placement) save() {
	// Bounds asks the main thread, so no lock is held while it runs.
	b := p.window.Bounds()
	f := frame{X: b.X, Y: b.Y, Width: b.Width, Height: b.Height}
	if !f.plausible() {
		return
	}
	if err := saveFrame(p.support, f); err != nil {
		log.Printf("saving the window place: %v", err)
	}
}
