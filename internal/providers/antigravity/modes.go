package antigravity

import (
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/AMohamed0/relay/internal/chat"
	"github.com/AMohamed0/relay/internal/models"
)

// Use the same reversible permission choice at launch and during a chat.
// The CLI's process-wide skip flag cannot be revoked while agy runs.
const proceeding = "always-proceed"

func Open(mode string) bool { return mode == proceeding }

// Again restores the underlying provider mode. Skip is session-only.
func Again(shown chat.Modes) string {
	if slices.Contains(modes, shown.Current) {
		return shown.Current
	}
	return "default"
}

// cycle is the order agy's terminal steps through its modes with Shift+Tab.
// A mode agy does not offer here is left out, as its terminal leaves it out.
var cycle = []string{"default", "accept-edits", "auto", "plan"}

// hints are the lines agy's terminal shows in the message box for each mode.
var hints = map[string]string{
	"accept-edits": "Accept-edits mode: file edits auto-approved (shift+tab to cycle)",
	"auto":         "Auto mode: edits & safe commands auto-approved (shift+tab to cycle)",
	"plan":         "Plan mode: research & plan only (shift+tab to cycle)",
}

// LaunchModes are the modes a session can be started in, mildest first, in
// agy's own words, and last the session-only Skip setting.
func LaunchModes() []chat.Mode {
	return []chat.Mode{
		{ID: "default", Label: "Default", Description: "Ask before edits and commands, per your permission settings."},
		{ID: "accept-edits", Label: "Accept edits", Description: "Approve file edits in the workspace without asking."},
		{ID: "auto", Label: "Auto", Description: "Approve edits and safe commands; ask before irreversible actions."},
		{ID: "plan", Label: "Plan", Description: "Plan carefully before executing a task."},
		liveSkipMode,
	}
}

// offered reads the modes agy offers for this session, in its own words.
func (m *menu) offered(raw json.RawMessage) {
	var r struct {
		Options []struct {
			ID      string `json:"id"`
			Choices []struct {
				Value       string `json:"value"`
				Name        string `json:"name"`
				Description string `json:"description"`
			} `json:"options"`
		} `json:"configOptions"`
	}
	if json.Unmarshal(raw, &r) != nil {
		return
	}
	for _, o := range r.Options {
		if o.ID != "mode" || len(o.Choices) == 0 {
			continue
		}
		m.modes = m.modes[:0]
		for _, choice := range o.Choices {
			m.modes = append(m.modes, chat.Mode{ID: choice.Value, Label: choice.Name, Description: choice.Description, Hint: hints[choice.Value]})
		}
	}
}

// liveSkipMode applies only to one-time tool decisions in this session.
var liveSkipMode = chat.Mode{
	ID:          proceeding,
	Label:       "Skip permissions",
	Description: "Allow one-time tool requests in this session",
	Open:        true,
	Confirm: &chat.Confirm{
		Title:  "Skip permissions?",
		Body:   "This allows pending and future one-time tool requests, including file writes and commands. You can switch back at any time. Prefer scoped permission rules unless you fully trust the prompt and environment.",
		Accept: "Skip permission checks", Cancel: "Cancel",
	},
}

// publishModes tells the window the mode agy is in and the modes it offers.
// The caller holds the lock.
func (c *Chat) publishModes() {
	if c.menu.mode == "" || len(c.menu.modes) == 0 {
		return
	}
	out := chat.Modes{Current: c.menu.mode, Options: slices.Clone(c.menu.modes)}
	for _, id := range cycle {
		if slices.ContainsFunc(out.Options, func(m chat.Mode) bool { return m.ID == id }) {
			out.Cycle = append(out.Cycle, id)
		}
	}
	out.Options = append(out.Options, liveSkipMode)
	if c.skipping {
		out.Current = proceeding
	}
	chat.PublishModes(c.to, out)
	c.publishAround()
}

// SetMode changes agy's mode to one the person picked, among those agy
// offers, or toggles Skip permissions for this running session. agy says which
// mode it is in afterwards, and that is what the window shows.
func (c *Chat) SetMode(id string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.setMode(id)
}

// approvePending auto-approves any waiting tool permission asks once the
// person switches a running session into Skip permissions. The caller holds
// the lock.
func (c *Chat) approvePending() {
	for _, id := range slices.Sorted(maps.Keys(c.asks)) {
		req := c.asks[id]
		if req.form != nil || req.allow == "" {
			continue
		}
		var chosen decision
		chosen.Outcome.Outcome, chosen.Outcome.Option = "selected", req.allow
		if c.write(frame{ID: req.id, Result: chosen}) != nil {
			continue
		}
		c.settle(id, "Allowed (Skip permissions)")
		c.resume()
	}
}

// setMode asks agy for a mode. The caller holds the lock.
func (c *Chat) setMode(id string) error {
	switch {
	case c.away():
		return errAway
	case c.stdin == nil:
		return errGone
	case !c.ready:
		return errors.New("wait for Antigravity to finish opening this session")
	case id == proceeding:
		if c.menu.changing {
			return errChanging
		}
		if !c.skipping {
			c.skipping = true
			c.approvePending()
			c.publishModes()
		}
		return nil
	case !slices.ContainsFunc(c.menu.modes, func(m chat.Mode) bool { return m.ID == id }):
		return errors.New("Antigravity offers no mode named " + id + " here")
	}
	// Leaving Skip is immediate. A refused provider change must never
	// restore a permission the person has just withdrawn.
	if c.skipping {
		c.skipping = false
		c.publishModes()
	}
	if c.menu.changing {
		return errChanging
	}
	if id == c.menu.mode {
		return nil
	}
	err := c.call("session/set_config_option", option{c.session, "mode", id}, func(result json.RawMessage, failed *problem, _ []byte) {
		c.menu.changing = false
		if failed != nil {
			c.notice("Antigravity could not change the mode. "+failed.Message, true)
			return
		}
		c.took(result)
		if c.menu.mode != id {
			c.notice("Antigravity did not confirm the selected mode. Check the current mode before continuing.", true)
		}
	})
	c.menu.changing = err == nil
	return err
}

// took takes in the options agy reports, and tells the window when the mode
// among them changed. It returns the mode. The caller holds the lock.
func (c *Chat) took(raw json.RawMessage) string {
	c.menu.offered(raw)
	mode := c.menu.configure(raw)
	if mode != "" && mode != c.menu.mode {
		c.menu.mode = mode
		c.publishModes()
		c.keep()
	}
	return mode
}

// keep passes on what the session is to be started with again. Until the
// session is ready agy is in modes and on models of its own choosing. The
// caller holds the lock.
func (c *Chat) keep() {
	if !c.ready {
		return
	}
	kept := chat.Settings{Mode: c.Launch.Mode, Model: c.Launch.Model, Effort: c.Launch.Effort}
	if c.menu.mode != "" {
		kept.Mode = Again(chat.Modes{Current: c.menu.mode})
	}
	if len(c.menu.models) > 0 && c.menu.model != "" {
		kept.Model, kept.Effort = c.menu.model, ""
		if models.IsLevel(c.menu.effort) {
			kept.Effort = c.menu.effort
		}
	}
	chat.PublishSettings(c.to, kept)
}

// publishAround tells the window what agy's terminal shows around its box:
// the mode's own line in the empty box, the model with its thinking level,
// and how much of the context is in use. The caller holds the lock.
func (c *Chat) publishAround() {
	around := chat.Around{
		Working: "esc to interrupt", QueueTitle: "Queued messages",
		Rewind: []string{chat.RewindConversation},
	}
	for i, waiting := range c.queue {
		around.Queue = append(around.Queue, chat.Queued{ID: "q" + strconv.Itoa(i), Text: chat.Brief(waiting.Display())})
	}
	if c.skipping {
		around.Placeholder = "Skip permissions: one-time tool requests allowed (shift+tab to cycle)"
	} else {
		for _, m := range c.menu.modes {
			if m.ID == c.menu.mode {
				around.Placeholder = m.Hint
			}
		}
	}
	model := c.menu.model
	if known, ok := models.Find(c.menu.models, c.menu.model); ok {
		model = known.Label
	}
	if model != "" {
		if c.menu.effort != "" {
			model += " (" + c.menu.effort + ")"
		}
		around.Items = append(around.Items, model)
	}
	if c.sandbox {
		around.Items = append(around.Items, "Sandbox")
	}
	for _, t := range c.bgTasks {
		if t.Status == "" || t.Status == "running" || t.Status == "in_progress" || t.Status == "pending" {
			around.Tasks = append(around.Tasks, chat.BackgroundTask{
				ID: t.ID, Label: t.Command, Kind: "shell",
				ViewCommand: "tasks",
			})
		}
	}
	if size := c.menu.context.Size; size > 0 {
		used := (c.menu.context.Used*100 + size/2) / size
		around.Meter = "ctx " + strconv.FormatInt(used, 10) + "%"
		around.Context = &chat.Context{Left: min(100, max(0, 100-used)), Used: c.menu.context.Used, Size: size, Parts: c.menu.parts}
	}
	chat.PublishAround(c.to, around)
}

// Unqueue takes back a message that waits for agy's turn to end, so that it
// is never sent, and returns it. A message is named by its place in the line.
func (c *Chat) Unqueue(id string) (chat.Draft, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	at, err := strconv.Atoi(strings.TrimPrefix(id, "q"))
	if err != nil || !strings.HasPrefix(id, "q") || at < 0 || at >= len(c.queue) {
		return chat.Draft{}, errors.New("that message is no longer waiting: Antigravity has taken it")
	}
	back := c.queue[at]
	c.queue = slices.Delete(c.queue, at, at+1)
	c.publishAround()
	return back, nil
}
