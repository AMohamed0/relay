package codex

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/AMohamed0/relay/internal/chat"
)

// The command menu is scoped to a single app-server connection. Skill paths
// come only from that server, never from the window or a parsed prompt.
type commandState struct {
	model, effort, tier, mode string
	// The launch override stops applying once the user changes the settings
	// in Codex. Otherwise each message would undo the change.
	initialEffort string
	models        []modelOption
	skills        []skill
	skillsReady   bool
}

type modelOption struct {
	Model, DisplayName        string
	Hidden                    bool
	SupportedReasoningEfforts []struct{ ReasoningEffort string }
	ServiceTiers              []struct{ ID, Name, Description string }
}

type skill struct {
	Name, Description, ShortDescription, Path string
	Enabled                                   bool
	Interface                                 struct{ ShortDescription string }
}

func (c *Chat) discover() {
	c.loadModels("", nil)
	c.loadSkills()
}

func (c *Chat) loadModels(cursor string, previous []modelOption) {
	params := map[string]string{}
	if cursor != "" {
		params["cursor"] = cursor
	}
	_ = c.call("model/list", params, func(raw json.RawMessage, no *refusal) {
		var page struct {
			Data       []modelOption
			NextCursor string
		}
		if no != nil || json.Unmarshal(raw, &page) != nil {
			return
		}
		all := append(previous, page.Data...)
		if page.NextCursor != "" && page.NextCursor != cursor {
			c.loadModels(page.NextCursor, all)
			return
		}
		c.mu.Lock()
		c.commands.models = all
		c.mu.Unlock()
		c.publishCommands()
	})
}

func (c *Chat) loadSkills() {
	params := map[string][]string{"cwds": {c.root}}
	_ = c.call("skills/list", params, func(raw json.RawMessage, no *refusal) {
		var list struct{ Data []struct{ Skills []skill } }
		var enabled []skill
		if no == nil && json.Unmarshal(raw, &list) == nil {
			seen := map[string]bool{}
			for _, entry := range list.Data {
				for _, s := range entry.Skills {
					if !s.Enabled || s.Path == "" || s.Name == "" || seen[s.Name] || strings.ContainsAny(s.Name, "/ \n\t\r") {
						continue
					}
					seen[s.Name] = true
					enabled = append(enabled, s)
				}
			}
		}
		c.mu.Lock()
		c.commands.skills, c.commands.skillsReady = enabled, true
		c.mu.Unlock()
		c.publishCommands()
	})
}

// settingsUpdated is authoritative even when Codex normalises a selection,
// e.g. the service tier it calls Fast can be named "priority" on the wire.
func (c *Chat) settingsUpdated(raw json.RawMessage) {
	var p struct {
		ThreadSettings struct {
			Model, Effort, ServiceTier string
			CollaborationMode          struct{ Mode string }
		}
	}
	if json.Unmarshal(raw, &p) != nil || p.ThreadSettings.Model == "" {
		return
	}
	s := p.ThreadSettings
	c.mu.Lock()
	c.commands.model, c.commands.effort, c.commands.tier, c.commands.mode = s.Model, s.Effort, s.ServiceTier, s.CollaborationMode.Mode
	c.commands.initialEffort = ""
	c.mu.Unlock()
	c.publishCommands()
}

func (s commandState) controls() (models, levels []chat.Choice, fastID, fastLabel string) {
	for _, m := range s.models {
		if m.Hidden || m.Model == "" {
			continue
		}
		models = append(models, chat.Choice{ID: m.Model, Label: firstText(m.DisplayName, m.Model)})
		if m.Model != s.model {
			continue
		}
		for _, e := range m.SupportedReasoningEfforts {
			if e.ReasoningEffort != "" {
				levels = append(levels, chat.Choice{ID: e.ReasoningEffort, Label: e.ReasoningEffort})
			}
		}
		for _, tier := range m.ServiceTiers {
			if strings.EqualFold(tier.Name, "fast") || tier.ID == "priority" || tier.ID == "fast" {
				fastID, fastLabel = tier.ID, firstText(tier.Description, "Increased usage")
			}
		}
	}
	if len(levels) == 0 {
		for _, e := range efforts {
			levels = append(levels, chat.Choice{ID: e, Label: e})
		}
	}
	return
}

func firstText(values ...string) string {
	for _, v := range values {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}

func (c *Chat) publishCommands() {
	c.mu.Lock()
	s := c.commands
	c.mu.Unlock()
	if !s.skillsReady {
		return
	}
	models, levels, fast, label := s.controls()
	commands := []chat.SlashCommand{
		{Name: "model", Description: "Switch the model for this thread", Argument: "model", Current: s.model, Choices: models},
		{Name: "effort", Description: "Set reasoning effort", Current: s.effort, Choices: levels},
		{Name: "plan", Description: "Switch to plan mode", Argument: "[task]"},
		{Name: "default", Description: "Leave plan mode"},
		{Name: "status", Description: "Show the thread’s model, effort and sandbox"},
		{Name: "compact", Description: "Summarize the conversation to free context"},
		{Name: "review", Description: "Review uncommitted changes or give instructions", Argument: "[instructions]"},
		{Name: "goal", Description: "Show or update the task goal", Argument: "[objective, pause, resume or clear]"},
		{Name: "mcp", Description: "List MCP servers and their tools"},
		{Name: "apps", Description: "List installed apps"},
		{Name: "plugins", Description: "List installed plugins"},
		{Name: "hooks", Description: "List configured hooks"},
		{Name: "skills", Description: "Browse enabled skills", Argument: "[name and task]"},
	}
	if fast != "" {
		current := "off"
		if s.tier == fast {
			current = "on"
		}
		commands = append(commands, chat.SlashCommand{Name: "fast", Description: "Set Fast mode for this thread", Current: current, Choices: []chat.Choice{{ID: "on", Label: "On · " + label}, {ID: "off", Label: "Off"}}})
	}
	for _, sk := range s.skills {
		if slices.ContainsFunc(commands, func(cmd chat.SlashCommand) bool { return cmd.Name == sk.Name }) {
			continue
		}
		commands = append(commands, chat.SlashCommand{Name: sk.Name, Description: firstText(sk.Interface.ShortDescription, sk.ShortDescription, sk.Description, "Run this skill"), Argument: "[task]"})
	}
	chat.Publish(c.to, commands)
}

// Slash uses explicit app-server operations. A line that comes in through
// Send, including one that looks like a slash command, stays a message.
func (c *Chat) Slash(name, args string) error {
	c.mu.Lock()
	s, thread, ready, busy := c.commands, c.thread, c.ready && c.stdin != nil, c.turn != ""
	c.mu.Unlock()
	if !ready {
		return errors.New("wait for Codex to finish opening this thread")
	}
	args = strings.TrimSpace(args)
	if args != "" && slices.Contains([]string{"default", "compact", "status", "mcp", "apps", "plugins", "hooks"}, name) {
		return fmt.Errorf("/%s takes no arguments", name)
	}
	switch name {
	case "model", "effort", "fast", "plan", "default":
		if name == "plan" && args != "" && busy {
			return errors.New("wait for this turn to finish before starting a plan")
		}
		return c.updateSetting(name, args, s, thread)
	case "compact":
		if busy {
			return errors.New("wait for this turn to finish before compacting")
		}
		return c.call("thread/compact/start", map[string]string{"threadId": thread}, func(_ json.RawMessage, no *refusal) {
			if no != nil {
				c.notice("", "Codex could not compact this thread: "+no.Message)
			}
		})
	case "review":
		if busy {
			return errors.New("wait for this turn to finish before starting a review")
		}
		target := map[string]string{"type": "uncommittedChanges"}
		if args != "" {
			target = map[string]string{"type": "custom", "instructions": args}
		}
		return c.call("review/start", map[string]any{"threadId": thread, "target": target}, c.taken)
	case "status":
		c.note("", fmt.Sprintf("Codex · %s · %s effort · %s mode · %s speed · %s", firstText(s.model, "default model"), firstText(s.effort, "default"), firstText(s.mode, "default"), firstText(s.tier, "standard"), c.Launch.Sandbox), false)
		return nil
	case "goal":
		return c.goal(thread, args)
	case "mcp", "apps", "plugins", "hooks":
		return c.inventory(name, thread)
	case "skills":
		if args == "" {
			var names []string
			for _, sk := range s.skills {
				names = append(names, "/"+sk.Name)
			}
			c.note("", firstText(strings.Join(names, ", "), "No skills are enabled."), false)
			return nil
		}
		name, args, _ = strings.Cut(args, " ")
	}
	for _, sk := range s.skills {
		if sk.Name == name {
			return c.sendInput([]map[string]string{
				{"type": "text", "text": strings.TrimSpace("$" + name + " " + args)},
				{"type": "skill", "name": name, "path": sk.Path},
			})
		}
	}
	return fmt.Errorf("/%s is unavailable in this Codex thread", name)
}

func (c *Chat) updateSetting(name, args string, s commandState, thread string) error {
	models, levels, fast, _ := s.controls()
	params := map[string]any{"threadId": thread}
	switch name {
	case "model", "effort":
		options := models
		if name == "effort" {
			options = levels
		}
		if args == "" || strings.ContainsAny(args, " \n\r\t") || (len(options) > 0 && !slices.ContainsFunc(options, func(v chat.Choice) bool { return v.ID == args })) {
			return fmt.Errorf("choose a supported %s for Codex", name)
		}
		params[name] = args
	case "fast":
		switch args {
		case "on":
			if fast == "" {
				return errors.New("this model does not offer Fast mode")
			}
			params["serviceTier"] = fast
		case "off":
			params["serviceTier"] = nil
		default:
			return errors.New("choose on or off for Fast mode")
		}
	case "plan", "default":
		if s.model == "" {
			return errors.New("no current model reported by Codex")
		}
		var effort any
		if s.effort != "" {
			effort = s.effort
		}
		params["collaborationMode"] = map[string]any{
			"mode":     name,
			"settings": map[string]any{"model": s.model, "reasoning_effort": effort, "developer_instructions": nil},
		}
	}
	return c.call("thread/settings/update", params, func(_ json.RawMessage, no *refusal) {
		if no != nil {
			c.notice("", "Codex declined /"+name+": "+no.Message)
			return
		}
		if name == "plan" && args != "" {
			if err := c.Send(args); err != nil {
				c.notice("", err.Error())
			}
			return
		}
		text := "Codex " + name + " set to " + args + "."
		if name == "plan" || name == "default" {
			text = "Codex is now in " + name + " mode."
		}
		c.note("", text, false)
	})
}

func (c *Chat) goal(thread, args string) error {
	method := "thread/goal/set"
	params := map[string]string{"threadId": thread, "origin": "user"}
	switch args {
	case "", "status":
		method = "thread/goal/get"
		delete(params, "origin")
	case "clear":
		method = "thread/goal/clear"
	case "pause":
		params["status"] = "paused"
	case "resume":
		params["status"] = "active"
	default:
		params["objective"] = args
	}
	return c.call(method, params, func(raw json.RawMessage, no *refusal) {
		var r struct {
			Cleared bool
			Goal    *struct{ Objective, Status string }
		}
		switch {
		case no != nil:
			c.notice("", "Codex declined /goal: "+no.Message)
		case json.Unmarshal(raw, &r) != nil:
			c.notice("", "Codex returned an unreadable goal.")
		case r.Cleared:
			c.note("", "Goal cleared.", false)
		case r.Goal == nil:
			c.note("", "No current goal.", false)
		default:
			c.note("", "Goal ("+r.Goal.Status+"): "+r.Goal.Objective, false)
		}
	})
}

// Read just names and statuses, avoiding hook commands and server addresses.
func (c *Chat) inventory(name, thread string) error {
	params := map[string]any{"threadId": thread}
	method := "mcpServerStatus/list"
	switch name {
	case "plugins":
		method = "plugin/installed"
		params = map[string]any{"cwds": []string{c.root}}
	case "apps":
		method = "app/installed"
	case "hooks":
		method = "hooks/list"
		params["cwds"] = []string{c.root}
	}
	return c.call(method, params, func(raw json.RawMessage, no *refusal) {
		if no != nil {
			c.notice("", "Codex declined /"+name+": "+no.Message)
			return
		}
		var r struct {
			Apps []struct {
				ID, RuntimeName string
				Enabled         bool
			}
			Marketplaces []struct {
				Plugins []struct {
					Name               string
					Installed, Enabled bool
				}
			}
			Data []struct {
				Name, RuntimeStatus string
				Tools               map[string]json.RawMessage
				Hooks               []struct {
					EventName, HandlerType string
					Enabled                bool
				}
			}
			NextCursor string
		}
		if json.Unmarshal(raw, &r) != nil {
			c.notice("", "Codex returned an unreadable list.")
			return
		}
		var lines []string
		add := func(label string, enabled bool) {
			if !enabled {
				label += " (disabled)"
			}
			lines = append(lines, label)
		}
		for _, app := range r.Apps {
			add(firstText(app.RuntimeName, app.ID), app.Enabled)
		}
		for _, market := range r.Marketplaces {
			for _, p := range market.Plugins {
				if p.Installed {
					add(p.Name, p.Enabled)
				}
			}
		}
		for _, d := range r.Data {
			for _, h := range d.Hooks {
				add(h.EventName+" · "+h.HandlerType, h.Enabled)
			}
			if d.Name != "" {
				var names []string
				for tool := range d.Tools {
					names = append(names, tool)
				}
				slices.Sort(names)
				text := firstText(d.RuntimeStatus, "unknown")
				if len(names) > 0 {
					text += " · " + strings.Join(names, ", ")
				}
				add(d.Name+" · "+text, true)
			}
		}
		if r.NextCursor != "" {
			lines = append(lines, "More servers are available in Codex.")
		}
		c.note("", firstText(strings.Join(lines, "\n"), "No entries for /"+name+"."), false)
	})
}
