package claude

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/AMohamed0/relay/internal/chat"
)

// cardRequest starts the ID of each request made to draw one of Claude
// Code's panels. The command's name follows it.
const cardRequest = "relay-card-"

// panels are the commands whose answer in Claude Code's terminal is a panel
// on its screen. Without the screen Claude Code hands the same facts to
// whoever asks, and Relay lays them out as a card. Each command names the
// request that holds its facts.
var panels = map[string]map[string]any{
	"status":        {"subtype": "get_status"},
	"context":       {"subtype": "get_context_usage", "detail": "summary"},
	"usage":         {"subtype": "get_usage"},
	"cost":          {"subtype": "get_usage"},
	"stats":         {"subtype": "get_usage"},
	"mcp":           {"subtype": "mcp_status"},
	"hooks":         {"subtype": "get_hooks_listing"},
	"permissions":   {"subtype": "list_permission_rules"},
	"allowed-tools": {"subtype": "list_permission_rules"},
}

// panel asks Claude Code for the facts behind one of its panels.
func (c *Chat) panel(name string) error {
	return c.write(map[string]any{"type": "control_request", "request_id": cardRequest + name + ":" + rand.Text(), "request": panels[name]})
}

// reported lays out what Claude Code answered as the card of the command
// that asked. An answer Relay cannot read is said so, in place of a card.
func (c *Chat) reported(id string, ok bool, raw json.RawMessage, problem string) {
	name, _, _ := strings.Cut(strings.TrimPrefix(id, cardRequest), ":")
	var card *chat.Card
	if ok {
		switch panels[name]["subtype"] {
		case "get_status":
			card = statusCard(raw)
		case "get_context_usage":
			card = contextCard(raw)
		case "get_usage":
			card = usageCard(raw, c.now())
		case "mcp_status":
			card = serversCard(raw)
		case "get_hooks_listing":
			card = hooksCard(raw)
		case "list_permission_rules":
			card = rulesCard(raw)
		}
	}
	if card == nil {
		text := "Claude Code could not report /" + name + "."
		if problem != "" {
			text = "Claude Code could not report /" + name + ": " + problem
		}
		c.to.Put(chat.Item{ID: "notice:" + id, Kind: chat.KindNotice, Text: text, Warn: true, Done: true})
		return
	}
	c.to.Put(chat.Item{ID: "card:" + id, Kind: chat.KindCard, Card: card, Done: true, AtMs: c.now().UnixMilli()})
}

// statusCard is /status: Claude Code's own sections and rows, as it gives them.
func statusCard(raw json.RawMessage) *chat.Card {
	var r struct {
		Sections []struct {
			Title string
			Rows  []struct{ Label, Value string }
		}
	}
	if json.Unmarshal(raw, &r) != nil || len(r.Sections) == 0 {
		return nil
	}
	card := &chat.Card{Title: "Status"}
	for _, s := range r.Sections {
		section := chat.Section{Title: s.Title}
		for _, row := range s.Rows {
			section.Rows = append(section.Rows, chat.Row{Label: row.Label, Value: row.Value})
		}
		card.Sections = append(card.Sections, section)
	}
	return card
}

// tokens writes a count of tokens the way Claude Code's panels do: 950, 4.2k, 33k, 1M.
func tokens(n int64) string {
	switch {
	case n < 1000:
		return strconv.FormatInt(n, 10)
	case n < 10_000:
		return strings.TrimSuffix(strconv.FormatFloat(float64(n)/1000, 'f', 1, 64), ".0") + "k"
	case n < 1_000_000:
		return strconv.FormatInt((n+500)/1000, 10) + "k"
	}
	return strings.TrimSuffix(strconv.FormatFloat(float64(n)/1_000_000, 'f', 1, 64), ".0") + "M"
}

// contextCard is /context: the model, how full its context is, and what fills it.
func contextCard(raw json.RawMessage) *chat.Card {
	var r struct {
		Categories []struct {
			Name   string
			Tokens int64
		}
		Total      int64 `json:"totalTokens"`
		Max        int64 `json:"maxTokens"`
		Percentage float64
		Model      string
	}
	if json.Unmarshal(raw, &r) != nil || r.Max <= 0 {
		return nil
	}
	card := &chat.Card{Title: "Context Usage", Lead: fmt.Sprintf("%s · %s/%s tokens (%.0f%%)", r.Model, tokens(r.Total), tokens(r.Max), r.Percentage)}
	section := chat.Section{}
	for _, category := range r.Categories {
		share := float64(category.Tokens) * 100 / float64(r.Max)
		section.Rows = append(section.Rows, chat.Row{Label: category.Name, Value: tokens(category.Tokens) + " tokens", Note: strconv.FormatFloat(share, 'f', 1, 64) + "%"})
	}
	card.Sections = []chat.Section{section}
	return card
}

// usageCard is /usage: what the session cost and how much of each limit of
// the plan is used, with when it resets.
func usageCard(raw json.RawMessage, now time.Time) *chat.Card {
	type window struct {
		Used   *float64 `json:"utilization"`
		Resets string   `json:"resets_at"`
	}
	var r struct {
		Session struct {
			Cost    float64 `json:"total_cost_usd"`
			API     int64   `json:"total_api_duration_ms"`
			Wall    int64   `json:"total_duration_ms"`
			Added   int64   `json:"total_lines_added"`
			Removed int64   `json:"total_lines_removed"`
		}
		Plan   string `json:"subscription_type"`
		Limits struct {
			Five   *window `json:"five_hour"`
			Week   *window `json:"seven_day"`
			Opus   *window `json:"seven_day_opus"`
			Sonnet *window `json:"seven_day_sonnet"`
		} `json:"rate_limits"`
	}
	if json.Unmarshal(raw, &r) != nil {
		return nil
	}
	seconds := func(ms int64) string { return (time.Duration(ms) * time.Millisecond).Round(time.Second).String() }
	card := &chat.Card{Title: "Usage", Sections: []chat.Section{{Title: "Session", Rows: []chat.Row{
		{Label: "Total cost", Value: fmt.Sprintf("$%.2f", r.Session.Cost)},
		{Label: "Total duration (API)", Value: seconds(r.Session.API)},
		{Label: "Total duration (wall)", Value: seconds(r.Session.Wall)},
		{Label: "Total code changes", Value: fmt.Sprintf("%d lines added, %d lines removed", r.Session.Added, r.Session.Removed)},
	}}}}
	limits := chat.Section{Title: "Plan limits"}
	if r.Plan != "" {
		limits.Title = "Plan limits (" + r.Plan + ")"
	}
	for _, one := range []struct {
		label string
		w     *window
	}{{"Current session", r.Limits.Five}, {"Current week (all models)", r.Limits.Week}, {"Current week (Opus)", r.Limits.Opus}, {"Current week (Sonnet)", r.Limits.Sonnet}} {
		if one.w == nil || one.w.Used == nil {
			continue
		}
		row := chat.Row{Label: one.label, Value: strconv.FormatFloat(*one.w.Used, 'f', 0, 64) + "% used"}
		if at, err := time.Parse(time.RFC3339Nano, one.w.Resets); err == nil {
			row.Note = "Resets " + at.Local().Format("Jan 2, 3:04pm")
			if at.Local().YearDay() == now.Local().YearDay() {
				row.Note = "Resets " + at.Local().Format("3:04pm")
			}
		}
		limits.Rows = append(limits.Rows, row)
	}
	if len(limits.Rows) > 0 {
		card.Sections = append(card.Sections, limits)
	}
	return card
}

// serversCard is /mcp: each MCP server Claude Code knows, and how it stands,
// with interactive reconnect, enable/disable and OAuth buttons.
func serversCard(raw json.RawMessage) *chat.Card {
	var r struct {
		Servers []struct {
			Name, Status, Transport, Scope, Error string
			Disabled                              bool
		} `json:"mcpServers"`
	}
	if json.Unmarshal(raw, &r) != nil {
		return nil
	}
	card := &chat.Card{Title: "Manage MCP servers", Lead: strconv.Itoa(len(r.Servers)) + " servers"}
	if len(r.Servers) == 0 {
		card.Lead = "No MCP servers configured."
		return card
	}
	section := chat.Section{}
	for _, s := range r.Servers {
		row := chat.Row{Label: s.Name, Value: s.Status, Note: strings.TrimSpace(s.Transport + " · " + s.Scope + " settings")}
		var acts []chat.Action
		switch s.Status {
		case "connected":
			row.Value = "✔ connected"
			acts = append(acts,
				chat.Action{Label: "Reconnect", Command: "mcp", Args: "reconnect " + s.Name},
				chat.Action{Label: "Disable", Command: "mcp", Args: "disable " + s.Name},
			)
		case "disabled":
			row.Value = "disabled"
			acts = append(acts, chat.Action{Label: "Enable", Command: "mcp", Args: "enable " + s.Name})
		case "failed":
			row.Value, row.Warn = "✘ failed", true
			if s.Error != "" {
				row.Value += ": " + s.Error
			}
			acts = append(acts,
				chat.Action{Label: "Reconnect", Command: "mcp", Args: "reconnect " + s.Name},
				chat.Action{Label: "Disable", Command: "mcp", Args: "disable " + s.Name},
			)
		case "needs-auth":
			row.Value, row.Warn = "△ needs authentication", true
			acts = append(acts,
				chat.Action{Label: "Authenticate", Command: "mcp", Args: "auth " + s.Name},
				chat.Action{Label: "Reconnect", Command: "mcp", Args: "reconnect " + s.Name},
			)
		case "pending":
			row.Value = "connecting…"
			acts = append(acts, chat.Action{Label: "Reconnect", Command: "mcp", Args: "reconnect " + s.Name})
		default:
			if s.Disabled {
				acts = append(acts, chat.Action{Label: "Enable", Command: "mcp", Args: "enable " + s.Name})
			} else {
				acts = append(acts,
					chat.Action{Label: "Reconnect", Command: "mcp", Args: "reconnect " + s.Name},
					chat.Action{Label: "Disable", Command: "mcp", Args: "disable " + s.Name},
				)
			}
		}
		if s.Name != "" && !strings.ContainsAny(s.Name, " \t\r\n") {
			row.Actions = acts
		}
		section.Rows = append(section.Rows, row)
	}
	card.Sections = []chat.Section{section}
	return card
}

// hooksCard is /hooks: each hook that is set, under the event it runs on.
func hooksCard(raw json.RawMessage) *chat.Card {
	var r struct {
		Hooks []struct {
			Event, Matcher string
			Text           string `json:"displayText"`
			From           string `json:"sourceLabel"`
		}
	}
	if json.Unmarshal(raw, &r) != nil {
		return nil
	}
	card := &chat.Card{Title: "Hooks", Lead: strconv.Itoa(len(r.Hooks)) + " hooks configured"}
	var order []string
	groups := map[string][]chat.Row{}
	for _, h := range r.Hooks {
		if _, seen := groups[h.Event]; !seen {
			order = append(order, h.Event)
		}
		label := h.Matcher
		if label == "" {
			label = "(all)"
		}
		groups[h.Event] = append(groups[h.Event], chat.Row{Label: label, Value: h.Text, Note: h.From})
	}
	for _, event := range order {
		card.Sections = append(card.Sections, chat.Section{Title: event, Rows: groups[event]})
	}
	return card
}

// rulesCard is /permissions: the rules that allow, ask and deny, and where
// each is kept.
func rulesCard(raw json.RawMessage) *chat.Card {
	var r struct {
		State struct {
			Rules []struct{ Behavior, Source, Rule string }
		}
	}
	if json.Unmarshal(raw, &r) != nil {
		return nil
	}
	from := map[string]string{"userSettings": "User settings", "projectSettings": "Project settings", "localSettings": "Local settings", "session": "This session", "policySettings": "Managed settings", "cliArg": "Command line", "command": "Command"}
	card := &chat.Card{Title: "Permissions", Lead: strconv.Itoa(len(r.State.Rules)) + " rules"}
	for _, group := range [][2]string{{"allow", "Allow"}, {"ask", "Ask"}, {"deny", "Deny"}} {
		section := chat.Section{Title: group[1]}
		for _, rule := range r.State.Rules {
			if rule.Behavior == group[0] {
				where := from[rule.Source]
				if where == "" {
					where = rule.Source
				}
				section.Rows = append(section.Rows, chat.Row{Label: rule.Rule, Note: where})
			}
		}
		if len(section.Rows) > 0 {
			card.Sections = append(card.Sections, section)
		}
	}
	return card
}
