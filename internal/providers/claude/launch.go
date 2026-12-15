package claude

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/AMohamed0/relay/internal/events"
)

// Permission modes Relay may start Claude Code in. Bypassing permissions is
// deliberately absent: Relay never removes a provider's own checks.
var modes = []string{"manual", "acceptEdits", "plan", "auto"}

// Launch describes how to start Claude Code for one Relay session.
type Launch struct {
	// Executable is the absolute path to claude.
	Executable string
	// Settings is the absolute path to a settings file made by Settings.
	Settings string
	// Mode is the permission mode. It is always passed, because the person's
	// own default may be a mode that asks for nothing.
	Mode string
	// SessionID is the conversation ID Claude Code should use, a UUID. Empty
	// lets Claude Code choose one, which Relay then learns from the first hook.
	SessionID string
	// Model is a model name or alias such as fable, opus or haiku. Empty
	// leaves the person's own default in place.
	Model string
	// Resume is the ID of an earlier conversation to carry on with. It takes
	// the place of SessionID.
	Resume string
	// Effort is the thinking level: low, medium, high, xhigh or max. Empty
	// leaves the person's own default in place.
	Effort string
}

// efforts are the thinking levels Claude Code accepts.
var efforts = []string{"low", "medium", "high", "xhigh", "max"}

// Efforts returns the thinking levels Relay passes to Claude Code.
func Efforts() []string { return slices.Clone(efforts) }

// Argv returns the program and arguments to hand to the terminal host.
func (l Launch) Argv() ([]string, error) {
	if !filepath.IsAbs(l.Executable) || !filepath.IsAbs(l.Settings) {
		return nil, errors.New("claude: launch needs absolute executable and settings paths")
	}
	if !slices.Contains(modes, l.Mode) {
		return nil, errors.New("claude: launch needs a permission mode Relay supports")
	}
	argv := []string{l.Executable, "--settings", l.Settings, "--permission-mode", l.Mode}
	if l.Model != "" {
		argv = append(argv, "--model", l.Model)
	}
	if l.Effort != "" {
		if !slices.Contains(efforts, l.Effort) {
			return nil, errors.New("claude: launch needs a thinking level Claude Code accepts")
		}
		argv = append(argv, "--effort", l.Effort)
	}
	switch {
	case l.Resume != "" && l.SessionID != "":
		return nil, errors.New("claude: launch can name a new conversation or resume one, not both")
	case (l.Resume != "" && !events.SafeID(l.Resume)) || (l.SessionID != "" && !events.SafeID(l.SessionID)):
		return nil, fmt.Errorf("claude: launch: %w", events.ErrUnsafeID)
	case l.Resume != "":
		argv = append(argv, "--resume", l.Resume)
	case l.SessionID != "":
		argv = append(argv, "--session-id", l.SessionID)
	}
	return argv, nil
}

// Settings returns the settings file that makes Claude Code report to Relay.
// reporter is the absolute path to the relay executable. The hooks print
// nothing, so they can never answer a permission prompt or block a turn.
//
// The status line is how Claude Code tells of its subscription limits: it
// hands them to whichever command draws the line. Settings given with
// --settings rank above the person's own, so in a session Relay starts this
// line takes the place of theirs. Their settings file is never touched.
//
// One allow rule lets a session run Relay's own task command without Claude
// Code asking first, which is how a worker reports by itself. The person
// chose this on 14 December 2026. The rule is the reporter as a task's brief
// writes it, quotes and all: Claude Code 2.1.346 matches a rule against the
// command as typed, and an unquoted rule misses a path with a space in it.
// It covers that one command alone. Claude Code checks each part of a chained
// command by itself and refuses a command substitution inside it, so nothing
// else runs under the rule.
func Settings(reporter string) ([]byte, error) {
	if !filepath.IsAbs(reporter) {
		return nil, errors.New("claude: settings need an absolute reporter path")
	}
	type hook struct {
		Type    string `json:"type"`
		Command string `json:"command"`
		Timeout int    `json:"timeout"`
	}
	type group struct {
		Hooks []hook `json:"hooks"`
	}
	command := shellQuote(reporter) + " hook " + Provider
	hooks := map[string][]group{}
	for name := range kinds {
		hooks[name] = []group{{Hooks: []hook{{Type: "command", Command: command, Timeout: 10}}}}
	}
	return json.MarshalIndent(map[string]any{
		"hooks":       hooks,
		"statusLine":  map[string]string{"type": "command", "command": shellQuote(reporter) + " statusline " + Provider},
		"permissions": map[string][]string{"allow": {"Bash(" + shellQuote(reporter) + " task *)"}},
	}, "", "  ")
}

// ChatSettings returns the settings file for Claude Code run without its
// screen. There the host tells Relay what happens, so no hooks are needed,
// and Claude Code draws no status line. What is left is the one allow rule
// described at Settings: a session may run Relay's own task command without
// being asked, which is how a worker reports by itself.
//
// It also asks for summaries of Claude Code's thinking, which the window
// shows folded. Without the setting the thinking arrives empty. Claude Code
// 2.1.347 honours it in print mode, though its documentation names only
// interactive sessions.
func ChatSettings(reporter string) ([]byte, error) {
	if !filepath.IsAbs(reporter) {
		return nil, errors.New("claude: settings need an absolute reporter path")
	}
	return json.MarshalIndent(map[string]any{
		"permissions":           map[string][]string{"allow": {"Bash(" + shellQuote(reporter) + " task *)"}},
		"showThinkingSummaries": true,
	}, "", "  ")
}

// shellQuote makes a path safe as one word of a POSIX shell command.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
