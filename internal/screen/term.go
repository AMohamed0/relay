package screen

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/creack/pty"
)

// Program is a provider's CLI and how to start it.
type Program struct {
	Path string
	Args []string
	Dir  string
	Env  []string
	// Cols and Rows are the size of the terminal it is given. Zero means a
	// size that leaves most screens whole.
	Cols, Rows int
}

// The usual size of the terminal. It is tall, so that a long list needs
// little scrolling, and wide enough that descriptions are not cut.
const (
	usualCols = 120
	usualRows = 50
)

// Term is a program running in a terminal nobody sees. What it prints goes to
// a screen in memory and nowhere else: it is never logged or stored.
type Term struct {
	cmd *exec.Cmd
	tty *os.File

	mu     sync.Mutex
	screen *vt
	spoke  time.Time
	// writing keeps keys and answers from mixing.
	writing sync.Mutex
	// answers are what the terminal says back to the program, in order.
	answers chan string
	changed chan struct{}
	done    chan struct{}
	gone    error
	closing sync.Once
}

// Start runs a program in a hidden terminal.
func Start(p Program) (*Term, error) {
	if p.Cols == 0 {
		p.Cols = usualCols
	}
	if p.Rows == 0 {
		p.Rows = usualRows
	}
	t := &Term{answers: make(chan string, 64), changed: make(chan struct{}, 1), done: make(chan struct{}), spoke: time.Now()}
	t.screen = newVT(p.Cols, p.Rows, func(text string) {
		// Never waited for: the program may not read before it is read.
		select {
		case t.answers <- text:
		default:
		}
	})
	t.cmd = exec.Command(p.Path, p.Args...)
	t.cmd.Dir, t.cmd.Env = p.Dir, environment(p.Env)
	tty, err := pty.StartWithSize(t.cmd, &pty.Winsize{Cols: uint16(p.Cols), Rows: uint16(p.Rows)})
	if err != nil {
		return nil, fmt.Errorf("screen: %w", err)
	}
	t.tty = tty
	go t.read()
	go func() {
		for {
			select {
			case text := <-t.answers:
				_ = t.write(text)
			case <-t.done:
				return
			}
		}
	}()
	return t, nil
}

// environment is what the program runs with. It is told of a plain terminal,
// and not of the one Relay's own core runs in: a hook of the person's that
// reports to that core would report this program as the session.
func environment(from []string) []string {
	if from == nil {
		from = os.Environ()
	}
	env := make([]string, 0, len(from)+1)
	for _, one := range from {
		name, _, _ := strings.Cut(one, "=")
		switch {
		case name == "EDITOR", name == "VISUAL", name == "TERM", name == "COLORTERM", name == "TMUX", name == "TERM_PROGRAM", name == "TERM_PROGRAM_VERSION",
			strings.HasPrefix(name, "HERDR_"), strings.HasPrefix(name, "RELAY_"):
		default:
			env = append(env, one)
		}
	}
	if runtime.GOOS == "darwin" {
		// An editor that runs in a terminal would open where nobody sees it.
		env = append(env, "EDITOR=/usr/bin/open -t")
	}
	return append(env, "TERM=xterm-256color")
}

// read keeps the screen up to date until the program has gone.
func (t *Term) read() {
	buffer := make([]byte, 64<<10)
	for {
		n, err := t.tty.Read(buffer)
		if n > 0 {
			t.mu.Lock()
			t.screen.write(buffer[:n])
			t.spoke = time.Now()
			t.mu.Unlock()
			select {
			case t.changed <- struct{}{}:
			default:
			}
		}
		if err != nil {
			break
		}
	}
	t.gone = t.cmd.Wait()
	_ = t.tty.Close()
	close(t.done)
}

// PID is the program's process.
func (t *Term) PID() int { return t.cmd.Process.Pid }

// Done is closed when the program has gone.
func (t *Term) Done() <-chan struct{} { return t.done }

// Failed reports whether the program, once it has gone, ended with an error.
func (t *Term) Failed() bool {
	<-t.done
	return t.gone != nil
}

// Changed is told that the screen may have changed. Changes that come close
// together are told once.
func (t *Term) Changed() <-chan struct{} { return t.changed }

// errGone is what a key pressed too late is answered with.
var errGone = errors.New("the provider's command screen has closed")

// Press sends keys as the terminal would.
func (t *Term) Press(keys string) error {
	select {
	case <-t.done:
		return errGone
	default:
	}
	// What the program makes of the keys is waited for from now.
	t.mu.Lock()
	t.spoke = time.Now()
	t.mu.Unlock()
	return t.write(keys)
}

func (t *Term) write(text string) error {
	t.writing.Lock()
	defer t.writing.Unlock()
	if _, err := t.tty.WriteString(text); err != nil {
		return errGone
	}
	return nil
}

// Settle waits until the program has printed nothing for a while and is not
// in the middle of a frame, and returns what is on the screen then. A program
// that keeps printing is not waited for longer than most.
func (t *Term) Settle(still, most time.Duration) Frame {
	end := time.Now().Add(most)
	for {
		t.mu.Lock()
		wait := still - time.Since(t.spoke)
		syncing := t.screen.held != nil
		t.mu.Unlock()
		if wait <= 0 && syncing {
			wait = still
		}
		if left := time.Until(end); wait <= 0 || left <= 0 {
			return t.Frame()
		} else if wait > left {
			wait = left
		}
		select {
		case <-t.done:
			return t.Frame()
		case <-time.After(wait):
		}
	}
}

// frameTime is how long a program may take to draw a frame. One that ended in
// the middle of it would otherwise leave its old screen up for good.
const frameTime = time.Second

// Frame is what is on the screen now, never a frame half drawn.
func (t *Term) Frame() Frame {
	t.mu.Lock()
	defer t.mu.Unlock()
	if held := t.screen.held; held != nil && time.Since(t.screen.heldAt) < frameTime {
		return *held
	}
	return t.screen.frame()
}

// leaveTime is how long a program is given to go by itself.
const leaveTime = 2 * time.Second

// Close ends the program and everything it started, and waits until it has gone.
func (t *Term) Close() {
	t.closing.Do(func() {
		// The program leads a process group of its own.
		group := -t.cmd.Process.Pid
		_ = syscall.Kill(group, syscall.SIGTERM)
		select {
		case <-t.done:
		case <-time.After(leaveTime):
			_ = syscall.Kill(group, syscall.SIGKILL)
		}
	})
	<-t.done
}

// Frame is one picture of the screen.
type Frame struct {
	Rows []Row `json:"rows"`
	// X and Y are where the cursor is. Shown is false when it is hidden.
	X, Y  int
	Shown bool
}

// Row is one line of a frame.
type Row struct{ cells []cell }

func (v *vt) frame() Frame {
	f := Frame{X: v.x, Y: v.y, Shown: !v.hidden, Rows: make([]Row, v.rows)}
	for i, line := range v.cells {
		// Most of a tall screen is empty.
		end := len(line)
		for end > 0 && line[end-1] == blank {
			end--
		}
		f.Rows[i].cells = append([]cell(nil), line[:end]...)
	}
	return f
}

// Text is the line without the spaces that end it.
func (r Row) Text() string {
	var b strings.Builder
	for _, c := range r.cells {
		b.WriteString(c.text)
	}
	return strings.TrimRight(b.String(), " ")
}

// Faint reports whether all that is written from a column on is drawn faint.
func (r Row) Faint(from int) bool {
	faint := false
	for _, c := range r.cells[min(from, len(r.cells)):] {
		if strings.Trim(c.text, " \u00a0") == "" {
			continue
		}
		if !c.Dim {
			return false
		}
		faint = true
	}
	return faint
}

// Text is the whole frame, without the empty lines that end it.
func (f Frame) Text() string {
	lines := make([]string, len(f.Rows))
	for i, row := range f.Rows {
		lines[i] = row.Text()
	}
	return strings.TrimRight(strings.Join(lines, "\n"), "\n")
}
