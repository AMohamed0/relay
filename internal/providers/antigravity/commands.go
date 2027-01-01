package antigravity

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/AMohamed0/relay/internal/chat"
	"github.com/AMohamed0/relay/internal/events"
	"github.com/AMohamed0/relay/internal/models"
)

type modelRequest struct {
	Session string `json:"sessionId"`
	Model   string `json:"modelId"`
}

type option struct {
	Session string `json:"sessionId"`
	Config  string `json:"configId"`
	Value   string `json:"value"`
}

type menu struct {
	commands      []chat.SlashCommand
	models        []models.Model
	model, effort string
	// mode is the mode agy last said it is in, and modes what it offers.
	mode     string
	modes    []chat.Mode
	changing bool
	context  struct {
		Used int64 `json:"used"`
		Size int64 `json:"size"`
	}
	// parts are what the context in use is, and counted agy's count of the
	// turn so far, from which the next request's own is told.
	parts   []chat.ContextPart
	counted spent
}

// filled takes in how full the context is. agy adds up what a turn's
// requests used, so the last request is what is new since the count before,
// or the whole count when it is the turn's first.
func (m *menu) filled(raw json.RawMessage) {
	_ = json.Unmarshal(raw, &m.context)
	var u struct {
		Meta struct {
			Antigravity struct {
				TurnUsage spent `json:"turnUsage"`
			} `json:"antigravity"`
		} `json:"_meta"`
	}
	_ = json.Unmarshal(raw, &u)
	now, was := u.Meta.Antigravity.TurnUsage, m.counted
	m.counted = now
	if m.parts = now.parts(m.context.Used); m.parts == nil {
		m.parts = spent{
			Input: now.Input - was.Input, CacheRead: now.CacheRead - was.CacheRead, CacheWritten: now.CacheWritten - was.CacheWritten,
			Output: now.Output - was.Output, Thought: now.Thought - was.Thought,
		}.parts(m.context.Used)
	}
}

// configure reads the selected values from agy's full set of options. Return
// the mode from this response alone so a stale value cannot confirm startup.
func (m *menu) configure(raw json.RawMessage) string {
	var r struct {
		Options []struct {
			ID    string `json:"id"`
			Value any    `json:"currentValue"`
		} `json:"configOptions"`
	}
	if json.Unmarshal(raw, &r) != nil {
		return ""
	}
	var mode string
	for _, o := range r.Options {
		value, _ := o.Value.(string)
		switch o.ID {
		case "mode":
			mode = value
		case "model":
			m.model = value
		case "thought_level":
			m.effort = value
		}
	}
	return mode
}

// advertise replaces the whole command list, including when a command is
// withdrawn. Configuration is handled separately and never sent as a prompt.
func (m *menu) advertise(raw json.RawMessage) {
	var r struct {
		Commands []struct {
			Name        string `json:"name"`
			Description string `json:"description"`
			Input       struct {
				Hint string `json:"hint"`
			} `json:"input"`
		} `json:"availableCommands"`
	}
	if json.Unmarshal(raw, &r) != nil {
		return
	}
	m.commands = nil
	seen := map[string]bool{"model": true, "effort": true, "mode": true, "status": true, "context": true}
	for _, cmd := range r.Commands {
		if cmd.Name == "" || seen[cmd.Name] || strings.Contains(cmd.Name, "/") || strings.IndexFunc(cmd.Name, unicode.IsSpace) >= 0 || strings.IndexFunc(cmd.Name, unicode.IsControl) >= 0 {
			continue
		}
		seen[cmd.Name] = true
		hint := cmd.Input.Hint
		if cmd.Name == "goal" && hint == "" {
			hint = "goal"
		}
		m.commands = append(m.commands, chat.SlashCommand{Name: cmd.Name, Description: cmd.Description, Argument: hint})
	}
}

// controls are the pickers for the model and for its thinking level. Only
// the levels the model in use can run at are offered.
func (m *menu) controls() []chat.SlashCommand {
	var list []chat.SlashCommand
	if len(m.models) > 0 {
		choices := make([]chat.Choice, 0, len(m.models))
		for _, one := range m.models {
			choices = append(choices, chat.Choice{ID: one.ID, Label: one.Label})
		}
		list = append(list, chat.SlashCommand{Name: "model", Description: "Switch the model for this session", Choices: choices, Current: m.model})
	}
	if known, ok := models.Find(m.models, m.model); ok && len(known.Levels) > 0 {
		levels := make([]chat.Choice, 0, len(known.Levels))
		for _, level := range known.Levels {
			levels = append(levels, chat.Choice{ID: level, Label: level})
		}
		list = append(list, chat.SlashCommand{Name: "effort", Description: "Change the thinking level", Choices: levels, Current: m.effort})
	}
	return list
}

func offered(choices []chat.Choice, id string) bool {
	return id != "" && slices.ContainsFunc(choices, func(choice chat.Choice) bool { return choice.ID == id })
}

func (c *Chat) publish() {
	if !c.ready {
		return
	}
	list := append(c.menu.controls(),
		chat.SlashCommand{Name: "status", Description: "Show the model, thinking level and mode"},
		chat.SlashCommand{Name: "context", Description: "Show how much context is in use"},
	)
	seen := map[string]bool{}
	for _, cmd := range list {
		seen[cmd.Name] = true
	}
	for _, cmd := range c.menu.commands {
		if !seen[cmd.Name] {
			seen[cmd.Name] = true
			list = append(list, cmd)
		}
	}
	for _, cmd := range hostCommands {
		if !seen[cmd.Name] {
			seen[cmd.Name] = true
			list = append(list, cmd)
		}
	}
	now := facts{version: c.known().version}
	for _, cmd := range list {
		now.own = append(now.own, cmd.Name)
	}
	for _, cmd := range c.menu.commands {
		now.advertised = append(now.advertised, cmd.Name)
	}
	c.facts.Store(&now)
	if c.stage != nil {
		list = c.stage.Merged(list)
	}
	chat.Publish(c.to, list)
	c.publishAround()
	c.keep()
}

func (c *Chat) notice(text string, warn bool) {
	c.items++
	c.to.Put(chat.Item{ID: "notice:" + strconv.Itoa(c.items), Kind: chat.KindNotice, Text: text, Warn: warn, Done: true})
}

var errChanging = errors.New("wait for Antigravity to confirm the change and send again")

// errCommand turns down a message that Antigravity would run as a command.
var errCommand = errors.New("that message looks like a command. Pick it from the menu or start the message another way")

// Slash runs an explicit command from the window. Only commands advertised
// by the agent use session/prompt, as specified by ACP v1.
func (c *Chat) Slash(name, args string) error {
	return c.slash(name, args, events.GoalChange{})
}

// GoalCommand keeps the check with the prompt it belongs to until agy answers.
func (c *Chat) GoalCommand(args string, change events.GoalChange) error {
	return c.slash("goal", args, change)
}

func (c *Chat) slash(name, args string, change events.GoalChange) error {
	args = strings.TrimSpace(args)
	c.mu.Lock()
	open := c.session != "" && c.stdin != nil || c.away()
	c.mu.Unlock()
	if open && c.staged(name, args) {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.away() {
		return errAway
	}
	if c.stdin == nil {
		return errGone
	}
	if !c.ready {
		return errors.New("wait for Antigravity to finish starting")
	}
	switch name {
	case "status", "context":
		if args != "" {
			return fmt.Errorf("/%s takes no arguments", name)
		}
		if name == "status" {
			settings := []string{c.menu.model}
			if c.menu.effort != "" {
				settings = append(settings, c.menu.effort+" thinking")
			}
			mode := cmp.Or(c.menu.mode, c.Launch.Mode)
			if c.skipping {
				mode = liveSkipMode.Label
			}
			c.notice(strings.Join(append(settings, mode+" mode"), " · "), false)
		} else if u := c.menu.context; u.Size > 0 {
			c.notice(fmt.Sprintf("Using %d of %d context tokens.", u.Used, u.Size), false)
		} else {
			c.notice("Antigravity has not reported context usage yet.", false)
		}
		return nil
	}
	if handled, err := c.hostSlash(name, args); handled {
		return err
	}
	if c.menu.changing {
		return errChanging
	}
	if c.turn != nil {
		return errors.New("wait for Antigravity to finish this turn and try again")
	}
	for _, cmd := range c.menu.controls() {
		if cmd.Name == name && offered(cmd.Choices, args) {
			return c.change(name, args)
		}
	}
	for _, cmd := range c.menu.commands {
		if cmd.Name != name {
			continue
		}
		if name == "goal" && args == "" {
			return errors.New("write a goal after /goal")
		}
		text := "/" + name
		if args != "" {
			text += " " + args
		}
		if err := c.prompt(chat.Draft{Text: text}, []block{{Type: "text", Text: text}}); err != nil {
			return err
		}
		if name == "goal" {
			change.Objective = args
			c.turn.goal = change
		}
		return nil
	}
	return fmt.Errorf("that /%s command or choice is unavailable in Antigravity", name)
}

// change serializes setting changes. A rejected choice leaves the session
// usable and is reported to the person, without starting a model turn.
func (c *Chat) change(name, value string) error {
	config, what := "thought_level", "thinking level"
	if name == "model" {
		config, what = "model", "model"
	}
	err := c.call("session/set_config_option", option{c.session, config, value}, func(result json.RawMessage, failed *problem, _ []byte) {
		c.menu.changing = false
		if failed != nil {
			c.notice("Antigravity could not change the "+what+". "+failed.Message, true)
			return
		}
		// With the model, agy says which level it now runs at: the one before
		// where the new model has it, and one of its own where it does not.
		c.menu.configure(result)
		now := c.menu.effort
		if name == "model" {
			now = c.menu.model
		}
		if now != value {
			c.notice("Antigravity did not confirm the "+what+".", true)
			return
		}
		c.publish()
		c.notice("Antigravity set the "+what+" to "+value+".", false)
	})
	c.menu.changing = err == nil
	return err
}
