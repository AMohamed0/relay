package claude

import (
	"encoding/json"
	"slices"
	"strings"

	"github.com/AMohamed0/relay/internal/chat"
	"github.com/AMohamed0/relay/internal/models"
)

// Only keep the settings the picker and /status need. Other fields in a
// get_settings response can include environment variables and credentials.
type settings struct {
	version, mode, style string
	model, effort        string
	resolved             map[string]string
	// models is what Claude Code said it offers, with its own names for them.
	models models.List
}

// label is Claude Code's own name for a model, such as "Fable 5.2" for
// claude-fable-5-2 or for fable, or the model as given when it did not list it.
func (s settings) label(model string) string {
	if exact, ok := s.resolved[model]; ok && exact != "" {
		model = exact
	}
	if m, ok := models.Find(s.models.Models, model); ok {
		return m.Label
	}
	return model
}

// levels are the choices of /effort while a model runs.
func (s settings) levels(model string) []chat.Choice {
	if exact, ok := s.resolved[model]; ok && exact != "" {
		model = exact
	}
	names := Efforts()
	if m, ok := models.Find(s.models.Models, model); ok && m.Levels != nil {
		names = m.Levels
	}
	if len(names) == 0 {
		return choices("auto")
	}
	return choices(append(slices.Clone(names), "auto", "ultracode on", "ultracode off")...)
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

// defaultStatusItems are the footer fields shown by default in Claude Code sessions.
var defaultStatusItems = []string{"model", "effort", "fast", "thinking", "sandbox", "remote", "context", "goal", "tasks"}

func (c *Chat) statusItemOn(name string) bool {
	if c.statusItems == nil {
		return slices.Contains(defaultStatusItems, name)
	}
	return slices.Contains(c.statusItems, name)
}

// publishAround tells the window what Claude Code's terminal shows around
// its box: the model with its effort, active flags, goal, background tasks,
// the context-left warning near the limit, the prompt it suggests next, and
// its key hints.
func (c *Chat) publishAround() {
	c.mu.Lock()
	var items []string
	var modelParts []string
	if c.statusItemOn("model") && c.settings.model != "" {
		modelParts = append(modelParts, c.settings.label(c.settings.model))
	}
	if c.statusItemOn("effort") && c.settings.effort != "" {
		modelParts = append(modelParts, c.settings.effort)
	}
	if len(modelParts) > 0 {
		items = append(items, strings.Join(modelParts, " "))
	}
	if c.statusItemOn("fast") && c.fastOn {
		items = append(items, "Fast")
	}
	if c.statusItemOn("thinking") && c.thinkingOff {
		items = append(items, "Thinking off")
	}
	if c.statusItemOn("sandbox") && c.sandbox {
		items = append(items, "Sandbox")
	}
	if c.statusItemOn("remote") && c.remoteURL != "" {
		items = append(items, "Remote control")
	}
	meter := ""
	if c.statusItemOn("context") {
		meter = c.meter
	}
	goal := ""
	if c.statusItemOn("goal") {
		goal = c.goal
	}
	var tasks []chat.BackgroundTask
	if c.statusItemOn("tasks") {
		for _, task := range c.background {
			bt := chat.BackgroundTask{
				ID:          task.ID,
				Label:       strings.TrimSpace(task.Description),
				Kind:        task.Subagent,
				StopCommand: "tasks",
				StopArgs:    "stop " + task.ID,
			}
			if bt.Label == "" {
				bt.Label = task.ID
			}
			if bt.Kind == "" {
				bt.Kind = task.Type
			}
			if task.Type == "local_bash" || task.Type == "local_monitor" {
				bt.ViewCommand = "tasks"
				bt.ViewArgs = "output " + task.ID
			}
			tasks = append(tasks, bt)
		}
	}
	around := chat.Around{
		Working: "esc to interrupt", Empty: "? for shortcuts", Meter: meter, Context: c.filled,
		Suggestion: c.suggestion, Rewind: rewinds, Agents: slices.Clone(c.agents),
		Items: items, Goal: goal, Tasks: tasks,
	}
	c.mu.Unlock()
	chat.PublishAround(c.to, around)
}
