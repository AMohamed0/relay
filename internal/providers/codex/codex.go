// Package codex adapts the Codex CLI to Relay: how to launch it so that it
// reports to Relay, and how to read what it reports.
//
// Verified against Codex CLI 0.177.4. Hooks given with -c are picked up, and
// Codex asks the person to review and trust them before they run. It keeps
// that trust by hook name and content, so the same hooks are not asked about
// again. The payloads captured from that version are in tests/fixtures.
package codex

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/AMohamed0/relay/internal/events"
)

// Provider is the name Relay stores for Codex.
const Provider = "codex"

// kinds maps the hooks Relay listens to. Launch subscribes to exactly these.
var kinds = map[string]events.Kind{
	"SessionStart":      events.SessionStarted,
	"SessionEnd":        events.SessionEnded,
	"UserPromptSubmit":  events.PromptSubmitted,
	"PreToolUse":        events.ToolStarted,
	"PostToolUse":       events.ToolFinished,
	"PermissionRequest": events.ApprovalRequested,
	"Interrupt":         events.Interrupted,
	"Stop":              events.TurnEnded,
	"SubagentStart":     events.HelperStarted,
	"SubagentStop":      events.HelperEnded,
}

// Parse reads one hook payload. It keeps what Relay acts on and drops the
// rest: prompts, tool output and transcript paths stay with Codex.
func Parse(payload []byte) (events.Event, error) {
	var hook struct {
		Name      string `json:"hook_event_name"`
		Session   string `json:"session_id"`
		Turn      string `json:"turn_id"`
		Tool      string `json:"tool_name"`
		ToolUse   string `json:"tool_use_id"`
		ToolInput struct {
			Command string `json:"command"`
		} `json:"tool_input"`
		Source  string `json:"source"`
		Reason  string `json:"reason"`
		Message string `json:"last_assistant_message"`
		Agent   string `json:"agent_id"`
	}
	if err := json.Unmarshal(payload, &hook); err != nil {
		return events.Event{}, fmt.Errorf("codex: malformed hook payload: %w", err)
	}
	kind, ok := kinds[hook.Name]
	if !ok {
		return events.Event{}, fmt.Errorf("codex: hook %q: %w", hook.Name, events.ErrIgnored)
	}
	if hook.Session == "" {
		return events.Event{}, errors.New("codex: hook payload has no session")
	}
	sum := sha256.Sum256(payload)
	event := events.Event{
		Kind: kind, Provider: Provider, Session: hook.Session, Turn: hook.Turn,
		Tool: hook.Tool, ToolUse: hook.ToolUse, Helper: hook.Agent,
		Digest: hex.EncodeToString(sum[:]),
	}
	switch kind {
	case events.ApprovalRequested:
		event.Detail = hook.ToolInput.Command
	case events.SessionStarted:
		event.Detail = hook.Source
	case events.SessionEnded:
		event.Detail = hook.Reason
	case events.TurnEnded:
		event.Result = hook.Message
	}
	return event, nil
}

// Sandboxes Relay may start Codex in. Full access is not offered: Relay never
// removes a provider's own limits.
var sandboxes = []string{"read-only", "workspace-write"}

// Launch describes how to start Codex for one Relay session.
type Launch struct {
	// Executable is the absolute path to codex.
	Executable string
	// Reporter is the absolute path to the relay executable.
	Reporter string
	// Sandbox is read-only or workspace-write.
	Sandbox string
	// Model is a model name such as gpt-6.2-sol. Empty leaves the person's
	// own default in place.
	Model string
	// Resume is the ID of an earlier session to carry on with.
	Resume string
	// Effort is the reasoning effort: low, medium, high or xhigh. Empty
	// leaves the person's own default in place.
	Effort string
}

// efforts are the reasoning efforts Relay passes to Codex.
var efforts = []string{"low", "medium", "high", "xhigh"}

// Efforts returns the reasoning efforts Relay passes to Codex.
func Efforts() []string { return slices.Clone(efforts) }

// Check reports what Relay will not start Codex with, or nil.
func (l Launch) Check() error {
	if !filepath.IsAbs(l.Executable) {
		return errors.New("codex: launch needs an absolute executable path")
	}
	if !slices.Contains(sandboxes, l.Sandbox) {
		return errors.New("codex: launch needs a sandbox Relay supports")
	}
	if l.Resume != "" && !events.SafeID(l.Resume) {
		return fmt.Errorf("codex: launch: %w", events.ErrUnsafeID)
	}
	if l.Effort != "" && !slices.Contains(efforts, l.Effort) {
		return errors.New("codex: launch needs a reasoning effort Relay supports")
	}
	return nil
}

// Argv returns the program and arguments to hand to the terminal host. The
// hooks travel as config overrides, so nothing is written to the person's
// Codex files. Codex shows its own "Hooks need review" prompt until the
// person trusts them, and Relay never bypasses that.
func (l Launch) Argv() ([]string, error) {
	if !filepath.IsAbs(l.Executable) || !filepath.IsAbs(l.Reporter) {
		return nil, errors.New("codex: launch needs absolute executable and reporter paths")
	}
	if !slices.Contains(sandboxes, l.Sandbox) {
		return nil, errors.New("codex: launch needs a sandbox Relay supports")
	}
	// The conversation to resume is the last argument, with no option before
	// it to say what it is. One that looked like an option would be read as one.
	if l.Resume != "" && !events.SafeID(l.Resume) {
		return nil, fmt.Errorf("codex: launch: %w", events.ErrUnsafeID)
	}
	// Approval is always on-request. The other policy, never, would stop
	// Codex from asking the person at all.
	argv := []string{l.Executable}
	if l.Resume != "" {
		argv = append(argv, "resume")
	}
	argv = append(argv, "--sandbox", l.Sandbox, "--ask-for-approval", "on-request")
	if l.Model != "" {
		argv = append(argv, "--model", l.Model)
	}
	if l.Effort != "" {
		if !slices.Contains(efforts, l.Effort) {
			return nil, errors.New("codex: launch needs a reasoning effort Relay supports")
		}
		argv = append(argv, "-c", "model_reasoning_effort="+tomlString(l.Effort))
	}
	command := tomlString(shellQuote(l.Reporter) + " hook " + Provider)
	names := make([]string, 0, len(kinds))
	for name := range kinds {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		argv = append(argv, "-c", "hooks."+name+"=[{hooks=[{type=\"command\",command="+command+",timeout=10}]}]")
	}
	if l.Resume != "" {
		argv = append(argv, l.Resume)
	}
	return argv, nil
}

// tomlString writes s as a TOML basic string.
func tomlString(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}

// shellQuote makes a path safe as one word of a POSIX shell command.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
