package claude

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/AMohamed0/relay/internal/screen"
)

// Dictation has Claude Code's own program listen to the microphone and say
// what it heard. The program runs in a terminal nobody sees, with its voice
// turned on for this one start, and its key held down for as long as the
// person talks. In that mode Claude Code puts the words in its message box
// and waits. Nothing is ever sent: the only key Relay presses is Space, and
// only while the message box is there to take it.
type Dictation struct {
	// Executable is the absolute path to claude.
	Executable string
	// Dir is a folder Claude Code trusts. In another it asks about the
	// folder, which is the person's to answer, and Listen gives up.
	Dir string
	// Locale is the language spoken, such as en-US.
	Locale string
	// Env takes the place of Relay's own environment in tests.
	Env []string
}

// Heard is what Claude Code shows while it listens.
type Heard struct {
	// Words are all it has understood so far. They may still change.
	Words string
	// Level is how loud the microphone is, from 0 to 8.
	Level int
}

var (
	// ErrUntrusted means Claude Code asked something before its message box
	// was there, such as whether to trust the folder.
	ErrUntrusted = errors.New("Claude Code has a question in this folder. Open it there once and answer it.")
	// ErrSilence and ErrLong are why it stopped listening by itself. What was
	// heard until then is returned with them.
	ErrSilence = errors.New("Stopped listening after a minute without new words.")
	ErrLong    = errors.New("Stopped listening after 10 minutes.")
)

// Deaf is the error when Claude Code did not begin to listen. Nothing the
// person said was heard.
type Deaf struct{ Why string }

func (d Deaf) Error() string { return d.Why }

// The languages Claude Code's dictation knows. Any other it would take for
// English.
var spokenLanguages = []string{"cs", "da", "de", "el", "en", "es", "fr", "hi", "id", "it", "ja", "ko", "nl", "no", "pl", "pt", "ru", "sv", "tr", "uk"}

// How long things may take. A held key repeats well within the time Claude
// Code waits before it takes the key for let go.
const (
	dictationOpens  = 10 * time.Second
	dictationStarts = 4 * time.Second
	dictationEnds   = 15 * time.Second
	keyRepeat       = 35 * time.Millisecond
	// drawing is how long a screen may stay half drawn.
	drawing = 150 * time.Millisecond
)

// The longest it listens without new words, and altogether. They are Claude
// Code's own limits for the mode that needs no held key.
var (
	quietLimit = time.Minute
	wholeLimit = 10 * time.Minute
)

// dictationSize is so wide that what was said stays on one line.
var dictationSize = screen.Program{Cols: 2000, Rows: 40}

const (
	isListening = "listening…"
	isWriting   = "Transcribing…"
	heardNone   = "No speech detected"
	levelBars   = "▁▂▃▄▅▆▇█"
)

// Listen hears the person until stop is closed, and returns what was said.
// hear is told each time Claude Code begins to listen or shows something new.
func (d Dictation) Listen(ctx context.Context, stop <-chan struct{}, hear func(Heard)) (string, error) {
	language, _, _ := strings.Cut(strings.ReplaceAll(strings.ToLower(d.Locale), "_", "-"), "-")
	if language == "nb" || language == "nn" {
		language = "no"
	}
	if language == "" {
		language = "en"
	}
	if !slices.Contains(spokenLanguages, language) {
		return "", Deaf{"Claude Code's dictation doesn't know this language."}
	}
	if !filepath.IsAbs(d.Executable) || !filepath.IsAbs(d.Dir) {
		return "", errors.New("claude: dictation needs an absolute executable and folder")
	}
	settings, err := json.Marshal(map[string]any{
		"voice":    map[string]any{"enabled": true, "mode": "hold", "autoSubmit": false},
		"language": language, "disableAllHooks": true, "prefersReducedMotion": false,
	})
	if err != nil {
		return "", err
	}
	env := d.Env
	if env == nil {
		env = os.Environ()
	}
	p := dictationSize
	p.Path, p.Dir = d.Executable, d.Dir
	p.Args = []string{"--settings", string(settings), "--permission-mode", "manual", "--strict-mcp-config", "--mcp-config", `{"mcpServers":{}}`}
	p.Env = append(slices.Clone(env), "CLAUDE_CODE_SKIP_PROMPT_HISTORY=1", "DISABLE_AUTOUPDATER=1")
	term, err := screen.Start(p)
	if err != nil {
		return "", Deaf{"Claude Code could not be started."}
	}
	defer term.Close()

	now, err := opened(ctx, term, stop)
	if err != nil || !now.there {
		return "", err
	}
	tick := time.NewTicker(keyRepeat)
	defer tick.Stop()
	began, listening := time.Now(), false
	var last Heard
	var news, lost time.Time
	for {
		now = readDictation(term.Frame())
		if now.there && (now.listening || !listening) {
			lost = time.Time{}
		} else if lost.IsZero() {
			lost = time.Now()
		}
		switch {
		case !lost.IsZero():
			// The screen may only be half drawn. Until that is known the
			// program gets no key, so a question in the box's place gets none.
			if time.Since(lost) < drawing {
				break
			}
			if !listening {
				return "", Deaf{"Claude Code did not start listening."}
			}
			// It let go by itself, such as when the connection broke.
			return finish(ctx, term, last.Words, nil)
		case now.listening:
			if heard := (Heard{now.words, now.level}); !listening || heard != last {
				if !listening || heard.Words != last.Words {
					news = time.Now()
				}
				listening, last = true, heard
				hear(heard)
			}
			if time.Since(news) > quietLimit {
				return finish(ctx, term, last.Words, ErrSilence)
			}
			if time.Since(began) > wholeLimit {
				return finish(ctx, term, last.Words, ErrLong)
			}
		case now.problem != "" || time.Since(began) > dictationStarts:
			if now.problem == "" {
				now.problem = "Claude Code did not start listening."
			}
			return "", Deaf{now.problem}
		}
		if lost.IsZero() {
			if err := term.Press(" "); err != nil {
				return last.Words, errors.New("Claude Code closed while it was listening.")
			}
		}
		select {
		case <-tick.C:
		case <-stop:
			if !listening {
				return "", nil
			}
			return finish(ctx, term, last.Words, nil)
		case <-ctx.Done():
			return last.Words, ctx.Err()
		}
	}
}

// opened waits for the message box.
func opened(ctx context.Context, term *screen.Term, stop <-chan struct{}) (dictated, error) {
	end := time.After(dictationOpens)
	for {
		frame := term.Frame()
		if now := readDictation(frame); now.there {
			return now, nil
		}
		if strings.Contains(frame.Text(), "enter to confirm") {
			return dictated{}, ErrUntrusted
		}
		select {
		case <-term.Changed():
		case <-time.After(100 * time.Millisecond):
		case <-stop:
			return dictated{}, nil
		case <-term.Done():
			return dictated{}, Deaf{"Claude Code closed before it could listen."}
		case <-ctx.Done():
			return dictated{}, ctx.Err()
		case <-end:
			return dictated{}, Deaf{"Claude Code took too long to open."}
		}
	}
}

// finish waits, with the key let go, until Claude Code has gone over what it
// heard. why is passed on with the words.
func finish(ctx context.Context, term *screen.Term, words string, why error) (string, error) {
	end := time.After(dictationEnds)
	for {
		now := readDictation(term.Frame())
		if now.there && !now.listening && !now.writing {
			// The screen may be half drawn, and what it has to say about an
			// empty box may come a moment later.
			now = readDictation(term.Settle(drawing, time.Second))
		}
		if now.there && !now.listening && !now.writing {
			switch {
			case now.words != "":
				return now.words, why
			case now.problem != "" && !strings.HasPrefix(now.problem, heardNone):
				return words, errors.New(now.problem)
			case strings.HasPrefix(now.problem, heardNone):
				return "", why
			}
			return words, why
		}
		select {
		case <-term.Changed():
		case <-time.After(50 * time.Millisecond):
		case <-term.Done():
			return words, why
		case <-ctx.Done():
			return words, ctx.Err()
		case <-end:
			return words, why
		}
	}
}

// dictated is what Claude Code's screen says about its dictation.
type dictated struct {
	// there means the message box is on the screen.
	there              bool
	words              string
	level              int
	listening, writing bool
	// problem is what it says above the box instead.
	problem string
}

// readDictation reads the message box, which is the line with the prompt's
// mark between two rules, and the notice above it.
func readDictation(f screen.Frame) dictated {
	var now dictated
	rule := func(i int) bool { return i >= 0 && i < len(f.Rows) && strings.HasPrefix(f.Rows[i].Text(), "──") }
	for i := len(f.Rows) - 1; i > 0; i-- {
		first, marked := strings.CutPrefix(f.Rows[i].Text(), "❯")
		if !marked || !rule(i-1) {
			continue
		}
		end := i + 1
		for end < len(f.Rows) && !rule(end) {
			end++
		}
		if end == len(f.Rows) {
			continue
		}
		now.there = true
		parts := []string{strings.Trim(first, " \u00a0")}
		for _, row := range f.Rows[i+1 : end] {
			parts = append(parts, strings.TrimSpace(row.Text()))
		}
		// Its notices stand above the box at the far right, and nothing else does.
		if i >= 2 {
			if above := f.Rows[i-2].Text(); strings.HasPrefix(above, strings.Repeat(" ", 40)) {
				now.problem = strings.TrimSpace(above)
			}
		}
		now.listening, now.writing = now.problem == isListening, now.problem == isWriting
		if now.listening || now.writing {
			now.problem = ""
		}
		now.words = strings.TrimSpace(strings.Join(parts, " "))
		// The cursor is a bar as high as the sound is loud.
		if bar := []rune(now.words); now.listening && len(bar) > 0 {
			if at := slices.Index([]rune(levelBars), bar[len(bar)-1]); at >= 0 {
				now.level, now.words = at+1, strings.TrimSpace(string(bar[:len(bar)-1]))
			}
		}
		// What it suggests in an empty box is drawn faint. So are words it is
		// not sure of yet, but only while it is at work on them.
		if !now.listening && f.Rows[i].Faint(1) {
			now.words = ""
		}
		return now
	}
	return now
}
