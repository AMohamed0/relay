package screen

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

// Manner is what has to be known of a program to tell its message box from
// everything else it shows.
type Manner struct {
	// Marks are the characters its message box begins with.
	Marks string
	// Noise reports a line that says the program is at work, such as one
	// with a running clock. It is no part of a page.
	Noise func(text string) bool
	// Starting reports a screen that shows the message box before the
	// program takes commands in it.
	Starting func(screen string) bool
	// Spoken means the program writes for a screen reader.
	Spoken bool
	// Foot is the line that the lines about the program's own state begin
	// with, right over its message box. Empty means it has none there.
	Foot string
	// Under means a page opens under the message box, which stays where it is.
	Under bool
	// Echo is what the program puts before a command when it repeats it over
	// the message box, which it does once it has taken it in. Empty means it
	// does not say so.
	Echo string
	// Working reports, from the lines about its own state, that the program is
	// still at work on what a command began. Under the message box they are
	// what stands below it.
	Working func(foot string) bool
}

// Said is something the program told of a command, outside any page.
type Said struct {
	Lines []Line
	// Warn means it was told as an error.
	Warn bool
}

// Text is what was said, without how it was drawn.
func (s Said) Text() string {
	lines := make([]string, len(s.Lines))
	for i, l := range s.Lines {
		lines[i] = l.text()
	}
	return strings.Join(lines, "\n")
}

func (l Line) text() string {
	var b strings.Builder
	for _, span := range l {
		b.WriteString(span.Text)
	}
	return strings.TrimRight(b.String(), " ")
}

// Listener is told what comes of a command, by the number it was run under.
// What the program shows before its first command has the number zero.
type Listener interface {
	// Show is told each new page.
	Show(run int, page Page)
	// Said is told what the program printed about the command.
	Said(run int, said []Said)
	// Over is told when the program is at its message box again.
	Over(run int)
}

// Desk runs commands in a provider's program and follows what comes of them.
//
// It presses a key for one reason only: the person clicked something. Before
// it does, it looks at the screen again, and presses nothing when that no
// longer offers what was clicked.
type Desk struct {
	term   *Term
	manner Manner
	hears  Listener

	// using keeps clicks from mixing.
	using sync.Mutex
	mu    sync.Mutex
	// before are the lines above the message box when the command began, and
	// below those that Foot begins.
	before, below []string
	// command is the one that was run last, and typing is true until it is
	// sent.
	command string
	// echoes is how many commands stood over the message box before it.
	echoes int
	run    int
	// worked is true once the program was seen at work on the command.
	worked bool
	typing bool
	open   bool
	// live is true once the program takes commands, or has asked something
	// first. Until then it shows how it starts, which is nobody's concern.
	live  bool
	ready chan struct{}
	page  *Page
	// forms are the fields of the pages shown for this command, by the page.
	// Typing in one changes what its page offers, and so the page's ID.
	forms map[string]string
	// hint and query are of the search field Relay wrote in last. Programs
	// show the hint only while the field is empty.
	hint, query string
	// seen is the screen as it was last looked at, and since when it is so.
	seen    string
	since   time.Time
	pressed time.Time
}

// How long a screen has to stay as it is to be read, and how long after a key
// the message box counts as the program's answer to it.
const (
	stillTime  = 120 * time.Millisecond
	answerTime = 350 * time.Millisecond
	// lateTime is how long after a key what the program prints is still about it.
	lateTime = 5 * time.Second
	// takeTime is how long a program may take to begin with a command.
	takeTime = 4 * time.Second
	// verifyTime is how long the screen is given to show what was typed.
	verifyTime = 2 * time.Second
)

// clearBox goes to the end of the message box and deletes all before it.
const clearBox = "\x05\x15"

// ErrChanged is what a click on a page that is gone is answered with.
var ErrChanged = errors.New("that screen has changed: look at it again")

// NewDesk follows a program that was started.
func NewDesk(term *Term, manner Manner, hears Listener) *Desk {
	d := &Desk{term: term, manner: manner, hears: hears, ready: make(chan struct{}), since: time.Now()}
	go d.follow()
	return d
}

// Term is the terminal the program runs in.
func (d *Desk) Term() *Term { return d.term }

// follow reads the screen whenever it has changed and then stayed as it is.
func (d *Desk) follow() {
	timer := time.NewTimer(stillTime)
	defer timer.Stop()
	for {
		select {
		case <-d.term.Done():
			d.mu.Lock()
			was := d.open || d.page != nil
			d.open, d.page = false, nil
			run := d.run
			d.mu.Unlock()
			if was {
				d.hears.Over(run)
			}
			return
		case <-d.term.Changed():
		case <-timer.C:
		}
		if wait := d.look(); wait > 0 {
			timer.Reset(wait)
		}
	}
}

// look reads the screen once, and says when to look again even if nothing is
// printed until then. Zero means only a change is worth another look.
func (d *Desk) look() time.Duration {
	f := d.term.Frame()
	now := time.Now()
	d.mu.Lock()
	if d.typing {
		d.mu.Unlock()
		return stillTime
	}
	picture := d.quiet(f)
	if picture != d.seen {
		d.seen, d.since = picture, now
	}
	if wait := stillTime - now.Sub(d.since); wait > 0 {
		d.mu.Unlock()
		return wait
	}
	if d.starting(f) {
		d.mu.Unlock()
		return stillTime
	}
	if typed, home := d.box(f); home {
		select {
		case <-d.ready:
		default:
			d.live = true
			close(d.ready)
		}
		ending := d.open || d.page != nil
		// What a command was for may be told a moment after it is over.
		if !ending && now.Sub(d.pressed) > lateTime {
			d.mu.Unlock()
			return 0
		}
		if wait := answerTime - now.Sub(d.pressed); d.open && wait > 0 {
			d.mu.Unlock()
			return wait
		}
		if d.open && d.page == nil && (typed != "" || d.manner.Echo != "" && d.echoed(f) <= d.echoes) && now.Sub(d.pressed) < takeTime {
			// It has not taken the command yet, however idle it looks.
			d.mu.Unlock()
			return stillTime
		}
		if d.manner.Working != nil && d.manner.Working(d.state(f)) {
			// What comes of it is told once it is all there.
			d.pressed, d.worked = now, true
			d.mu.Unlock()
			return stillTime
		}
		if d.open && !d.worked && d.prompted(f) && now.Sub(d.pressed) < takeTime {
			// The command sent a prompt, which it is about to begin with.
			d.mu.Unlock()
			return stillTime
		}
		told, run := d.told(f), d.run
		if n := len(told); n > 0 && strings.HasSuffix(told[n-1].Text(), "…") && now.Sub(d.pressed) < takeTime {
			// It says what it is doing, and has more to tell.
			d.mu.Unlock()
			return stillTime
		}
		d.open, d.page, d.before, d.below = false, nil, d.above(f), d.foot(f)
		d.mu.Unlock()
		if len(told) > 0 {
			d.hears.Said(run, told)
		}
		if ending {
			d.hears.Over(run)
		}
		return 0
	}
	if d.busy(f) {
		d.mu.Unlock()
		return stillTime
	}
	page := d.read(f)
	if page == nil || d.page != nil && same(*d.page, *page) {
		d.mu.Unlock()
		return 0
	}
	d.page = page
	if form := page.form(); form != "" {
		if d.forms == nil {
			d.forms = map[string]string{}
		}
		d.forms[page.ID] = form
	}
	live, run := d.live, d.run
	d.mu.Unlock()
	if live {
		d.hears.Show(run, *page)
	}
	return 0
}

// quiet is the text of the screen without the lines that only show that the
// program is at work. The lock is held.
func (d *Desk) quiet(f Frame) string {
	var b strings.Builder
	for _, row := range f.Rows {
		if text := row.Text(); !d.noise(text) {
			b.WriteString(text)
		}
		for _, r := range row.runs() {
			if r.Reverse || r.Bold || r.Filled {
				b.WriteByte(1)
				b.WriteString(r.text)
			}
		}
		b.WriteByte('\n')
	}
	return b.String()
}

func (d *Desk) noise(text string) bool { return d.manner.Noise != nil && d.manner.Noise(text) }

func (d *Desk) starting(f Frame) bool {
	return d.manner.Starting != nil && d.manner.Starting(f.Text())
}

// box reports whether the program is at its message box, and what is typed in it.
func (d *Desk) box(f Frame) (typed string, home bool) {
	if !f.Shown || f.Y >= len(f.Rows) || d.starting(f) || drawer(f) != nil {
		return "", false
	}
	row := f.Rows[f.Y]
	at := slices.IndexFunc(row.cells, func(c cell) bool { return c.text != " " && c.text != "" })
	if at < 0 || at > 2 || !strings.Contains(d.manner.Marks, row.cells[at].text) {
		return "", false
	}
	// A page may have a field of its own with the same mark. It says how to
	// leave it, below.
	for _, below := range f.Rows[f.Y+1:] {
		if d.noise(below.Text()) {
			continue
		}
		for _, key := range hinted(strings.TrimSpace(below.Text())) {
			if key.Name == "esc" {
				return "", false
			}
		}
	}
	return typedTo(row, f.X), true
}

// busy reports whether the message box is still there with its cursor hidden,
// which programs do while they work on a command.
func (d *Desk) busy(f Frame) bool {
	if from := d.under(f); from > 0 {
		return !slices.ContainsFunc(f.Rows[from:], func(row Row) bool { text := row.Text(); return text != "" && !d.noise(text) })
	}
	at := d.idle(f)
	return at >= 0 && drawer(f) == nil && !d.asks(f.Rows[at+1:]) && !d.dialog(f, at)
}

// idle is the row of a message box that nothing is typed in but the command,
// or -1.
func (d *Desk) idle(f Frame) int {
	for i := len(f.Rows) - 1; i >= 0; i-- {
		l := prepare(f.Rows[i])
		from, ok := l.marked()
		if !ok || l.col > 2 || !strings.Contains(d.manner.Marks, l.cells[l.col].text) {
			continue
		}
		name, _, _ := strings.Cut(d.command, " ")
		first, _, _ := strings.Cut(l.from(from), " ")
		if l.cells[from].Dim || name != "" && first == name {
			return i
		}
		return -1
	}
	return -1
}

// asks reports whether some rows say how to leave what is open, which a
// message box by itself does not.
func (d *Desk) asks(rows []Row) bool {
	return slices.ContainsFunc(rows, func(row Row) bool {
		text := row.Text()
		return !d.noise(text) && slices.ContainsFunc(hinted(strings.TrimSpace(text)), func(k Key) bool {
			return k.Name == "esc" && !strings.Contains(strings.ToLower(k.Label), "interrupt")
		})
	})
}

// dialog reports whether a page stands over a message box that stays in sight.
func (d *Desk) dialog(f Frame, box int) bool {
	return (!f.Shown || f.Y != box) && d.asks(f.Rows[min(d.fresh(f.Rows[:box]), box):box])
}

// drawer is a page that slides in beside the message box, over what is there:
// all that stands right of where the line with its name begins. It is nil when
// there is none.
func drawer(f Frame) []Row {
	for i, row := range f.Rows {
		at := slices.IndexFunc(row.cells, func(c cell) bool { return c.text != " " && c.text != "" })
		if at < 20 || !strings.Contains("─━═╭┌", row.cells[at].text) || prepare(row).text == "" {
			continue
		}
		rows := make([]Row, 0, len(f.Rows)-i)
		leaves := false
		for _, below := range f.Rows[i:] {
			part := Row{below.cells[min(at, len(below.cells)):]}
			leaves = leaves || slices.ContainsFunc(hinted(prepare(part).text), func(k Key) bool { return k.Name == "esc" })
			rows = append(rows, part)
		}
		if leaves {
			return rows
		}
	}
	return nil
}

// under is the first row beneath the message box of a program that opens its
// pages there, or 0 when there is no box: between two lines, with its mark.
func (d *Desk) under(f Frame) int {
	if !d.manner.Under {
		return 0
	}
	line := func(i int) bool {
		text := f.Rows[i].Text()
		return text != "" && strings.Trim(text, "─") == ""
	}
	for i := len(f.Rows) - 1; i > 1; i-- {
		if !line(i) {
			continue
		}
		// What is typed may take several rows.
		for top := i - 2; top >= 0 && top > i-12; top-- {
			if line(top) {
				if box := prepare(f.Rows[top+1]); box.col == 0 && strings.Contains(d.manner.Marks, box.cells[0].text) {
					return i + 1
				}
				break
			}
		}
	}
	return 0
}

// parts are the rows over the message box: what the program told, and what
// it says of itself.
func (d *Desk) parts(f Frame) (told, foot []Row) {
	rows := f.Rows[:min(f.Y, len(f.Rows))]
	if d.manner.Foot != "" {
		for i := len(rows) - 1; i >= 0; i-- {
			if rows[i].Text() == d.manner.Foot {
				return rows[:i], rows[i:]
			}
		}
	}
	return rows, nil
}

func (d *Desk) foot(f Frame) []string {
	_, rows := d.parts(f)
	all := make([]string, len(rows))
	for i, row := range rows {
		all[i] = row.Text()
	}
	return all
}

// state is what the program says of itself around its message box.
func (d *Desk) state(f Frame) string {
	if !d.manner.Under {
		return strings.Join(d.foot(f), "\n")
	}
	var b strings.Builder
	for _, row := range f.Rows[d.under(f):] {
		b.WriteString(row.Text())
		b.WriteByte('\n')
	}
	return b.String()
}

// echoed is how many commands the program repeats on the screen.
func (d *Desk) echoed(f Frame) (n int) {
	for _, row := range f.Rows[:min(f.Y, len(f.Rows))] {
		if strings.HasPrefix(row.Text(), d.manner.Echo+"/") {
			n++
		}
	}
	return n
}

// prompted reports whether the program repeats a prompt over the message box
// that came with the command.
func (d *Desk) prompted(f Frame) bool {
	if d.manner.Echo == "" {
		return false
	}
	rows, _ := d.parts(f)
	return slices.ContainsFunc(rows[d.fresh(rows):], func(row Row) bool {
		text, echoed := strings.CutPrefix(row.Text(), d.manner.Echo)
		return echoed && !strings.HasPrefix(text, "/")
	})
}

// above are the lines over the message box that hold anything.
func (d *Desk) above(f Frame) []string {
	var all []string
	rows, _ := d.parts(f)
	for _, row := range rows {
		if text := row.Text(); prepare(row).text != "" && !d.noise(text) {
			all = append(all, text)
		}
	}
	return all
}

// fresh is how many of the rows at the top were there before the command
// began. Some of the older ones may be gone: they moved out of sight at the
// top, or were about something that is over.
func (d *Desk) fresh(rows []Row) int {
	left, end := d.before, 0
	for i, row := range rows {
		text := row.Text()
		// One line drawn across the screen is like any other.
		if prepare(row).text == "" || d.noise(text) {
			continue
		}
		if at := slices.Index(left, text); at >= 0 {
			left, end = left[at+1:], i+1
		}
	}
	return end
}

// told is what the program printed above its message box since the command
// began, a part for each group of lines.
func (d *Desk) told(f Frame) []Said {
	rows, _ := d.parts(f)
	rows = rows[d.fresh(rows):]
	var all []Said
	open := false
	for _, row := range rows {
		l := prepare(row)
		if l.text == "" || d.noise(l.text) || !open && l.text == d.command {
			open = false
			continue
		}
		drawn := l.drawn()
		if !open {
			all, open = append(all, Said{Warn: d.manner.Spoken && warned.MatchString(l.text) || slices.ContainsFunc(drawn, func(s Span) bool { return s.Tone == "red" && strings.TrimSpace(s.Text) != "" })}), true
		}
		one := &all[len(all)-1]
		one.Lines = append(one.Lines, drawn)
	}
	return all
}

// read makes a page of what is on the screen, without what was there before
// the command. It is nil when nothing is there yet. The lock is held.
func (d *Desk) read(f Frame) *Page {
	from := d.under(f)
	if beside := drawer(f); beside != nil {
		f, from = Frame{Rows: beside, Y: len(beside)}, 0
	} else if from == 0 {
		if box := d.idle(f); box >= 0 && d.dialog(f, box) {
			f = Frame{Rows: f.Rows[:box], Y: box}
		}
		from = d.fresh(f.Rows)
	}
	rows := slices.Clone(f.Rows[from:])
	// Some of what it says of itself stays under a page.
	for i := len(rows) - 1; i >= 0 && len(d.below) > 0; i-- {
		if text := rows[i].Text(); slices.Contains(d.below, text) {
			rows[i] = Row{}
		} else if text != "" {
			break
		}
	}
	empty := true
	for i, row := range rows {
		text := row.Text()
		if d.noise(text) {
			rows[i] = Row{}
		} else if text != "" {
			empty = false
		}
	}
	if empty {
		return nil
	}
	var page Page
	if d.manner.Spoken {
		page = ReadSpoken(rows, f.X, f.Y-from)
	} else {
		page = Read(rows, f.X, f.Y-from, f.Shown)
	}
	if page.Query != "" && page.Query == d.query {
		page.Search = d.hint
	}
	if page.Search == "" && d.hint != "" && d.query != "" {
		// It may stand right on top of the choices, as if it were one.
		if len(page.Options) > 0 && !page.Options[0].At && page.Options[0].Label == d.query {
			page.Search, page.Query, page.Options = d.hint, d.query, page.Options[1:]
			page.name()
			return &page
		}
		for _, lines := range []*[]Line{&page.Lead, &page.Text} {
			for i, l := range *lines {
				if left, begins := l.without(d.query); begins {
					page.Search, page.Query = d.hint, d.query
					(*lines)[i] = left
					*lines = trimmed(*lines)
					return &page
				}
			}
		}
	}
	return &page
}

// form names the field of a page, or is empty when it has none.
func (p *Page) form() string {
	on := ""
	for _, tab := range p.Tabs {
		if tab.On {
			on = tab.Label
		}
	}
	switch {
	case p.Input != nil:
		return strings.Join([]string{p.Title, on, "input", p.Input.Label}, "\x00")
	case p.Search != "":
		return strings.Join([]string{p.Title, on, "search", p.Search}, "\x00")
	}
	return ""
}

// same reports whether two pages look alike to the person.
func same(a, b Page) bool {
	return a.ID == b.ID && a.Above == b.Above && a.Below == b.Below && a.Search == b.Search && a.Query == b.Query && a.Plain == b.Plain &&
		slices.Equal(a.Options, b.Options) && slices.EqualFunc(a.Lead, b.Lead, slices.Equal[Line]) && slices.EqualFunc(a.Text, b.Text, slices.Equal[Line]) &&
		(a.Input == nil) == (b.Input == nil) && (a.Input == nil || *a.Input == *b.Input) && slices.Equal(a.Keys, b.Keys)
}

// Ready waits until the program is at its message box. It returns the page
// shown instead when the program has something to ask first, which is the
// person's to answer.
func (d *Desk) Ready(most time.Duration) (*Page, error) {
	end := time.After(most)
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	var since time.Time
	for {
		select {
		case <-d.ready:
			return nil, nil
		case <-d.term.Done():
			return nil, errors.New(strings.TrimSpace("the provider's own program did not start. " + lastLine(d.term.Frame())))
		case <-end:
			return d.now(), errors.New("the provider's own program did not get ready in time")
		case <-tick.C:
			// A page that stays, and can be answered, is a question.
			if page := d.now(); page == nil || len(page.Options) == 0 && page.Input == nil {
				since = time.Time{}
			} else if since.IsZero() {
				since = time.Now()
			} else if time.Since(since) > 1500*time.Millisecond {
				d.mu.Lock()
				d.live = true
				d.mu.Unlock()
				return page, nil
			}
		}
	}
}

func lastLine(f Frame) string {
	lines := strings.Split(f.Text(), "\n")
	return strings.TrimSpace(lines[len(lines)-1])
}

func (d *Desk) now() *Page {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.page
}

// Run gives the program a command, as if typed in its message box, under a
// number of the caller's. It is sent only once the box shows that command and
// nothing else.
func (d *Desk) Run(run int, command string) error {
	command = strings.TrimSpace(command)
	if command == "" || strings.ContainsFunc(command, unicode.IsControl) {
		return errors.New("a command is one line of text")
	}
	d.using.Lock()
	defer d.using.Unlock()
	f := d.term.Settle(stillTime, verifyTime)
	typed, home := d.box(f)
	if !home {
		return errors.New("finish what is open first")
	}
	if typed != "" {
		// Left over from a command that was not taken.
		if err := d.term.Press(clearBox); err != nil {
			return err
		}
		if !d.await(func(f Frame) bool { typed, home := d.box(f); return home && typed == "" }) {
			return errors.New("the provider's message box could not be cleared")
		}
		f = d.term.Frame()
	}
	d.mu.Lock()
	// What the last command said may not have been told yet.
	left, last := d.told(f), d.run
	d.before, d.below, d.command, d.typing, d.echoes = d.above(f), d.foot(f), command, true, d.echoed(f)
	// Nothing is told of the command before this one any more.
	d.run, d.open, d.worked, d.page = run, false, false, nil
	d.forms, d.hint, d.query = nil, "", ""
	d.mu.Unlock()
	if len(left) > 0 && last != 0 {
		d.hears.Said(last, left)
	}
	defer func() {
		d.mu.Lock()
		d.typing = false
		d.mu.Unlock()
	}()
	if err := d.term.Press(command); err != nil {
		return err
	}
	if !d.await(func(f Frame) bool { typed, home := d.box(f); return home && fits(typed, command) }) {
		_ = d.term.Press(clearBox)
		return errors.New("the provider's message box did not take the command")
	}
	// Programs take keys that come quickly for a paste, and the Enter with
	// them for a new line.
	d.term.Settle(180*time.Millisecond, time.Second)
	return d.enter()
}

// typedTo is what a line of the message box holds before the cursor. What
// stands after it is a hint of the program's own.
func typedTo(row Row, x int) string {
	before := strings.TrimSpace(Row{row.cells[:min(x, len(row.cells))]}.Text())
	_, mark := utf8.DecodeRuneInString(before)
	return strings.TrimSpace(before[mark:])
}

// fits reports whether a line of the message box holds a command. A long one
// goes on in the lines below.
func fits(typed, command string) bool {
	return typed == command || len(typed) > 60 && strings.HasPrefix(command, typed)
}

func (d *Desk) enter() error {
	d.mu.Lock()
	d.open, d.typing, d.pressed, d.since = true, false, time.Now(), time.Now()
	d.mu.Unlock()
	return d.term.Press("\r")
}

// await waits until the screen shows something.
func (d *Desk) await(right func(Frame) bool) bool {
	for end := time.Now().Add(verifyTime); time.Now().Before(end); time.Sleep(15 * time.Millisecond) {
		if right(d.term.Frame()) {
			return true
		}
	}
	return false
}

// offered returns the page as it is on the screen this moment, if it is still
// the one the person clicked on.
func (d *Desk) offered(id string) (Page, error) {
	return d.standing(func(p *Page) bool { return p.ID == id })
}

// standing returns the page on the screen if it is the right one.
func (d *Desk) standing(right func(*Page) bool) (Page, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	f := d.term.Frame()
	if _, home := d.box(f); home {
		return Page{}, ErrChanged
	}
	page := d.read(f)
	if page == nil || !right(page) {
		return Page{}, ErrChanged
	}
	return *page, nil
}

// Pick chooses a line of the list, or switches it.
func (d *Desk) Pick(id, label string, place int) error {
	d.using.Lock()
	defer d.using.Unlock()
	page, err := d.offered(id)
	if err != nil {
		return err
	}
	// Two groups of a list may hold a line that reads the same.
	find := func(all []Choice) int {
		if place > 0 && place <= len(all) && all[place-1].Label == label {
			return place - 1
		}
		if place > 0 {
			return -1
		}
		return slices.IndexFunc(all, func(c Choice) bool { return c.Label == label })
	}
	to := find(page.Options)
	at := slices.IndexFunc(page.Options, func(c Choice) bool { return c.At })
	if to < 0 {
		return ErrChanged
	}
	if at < 0 && !page.Numbers {
		// Neither marked nor counted: the keys are still above the list, as
		// on the tabs. Once they are in it, it says how one chooses.
		if err := d.move(1, func(p Page) bool {
			page = p
			at = slices.IndexFunc(p.Options, func(c Choice) bool { return c.At })
			return (at >= 0 || p.Numbers) && find(p.Options) >= 0
		}); err != nil {
			return err
		}
		to = find(page.Options)
	}
	if page.Numbers {
		number := page.Options[to].Letter
		if number == "" {
			number = digits(page.Options[to].Number)
		}
		// One at a time: several at once would be taken for a paste.
		for i := range number {
			if err := d.press(number[i : i+1]); err != nil {
				return err
			}
			if !d.await(func(f Frame) bool {
				return f.Shown && f.Y < len(f.Rows) && strings.HasSuffix(f.Rows[f.Y].Text(), " "+number[:i+1])
			}) {
				return ErrChanged
			}
		}
		return d.enter()
	}
	if err := d.move(to-at, func(p Page) bool {
		return slices.ContainsFunc(p.Options, func(c Choice) bool { return c.At && c.Label == label })
	}); err != nil {
		return err
	}
	if page.Options[to].Check != "" && slices.ContainsFunc(page.Keys, func(k Key) bool { return k.Name == "space" }) {
		return d.press(" ")
	}
	return d.enter()
}

func digits(n int) string {
	if n < 10 {
		return string(rune('0' + n))
	}
	return digits(n/10) + digits(n%10)
}

// move goes up or down a list and waits until the mark is where it should be.
func (d *Desk) move(by int, right func(Page) bool) error {
	key := keys["down"]
	if by < 0 {
		key, by = keys["up"], -by
	}
	if by > 0 {
		if err := d.press(strings.Repeat(key, by)); err != nil {
			return err
		}
	}
	if !d.await(func(f Frame) bool {
		d.mu.Lock()
		defer d.mu.Unlock()
		page := d.read(f)
		return page != nil && right(*page)
	}) {
		return ErrChanged
	}
	return nil
}

// Turn goes to another of the page's tabs.
func (d *Desk) Turn(id, label string) error {
	d.using.Lock()
	defer d.using.Unlock()
	page, err := d.offered(id)
	if err != nil {
		return err
	}
	to := slices.IndexFunc(page.Tabs, func(t Tab) bool { return t.Label == label })
	at := slices.IndexFunc(page.Tabs, func(t Tab) bool { return t.On })
	if to < 0 || at < 0 {
		return ErrChanged
	}
	key := keys["right"]
	if to < at {
		key = keys["left"]
	}
	return d.press(strings.Repeat(key, max(to-at, at-to)))
}

// Key presses a key the page offers. In a list many keys are about the line the
// program's mark is on, so it is brought to the one the person has marked.
func (d *Desk) Key(id, name, label string, place int) error {
	d.using.Lock()
	defer d.using.Unlock()
	page, err := d.offered(id)
	if err != nil {
		return err
	}
	at := slices.IndexFunc(page.Options, func(c Choice) bool { return c.At })
	switch {
	case name == "more" && page.Below && len(page.Options) > 0:
		return d.press(strings.Repeat(keys["down"], 2*len(page.Options)-1-max(at, 0)))
	case name == "less" && page.Above && len(page.Options) > 0:
		return d.press(strings.Repeat(keys["up"], max(at, 0)+len(page.Options)))
	case name == "enter":
		return d.enter()
	case !slices.ContainsFunc(page.Keys, func(k Key) bool { return k.Name == name }) && name != "esc":
		// Escape leaves a page whether or not it says so.
		return ErrChanged
	}
	press, known := sequence(name)
	if !known {
		return errors.New("Relay cannot press " + name)
	}
	if place > 0 && at >= 0 && name != "esc" {
		if place > len(page.Options) || page.Options[place-1].Label != label {
			return ErrChanged
		}
		if err := d.move(place-1-at, func(p Page) bool {
			return slices.ContainsFunc(p.Options, func(c Choice) bool { return c.At && c.Label == label })
		}); err != nil {
			return err
		}
	}
	return d.press(press)
}

// Write puts text in the page's field, or narrows its list. What was typed
// just before may have changed the page's choices, but not its field.
func (d *Desk) Write(id, text string, enter bool) error {
	if strings.ContainsFunc(text, unicode.IsControl) {
		return errors.New("write one line of text")
	}
	d.using.Lock()
	defer d.using.Unlock()
	page, err := d.standing(func(p *Page) bool { return p.form() != "" && (p.ID == id || d.forms[id] == p.form()) })
	if err != nil {
		return err
	}
	was, form := page.Query, page.form()
	if page.Input != nil {
		was = page.Input.Value
	} else {
		if strings.Contains(text, " ") && slices.ContainsFunc(page.Keys, func(k Key) bool { return k.Name == "space" }) {
			return errors.New("this list is searched without spaces")
		}
		d.mu.Lock()
		d.hint, d.query = page.Search, text
		d.mu.Unlock()
	}
	if err := d.press(strings.Repeat(keys["backspace"], len([]rune(was))) + text); err != nil {
		return err
	}
	if !d.await(func(f Frame) bool {
		if page.Input != nil {
			return strings.Contains(strings.ReplaceAll(f.Text(), "\n", ""), text[:min(len(text), 40)])
		}
		d.mu.Lock()
		defer d.mu.Unlock()
		now := d.read(f)
		return now != nil && now.form() == form && now.Query == text
	}) {
		return ErrChanged
	}
	if !enter {
		return nil
	}
	d.term.Settle(180*time.Millisecond, time.Second)
	return d.enter()
}

func (d *Desk) press(keys string) error {
	d.mu.Lock()
	d.pressed, d.since = time.Now(), time.Now()
	d.mu.Unlock()
	return d.term.Press(keys)
}

// Menu reads the commands the program lists when "/" is typed. It types that
// and moves down the list, and never presses Enter.
func (d *Desk) Menu(ctx context.Context) ([]Choice, error) {
	d.using.Lock()
	defer d.using.Unlock()
	typed, home := d.box(d.term.Settle(stillTime, verifyTime))
	if !home || typed != "" {
		return nil, errors.New("the provider's message box is not free")
	}
	d.mu.Lock()
	d.typing, d.command = true, "/"
	d.mu.Unlock()
	defer func() {
		_ = d.term.Press(clearBox)
		d.await(func(f Frame) bool { typed, home := d.box(f); return home && typed == "" })
		d.mu.Lock()
		d.typing, d.seen, d.since = false, "", time.Now()
		d.mu.Unlock()
	}()
	if err := d.term.Press("/"); err != nil {
		return nil, err
	}
	var all []Choice
	at, bottom, past, round := "", "", 0, false
	known := func(label string) int { return slices.IndexFunc(all, func(c Choice) bool { return c.Label == label }) }
	for range menuMost {
		// The list takes a moment to open, and to follow the keys.
		var shown []Choice
		moved := func(f Frame) bool {
			shown = d.offers(f)
			return slices.ContainsFunc(shown, func(c Choice) bool { return c.At && c.Label != at })
		}
		if !d.await(moved) || !moved(d.term.Settle(30*time.Millisecond, 300*time.Millisecond)) {
			break
		}
		here := slices.IndexFunc(shown, func(c Choice) bool { return c.At })
		at = shown[here].Label
		joined := bottom == "" || slices.ContainsFunc(shown, func(c Choice) bool { return c.Label == bottom })
		if !joined && known(at) < 0 {
			// Lines that take more than one row leave room for fewer. Back up
			// to the last line that was read.
			if past == 0 {
				return nil, errors.New("the provider's command menu moved while it was read")
			}
			if err := d.term.Press(strings.Repeat("\x1b[A", past)); err != nil {
				return nil, err
			}
			past = 0
			continue
		}
		more := false
		for _, one := range shown {
			if one.At = false; known(one.Label) < 0 {
				more, all = true, append(all, one)
			}
		}
		bottom = shown[len(shown)-1].Label
		// No further than one line of these stays in sight, whether the list
		// keeps its mark at an end or in the middle.
		down := max(len(shown)-1, 1)
		if !more && at == bottom {
			down = 1
		}
		past = down - (len(shown) - 1 - here)
		keys := strings.Repeat(keys["down"], down)
		switch {
		case ctx.Err() != nil:
			return nil, ctx.Err()
		case !joined && round:
			return all, nil
		case !joined:
			// It went past the end and began again at the top. Back up to
			// the end, for the lines that were passed on the way.
			keys, bottom, round = strings.Repeat("\x1b[A", known(at)+1), "", true
		case !more && at != bottom:
			return all, nil
		}
		if err := d.term.Press(keys); err != nil {
			return nil, err
		}
	}
	if len(all) == 0 {
		return nil, errors.New("the provider's command menu could not be read")
	}
	return all, nil
}

// menuMost bounds how far down a menu is read.
const menuMost = 400

// offers reads the list that stands next to the message box, over or under it.
func (d *Desk) offers(f Frame) []Choice {
	for _, step := range []int{-1, 1} {
		var rows []Row
		for i := f.Y + step; i >= 0 && i < len(f.Rows); i += step {
			if prepare(f.Rows[i]).text != "" {
				rows = append(rows, f.Rows[i])
			} else if len(rows) > 0 {
				break
			}
		}
		if step < 0 {
			slices.Reverse(rows)
		}
		if page := Read(rows, 0, 0, false); len(page.Options) > 0 {
			return page.Options
		}
	}
	return nil
}

// Leave closes whatever is open with Escape, the way out every page has. It
// reports whether the program is at its message box then. It stops as soon as
// still says no: what is open by then is another command's.
func (d *Desk) Leave(still func() bool) bool {
	d.using.Lock()
	defer d.using.Unlock()
	for range 6 {
		if !still() {
			return true
		}
		if _, home := d.box(d.term.Settle(stillTime, time.Second)); home {
			return true
		}
		if d.press(keys["esc"]) != nil {
			return false
		}
		time.Sleep(answerTime)
	}
	return false
}

// keys are what a terminal sends for the keys that have a name.
var keys = map[string]string{
	"enter": "\r", "esc": "\x1b", "tab": "\t", "shift+tab": "\x1b[Z", "space": " ", "backspace": "\x7f", "delete": "\x1b[3~",
	"up": "\x1b[A", "down": "\x1b[B", "right": "\x1b[C", "left": "\x1b[D", "home": "\x1b[H", "end": "\x1b[F", "pgup": "\x1b[5~", "pgdn": "\x1b[6~",
	"ctrl+home": "\x1b[1;5H", "ctrl+end": "\x1b[1;5F",
	"↑": "\x1b[A", "↓": "\x1b[B", "→": "\x1b[C", "←": "\x1b[D",
}

// sequence is what a terminal sends for a key. Of several names for one
// thing, the first is pressed.
func sequence(name string) (string, bool) {
	if press, known := keys[name]; known {
		return press, true
	}
	if first, _, several := strings.Cut(name, "/"); several && first != "" {
		return sequence(first)
	}
	if letter, control := strings.CutPrefix(name, "ctrl+"); control && len(letter) == 1 && letter[0] >= 'a' && letter[0] <= 'z' {
		return string(rune(letter[0] & 0x1f)), true
	}
	if letter, option := strings.CutPrefix(name, "option+"); option && len([]rune(letter)) == 1 {
		return "\x1b" + letter, true
	}
	if r := []rune(name); len(r) == 1 && !unicode.IsControl(r[0]) {
		return name, true
	}
	return "", false
}
