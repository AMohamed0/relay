package claude

import (
	"cmp"
	"crypto/rand"
	"encoding/json"
	"fmt"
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

func (c *Chat) requestSettings(show bool) error {
	id := "relay-settings"
	if show {
		id = "relay-status-" + rand.Text()
	}
	return c.write(map[string]any{
		"type": "control_request", "request_id": id,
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

func (c *Chat) appliedSettings(id string, raw json.RawMessage, ok bool) {
	var answer struct {
		Applied struct{ Model, Effort string }
	}
	show := strings.HasPrefix(id, "relay-status-")
	if !ok || json.Unmarshal(raw, &answer) != nil || answer.Applied.Model == "" {
		if show {
			c.to.Put(chat.Item{ID: id, Kind: chat.KindNotice, Text: "Claude Code could not report its settings.", Warn: true, Done: true})
		}
		return
	}
	s := &c.settings
	s.model, s.effort = answer.Applied.Model, answer.Applied.Effort
	current := map[string]string{}
	for _, cmd := range c.commands {
		current[cmd.Name] = cmd.Current
	}
	s.update(current)
	commands := slices.Clone(c.commands)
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
	around := chat.Around{Working: "esc to interrupt", Empty: "? for shortcuts", Items: []string{strings.TrimSpace(s.model + " " + s.effort)}}
	chat.PublishAround(c.to, around)
	if show {
		text := fmt.Sprintf("Claude Code %s · Model %s · Effort %s · Permissions %s", s.version, s.model, cmp.Or(s.effort, "auto"), cmp.Or(s.mode, "default"))
		if style := cmp.Or(current["output-style"], s.style); style != "" {
			text += " · Output style " + style
		}
		c.to.Put(chat.Item{ID: id, Kind: chat.KindNotice, Text: text, Done: true})
	}
}
