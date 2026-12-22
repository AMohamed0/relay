package codex

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/AMohamed0/relay/internal/chat"
	"github.com/AMohamed0/relay/internal/usage"
)

// sideSession tracks an ephemeral forked thread used for /side (/btw) or /recap.
type sideSession struct {
	cardID string
	title  string
	text   strings.Builder
}

// deniedAction records a recent guardian auto-review denial for /approve.
type deniedAction struct {
	ID      string
	Action  string
	Summary string
}

// subagentInfo tracks a known subagent thread's display label and role.
type subagentInfo struct {
	ThreadID string
	Name     string
	Role     string
	Status   string
}

// statusLineItems are the configurable status-line items Codex offers in /statusline.
var statusLineItems = []string{
	"model-with-reasoning", "model", "reasoning", "provider", "current-dir",
	"project-name", "hostname", "git-branch", "run-state", "permissions",
	"approval-mode", "context-remaining", "context-used", "five-hour-limit",
	"weekly-limit", "codex-version", "context-window-size", "used-tokens",
	"total-input-tokens", "total-output-tokens", "thread-id", "fast-mode",
	"thread-name", "thread-title", "task-progress",
}

// defaultCodexStatusLine matches Codex's default status line selection.
var defaultCodexStatusLine = []string{"model-with-reasoning", "current-dir", "thread-name"}

// titleItems are the configurable title items Codex offers in /title.
var titleItems = []string{
	"activity", "thread-name", "project-name", "app-name", "current-dir",
	"run-state", "thread-title", "git-branch", "context-remaining", "context-used",
	"five-hour-limit", "weekly-limit", "codex-version", "used-tokens",
	"total-input-tokens", "total-output-tokens", "thread-id", "fast-mode",
	"model", "model-with-reasoning", "reasoning", "task-progress",
}

// defaultCodexTitle matches Codex's default terminal title items.
var defaultCodexTitle = []string{"activity", "thread-name", "project-name"}

func (c *Chat) activeStatusItems() []string {
	if c.statusLine != nil {
		return c.statusLine
	}
	return defaultCodexStatusLine
}

func (c *Chat) activeTitleItems() []string {
	if c.titleLine != nil {
		return c.titleLine
	}
	return defaultCodexTitle
}

func (c *Chat) renderStatusValue(item string) string {
	s := c.commands
	switch item {
	case "app-name":
		return "codex"
	case "model", "model-name":
		return s.model
	case "model-with-reasoning":
		parts := []string{}
		if s.model != "" {
			parts = append(parts, s.model)
		}
		if s.effort != "" {
			parts = append(parts, s.effort)
		}
		if s.tier != "" {
			parts = append(parts, strings.ToLower(s.tier))
		}
		return strings.Join(parts, " ")
	case "reasoning":
		if s.effort != "" {
			return s.effort
		}
		return "default"
	case "provider", "model-provider":
		if s.provider != "" {
			return "provider: " + s.provider
		}
	case "current-dir":
		if c.root != "" {
			return tilde(c.Home, c.root)
		}
	case "project-name", "project", "project-root":
		if c.root != "" {
			return filepath.Base(c.root)
		}
	case "hostname":
		if host, err := os.Hostname(); err == nil {
			return host
		}
	case "git-branch":
		return c.gitBranch
	case "activity", "spinner":
		if len(c.asks) > 0 {
			return "[ ! ] Action Required"
		}
		if c.turn != "" {
			return "Working"
		}
		return ""
	case "run-state", "status":
		if !c.ready {
			return "Starting"
		}
		if c.turn != "" {
			return "Working"
		}
		return "Ready"
	case "permissions":
		if c.permission != "" {
			return c.permission
		}
	case "approval-mode", "approval":
		if c.permission != "" {
			for _, p := range presets {
				if p.ID == c.permission {
					return p.Label
				}
			}
		}
		return "Ask for approval"
	case "context-remaining":
		return s.usage.meter()
	case "context-used", "context-usage":
		if s.usage.ModelContextWindow > baseline {
			room := s.usage.ModelContextWindow - baseline
			used := max(0, s.usage.Last.TotalTokens-baseline)
			pct := min(100, max(0, (used*100+room/2)/room))
			return fmt.Sprintf("Context %d%% used", pct)
		}
	case "five-hour-limit":
		for _, r := range c.lastLimits {
			if r.Key == usage.FiveHour {
				return fmt.Sprintf("5h %.0f%% left", r.Left)
			}
		}
	case "weekly-limit":
		for _, r := range c.lastLimits {
			if r.Key == usage.Week {
				return fmt.Sprintf("weekly %.0f%% left", r.Left)
			}
		}
	case "codex-version":
		return c.version
	case "context-window-size":
		if s.usage.ModelContextWindow > 0 {
			return compact(s.usage.ModelContextWindow) + " window"
		}
	case "used-tokens":
		if s.usage.Total.TotalTokens > 0 {
			return compact(s.usage.Total.TotalTokens) + " used"
		}
	case "total-input-tokens":
		if s.usage.Total.InputTokens > 0 {
			return compact(s.usage.Total.InputTokens) + " in"
		}
	case "total-output-tokens":
		if s.usage.Total.OutputTokens > 0 {
			return compact(s.usage.Total.OutputTokens) + " out"
		}
	case "thread-id", "session-id":
		return c.thread
	case "fast-mode":
		if s.tier != "" {
			return s.tier
		}
		return "Standard"
	case "thread-name":
		return c.threadName
	case "thread-title", "thread":
		return firstText(c.threadName, c.thread)
	case "task-progress":
		if c.planTotal > 0 {
			return fmt.Sprintf("Tasks %d/%d", c.planDone, c.planTotal)
		}
	}
	return ""
}

func (c *Chat) buildTitleLocked() string {
	var parts []string
	for _, item := range c.activeTitleItems() {
		v := strings.TrimSpace(c.renderStatusValue(item))
		if v == "" {
			continue
		}
		limit := 32
		if item == "thread-name" || item == "thread-title" || item == "thread" {
			limit = 48
		}
		if runes := []rune(v); len(runes) > limit {
			v = string(runes[:limit]) + "…"
		}
		parts = append(parts, v)
	}
	return strings.Join(parts, " · ")
}

func (c *Chat) startSide(thread, title, prompt string) error {
	cardID := "card:side:" + strconv.Itoa(c.next())
	c.to.Put(chat.Item{ID: cardID, Kind: chat.KindCard, Card: &chat.Card{Title: title, Body: "Answering…"}})
	// Codex keeps its threads a page at a time, and copies one of those for a
	// side conversation only when it is not asked for the turns as well.
	return c.call("thread/fork", map[string]any{"threadId": thread, "ephemeral": true, "excludeTurns": true}, func(raw json.RawMessage, no *refusal) {
		var res struct {
			Thread struct {
				ID string `json:"id"`
			} `json:"thread"`
		}
		if no != nil || json.Unmarshal(raw, &res) != nil || res.Thread.ID == "" {
			msg := "Codex could not start a side conversation."
			if no != nil {
				msg += " " + no.Message
			}
			c.to.Put(chat.Item{ID: cardID, Kind: chat.KindCard, Card: &chat.Card{Title: title, Body: msg}, Done: true})
			return
		}
		sideID := res.Thread.ID
		c.mu.Lock()
		if c.sides == nil {
			c.sides = map[string]*sideSession{}
		}
		c.sides[sideID] = &sideSession{cardID: cardID, title: title}
		c.mu.Unlock()
		if err := c.call("turn/start", map[string]any{
			"threadId": sideID,
			"input":    []map[string]string{{"type": "text", "text": prompt}},
		}, func(_ json.RawMessage, no *refusal) {
			if no != nil {
				c.mu.Lock()
				delete(c.sides, sideID)
				c.mu.Unlock()
				c.to.Put(chat.Item{ID: cardID, Kind: chat.KindCard, Card: &chat.Card{Title: title, Body: "Codex declined: " + no.Message}, Done: true})
			}
		}); err != nil {
			c.mu.Lock()
			delete(c.sides, sideID)
			c.mu.Unlock()
			c.to.Put(chat.Item{ID: cardID, Kind: chat.KindCard, Card: &chat.Card{Title: title, Body: "Codex could not start the side turn: " + err.Error()}, Warn: true, Done: true})
		}
	})
}

func (c *Chat) handleSideEvent(method, threadID, delta string, itemRaw json.RawMessage) bool {
	c.mu.Lock()
	side := c.sides[threadID]
	if side == nil {
		c.mu.Unlock()
		return false
	}
	switch method {
	case "item/agentMessage/delta":
		side.text.WriteString(delta)
		body := side.text.String()
		cardID, title := side.cardID, side.title
		c.mu.Unlock()
		c.to.Put(chat.Item{ID: cardID, Kind: chat.KindCard, Card: &chat.Card{Title: title, Body: body}})
		return true
	case "item/completed":
		var entry struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}
		if json.Unmarshal(itemRaw, &entry) == nil && entry.Type == "agentMessage" && entry.Text != "" && side.text.Len() == 0 {
			side.text.WriteString(entry.Text)
		}
		c.mu.Unlock()
		return true
	case "turn/completed":
		body := strings.TrimSpace(side.text.String())
		if body == "" {
			body = "(no response)"
		}
		cardID, title := side.cardID, side.title
		delete(c.sides, threadID)
		c.mu.Unlock()
		c.to.Put(chat.Item{ID: cardID, Kind: chat.KindCard, Card: &chat.Card{Title: title, Body: body}, Done: true})
		c.leave(threadID)
		return true
	}
	c.mu.Unlock()
	return true
}

func (c *Chat) archiveOrDelete(name, thread, args string) error {
	if args == "unarchive" && name == "archive" {
		return c.call("thread/unarchive", map[string]string{"threadId": thread}, func(_ json.RawMessage, no *refusal) {
			if no != nil {
				c.notice("", "Codex could not unarchive this thread: "+no.Message)
				return
			}
			c.note("", "Thread unarchived.", false)
		})
	}
	if args != "confirm" {
		title := "Archive this session?"
		lead := "Archiving hides the thread from the main list. You can unarchive it later."
		label := "Archive session"
		if name == "delete" {
			title = "Permanently delete this session?"
			lead = "This removes the Codex thread permanently and cannot be undone."
			label = "Delete session"
		}
		c.to.Put(chat.Item{
			ID:   "card:" + name + ":" + strconv.Itoa(c.next()),
			Kind: chat.KindCard,
			Card: &chat.Card{
				Title:   title,
				Lead:    lead,
				Actions: []chat.Action{{Label: label, Command: name, Args: "confirm", Warn: true}},
			},
			Done: true,
		})
		return nil
	}
	method := "thread/" + name
	return c.call(method, map[string]string{"threadId": thread}, func(_ json.RawMessage, no *refusal) {
		if no != nil {
			c.notice("", "Codex could not "+name+" this thread: "+no.Message)
			return
		}
		if name == "archive" {
			c.note("", "Session archived.", false)
		} else {
			c.note("", "Session permanently deleted.", false)
		}
	})
}

func (c *Chat) exportMarkdown(thread, args string) error {
	file := strings.TrimSpace(args)
	if file == "" {
		file = "codex-conversation-" + c.now().Format("2006-01-02") + ".md"
	}
	if !filepath.IsLocal(file) || strings.ContainsAny(file, "\n\r:") {
		return errors.New("name a file inside the session's folder")
	}
	var b strings.Builder
	b.WriteString("# Codex conversation\n\n")
	var fetch func(cursor string, pages int) error
	fetch = func(cursor string, pages int) error {
		params := map[string]any{
			"threadId":      thread,
			"sortDirection": "asc",
			"itemsView":     "full",
		}
		if cursor != "" {
			params["cursor"] = cursor
		}
		return c.call("thread/turns/list", params, func(raw json.RawMessage, no *refusal) {
			if no != nil {
				c.notice("", "Codex could not export the conversation: "+no.Message)
				return
			}
			var res struct {
				Data []struct {
					Items []struct {
						Type    string `json:"type"`
						Text    string `json:"text"`
						Content []struct {
							Type string `json:"type"`
							Text string `json:"text"`
						} `json:"content"`
					} `json:"items"`
				} `json:"data"`
				Turns []struct {
					Items []struct {
						Type    string `json:"type"`
						Text    string `json:"text"`
						Content []struct {
							Type string `json:"type"`
							Text string `json:"text"`
						} `json:"content"`
					} `json:"items"`
				} `json:"turns"`
				NextCursor string `json:"nextCursor"`
			}
			if json.Unmarshal(raw, &res) != nil {
				c.notice("", "Codex returned unreadable turns for export.")
				return
			}
			turns := res.Data
			if len(turns) == 0 {
				turns = res.Turns
			}
			for _, t := range turns {
				for _, it := range t.Items {
					switch it.Type {
					case "userMessage":
						var parts []string
						for _, p := range it.Content {
							if p.Text != "" {
								parts = append(parts, p.Text)
							}
						}
						if len(parts) > 0 {
							b.WriteString("## User\n\n" + strings.Join(parts, "\n") + "\n\n")
						}
					case "agentMessage":
						if it.Text != "" {
							b.WriteString("## Codex\n\n" + it.Text + "\n\n")
						}
					}
				}
			}
			if res.NextCursor != "" && pages < 50 {
				if err := fetch(res.NextCursor, pages+1); err != nil {
					c.notice("", "The conversation was not exported: "+err.Error())
				}
				return
			}
			c.mu.Lock()
			root := c.root
			c.mu.Unlock()
			out, err := os.OpenFile(filepath.Join(root, file), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
			if err != nil {
				c.notice("", "The conversation was not exported: "+err.Error())
				return
			}
			_, err = out.WriteString(b.String())
			if err = errors.Join(err, out.Close()); err != nil {
				c.notice("", "The conversation was not exported: "+err.Error())
				return
			}
			c.note("", "Conversation exported to: "+file, false)
		})
	}
	return fetch("", 0)
}

func (c *Chat) memories(thread, args string) error {
	switch strings.ToLower(args) {
	case "reset":
		return c.call("memory/reset", map[string]any{}, func(_ json.RawMessage, no *refusal) {
			if no != nil {
				c.notice("", "Codex could not reset memories: "+no.Message)
				return
			}
			c.note("", "Codex memories reset.", false)
		})
	case "on", "off":
		mode := "enabled"
		if strings.ToLower(args) == "off" {
			mode = "disabled"
		}
		return c.call("thread/memoryMode/set", map[string]string{"threadId": thread, "mode": mode}, func(_ json.RawMessage, no *refusal) {
			if no != nil {
				c.notice("", "Codex could not update memory mode: "+no.Message)
				return
			}
			c.note("", "Thread memory mode set to "+mode+".", false)
		})
	case "":
		return c.call("memory/status", map[string]any{"threadId": thread}, func(raw json.RawMessage, no *refusal) {
			if no != nil {
				c.notice("", "Codex could not read memory status: "+no.Message)
				return
			}
			var st struct {
				Enabled bool   `json:"enabled"`
				Mode    string `json:"mode"`
				Count   int    `json:"count"`
				Status  string `json:"status"`
			}
			_ = json.Unmarshal(raw, &st)
			state := firstText(st.Mode, st.Status)
			if state == "" {
				if st.Enabled {
					state = "enabled"
				} else {
					state = "disabled"
				}
			}
			rows := []chat.Row{{Label: "Memory mode", Value: state}}
			if st.Count > 0 {
				rows = append(rows, chat.Row{Label: "Stored memories", Value: strconv.Itoa(st.Count)})
			}
			card := &chat.Card{
				Title: "Memories",
				Lead:  "Configure memory use and generation for this thread.",
				Actions: []chat.Action{
					{Label: "Enable", Command: "memories", Args: "on"},
					{Label: "Disable", Command: "memories", Args: "off"},
					{Label: "Reset memories", Command: "memories", Args: "reset", Warn: true},
				},
				Sections: []chat.Section{{Rows: rows}},
			}
			c.to.Put(chat.Item{ID: "card:memories:" + strconv.Itoa(c.next()), Kind: chat.KindCard, Card: card, Done: true})
		})
	default:
		return errors.New("use /memories [on|off|reset]")
	}
}

func (c *Chat) approveDenied(thread, args string) error {
	if args != "" {
		return c.call("thread/approveGuardianDeniedAction", map[string]string{"threadId": thread, "reviewId": args}, func(_ json.RawMessage, no *refusal) {
			if no != nil {
				c.notice("", "Codex could not approve retry: "+no.Message)
				return
			}
			c.mu.Lock()
			c.denials = slices.DeleteFunc(c.denials, func(d deniedAction) bool { return d.ID == args })
			c.mu.Unlock()
			c.note("", "Approved one retry of the denied action.", false)
		})
	}
	c.mu.Lock()
	denials := slices.Clone(c.denials)
	c.mu.Unlock()
	card := &chat.Card{Title: "Auto-review denials", Lead: "No recent auto-review denials in this session."}
	if len(denials) > 0 {
		card.Lead = strconv.Itoa(len(denials)) + " recent denials"
		sec := chat.Section{}
		for _, d := range denials {
			sec.Rows = append(sec.Rows, chat.Row{
				Label:   firstText(d.Action, d.ID),
				Value:   d.Summary,
				Actions: []chat.Action{{Label: "Approve retry", Command: "approve", Args: d.ID}},
			})
		}
		card.Sections = []chat.Section{sec}
	}
	c.to.Put(chat.Item{ID: "card:approve:" + strconv.Itoa(c.next()), Kind: chat.KindCard, Card: card, Done: true})
	return nil
}

func (c *Chat) changeDir(thread, args string) error {
	c.mu.Lock()
	root, home := c.root, c.Home
	c.mu.Unlock()
	target := strings.TrimSpace(args)
	if target == "" || target == "~" {
		if home == "" {
			return errors.New("home directory is not set")
		}
		target = home
	} else if strings.HasPrefix(target, "~/") {
		if home == "" {
			return errors.New("home directory is not set")
		}
		target = filepath.Join(home, target[2:])
	} else if !filepath.IsAbs(target) {
		target = filepath.Join(root, target)
	}
	abs, err := filepath.Abs(target)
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
	return c.call("thread/settings/update", map[string]any{"threadId": thread, "cwd": abs}, func(_ json.RawMessage, no *refusal) {
		if no != nil {
			c.notice("", "Codex could not change directory: "+no.Message)
			return
		}
		c.mu.Lock()
		c.root = abs
		c.mu.Unlock()
		c.publishAround()
		c.note("", "Working directory changed to "+tilde(home, abs), false)
	})
}

func (c *Chat) agentsView(name, args string) error {
	if args != "" {
		if args == "prev" || args == "next" {
			c.mu.Lock()
			subs := slices.Clone(c.subagents)
			if len(subs) == 0 {
				c.mu.Unlock()
				c.note("", "No subagent threads are active in this session.", false)
				return nil
			}
			if args == "next" {
				c.subIndex = (c.subIndex + 1) % len(subs)
			} else {
				c.subIndex = (c.subIndex - 1 + len(subs)) % len(subs)
			}
			chosen := subs[c.subIndex]
			c.mu.Unlock()
			return c.inspectThread(chosen.ThreadID, firstText(chosen.Name, chosen.ThreadID))
		}
		return c.inspectThread(args, args)
	}
	method := "thread/loaded/list"
	return c.call(method, map[string]any{}, func(raw json.RawMessage, no *refusal) {
		if no != nil {
			c.notice("", "Codex could not list agents: "+no.Message)
			return
		}
		var res struct {
			Data []struct {
				ID     string `json:"id"`
				Name   string `json:"name"`
				Status string `json:"status"`
				Role   string `json:"role"`
			} `json:"data"`
		}
		_ = json.Unmarshal(raw, &res)
		c.mu.Lock()
		subs := slices.Clone(c.subagents)
		c.mu.Unlock()
		title := "Subagents"
		if name == "agents" {
			title = "Agent command center"
		}
		sec := chat.Section{}
		seen := map[string]bool{}
		for _, s := range subs {
			seen[s.ThreadID] = true
			label := firstText(s.Name, s.ThreadID)
			if s.Role != "" {
				label += " [" + s.Role + "]"
			}
			sec.Rows = append(sec.Rows, chat.Row{
				Label:   label,
				Value:   firstText(s.Status, "active"),
				Actions: []chat.Action{{Label: "Inspect", Command: "subagents", Args: s.ThreadID}},
			})
		}
		for _, th := range res.Data {
			if th.ID == "" || seen[th.ID] {
				continue
			}
			label := firstText(th.Name, th.ID)
			if th.Role != "" {
				label += " [" + th.Role + "]"
			}
			sec.Rows = append(sec.Rows, chat.Row{
				Label:   label,
				Value:   firstText(th.Status, "loaded"),
				Actions: []chat.Action{{Label: "Inspect", Command: "subagents", Args: th.ID}},
			})
		}
		card := &chat.Card{Title: title, Lead: strconv.Itoa(len(sec.Rows)) + " threads"}
		if len(sec.Rows) == 0 {
			card.Lead = "No subagent threads are loaded."
		} else {
			card.Sections = []chat.Section{sec}
		}
		c.to.Put(chat.Item{ID: "card:" + name + ":" + strconv.Itoa(c.next()), Kind: chat.KindCard, Card: card, Done: true})
	})
}

func (c *Chat) inspectThread(threadID, title string) error {
	return c.call("thread/read", map[string]any{"threadId": threadID, "includeTurns": true}, func(raw json.RawMessage, no *refusal) {
		if no != nil {
			c.notice("", "Codex could not read thread "+threadID+": "+no.Message)
			return
		}
		var res struct {
			Thread struct {
				Name  string `json:"name"`
				Turns []struct {
					Items []struct {
						Type string `json:"type"`
						Text string `json:"text"`
					} `json:"items"`
				} `json:"turns"`
			} `json:"thread"`
		}
		_ = json.Unmarshal(raw, &res)
		var lines []string
		for _, t := range res.Thread.Turns {
			for _, it := range t.Items {
				if it.Type == "agentMessage" && strings.TrimSpace(it.Text) != "" {
					lines = append(lines, strings.TrimSpace(it.Text))
				}
			}
		}
		body := strings.Join(lines, "\n\n---\n\n")
		if body == "" {
			body = "No messages recorded in this thread yet."
		}
		c.to.Put(chat.Item{
			ID:   "card:subagent:" + strconv.Itoa(c.next()),
			Kind: chat.KindCard,
			Card: &chat.Card{Title: "Agent · " + firstText(res.Thread.Name, title), Body: chat.Clip(body)},
			Done: true,
		})
	})
}

func (c *Chat) configureSurface(which, args string) error {
	allowed := statusLineItems
	title := "Configure Status Line"
	lead := "Select which items to display in the status line."
	if which == "title" {
		allowed = titleItems
		title = "Configure Window Title"
		lead = "Select which items to include in the session title."
	}
	fields := strings.Fields(strings.ToLower(strings.TrimSpace(args)))
	c.mu.Lock()
	target := &c.statusLine
	defaults := defaultCodexStatusLine
	if which == "title" {
		target = &c.titleLine
		defaults = defaultCodexTitle
	}
	if len(fields) == 1 && fields[0] == "reset" {
		*target = nil
	} else if len(fields) == 2 && (fields[1] == "on" || fields[1] == "off") {
		if !slices.Contains(allowed, fields[0]) {
			c.mu.Unlock()
			return errors.New("unknown item; choose from: " + strings.Join(allowed, ", "))
		}
		if *target == nil {
			*target = slices.Clone(defaults)
		}
		has := slices.Contains(*target, fields[0])
		if fields[1] == "on" && !has {
			*target = append(*target, fields[0])
		} else if fields[1] == "off" && has {
			*target = slices.DeleteFunc(*target, func(s string) bool { return s == fields[0] })
			if *target == nil {
				*target = []string{}
			}
		}
	} else if len(fields) != 0 {
		c.mu.Unlock()
		return fmt.Errorf("use /%s [<item> on|off|reset]", which)
	}
	active := slices.Clone(*target)
	if active == nil {
		active = defaults
	}
	sec := chat.Section{}
	for _, item := range allowed {
		on := slices.Contains(active, item)
		state, act := "off", chat.Action{Label: "Show", Command: which, Args: item + " on"}
		if on {
			state, act = "shown", chat.Action{Label: "Hide", Command: which, Args: item + " off"}
		}
		sec.Rows = append(sec.Rows, chat.Row{Label: item, Value: state, Note: c.renderStatusValue(item), Actions: []chat.Action{act}})
	}
	c.mu.Unlock()
	c.publishAround()
	c.to.Put(chat.Item{
		ID:   "card:" + which + ":" + strconv.Itoa(c.next()),
		Kind: chat.KindCard,
		Card: &chat.Card{
			Title:    title,
			Lead:     lead,
			Actions:  []chat.Action{{Label: "Reset defaults", Command: which, Args: "reset"}},
			Sections: []chat.Section{sec},
		},
		Done: true,
	})
	return nil
}

func (c *Chat) authCommand(name, args string) error {
	if name == "logout" {
		if args != "" {
			return errors.New("/logout takes no arguments")
		}
		return c.call("account/logout", map[string]any{}, func(_ json.RawMessage, no *refusal) {
			if no != nil {
				c.notice("", "Codex could not sign out: "+no.Message)
				return
			}
			c.note("", "Signed out of Codex.", false)
		})
	}
	params := map[string]any{"type": "chatgpt"}
	if strings.HasPrefix(args, "apikey ") {
		key := strings.TrimSpace(strings.TrimPrefix(args, "apikey "))
		if key == "" {
			return errors.New("provide an API key after /login apikey")
		}
		params = map[string]any{"type": "apiKey", "apiKey": key}
	} else if args == "device" {
		params = map[string]any{"type": "chatgptDeviceCode"}
	}
	return c.call("account/login/start", params, func(raw json.RawMessage, no *refusal) {
		if no != nil {
			c.notice("", "Codex could not start sign-in: "+no.Message)
			return
		}
		var res struct {
			AuthURL string `json:"authUrl"`
			URL     string `json:"url"`
			Code    string `json:"userCode"`
		}
		_ = json.Unmarshal(raw, &res)
		link := firstText(res.AuthURL, res.URL)
		card := &chat.Card{Title: "Sign in to Codex"}
		if link != "" {
			card.Lead = "Finish signing in via your browser."
			card.Body = link
			if res.Code != "" {
				card.Body += "\n\nDevice code: `" + res.Code + "`"
			}
		} else {
			card.Body = "Sign-in started."
		}
		c.to.Put(chat.Item{ID: "card:login:" + strconv.Itoa(c.next()), Kind: chat.KindCard, Card: card, Done: true})
	})
}

func (c *Chat) manageMCP(args string) error {
	fields := strings.Fields(args)
	if len(fields) == 1 && fields[0] == "reload" {
		return c.call("config/mcpServer/reload", map[string]any{}, func(_ json.RawMessage, no *refusal) {
			if no != nil {
				c.notice("", "Codex could not reload MCP servers: "+no.Message)
				return
			}
			c.note("", "Reloaded Codex MCP servers.", false)
		})
	}
	if len(fields) == 2 && fields[0] == "login" {
		return c.call("mcpServer/oauth/login", map[string]string{"name": fields[1]}, func(raw json.RawMessage, no *refusal) {
			if no != nil {
				c.notice("", "Codex could not authenticate MCP server "+fields[1]+": "+no.Message)
				return
			}
			var res struct {
				AuthorizationURL string `json:"authorizationUrl"`
				URL              string `json:"url"`
			}
			_ = json.Unmarshal(raw, &res)
			link := firstText(res.AuthorizationURL, res.URL)
			if link != "" {
				c.to.Put(chat.Item{ID: "card:mcplogin:" + strconv.Itoa(c.next()), Kind: chat.KindCard, Card: &chat.Card{
					Title: "MCP sign-in · " + fields[1], Lead: "Finish authentication in your browser.", Body: link,
				}, Done: true})
			} else {
				c.note("", "MCP authentication started for "+fields[1]+".", false)
			}
		})
	}
	return errors.New("use /mcp [verbose|login <name>|reload]")
}

func (c *Chat) managePlugins(args string) error {
	fields := strings.Fields(args)
	if len(fields) == 0 || fields[0] == "browse" || fields[0] == "list" {
		method := "plugin/installed"
		if len(fields) > 0 && (fields[0] == "browse" || fields[0] == "list") {
			method = "plugin/list"
		}
		c.mu.Lock()
		root := c.root
		c.mu.Unlock()
		return c.call(method, map[string]any{"cwds": []string{root}}, func(raw json.RawMessage, no *refusal) {
			if no != nil {
				c.notice("", "Codex could not list plugins: "+no.Message)
				return
			}
			var res struct {
				Marketplaces []struct {
					Name    string `json:"name"`
					Plugins []struct {
						Name        string `json:"name"`
						Description string `json:"description"`
						Installed   bool   `json:"installed"`
						Enabled     bool   `json:"enabled"`
					} `json:"plugins"`
				} `json:"marketplaces"`
			}
			if json.Unmarshal(raw, &res) != nil {
				c.notice("", "Codex returned an unreadable plugin list.")
				return
			}
			card := &chat.Card{
				Title:   "Plugins",
				Actions: []chat.Action{{Label: "Browse marketplace", Command: "plugins", Args: "browse"}},
			}
			total := 0
			for _, m := range res.Marketplaces {
				sec := chat.Section{Title: firstText(m.Name, "Marketplace")}
				for _, p := range m.Plugins {
					total++
					state := "available"
					act := chat.Action{Label: "Install", Command: "plugins", Args: "install " + p.Name}
					if p.Installed {
						state = "installed"
						if !p.Enabled {
							state = "disabled"
						}
						act = chat.Action{Label: "Uninstall", Command: "plugins", Args: "uninstall " + p.Name, Warn: true}
					}
					sec.Rows = append(sec.Rows, chat.Row{Label: p.Name, Value: state, Note: p.Description, Actions: []chat.Action{act}})
				}
				if len(sec.Rows) > 0 {
					card.Sections = append(card.Sections, sec)
				}
			}
			card.Lead = strconv.Itoa(total) + " plugins"
			if total == 0 {
				card.Lead = "No plugins found."
			}
			c.to.Put(chat.Item{ID: "card:plugins:" + strconv.Itoa(c.next()), Kind: chat.KindCard, Card: card, Done: true})
		})
	}
	if len(fields) == 2 && (fields[0] == "install" || fields[0] == "uninstall") {
		method := "plugin/" + fields[0]
		return c.call(method, map[string]any{"plugin": fields[1], "name": fields[1]}, func(_ json.RawMessage, no *refusal) {
			if no != nil {
				c.notice("", "Codex could not "+fields[0]+" plugin "+fields[1]+": "+no.Message)
				return
			}
			c.note("", "Plugin "+fields[1]+" "+fields[0]+"ed.", false)
		})
	}
	return errors.New("use /plugins [browse|install <name>|uninstall <name>]")
}

func (c *Chat) managePS(thread, args string) error {
	fields := strings.Fields(args)
	if len(fields) == 2 && fields[0] == "stop" {
		return c.call("thread/backgroundTerminals/terminate", map[string]string{"threadId": thread, "processId": fields[1]}, func(_ json.RawMessage, no *refusal) {
			if no != nil {
				c.notice("", "Codex could not stop background terminal "+fields[1]+": "+no.Message)
				return
			}
			c.mu.Lock()
			c.bgTasks = slices.DeleteFunc(c.bgTasks, func(t chat.BackgroundTask) bool { return t.ID == fields[1] })
			c.mu.Unlock()
			c.publishAround()
			c.note("", "Stopped background terminal "+fields[1]+".", false)
		})
	}
	return c.listPS(thread, "", nil, nil)
}

func (c *Chat) listPS(thread, cursor string, tasks []chat.BackgroundTask, rows []chat.Row) error {
	params := map[string]any{"threadId": thread}
	if cursor != "" {
		params["cursor"] = cursor
	}
	return c.call("thread/backgroundTerminals/list", params, func(raw json.RawMessage, no *refusal) {
		if no != nil {
			c.notice("", "Codex could not list background terminals: "+no.Message)
			return
		}
		var r struct {
			Data []struct {
				ProcessID string `json:"processId"`
				Command   string `json:"command"`
			} `json:"data"`
			NextCursor string `json:"nextCursor"`
		}
		if json.Unmarshal(raw, &r) != nil {
			c.notice("", "Codex returned an unreadable terminal list.")
			return
		}
		for _, t := range r.Data {
			tasks = append(tasks, chat.BackgroundTask{
				ID:          t.ProcessID,
				Label:       firstText(t.Command, t.ProcessID),
				Kind:        "terminal",
				StopCommand: "ps",
				StopArgs:    "stop " + t.ProcessID,
			})
			rows = append(rows, chat.Row{
				Label:   firstText(t.Command, t.ProcessID),
				Value:   t.ProcessID,
				Actions: []chat.Action{{Label: "Stop", Command: "ps", Args: "stop " + t.ProcessID, Warn: true}},
			})
		}
		if r.NextCursor != "" && r.NextCursor != cursor {
			if err := c.listPS(thread, r.NextCursor, tasks, rows); err != nil {
				c.notice("", err.Error())
			}
			return
		}
		c.mu.Lock()
		c.bgTasks = tasks
		c.mu.Unlock()
		c.publishAround()
		card := &chat.Card{Title: "Background terminals", Lead: "No background terminals running."}
		if len(rows) > 0 {
			card.Lead = strconv.Itoa(len(rows)) + " running"
			card.Actions = []chat.Action{{Label: "Stop all", Command: "stop", Warn: true}}
			card.Sections = []chat.Section{{Rows: rows}}
		}
		c.to.Put(chat.Item{ID: "card:ps:" + strconv.Itoa(c.next()), Kind: chat.KindCard, Card: card, Done: true})
	})
}

func progressBar(pct float64) string {
	const width = 20
	filled := int(pct*width/100 + 0.5)
	if filled < 0 {
		filled = 0
	}
	if filled > width {
		filled = width
	}
	return "[" + strings.Repeat("█", filled) + strings.Repeat("░", width-filled) + "]"
}

func formatResetTime(at, now time.Time) string {
	if at.IsZero() {
		return ""
	}
	local := at.Local()
	if local.YearDay() == now.Local().YearDay() && local.Year() == now.Local().Year() {
		return " (resets " + local.Format("15:04") + ")"
	}
	return " (resets " + local.Format("15:04 on 2 Jan") + ")"
}
