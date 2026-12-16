package claude

import (
	"encoding/json"
	"slices"
	"strings"

	"github.com/AMohamed0/relay/internal/chat"
)

// Only keep the settings the picker and /status need. Other fields in a
// get_settings response can include environment variables and credentials.
type settings struct {
	version, mode, style string
	model, effort        string
	resolved             map[string]string
}

func (c *Chat) requestSettings() error {
	return c.write(map[string]any{
		"type": "control_request", "request_id": "relay-settings",
		"request": map[string]string{"subtype": "get_settings"},
	})
}

func (s settings) update(current map[string]string) {
	if s.model != "" && s.resolved[current["model"]] != s.model {
		current["model"] = s.model
		for alias, model := range s.resolved {
			if model == s.model && alias != "default" {
				current["model"] = alias
				break
			}
		}
	}
	if s.effort != "" {
		current["effort"] = s.effort
	}
}

func (c *Chat) appliedSettings(raw json.RawMessage, ok bool) {
	var answer struct {
		Applied struct{ Model, Effort string }
	}
	if !ok || json.Unmarshal(raw, &answer) != nil || answer.Applied.Model == "" {
		return
	}
	c.mu.Lock()
	s := &c.settings
	s.model, s.effort = answer.Applied.Model, answer.Applied.Effort
	current := map[string]string{}
	for _, cmd := range c.commands {
		current[cmd.Name] = cmd.Current
	}
	s.update(current)
	commands := slices.Clone(c.commands)
	c.mu.Unlock()
	changed := false
	for i, cmd := range commands {
		if cmd.Current != current[cmd.Name] {
			commands[i].Current = current[cmd.Name]
			changed = true
		}
	}
	if changed {
		c.publishCommands(commands)
	}
	// The model Claude Code runs, with its thinking level, is shown by the
	// box, as its terminal's status line shows it.
	c.publishAround()
}

// publishAround tells the window what Claude Code's terminal shows around
// its box: the model with its effort, the context-left warning near the
// limit, the prompt it suggests next, and its key hints.
func (c *Chat) publishAround() {
	c.mu.Lock()
	model := strings.TrimSpace(c.settings.model + " " + c.settings.effort)
	around := chat.Around{
		Working: "esc to interrupt", Empty: "? for shortcuts", Meter: c.meter,
		Suggestion: c.suggestion, Rewind: rewinds, Agents: c.agents,
	}
	c.mu.Unlock()
	if model != "" {
		around.Items = []string{model}
	}
	chat.PublishAround(c.to, around)
}
