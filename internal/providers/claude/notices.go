package claude

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/AMohamed0/relay/internal/chat"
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
// asked after each turn.
const contextRequest = "relay-context"

// warnAt is how much of the context is left, in percent, when Claude Code's
// terminal starts to warn that it will compact.
const warnAt = 20

// leftAfter reads how full the context is after a turn, and shows Claude
// Code's warning by the box once little is left before it compacts.
func (c *Chat) leftAfter(raw json.RawMessage, ok bool) {
	var usage struct {
		Percentage float64 `json:"percentage"`
		Max        int64   `json:"maxTokens"`
	}
	if !ok || json.Unmarshal(raw, &usage) != nil || usage.Max <= 0 {
		return
	}
	left := 100 - int(usage.Percentage+0.5)
	meter := ""
	if left <= warnAt {
		meter = fmt.Sprintf("Context left until auto-compact: %d%%", max(0, left))
	}
	c.mu.Lock()
	c.meter = meter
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
