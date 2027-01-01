// Package claude adapts Claude Code to Relay: how to start it without its
// screen, and how to read the conversation it reports.
package claude

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/AMohamed0/relay/internal/events"
	"github.com/AMohamed0/relay/internal/models"
)

// Provider is the name Relay stores for Claude Code.
const Provider = "claude"

// Permission modes Relay may start Claude Code in by itself: each of them
// leaves Claude Code's own checks in place. The mode that skips them is in
// modes.go, and only the person picks it.
var modes = []string{"manual", "acceptEdits", "plan", "auto", "dontAsk"}

// Launch describes how to start Claude Code for one Relay session.
type Launch struct {
	// Executable is the absolute path to claude.
	Executable string
	// Settings is the absolute path to a settings file made by ChatSettings.
	Settings string
	// Inline is the settings themselves, as JSON. It takes the place of the file.
	Inline string
	// NoServers starts Claude Code without any MCP server.
	NoServers bool
	// Mode is the permission mode. It is always passed, because the person's
	// own default may be a mode that asks for nothing.
	Mode string
	// SessionID is the conversation ID Claude Code should use, a UUID. Empty
	// lets Claude Code choose one.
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
	// Fork carries the conversation named by Resume on as a copy under
	// SessionID, and leaves the one it was copied from as it is.
	Fork bool
	// AddDirs are extra working directories passed with --add-dir.
	AddDirs []string
	// Chrome enables Claude in Chrome (--chrome) and IDE enables IDE sync (--ide).
	Chrome bool
	IDE    bool
	// Teleport resumes a cloud teleport session (--teleport [session]).
	Teleport string
	// MCPConfig is an absolute path to a session-scoped MCP config JSON file
	// passed via --mcp-config (e.g. Relay's built-in "relay mcp" server).
	MCPConfig string
	// AppendSystemPrompt appends session-scoped instructions via
	// --append-system-prompt without touching user settings or CLAUDE.md.
	AppendSystemPrompt string
	// Unattended starts a session nobody watches, which only reads: in
	// Claude Code's auto mode, whatever Mode says, without its tools for
	// changing files, with no MCP server but Relay's own, and with Claude
	// Code itself refusing what it would otherwise ask.
	Unattended bool
}

// denied are the tools and commands an unattended session goes without. Claude
// Code 2.1.354 matches a command rule against the text as typed, so a commit or
// push in another folder needs a rule of its own. Git written some other way is
// left to auto mode's own check.
var denied = strings.Join([]string{
	"Edit", "Write", "NotebookEdit",
	"Bash(git commit:*)", "Bash(git push:*)",
	"Bash(git -C * commit)", "Bash(git -C * commit *)",
	"Bash(git -C * push)", "Bash(git -C * push *)",
}, ",")

// efforts are the thinking levels offered until Claude Code has said which
// ones its models have.
var efforts = []string{"low", "medium", "high", "xhigh", "max"}

// Efforts returns the thinking levels offered until Claude Code has said more.
func Efforts() []string { return slices.Clone(efforts) }

// ChatArgv is the command line that starts Claude Code without its screen.
// Permission requests come to Relay over standard input and output, and the
// permission mode still decides what needs one.
func (l Launch) ChatArgv() ([]string, error) {
	mode := l.Mode
	if l.Unattended {
		mode = "auto"
	}
	argv := []string{"--print", "--verbose",
		"--input-format", "stream-json", "--output-format", "stream-json",
		"--include-partial-messages", "--replay-user-messages",
		// The lines its terminal shows for hooks, subagent text, and the prompt it suggests next.
		"--include-hook-events", "--prompt-suggestions", "--forward-subagent-text",
		"--permission-prompt-tool", "stdio", allowSkippingFlag}
	var limits []string
	if l.Unattended {
		limits = append(limits, "--permission-prompts", "none", "--strict-mcp-config", "--disallowedTools", denied)
	}
	return l.argv(mode, argv, limits)
}

// TerminalArgv is the command line that starts Claude Code with its screen.
func (l Launch) TerminalArgv() ([]string, error) { return l.argv(l.Mode, nil, nil) }

// argv is the command line for both ways to start it: what sets them apart
// comes first, and limits after the permission mode they are for.
func (l Launch) argv(mode string, first, limits []string) ([]string, error) {
	if !filepath.IsAbs(l.Executable) || !filepath.IsAbs(l.Settings) {
		return nil, errors.New("claude: launch needs absolute executable and settings paths")
	}
	if !slices.Contains(modes, l.Mode) && !Open(l.Mode) {
		return nil, errors.New("claude: launch needs a permission mode Relay supports")
	}
	argv := append([]string{l.Executable}, first...)
	argv = append(argv, "--settings", cmp.Or(l.Inline, l.Settings), "--permission-mode", mode)
	argv = append(argv, limits...)
	if l.NoServers {
		argv = append(argv, "--strict-mcp-config", "--mcp-config", `{"mcpServers":{}}`)
	}
	for _, dir := range l.AddDirs {
		if !filepath.IsAbs(dir) {
			return nil, errors.New("claude: --add-dir paths must be absolute")
		}
		argv = append(argv, "--add-dir", dir)
	}
	if l.Chrome {
		argv = append(argv, "--chrome")
	}
	if l.IDE {
		argv = append(argv, "--ide")
	}
	if l.Teleport != "" {
		if !events.SafeID(l.Teleport) {
			return nil, fmt.Errorf("claude: teleport: %w", events.ErrUnsafeID)
		}
		argv = append(argv, "--teleport", l.Teleport)
	}
	if l.MCPConfig != "" {
		if !filepath.IsAbs(l.MCPConfig) {
			return nil, errors.New("claude: --mcp-config path must be absolute")
		}
		argv = append(argv, "--mcp-config", l.MCPConfig)
	}
	if l.AppendSystemPrompt != "" {
		argv = append(argv, "--append-system-prompt", l.AppendSystemPrompt)
	}
	if l.Model != "" {
		argv = append(argv, "--model", l.Model)
	}
	if l.Effort != "" {
		if !models.IsLevel(l.Effort) {
			return nil, errors.New("claude: launch needs a thinking level Claude Code accepts")
		}
		argv = append(argv, "--effort", l.Effort)
	}
	switch {
	case l.Fork && (l.Resume == "" || l.SessionID == ""):
		return nil, errors.New("claude: a fork needs the conversation to copy and a name for the copy")
	case l.Fork && events.SafeID(l.Resume) && events.SafeID(l.SessionID):
		return append(argv, "--resume", l.Resume, "--fork-session", "--session-id", l.SessionID), nil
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

// ChatSettings returns the settings file for Claude Code run without its
// screen. reporter is the absolute path to the relay executable. The host
// tells Relay what happens, so the file holds nothing that runs.
//
// One allow rule lets a session run Relay's own task command without Claude
// Code asking first, which is how a worker reports by itself. The person
// chose this on 14 December 2026. The rule is the reporter as a task's brief
// writes it, quotes and all: Claude Code 2.1.346 matches a rule against the
// command as typed, and an unquoted rule misses a path with a space in it.
// It covers that one command alone. Claude Code checks each part of a chained
// command by itself and refuses a command substitution inside it, so nothing
// else runs under the rule.
//
// The file also asks for summaries of Claude Code's thinking, which the
// window shows folded. Without the setting the thinking arrives empty. Claude
// Code 2.1.347 honours it in print mode, though its documentation names only
// interactive sessions.
func ChatSettings(reporter string) ([]byte, error) {
	if !filepath.IsAbs(reporter) {
		return nil, errors.New("claude: settings need an absolute reporter path")
	}
	return json.MarshalIndent(map[string]any{
		"permissions": map[string][]string{
			"allow": {
				"Bash(" + shellQuote(reporter) + " task *)",
				"mcp__relay__*",
			},
		},
		"showThinkingSummaries": true,
	}, "", "  ")
}

// MCPConfigJSON returns a session-scoped --mcp-config JSON document mounting
// Relay's built-in stdio MCP server ("relay mcp").
func MCPConfigJSON(reporter string) ([]byte, error) {
	if !filepath.IsAbs(reporter) {
		return nil, errors.New("claude: mcp config needs an absolute reporter path")
	}
	return json.MarshalIndent(map[string]any{
		"mcpServers": map[string]any{
			"relay": map[string]any{
				"command": reporter,
				"args":    []string{"mcp"},
			},
		},
	}, "", "  ")
}

// shellQuote makes a path safe as one word of a POSIX shell command.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
