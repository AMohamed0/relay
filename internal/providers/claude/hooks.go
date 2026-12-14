// Package claude adapts Claude Code to Relay: how to launch it so that it
// reports to Relay, and how to read what it reports.
//
// The hook names and payload fields were verified against Claude Code 2.1.346.
// The payloads captured from that version are in tests/fixtures.
package claude

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/AMohamed0/relay/internal/events"
)

// Provider is the name Relay stores for Claude Code.
const Provider = "claude"

// kinds maps the hooks Relay listens to. Launch settings subscribe to exactly these.
var kinds = map[string]events.Kind{
	"SessionStart":       events.SessionStarted,
	"SessionEnd":         events.SessionEnded,
	"UserPromptSubmit":   events.PromptSubmitted,
	"PreToolUse":         events.ToolStarted,
	"PostToolUse":        events.ToolFinished,
	"PostToolUseFailure": events.ToolFailed,
	"PermissionRequest":  events.ApprovalRequested,
	"PermissionDenied":   events.ApprovalDenied,
	"Notification":       events.Attention,
	"Interrupt":          events.Interrupted,
	"Stop":               events.TurnEnded,
	"StopFailure":        events.TurnFailed,
	"SubagentStart":      events.HelperStarted,
	"SubagentStop":       events.HelperEnded,
}

// Parse reads one hook payload. It keeps what Relay acts on and drops the
// rest: prompts, tool output and transcript paths stay with Claude Code.
func Parse(payload []byte) (events.Event, error) {
	var hook struct {
		Name      string `json:"hook_event_name"`
		Session   string `json:"session_id"`
		Prompt    string `json:"prompt_id"`
		Tool      string `json:"tool_name"`
		ToolUse   string `json:"tool_use_id"`
		ToolInput struct {
			Command string `json:"command"`
			File    string `json:"file_path"`
		} `json:"tool_input"`
		Source  string `json:"source"`
		Reason  string `json:"reason"`
		Notice  string `json:"notification_type"`
		Message string `json:"last_assistant_message"`
		Agent   string `json:"agent_id"`
	}
	if err := json.Unmarshal(payload, &hook); err != nil {
		return events.Event{}, fmt.Errorf("claude: malformed hook payload: %w", err)
	}
	kind, ok := kinds[hook.Name]
	if !ok {
		return events.Event{}, fmt.Errorf("claude: hook %q: %w", hook.Name, events.ErrIgnored)
	}
	if hook.Session == "" {
		return events.Event{}, errors.New("claude: hook payload has no session")
	}
	sum := sha256.Sum256(payload)
	event := events.Event{
		Kind: kind, Provider: Provider, Session: hook.Session, Turn: hook.Prompt,
		Tool: hook.Tool, ToolUse: hook.ToolUse, Helper: hook.Agent,
		Digest: hex.EncodeToString(sum[:]),
	}
	switch kind {
	case events.ApprovalRequested, events.ApprovalDenied:
		// What the person is asked to allow: the command, else the file, else the tool.
		event.Detail = hook.ToolInput.Command
		if event.Detail == "" {
			event.Detail = hook.ToolInput.File
		}
	case events.SessionStarted:
		event.Detail = hook.Source
	case events.SessionEnded, events.Interrupted:
		event.Detail = hook.Reason
	case events.Attention:
		event.Detail = hook.Notice
	case events.TurnEnded:
		event.Result = hook.Message
	}
	return event, nil
}
