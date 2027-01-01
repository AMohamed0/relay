package screen

import (
	"encoding/hex"
	"hash/fnv"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

// Page is what a program's screen asks or says, in parts the window can draw.
// Its words are the program's own.
type Page struct {
	// ID stays the same for as long as the page offers the same things, so a
	// click can be held to the page it was made on. A clock that ticks on
	// the page does not change it.
	ID    string `json:"id"`
	Title string `json:"title,omitempty"`
	// Text is what the page says besides what it offers. Lead is the part
	// that stands above the choices.
	Lead []Line `json:"lead,omitempty"`
	Text []Line `json:"text,omitempty"`
	Tabs []Tab  `json:"tabs,omitempty"`
	// Options are the choices on the screen. Above and Below say that the
	// list goes on out of sight.
	Options []Choice `json:"options,omitempty"`
	Above   bool     `json:"above,omitempty"`
	Below   bool     `json:"below,omitempty"`
	// Search is the hint of a list that is narrowed by typing, and Query what
	// it is narrowed to.
	Search string `json:"search,omitempty"`
	Query  string `json:"query,omitempty"`
	// Input is a field that waits for text.
	Input *Input `json:"input,omitempty"`
	Keys  []Key  `json:"keys,omitempty"`
	// Plain means the screen has a layout of its own that this reading would
	// lose, such as a preview beside a list. Text is then the whole of it,
	// as the program drew it.
	Plain bool `json:"plain,omitempty"`
	// Numbers means a choice is made by typing its number.
	Numbers bool `json:"numbers,omitempty"`
}

// Line is one line of text, in the parts that are drawn alike.
type Line []Span

// Span is text drawn in one way.
type Span struct {
	Text   string `json:"text"`
	Tone   string `json:"tone,omitempty"`
	Strong bool   `json:"strong,omitempty"`
	Dim    bool   `json:"dim,omitempty"`
	At     bool   `json:"at,omitempty"`
}

// Tab is one of several pages shown in turn.
type Tab struct {
	Label string `json:"label"`
	On    bool   `json:"on,omitempty"`
}

// Choice is one line of a list.
type Choice struct {
	Label string `json:"label"`
	Note  string `json:"note,omitempty"`
	// At is the line the program's own mark is on.
	At bool `json:"at,omitempty"`
	// Current is the choice that is in force now.
	Current bool `json:"current,omitempty"`
	// Check is "on" or "off" for a line that is switched, and empty for one
	// that is picked.
	Check  string `json:"check,omitempty"`
	Number int    `json:"number,omitempty"`
	// Letter is typed for the choice instead of a number.
	Letter string `json:"letter,omitempty"`
	// Group is the heading it stands under, when the list has any.
	Group string `json:"group,omitempty"`
}

// Input is a field that waits for text.
type Input struct {
	Label string `json:"label,omitempty"`
	Value string `json:"value,omitempty"`
}

// Key is a key the page offers, and what it says the key does.
type Key struct {
	Name  string `json:"name"`
	Label string `json:"label"`
}

// line is a row of the page while it is being read.
type line struct {
	Row
	text string
	// col is where its text begins, or -1 for an empty line.
	col  int
	used bool
}

const (
	marks = "›❯>▸▶"
	rules = "─━═╌┄│┃╭╮╰╯┌┐└┘▔▁▄▀"
)

var (
	numbered  = regexp.MustCompile(`^(\d{1,3})[.)]\s+(\S.*)$`)
	checkbox  = regexp.MustCompile(`^(\[[ xX✓✔•*]?\]|[☐☑☒◯◉○◌✔✓])\s+(.*)$`)
	checkIn   = regexp.MustCompile(`(^|\s)\[([ xX✓✔•])\](\s|$)`)
	current   = regexp.MustCompile(`\s*\((current|selected|active)\)`)
	gap       = regexp.MustCompile(`\s{2,}`)
	apart     = regexp.MustCompile(`\S\s{9,}\S`)
	between   = regexp.MustCompile(`\s+[·•|]\s+|\s{2,}|,\s+`)
	keyName   = `(?:enter|return|esc|escape|tab|shift\+tab|space|backspace|delete|home|end|pgup|pgdn|pgdown|page ?up|page ?down|left|right|up|down|(?:ctrl|shift|option|alt|cmd)[+-](?:home|end|\S)|[⌃^⌥⇧]\S|[↑↓←→]+|[⏎↵]|[a-z0-9/?])`
	hint      = regexp.MustCompile(`(?i)^(?:press\s+)?(` + keyName + `(?:\s?[/,]\s?` + keyName + `)*)(?:\s+(?:to\s+)?|\s*:\s*)([a-z(].*)$`)
	namedKey  = regexp.MustCompile(`(?i)^(?:enter|return|esc|escape|tab|shift|space|left|right|up|down|ctrl|[↑↓←→⏎↵⌃])`)
	byNumber  = regexp.MustCompile(`(?i)^(?:select|choose|enter|type) (?:with |a |the )?numbers?\b`)
	narrow    = regexp.MustCompile(`(?i)\btype to (?:filter|search)\b|^search(?: .*)?(?:…|\.\.\.)$`)
	searchBox = regexp.MustCompile(`(?i)^(search|filter|find):\s*(.*)$`)
	tabsHint  = regexp.MustCompile(`(?i)^\(.*(?:←|→|\btab\b).*\)$`)
	// legend says what a sign on the page stands for.
	legend = regexp.MustCompile(`^[*+~•-] [a-z]+$`)
	// spaced is a key and what it does with a dot between them.
	spaced    = regexp.MustCompile(`(?i)^(` + keyName + `) · (\S.*)$`)
	searches  = regexp.MustCompile(`(?i)^(?:search|filter|find)\b`)
	scrolling = regexp.MustCompile(`^[↑↓▲▼⌄⌃…⋮]$|^[↑↓▲▼] .*\bmore\b|^\.\.\. .*\bmore\b`)
)

// Read makes a page of some rows of a screen. x and y are where the cursor is
// among them, and shown whether it can be seen.
func Read(rows []Row, x, y int, shown bool) Page {
	lines := make([]line, len(rows))
	for i, row := range rows {
		lines[i] = prepare(row)
	}
	var p Page
	p.hints(lines)
	first, last := p.list(lines, y, shown)
	p.tabs(lines, first)
	if first >= 0 && split(lines, first, last) {
		p.plain(lines)
	} else {
		p.words(lines, first, last, x, y, shown)
	}
	p.arrows()
	p.name()
	return p
}

// arrows leaves out the keys that only move about a list or the tabs, which
// a click does, and makes two keys of each other pair.
func (p *Page) arrows() {
	var keys []Key
	level := slices.ContainsFunc(p.Keys, func(k Key) bool { return k.Name == "←/→" })
	for _, key := range p.Keys {
		upright, sideways := strings.Contains(key.Name, "↑"), strings.Contains(key.Name, "←")
		switch {
		// Where the arrows turn the tabs, the Tab key does something else.
		case upright && sideways, upright && (len(p.Options) > 0 || p.Plain), sideways && len(p.Tabs) > 0, key.Name == "tab" && len(p.Tabs) > 0 && !level:
		case upright:
			keys = append(keys, Key{"up", "Up"}, Key{"down", "Down"})
		case sideways:
			keys = append(keys, Key{"left", "← " + key.Label}, Key{"right", key.Label + " →"})
		default:
			keys = append(keys, key)
		}
	}
	seen := map[string]bool{}
	p.Keys = slices.DeleteFunc(keys, func(k Key) bool {
		again := seen[k.Name]
		seen[k.Name] = true
		return again || k.Name == "↑" || k.Name == "↓"
	})
}

// prepare drops the lines a program draws around its text.
func prepare(row Row) line {
	row.cells = slices.Clone(row.cells)
	bare := true
	for i, c := range row.cells {
		if c.text == " " || c.text == "" {
			continue
		}
		if !strings.Contains(rules, c.text) {
			bare = false
			continue
		}
		if c.text == "│" || c.text == "┃" {
			row.cells[i].text = " "
		}
	}
	l := line{Row: row, text: row.Text(), col: -1}
	if bare {
		l.text = ""
	}
	for i, c := range row.cells {
		if l.text != "" && c.text != " " && c.text != "" {
			l.col = i
			break
		}
	}
	l.text = strings.TrimSpace(l.text)
	return l
}

// hints reads the keys a page offers, which programs list on its last lines.
func (p *Page) hints(lines []line) {
	found := 0
	for i := len(lines) - 1; i >= 0 && found < 3; i-- {
		if lines[i].text == "" {
			continue
		}
		if byNumber.MatchString(lines[i].text) {
			p.Numbers = true
		}
		keys := hinted(lines[i].text)
		if keys == nil {
			if found > 0 {
				return
			}
			// A link or a line about the list may stand under the keys.
			if len(lines)-i > 8 {
				return
			}
			continue
		}
		found++
		lines[i].used = true
		p.Keys = append(keys, p.Keys...)
	}
}

// hinted reads a line made of keys and what each does, or returns nil when
// it is anything else.
func hinted(text string) []Key {
	if byNumber.MatchString(text) {
		keys := []Key{}
		if strings.Contains(strings.ToLower(text), "esc") {
			keys = append(keys, Key{Name: "esc", Label: "Cancel"})
		}
		return keys
	}
	var keys []Key
	real := false
	text = strings.TrimPrefix(strings.TrimPrefix(text, "Keyboard: "), "Use ")
	if pairs := gap.Split(text, -1); !slices.ContainsFunc(pairs, func(pair string) bool { return !spaced.MatchString(pair) }) {
		for _, pair := range pairs {
			m := spaced.FindStringSubmatch(pair)
			real = real || len(pairs) > 1 || namedKey.MatchString(m[1])
			keys = append(keys, Key{Name: normal(m[1]), Label: capital(m[2])})
		}
		if real {
			return keys
		}
		keys = nil
	}
	for _, part := range between.Split(text, -1) {
		if part = strings.Trim(part, " .()"); part == "" {
			continue
		}
		m := hint.FindStringSubmatch(part)
		if m == nil && legend.MatchString(part) {
			continue
		}
		if m == nil {
			return nil
		}
		real = real || namedKey.MatchString(m[1])
		label := strings.TrimSpace(m[2])
		// "Enter to submit or Escape to cancel" is two keys.
		if to, rest, more := strings.Cut(label, " or "); more {
			if other := hint.FindStringSubmatch(rest); other != nil {
				keys = append(keys, Key{Name: normal(m[1]), Label: capital(to)}, Key{Name: normal(other[1]), Label: capital(other[2])})
				continue
			}
		}
		keys = append(keys, Key{Name: normal(m[1]), Label: capital(label)})
	}
	if !real {
		return nil
	}
	return keys
}

// normal is a key's name as Press knows it. A pair such as ↑/↓ keeps both.
func normal(name string) string {
	name = strings.ToLower(strings.ReplaceAll(name, " ", ""))
	return strings.NewReplacer("escape", "esc", "return", "enter", "⏎", "enter", "↵", "enter", "⌃", "ctrl+", "^", "ctrl+", "⌥", "option+", "⇧", "shift+",
		"ctrl-", "ctrl+", "pageup", "pgup", "pagedown", "pgdn", "pgdown", "pgdn", "left/right", "←/→", "up/down", "↑/↓").Replace(name)
}

func capital(text string) string {
	for i, r := range text {
		return string(unicode.ToUpper(r)) + text[i+len(string(r)):]
	}
	return text
}

// marked returns where the text after a line's mark begins, when it has one.
func (l line) marked() (int, bool) {
	if l.col < 0 || !strings.Contains(marks, l.cells[l.col].text) {
		return 0, false
	}
	for i := l.col + 1; i < len(l.cells); i++ {
		if l.cells[i].text != " " && l.cells[i].text != "" {
			return i, i > l.col+1
		}
	}
	return 0, false
}

// from is a line's text from a column on.
func (l line) from(col int) string {
	return strings.TrimSpace(Row{l.cells[min(col, len(l.cells)):]}.Text())
}

// list finds the choices of a page and returns the lines they take, or -1.
func (p *Page) list(lines []line, y int, shown bool) (first, last int) {
	at, col := -1, 0
	for i, l := range lines {
		from, ok := l.marked()
		if !ok || l.used || shown && i == y {
			continue
		}
		if at < 0 {
			at, col = i, from
		} else if numbered.MatchString(l.from(from)) && !numbered.MatchString(lines[at].from(col)) && (at == 0 || lines[at-1].col != col) && lines[at+1].col != col {
			// The first one was before the title.
			at, col = i, from
			break
		}
	}
	if at < 0 {
		return p.numbers(lines)
	}
	// The other choices begin where the marked one does, or with the number
	// it has. A line that begins further in goes on with the one above it.
	sibling := func(l line) bool {
		return l.col == col && !l.used && !scrolling.MatchString(l.text) && !narrow.MatchString(l.text)
	}
	counted := numbered.MatchString(lines[at].from(col))
	// ruled reports a short line drawn between two parts of the list, next to
	// switches. One under a title has nothing above that title.
	ruled := func(i, step int) bool {
		next, below := i+step, max(i+step, i-step)
		return next >= 0 && next < len(lines) && strings.TrimSpace(lines[i].Text()) != "" && lines[i].Text()[:min(col, len(lines[i].Text()))] == strings.Repeat(" ", col) &&
			sibling(lines[next]) && sibling(lines[below]) && checkbox.MatchString(lines[below].text) &&
			slices.ContainsFunc(lines[:min(i, next)], func(l line) bool { return l.text != "" })
	}
	walk := func(step int) (end int) {
		end = at
		for i := at + step; i >= 0 && i < len(lines); i += step {
			l := lines[i]
			switch {
			case l.used:
				return end
			case l.text == "" && ruled(i, step):
				continue
			case l.text == "":
				// Groups of numbered choices may stand apart.
				if !counted || i+step < 0 || i+step >= len(lines) || !numbered.MatchString(lines[i+step].text) {
					return end
				}
				continue
			case scrolling.MatchString(l.text):
				if step < 0 {
					p.Above = true
				} else {
					p.Below = true
				}
				lines[i].used = true
				return end
			case sibling(l) && (!counted || numbered.MatchString(l.text)):
				end = i
			case l.col > col+1:
				if step > 0 {
					end = i
				}
			default:
				return end
			}
		}
		return end
	}
	first, last = walk(-1), walk(1)
	for i := first; i <= last; i++ {
		l := lines[i]
		if l.text == "" {
			continue
		}
		lines[i].used = true
		switch {
		case i == at || sibling(l):
			p.Options = append(p.Options, choice(l.from(col), i == at))
		case len(p.Options) > 0:
			one := &p.Options[len(p.Options)-1]
			one.Note = strings.TrimSpace(one.Note + " " + l.text)
		}
	}
	p.apart()
	return first, last
}

// apart tells the lines of a list from each other that begin with the same
// word, such as what kind of thing each is.
func (p *Page) apart() {
	names := map[string]int{}
	for _, one := range p.Options {
		names[one.Label]++
	}
	if len(p.Options) < 3 || 2*len(names) > len(p.Options) {
		return
	}
	for i := range p.Options {
		if one := &p.Options[i]; names[one.Label] > 1 && one.Note != "" {
			first, rest, _ := strings.Cut(one.Note, " · ")
			one.Label, one.Note = one.Label+" · "+first, rest
		}
	}
}

// numbers finds choices that only have a number each.
func (p *Page) numbers(lines []line) (first, last int) {
	first, last = -1, -1
	if !p.Numbers {
		return
	}
	next, open := 0, false
	for i, l := range lines {
		if l.used || l.text == "" {
			open = open && l.text != ""
			continue
		}
		m := numbered.FindStringSubmatch(l.text)
		if m == nil {
			// What a choice says further goes on until an empty line.
			if open && l.col > lines[last].col {
				one := &p.Options[len(p.Options)-1]
				one.Note = strings.TrimSpace(one.Note + " " + l.text)
				lines[i].used, last = true, i
			} else {
				open = false
			}
			continue
		}
		n, _ := strconv.Atoi(m[1])
		if next != 0 && n != next {
			continue
		}
		if first < 0 {
			first = i
			p.Above = n > 1
		}
		p.Options = append(p.Options, choice(l.text, false))
		lines[i].used, last, next, open = true, i, n+1, true
	}
	return
}

// choice reads one line of a list.
func choice(text string, at bool) Choice {
	c := Choice{At: at}
	if m := numbered.FindStringSubmatch(text); m != nil {
		c.Number, _ = strconv.Atoi(m[1])
		text = m[2]
	}
	if m := checkbox.FindStringSubmatch(text); m != nil {
		c.Check, text = switched(m[1]), m[2]
	}
	// One that cannot be switched is no switch.
	text = strings.TrimPrefix(text, "[-] ")
	if rest, on := strings.CutPrefix(text, "● "); on {
		c.Current, text = true, rest
	}
	if mark := current.FindString(text); mark != "" {
		c.Current = true
		text = strings.Replace(text, mark, "", 1)
	}
	parts := gap.Split(strings.TrimSpace(text), -1)
	c.Label = parts[0]
	for i, part := range parts {
		// A mark that says there is more behind the line.
		parts[i] = strings.TrimSpace(strings.TrimSuffix(part, "›"))
	}
	c.Note = strings.Join(parts[1:], " · ")
	if c.Check == "" {
		if m := checkIn.FindStringSubmatchIndex(c.Note); m != nil {
			c.Check = switched("[" + c.Note[m[4]:m[5]] + "]")
			c.Note = strings.Trim(c.Note[:m[0]]+" "+c.Note[m[1]:], " ·")
		}
	}
	return c
}

func switched(mark string) string {
	switch strings.Trim(mark, "[]") {
	case "", " ", "☐", "◯", "○", "◌":
		return "off"
	}
	return "on"
}

// tabs finds the line that names the pages shown in turn: one that stands
// above the choices, with one name drawn unlike the others.
func (p *Page) tabs(lines []line, first int) {
	if !slices.ContainsFunc(p.Keys, func(k Key) bool { return k.Name == "←/→" || k.Name == "tab" || k.Name == "←/→/tab" }) {
		return
	}
	for i := range lines {
		if first >= 0 && i >= first {
			return
		}
		l := lines[i]
		if l.used || l.text == "" {
			continue
		}
		// Names of tabs stand close together. What is pushed apart is a title
		// and something about it.
		if apart.MatchString(l.text) {
			continue
		}
		var tabs []Tab
		var looks []style
		on := 0
		for _, run := range l.runs() {
			for _, name := range gap.Split(strings.TrimSpace(run.text), -1) {
				if name == "" || tabsHint.MatchString(name) || strings.Contains(marks, name) {
					continue
				}
				tab := Tab{Label: current.ReplaceAllString(name, "")}
				tab.On = run.Bold || run.Reverse || tab.Label != name
				if tab.On {
					on++
				}
				tabs, looks = append(tabs, tab), append(looks, run.style)
			}
		}
		if len(tabs) < 2 || on == 0 || on == len(tabs) {
			continue
		}
		// A title may share the line, drawn as boldly as the current name.
		if on == 2 && tabs[0].On {
			p.Title, tabs = tabs[0].Label, tabs[1:]
		} else if on > 1 {
			continue
		} else if n := len(tabs); n > 3 && !tabs[0].On && !tabs[n-1].On && !tabs[n-2].On && looks[n-1] == looks[n-2] && looks[0] != looks[n-1] {
			// Or drawn in a way of its own.
			p.Title, tabs = tabs[0].Label, tabs[1:]
		}
		if len(tabs) < 2 {
			continue
		}
		p.Tabs, lines[i].used = tabs, true
		return
	}
}

// run is a stretch of a line drawn in one way.
type run struct {
	text string
	style
}

func (r Row) runs() []run {
	var all []run
	end := len(r.cells)
	for end > 0 && strings.TrimSpace(r.cells[end-1].text) == "" && !r.cells[end-1].Reverse {
		end--
	}
	for _, c := range r.cells[:end] {
		if n := len(all); n > 0 && all[n-1].style == c.style {
			all[n-1].text += c.text
		} else {
			all = append(all, run(c))
		}
	}
	return all
}

// split reports whether something stands beside the choices, such as a
// preview, which a list would lose.
func split(lines []line, first, last int) bool {
	beside := 0
	for i, l := range lines {
		if l.used && (i < first || i > last) || l.text == "" {
			continue
		}
		changed := slices.ContainsFunc(l.cells, func(c cell) bool {
			return c.Filled && (c.Bed == Red || c.Bed == Green) && strings.TrimSpace(c.text) != ""
		})
		// A box that begins further in holds something else.
		if l.col >= 0 && len(l.cells) > 20 && slices.ContainsFunc(l.cells[20:], func(c cell) bool { return c.text == "╭" || c.text == "┌" }) {
			return true
		}
		if changed || (i < first || i > last) && l.col >= 40 && i >= first-1 {
			beside++
		}
	}
	return beside >= 2
}

// plain keeps the page as it was drawn.
func (p *Page) plain(lines []line) {
	at := ""
	for _, one := range p.Options {
		if one.At {
			at = one.Label
		}
	}
	keys := []Key{{Name: "up", Label: "Up"}, {Name: "down", Label: "Down"}}
	for _, key := range p.Keys {
		if key.Name != "↑/↓" {
			keys = append(keys, key)
		}
	}
	*p = Page{Plain: true, Keys: keys, Tabs: p.Tabs}
	for i := range lines {
		l := lines[i]
		if hinted(l.text) != nil {
			continue
		}
		if l.text != "" && p.Title == "" && !scrolling.MatchString(l.text) {
			words := gap.Split(l.text, 2)[0]
			p.Title = title(words)
			if beside, _ := l.drawn().without(words); beside.text() != "" {
				p.Text = append(p.Text, beside)
			}
			continue
		}
		drawn := l.drawn()
		if words := gap.Split(l.text, 2)[0]; p.Search == "" && narrow.MatchString(words) {
			// Something may stand beside it.
			p.Search = words
			drawn, _ = drawn.without(words)
		}
		if _, ok := l.marked(); ok && at != "" && strings.Contains(l.text, at) {
			drawn[0].At = true
		}
		p.Text = append(p.Text, drawn)
	}
	p.Text = trimmed(p.Text)
}

// drawn is a line's text with how it is drawn.
func (l line) drawn() Line {
	var all Line
	for _, r := range l.runs() {
		tone := r.Ink
		if r.Bed == Red || r.Bed == Green {
			tone = r.Bed
		}
		all = append(all, Span{Text: r.text, Strong: r.Bold, Dim: r.Dim, Tone: []string{"", "red", "green", "yellow", "blue"}[tone]})
	}
	if len(all) == 0 {
		all = Line{{}}
	}
	return all
}

// without is a line with the words it begins with left blank. It reports
// whether the line does begin with them, and they stand by themselves.
func (l Line) without(words string) (Line, bool) {
	text := l.text()
	from := len(text) - len(strings.TrimLeft(text, " "))
	if rest, begins := strings.CutPrefix(text[from:], words); words == "" || !begins || rest != "" && !strings.HasPrefix(rest, "  ") {
		return l, false
	}
	left := slices.Clone(l)
	at, end := 0, from+len(words)
	for i, span := range left {
		if keep := max(end-at, 0); keep > 0 && at < end {
			keep = min(keep, len(span.Text))
			left[i].Text = strings.Repeat(" ", len([]rune(span.Text[:keep]))) + span.Text[keep:]
		}
		at += len(span.Text)
	}
	if left.text() == "" {
		left = Line{{}}
	}
	return left, true
}

func trimmed(lines []Line) []Line {
	empty := func(l Line) bool { return len(l) == 1 && strings.TrimSpace(l[0].Text) == "" }
	for len(lines) > 0 && empty(lines[0]) {
		lines = lines[1:]
	}
	for len(lines) > 0 && empty(lines[len(lines)-1]) {
		lines = lines[:len(lines)-1]
	}
	return slices.CompactFunc(lines, func(a, b Line) bool { return empty(a) && empty(b) })
}

// words reads what is left: the title, the field that waits for text, and
// what the page says.
func (p *Page) words(lines []line, first, last, x, y int, shown bool) {
	if shown && y >= 0 && y < len(lines) && p.searched(lines[y], x) {
		lines[y].used = true
	}
	if shown && y >= 0 && y < len(lines) && !lines[y].used {
		l := lines[y]
		from, ok := l.marked()
		if !ok {
			from = max(l.col, 0)
			if strings.Contains(marks, l.text) || l.text == "" {
				from = min(x, len(l.cells))
			}
		}
		field := Input{}
		// A dim text under the cursor is what the field asks for, not what
		// is in it.
		if value := l.from(from); value != "" {
			if from < len(l.cells) && l.cells[from].Dim {
				field.Label = value
			} else {
				field.Value = value
			}
		}
		lines[y].used = true
		for i := y - 1; i >= 0 && field.Label == ""; i-- {
			if lines[i].text != "" && !lines[i].used {
				field.Label = lines[i].text
				if slices.ContainsFunc(lines[:i], func(l line) bool { return l.text != "" }) {
					lines[i].used = true
				}
			}
		}
		p.Input = &field
	}
	var lead, text []Line
	for i := range lines {
		l := lines[i]
		if l.used {
			continue
		}
		if l.text == "" {
			lead, text = push(lead, text, Line{{}}, i, first)
			continue
		}
		if first >= 0 && i < first {
			if narrow.MatchString(l.text) {
				p.Search = l.text
				continue
			}
			if m := searchBox.FindStringSubmatch(l.text); m != nil {
				p.Search, p.Query = m[1], m[2]
				continue
			}
		}
		if scrolling.MatchString(l.text) {
			p.Below = p.Below || strings.ContainsAny(l.text, "↓▼⌄")
			p.Above = p.Above || strings.ContainsAny(l.text, "↑▲")
			continue
		}
		if p.Title == "" && (first < 0 || i < first) {
			p.Title = title(l.text)
			continue
		}
		lead, text = push(lead, text, l.drawn(), i, first)
	}
	p.Lead, p.Text = trimmed(lead), trimmed(text)
}

// searched reads a line that says what it is for before the text in it, such
// as "Search › name", and reports whether it was one that narrows a list.
func (p *Page) searched(l line, x int) bool {
	for i := min(x, len(l.cells)) - 1; i > l.col && l.col >= 0; i-- {
		if !strings.Contains(marks, l.cells[i].text) || strings.TrimSpace(l.cells[i].text) == "" {
			continue
		}
		label := strings.TrimSpace(Row{l.cells[:i]}.Text())
		if !searches.MatchString(label) {
			return false
		}
		p.Search = label
		for from := i + 1; from < len(l.cells); from++ {
			if c := l.cells[from]; c.text == " " || c.text == "" {
				continue
			} else if c.Dim {
				p.Search = l.from(from)
			} else {
				p.Query = l.from(from)
			}
			break
		}
		return true
	}
	return false
}

// title is a line as the name of a page, without the sign it may begin with
// and the space that pushes its parts to both sides.
func title(text string) string {
	text = strings.TrimRight(text, rules+" ")
	bare := strings.TrimLeftFunc(text, func(r rune) bool { return unicode.IsSymbol(r) || strings.ContainsRune(">_*•·- ", r) })
	if bare == "" {
		bare = text
	}
	return gap.ReplaceAllString(bare, " · ")
}

func push(lead, text []Line, l Line, i, first int) ([]Line, []Line) {
	if first >= 0 && i < first {
		return append(lead, l), text
	}
	return lead, append(text, l)
}

// name gives the page its ID, from what it offers.
func (p *Page) name() {
	sum := fnv.New64a()
	say := func(words ...string) {
		for _, word := range words {
			_, _ = sum.Write([]byte(word))
			_, _ = sum.Write([]byte{0})
		}
	}
	say(p.Title)
	for _, one := range p.Tabs {
		say(one.Label, strconv.FormatBool(one.On))
	}
	for _, one := range p.Options {
		say(one.Label)
	}
	for _, one := range p.Keys {
		say(one.Name)
	}
	if p.Input != nil {
		say("input", p.Input.Label)
	}
	p.ID = hex.EncodeToString(sum.Sum(nil))
}
