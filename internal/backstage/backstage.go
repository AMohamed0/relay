// Package backstage runs the commands that only a provider's own program
// has. The program runs in a terminal nobody sees, on the same conversation,
// and what it shows is told as panels and items for Relay's window to draw.
//
// It is started when it is first needed and let go when it is not used. A
// key goes to it for one reason only: the person clicked something.
package backstage

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/AMohamed0/relay/internal/chat"
	"github.com/AMohamed0/relay/internal/screen"
)

// Stage runs one session's hidden program.
type Stage struct {
	// Name is the provider's program as the person knows it.
	Name string
	// Open starts the program. done is called once it has gone.
	Open   func() (term *screen.Term, done func(), err error)
	Manner screen.Manner
	// Acting is told whether a command the person picked is open. Nil means
	// nobody has to know.
	Acting func(bool)
	To     chat.Sink
	// Provider and Version say whose menu this is, and of which version.
	Provider string
	Version  func() string
	// Menu is the menu as it was last known. It is read again as the program
	// runs, and Listed is told when it is not the same any more.
	Menu   chat.Menu
	Listed func()
	// Lesson starts a program of its own to read the menu from, for one that
	// does not list its commands the way Open starts it. Nil means the menu is
	// read from the program that runs the commands.
	Lesson       func() (*screen.Term, error)
	LessonManner screen.Manner
	// Ours reports a command Relay carries out itself. Outside are those it
	// has in a form of its own, which are not offered. Every other command the
	// program lists, now or in a later version, runs in the program.
	Ours    func(name string) bool
	Outside []string
	// Keep reports a command that belongs in the menu that is kept for this
	// version. Nil keeps all.
	Keep func(name string) bool
	// Check looks at a version Relay has not met before and says what no longer
	// works with it, or nothing. Nil means there is nothing to look at.
	Check func() string
	// Closed is told when a command is over, however it ended.
	Closed func()
	// Kind sets the lines this stage puts in the conversation apart from those
	// of another.
	Kind string
	// Idle is how long an unused program is kept. Zero means idleTime.
	Idle time.Duration

	// known guards Menu, which is asked for from within the callbacks.
	known sync.Mutex
	mu    sync.Mutex
	run   *start
	panel chat.Panel
	// asked counts the commands, so that what comes of one that was closed
	// is not taken for the next one's.
	asked int
	// chose is the last thing picked in the open command, and told whether
	// the program said anything about it.
	chose string
	told  bool
	// acting and idling end what the last command allowed, and the program.
	acting, idling *time.Timer
	items          int
	over           bool
	// learning is true while a program is read for its menu only.
	learning bool
	// running are the programs that have not gone yet.
	running sync.WaitGroup
}

// start is one start of the program.
type start struct {
	desk *screen.Desk
	term *screen.Term
	// up is closed when the program is ready, or could not be.
	up   chan struct{}
	err  error
	done func()
	// leaving means Relay closed it.
	leaving bool
	// halt stops reading the menu, which a command does not wait for.
	halt context.CancelFunc
}

const (
	// startTime is how long the program may take to be ready.
	startTime = 20 * time.Second
	idleTime  = 3 * time.Minute
	// actTime is how long after a command what it set off may still arrive.
	actTime = 5 * time.Second
)

var errOver = errors.New("this session is closing")

// Warm starts the program if it is not running.
func (s *Stage) Warm() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.begin()
	s.idle()
}

// begin returns the running program, or starts one. The lock is held.
func (s *Stage) begin() *start {
	if s.run != nil {
		return s.run
	}
	r := &start{up: make(chan struct{}), done: func() {}}
	if s.over {
		r.err = errOver
		close(r.up)
		return r
	}
	s.run = r
	go s.bring(r)
	return r
}

// bring starts a program and waits until it takes commands. What it asks
// first, such as whether a folder is trusted, is the person's to answer.
func (s *Stage) bring(r *start) {
	defer close(r.up)
	term, done, err := s.Open()
	if err != nil {
		r.err = err
		s.mu.Lock()
		s.drop(r)
		s.mu.Unlock()
		s.unread(err)
		return
	}
	s.mu.Lock()
	r.term, r.done = term, done
	r.desk = screen.NewDesk(term, s.Manner, hears{s, r})
	leaving := r.leaving
	s.mu.Unlock()
	s.running.Go(func() { s.watch(r) })
	if leaving {
		term.Close()
	}
	for {
		page, err := r.desk.Ready(startTime)
		if err != nil {
			r.err = err
			s.mu.Lock()
			leaving := r.leaving
			s.mu.Unlock()
			term.Close()
			if !leaving {
				s.unread(err)
			}
			return
		}
		if page == nil {
			break
		}
		s.mu.Lock()
		if s.panel.Command != "" && s.panel.Page == nil {
			s.show(chat.Panel{Command: s.panel.Command, Page: page})
		}
		s.mu.Unlock()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.panel.Command == "" && s.Lesson == nil {
		s.read(r)
	}
}

// drop forgets a program that has gone. The lock is held.
func (s *Stage) drop(r *start) {
	if s.run == r {
		s.run = nil
	}
}

// watch tidies up once the program has gone, however it went.
func (s *Stage) watch(r *start) {
	<-r.term.Done()
	r.done()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.drop(r)
	if s.panel.Command == "" || r.leaving {
		return
	}
	select {
	case <-r.up:
		// It went in the middle of a command. Some end the program.
		// What it said as it went is all there is to tell, unless the screen
		// that was open is still what it shows.
		text := last(r.term.Frame().Text())
		if s.panel.Page != nil {
			text = ""
		}
		if r.term.Failed() || text == "" {
			s.say(s.Name+" closed while "+s.panel.Command+" was open. "+text, true)
		} else {
			s.say(text, false)
		}
		s.end()
	default:
	}
}

// last is what stands at the end of a screen, which is where a program that
// ends says why.
func last(text string) string {
	parts := strings.Split(strings.TrimSpace(text), "\n\n")
	lines := strings.Split(strings.TrimSpace(parts[len(parts)-1]), "\n")
	return strings.TrimSpace(strings.Join(lines[max(len(lines)-2, 0):], " "))
}

// Run carries out a command the person picked, as if they had typed it in
// the provider's own program. What comes of it is told as it comes.
func (s *Stage) Run(command string) {
	s.mu.Lock()
	s.asked++
	asked := s.asked
	s.chose, s.told = "", false
	s.show(chat.Panel{Command: command, Waiting: true})
	r := s.begin()
	if r.halt != nil {
		r.halt()
	}
	s.act()
	s.mu.Unlock()
	go func() {
		<-r.up
		err := r.err
		if err == nil {
			// Whatever the last command left open gives way to this one.
			r.desk.Leave(func() bool { return true })
			err = r.desk.Run(asked, command)
		}
		if err == nil {
			return
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.asked == asked && s.panel.Command != "" {
			s.say(command+" did not run: "+err.Error(), true)
			s.end()
		}
	}()
}

// Hold shows a command the person picked that cannot run yet, and why. Run
// follows once it can. Closing it before that ends it.
func (s *Stage) Hold(command, why string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.asked++
	s.show(chat.Panel{Command: command, Waiting: true, Note: why})
}

// Busy reports whether a command is open.
func (s *Stage) Busy() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.panel.Command != ""
}

// act lets the program change things, for as long as a command is open. The
// lock is held.
func (s *Stage) act() {
	if s.acting != nil {
		s.acting.Stop()
	}
	if s.idling != nil {
		s.idling.Stop()
	}
	if s.Acting != nil {
		s.Acting(true)
	}
}

// end closes the panel. The lock is held.
func (s *Stage) end() {
	s.show(chat.Panel{})
	if s.acting != nil {
		s.acting.Stop()
	}
	asked := s.asked
	s.acting = time.AfterFunc(actTime, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.asked == asked && s.panel.Command == "" && s.Acting != nil {
			s.Acting(false)
		}
	})
	s.idle()
	if s.Closed != nil {
		s.Closed()
	}
}

// idle lets the program go once nobody has used it for a while. The lock is held.
func (s *Stage) idle() {
	if s.idling != nil {
		s.idling.Stop()
	}
	asked := s.asked
	s.idling = time.AfterFunc(cmp.Or(s.Idle, idleTime), func() {
		s.mu.Lock()
		r := s.run
		if r == nil || s.asked != asked || s.panel.Command != "" {
			s.mu.Unlock()
			return
		}
		s.leave(r)
		s.mu.Unlock()
	})
}

// leave ends the program. The lock is held.
func (s *Stage) leave(r *start) {
	s.drop(r)
	r.leaving = true
	if r.term != nil {
		go r.term.Close()
	}
}

// Close ends the program for good, and returns when it has gone.
func (s *Stage) Close() {
	s.mu.Lock()
	s.over = true
	r := s.run
	if r != nil {
		s.leave(r)
	}
	s.mu.Unlock()
	if r != nil {
		<-r.up
	}
	s.running.Wait()
}

// Quit ends the program and returns when it has gone. It is started again
// when it is next needed.
func (s *Stage) Quit() {
	s.Close()
	s.mu.Lock()
	s.over = false
	s.mu.Unlock()
}

// Press passes on what the person clicked.
func (s *Stage) Press(p chat.Press) error {
	s.mu.Lock()
	r, open := s.run, s.panel.Command != ""
	if p.Kind == chat.PressClose {
		if open {
			s.asked++
			s.end()
			if r != nil {
				go s.back(r, s.asked)
			}
		}
		s.mu.Unlock()
		return nil
	}
	if !open || r == nil || r.desk == nil {
		s.mu.Unlock()
		return screen.ErrChanged
	}
	asked, before := s.asked, s.chose
	if p.Kind == chat.PressPick {
		s.chose = p.Name
	}
	s.mu.Unlock()
	switch p.Kind {
	case chat.PressPick:
		err := r.desk.Pick(p.Page, p.Name, p.Place)
		if err != nil {
			s.mu.Lock()
			if s.asked == asked {
				s.chose = before
			}
			s.mu.Unlock()
		}
		return err
	case chat.PressTab:
		return r.desk.Turn(p.Page, p.Name)
	case chat.PressKey:
		return r.desk.Key(p.Page, p.Name, p.Text, p.Place)
	case chat.PressWrite:
		return r.desk.Write(p.Page, p.Text, p.Enter)
	}
	return errors.New("unknown press")
}

// back brings the program to its message box after the person closed the
// panel. One that does not get there is ended, so that nothing stays open
// where nobody sees it.
func (s *Stage) back(r *start, asked int) {
	select {
	case <-r.up:
		if r.err != nil || r.desk.Leave(func() bool {
			s.mu.Lock()
			defer s.mu.Unlock()
			return s.asked == asked
		}) {
			return
		}
	default:
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.run == r && s.panel.Command == "" {
		s.leave(r)
	}
}

// show tells the window the panel. The lock is held.
func (s *Stage) show(panel chat.Panel) {
	if panel.Command == "" && s.panel.Command == "" {
		return
	}
	s.panel = panel
	chat.PublishPanel(s.To, panel)
}

// say puts a line in the conversation. The lock is held.
func (s *Stage) say(text string, warn bool) {
	s.told = true
	s.put(chat.Item{Kind: chat.KindNotice, Text: strings.TrimSpace(text), Warn: warn})
}

func (s *Stage) put(item chat.Item) {
	s.items++
	item.ID, item.Done = "command:"+s.Kind+strconv.Itoa(s.items), true
	s.To.Put(item)
}

// hears takes what comes of a command from one start of the program.
type hears struct {
	*Stage
	from *start
}

// current reports whether what comes is about the last command the person
// ran. What the program asks before it is ready counts as well. The lock is
// held.
func (h hears) current(run int) bool {
	if h.run != h.from {
		return false
	}
	select {
	case <-h.from.up:
		return run == h.asked
	default:
		return true
	}
}

func (h hears) Show(run int, page screen.Page) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.current(run) {
		return
	}
	if h.panel.Command == "" {
		// Nobody asked for it, and nobody would see it.
		select {
		case <-h.from.up:
			h.leave(h.from)
		default:
		}
		return
	}
	h.show(chat.Panel{Command: h.panel.Command, Page: &page})
}

// linesInChat is how much a command may say to be a line of the
// conversation. More than that is shown as a card.
const linesInChat = 2

func (h hears) Said(run int, all []screen.Said) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.run != h.from {
		return
	}
	for _, one := range joined(all) {
		h.told = h.told || h.current(run)
		if len(one.Lines) <= linesInChat {
			h.put(chat.Item{Kind: chat.KindNotice, Text: plain(one.Text()), Warn: one.Warn})
			continue
		}
		title := h.panel.Command
		if title == "" {
			title = h.Name
		}
		h.put(chat.Item{Kind: chat.KindCard, Card: &chat.Card{Title: title, Lines: one.Lines, Sections: []chat.Section{}}})
	}
}

// joined makes one report of several parts when one of them is more than a line
// of the conversation: the others are its heading and what stands under it.
func joined(all []screen.Said) []screen.Said {
	long := func(one screen.Said) bool { return len(one.Lines) > linesInChat }
	if len(all) < 2 || !slices.ContainsFunc(all, long) || slices.ContainsFunc(all, func(one screen.Said) bool { return one.Warn }) {
		return all
	}
	var whole screen.Said
	for i, one := range all {
		if i > 0 {
			whole.Lines = append(whole.Lines, screen.Line{{}})
		}
		whole.Lines = append(whole.Lines, one.Lines...)
	}
	return []screen.Said{whole}
}

// plain is what a program said without the mark it begins its lines with.
func plain(text string) string {
	words := strings.Fields(text)
	if len(words) > 1 && !strings.ContainsFunc(words[0], func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '/' }) {
		words = words[1:]
	}
	return strings.Join(words, " ")
}

func (h hears) Over(run int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.current(run) || run == 0 || h.panel.Command == "" {
		return
	}
	select {
	case <-h.from.term.Done():
		// The program is gone, which watch tells of.
		return
	default:
	}
	if !h.told && h.chose != "" {
		h.put(chat.Item{Kind: chat.KindNotice, Text: h.panel.Command + ": " + h.chose})
	}
	h.end()
	if h.Lesson == nil {
		h.read(h.from)
	}
}
