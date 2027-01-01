package claude

import (
	"cmp"
	"crypto/rand"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/AMohamed0/relay/internal/chat"
	"github.com/AMohamed0/relay/internal/events"
)

// drawn are the commands of Claude Code's terminal that print mode does not
// run as it runs a message, and that Relay carries out from what Claude
// Code hands out for them. Their descriptions are the terminal's own.
var drawn = []chat.SlashCommand{
	{Name: "add-dir", Description: "Add a working directory to this session", Argument: "<path>"},
	{Name: "agents", Description: "List available subagents"},
	{Name: "background", Description: "Move running tasks to the background"},
	{Name: "btw", Description: "Ask a quick side question without interrupting the main conversation", Argument: "<question>"},
	{Name: "cd", Description: "Change the session's working directory", Argument: "[path]"},
	{Name: "chrome", Description: "Claude in Chrome status and settings"},
	{Name: "claude-in-chrome", Description: "Claude in Chrome status and settings"},
	{Name: "export", Description: "Export the current conversation to a file", Argument: "[filename]"},
	{Name: "ide", Description: "IDE connection status"},
	{Name: "login", Description: "Sign in to Claude Code", Argument: "[status|<code>]"},
	{Name: "logout", Description: "Sign out of Claude Code"},
	{Name: "memory", Description: "List the memory files Claude Code reads"},
	{Name: "plan", Description: "Enter plan mode", Argument: "[description]"},
	{Name: "plugin", Description: "Manage Claude Code plugins and marketplaces", Argument: "[list|install|uninstall|enable|disable|reload|marketplace]"},
	{Name: "plugins", Description: "Manage Claude Code plugins and marketplaces", Argument: "[list|install|uninstall|enable|disable|reload|marketplace]"},
	{Name: "remote-control", Description: "Make this session reachable from claude.ai", Argument: "[on|off]", Choices: choices("on", "off")},
	{Name: "rc", Description: "Make this session reachable from claude.ai", Argument: "[on|off]", Choices: choices("on", "off")},
	{Name: "statusline", Description: "Configure which items appear in the footer", Argument: "[item on|off|reset]"},
	{Name: "tasks", Description: "List background tasks", Argument: "[output|stop <id>|stop-all]"},
	{Name: "bashes", Description: "List background tasks", Argument: "[output|stop <id>|stop-all]"},
	{Name: "teleport", Description: "Resume a cloud teleport session", Argument: "[session]"},
	{Name: "tp", Description: "Resume a cloud teleport session", Argument: "[session]"},
}

// extraRequest starts the ID of each request made for one of the drawn
// commands. The command's name follows it.
const extraRequest = "relay-extra-"

// extra carries out one of the drawn commands. It reports whether name was one.
func (c *Chat) extra(name, args string) (bool, error) {
	ask := func(what string, request map[string]any) error {
		return c.write(map[string]any{"type": "control_request", "request_id": extraRequest + what + ":" + rand.Text(), "request": request})
	}
	switch name {
	case "background":
		if strings.TrimSpace(args) != "" {
			return true, errors.New("/background takes no arguments")
		}
		return true, ask("background", map[string]any{"subtype": "background_tasks"})
	case "plan":
		// Plan mode first, then the task, as the terminal's /plan does.
		if err := c.SetMode("plan"); err != nil {
			return true, err
		}
		if strings.TrimSpace(args) == "" {
			return true, nil
		}
		return true, c.Send(args)
	case "btw":
		question := strings.TrimSpace(args)
		if question == "" {
			return true, errors.New("write the question after /btw")
		}
		id := "btw:" + rand.Text()
		c.mu.Lock()
		history := append([]map[string]string(nil), c.asides...)
		if c.questions == nil {
			c.questions = map[string]string{}
		}
		c.questions[id] = question
		c.mu.Unlock()
		c.to.Put(chat.Item{ID: "card:" + id, Kind: chat.KindCard, Card: &chat.Card{Title: "/btw " + question, Body: "Answering…"}})
		if err := c.write(map[string]any{"type": "control_request", "request_id": extraRequest + id,
			"request": map[string]any{"subtype": "side_question", "question": question, "history": history}}); err != nil {
			c.mu.Lock()
			delete(c.questions, id)
			c.mu.Unlock()
			c.to.Put(chat.Item{ID: "card:" + id, Kind: chat.KindCard, Card: &chat.Card{Title: "/btw " + question, Body: err.Error()}, Warn: true, Done: true})
			return true, err
		}
		return true, nil
	case "export":
		file := strings.TrimSpace(args)
		if file != "" && (!filepath.IsLocal(file) || strings.ContainsAny(file, "\n\r:")) {
			return true, errors.New("name a file inside the session's folder")
		}
		c.mu.Lock()
		c.exports = append(c.exports, file)
		c.mu.Unlock()
		if err := ask("export", map[string]any{"subtype": "export_conversation"}); err != nil {
			c.mu.Lock()
			if len(c.exports) > 0 {
				c.exports = c.exports[:len(c.exports)-1]
			}
			c.mu.Unlock()
			return true, err
		}
		return true, nil
	case "memory":
		return true, ask("memory", map[string]any{"subtype": "get_context_usage", "detail": "summary"})
	case "add-dir":
		return true, c.addDir(args)
	case "cd":
		return true, c.changeDir(args)
	case "agents":
		c.showAgents()
		return true, nil
	case "statusline":
		return true, c.configureStatusLine(args)
	case "remote-control", "rc":
		return true, c.toggleRemoteControl(args, ask)
	case "chrome", "claude-in-chrome":
		c.showChrome()
		return true, nil
	case "ide":
		c.showIDE()
		return true, nil
	case "teleport", "tp":
		c.showTeleport(args)
		return true, nil
	case "plugin", "plugins":
		return true, c.runPlugin(args)
	case "login", "logout":
		return true, c.runAuth(name, args)
	case "mcp":
		if strings.TrimSpace(args) == "" {
			return false, nil
		}
		return true, c.manageMCP(args, ask)
	case "tasks", "bashes":
		c.mu.Lock()
		running := slices.Clone(c.background)
		c.mu.Unlock()
		if args = strings.TrimSpace(args); args != "" {
			if args == "stop-all" {
				if len(running) == 0 {
					c.to.Put(chat.Item{ID: "notice:tasks:" + rand.Text(), Kind: chat.KindNotice, Text: "No background tasks are currently running.", Done: true})
					return true, nil
				}
				var firstErr error
				for _, task := range running {
					if err := ask("stop_task", map[string]any{"subtype": "stop_task", "task_id": task.ID}); err != nil && firstErr == nil {
						firstErr = err
					}
				}
				return true, firstErr
			}
			fields := strings.Fields(args)
			if len(fields) != 2 || (fields[0] != "output" && fields[0] != "stop") || !events.SafeID(fields[1]) {
				return true, errors.New("use /tasks output <id>, /tasks stop <id>, or /tasks stop-all")
			}
			if !slices.ContainsFunc(running, func(task backgroundTask) bool { return task.ID == fields[1] }) {
				return true, errors.New("that Claude Code task is no longer running")
			}
			method := "get_task_output"
			if fields[0] == "stop" {
				method = "stop_task"
			}
			return true, ask(method, map[string]any{"subtype": method, "task_id": fields[1]})
		}
		card := &chat.Card{Title: "Background tasks", Lead: "No tasks currently running"}
		if len(running) > 0 {
			card.Lead = strconv.Itoa(len(running)) + " running"
			card.Actions = []chat.Action{{Label: "Stop all tasks", Command: "tasks", Args: "stop-all", Warn: true}}
			section := chat.Section{}
			for _, task := range running {
				section.Rows = append(section.Rows, chat.Row{Label: cmp.Or(task.Description, task.ID), Value: cmp.Or(task.Subagent, task.Type),
					TaskID: task.ID, TaskOutput: task.Type == "local_bash" || task.Type == "local_monitor"})
			}
			card.Sections = []chat.Section{section}
		}
		c.to.Put(chat.Item{ID: "card:tasks:" + rand.Text(), Kind: chat.KindCard, Card: card, Done: true})
		return true, nil
	}
	return false, nil
}

// backgroundTask is one task Claude Code runs in the background: a shell, a
// monitor or a subagent.
type backgroundTask struct {
	ID          string `json:"task_id"`
	Type        string `json:"task_type"`
	Subagent    string `json:"subagent_type"`
	Description string `json:"description"`
}

// backgrounded takes in the whole set of background tasks, which Claude Code
// tells again whenever it changes.
func (c *Chat) backgrounded(line []byte) {
	var m struct {
		Tasks []backgroundTask `json:"tasks"`
	}
	if json.Unmarshal(line, &m) != nil {
		return
	}
	c.mu.Lock()
	over := slices.ContainsFunc(c.background, func(was backgroundTask) bool {
		return !slices.ContainsFunc(m.Tasks, func(t backgroundTask) bool { return t.ID == was.ID })
	})
	c.background, c.reporting = m.Tasks, c.reporting || over
	// The first list, told as Claude Code starts, is empty and says nothing new.
	news := c.resting && (over || len(m.Tasks) > 0)
	c.mu.Unlock()
	c.publishAround()
	if news {
		c.resume()
	}
}

// extraAnswer reads what Claude Code answered for one of the drawn commands.
func (c *Chat) extraAnswer(id string, ok bool, raw json.RawMessage, problem string) {
	what, rest, _ := strings.Cut(strings.TrimPrefix(id, extraRequest), ":")
	failed := func(text string) {
		if problem != "" {
			text += ": " + problem
		}
		c.to.Put(chat.Item{ID: "notice:" + id, Kind: chat.KindNotice, Text: text, Warn: true, Done: true})
	}
	switch what {
	case "get_task_output":
		var output struct {
			Output    string
			Truncated bool
		}
		if !ok || json.Unmarshal(raw, &output) != nil {
			failed("Claude Code could not read the task output")
			return
		}
		card := &chat.Card{Title: "Background task output", Lead: "No output yet"}
		if output.Output != "" {
			card.Lead = ""
			if output.Truncated {
				card.Lead = "Last 8 KiB"
			}
			text := strings.Map(func(r rune) rune {
				if unicode.IsControl(r) && r != '\n' && r != '\t' {
					return -1
				}
				return r
			}, output.Output)
			card.Body = "    " + strings.ReplaceAll(text, "\n", "\n    ")
		}
		c.to.Put(chat.Item{ID: "card:" + id, Kind: chat.KindCard, Card: card, Done: true})
	case "stop_task":
		if !ok {
			failed("Claude Code could not stop the task")
			return
		}
		c.to.Put(chat.Item{ID: "notice:" + id, Kind: chat.KindNotice, Text: "Claude Code stopped the task.", Done: true})
	case "background":
		if !ok {
			failed("Claude Code could not background the running tasks")
		}
	case "btw":
		key := "btw:" + rest
		c.mu.Lock()
		question := c.questions[key]
		delete(c.questions, key)
		c.mu.Unlock()
		var answer struct {
			Response string `json:"response"`
		}
		card := &chat.Card{Title: "/btw " + question}
		if !ok || json.Unmarshal(raw, &answer) != nil || strings.TrimSpace(answer.Response) == "" {
			card.Body = "Claude Code could not answer the side question."
			if problem != "" {
				card.Body += " " + problem
			}
		} else {
			card.Body = answer.Response
			c.mu.Lock()
			c.asides = append(c.asides, map[string]string{"question": question, "response": answer.Response})
			c.mu.Unlock()
		}
		c.to.Put(chat.Item{ID: "card:" + key, Kind: chat.KindCard, Card: card, Done: true})
	case "export":
		c.mu.Lock()
		file := ""
		if len(c.exports) > 0 {
			file, c.exports = c.exports[0], c.exports[1:]
		}
		c.mu.Unlock()
		var answer struct {
			Text string `json:"text"`
			Name string `json:"default_filename"`
		}
		if !ok || json.Unmarshal(raw, &answer) != nil {
			failed("Claude Code could not export the conversation")
			return
		}
		if file == "" {
			file = cmp.Or(answer.Name, "conversation") + ".txt"
		}
		if !filepath.IsLocal(file) {
			failed("Claude Code named a file outside the session's folder")
			return
		}
		// A file that is already there is never written over.
		out, err := os.OpenFile(filepath.Join(c.Dir, file), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			problem = err.Error()
			failed("The conversation was not exported")
			return
		}
		_, err = out.WriteString(answer.Text)
		if err = errors.Join(err, out.Close()); err != nil {
			problem = err.Error()
			failed("The conversation was not exported")
			return
		}
		c.to.Put(chat.Item{ID: "notice:" + id, Kind: chat.KindNotice, Text: "Conversation exported to: " + file, Done: true})
	case "memory":
		var usage struct {
			Files []struct {
				Path   string `json:"path"`
				Type   string `json:"type"`
				Tokens int64  `json:"tokens"`
			} `json:"memoryFiles"`
		}
		if !ok || json.Unmarshal(raw, &usage) != nil {
			failed("Claude Code could not list its memory files")
			return
		}
		card := &chat.Card{Title: "Memory", Lead: strconv.Itoa(len(usage.Files)) + " memory files"}
		if len(usage.Files) == 0 {
			card.Lead = "No memory files are loaded."
		}
		section := chat.Section{}
		for _, file := range usage.Files {
			path := file.Path
			if inside, err := filepath.Rel(c.Home, path); c.Home != "" && err == nil && filepath.IsLocal(inside) {
				path = filepath.Join("~", inside)
			}
			section.Rows = append(section.Rows, chat.Row{Label: file.Type, Value: path, Note: tokens(file.Tokens) + " tokens"})
		}
		if len(section.Rows) > 0 {
			card.Sections = []chat.Section{section}
		}
		c.to.Put(chat.Item{ID: "card:" + id, Kind: chat.KindCard, Card: card, Done: true})
	case "add_dir":
		if !ok {
			failed("Claude Code could not add that directory")
			return
		}
		c.to.Put(chat.Item{ID: "notice:" + id, Kind: chat.KindNotice, Text: "Added directory to this Claude Code session.", Done: true})
	case "register_repo_root":
		// Best-effort secondary registration; ignore errors if already registered.
	case "set_cwd":
		var answer struct {
			Status    string `json:"status"`
			Directory string `json:"directory"`
		}
		if !ok {
			failed("Claude Code could not change directory")
			return
		}
		_ = json.Unmarshal(raw, &answer)
		if answer.Status == "needs_trust" {
			c.to.Put(chat.Item{ID: "notice:" + id, Kind: chat.KindNotice, Warn: true, Done: true,
				Text: "Claude Code needs folder trust before switching to " + cmp.Or(answer.Directory, "that folder") + ". Open it as a trusted workspace in Relay or trust it in Claude Code first."})
			return
		}
		if answer.Directory != "" {
			c.mu.Lock()
			c.Dir = answer.Directory
			c.mu.Unlock()
		}
		c.to.Put(chat.Item{ID: "notice:" + id, Kind: chat.KindNotice, Text: "Changed working directory to: " + cmp.Or(answer.Directory, c.Dir), Done: true})
	case "remote_control":
		if !ok {
			failed("Claude Code could not change Remote Control")
			return
		}
		var answer struct {
			SessionURL string `json:"session_url"`
			ConnectURL string `json:"connect_url"`
			BridgeID   string `json:"bridge_session_id"`
		}
		_ = json.Unmarshal(raw, &answer)
		c.mu.Lock()
		c.remoteURL = answer.SessionURL
		c.mu.Unlock()
		c.publishAround()
		card := &chat.Card{Title: "Remote Control"}
		if answer.SessionURL != "" {
			card.Lead = "Enabled"
			card.Sections = []chat.Section{{Rows: []chat.Row{
				{Label: "Session URL", Value: answer.SessionURL},
				{Label: "Bridge ID", Value: answer.BridgeID},
			}}}
			card.Actions = []chat.Action{{Label: "Disable Remote Control", Command: "remote-control", Args: "off", Warn: true}}
		} else {
			card.Lead = "Updated"
			card.Body = "Remote Control state updated for this session."
		}
		c.to.Put(chat.Item{ID: "card:" + id, Kind: chat.KindCard, Card: card, Done: true})
	case "mcp_reconnect", "mcp_toggle", "mcp_clear_auth":
		if !ok {
			failed("Claude Code could not update the MCP server")
			return
		}
		c.to.Put(chat.Item{ID: "notice:" + id, Kind: chat.KindNotice, Text: "Updated MCP server.", Done: true})
		_ = c.panel("mcp")
	case "mcp_authenticate":
		if !ok {
			failed("Claude Code could not start MCP authentication")
			return
		}
		var answer struct {
			URL       string `json:"url"`
			ManualURL string `json:"manualUrl"`
			Message   string `json:"message"`
		}
		_ = json.Unmarshal(raw, &answer)
		link := cmp.Or(answer.ManualURL, answer.URL)
		card := &chat.Card{Title: "MCP authentication"}
		if link != "" && secure(link) {
			card.Lead = "Open this link to sign in"
			card.Body = link
		} else {
			card.Body = cmp.Or(answer.Message, "Authentication started for the MCP server.")
		}
		c.to.Put(chat.Item{ID: "card:" + id, Kind: chat.KindCard, Card: card, Done: true})
	case "reload_plugins":
		if !ok {
			failed("Claude Code could not reload plugins")
			return
		}
		c.to.Put(chat.Item{ID: "notice:" + id, Kind: chat.KindNotice, Text: "Reloaded Claude Code plugins.", Done: true})
	case "login":
		if !ok {
			failed("Claude Code could not start sign-in")
			return
		}
		var answer struct {
			ManualURL string `json:"manualUrl"`
			URL       string `json:"url"`
			Message   string `json:"message"`
		}
		_ = json.Unmarshal(raw, &answer)
		link := cmp.Or(answer.ManualURL, answer.URL)
		card := &chat.Card{Title: "Sign in to Claude Code"}
		if link != "" && secure(link) {
			card.Lead = "Open this link in your browser, then run /login <code> if prompted."
			card.Body = link
			card.Actions = []chat.Action{{Label: "Check status", Command: "login", Args: "status"}}
		} else {
			card.Body = cmp.Or(answer.Message, "Sign-in started.")
		}
		c.to.Put(chat.Item{ID: "card:" + id, Kind: chat.KindCard, Card: card, Done: true})
	case "login_code":
		if !ok {
			failed("Claude Code rejected that sign-in code")
			return
		}
		_ = c.write(map[string]any{
			"type": "control_request", "request_id": extraRequest + "login_wait:" + rand.Text(),
			"request": map[string]any{"subtype": "claude_oauth_wait_for_completion"},
		})
		c.to.Put(chat.Item{ID: "notice:" + id, Kind: chat.KindNotice, Text: "Submitted sign-in code. Finishing authentication…", Done: true})
	case "login_wait":
		if !ok {
			failed("Sign-in did not complete")
			return
		}
		c.to.Put(chat.Item{ID: "notice:" + id, Kind: chat.KindNotice, Text: "Signed in to Claude Code.", Done: true})
	}
}

func (c *Chat) resolveDir(raw string) (string, error) {
	path := strings.TrimSpace(raw)
	c.mu.Lock()
	dir, home := c.Dir, c.Home
	c.mu.Unlock()
	if path == "" || path == "~" {
		if home == "" {
			return "", errors.New("home directory is not set")
		}
		path = home
	} else if strings.HasPrefix(path, "~/") {
		if home == "" {
			return "", errors.New("home directory is not set")
		}
		path = filepath.Join(home, path[2:])
	} else if !filepath.IsAbs(path) {
		path = filepath.Join(dir, path)
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(abs)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", errors.New("choose a directory, not a file")
	}
	return abs, nil
}

func (c *Chat) addDir(args string) error {
	if strings.TrimSpace(args) == "" {
		c.mu.Lock()
		dirs := slices.Clone(c.extraDirs)
		c.mu.Unlock()
		card := &chat.Card{Title: "Additional directories", Lead: "No extra directories added in this session."}
		if len(dirs) > 0 {
			card.Lead = strconv.Itoa(len(dirs)) + " directories"
			section := chat.Section{}
			for _, d := range dirs {
				section.Rows = append(section.Rows, chat.Row{Label: filepath.Base(d), Value: d})
			}
			card.Sections = []chat.Section{section}
		}
		c.to.Put(chat.Item{ID: "card:add-dir:" + rand.Text(), Kind: chat.KindCard, Card: card, Done: true})
		return nil
	}
	abs, err := c.resolveDir(args)
	if err != nil {
		return err
	}
	c.mu.Lock()
	dir := c.Dir
	c.mu.Unlock()
	if rel, err := filepath.Rel(dir, abs); err == nil && filepath.IsLocal(rel) && rel != "." {
		_ = c.write(map[string]any{
			"type": "control_request", "request_id": extraRequest + "register_repo_root:" + rand.Text(),
			"request": map[string]any{"subtype": "register_repo_root", "directory": abs, "reload_claude_md": true, "reload_skills": true},
		})
	}
	return c.reach(abs)
}

// reach lets Claude Code work in one more folder from now on.
func (c *Chat) reach(dir string) error {
	c.mu.Lock()
	if !slices.Contains(c.extraDirs, dir) {
		c.extraDirs = append(c.extraDirs, dir)
	}
	all := slices.Clone(c.extraDirs)
	c.mu.Unlock()
	return c.write(map[string]any{
		"type": "control_request", "request_id": extraRequest + "add_dir:" + rand.Text(),
		"request": map[string]any{"subtype": "apply_flag_settings", "settings": map[string]any{
			"permissions": map[string]any{"additionalDirectories": all},
		}},
	})
}

func (c *Chat) changeDir(args string) error {
	abs, err := c.resolveDir(args)
	if err != nil {
		return err
	}
	return c.write(map[string]any{
		"type": "control_request", "request_id": extraRequest + "set_cwd:" + rand.Text(),
		"request": map[string]any{"subtype": "set_cwd", "path": abs},
	})
}

func (c *Chat) showAgents() {
	c.mu.Lock()
	infos := slices.Clone(c.agentInfos)
	c.mu.Unlock()
	if len(infos) == 0 {
		infos = c.discoverDiskAgents()
	}
	card := &chat.Card{Title: "Subagents", Lead: strconv.Itoa(len(infos)) + " available"}
	if len(infos) == 0 {
		card.Lead = "No subagents advertised or found in .claude/agents/."
	} else {
		section := chat.Section{}
		for _, a := range infos {
			note := strings.TrimSpace(a.Description)
			if a.Source != "" {
				if note != "" {
					note += " · "
				}
				note += a.Source
			}
			section.Rows = append(section.Rows, chat.Row{
				Label: "@" + "agent-" + a.Name,
				Value: cmp.Or(a.Model, "default"),
				Note:  note,
			})
		}
		card.Sections = []chat.Section{section}
	}
	c.to.Put(chat.Item{ID: "card:agents:" + rand.Text(), Kind: chat.KindCard, Card: card, Done: true})
}

func (c *Chat) configureStatusLine(args string) error {
	fields := strings.Fields(strings.ToLower(strings.TrimSpace(args)))
	if len(fields) == 1 && fields[0] == "reset" {
		c.mu.Lock()
		c.statusItems = nil
		c.mu.Unlock()
		c.publishAround()
	} else if len(fields) == 2 && (fields[1] == "on" || fields[1] == "off") {
		if !slices.Contains(defaultStatusItems, fields[0]) {
			return errors.New("unknown status line item; choose from: " + strings.Join(defaultStatusItems, ", "))
		}
		c.mu.Lock()
		if c.statusItems == nil {
			c.statusItems = slices.Clone(defaultStatusItems)
		}
		has := slices.Contains(c.statusItems, fields[0])
		if fields[1] == "on" && !has {
			c.statusItems = append(c.statusItems, fields[0])
		} else if fields[1] == "off" && has {
			c.statusItems = slices.DeleteFunc(c.statusItems, func(s string) bool { return s == fields[0] })
			if c.statusItems == nil {
				c.statusItems = []string{}
			}
		}
		c.mu.Unlock()
		c.publishAround()
	} else if len(fields) != 0 {
		return errors.New("use /statusline [<item> on|off|reset]")
	}
	c.mu.Lock()
	section := chat.Section{}
	for _, item := range defaultStatusItems {
		on := c.statusItemOn(item)
		state, act := "off", chat.Action{Label: "Show", Command: "statusline", Args: item + " on"}
		if on {
			state, act = "shown", chat.Action{Label: "Hide", Command: "statusline", Args: item + " off"}
		}
		section.Rows = append(section.Rows, chat.Row{Label: item, Value: state, Actions: []chat.Action{act}})
	}
	c.mu.Unlock()
	card := &chat.Card{
		Title:    "Status line",
		Lead:     "Choose which items appear around the message box.",
		Actions:  []chat.Action{{Label: "Reset defaults", Command: "statusline", Args: "reset"}},
		Sections: []chat.Section{section},
	}
	c.to.Put(chat.Item{ID: "card:statusline:" + rand.Text(), Kind: chat.KindCard, Card: card, Done: true})
	return nil
}

func (c *Chat) toggleRemoteControl(args string, ask func(string, map[string]any) error) error {
	val := strings.ToLower(strings.TrimSpace(args))
	c.mu.Lock()
	avail := c.remoteAvailable
	url := c.remoteURL
	c.mu.Unlock()
	if val == "" {
		card := &chat.Card{Title: "Remote Control"}
		if url != "" {
			card.Lead = "Active"
			card.Body = url
			card.Actions = []chat.Action{{Label: "Disable", Command: "remote-control", Args: "off", Warn: true}}
		} else if !avail {
			card.Lead = "Not reported as available by this session"
			card.Actions = []chat.Action{{Label: "Enable", Command: "remote-control", Args: "on"}}
		} else {
			card.Lead = "Off"
			card.Actions = []chat.Action{{Label: "Enable", Command: "remote-control", Args: "on"}}
		}
		c.to.Put(chat.Item{ID: "card:rc:" + rand.Text(), Kind: chat.KindCard, Card: card, Done: true})
		return nil
	}
	if val != "on" && val != "off" {
		return errors.New("use /remote-control on or /remote-control off")
	}
	return ask("remote_control", map[string]any{"subtype": "remote_control", "enabled": val == "on"})
}

func (c *Chat) showChrome() {
	state := "Off (start a session with Chrome enabled to connect)"
	if c.Launch.Chrome {
		state = "Enabled (--chrome)"
	}
	card := &chat.Card{
		Title: "Claude in Chrome",
		Lead:  state,
		Body:  "Claude in Chrome is toggled at launch with `--chrome`.",
	}
	c.to.Put(chat.Item{ID: "card:chrome:" + rand.Text(), Kind: chat.KindCard, Card: card, Done: true})
}

func (c *Chat) showIDE() {
	state := "Desktop window (Relay)"
	if c.Launch.IDE {
		state = "Enabled (--ide)"
	}
	card := &chat.Card{
		Title: "IDE integration",
		Lead:  state,
		Body:  "Relay is hosting this session directly. Launch with `--ide` to also connect an external IDE.",
	}
	c.to.Put(chat.Item{ID: "card:ide:" + rand.Text(), Kind: chat.KindCard, Card: card, Done: true})
}

func (c *Chat) showTeleport(args string) {
	session := strings.TrimSpace(args)
	card := &chat.Card{
		Title: "Teleport",
		Lead:  "Cloud session handoff",
	}
	if session != "" {
		card.Body = "Run `claude --teleport " + session + "` in Terminal to pull that cloud session, then open it in Relay with `/resume`."
	} else {
		card.Body = "Run `claude --teleport` in Terminal to pick and pull a cloud session, then continue it in Relay with `/resume`."
	}
	c.to.Put(chat.Item{ID: "card:teleport:" + rand.Text(), Kind: chat.KindCard, Card: card, Done: true})
}

func (c *Chat) manageMCP(args string, ask func(string, map[string]any) error) error {
	fields := strings.Fields(args)
	if len(fields) < 2 {
		return errors.New("use /mcp reconnect|enable|disable|auth|clear-auth <server>")
	}
	action, server := fields[0], fields[1]
	switch action {
	case "reconnect":
		return ask("mcp_reconnect", map[string]any{"subtype": "mcp_reconnect", "serverName": server})
	case "enable":
		return ask("mcp_toggle", map[string]any{"subtype": "mcp_toggle", "serverName": server, "enabled": true})
	case "disable":
		return ask("mcp_toggle", map[string]any{"subtype": "mcp_toggle", "serverName": server, "enabled": false})
	case "auth", "authenticate", "login":
		return ask("mcp_authenticate", map[string]any{"subtype": "mcp_authenticate", "serverName": server})
	case "clear-auth", "logout":
		return ask("mcp_clear_auth", map[string]any{"subtype": "mcp_clear_auth", "serverName": server})
	default:
		return errors.New("use /mcp reconnect|enable|disable|auth|clear-auth <server>")
	}
}
