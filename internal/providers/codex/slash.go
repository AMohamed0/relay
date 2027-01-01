package codex

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/AMohamed0/relay/internal/chat"
	"github.com/AMohamed0/relay/internal/events"
)

// initPrompt is the prompt Codex's terminal sends for /init, copied from
// Codex under its Apache 2.0 licence. codexprompts/README.md says where from.
//
//go:embed codexprompts/init.md
var initPrompt string

// The command menu is scoped to a single app-server connection. Skill paths
// come only from that server, never from the window or a parsed prompt.
type commandState struct {
	model, effort, tier, mode string
	usage                     tokenUsage
	// provider is who serves the model, and sources the instruction files
	// Codex read for the thread, as it said when the thread opened.
	provider string
	sources  []string
	// The launch override stops applying once the user changes the settings
	// in Codex. Otherwise each message would undo the change.
	initialEffort string
	models        []modelOption
	skills        []skill
	skillsReady   bool
}

type tokenUsage struct {
	Total              tokenCount
	Last               tokenCount
	ModelContextWindow int64
}

// tokenCount is how many tokens Codex counted: of the whole thread, or of
// its last request to the model.
type tokenCount struct {
	CachedInputTokens int64
	TotalTokens       int64
	InputTokens       int64
	OutputTokens      int64
	// ReasoningOutputTokens is the part of the output that was thinking.
	ReasoningOutputTokens int64
}

type modelOption struct {
	Model, DisplayName, Description string
	Hidden, IsDefault               bool
	SupportedReasoningEfforts       []struct{ ReasoningEffort string }
	ServiceTiers                    []struct{ ID, Name, Description string }
}

type skill struct {
	Name, Description, ShortDescription, Path string
	Enabled                                   bool
	Interface                                 struct{ ShortDescription string }
}

func (c *Chat) discover() {
	c.loadModels("", nil)
	c.loadSkills()
	c.reviewing()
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
		c.to.Models(modelList(all, userAgentVersion(c.version), c.now()))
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
	var whole struct {
		ThreadSettings json.RawMessage
	}
	if json.Unmarshal(raw, &p) != nil || json.Unmarshal(raw, &whole) != nil || p.ThreadSettings.Model == "" {
		return
	}
	s := p.ThreadSettings
	c.mu.Lock()
	c.settled = slices.Clone(whole.ThreadSettings)
	// Codex tells every setting whichever changed. One that did not stays as
	// the session was started, so the person's own default is not pinned.
	if s.Model != c.commands.model {
		c.kept.Model = s.Model
	}
	if s.Effort != c.commands.effort {
		c.kept.Effort = ""
		if startable(s.Effort) {
			c.kept.Effort = s.Effort
		}
	}
	c.commands.model, c.commands.effort, c.commands.tier, c.commands.mode = s.Model, s.Effort, s.ServiceTier, s.CollaborationMode.Mode
	c.commands.initialEffort = ""
	c.mu.Unlock()
	c.publishCommands()
	c.allowed(whole.ThreadSettings)
	c.publishAround()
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
	s, permission, reviews := c.commands, c.effectiveLocked(), c.reviews
	c.mu.Unlock()
	if !s.skillsReady {
		return
	}
	models, levels, fast, label := s.controls()
	var rows []chat.Choice
	for _, one := range presets {
		if one.reviewer != "auto_review" || reviews {
			rows = append(rows, chat.Choice{ID: one.ID, Label: one.Label})
		}
	}
	commands := []chat.SlashCommand{
		{Name: "model", Description: "Switch the model for this thread", Argument: "model", Current: s.model, Choices: models},
		{Name: "effort", Description: "Set reasoning effort", Current: s.effort, Choices: levels},
		{Name: "permissions", Description: "choose what Codex is allowed to do", Current: permission, Choices: rows},
		{Name: "plan", Description: "Switch to plan mode", Argument: "[task]"},
		{Name: "default", Description: "Leave plan mode"},
		{Name: "status", Description: "Show settings, permissions and token usage"},
		{Name: "context", Description: "Show context window and token usage"},
		{Name: "pwd", Description: "Show the working directory"},
		{Name: "cwd", Description: "Show the working directory"},
		{Name: "cd", Description: "Change the current working directory", Argument: "[path]"},
		{Name: "ps", Description: "List background terminals", Argument: "[stop <id>]"},
		{Name: "stop", Description: "Stop all background terminals for this thread"},
		{Name: "clean", Description: "Stop all background terminals for this thread"},
		{Name: "compact", Description: "Summarize the conversation to free context"},
		{Name: "review", Description: "Review uncommitted changes or give instructions", Argument: "[instructions, --base branch or --commit SHA]"},
		{Name: "goal", Description: "Show or update the task goal", Argument: "[objective, edit, pause, resume or clear]"},
		{Name: "side", Description: "Start a side conversation", Argument: "<question>"},
		{Name: "btw", Description: "Start a side conversation", Argument: "<question>"},
		{Name: "agents", Description: "Open the agent command center", Argument: "[threadId]"},
		{Name: "subagents", Description: "Switch between this session's subagents", Argument: "[threadId|prev|next]"},
		{Name: "archive", Description: "Archive this session", Argument: "[confirm|unarchive]"},
		{Name: "delete", Description: "Permanently delete this session", Argument: "[confirm]"},
		{Name: "export", Description: "Export the conversation as markdown", Argument: "[filename]"},
		{Name: "recap", Description: "Summarize the current conversation now"},
		{Name: "memories", Description: "Configure memory use and generation", Argument: "[on|off|reset]"},
		{Name: "approve", Description: "Approve one retry of a recent auto-review denial", Argument: "[reviewId]"},
		{Name: "statusline", Description: "Configure which items appear in the status line", Argument: "[item on|off|reset]"},
		{Name: "title", Description: "Configure which items appear in the window title", Argument: "[item on|off|reset]"},
		{Name: "mcp", Description: "List MCP servers and tools", Argument: "[verbose|login <name>|reload]"},
		{Name: "apps", Description: "Manage installed apps"},
		{Name: "plugins", Description: "Browse and manage plugins", Argument: "[browse|install <name>|uninstall <name>]"},
		{Name: "hooks", Description: "List configured hooks"},
		{Name: "skills", Description: "Browse enabled skills", Argument: "[name and task]"},
		{Name: "warnings", Description: "view retained warnings and diagnostic details"},
		{Name: "init", Description: "create an AGENTS.md file with instructions for Codex"},
		{Name: "login", Description: "Sign in to Codex", Argument: "[device|apikey <key>]"},
		{Name: "logout", Description: "Log out of Codex"},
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
		// Marked as skills, they are what $ offers in the message box, as in Codex's terminal.
		commands = append(commands, chat.SlashCommand{Name: sk.Name, Category: "skill", Description: firstText(sk.Interface.ShortDescription, sk.ShortDescription, sk.Description, "Run this skill"), Argument: "[task]"})
	}
	if c.stage != nil {
		commands = c.stage.Merged(commands)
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
	if c.hidden(name, args) {
		c.stage.Run(strings.TrimSpace("/" + name + " " + args))
		return nil
	}
	if args != "" && slices.Contains([]string{"default", "compact", "status", "context", "pwd", "cwd", "stop", "clean", "apps", "hooks", "init", "warnings", "recap", "logout"}, name) {
		return fmt.Errorf("/%s takes no arguments", name)
	}
	switch name {
	case "permissions":
		if args == "" {
			return errors.New("choose what Codex is allowed to do from the list")
		}
		return c.SetMode(args)
	case "model", "effort", "fast", "plan", "default":
		if name == "plan" && busy {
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
		flag, value, _ := strings.Cut(args, " ")
		switch flag {
		case "--base", "--commit":
			value = strings.TrimSpace(value)
			if value == "" || strings.ContainsAny(value, " \r\n\t") || strings.HasPrefix(value, "-") {
				return fmt.Errorf("supply one revision after %s", flag)
			}
			if flag == "--base" {
				target = map[string]string{"type": "baseBranch", "branch": value}
			} else {
				target = map[string]string{"type": "commit", "sha": value}
			}
		case "":
		default:
			target = map[string]string{"type": "custom", "instructions": args}
		}
		return c.call("review/start", map[string]any{"threadId": thread, "target": target}, c.taken)
	case "status":
		return c.status(s, thread)
	case "context":
		c.to.Put(chat.Item{ID: "card:context:" + strconv.Itoa(c.next()), Kind: chat.KindCard, Done: true, AtMs: c.now().UnixMilli(),
			Card: &chat.Card{Title: "Context window", Sections: []chat.Section{{Rows: []chat.Row{{Label: "Context window", Value: s.usage.window()}}}}}})
		return nil
	case "pwd", "cwd":
		c.mu.Lock()
		root := c.root
		c.mu.Unlock()
		c.note("", root, false)
		return nil
	case "cd":
		return c.changeDir(thread, args)
	case "side", "btw":
		if args == "" {
			return errors.New("write the question after /" + name)
		}
		return c.startSide(thread, "/"+name+" "+args, args)
	case "recap":
		return c.startSide(thread, "Recap", "Provide a concise recap of the conversation so far.")
	case "agents", "subagents":
		return c.agentsView(name, args)
	case "archive", "delete":
		return c.archiveOrDelete(name, thread, args)
	case "export":
		return c.exportMarkdown(thread, args)
	case "memories":
		return c.memories(thread, args)
	case "approve":
		return c.approveDenied(thread, args)
	case "statusline", "title":
		return c.configureSurface(name, args)
	case "login", "logout":
		return c.authCommand(name, args)
	case "ps":
		return c.managePS(thread, args)
	case "plugins":
		return c.managePlugins(args)
	case "stop", "clean":
		return c.call("thread/backgroundTerminals/clean", map[string]string{"threadId": thread}, func(_ json.RawMessage, no *refusal) {
			if no != nil {
				c.notice("", "Codex could not stop background terminals: "+no.Message)
				return
			}
			c.mu.Lock()
			c.bgTasks = nil
			c.mu.Unlock()
			c.publishAround()
			c.note("", "Codex stopped background terminals for this thread.", false)
		})
	case "init":
		// The prompt Codex's own terminal sends for /init, word for word.
		if busy {
			return errors.New("wait for this turn to finish before running /init")
		}
		return c.sendInput([]map[string]string{{"type": "text", "text": initPrompt}})
	case "goal":
		return c.GoalCommand(args, events.GoalChange{})
	case "warnings":
		c.mu.Lock()
		kept := slices.Clone(c.warnings)
		c.mu.Unlock()
		card := &chat.Card{Title: "Warnings", Lead: "No warnings in this session."}
		if len(kept) > 0 {
			card.Lead = strconv.Itoa(len(kept)) + " warnings"
			card.Sections = []chat.Section{{Rows: kept}}
		}
		c.to.Put(chat.Item{ID: "card:warnings:" + strconv.Itoa(c.next()), Kind: chat.KindCard, Card: card, Done: true})
		return nil
	case "mcp", "apps", "hooks":
		if name == "mcp" && args != "" && args != "verbose" {
			return c.manageMCP(args)
		}
		return c.inventory(name, thread, args == "verbose", "", nil)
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

type threadGoal struct {
	ThreadID                    string
	CreatedAt                   int64
	Objective, Status, TimeUsed string
	TokensUsed, TokenBudget     int64
}

func (g threadGoal) key(thread string) string {
	if g.CreatedAt == 0 {
		return ""
	}
	return thread + ":" + strconv.FormatInt(g.CreatedAt, 10)
}

// goalUpdated takes in what Codex says about the thread's goal by itself. It
// is over once Codex calls it complete. One that is paused, blocked or out of
// its budget still waits to be met.
func (c *Chat) goalUpdated(params json.RawMessage, line []byte) {
	var p struct {
		Goal *threadGoal
	}
	if json.Unmarshal(params, &p) != nil {
		return
	}
	goal, complete := "", false
	if p.Goal != nil {
		complete = p.Goal.Status == "complete"
		if !complete && p.Goal.Status != "paused" {
			goal = p.Goal.Objective
		}
	}
	c.mu.Lock()
	if p.Goal != nil && p.Goal.ThreadID != "" && p.Goal.ThreadID != c.thread {
		c.mu.Unlock()
		return
	}
	if complete && c.activeGoal != "" && c.activeGoal != p.Goal.Objective {
		c.mu.Unlock()
		return
	}
	changed := c.activeGoal != goal
	c.activeGoal = goal
	thread := c.thread
	c.mu.Unlock()
	if complete {
		c.to.Report(events.Event{Kind: events.GoalEnded, Goal: events.GoalChange{Objective: p.Goal.Objective, Key: p.Goal.key(thread)}, Provider: Provider, Session: thread, Digest: digest(line)})
	}
	if changed {
		c.publishAround()
	}
}

// GoalCommand keeps the requested check with this RPC, including the lookup
// before a create. A lookup never changes a goal, even when it finds another one.
func (c *Chat) GoalCommand(args string, change events.GoalChange) error {
	c.mu.Lock()
	thread, ready := c.thread, c.ready && c.stdin != nil
	c.mu.Unlock()
	if !ready {
		return errors.New("wait for Codex to finish opening this thread")
	}
	args = strings.TrimSpace(args)
	change.Edit = strings.HasPrefix(args, "edit ")
	return c.goal(thread, args, change)
}

func (c *Chat) goal(thread, args string, change events.GoalChange) error {
	method := "thread/goal/set"
	params := map[string]string{"threadId": thread, "origin": "user"}
	switch args {
	case "", "status", "edit":
		method = "thread/goal/get"
		delete(params, "origin")
	case "clear":
		method = "thread/goal/clear"
	case "pause":
		params["status"] = "paused"
	case "resume":
		params["status"] = "active"
	default:
		if strings.HasPrefix(args, "edit ") {
			params["objective"] = strings.TrimSpace(strings.TrimPrefix(args, "edit "))
		} else {
			// Do not replace an existing goal with a mistyped command. Read
			// it first and require explicit editing to change its objective.
			method = "thread/goal/get"
			delete(params, "origin")
		}
	}
	return c.call(method, params, func(raw json.RawMessage, no *refusal) {
		var r struct {
			Cleared bool
			Goal    *threadGoal
		}
		switch {
		case no != nil:
			c.notice("", "Codex declined /goal: "+no.Message)
		case json.Unmarshal(raw, &r) != nil:
			c.notice("", "Codex returned an unreadable goal.")
		case r.Goal != nil && r.Goal.ThreadID != "" && r.Goal.ThreadID != thread:
			c.notice("", "Codex returned a goal for another thread.")
		case r.Cleared && method == "thread/goal/clear":
			c.to.Report(events.Event{Kind: events.GoalChanged, Provider: Provider, Session: thread})
			c.mu.Lock()
			c.activeGoal = ""
			c.mu.Unlock()
			c.publishAround()
			c.note("", "Goal cleared.", false)
		case r.Goal == nil:
			c.mu.Lock()
			c.activeGoal = ""
			c.mu.Unlock()
			c.publishAround()
			if method == "thread/goal/get" && args != "" && args != "status" && args != "edit" {
				if err := c.goal(thread, "edit "+args, change); err != nil {
					c.notice("", err.Error())
				}
				return
			}
			c.note("", "No current goal. Use /goal <objective> to set one.", false)
		default:
			c.mu.Lock()
			if r.Goal.Status == "paused" || r.Goal.Status == "cleared" || r.Goal.Status == "complete" {
				c.activeGoal = ""
			} else {
				c.activeGoal = r.Goal.Objective
			}
			c.mu.Unlock()
			c.publishAround()
			if objective := params["objective"]; method == "thread/goal/set" && objective != "" && r.Goal.Objective == objective && r.Goal.Status != "cleared" {
				change.Objective = objective
				change.Key = r.Goal.key(thread)
				c.to.Report(events.Event{Kind: events.GoalChanged, Provider: Provider, Session: thread, Goal: change})
				if r.Goal.Status == "complete" {
					c.to.Report(events.Event{Kind: events.GoalEnded, Provider: Provider, Session: thread, Goal: change, Digest: digest(raw)})
				}
			}
			rows := []chat.Row{
				{Label: "Goal:", Value: r.Goal.Objective},
				{Label: "Status:", Value: r.Goal.Status},
			}
			if r.Goal.TimeUsed != "" {
				rows = append(rows, chat.Row{Label: "Time used:", Value: r.Goal.TimeUsed})
			}
			if r.Goal.TokensUsed > 0 {
				rows = append(rows, chat.Row{Label: "Tokens used:", Value: compact(r.Goal.TokensUsed)})
			}
			if r.Goal.TokenBudget > 0 {
				rows = append(rows, chat.Row{Label: "Token budget:", Value: compact(r.Goal.TokenBudget)})
			}
			var acts []chat.Action
			if r.Goal.Status == "paused" {
				acts = append(acts, chat.Action{Label: "Resume", Command: "goal", Args: "resume"})
			} else {
				acts = append(acts, chat.Action{Label: "Pause", Command: "goal", Args: "pause"})
			}
			acts = append(acts, chat.Action{Label: "Clear", Command: "goal", Args: "clear", Warn: true})
			lead := ""
			if method == "thread/goal/get" {
				lead = "Use /goal edit <objective> to replace it."
				if change.Check {
					lead = "This goal is still in place, so yours was not set and nothing will be checked. Use /goal edit <objective>, ticked again, to replace it."
				}
			}
			c.to.Put(chat.Item{
				ID:   "card:goal:" + strconv.Itoa(c.next()),
				Kind: chat.KindCard,
				Card: &chat.Card{Title: "Goal", Lead: lead, Actions: acts, Sections: []chat.Section{{Rows: rows}}},
				Done: true,
			})
		}
	})
}

// Read just names and statuses, avoiding hook commands and server addresses.
func (c *Chat) inventory(name, thread string, verbose bool, cursor string, lines []string) error {
	params := map[string]any{"threadId": thread}
	if cursor != "" {
		params["cursor"] = cursor
	}
	method := "mcpServerStatus/list"
	switch name {
	case "plugins":
		method = "plugin/installed"
		params = map[string]any{"cwds": []string{c.root}}
	case "apps":
		method = "app/installed"
	case "hooks":
		method = "hooks/list"
	case "ps":
		method = "thread/backgroundTerminals/list"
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
				Name, RuntimeStatus, AuthStatus string
				ProcessID, Command              string
				Tools                           map[string]json.RawMessage
				Hooks                           []struct {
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
			if d.ProcessID != "" {
				add(d.ProcessID+" · "+d.Command, true)
			}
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
				if verbose && d.AuthStatus != "" {
					text += " · " + d.AuthStatus
				}
				if len(names) > 0 {
					text += " · " + strings.Join(names, ", ")
				}
				add(d.Name+" · "+text, true)
			}
		}
		if name == "mcp" && cursor == "" && r.NextCursor == "" {
			card := &chat.Card{
				Title:   "MCP servers",
				Lead:    strconv.Itoa(len(r.Data)) + " servers",
				Actions: []chat.Action{{Label: "Reload MCP", Command: "mcp", Args: "reload"}},
			}
			if len(r.Data) == 0 {
				card.Lead = "No MCP servers configured."
			} else {
				sec := chat.Section{}
				for _, d := range r.Data {
					if d.Name == "" {
						continue
					}
					var names []string
					for tool := range d.Tools {
						names = append(names, tool)
					}
					slices.Sort(names)
					val := firstText(d.RuntimeStatus, "unknown")
					note := ""
					if verbose && d.AuthStatus != "" {
						note = d.AuthStatus
					}
					if len(names) > 0 {
						if note != "" {
							note += " · "
						}
						note += strings.Join(names, ", ")
					}
					var acts []chat.Action
					if !strings.ContainsAny(d.Name, " \t\r\n") {
						acts = []chat.Action{{Label: "Login", Command: "mcp", Args: "login " + d.Name}}
					}
					sec.Rows = append(sec.Rows, chat.Row{Label: d.Name, Value: val, Note: note, Actions: acts})
				}
				card.Sections = []chat.Section{sec}
			}
			c.to.Put(chat.Item{ID: "card:mcp:" + strconv.Itoa(c.next()), Kind: chat.KindCard, Card: card, Done: true})
			return
		}
		if r.NextCursor != "" && r.NextCursor != cursor {
			if err := c.inventory(name, thread, verbose, r.NextCursor, lines); err != nil {
				c.notice("", err.Error())
			}
			return
		}
		c.note("", chat.Clip(firstText(strings.Join(lines, "\n"), "No entries for /"+name+".")), false)
	})
}
