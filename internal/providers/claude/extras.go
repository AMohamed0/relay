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
	{Name: "background", Description: "Move running tasks to the background"},
	{Name: "plan", Description: "Enter plan mode", Argument: "[description]"},
	{Name: "btw", Description: "Ask a quick side question without interrupting the main conversation", Argument: "<question>"},
	{Name: "export", Description: "Export the current conversation to a file", Argument: "[filename]"},
	{Name: "memory", Description: "List the memory files Claude Code reads"},
	{Name: "tasks", Description: "List background tasks", Argument: "[output or stop followed by a task ID]"},
	{Name: "bashes", Description: "List background tasks", Argument: "[output or stop followed by a task ID]"},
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
		return true, c.write(map[string]any{"type": "control_request", "request_id": extraRequest + id,
			"request": map[string]any{"subtype": "side_question", "question": question, "history": history}})
	case "export":
		file := strings.TrimSpace(args)
		if file != "" && (!filepath.IsLocal(file) || strings.ContainsAny(file, "\n\r:")) {
			return true, errors.New("name a file inside the session's folder")
		}
		c.mu.Lock()
		c.exports = append(c.exports, file)
		c.mu.Unlock()
		return true, ask("export", map[string]any{"subtype": "export_conversation"})
	case "memory":
		return true, ask("memory", map[string]any{"subtype": "get_context_usage", "detail": "summary"})
	case "tasks", "bashes":
		c.mu.Lock()
		running := slices.Clone(c.background)
		c.mu.Unlock()
		if args = strings.TrimSpace(args); args != "" {
			fields := strings.Fields(args)
			if len(fields) != 2 || (fields[0] != "output" && fields[0] != "stop") || !events.SafeID(fields[1]) {
				return true, errors.New("use /tasks output <id> or /tasks stop <id>")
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
	c.background = m.Tasks
	c.mu.Unlock()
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
	}
}
