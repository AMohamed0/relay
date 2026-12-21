package claude

import (
	"crypto/rand"
	"errors"
	"slices"
	"strings"

	"github.com/AMohamed0/relay/internal/chat"
	"github.com/AMohamed0/relay/internal/models"
)

const controlsRequest = "relay-control-"

// changeControl sends only settings that this UI explicitly offers.
func (c *Chat) changeControl(name, value string) error {
	if value != "on" && value != "off" {
		return errors.New("choose on or off")
	}
	var req map[string]any
	switch name {
	case "fast":
		req = map[string]any{"subtype": "apply_flag_settings", "settings": map[string]bool{"fastMode": value == "on"}}
	case "sandbox":
		req = map[string]any{"subtype": "apply_flag_settings", "settings": map[string]any{"sandbox": map[string]bool{"enabled": value == "on"}}}
	case "thinking":
		c.mu.Lock()
		always := alwaysThinks(c.settings)
		c.mu.Unlock()
		if always {
			return errors.New("this model always uses extended thinking")
		}
		// A null budget restores the provider's session default.
		var budget any
		if value == "off" {
			budget = 0
		}
		req = map[string]any{"subtype": "set_max_thinking_tokens", "max_thinking_tokens": budget}
	}
	return c.write(map[string]any{"type": "control_request", "request_id": controlsRequest + name + ":" + value + ":" + rand.Text(), "request": req})
}

// alwaysThinks reports whether the session's model cannot run without
// extended thinking, as Claude Code says of each model it lists. A model it
// did not say that of is judged by its name.
func alwaysThinks(s settings) bool {
	model := s.model
	if exact, ok := s.resolved[model]; ok && exact != "" {
		model = exact
	}
	if m, ok := models.Find(s.models.Models, model); ok && m.ThinkingOff != nil {
		return !*m.ThinkingOff
	}
	model = strings.ToLower(model)
	return strings.HasPrefix(model, "claude-fable") || strings.Contains(model, "-5-5")
}

func (c *Chat) controlApplied(id string, ok bool, problem string) {
	name, rest, _ := strings.Cut(strings.TrimPrefix(id, controlsRequest), ":")
	value, _, _ := strings.Cut(rest, ":")
	if !ok {
		c.to.Put(chat.Item{ID: "notice:" + id, Kind: chat.KindNotice, Text: "Claude Code declined /" + name + ": " + problem, Warn: true, Done: true})
		return
	}
	c.mu.Lock()
	switch name {
	case "sandbox":
		c.sandbox = value == "on"
	case "fast":
		c.fastOn = value == "on"
	case "thinking":
		c.thinkingOff = value == "off"
	}
	c.mu.Unlock()
	c.updateControl(name, value)
	c.publishAround()
}

func (c *Chat) updateControl(name, value string) {
	c.mu.Lock()
	commands := slices.Clone(c.commands)
	for i, cmd := range commands {
		if cmd.Name == name {
			commands[i].Current = value
		}
	}
	c.mu.Unlock()
	c.publishCommands(commands)
}
