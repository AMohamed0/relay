package claude

import (
	"cmp"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/AMohamed0/relay/internal/chat"
	"github.com/AMohamed0/relay/internal/events"
	"github.com/AMohamed0/relay/internal/models"
)

// Claude Code 2.1.347 sends its commands, models and output styles in the
// initialize response. A later commands_changed replaces the commands only.
const commandRequest = "relay-commands"

type commandInfo struct {
	Name, Description, MenuDescription, ArgumentHint string
	Aliases                                          []string
	Builtin                                          bool
}

func (c *Chat) controlResponse(raw json.RawMessage) {
	var reply struct {
		ID       string `json:"request_id"`
		Subtype  string
		Response json.RawMessage
		Error    string
	}
	if json.Unmarshal(raw, &reply) != nil {
		return
	}
	switch {
	case strings.HasPrefix(reply.ID, controlsRequest):
		c.controlApplied(reply.ID, reply.Subtype == "success", reply.Error)
	case strings.HasPrefix(reply.ID, extraRequest):
		c.extraAnswer(reply.ID, reply.Subtype == "success", reply.Response, reply.Error)
	case strings.HasPrefix(reply.ID, rewindRequest):
		c.rewound(reply.ID, reply.Subtype == "success", reply.Response, reply.Error)
	case strings.HasPrefix(reply.ID, cardRequest):
		c.reported(reply.ID, reply.Subtype == "success", reply.Response, reply.Error)
	case strings.HasPrefix(reply.ID, modeRequest):
		c.modeAnswer(reply.ID, reply.Subtype == "success", reply.Response, reply.Error)
	case reply.ID == commandRequest && reply.Subtype == "success":
		c.updateCommands(reply.Response)
	case reply.ID == usageRequest && reply.Subtype == "success":
		c.usedBefore(reply.Response)
		c.to.Usage(planReadings(reply.Response, c.now()))
	case reply.ID == contextRequest:
		c.leftAfter(reply.Response, reply.Subtype == "success")
	case reply.ID == "relay-settings":
		c.appliedSettings(reply.Response, reply.Subtype == "success")
	}
}

func choices(values ...string) []chat.Choice {
	out := make([]chat.Choice, 0, len(values))
	for _, value := range values {
		out = append(out, chat.Choice{ID: value, Label: value})
	}
	return out
}

type commandModel struct {
	Value, DisplayName, ResolvedModel, Description string
	SupportsFastMode                               bool
	// Overflow marks a version Claude Code lists apart from its current ones.
	Overflow            bool
	SupportsThinkingOff *bool
	// SupportedEffortLevels are the thinking levels it can run at.
	SupportedEffortLevels []string
}

// Claude Code parses @agent- references as tokens, trimming punctuation at
// the end. Offer only names that round-trip intact, including plugin:agent.
var agentToken = regexp.MustCompile(`^[a-zA-Z0-9_.:-]*[a-zA-Z0-9_]$`)

type agentInfo struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Model       string `json:"model"`
	Source      string `json:"-"`
}

func (c *Chat) setAgents(names []string) {
	infos := make([]agentInfo, 0, len(names))
	for _, name := range names {
		infos = append(infos, agentInfo{Name: name})
	}
	c.setAgentInfos(infos)
}

func (c *Chat) setAgentInfos(list []agentInfo) {
	seen := make(map[string]bool)
	var agents []string
	var infos []agentInfo
	for _, info := range append(slices.Clone(list), c.discoverDiskAgents()...) {
		if len(info.Name) <= 512 && agentToken.MatchString(info.Name) && !seen[info.Name] {
			agents = append(agents, info.Name)
			infos = append(infos, info)
			seen[info.Name] = true
		}
	}
	c.mu.Lock()
	changed := !slices.Equal(c.agents, agents)
	c.agents = agents
	c.agentInfos = infos
	c.mu.Unlock()
	if changed {
		c.publishAround()
	}
}

func (c *Chat) updateCommands(raw json.RawMessage) {
	var info struct {
		Commands        []commandInfo
		Agents          []agentInfo
		Models          []commandModel
		Version         string   `json:"claude_code_version"`
		Mode            string   `json:"current_permission_mode"`
		Style           string   `json:"output_style"`
		Styles          []string `json:"available_output_styles"`
		FastState       string   `json:"fast_mode_state"`
		FastDisabled    string   `json:"fast_mode_disabled_reason"`
		SandboxEnabled  bool     `json:"sandbox_enabled"`
		RemoteAvailable bool     `json:"remote_control_available"`
	}
	if json.Unmarshal(raw, &info) != nil {
		return
	}
	if info.Agents != nil {
		c.setAgentInfos(info.Agents)
	}
	if info.Commands == nil {
		return
	}
	if c.pickers == nil {
		c.mu.Lock()
		c.settings.mode = cmp.Or(info.Mode, c.Launch.Mode)
		c.settings.version = info.Version
		c.settings.style = info.Style
		c.settings.resolved = map[string]string{}
		c.sandbox = info.SandboxEnabled
		c.fastOn = info.FastState == "on"
		c.remoteAvailable = info.RemoteAvailable
		c.mu.Unlock()
		c.pickers = map[string][]chat.Choice{
			"effort":       choices(Efforts()...),
			"output-style": choices(info.Styles...),
			"sandbox":      choices("on", "off"),
		}
		if info.FastDisabled == "" || (info.FastDisabled == "sdk_opt_in_required" && slices.ContainsFunc(info.Models, func(m commandModel) bool { return m.SupportsFastMode })) {
			c.pickers["fast"] = choices("on", "off")
		}
		for _, m := range info.Models {
			if m.Value != "" {
				c.settings.resolved[m.Value] = m.ResolvedModel
				c.pickers["model"] = append(c.pickers["model"], chat.Choice{ID: m.Value, Label: cmp.Or(m.DisplayName, m.Value)})
			}
		}
		c.settings.models = modelList(info.Models, info.Version, c.now())
		c.to.Models(c.settings.models)
	}
	sandboxState := "off"
	if info.SandboxEnabled {
		sandboxState = "on"
	}
	current := map[string]string{
		"model": cmp.Or(c.Launch.Model, "default"), "effort": cmp.Or(c.Launch.Effort, "auto"),
		"output-style": c.settings.style, "fast": cmp.Or(info.FastState, "off"),
		"thinking": "on", "sandbox": sandboxState,
	}
	for _, cmd := range c.commands {
		current[cmd.Name] = cmd.Current
	}
	if c.commands == nil {
		c.settings.update(current)
	}
	seen := map[string]bool{"status": true, "skills": true}
	commands := []chat.SlashCommand{
		{Name: "status", Description: "Show Claude Code’s model, effort and permissions"},
		{Name: "skills", Description: "List available custom skills and commands"},
	}
	commands = append(commands,
		chat.SlashCommand{Name: "thinking", Description: "Set extended thinking for this session", Choices: choices("on", "off"), Current: current["thinking"]},
		chat.SlashCommand{Name: "sandbox", Description: "Toggle sandbox for this session", Choices: choices("on", "off"), Current: current["sandbox"]},
	)
	seen["thinking"] = true
	seen["sandbox"] = true
	if len(c.pickers["fast"]) > 0 {
		commands = append(commands, chat.SlashCommand{Name: "fast", Description: "Set Fast mode for this session. Fast mode uses more allowance.", Choices: choices("on", "off"), Current: current["fast"]})
		seen["fast"] = true
	}
	for _, one := range drawn {
		seen[one.Name] = true
		commands = append(commands, one)
	}
	var skills []string
	for _, cmd := range info.Commands {
		// Relay starts a new session for /clear. The others require the
		// terminal or a server-launched workflow.
		switch cmd.Name {
		case "clear", "focus", "__remote-workflow", "workflow-launch-exec":
			continue
		case "fast":
			if c.pickers["fast"] == nil {
				continue
			}
		}
		for _, name := range append([]string{cmd.Name}, cmd.Aliases...) {
			if seen[name] || name == "" || strings.Contains(name, "/") || strings.IndexFunc(name, unicode.IsSpace) >= 0 || strings.IndexFunc(name, unicode.IsControl) >= 0 {
				continue
			}
			seen[name] = true
			if !cmd.Builtin && name == cmd.Name {
				skills = append(skills, "/"+name)
			}
			commands = append(commands, chat.SlashCommand{
				Name: name, Description: cmp.Or(cmd.MenuDescription, cmd.Description), Argument: cmd.ArgumentHint,
				Choices: c.pickers[cmd.Name], Current: current[cmd.Name],
			})
		}
	}
	c.mu.Lock()
	c.skills = skills
	c.mu.Unlock()
	c.publishCommands(commands)
	if c.beside != nil {
		c.beside.Learn()
	}
}

// publishCommands keeps the commands Relay can carry out, and offers them
// with the ones only Claude Code's own program has.
func (c *Chat) publishCommands(commands []chat.SlashCommand) {
	c.mu.Lock()
	levels := c.settings.levels(cmp.Or(c.settings.model, c.Launch.Model, "default"))
	for i, one := range commands {
		if one.Name == "effort" && one.Choices != nil {
			commands[i].Choices = levels
		}
	}
	c.commands = commands
	c.mu.Unlock()
	if c.beside != nil {
		commands = c.beside.Merged(commands)
	}
	chat.Publish(c.to, commands)
}

// GoalCommand waits for the active_goal notice before replacing a watch.
func (c *Chat) GoalCommand(args string, change events.GoalChange) error {
	args = strings.TrimSpace(args)
	switch args {
	case "", "status", "pause", "resume", "edit":
		return c.slash("goal", args)
	case "clear", "stop", "off", "reset", "none", "cancel":
		change.Objective = ""
	default:
		change.Edit = strings.HasPrefix(args, "edit ")
		change.Objective = strings.TrimSpace(strings.TrimPrefix(args, "edit "))
	}
	c.mu.Lock()
	if c.pendingGoal != nil {
		c.mu.Unlock()
		return fmt.Errorf("wait for Claude Code to confirm the previous goal")
	}
	c.pendingGoal, c.pendingNext = &change, !c.resting
	c.mu.Unlock()
	err := c.slash("goal", args)
	if err != nil {
		c.mu.Lock()
		if c.pendingGoal == &change {
			c.pendingGoal, c.pendingNext = nil, false
		}
		c.mu.Unlock()
	}
	return err
}

// Slash uses Claude Code's own command parser. In print mode /model and
// /effort run locally and skills run with their workspace and arguments.
func (c *Chat) Slash(name, args string) error {
	return c.slash(name, args)
}

func (c *Chat) slash(name, args string) error {
	c.mu.Lock()
	known := slices.ContainsFunc(c.commands, func(cmd chat.SlashCommand) bool { return cmd.Name == name })
	skills := c.skills
	c.mu.Unlock()
	if c.staged(name, args) {
		return nil
	}
	// The commands Relay carries out itself are always on offer.
	if handled, err := c.extra(name, args); handled {
		return err
	}
	if !known {
		return fmt.Errorf("/%s is unavailable in this Claude Code session", name)
	}
	// A command whose answer is a panel in the terminal is drawn as a card
	// from the facts Claude Code hands out for it.
	if _, drawn := panels[name]; drawn && strings.TrimSpace(args) == "" {
		return c.panel(name)
	}
	if name == "fast" || name == "thinking" || name == "sandbox" {
		return c.changeControl(name, strings.TrimSpace(args))
	}
	if name == "skills" {
		if strings.TrimSpace(args) != "" {
			return fmt.Errorf("/%s takes no arguments", name)
		}
		text := cmp.Or(strings.Join(skills, ", "), "No custom skills are available in this session.")
		c.to.Put(chat.Item{ID: "skills:" + rand.Text(), Kind: chat.KindNotice, Text: text, Done: true})
		return nil
	}
	return c.say(commandLine(name, args), false)
}

func commandLine(name, args string) string {
	if args != "" {
		return "/" + name + " " + args
	}
	return "/" + name
}

type localCommand struct {
	Command, Args, Form string
}

// Local commands do not echo a user message. The assistant's reply names the
// command, with a note when a setting actually changed.
func (c *Chat) localCommand(id string, run localCommand) {
	c.to.Put(chat.Item{ID: "user:" + id, Kind: chat.KindUser, Text: commandLine(run.Command, run.Args), Done: true})
	if (run.Form != "note" && run.Form != "note_and_more") || len(c.pickers[run.Command]) == 0 {
		return
	}
	commands := slices.Clone(c.commands)
	for i, cmd := range commands {
		if cmd.Name == run.Command {
			commands[i].Current = run.Args
		}
	}
	defer func() { c.publishCommands(commands) }()
	if run.Command == "model" || run.Command == "effort" {
		c.mu.Lock()
		switch run.Command {
		case "model":
			c.settings.model = run.Args
			// Kept by its exact ID, as a session is started with it.
			c.kept.Model = cmp.Or(c.settings.resolved[run.Args], run.Args)
			if run.Args == "default" {
				c.kept.Model = ""
			}
		case "effort":
			c.settings.effort = run.Args
			if run.Args == "auto" {
				c.kept.Effort = ""
			} else if run.Args != "ultracode on" && run.Args != "ultracode off" && models.IsLevel(run.Args) {
				c.kept.Effort = run.Args
			}
		}
		kept := c.kept
		c.mu.Unlock()
		chat.PublishSettings(c.to, kept)
		c.publishAround()
		_ = c.requestSettings()
	}
}

// Skills are replayed as a user message containing the command name and
// arguments. The order of the tags differs in the history file.
func commandText(text string) string {
	if !strings.HasPrefix(text, "<command-") {
		return text
	}
	_, rest, _ := strings.Cut(text, "<command-name>/")
	name, _, ok := strings.Cut(rest, "</command-name>")
	if !ok || name == "" {
		return text
	}
	_, rest, _ = strings.Cut(text, "<command-args>")
	args, _, _ := strings.Cut(rest, "</command-args>")
	return commandLine(name, args)
}

// In history Claude stores local commands and their replies as system notes,
// not as messages and turns. It reports whether the line held a reply.
func (c *Chat) localOutput(id string, line []byte) bool {
	var item struct{ Content string }
	if json.Unmarshal(line, &item) != nil {
		return false
	}
	if command := commandText(item.Content); command != item.Content {
		c.to.Put(chat.Item{ID: "user:" + id, Kind: chat.KindUser, Text: strings.TrimSpace(command), Done: true})
		return false
	}
	for _, stream := range []string{"stdout", "stderr"} {
		tag := "local-command-" + stream
		if text, ok := strings.CutPrefix(item.Content, "<"+tag+">"); ok {
			text = strings.TrimSuffix(text, "</"+tag+">")
			if text != "" {
				c.to.Put(chat.Item{ID: id + ":0", Kind: chat.KindText, Text: text, Done: true})
				return true
			}
		}
	}
	return false
}
