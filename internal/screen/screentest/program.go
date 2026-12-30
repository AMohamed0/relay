// Package screentest is a small program with a message box and command
// screens, for tests of what follows such programs. It draws the way the
// providers' programs do and knows nothing of any of them.
package screentest

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"golang.org/x/term"

	"github.com/AMohamed0/relay/internal/screen"
)

const asked = "SCREENTEST_PROGRAM"

// Main runs the program and never returns when the test binary was started as
// it. TestMain calls it first.
func Main() {
	if os.Getenv(asked) == "" {
		return
	}
	run()
	os.Exit(0)
}

// Program starts the running test binary as the program. first is a screen it
// shows before its message box, or empty.
func Program(first string) screen.Program {
	return screen.Program{Path: os.Args[0], Env: append(os.Environ(), asked+"=1", "SCREENTEST_FIRST="+first)}
}

// Manner is how the program draws its message box.
var Manner = screen.Manner{Marks: "›"}

// Under is the other way to draw it: between two lines, with the pages and a
// short menu below, and each command repeated above once it has been taken,
// which here takes a while.
const Under = "under"

// UnderManner is how the program draws its message box then.
var UnderManner = screen.Manner{Marks: ">", Under: true, Echo: "> ", Noise: func(text string) bool { return strings.HasPrefix(text, "> /") || text == working },
	Working: func(below string) bool { return strings.TrimSpace(below) == working }}

// working is what it shows under the message box while it answers a prompt.
const working = "esc to cancel"

// Commands are what its menu lists.
var Commands = []string{"say", "fail", "report", "pick", "check", "find", "ask", "pages", "send", "leave"}

type program struct {
	under, works  bool
	said          []string
	text, page    string
	at, tab       int
	on            map[string]bool
	query, answer string
}

func run() {
	was, err := term.MakeRaw(int(os.Stdin.Fd()))
	if err != nil {
		return
	}
	defer func() { _ = term.Restore(int(os.Stdin.Fd()), was) }()
	p := &program{on: map[string]bool{"Sounds": true}, page: os.Getenv("SCREENTEST_FIRST"), answer: "Old name"}
	if p.page == Under {
		p.under, p.page = true, ""
	}
	buffer := make([]byte, 4096)
	for {
		p.draw()
		n, err := os.Stdin.Read(buffer)
		if err != nil {
			return
		}
		for _, key := range split(string(buffer[:n])) {
			if p.page == "" {
				p.box(key)
			} else {
				p.key(key)
			}
			if p.page == "leave" {
				fmt.Print("\r\nGoodbye\r\n")
				return
			}
		}
	}
}

func split(keys string) (all []string) {
	for keys != "" {
		n := 1
		if strings.HasPrefix(keys, "\x1b[") && len(keys) > 2 {
			n = 3
		}
		all, keys = append(all, keys[:n]), keys[n:]
	}
	return all
}

// list are the choices of the open page.
func (p *program) list() []string {
	all := map[string][]string{"pick": {"Small", "Medium", "Large"}, "trust": {"Yes, go on", "No, leave"}, "check": {"Sounds", "Lights"},
		"find": {"Apple", "Apricot", "Banana", "Cherry"}, "pages": {[]string{"One", "Two"}[p.tab]}}[p.page]
	return slices.DeleteFunc(slices.Clone(all), func(one string) bool {
		return !strings.Contains(strings.ToLower(one), strings.ToLower(p.query))
	})
}

func (p *program) menu() []string {
	name, slash := strings.CutPrefix(p.text, "/")
	if !slash {
		return nil
	}
	return slices.DeleteFunc(slices.Clone(Commands), func(one string) bool { return !strings.HasPrefix(one, name) })
}

func (p *program) box(key string) {
	menu := p.menu()
	switch {
	case key == "\r":
		if p.under {
			time.Sleep(700 * time.Millisecond)
			p.said = append(p.said, "", "> "+p.text)
		}
		if len(menu) > 0 {
			p.command(menu[p.at])
		} else {
			p.said = append(p.said, "", "\x1b[31m■ Unknown "+p.text+"\x1b[0m")
		}
		p.text, p.at = "", 0
	case key == "\x15":
		p.text, p.at = "", 0
	case key == "\x1b[B" && len(menu) > 0:
		p.at = (p.at + 1) % len(menu)
	case key == "\x1b[A" && len(menu) > 0:
		p.at = (p.at + len(menu) - 1) % len(menu)
	case key >= " " && len(key) == 1:
		p.text, p.at = p.text+key, 0
	}
}

func (p *program) command(name string) {
	switch name {
	case "say":
		p.said = append(p.said, "", "• It is done")
	case "fail":
		p.said = append(p.said, "", "\x1b[31m■ It did not work\x1b[0m")
	case "report":
		p.said = append(p.said, "", "• Report", "  Size    Small", "  Sounds  on")
	case "send":
		// A prompt stands there for a moment before anything is done with it.
		p.said, p.text = append(p.said, "", "• One prompt on another model", "", "> Say hello"), ""
		p.draw()
		time.Sleep(500 * time.Millisecond)
		p.works = true
		p.draw()
		time.Sleep(500 * time.Millisecond)
		p.works, p.said = false, append(p.said, "", "  hello")
	default:
		p.page, p.query, p.at, p.tab = name, "", 0, 0
	}
}

func (p *program) key(key string) {
	list := p.list()
	switch {
	case key == "\x1b":
		p.page, p.at = "", 0
	case key == "\x1b[B" && len(list) > 0:
		p.at = (p.at + 1) % len(list)
	case key == "\x1b[A" && len(list) > 0:
		p.at = (p.at + len(list) - 1) % len(list)
	case (key == "\x1b[C" || key == "\x1b[D") && p.page == "pages":
		p.tab = 1 - p.tab
	case key == " " && p.page == "check":
		p.on[list[p.at]] = !p.on[list[p.at]]
	case key == "\r":
		if p.page == "ask" {
			p.said = append(p.said, "", "• Renamed to "+p.answer)
		} else if p.page == "find" && len(list) > 0 {
			p.said = append(p.said, "", "• Took "+list[p.at])
		} else if p.page == "trust" && p.at == 1 {
			p.page = "leave"
			return
		}
		p.page, p.at = "", 0
	case key == "\x7f" && p.page == "ask" && p.answer != "":
		p.answer = p.answer[:len(p.answer)-1]
	case key == "\x7f" && p.query != "":
		p.query, p.at = p.query[:len(p.query)-1], 0
	case len(key) == 1 && key >= " " && p.page == "ask":
		p.answer += key
	case len(key) == 1 && key >= " " && p.page == "find":
		p.query, p.at = p.query+key, 0
	}
}

func (p *program) draw() {
	var b strings.Builder
	b.WriteString("\x1b[?2026h\x1b[?25l\x1b[H\x1b[J")
	line := func(text string) { b.WriteString(text + "\r\n") }
	if p.page != "trust" {
		line(">_ Program")
	}
	for _, one := range p.said {
		line(one)
	}
	line("")
	if p.under {
		p.drawUnder(&b)
		fmt.Print(b.String() + "\x1b[?2026l")
		return
	}
	if p.page == "" {
		for i, one := range p.menu() {
			mark := "  "
			if i == p.at {
				mark = "› "
			}
			line(mark + "/" + one + "    does " + one)
		}
		line("")
		if p.text == "" {
			b.WriteString("› \x1b[2mAsk anything\x1b[0m\r\n\r\n  \x1b[2mmodel\x1b[0m\x1b[2A\x1b[3G\x1b[?25h")
		} else {
			b.WriteString("› " + p.text)
			if len(p.menu()) == 0 {
				b.WriteString("\x1b[?25h")
			}
		}
		if p.text != "" && len(p.menu()) > 0 {
			b.WriteString("\x1b[?25h")
		}
		fmt.Print(b.String() + "\x1b[?2026l")
		return
	}
	line("  \x1b[1m" + map[string]string{"pick": "Choose a size", "trust": "Do you trust this folder?", "check": "Switches", "find": "Fruit", "ask": "Rename", "pages": "Pages"}[p.page] + "\x1b[0m")
	line("")
	switch p.page {
	case "find":
		if p.query == "" {
			line("  \x1b[2mType to search\x1b[0m")
		} else {
			line("  " + p.query)
		}
	case "pages":
		names := []string{"\x1b[2mFirst\x1b[0m", "\x1b[2mSecond\x1b[0m"}
		names[p.tab] = "\x1b[1m" + []string{"First", "Second"}[p.tab] + "\x1b[0m"
		line("  " + strings.Join(names, "  "))
		line("")
	}
	for i, one := range p.list() {
		mark := "  "
		if i == p.at {
			mark = "› "
		}
		if p.page == "check" {
			mark += map[bool]string{true: "[x] ", false: "[ ] "}[p.on[one]]
		}
		if one == "Medium" {
			one += " (current)  The usual"
		}
		line(mark + one)
	}
	line("")
	hint := map[string]string{"check": "space to toggle · ", "pages": "←/→ to switch · "}[p.page]
	if p.page == "ask" {
		b.WriteString("  New name\r\n> " + p.answer + "\r\n\r\n  enter to save · esc to cancel\x1b[2A\x1b[" + fmt.Sprint(len(p.answer)+3) + "G\x1b[?25h")
	} else {
		b.WriteString("  " + hint + "enter to select · esc to go back")
	}
	fmt.Print(b.String() + "\x1b[?2026l")
}

// drawUnder draws the box and what is open under it. The menu shows three
// lines, with its mark in the middle where it can be.
func (p *program) drawUnder(b *strings.Builder) {
	rule := strings.Repeat("─", 60)
	hint := ""
	switch {
	case p.page != "":
	case p.text == "":
		// The cursor covers the first letter of the hint.
		hint = "A\x1b[2msk anything\x1b[0m"
	case p.text == "/say":
		hint = " \x1b[2mit again\x1b[0m"
	}
	fmt.Fprintf(b, "%s\r\n> %s\x1b7%s\r\n%s\r\n", rule, p.text, hint, rule)
	if p.works {
		b.WriteString(working + "\r\n")
	}
	all, mark := p.menu(), "> /"
	if p.page != "" {
		all, mark = p.list(), "> "
		b.WriteString("Choose a size\r\n")
	}
	from := max(0, min(p.at-1, len(all)-3))
	for i := from; i < min(from+3, len(all)); i++ {
		if i == p.at {
			b.WriteString(mark + all[i] + "\r\n")
		} else {
			b.WriteString(strings.Replace(mark, ">", " ", 1) + all[i] + "\r\n")
		}
	}
	if p.page != "" {
		b.WriteString("\r\nKeyboard: ↑/↓ Navigate  enter Save  esc Close")
		return
	}
	b.WriteString("\x1b8\x1b[?25h")
}
