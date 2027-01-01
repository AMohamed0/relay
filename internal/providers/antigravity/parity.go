package antigravity

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/AMohamed0/relay/internal/chat"
	"github.com/AMohamed0/relay/internal/events"
)

// userMessage is one of the person's messages. after is agy's ID for its own
// message just before it, empty when something else came before.
type userMessage struct {
	itemID, after, text string
}

type authMethod struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
}

type planTier struct {
	Name       string `json:"name"`
	ID         string `json:"id"`
	UpgradeURI string `json:"upgradeUri"`
}

type artifactRecord struct {
	Name       string
	Path       string
	Summary    string
	UserFacing bool
	Feedback   bool
	UpdatedAt  time.Time
}

type subagentRecord struct {
	ID     string
	Name   string
	Role   string
	Status string
	Prompt string
}

type bgTaskRecord struct {
	ID      string
	Command string
	Status  string
	Output  string
}

type btwSession struct {
	cardID string
	title  string
	text   strings.Builder
}

var agyRef = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:@/-]{0,127}$`)

// cli runs a bounded agy management subcommand (mcp, plugin, agent, login, -p /credits).
// Caller holds c.mu; cli releases c.mu while the subprocess runs so it never blocks the session.
func (c *Chat) cli(args ...string) ([]byte, error) {
	exe := c.Launch.Executable
	if exe == "" || !filepath.IsAbs(exe) {
		return nil, errors.New("the Antigravity executable is not configured")
	}
	parent := context.Background()
	if c.running != nil {
		parent = c.running
	}
	dir := c.Dir
	env := slices.Clone(c.Env)
	c.mu.Unlock()
	defer c.mu.Lock()
	ctx, cancel := context.WithTimeout(parent, 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, args...)
	cmd.Dir = dir
	if env != nil {
		cmd.Env = env
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if msg == "" {
			msg = err.Error()
		}
		return out, errors.New(chat.Clip(msg))
	}
	return out, nil
}

// hostCommands are the Antigravity CLI commands Relay provides alongside the
// ones agy advertises over ACP.
var hostCommands = []chat.SlashCommand{
	{Name: "btw", Description: "Ask a read-only side question without affecting history", Argument: "<question>"},
	{Name: "artifact", Description: "Review artifacts (plans, walkthroughs, tasks)", Argument: "[approve|reject|comment <name> <text>]"},
	{Name: "agents", Description: "List custom agents and live subagents"},
	{Name: "tasks", Description: "List background shell commands and their output"},
	{Name: "swarm", Description: "Open the live swarm board", Argument: "board"},
	{Name: "mcp", Description: "Manage Antigravity MCP servers", Argument: "[list|enable|disable|remove <name>]"},
	{Name: "plugin", Description: "Manage Antigravity plugins", Argument: "[list|install|uninstall|enable|disable|import <name>]"},
	{Name: "plugins", Description: "Manage Antigravity plugins", Argument: "[list|install|uninstall|enable|disable|import <name>]"},
	{Name: "hooks", Description: "Browse configured Antigravity hooks"},
	{Name: "permissions", Description: "View and edit permission rules", Argument: "[list|allow|ask|deny <rule>|remove <kind> <rule>]"},
	{Name: "add-dir", Description: "Add a folder to the workspace", Argument: "<path>"},
	{Name: "sandbox", Description: "Toggle terminal sandbox in settings", Argument: "[on|off]", Choices: []chat.Choice{{ID: "on", Label: "on"}, {ID: "off", Label: "off"}}},
	{Name: "credits", Description: "Show AI credit balance and plan tier"},
	{Name: "login", Description: "Sign in to Antigravity", Argument: "[status|<method>]"},
	{Name: "logout", Description: "Sign out of Antigravity"},
}

// Rewind goes back to before an earlier message of the person's. agy has no
// such request, but copies a conversation up to a message of its own, so the
// session goes on in a copy that ends just before theirs. Nothing comes before
// the first message, so going back to before it begins a new conversation.
func (c *Chat) Rewind(item, what string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.undisturbed(); err != nil {
		return err
	}
	if what != chat.RewindConversation {
		return errors.New("conversation-only rewind is supported in Antigravity (file revert is not supported over ACP)")
	}
	idx := slices.IndexFunc(c.userMessages, func(u userMessage) bool { return u.itemID == item })
	if idx < 0 {
		return errors.New("pick one of your own messages to go back to")
	}
	method, point := "session/fork", c.userMessages[idx].after
	switch {
	case idx == 0:
		method = "session/new"
	case point == "":
		// Without a point agy copies all of it, and would go on knowing what
		// the window no longer shows.
		return errors.New("nothing was rewound: Antigravity can go back only to where its own reply came right before your message")
	}
	return c.reopen(method, point, c.extraDirs, func(failed *problem) {
		if failed != nil {
			c.notice(strings.TrimSpace("Antigravity could not rewind the conversation. "+failed.Message), true)
			return
		}
		c.userMessages, c.point = c.userMessages[:idx], point
		chat.Cut(c.to, item)
		c.notice("Conversation rewound (history only; files were not reverted).", false)
	})
}

// undisturbed says why the session cannot be opened anew now, or nil when
// agy is at rest and nothing is under way.
func (c *Chat) undisturbed() error {
	switch {
	case c.stdin == nil:
		return errGone
	case !c.ready:
		return errors.New("wait for Antigravity to finish starting")
	case c.menu.changing:
		return errChanging
	case c.turn != nil || len(c.steps) > 0:
		return errors.New("wait for Antigravity to finish this turn and try again")
	case len(c.asks) > 0:
		return errors.New("answer what Antigravity asks first")
	}
	return nil
}

// current is the model, thinking level and mode the session is in now.
func (c *Chat) current() settings {
	now := settings{model: c.Launch.Model, effort: c.Launch.Effort, mode: c.menu.mode}
	for _, cmd := range c.menu.controls() {
		if cmd.Name == "model" && offered(cmd.Choices, cmd.Current) {
			now.model, now.effort = cmd.Current, c.menu.effort
		}
	}
	if now.mode == "" {
		now.mode = c.Launch.Mode
	}
	return now
}

// reopen has agy open a session with the given request and goes on in it,
// with the settings of the one before, which agy does not carry over. A copy
// ends at point. Until it is ready nothing can be sent, so that no message
// goes to the session being left. then is told how it went before that.
func (c *Chat) reopen(method, point string, dirs []string, then func(failed *problem)) error {
	given := c.current()
	params := map[string]any{"cwd": c.Dir, "mcpServers": c.mcpServers()}
	if method != "session/new" {
		params["sessionId"] = c.session
	}
	if len(dirs) > 0 {
		params["additionalDirectories"] = slices.Clone(dirs)
	}
	if point != "" {
		params["_meta"] = map[string]any{
			"jetbrains": map[string]any{
				"air": map[string]any{
					"fork": map[string]any{"messageId": point},
				},
			},
		}
	}
	err := c.call(method, params, func(result json.RawMessage, failed *problem, _ []byte) {
		var opened struct {
			Session string `json:"sessionId"`
		}
		_ = json.Unmarshal(result, &opened)
		if failed == nil && !events.SafeID(opened.Session) {
			failed = &problem{Message: "It named no session."}
		}
		if failed != nil {
			c.menu.changing = false
			then(failed)
			return
		}
		c.close()
		old := c.session
		c.session, c.ready = opened.Session, false
		if c.session != old && c.skipping {
			c.skipping = false
			c.publishModes()
		}
		c.menu.offered(result)
		then(nil)
		if c.closedSessions == nil {
			c.closedSessions = map[string]bool{}
		}
		c.closedSessions[old] = true
		_ = c.call("session/close", map[string]string{"sessionId": old}, func(json.RawMessage, *problem, []byte) {})
		// Stored, so that the session is resumed in this conversation and not
		// the one it left.
		c.to.Report(events.Event{Kind: events.SessionStarted, Provider: Provider, Session: c.session, Detail: "resume", Digest: digest([]byte("start " + c.session + c.now().String()))})
		c.configure(0, given)
	})
	c.menu.changing = err == nil
	return err
}

// hostSlash carries out one of the host-side Antigravity commands. Caller holds c.mu.
func (c *Chat) hostSlash(name, args string) (bool, error) {
	switch name {
	case "btw":
		if args == "" {
			return true, errors.New("write the question after /btw")
		}
		return true, c.startBTW(args)
	case "artifact":
		return true, c.manageArtifacts(args)
	case "swarm":
		if args != "" && args != "board" {
			return true, errors.New("use /swarm board")
		}
		c.showSwarmBoard()
		return true, nil
	case "agents":
		return true, c.showAgents()
	case "tasks":
		c.showTasks()
		return true, nil
	case "mcp":
		return true, c.manageMCP(args)
	case "plugin", "plugins":
		return true, c.managePlugins(args)
	case "hooks":
		c.showHooks()
		return true, nil
	case "permissions":
		return true, c.managePermissions(args)
	case "add-dir":
		return true, c.addDir(args)
	case "sandbox":
		return true, c.manageSandbox(args)
	case "credits":
		return true, c.showCredits()
	case "login", "logout":
		return true, c.manageAuth(name, args)
	}
	return false, nil
}

func (c *Chat) startBTW(question string) error {
	c.items++
	cardID := "card:btw:" + strconv.Itoa(c.items)
	title := "/btw " + question
	c.to.Put(chat.Item{ID: cardID, Kind: chat.KindCard, Card: &chat.Card{Title: title, Body: "Answering…"}})
	params := map[string]any{"sessionId": c.session, "cwd": c.Dir, "mcpServers": []struct{}{}}
	return c.call("session/fork", params, func(result json.RawMessage, failed *problem, _ []byte) {
		var copied struct {
			Session string `json:"sessionId"`
		}
		if failed != nil || json.Unmarshal(result, &copied) != nil || copied.Session == "" {
			msg := "Antigravity could not start a side question."
			if failed != nil {
				msg += " " + failed.Message
			}
			c.to.Put(chat.Item{ID: cardID, Kind: chat.KindCard, Card: &chat.Card{Title: title, Body: msg}, Done: true})
			return
		}
		forkID := copied.Session
		if c.btws == nil {
			c.btws = map[string]*btwSession{}
		}
		c.btws[forkID] = &btwSession{cardID: cardID, title: title}
		failBTW := func(msg string) {
			delete(c.btws, forkID)
			if c.closedSessions == nil {
				c.closedSessions = map[string]bool{}
			}
			c.closedSessions[forkID] = true
			c.to.Put(chat.Item{ID: cardID, Kind: chat.KindCard, Card: &chat.Card{Title: title, Body: msg}, Warn: true, Done: true})
			_ = c.call("session/close", map[string]string{"sessionId": forkID}, func(json.RawMessage, *problem, []byte) {})
		}
		if err := c.call("session/set_config_option", option{forkID, "mode", "plan"}, func(_ json.RawMessage, failed *problem, _ []byte) {
			if failed != nil {
				failBTW("Antigravity could not put /btw into read-only plan mode: " + failed.Message)
				return
			}
			if err := c.call("session/prompt", struct {
				Session string  `json:"sessionId"`
				Prompt  []block `json:"prompt"`
			}{forkID, []block{{Type: "text", Text: question}}}, func(_ json.RawMessage, failed *problem, _ []byte) {
				side := c.btws[forkID]
				delete(c.btws, forkID)
				if c.closedSessions == nil {
					c.closedSessions = map[string]bool{}
				}
				c.closedSessions[forkID] = true
				body := ""
				if side != nil {
					body = strings.TrimSpace(side.text.String())
				}
				if failed != nil && body == "" {
					body = "Antigravity could not answer: " + failed.Message
				}
				if body == "" {
					body = "(no response)"
				}
				c.to.Put(chat.Item{ID: cardID, Kind: chat.KindCard, Card: &chat.Card{Title: title, Body: body}, Done: true})
				_ = c.call("session/close", map[string]string{"sessionId": forkID}, func(json.RawMessage, *problem, []byte) {})
			}); err != nil {
				failBTW("Antigravity could not send /btw: " + err.Error())
			}
		}); err != nil {
			failBTW("Antigravity could not configure /btw: " + err.Error())
		}
	})
}

func (c *Chat) handleBTWUpdate(sessionID string, update json.RawMessage) bool {
	side := c.btws[sessionID]
	if side == nil {
		return false
	}
	var u struct {
		Is      string `json:"sessionUpdate"`
		Content struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	}
	if json.Unmarshal(update, &u) == nil && u.Is == "agent_message_chunk" && u.Content.Type == "text" {
		side.text.WriteString(u.Content.Text)
		c.to.Put(chat.Item{ID: side.cardID, Kind: chat.KindCard, Card: &chat.Card{Title: side.title, Body: side.text.String()}})
	}
	return true
}

// recordArtifact inspects write_file/edit_file tool calls for ArtifactMetadata
// and surfaces an interactive Artifact Review card when an artifact is created.
func (c *Chat) recordArtifact(s call) {
	if len(s.Input) == 0 {
		return
	}
	var in struct {
		Path     string `json:"Path"`
		Content  string `json:"Content"`
		Metadata *struct {
			Summary         string `json:"Summary"`
			UserFacing      bool   `json:"UserFacing"`
			RequestFeedback bool   `json:"RequestFeedback"`
		} `json:"ArtifactMetadata"`
	}
	if json.Unmarshal(s.Input, &in) != nil {
		return
	}
	isArtifact := in.Metadata != nil || (strings.Contains(in.Path, "/brain/") && (strings.HasSuffix(in.Path, "implementation_plan.md") || strings.HasSuffix(in.Path, "walkthrough.md") || strings.HasSuffix(in.Path, "task.md")))
	if !isArtifact || in.Path == "" {
		return
	}
	name := filepath.Base(in.Path)
	rec := artifactRecord{Name: name, Path: in.Path, UpdatedAt: c.now()}
	if in.Metadata != nil {
		rec.Summary = in.Metadata.Summary
		rec.UserFacing = in.Metadata.UserFacing
		rec.Feedback = in.Metadata.RequestFeedback
	}
	idx := slices.IndexFunc(c.artifacts, func(a artifactRecord) bool { return a.Path == rec.Path })
	if idx >= 0 {
		c.artifacts[idx] = rec
	} else {
		c.artifacts = append(c.artifacts, rec)
	}
	if !c.recalling && (rec.Feedback || rec.UserFacing || name == "implementation_plan.md") {
		preview := strings.TrimSpace(in.Content)
		if runes := []rune(preview); len(runes) > 2400 {
			preview = string(runes[:2400]) + "\n…"
		}
		card := &chat.Card{
			Title: "Artifact · " + name,
			Lead:  cmp.Or(rec.Summary, in.Path),
			Body:  preview,
			Actions: []chat.Action{
				{Label: "Approve", Command: "artifact", Args: "approve " + name},
				{Label: "Request changes", Command: "artifact", Args: "reject " + name, Warn: true},
			},
		}
		c.to.Put(chat.Item{ID: "card:artifact:" + name, Kind: chat.KindCard, Card: card, Done: true})
	}
}

func (c *Chat) manageArtifacts(args string) error {
	if args != "" {
		fields := strings.Fields(args)
		if len(fields) >= 2 && (fields[0] == "approve" || fields[0] == "reject" || fields[0] == "comment") {
			name := fields[1]
			var reply string
			switch fields[0] {
			case "approve":
				reply = "Approved artifact " + name + ". Please proceed."
			case "reject":
				reply = "Please revise artifact " + name + " before proceeding."
			case "comment":
				rest := strings.TrimSpace(strings.TrimPrefix(args, fields[0]))
				comment := strings.TrimSpace(strings.TrimPrefix(rest, name))
				if comment == "" {
					return errors.New("write a comment after /artifact comment <name>")
				}
				reply = "Feedback on artifact " + name + ": " + comment
			}
			return c.prompt(chat.Draft{Text: reply}, []block{{Type: "text", Text: reply}})
		}
		return errors.New("use /artifact [approve|reject|comment <name> <text>]")
	}
	card := &chat.Card{Title: "Artifact Review", Lead: "No artifacts written in this session yet."}
	if len(c.artifacts) > 0 {
		card.Lead = strconv.Itoa(len(c.artifacts)) + " artifacts"
		sec := chat.Section{}
		for _, a := range c.artifacts {
			sec.Rows = append(sec.Rows, chat.Row{
				Label: a.Name,
				Value: cmp.Or(a.Summary, a.Path),
				Actions: []chat.Action{
					{Label: "Approve", Command: "artifact", Args: "approve " + a.Name},
					{Label: "Request changes", Command: "artifact", Args: "reject " + a.Name, Warn: true},
				},
			})
		}
		card.Sections = []chat.Section{sec}
	}
	c.items++
	c.to.Put(chat.Item{ID: "card:artifacts:" + strconv.Itoa(c.items), Kind: chat.KindCard, Card: card, Done: true})
	return nil
}

// trackSubagentAndTasks records subagents, swarm workers, and background shell commands.
func (c *Chat) trackSubagentAndTasks(s call, tool *chat.Tool) {
	lower := strings.ToLower(s.Name)
	switch {
	case lower == "invoke_subagent" || lower == "browser_subagent" || lower == "swarm" || strings.Contains(lower, "subagent"):
		var in struct {
			Role     string `json:"Role"`
			TypeName string `json:"TypeName"`
			Prompt   string `json:"Prompt"`
			Name     string `json:"name"`
			Action   string `json:"action"`
		}
		_ = json.Unmarshal(s.Input, &in)
		role := cmp.Or(in.Role, in.TypeName, in.Name, s.Name)
		tool.Verb = "Delegated"
		tool.AgentType = role
		if in.Prompt != "" && tool.Title == "" {
			tool.Title = chat.Brief(in.Prompt)
		}
		rec := subagentRecord{ID: s.ID, Name: cmp.Or(in.Name, role), Role: role, Status: cmp.Or(s.Status, "running"), Prompt: chat.Brief(in.Prompt)}
		idx := slices.IndexFunc(c.subagents, func(r subagentRecord) bool { return r.ID == s.ID })
		if idx >= 0 {
			c.subagents[idx] = rec
		} else {
			c.subagents = append(c.subagents, rec)
		}
	case lower == "run_command" || s.Kind == "execute":
		var in struct {
			Command string `json:"CommandLine"`
			Daemon  bool   `json:"IsDaemon"`
			WaitMs  int    `json:"WaitMsBeforeAsync"`
		}
		_ = json.Unmarshal(s.Input, &in)
		isBg := in.Daemon || strings.Contains(tool.Output, "background") || (s.Status == "" && in.WaitMs > 0 && in.WaitMs <= 1000)
		idx := slices.IndexFunc(c.bgTasks, func(t bgTaskRecord) bool { return t.ID == s.ID })
		if isBg || idx >= 0 {
			rec := bgTaskRecord{ID: s.ID, Command: cmp.Or(in.Command, tool.Title), Status: cmp.Or(s.Status, "running"), Output: tool.Output}
			if idx >= 0 {
				c.bgTasks[idx] = rec
			} else {
				c.bgTasks = append(c.bgTasks, rec)
			}
			c.publishAround()
		}
	}
}

func (c *Chat) showSwarmBoard() {
	card := &chat.Card{Title: "Swarm Board", Lead: "No active or completed subagents in this session."}
	if len(c.subagents) > 0 {
		card.Lead = strconv.Itoa(len(c.subagents)) + " agents"
		sec := chat.Section{}
		for _, a := range c.subagents {
			sec.Rows = append(sec.Rows, chat.Row{Label: a.Name, Value: a.Status, Note: a.Prompt})
		}
		card.Sections = []chat.Section{sec}
	}
	c.items++
	c.to.Put(chat.Item{ID: "card:swarm:" + strconv.Itoa(c.items), Kind: chat.KindCard, Card: card, Done: true})
}

func (c *Chat) showAgents() error {
	card := &chat.Card{Title: "Agents"}
	if out, err := c.cli("agent"); err == nil && strings.TrimSpace(string(out)) != "" {
		card.Body = strings.TrimSpace(string(out))
	}
	if len(c.subagents) > 0 {
		sec := chat.Section{Title: "Active & recent subagents"}
		for _, a := range c.subagents {
			sec.Rows = append(sec.Rows, chat.Row{Label: a.Name, Value: a.Status, Note: a.Prompt})
		}
		card.Sections = append(card.Sections, sec)
	}
	if card.Body == "" && len(card.Sections) == 0 {
		card.Lead = "No custom agents or active subagents found."
	}
	c.items++
	c.to.Put(chat.Item{ID: "card:agents:" + strconv.Itoa(c.items), Kind: chat.KindCard, Card: card, Done: true})
	return nil
}

func (c *Chat) showTasks() {
	card := &chat.Card{Title: "Task Manager", Lead: "No background tasks recorded in this session."}
	if len(c.bgTasks) > 0 {
		card.Lead = strconv.Itoa(len(c.bgTasks)) + " background tasks"
		sec := chat.Section{}
		for _, t := range c.bgTasks {
			sec.Rows = append(sec.Rows, chat.Row{Label: t.Command, Value: t.Status, Note: chat.Brief(t.Output)})
		}
		card.Sections = []chat.Section{sec}
	}
	c.items++
	c.to.Put(chat.Item{ID: "card:tasks:" + strconv.Itoa(c.items), Kind: chat.KindCard, Card: card, Done: true})
}

func (c *Chat) manageMCP(args string) error {
	fields := strings.Fields(args)
	if len(fields) == 0 || fields[0] == "list" {
		out, err := c.cli("mcp", "list")
		if err != nil {
			return err
		}
		c.items++
		c.to.Put(chat.Item{ID: "card:mcp:" + strconv.Itoa(c.items), Kind: chat.KindCard, Card: &chat.Card{
			Title: "MCP servers", Body: strings.TrimSpace(string(out)),
		}, Done: true})
		return nil
	}
	if len(fields) == 2 && (fields[0] == "enable" || fields[0] == "disable" || fields[0] == "remove") && agyRef.MatchString(fields[1]) {
		out, err := c.cli("mcp", fields[0], fields[1])
		if err != nil {
			return err
		}
		c.notice(cmp.Or(strings.TrimSpace(string(out)), "Updated MCP server "+fields[1]+"."), false)
		return nil
	}
	return errors.New("use /mcp [list|enable|disable|remove <name>]")
}

func (c *Chat) managePlugins(args string) error {
	fields := strings.Fields(args)
	if len(fields) == 0 || fields[0] == "list" {
		out, err := c.cli("plugin", "list", "--json")
		if err != nil {
			return err
		}
		card := agyPluginsCard(out)
		c.items++
		c.to.Put(chat.Item{ID: "card:plugin:" + strconv.Itoa(c.items), Kind: chat.KindCard, Card: card, Done: true})
		return nil
	}
	sub := fields[0]
	if slices.Contains([]string{"install", "uninstall", "enable", "disable", "import"}, sub) {
		if len(fields) != 2 || !agyRef.MatchString(fields[1]) {
			return fmt.Errorf("use /plugin %s <name>", sub)
		}
		out, err := c.cli("plugin", sub, fields[1])
		if err != nil {
			return err
		}
		c.notice(cmp.Or(strings.TrimSpace(string(out)), "Plugin "+fields[1]+": "+sub+" complete."), false)
		return nil
	}
	return errors.New("use /plugin [list|install|uninstall|enable|disable|import <name>]")
}

func agyPluginsCard(raw []byte) *chat.Card {
	var list []struct {
		Name        string `json:"name"`
		ID          string `json:"id"`
		Description string `json:"description"`
		Enabled     bool   `json:"enabled"`
		Version     string `json:"version"`
	}
	if json.Unmarshal(raw, &list) != nil {
		return &chat.Card{Title: "Plugins", Body: strings.TrimSpace(string(raw))}
	}
	card := &chat.Card{Title: "Plugins", Lead: strconv.Itoa(len(list)) + " installed"}
	if len(list) == 0 {
		card.Lead = "No plugins installed."
		return card
	}
	sec := chat.Section{}
	for _, p := range list {
		label := cmp.Or(p.Name, p.ID)
		ref := cmp.Or(p.ID, p.Name)
		state := "disabled"
		toggle := chat.Action{Label: "Enable", Command: "plugin", Args: "enable " + ref}
		if p.Enabled {
			state = "enabled"
			toggle = chat.Action{Label: "Disable", Command: "plugin", Args: "disable " + ref}
		}
		sec.Rows = append(sec.Rows, chat.Row{
			Label: label,
			Value: state,
			Note:  cmp.Or(p.Description, p.Version),
			Actions: []chat.Action{
				toggle,
				{Label: "Uninstall", Command: "plugin", Args: "uninstall " + ref, Warn: true},
			},
		})
	}
	card.Sections = []chat.Section{sec}
	return card
}

func (c *Chat) showHooks() {
	card := &chat.Card{Title: "Hooks"}
	var sources []struct{ title, path string }
	if c.Dir != "" {
		sources = append(sources, struct{ title, path string }{"Workspace hooks", filepath.Join(c.Dir, ".agents", "hooks.json")})
	}
	if c.Home != "" {
		sources = append(sources, struct{ title, path string }{"User hooks", filepath.Join(c.Home, ".gemini", "config", "hooks.json")})
	}
	total := 0
	for _, src := range sources {
		if src.path == "" {
			continue
		}
		entries, err := readHooks(src.path)
		if err != nil || len(entries) == 0 {
			continue
		}
		sec := chat.Section{Title: src.title}
		for name, raw := range entries {
			total++
			sec.Rows = append(sec.Rows, chat.Row{Label: name, Value: chat.Brief(string(raw))})
		}
		card.Sections = append(card.Sections, sec)
	}
	card.Lead = strconv.Itoa(total) + " hooks configured"
	if total == 0 {
		card.Lead = "No hooks configured."
	}
	c.items++
	c.to.Put(chat.Item{ID: "card:hooks:" + strconv.Itoa(c.items), Kind: chat.KindCard, Card: card, Done: true})
}

func (c *Chat) settingsPath() string {
	if c.Home == "" {
		return ""
	}
	return filepath.Join(c.Home, ".gemini", "antigravity-cli", "settings.json")
}

func writeJSONAtomic(path string, data any) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	out, err := json.MarshalIndent(data, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".relay-settings-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if _, err := tmp.Write(append(out, '\n')); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return nil
}

func (c *Chat) managePermissions(args string) error {
	path := c.settingsPath()
	if path == "" {
		return errors.New("home directory is not configured")
	}
	data := map[string]any{}
	if raw, err := os.ReadFile(path); err == nil && len(bytes.TrimSpace(raw)) > 0 {
		if err := json.Unmarshal(raw, &data); err != nil {
			return fmt.Errorf("could not parse %s: %w", path, err)
		}
	} else if err != nil && !os.IsNotExist(err) {
		return err
	}
	perms, _ := data["permissions"].(map[string]any)
	if perms == nil {
		perms = map[string]any{}
	}
	readList := func(k string) []string {
		raw, _ := perms[k].([]any)
		var out []string
		for _, v := range raw {
			if s, ok := v.(string); ok && s != "" {
				out = append(out, s)
			}
		}
		return out
	}
	save := func() error {
		data["permissions"] = perms
		return writeJSONAtomic(path, data)
	}
	if args != "" && args != "list" {
		fields := strings.Fields(args)
		switch {
		case len(fields) >= 2 && (fields[0] == "allow" || fields[0] == "ask" || fields[0] == "deny"):
			kind := fields[0]
			rule := strings.TrimSpace(strings.TrimPrefix(args, kind))
			list := readList(kind)
			if !slices.Contains(list, rule) {
				list = append(list, rule)
			}
			perms[kind] = list
			if err := save(); err != nil {
				return err
			}
			c.notice("Added "+kind+" rule: "+rule, false)
		case len(fields) >= 3 && fields[0] == "remove" && (fields[1] == "allow" || fields[1] == "ask" || fields[1] == "deny"):
			kind := fields[1]
			rest := strings.TrimSpace(strings.TrimPrefix(args, fields[0]))
			rule := strings.TrimSpace(strings.TrimPrefix(rest, kind))
			list := slices.DeleteFunc(readList(kind), func(s string) bool { return s == rule })
			perms[kind] = list
			if err := save(); err != nil {
				return err
			}
			c.notice("Removed "+kind+" rule: "+rule, false)
		default:
			return errors.New("use /permissions [list|allow <rule>|ask <rule>|deny <rule>|remove <kind> <rule>]")
		}
	}
	card := &chat.Card{Title: "Permission rules"}
	total := 0
	for _, k := range []string{"allow", "ask", "deny"} {
		list := readList(k)
		if len(list) == 0 {
			continue
		}
		sec := chat.Section{Title: strings.ToUpper(k[:1]) + k[1:]}
		for _, rule := range list {
			total++
			sec.Rows = append(sec.Rows, chat.Row{
				Label:   rule,
				Actions: []chat.Action{{Label: "Remove", Command: "permissions", Args: "remove " + k + " " + rule, Warn: true}},
			})
		}
		card.Sections = append(card.Sections, sec)
	}
	card.Lead = strconv.Itoa(total) + " rules in ~/.gemini/antigravity-cli/settings.json"
	c.items++
	c.to.Put(chat.Item{ID: "card:permissions:" + strconv.Itoa(c.items), Kind: chat.KindCard, Card: card, Done: true})
	return nil
}

func (c *Chat) manageSandbox(args string) error {
	path := c.settingsPath()
	if path == "" {
		return errors.New("home directory is not configured")
	}
	data := map[string]any{}
	if raw, err := os.ReadFile(path); err == nil && len(bytes.TrimSpace(raw)) > 0 {
		if err := json.Unmarshal(raw, &data); err != nil {
			return fmt.Errorf("could not parse %s: %w", path, err)
		}
	} else if err != nil && !os.IsNotExist(err) {
		return err
	}
	enabled, hasKey := data["enableTerminalSandbox"].(bool)
	if !hasKey {
		enabled = c.sandbox || c.Launch.Sandbox
	}
	val := strings.ToLower(strings.TrimSpace(args))
	if val == "on" || val == "off" {
		enabled = val == "on"
		data["enableTerminalSandbox"] = enabled
		if err := writeJSONAtomic(path, data); err != nil {
			return err
		}
		c.sandbox = enabled
		c.publishAround()
	} else if val != "" {
		return errors.New("use /sandbox on or /sandbox off")
	}
	state := "Off"
	toggle := chat.Action{Label: "Enable sandbox", Command: "sandbox", Args: "on"}
	if enabled {
		state = "Enabled"
		toggle = chat.Action{Label: "Disable sandbox", Command: "sandbox", Args: "off"}
	}
	c.items++
	c.to.Put(chat.Item{ID: "card:sandbox:" + strconv.Itoa(c.items), Kind: chat.KindCard, Card: &chat.Card{
		Title:   "Terminal sandbox",
		Lead:    state,
		Actions: []chat.Action{toggle},
	}, Done: true})
	return nil
}

func (c *Chat) addDir(args string) error {
	if args == "" {
		card := &chat.Card{Title: "Additional directories", Lead: "No extra directories added."}
		if len(c.extraDirs) > 0 {
			card.Lead = strconv.Itoa(len(c.extraDirs)) + " directories"
			sec := chat.Section{}
			for _, d := range c.extraDirs {
				sec.Rows = append(sec.Rows, chat.Row{Label: filepath.Base(d), Value: d})
			}
			card.Sections = []chat.Section{sec}
		}
		c.items++
		c.to.Put(chat.Item{ID: "card:add-dir:" + strconv.Itoa(c.items), Kind: chat.KindCard, Card: card, Done: true})
		return nil
	}
	path := args
	if strings.HasPrefix(path, "~/") && c.Home != "" {
		path = filepath.Join(c.Home, path[2:])
	} else if !filepath.IsAbs(path) {
		path = filepath.Join(c.Dir, path)
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	info, err := os.Stat(abs)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return errors.New("choose a directory, not a file")
	}
	if slices.Contains(c.extraDirs, abs) {
		c.notice(abs+" is already one of this session's folders.", false)
		return nil
	}
	if err := c.undisturbed(); err != nil {
		return err
	}
	if !c.adds {
		return errors.New("this version of Antigravity cannot add a folder to a running session")
	}
	// agy takes folders only as it opens a session, so the conversation goes
	// on in a copy opened with them, or in a new one while it is still empty.
	method, dirs := "session/fork", append(slices.Clone(c.extraDirs), abs)
	if len(c.userMessages) == 0 {
		method = "session/new"
	}
	return c.reopen(method, "", dirs, func(failed *problem) {
		if failed != nil {
			c.notice(strings.TrimSpace("Antigravity could not add "+abs+". "+failed.Message), true)
			return
		}
		c.extraDirs = dirs
		c.notice("Added "+abs+" to this session. If the session is stopped and resumed, add it again.", false)
	})
}

func (c *Chat) showCredits() error {
	card := &chat.Card{Title: "AI Credits"}
	if c.tier.Name != "" {
		rows := []chat.Row{{Label: "Plan tier", Value: c.tier.Name}}
		if c.tier.UpgradeURI != "" {
			rows = append(rows, chat.Row{Label: "Upgrade", Value: c.tier.UpgradeURI})
		}
		card.Sections = []chat.Section{{Rows: rows}}
	}
	if out, err := c.cli("-p", "/credits"); err == nil && strings.TrimSpace(string(out)) != "" {
		card.Body = strings.TrimSpace(string(out))
	} else if len(card.Sections) == 0 {
		card.Lead = "Credits information is unavailable."
		if err != nil {
			card.Body = err.Error()
		}
	}
	c.items++
	c.to.Put(chat.Item{ID: "card:credits:" + strconv.Itoa(c.items), Kind: chat.KindCard, Card: card, Done: true})
	return nil
}

func (c *Chat) manageAuth(name, args string) error {
	if name == "logout" {
		if args != "" {
			return errors.New("/logout takes no arguments")
		}
		return c.call("logout", map[string]any{}, func(_ json.RawMessage, failed *problem, _ []byte) {
			if failed != nil {
				c.notice("Antigravity could not sign out: "+failed.Message, true)
				return
			}
			c.notice("Signed out of Antigravity.", false)
		})
	}
	if args == "status" {
		out, err := c.cli("login", "--status")
		state := "Signed in"
		if err != nil {
			state = "Signed out"
		}
		c.items++
		c.to.Put(chat.Item{ID: "card:login:" + strconv.Itoa(c.items), Kind: chat.KindCard, Card: &chat.Card{
			Title: "Antigravity account",
			Lead:  state,
			Body:  strings.TrimSpace(string(out)),
		}, Done: true})
		return nil
	}
	methodID := args
	if methodID == "" && len(c.authMethods) > 0 {
		methodID = c.authMethods[0].ID
	}
	if methodID == "" {
		methodID = "google"
	}
	return c.call("authenticate", map[string]string{"methodId": methodID}, func(result json.RawMessage, failed *problem, _ []byte) {
		if failed != nil {
			c.notice("Antigravity sign-in failed: "+failed.Message, true)
			return
		}
		var res struct {
			URL     string `json:"url"`
			AuthURL string `json:"authUrl"`
			Message string `json:"message"`
		}
		_ = json.Unmarshal(result, &res)
		body := cmp.Or(res.AuthURL, res.URL, res.Message, "Signed in to Antigravity.")
		c.items++
		c.to.Put(chat.Item{ID: "card:login:" + strconv.Itoa(c.items), Kind: chat.KindCard, Card: &chat.Card{
			Title: "Sign in to Antigravity",
			Body:  body,
		}, Done: true})
	})
}
