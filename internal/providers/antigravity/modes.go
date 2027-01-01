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

// proceeding is what Relay calls a session started with agy's own switch
// that approves every tool by itself: agy's name for that permission
// setting. Relay starts a session with it only when the person picked it
// for that session, and never by itself.
const proceeding = "always-proceed"

// Open reports whether a launch mode makes agy approve everything by itself.
func Open(mode string) bool { return mode == proceeding }

// open is agy's switch for a session the person started in that mode, knowing
// agy then approves every tool by itself.
func (l Launch) open() []string {
	if !Open(l.Mode) {
		return nil
	}
	return []string{"--dangerously-skip-permissions"}
}

// Again is the launch mode that starts a session in the mode shown for it. A
// session switched to Skip permissions while it runs comes back asking: only
// agy's own switch could start it skipping, and that one cannot be turned off
// again while the session runs. A mode this Relay does not know asks too.
func Again(shown chat.Modes) string {
	switch {
	case shown.Flag != "":
		return proceeding
	case slices.Contains(modes, shown.Current):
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
// agy's own words, and last the switch that makes it approve everything.
func LaunchModes() []chat.Mode {
	return []chat.Mode{
		{ID: "default", Label: "Default", Description: "Ask before edits and commands, per your permission settings."},
		{ID: "accept-edits", Label: "Accept edits", Description: "Approve file edits in the workspace without asking."},
		{ID: "auto", Label: "Auto", Description: "Approve edits and safe commands; ask before irreversible actions."},
		{ID: "plan", Label: "Plan", Description: "Plan carefully before executing a task."},
		{ID: proceeding, Label: "Skip permissions", Description: "Auto-approve all tool permission requests", Open: true, Confirm: &chat.Confirm{
			Title:  "Skip permissions?",
			Body:   "This starts Antigravity with --dangerously-skip-permissions, which approves all tool calls, including file writes and command execution. Prefer scoped permission rules unless you fully trust the prompt and environment.",
			Accept: "Start without permission checks", Cancel: "Cancel",
		}},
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

// liveSkipMode is the Skip permissions option offered inside a running session
// that was not started with --dangerously-skip-permissions.
var liveSkipMode = chat.Mode{
	ID:          proceeding,
	Label:       "Skip permissions",
	Description: "Auto-approve all tool permission requests",
	Open:        true,
	Confirm: &chat.Confirm{
		Title:  "Skip permissions?",
		Body:   "This auto-approves all tool permission requests in this session, including file writes and command execution. Prefer scoped permission rules unless you fully trust the prompt and environment.",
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
	if Open(c.Launch.Mode) {
		out.Flag = "always-proceed (turbo)"
	} else {
		out.Options = append(out.Options, liveSkipMode)
		if c.skipping {
			out.Current = proceeding
		}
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
	case c.menu.changing:
		return errChanging
	case id == proceeding && !Open(c.Launch.Mode):
		if !c.skipping {
			c.skipping = true
			c.approvePending()
			c.publishModes()
		}
		return nil
	case !slices.ContainsFunc(c.menu.modes, func(m chat.Mode) bool { return m.ID == id }):
		return errors.New("Antigravity offers no mode named " + id + " here")
	}
	wasSkipping := c.skipping
	if !Open(c.Launch.Mode) {
		c.skipping = false
	}
	if id == c.menu.mode {
		if wasSkipping {
			c.publishModes()
		}
		return nil
	}
	err := c.call("session/set_config_option", option{c.session, "mode", id}, func(result json.RawMessage, failed *problem, _ []byte) {
		c.menu.changing = false
		if failed != nil {
			if wasSkipping && !Open(c.Launch.Mode) {
				c.skipping = true
				c.publishModes()
			}
			c.notice("Antigravity could not change the mode. "+failed.Message, true)
			return
		}
		before := c.menu.mode
		c.took(result)
		if wasSkipping && c.menu.mode == before {
			c.publishModes()
		}
	})
	if err != nil && wasSkipping && !Open(c.Launch.Mode) {
		c.skipping = true
	}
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
	if !Open(c.Launch.Mode) {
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
	if c.skipping && !Open(c.Launch.Mode) {
		around.Placeholder = "Skip permissions: all tool calls auto-approved (shift+tab to cycle)"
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
