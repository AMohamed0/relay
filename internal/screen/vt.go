// Package screen runs a provider's own CLI in a terminal nobody sees, and
// reads what it shows as a list, a form or text that Relay's window can draw.
//
// A provider keeps some of its commands in its terminal program alone, where
// no structured connection reaches them. Term runs that program against a
// terminal held in memory, Screen is what the terminal would show, and Read
// turns it into a Page. Nothing here knows one provider's commands.
package screen

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Tone is what a cell's colour stands for. Exact colours are the provider's
// own; the window draws in Relay's.
type Tone uint8

const (
	Plain Tone = iota
	Red
	Green
	Yellow
	Blue
)

// style is how a cell is drawn, as far as reading it needs to know.
type style struct {
	Bold, Dim, Reverse, Struck bool
	// Filled means the cell has a background of its own.
	Filled   bool
	Ink, Bed Tone
}

// cell is one place of the screen. The second half of a wide character is a
// cell with no text.
type cell struct {
	text string
	style
}

var blank = cell{text: " "}

// vt is the screen of a terminal: what is on it once everything a program
// wrote has been carried out. It understands what terminal programs commonly
// send and passes over the rest.
type vt struct {
	cols, rows int
	cells      [][]cell
	// main is the ordinary screen while the alternate one is shown.
	main     [][]cell
	x, y     int
	saved    [2]int
	top, end int
	pen      style
	// wrap means the last column was just written, so the next character
	// goes to the next line.
	wrap   bool
	hidden bool
	// held is the last whole frame, while a program draws the next one
	// between the marks it puts around it.
	held    *Frame
	heldAt  time.Time
	last    string
	pending []byte
	// answer writes what a real terminal would answer to a question.
	answer func(string)
}

func newVT(cols, rows int, answer func(string)) *vt {
	v := &vt{cols: cols, rows: rows, end: rows, answer: answer}
	v.cells = v.empty()
	return v
}

func (v *vt) empty() [][]cell {
	all := make([][]cell, v.rows)
	for i := range all {
		all[i] = v.line()
	}
	return all
}

func (v *vt) line() []cell {
	line := make([]cell, v.cols)
	for i := range line {
		line[i] = blank
	}
	return line
}

// write takes in what the program printed. A sequence or a character cut in
// two by the way it arrived is kept for the next call.
func (v *vt) write(p []byte) {
	data := append(v.pending, p...)
	v.pending = nil
	for len(data) > 0 {
		if data[0] == 0x1b {
			n := v.escape(data)
			if n == 0 {
				// A sequence that never ends is not one.
				if len(data) < 1<<20 {
					v.pending = slices.Clone(data)
				}
				return
			}
			data = data[n:]
			continue
		}
		if data[0] < 0x20 || data[0] == 0x7f {
			v.control(data[0])
			data = data[1:]
			continue
		}
		if !utf8.FullRune(data) {
			v.pending = slices.Clone(data)
			return
		}
		r, n := utf8.DecodeRune(data)
		data = data[n:]
		v.put(r)
	}
}

func (v *vt) control(b byte) {
	switch b {
	case '\r':
		v.x, v.wrap = 0, false
	case '\n', '\v', '\f':
		v.wrap = false
		v.index()
	case '\b':
		v.x, v.wrap = max(v.x-1, 0), false
	case '\t':
		v.x = min((v.x/8+1)*8, v.cols-1)
	}
}

// index goes down a line, and scrolls at the bottom of the region.
func (v *vt) index() {
	if v.y == v.end-1 {
		v.scroll(v.top, 1)
	} else if v.y < v.rows-1 {
		v.y++
	}
}

// scroll moves the lines from at to the end of the region up by n, or down
// when n is negative.
func (v *vt) scroll(at, n int) {
	if at >= v.end {
		return
	}
	region := v.cells[at:v.end]
	n = max(min(n, len(region)), -len(region))
	if n >= 0 {
		copy(region, region[n:])
		for i := len(region) - n; i < len(region); i++ {
			region[i] = v.line()
		}
		return
	}
	copy(region[-n:], region)
	for i := range -n {
		region[i] = v.line()
	}
}

func (v *vt) put(r rune) {
	w := width(r)
	if w == 0 {
		// A mark that joins the character before it.
		if x := v.x - 1; !v.wrap && x >= 0 && v.cells[v.y][x].text != "" {
			v.cells[v.y][x].text += string(r)
		}
		return
	}
	if v.wrap || v.x+w > v.cols {
		v.x, v.wrap = 0, false
		v.index()
	}
	v.last = string(r)
	v.cells[v.y][v.x] = cell{v.last, v.pen}
	if w == 2 && v.x+1 < v.cols {
		v.cells[v.y][v.x+1] = cell{"", v.pen}
	}
	v.x += w
	if v.x >= v.cols {
		v.x, v.wrap = v.cols-1, true
	}
}

// escape carries out the sequence data starts with and returns how long it
// is, or 0 when the rest of it has not arrived.
func (v *vt) escape(data []byte) int {
	if len(data) < 2 {
		return 0
	}
	switch data[1] {
	case '[':
		for i := 2; i < len(data); i++ {
			if data[i] >= 0x40 && data[i] <= 0x7e {
				v.csi(string(data[2:i]), data[i])
				return i + 1
			}
		}
		return 0
	case ']', 'P', '_', '^', 'X':
		for i := 2; i < len(data); i++ {
			if data[i] == 0x07 && data[1] == ']' {
				v.osc(string(data[2:i]))
				return i + 1
			}
			if data[i] == 0x1b {
				if i+1 == len(data) {
					return 0
				}
				if data[i+1] == '\\' {
					if data[1] == ']' {
						v.osc(string(data[2:i]))
					}
					return i + 2
				}
			}
		}
		return 0
	case '(', ')', '*', '+', '#', '%', ' ':
		if len(data) < 3 {
			return 0
		}
		return 3
	case '7':
		v.saved = [2]int{v.x, v.y}
	case '8':
		v.x, v.y, v.wrap = v.saved[0], v.saved[1], false
	case 'D':
		v.index()
	case 'E':
		v.x = 0
		v.index()
	case 'M':
		if v.y == v.top {
			v.scroll(v.top, -1)
		} else {
			v.y = max(v.y-1, 0)
		}
	case 'c':
		answer := v.answer
		*v = *newVT(v.cols, v.rows, answer)
	}
	return 2
}

// osc answers the questions programs ask about colours. Everything else a
// program tells its terminal this way, such as a title, is passed over.
func (v *vt) osc(text string) {
	switch text {
	case "10;?":
		v.answer("\x1b]10;rgb:ffff/ffff/ffff\x1b\\")
	case "11;?":
		v.answer("\x1b]11;rgb:0000/0000/0000\x1b\\")
	}
}

func (v *vt) csi(args string, final byte) {
	private := byte(0)
	if args != "" && args[0] >= '<' && args[0] <= '?' {
		private, args = args[0], args[1:]
	}
	between := ""
	if i := strings.IndexFunc(args, func(r rune) bool { return r >= 0x20 && r <= 0x2f }); i >= 0 {
		args, between = args[:i], args[i:]
	}
	if private != 0 || between != "" {
		v.private(private, between, args, final)
		return
	}
	n := numbers(args)
	arg := func(i, other int) int {
		if i < len(n) && n[i] > 0 {
			return n[i]
		}
		return other
	}
	line := v.cells[v.y]
	if final != 'm' {
		v.wrap = false
	}
	switch final {
	case 'A':
		v.y = max(v.y-arg(0, 1), 0)
	case 'B', 'e':
		v.y = min(v.y+arg(0, 1), v.rows-1)
	case 'C', 'a':
		v.x = min(v.x+arg(0, 1), v.cols-1)
	case 'D':
		v.x = max(v.x-arg(0, 1), 0)
	case 'E':
		v.x, v.y = 0, min(v.y+arg(0, 1), v.rows-1)
	case 'F':
		v.x, v.y = 0, max(v.y-arg(0, 1), 0)
	case 'G', '`':
		v.x = min(arg(0, 1), v.cols) - 1
	case 'd':
		v.y = min(arg(0, 1), v.rows) - 1
	case 'H', 'f':
		v.y, v.x = min(arg(0, 1), v.rows)-1, min(arg(1, 1), v.cols)-1
	case 'J':
		switch arg(0, 0) {
		case 0:
			v.erase(line[v.x:])
			for _, below := range v.cells[v.y+1:] {
				v.erase(below)
			}
		case 1:
			v.erase(line[:v.x+1])
			for _, above := range v.cells[:v.y] {
				v.erase(above)
			}
		case 2:
			for _, each := range v.cells {
				v.erase(each)
			}
		}
	case 'K':
		switch arg(0, 0) {
		case 0:
			v.erase(line[v.x:])
		case 1:
			v.erase(line[:v.x+1])
		case 2:
			v.erase(line)
		}
	case 'X':
		v.erase(line[v.x:min(v.x+arg(0, 1), v.cols)])
	case 'P':
		k := min(arg(0, 1), v.cols-v.x)
		copy(line[v.x:], line[v.x+k:])
		v.erase(line[v.cols-k:])
	case '@':
		k := min(arg(0, 1), v.cols-v.x)
		copy(line[v.x+k:], line[v.x:])
		v.erase(line[v.x : v.x+k])
	case 'L':
		if v.y >= v.top {
			v.scroll(v.y, -arg(0, 1))
		}
	case 'M':
		if v.y >= v.top {
			v.scroll(v.y, arg(0, 1))
		}
	case 'S':
		v.scroll(v.top, arg(0, 1))
	case 'T':
		v.scroll(v.top, -arg(0, 1))
	case 'b':
		for range min(arg(0, 1), v.cols) {
			for _, r := range v.last {
				v.put(r)
			}
		}
	case 'r':
		top, end := arg(0, 1)-1, min(arg(1, v.rows), v.rows)
		if top < end-1 {
			v.top, v.end = top, end
			v.x, v.y = 0, 0
		}
	case 's':
		v.saved = [2]int{v.x, v.y}
	case 'u':
		v.x, v.y = v.saved[0], v.saved[1]
	case 'm':
		v.paint(args)
	case 'n':
		switch arg(0, 0) {
		case 5:
			v.answer("\x1b[0n")
		case 6:
			v.answer(fmt.Sprintf("\x1b[%d;%dR", v.y+1, v.x+1))
		}
	case 'c':
		v.answer("\x1b[?62;22c")
	}
}

// private carries out what is not part of the plain set: modes, and
// questions about what the terminal can do. It says yes to little, so that a
// program keeps to what is understood here.
func (v *vt) private(mark byte, between, args string, final byte) {
	switch {
	case mark == '?' && between == "" && (final == 'h' || final == 'l'):
		on := final == 'h'
		for _, mode := range numbers(args) {
			switch mode {
			case 25:
				v.hidden = !on
			case 2026:
				if !on {
					v.held = nil
				} else if v.held == nil {
					whole := v.frame()
					v.held, v.heldAt = &whole, time.Now()
				}
			case 47, 1047, 1049:
				if on && v.main == nil {
					v.main, v.cells = v.cells, v.empty()
					v.saved = [2]int{v.x, v.y}
				} else if !on && v.main != nil {
					v.cells, v.main = v.main, nil
					v.x, v.y = v.saved[0], v.saved[1]
				}
				v.top, v.end, v.wrap = 0, v.rows, false
			}
		}
	case mark == '?' && between == "$" && final == 'p':
		// 2 is a mode that is known and off, 0 one that is not known.
		known := 0
		if args == "2026" {
			known = 2
		}
		v.answer(fmt.Sprintf("\x1b[?%s;%d$y", args, known))
	case mark == '?' && final == 'u':
		// No extended keyboard: keys go in the plain way.
	case mark == '>' && final == 'c':
		v.answer("\x1b[>0;0;0c")
	}
}

func (v *vt) erase(cells []cell) {
	for i := range cells {
		cells[i] = cell{" ", style{Filled: v.pen.Filled, Bed: v.pen.Bed}}
	}
}

// numbers are a sequence's arguments. One left out, or not a number, is 0.
func numbers(args string) []int {
	if args == "" {
		return nil
	}
	var all []int
	for part := range strings.SplitSeq(args, ";") {
		n, _ := strconv.Atoi(part)
		all = append(all, min(n, 1<<16))
	}
	return all
}

// paint changes how the next characters are drawn.
func (v *vt) paint(args string) {
	if args == "" {
		v.pen = style{}
		return
	}
	parts := strings.Split(args, ";")
	for i := 0; i < len(parts); i++ {
		// A colour may come as one argument with colons, or as several.
		sub := strings.Split(parts[i], ":")
		n, _ := strconv.Atoi(sub[0])
		switch {
		case n == 0:
			v.pen = style{}
		case n == 1:
			v.pen.Bold = true
		case n == 2:
			v.pen.Dim = true
		case n == 7:
			v.pen.Reverse = true
		case n == 9:
			v.pen.Struck = true
		case n == 22:
			v.pen.Bold, v.pen.Dim = false, false
		case n == 27:
			v.pen.Reverse = false
		case n == 29:
			v.pen.Struck = false
		case n >= 30 && n <= 37:
			v.pen.Ink = basic(n - 30)
		case n >= 90 && n <= 97:
			v.pen.Ink = basic(n - 90)
		case n == 39:
			v.pen.Ink = Plain
		case n >= 40 && n <= 47:
			v.pen.Bed, v.pen.Filled = basic(n-40), true
		case n >= 100 && n <= 107:
			v.pen.Bed, v.pen.Filled = basic(n-100), true
		case n == 49:
			v.pen.Bed, v.pen.Filled = Plain, false
		case n == 38 || n == 48 || n == 58:
			rest := sub[1:]
			if len(sub) == 1 {
				rest = parts[i+1:]
			}
			tone, used := colour(rest)
			if len(sub) == 1 {
				i += used
			}
			switch n {
			case 38:
				v.pen.Ink = tone
			case 48:
				v.pen.Bed, v.pen.Filled = tone, true
			}
		}
	}
}

func basic(n int) Tone {
	return []Tone{Plain, Red, Green, Yellow, Blue, Blue, Blue, Plain}[n%8]
}

// colour reads the colour after 38 or 48, and says how many arguments it took.
func colour(parts []string) (Tone, int) {
	if len(parts) == 0 {
		return Plain, 0
	}
	at := func(i int) int {
		if i < len(parts) {
			n, _ := strconv.Atoi(parts[i])
			return n
		}
		return 0
	}
	switch parts[0] {
	case "5":
		n := at(1)
		switch {
		case n < 16:
			return basic(n), 2
		case n < 232:
			n -= 16
			return tone(n/36*51, n/6%6*51, n%6*51), 2
		}
		return Plain, 2
	case "2":
		// With colons a colour space may stand before the three numbers.
		if len(parts) == 5 && parts[1] == "" {
			return tone(at(2), at(3), at(4)), 5
		}
		return tone(at(1), at(2), at(3)), 4
	}
	return Plain, 1
}

// tone is the nearest of the few a page keeps. A colour close to grey is plain.
func tone(r, g, b int) Tone {
	high, low := max(r, g, b), min(r, g, b)
	if high-low < 24 {
		return Plain
	}
	switch {
	case r == high && g > low+(high-low)*3/5:
		return Yellow
	case r == high && b < low+(high-low)*3/5:
		return Red
	case g == high && b < low+(high-low)*4/5:
		return Green
	}
	return Blue
}

// wide are the characters that take two places.
var wide = &unicode.RangeTable{
	R16: []unicode.Range16{
		{0x1100, 0x115f, 1}, {0x231a, 0x231b, 1}, {0x23e9, 0x23ec, 1}, {0x23f0, 0x23f3, 3}, {0x25fd, 0x25fe, 1},
		{0x2614, 0x2615, 1}, {0x2648, 0x2653, 1}, {0x267f, 0x2693, 20}, {0x26a1, 0x26a1, 1}, {0x26aa, 0x26ab, 1},
		{0x26bd, 0x26be, 1}, {0x26c4, 0x26c5, 1}, {0x26ce, 0x26d4, 6}, {0x26ea, 0x26ea, 1}, {0x26f2, 0x26f3, 1},
		{0x26f5, 0x26fa, 5}, {0x26fd, 0x2705, 8}, {0x270a, 0x270b, 1}, {0x2728, 0x274c, 36}, {0x274e, 0x274e, 1},
		{0x2753, 0x2755, 1}, {0x2757, 0x2757, 1}, {0x2795, 0x2797, 1}, {0x27b0, 0x27bf, 15}, {0x2b1b, 0x2b1c, 1},
		{0x2b50, 0x2b55, 5}, {0x2e80, 0x303e, 1}, {0x3041, 0x33ff, 1}, {0x3400, 0x4dbf, 1}, {0x4e00, 0x9fff, 1},
		{0xa000, 0xa4cf, 1}, {0xa960, 0xa97f, 1}, {0xac00, 0xd7a3, 1}, {0xf900, 0xfaff, 1}, {0xfe30, 0xfe6f, 1},
		{0xff00, 0xff60, 1}, {0xffe0, 0xffe6, 1},
	},
	R32: []unicode.Range32{
		{0x1f004, 0x1f004, 1}, {0x1f0cf, 0x1f0cf, 1}, {0x1f18e, 0x1f18e, 1}, {0x1f191, 0x1f19a, 1}, {0x1f200, 0x1f320, 1},
		{0x1f32d, 0x1f335, 1}, {0x1f337, 0x1f37c, 1}, {0x1f37e, 0x1f393, 1}, {0x1f3a0, 0x1f3ca, 1}, {0x1f3cf, 0x1f3d3, 1},
		{0x1f3e0, 0x1f3f0, 1}, {0x1f3f4, 0x1f3f4, 1}, {0x1f3f8, 0x1f43e, 1}, {0x1f440, 0x1f440, 1}, {0x1f442, 0x1f4fc, 1},
		{0x1f4ff, 0x1f53d, 1}, {0x1f54b, 0x1f567, 1}, {0x1f57a, 0x1f57a, 1}, {0x1f595, 0x1f596, 1}, {0x1f5a4, 0x1f5a4, 1},
		{0x1f5fb, 0x1f64f, 1}, {0x1f680, 0x1f6c5, 1}, {0x1f6cc, 0x1f6cc, 1}, {0x1f6d0, 0x1f6df, 1}, {0x1f6eb, 0x1f6ec, 1},
		{0x1f6f4, 0x1f6fc, 1}, {0x1f7e0, 0x1f7eb, 1}, {0x1f90c, 0x1f9ff, 1}, {0x1fa70, 0x1faff, 1}, {0x20000, 0x3fffd, 1},
	},
}

// width is how many places a character takes: none for a mark that joins the
// one before it.
func width(r rune) int {
	switch {
	case r == 0x200d || r == 0x200b || r == 0xfeff || r >= 0xfe00 && r <= 0xfe0f || unicode.In(r, unicode.Mn, unicode.Me):
		return 0
	case r < 0x1100:
		return 1
	case unicode.Is(wide, r):
		return 2
	}
	return 1
}
