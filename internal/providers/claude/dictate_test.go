package claude

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/term"
)

// TestMain runs the test binary as a stand-in for Claude Code when a test
// starts it as one.
func TestMain(m *testing.M) {
	if as := os.Getenv("DICTATION_STANDIN"); as != "" {
		dictationStandIn(as)
		return
	}
	os.Exit(m.Run())
}

// dictationStandIn draws what Claude Code draws while it dictates. It hears a
// few words, goes over them once the key is let go, and writes each key that
// is no Space to the file in DICTATION_KEYS.
func dictationStandIn(as string) {
	was, err := term.MakeRaw(int(os.Stdin.Fd()))
	if err != nil {
		return
	}
	defer func() { _ = term.Restore(int(os.Stdin.Fd()), was) }()
	var mu sync.Mutex
	var pressed time.Time
	keys := 0
	go func() {
		buffer := make([]byte, 64)
		for {
			n, err := os.Stdin.Read(buffer)
			if err != nil {
				os.Exit(0)
			}
			mu.Lock()
			pressed = time.Now()
			keys += n
			if other := strings.Trim(string(buffer[:n]), " "); other != "" || as == "trust" {
				_ = os.WriteFile(os.Getenv("DICTATION_KEYS"), []byte(fmt.Sprintf("%q", buffer[:n])), 0o600)
			}
			mu.Unlock()
		}
	}()
	rule := strings.Repeat("─", 2000)
	shown, torn := "", false
	draw := func(notice, box string) {
		if shown == notice+box {
			return
		}
		shown = notice + box
		// Each frame is drawn at once, as Claude Code's are, but for one that
		// is seen half drawn.
		if !torn && strings.Contains(box, "work") {
			torn = true
			fmt.Print("\x1b[H\x1b[2J")
			time.Sleep(60 * time.Millisecond)
		}
		fmt.Printf("\x1b[?2026h\x1b[H\x1b[2J  Claude Code\r\n\r\n%s%s\r\n%s\r\n❯\u00a0%s\r\n%s\r\n  ⏸ manual mode on\x1b[?2026l", strings.Repeat(" ", 1900), notice, rule, box, rule)
	}
	if as == "trust" {
		fmt.Print("\x1b[H\x1b[2JTrust this folder?\r\n\r\n❯ No, exit\r\n  Yes, I trust this folder\r\n\r\nenter to confirm · esc to cancel")
		time.Sleep(time.Minute)
	}
	const suggestion = "\x1b[2mTry \"fix the flaky test\"\x1b[0m"
	draw("", suggestion)
	said := strings.Fields("rebase the work tree and run the tests")
	var began time.Time
	for range 2000 {
		time.Sleep(20 * time.Millisecond)
		mu.Lock()
		// Long enough that a busy computer does not let go of the key.
		held, n := time.Since(pressed) < time.Second, keys
		mu.Unlock()
		switch {
		case n == 0:
		case as == "off":
			draw("", strings.Repeat(" ", n))
		case as == "signedout":
			draw("Voice mode needs a Claude.ai account. Run /login to sign in.", "")
		case began.IsZero() && n > 2:
			began = time.Now()
		case began.IsZero():
		case as == "breaks" && time.Since(began) > 300*time.Millisecond:
			draw("Voice connection failed. Check your network and try again.", suggestion)
		case held && as == "silence":
			draw("listening…", "▁")
		case held:
			draw("listening…", "\x1b[2m"+strings.Join(said[:min(len(said), int(time.Since(began)/(40*time.Millisecond)))], " ")+"\x1b[0;34m▅\x1b[0m")
		case as == "silence":
			draw("No speech detected.", suggestion)
		default:
			draw("Transcribing…", "\x1b[2mrebase the work tree and run the tests\x1b[0m")
			time.Sleep(100 * time.Millisecond)
			draw("", "Rebase the worktree and run the tests.")
			time.Sleep(time.Minute)
		}
	}
}

func dictating(t *testing.T, as string) (Dictation, func() string) {
	keys := t.TempDir() + "/keys"
	return Dictation{Executable: os.Args[0], Dir: t.TempDir(), Locale: "en-GB", Env: append(os.Environ(), "DICTATION_STANDIN="+as, "DICTATION_KEYS="+keys)}, func() string {
		data, _ := os.ReadFile(keys)
		return string(data)
	}
}

func TestDictationReadsWhatClaudeCodeHearsAndPressesOnlySpace(t *testing.T) {
	d, keys := dictating(t, "speech")
	stop := make(chan struct{})
	var heard []Heard
	words, err := d.Listen(context.Background(), stop, func(h Heard) {
		if heard = append(heard, h); h.Words == "rebase the work tree and run the tests" {
			close(stop)
		}
	})
	if err != nil || words != "Rebase the worktree and run the tests." {
		t.Errorf("heard %q, %v", words, err)
	}
	if len(heard) < 2 || heard[len(heard)-1].Level != 5 {
		t.Errorf("on the way it heard %+v", heard)
	}
	if other := keys(); other != "" {
		t.Errorf("Claude Code was given the keys %s", other)
	}
}

func TestDictationGivesUpWithoutAnsweringAQuestion(t *testing.T) {
	d, keys := dictating(t, "trust")
	if _, err := d.Listen(context.Background(), nil, func(Heard) { t.Error("it began to listen") }); !errors.Is(err, ErrUntrusted) {
		t.Errorf("err = %v", err)
	}
	if pressed := keys(); pressed != "" {
		t.Errorf("the question about the folder was given the keys %s", pressed)
	}
}

func TestDictationSaysWhyClaudeCodeCannotListen(t *testing.T) {
	for as, want := range map[string]string{
		"signedout": "Voice mode needs a Claude.ai account. Run /login to sign in.",
		"off":       "Claude Code did not start listening.",
	} {
		d, _ := dictating(t, as)
		var deaf Deaf
		if _, err := d.Listen(context.Background(), nil, func(Heard) { t.Error(as, "began to listen") }); !errors.As(err, &deaf) || deaf.Why != want {
			t.Errorf("%s: err = %v", as, err)
		}
	}
	d, _ := dictating(t, "speech")
	d.Locale = "zh-CN"
	var deaf Deaf
	if _, err := d.Listen(context.Background(), nil, func(Heard) {}); !errors.As(err, &deaf) {
		t.Errorf("a language it does not know: %v", err)
	}
}

func TestDictationEndsByItselfAndKeepsTheWords(t *testing.T) {
	d, _ := dictating(t, "breaks")
	words, err := d.Listen(context.Background(), nil, func(Heard) {})
	if !strings.HasPrefix(words, "rebase the") || err == nil || !strings.HasPrefix(err.Error(), "Voice connection failed") {
		t.Errorf("a broken connection left %q, %v", words, err)
	}

	was := quietLimit
	quietLimit = 300 * time.Millisecond
	defer func() { quietLimit = was }()
	d, _ = dictating(t, "silence")
	if words, err := d.Listen(context.Background(), nil, func(Heard) {}); words != "" || !errors.Is(err, ErrSilence) {
		t.Errorf("silence gave %q, %v", words, err)
	}
}

func TestDictationIsTurnedOnForOneStartOnly(t *testing.T) {
	// The settings go with the start and never into the person's own file.
	dir := t.TempDir()
	said := dir + "/args"
	program := dir + "/claude"
	if err := os.WriteFile(program, []byte("#!/bin/sh\nfor a; do echo \"$a\"; done > '"+said+"'\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	_, _ = Dictation{Executable: program, Dir: dir, Locale: "pt-BR"}.Listen(context.Background(), nil, func(Heard) {})
	data, err := os.ReadFile(said)
	if err != nil {
		t.Fatal(err)
	}
	args := strings.Split(string(data), "\n")
	var settings struct {
		Language        string
		DisableAllHooks bool
		Voice           struct {
			Enabled, AutoSubmit bool
			Mode                string
		}
	}
	if args[0] != "--settings" || json.Unmarshal([]byte(args[1]), &settings) != nil {
		t.Fatalf("args = %q", args)
	}
	if v := settings.Voice; !v.Enabled || v.AutoSubmit || v.Mode != "hold" || settings.Language != "pt" || !settings.DisableAllHooks {
		t.Errorf("settings = %+v", settings)
	}
	if !strings.Contains(string(data), "--permission-mode\nmanual\n--strict-mcp-config\n") {
		t.Errorf("args = %q", args)
	}
}
