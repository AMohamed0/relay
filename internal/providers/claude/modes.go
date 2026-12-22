package claude

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"

	"github.com/AMohamed0/relay/internal/chat"
)

// skipping is the one permission mode in which Claude Code asks for nothing.
// Relay starts a session in it only when the person picked it for that
// session, and never by itself.
const skipping = "bypassPermissions"

// allowSkippingFlag lets a running Claude Code session switch into
// bypassPermissions if the person explicitly picks it later, without enabling
// bypassPermissions at startup.
const allowSkippingFlag = "--allow-dangerously-skip-permissions"

// Open reports whether a permission mode skips Claude Code's own checks.
func Open(mode string) bool { return mode == skipping }

// modeRequest starts the ID of each request to change the permission mode.
const modeRequest = "relay-mode-"

// described are Claude Code's permission modes as its terminal names them, in
// the order Shift+Tab steps through them. The hint is the line its status
// bar shows.
var described = []chat.Mode{
	{ID: "default", Label: "Manual", Hint: "⏸ manual mode on", Description: "Ask before edits and commands"},
	{ID: "acceptEdits", Label: "Accept edits", Hint: "⏵⏵ accept edits on", Description: "Edit files in the working folder without asking"},
	{ID: "plan", Label: "Plan", Hint: "⏸ plan mode on", Description: "Read and plan, and change nothing"},
	{ID: skipping, Label: "Bypass permissions", Hint: "⏵⏵ bypass permissions on", Description: "Run everything without asking", Open: true, Confirm: &chat.Confirm{
		Title: "WARNING: Claude Code running in Bypass Permissions mode",
		Body: "In Bypass Permissions mode, Claude Code will not ask for your approval before running potentially dangerous commands.\n\n" +
			"This mode should only be used in a sandboxed container/VM that has restricted internet access and can easily be restored if damaged.\n\n" +
			"By proceeding, you accept all responsibility for actions taken while running in Bypass Permissions mode.",
		Accept: "Yes, I accept", Cancel: "No, exit",
	}},
	{ID: "auto", Label: "Auto", Hint: "⏵⏵ auto mode on", Description: "Let Claude Code judge what is safe to run"},
	{ID: "dontAsk", Label: "Don't ask", Hint: "⏵⏵ don't ask on", Description: "Refuse whatever is not already allowed"},
}

// LaunchModes are the permission modes a session can be started in, in the
// order Claude Code's terminal steps through them, by the names its command
// line takes.
func LaunchModes() []chat.Mode {
	out := slices.Clone(described)
	out[0].ID = "manual"
	return out
}

// named is a launch mode in the words Claude Code reports it in: its command
// line takes "manual" for what it calls "default" everywhere else.
func named(mode string) string {
	if mode == "manual" {
		return "default"
	}
	return mode
}

// Again is the launch mode that starts a session in the mode shown for it. A
// mode this Relay does not know becomes the one that asks.
func Again(shown chat.Modes) string {
	if slices.Contains(modes, shown.Current) || Open(shown.Current) {
		return shown.Current
	}
	return "manual"
}

// modes lists what the person can change the permission mode to, as Claude
// Code's terminal offers it. Bypass permissions is always offered in the list
// (with its confirmation warning) so a running session can enter it, and is
// part of the Shift+Tab cycle only when started in or currently in it.
// Don't ask is no part of the cycle, and is listed only while it is the mode.
func (c *Chat) modes(current string) chat.Modes {
	out := chat.Modes{Current: current, Key: "(shift+tab to cycle)"}
	for _, m := range described {
		switch m.ID {
		case skipping:
			out.Options = append(out.Options, m)
			if Open(c.Launch.Mode) || current == skipping {
				out.Cycle = append(out.Cycle, m.ID)
			}
			continue
		case "dontAsk":
			if current == m.ID {
				out.Options = append(out.Options, m)
			}
			continue
		}
		out.Options = append(out.Options, m)
		out.Cycle = append(out.Cycle, m.ID)
	}
	return out
}

// SetMode changes the permission mode of the running session to one the
// person picked. Claude Code says which mode it is in afterwards, and that
// is what the window shows.
func (c *Chat) SetMode(id string) error {
	c.mu.Lock()
	offered := slices.ContainsFunc(c.modes(c.mode).Options, func(m chat.Mode) bool { return m.ID == id })
	if offered {
		c.picked, c.skips = id, c.skips || Open(id)
	}
	c.mu.Unlock()
	if !offered {
		return errors.New("Claude Code has no permission mode named " + id)
	}
	return c.write(map[string]any{
		"type": "control_request", "request_id": modeRequest + rand.Text(),
		"request": map[string]string{"subtype": "set_permission_mode", "mode": id},
	})
}

// moded takes in the permission mode Claude Code says it is in, which it
// repeats at the start of every turn. As in its terminal, a change to
// bypassPermissions that the person made says yes to what waits. Nothing else
// does: what Claude Code asks in that mode, it asks because of a rule of the
// person's or a safety check, and only they answer it.
func (c *Chat) moded(mode string) {
	if mode == "" {
		return
	}
	c.mu.Lock()
	changed := c.mode != mode
	bypassed := changed && mode == skipping && c.picked == skipping
	if mode == c.picked {
		c.picked = ""
	}
	c.mode = mode
	modes := c.modes(mode)
	// An unattended session runs in a mode of its own, whatever it is started in.
	if again := Again(modes); !c.Launch.Unattended && (!Open(again) || c.skips) {
		c.kept.Mode = again
	}
	kept := c.kept
	var pending []struct {
		key string
		req request
	}
	if bypassed {
		for _, key := range slices.Sorted(maps.Keys(c.asks)) {
			req := c.asks[key]
			if req.held {
				continue
			}
			pending = append(pending, struct {
				key string
				req request
			}{key: key, req: req})
			delete(c.asks, key)
		}
	}
	c.mu.Unlock()
	if changed {
		chat.PublishModes(c.to, modes)
		chat.PublishSettings(c.to, kept)
	}
	settled := false
	for _, p := range pending {
		err := c.write(map[string]any{"type": "control_response", "response": map[string]any{
			"subtype": "success", "request_id": p.req.id,
			"response": map[string]any{"behavior": "allow", "updatedInput": p.req.input},
		}})
		if err != nil {
			c.mu.Lock()
			c.asks[p.key] = p.req
			c.mu.Unlock()
			continue
		}
		c.settle(p.key, "Allowed (Bypass permissions)")
		settled = true
	}
	if settled {
		c.resume()
	}
}

// modeAnswer reads what Claude Code answered to a change of mode. A refusal
// is told in its own words, and the mode shown stays the one it is in.
func (c *Chat) modeAnswer(id string, ok bool, raw json.RawMessage, problem string) {
	if !ok {
		c.mu.Lock()
		c.picked = ""
		c.mu.Unlock()
		text := "Claude Code did not change the permission mode."
		if problem = strings.TrimSpace(problem); problem != "" {
			text = "Claude Code did not change the permission mode: " + problem
		}
		c.to.Put(chat.Item{ID: "notice:" + id, Kind: chat.KindNotice, Text: text, Warn: true, Done: true})
		return
	}
	var answer struct{ Mode string }
	if json.Unmarshal(raw, &answer) == nil {
		c.moded(answer.Mode)
	}
}
