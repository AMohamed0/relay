package claude

import (
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"github.com/AMohamed0/relay/internal/chat"
)

// Each panel is laid out from what Claude Code hands out for it, in the
// words and numbers of its terminal.
func TestPanelsAreLaidOutFromClaudeCodesOwnFacts(t *testing.T) {
	context := contextCard(json.RawMessage(`{"categories":[{"name":"System prompt","tokens":4205},{"name":"Messages","tokens":1273},{"name":"Free space","tokens":934391}],"totalTokens":32650,"maxTokens":1000000,"percentage":3,"model":"claude-fable-5-2"}`))
	if context.Title != "Context Usage" || context.Lead != "claude-fable-5-2 · 33k/1M tokens (3%)" || !reflect.DeepEqual(context.Sections[0].Rows[0], chat.Row{Label: "System prompt", Value: "4.2k tokens", Note: "0.4%"}) || context.Sections[0].Rows[2].Value != "934k tokens" {
		t.Errorf("context: %+v", context)
	}

	now := time.Date(2026, 12, 16, 9, 0, 0, 0, time.Local)
	later := now.Add(3 * time.Hour).Format(time.RFC3339Nano)
	usage := usageCard(json.RawMessage(`{"session":{"total_cost_usd":0.126,"total_api_duration_ms":61000,"total_duration_ms":3600000,"total_lines_added":12,"total_lines_removed":3},"subscription_type":"max",
	"rate_limits":{"five_hour":{"utilization":27,"resets_at":"`+later+`"},"seven_day":{"utilization":48,"resets_at":"2026-12-21T19:59:59.742829+00:00"},"seven_day_opus":null}}`), now)
	session, limits := usage.Sections[0].Rows, usage.Sections[1]
	if session[0].Value != "$0.13" || session[1].Value != "1m1s" || session[3].Value != "12 lines added, 3 lines removed" || limits.Title != "Plan limits (max)" || len(limits.Rows) != 2 ||
		!reflect.DeepEqual(limits.Rows[0], chat.Row{Label: "Current session", Value: "27% used", Note: "Resets 12:00pm"}) || limits.Rows[1].Value != "48% used" {
		t.Errorf("usage: %+v", usage)
	}

	servers := serversCard(json.RawMessage(`{"mcpServers":[{"name":"docs","status":"connected","transport":"http","scope":"user"},{"name":"db","status":"failed","error":"refused","transport":"stdio","scope":"project"},{"name":"mail","status":"needs-auth"}]}`))
	rows := servers.Sections[0].Rows
	if servers.Lead != "3 servers" || rows[0].Label != "docs" || rows[0].Value != "✔ connected" || rows[0].Note != "http · user settings" || len(rows[0].Actions) != 2 || rows[1].Value != "✘ failed: refused" || !rows[1].Warn || !rows[2].Warn || len(rows[2].Actions) != 2 {
		t.Errorf("servers: %+v", servers)
	}
	if none := serversCard(json.RawMessage(`{"mcpServers":[]}`)); none.Lead != "No MCP servers configured." {
		t.Errorf("no servers: %+v", none)
	}

	hooks := hooksCard(json.RawMessage(`{"hooks":[{"event":"SessionStart","matcher":"","displayText":"say hello","sourceLabel":"User settings"},{"event":"PreToolUse","matcher":"Bash","displayText":"check","sourceLabel":"Project settings"},{"event":"SessionStart","matcher":"resume","displayText":"again","sourceLabel":"User settings"}]}`))
	if hooks.Lead != "3 hooks configured" || len(hooks.Sections) != 2 || hooks.Sections[0].Title != "SessionStart" || len(hooks.Sections[0].Rows) != 2 || !reflect.DeepEqual(hooks.Sections[0].Rows[0], chat.Row{Label: "(all)", Value: "say hello", Note: "User settings"}) {
		t.Errorf("hooks: %+v", hooks)
	}

	rules := rulesCard(json.RawMessage(`{"state":{"rules":[{"behavior":"deny","source":"projectSettings","rule":"Read(.env)"},{"behavior":"allow","source":"userSettings","rule":"Bash(git push *)"},{"behavior":"allow","source":"localSettings","rule":"Bash(touch probe.txt)"}]}}`))
	if rules.Lead != "3 rules" || len(rules.Sections) != 2 || rules.Sections[0].Title != "Allow" || !reflect.DeepEqual(rules.Sections[0].Rows[1], chat.Row{Label: "Bash(touch probe.txt)", Note: "Local settings"}) || rules.Sections[1].Title != "Deny" {
		t.Errorf("rules: %+v", rules)
	}
	for name, card := range map[string]*chat.Card{"status": statusCard(json.RawMessage(`{}`)), "context": contextCard(json.RawMessage(`[]`))} {
		if card != nil {
			t.Errorf("%s made a card of an answer that holds nothing", name)
		}
	}
}
