package claude

import (
	"cmp"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/AMohamed0/relay/internal/chat"
	"github.com/AMohamed0/relay/internal/events"
)

// The lines Claude Code's terminal shows while it works that are no part of
// the conversation: compacting, retrying the API, a hook's output, and how
// much context is left before it compacts by itself.

// compacting takes in Claude Code saying it is compacting the conversation,
// or that it has compacted it.
func (c *Chat) compacting(status string, line []byte) {
	if status == "compacting" {
		c.to.Put(chat.Item{ID: c.compactID(), Kind: chat.KindNotice, Text: "Compacting conversation…"})
		return
	}
	var m struct {
		Meta struct {
			Trigger string `json:"trigger"`
			Before  int64  `json:"pre_tokens"`
			After   int64  `json:"post_tokens"`
		} `json:"compact_metadata"`
	}
	if json.Unmarshal(line, &m) != nil {
		return
	}
	text := "Conversation compacted"
	if m.Meta.Trigger == "auto" {
		text = "Conversation compacted automatically"
	}
	if m.Meta.Before > 0 && m.Meta.After > 0 {
		text += fmt.Sprintf(" (%s → %s tokens)", tokens(m.Meta.Before), tokens(m.Meta.After))
	}
	id := c.compactID()
	c.mu.Lock()
	c.compaction = ""
	c.mu.Unlock()
	c.to.Put(chat.Item{ID: id, Kind: chat.KindNotice, Text: text, Done: true})
}

// compactID is the notice of the compaction under way, so that its end
// takes the place of its start.
func (c *Chat) compactID() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.compaction == "" {
		c.compaction = "notice:compact:" + rand.Text()
	}
	return c.compaction
}

// retrying takes in Claude Code saying the API failed and it will try again.
// Each try of a turn takes the place of the one before.
func (c *Chat) retrying(line []byte) {
	var m struct {
		Attempt int    `json:"attempt"`
		Most    int    `json:"max_retries"`
		Delay   int64  `json:"retry_delay_ms"`
		Status  *int   `json:"error_status"`
		Error   string `json:"error"`
	}
	if json.Unmarshal(line, &m) != nil {
		return
	}
	what := "API error"
	if m.Status != nil {
		what = fmt.Sprintf("API error (%d)", *m.Status)
	}
	text := fmt.Sprintf("%s, retrying in %s (attempt %d/%d)", what, (time.Duration(m.Delay) * time.Millisecond).Round(time.Second), m.Attempt, m.Most)
	c.to.Put(chat.Item{ID: "notice:retry:" + c.turnKey(), Kind: chat.KindNotice, Text: text, Warn: true, Done: true})
}

// turnKey names the turn under way, for the notices that replace each other within it.
func (c *Chat) turnKey() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.turnName == "" {
		c.turnName = rand.Text()
	}
	return c.turnName
}

// hooked takes in what a hook printed. A hook that printed nothing and ran
// well is not worth a line; one that failed always is.
func (c *Chat) hooked(line []byte) {
	var m struct {
		ID      string `json:"hook_id"`
		Name    string `json:"hook_name"`
		Event   string `json:"hook_event"`
		Output  string `json:"output"`
		Stdout  string `json:"stdout"`
		Stderr  string `json:"stderr"`
		Exit    *int   `json:"exit_code"`
		Outcome string `json:"outcome"`
	}
	if json.Unmarshal(line, &m) != nil || m.ID == "" {
		return
	}
	said := strings.TrimSpace(m.Output)
	if said == "" {
		said = strings.TrimSpace(m.Stdout + "\n" + m.Stderr)
	}
	failed := m.Outcome == "error"
	if said == "" && !failed {
		return
	}
	name := m.Name
	if name == "" {
		name = m.Event
	}
	text := name + " hook succeeded"
	switch {
	case failed && m.Exit != nil:
		text = fmt.Sprintf("%s hook failed (exit code %d)", name, *m.Exit)
	case failed:
		text = name + " hook failed"
	case m.Outcome == "cancelled":
		text = name + " hook was cancelled"
	}
	if said != "" {
		text += ": " + chat.Clip(said)
	}
	c.to.Put(chat.Item{ID: "notice:hook:" + m.ID, Kind: chat.KindNotice, Text: text, Warn: failed, Done: true})
}

// contextRequest is the ID of the request for how full the context is,
// asked when a conversation is carried on and after each turn.
const contextRequest = "relay-context"

func (c *Chat) askContext() {
	_ = c.write(map[string]any{"type": "control_request", "request_id": contextRequest, "request": map[string]string{"subtype": "get_context_usage", "detail": "summary"}})
}

// warnAt is how much of the context is left, in percent, when Claude Code's
// terminal starts to warn that it will compact.
const warnAt = 20

// leftAfter reads how full the context is and shows by the box how much is
// left, in Claude Code's own warning once it will compact soon.
func (c *Chat) leftAfter(raw json.RawMessage, ok bool) {
	var usage struct {
		Percentage float64 `json:"percentage"`
		Total      int64   `json:"totalTokens"`
		Max        int64   `json:"maxTokens"`
		Categories []struct {
			Name   string `json:"name"`
			Kind   string `json:"kind"`
			Tokens int64  `json:"tokens"`
		} `json:"categories"`
	}
	if !ok || json.Unmarshal(raw, &usage) != nil || usage.Max <= 0 {
		return
	}
	left := 100 - int(usage.Percentage+0.5)
	meter := fmt.Sprintf("%d%% context left", left)
	if left <= warnAt {
		meter = fmt.Sprintf("Context left until auto-compact: %d%%", max(0, left))
	}
	filled := &chat.Context{Left: int64(min(100, max(0, left))), Used: usage.Total, Size: usage.Max}
	for _, one := range usage.Categories {
		// What Claude Code only loads when it is needed is not in the context.
		switch {
		case one.Tokens <= 0:
		case one.Kind == "used":
			filled.Parts = append(filled.Parts, chat.ContextPart{Name: one.Name, Tokens: one.Tokens})
		case one.Kind == "buffer":
			filled.Held += one.Tokens
		}
	}
	c.mu.Lock()
	c.meter, c.filled = meter, filled
	c.mu.Unlock()
	c.publishAround()
}

// suggested takes in the prompt Claude Code suggests the person send next,
// which the box shows dimmed until the person types.
func (c *Chat) suggested(line []byte) {
	var m struct {
		Suggestion string `json:"suggestion"`
	}
	if json.Unmarshal(line, &m) != nil {
		return
	}
	c.mu.Lock()
	c.suggestion = strings.TrimSpace(m.Suggestion)
	c.mu.Unlock()
	c.publishAround()
}

// taskEvent enriches a subagent/background task step with its agent type,
// progress summary, tool count, token usage and completion notice.
func (c *Chat) taskEvent(subtype string, line []byte) {
	var m struct {
		TaskID      string `json:"task_id"`
		ToolUseID   string `json:"tool_use_id"`
		TaskType    string `json:"task_type"`
		AgentType   string `json:"subagent_type"`
		Description string `json:"description"`
		Summary     string `json:"summary"`
		Status      string `json:"status"`
		Usage       struct {
			TotalTokens int64 `json:"total_tokens"`
			ToolUses    int   `json:"tool_uses"`
		} `json:"usage"`
	}
	if json.Unmarshal(line, &m) != nil {
		return
	}
	updatedStep := false
	if m.ToolUseID != "" {
		c.mu.Lock()
		item, ok := c.steps[m.ToolUseID]
		if ok && item.Tool != nil {
			updatedStep = true
			tool := *item.Tool
			if m.AgentType != "" {
				tool.AgentType = m.AgentType
			}
			if m.Description != "" && tool.Title == "" {
				tool.Title = m.Description
			}
			if m.Summary != "" {
				tool.Progress = m.Summary
			}
			if m.Usage.TotalTokens > 0 {
				tool.Tokens = m.Usage.TotalTokens
			}
			if m.Usage.ToolUses > 0 {
				tool.ToolsUsed = m.Usage.ToolUses
			}
			if subtype == "task_notification" {
				switch m.Status {
				case "completed":
					tool.Status = chat.ToolOK
					item.Done = true
				case "failed", "stopped":
					tool.Status = chat.ToolFailed
					item.Done = true
				}
			}
			item.Tool = &tool
			c.steps[m.ToolUseID] = item
			c.mu.Unlock()
			c.to.Put(item)
		} else {
			c.mu.Unlock()
		}
	}
	if subtype == "task_notification" && m.Summary != "" && !updatedStep {
		c.to.Put(chat.Item{
			ID:   "notice:task:" + m.TaskID + ":" + rand.Text(),
			Kind: chat.KindNotice,
			Text: strings.TrimSpace(m.Summary),
			Warn: m.Status == "failed",
			Done: true,
		})
	}
}

// goalEvent tracks Claude Code's active goal so the box can show its
// indicator. Claude Code says so each time it has judged the goal at the end
// of a turn's work: value holds a goal it still works towards, and is null
// once it is met. The goal is over only when that happens within a turn, since
// a program that has just started has no goal either.
func (c *Chat) goalEvent(conversation string, line []byte) {
	var m struct {
		Value json.RawMessage `json:"value"`
		// What older versions said instead.
		Goal      string `json:"goal"`
		Condition string `json:"condition"`
		Active    *bool  `json:"active"`
		Cleared   bool   `json:"cleared"`
	}
	if json.Unmarshal(line, &m) != nil {
		return
	}
	goal := strings.TrimSpace(cmp.Or(m.Goal, m.Condition))
	if m.Cleared || (m.Active != nil && !*m.Active) {
		goal = ""
	}
	over := string(m.Value) == "null"
	if len(m.Value) > 0 {
		var value struct {
			Condition string `json:"condition"`
		}
		_ = json.Unmarshal(m.Value, &value)
		goal = strings.TrimSpace(value.Condition)
	}
	c.mu.Lock()
	previous := c.goal
	pending := c.pendingGoal
	over = over && !c.resting
	switch {
	case pending == nil:
	case pending.Objective == goal:
		c.pendingGoal = nil
		over = false
	case over && pending.Objective != "" && (previous == "" || !c.pendingNext):
		// Claude Code names a goal only when it judges it not met yet. One
		// met at the first look is never named, and this is all it says. A
		// goal typed during another's turn is not what that turn met.
		c.pendingGoal = nil
		previous = pending.Objective
	default:
		pending = nil
	}
	changed := c.goal != goal
	c.goal = goal
	c.mu.Unlock()
	if pending != nil {
		c.to.Report(events.Event{Kind: events.GoalChanged, Provider: Provider, Session: conversation, Goal: *pending})
	}
	if over && previous != "" {
		c.to.Report(events.Event{Kind: events.GoalEnded, Goal: events.GoalChange{Objective: previous}, Provider: Provider, Session: conversation, Digest: digest(line)})
	}
	if changed {
		c.publishAround()
	}
}

// authEvent reports sign-in progress from Claude Code.
func (c *Chat) authEvent(line []byte) {
	var m struct {
		IsAuthenticating bool     `json:"isAuthenticating"`
		Output           []string `json:"output"`
		Error            string   `json:"error"`
	}
	if json.Unmarshal(line, &m) != nil {
		return
	}
	text := strings.TrimSpace(strings.Join(m.Output, "\n"))
	if m.Error != "" {
		text = "Authentication error: " + m.Error
	}
	if text == "" {
		return
	}
	c.to.Put(chat.Item{
		ID:   "notice:auth:" + rand.Text(),
		Kind: chat.KindNotice,
		Text: chat.Clip(text),
		Warn: m.Error != "",
		Done: !m.IsAuthenticating,
	})
}
