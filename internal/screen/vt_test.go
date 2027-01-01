package screen

import (
	"os"
	"strings"
	"testing"
	"time"
)

func shown(t *testing.T, cols, rows int, printed string) (*vt, *strings.Builder) {
	t.Helper()
	var said strings.Builder
	v := newVT(cols, rows, func(text string) { said.WriteString(text) })
	// The way it is cut up on its way must make no difference.
	for _, b := range []byte(printed) {
		v.write([]byte{b})
	}
	return v, &said
}

func TestScreenShowsWhatATerminalWould(t *testing.T) {
	for name, c := range map[string]struct{ printed, want string }{
		"text":             {"one\r\ntwo", "one\ntwo"},
		"wraps":            {"abcdefghijkl", "abcdefghij\nkl"},
		"full line":        {"abcdefghij\r\nk", "abcdefghij\nk"},
		"scrolls":          {"1\r\n2\r\n3\r\n4\r\n5", "2\n3\n4\n5"},
		"moves":            {"\x1b[2;3Hx\x1b[Ay\x1b[1Dz", "   z\n  x"},
		"clears":           {"abc\x1b[2D\x1b[K", "a"},
		"clears below":     {"a\r\nb\r\nc\x1b[2;1H\x1b[J", "a"},
		"inserts a line":   {"a\r\nb\x1b[1;1H\x1b[Lx", "x\na\nb"},
		"deletes a line":   {"a\r\nb\x1b[1;1H\x1b[M", "b"},
		"keeps a region":   {"a\r\nb\r\nc\x1b[1;2r\x1b[2;1H\nz\x1b[r", "b\nz\nc"},
		"deletes letters":  {"abcdef\x1b[1;2H\x1b[2P", "adef"},
		"inserts letters":  {"abc\x1b[1;2H\x1b[2@", "a  bc"},
		"wide letters":     {"日本x", "日本x"},
		"joined marks":     {"e\u0301x", "e\u0301x"},
		"other screen":     {"home\x1b[?1049hmenu\x1b[?1049l!", "home!"},
		"unknown sequence": {"a\x1b[?1234hb\x1b]0;title\x07c\x1bPq\x1b\\d", "abcd"},
		"repeats":          {"-\x1b[3b", "----"},
	} {
		t.Run(name, func(t *testing.T) {
			v, _ := shown(t, 10, 4, c.printed)
			if got := v.frame().Text(); got != c.want {
				t.Errorf("shows %q, want %q", got, c.want)
			}
		})
	}
}

func TestScreenAnswersWhatProgramsAskATerminal(t *testing.T) {
	_, said := shown(t, 10, 4, "ab\x1b[6n\x1b[c\x1b]11;?\x1b\\\x1b[?2026$p\x1b[?u")
	want := "\x1b[1;3R\x1b[?62;22c\x1b]11;rgb:0000/0000/0000\x1b\\\x1b[?2026;2$y"
	if said.String() != want {
		t.Errorf("answered %q, want %q", said.String(), want)
	}
}

func TestScreenKeepsHowTextIsDrawn(t *testing.T) {
	v, _ := shown(t, 20, 1, "\x1b[1;7ma\x1b[0;2;38;2;250;60;60mb\x1b[48;5;28mc\x1b[0md\x1b[38:2::60:250:60me")
	cells := v.frame().Rows[0].cells
	for i, want := range []style{{Bold: true, Reverse: true}, {Dim: true, Ink: Red}, {Dim: true, Ink: Red, Filled: true, Bed: Green}, {}, {Ink: Green}} {
		if cells[i].style != want {
			t.Errorf("letter %d is drawn as %+v, want %+v", i, cells[i].style, want)
		}
	}
}

func TestTermRunsAProgramAndEndsIt(t *testing.T) {
	term, err := Start(Program{Path: "/bin/sh", Args: []string{"-c", `printf 'ready %s %s' "$TERM" "${RELAY_SESSION:-none}"; read -r line; printf '\r\ngot %s' "$line"; sleep 60`}, Env: append(os.Environ(), "RELAY_SESSION=secret")})
	if err != nil {
		t.Fatal(err)
	}
	defer term.Close()
	await := func(want string) {
		t.Helper()
		for range 200 {
			if strings.Contains(term.Frame().Text(), want) {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatalf("the screen shows %q, want %q", term.Frame().Text(), want)
	}
	await("ready xterm-256color none")
	if err := term.Press("hello\r"); err != nil {
		t.Fatal(err)
	}
	await("got hello")
	began := time.Now()
	term.Close()
	if took := time.Since(began); took > leaveTime+time.Second {
		t.Errorf("ending it took %v", took)
	}
	if err := term.Press("x"); err == nil {
		t.Error("a key went to a program that has gone")
	}
}
