package codex

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/AMohamed0/relay/internal/chat"
	"github.com/AMohamed0/relay/internal/usage"
)

// fullAccess is the one sandbox in which Codex asks for nothing and is held
// to nothing. Relay starts a session in it only when the person picked it
// for that session, and never by itself.
const fullAccess = "danger-full-access"

// Open reports whether a sandbox removes Codex's own limits.
func Open(sandbox string) bool { return sandbox == fullAccess }

// preset is one row of Codex's /permissions list: a permission profile, when
// Codex asks, and who answers.
type preset struct {
	chat.Mode
	profile, approval, reviewer string
	// sandbox is the kind of sandbox policy Codex reports for the profile.
	sandbox string
}

// presets are the rows of the list Codex's terminal titles "Update Model
// Permissions", in its order and its words. A preset's ID is the sandbox a
// session is started in, where it has one.
var presets = []preset{
	{chat.Mode{ID: "workspace-write", Label: "Ask for approval", Description: "Read and edit workspace files and run commands, with approval required for internet access or edits outside the workspace"},
		":workspace", "on-request", "user", "workspaceWrite"},
	{chat.Mode{ID: "auto-review", Label: "Approve for me", Description: "Only ask for actions detected as potentially unsafe"},
		":workspace", "on-request", "auto_review", "workspaceWrite"},
	{chat.Mode{ID: fullAccess, Label: "Full Access", Description: "Use with caution: Codex can edit files outside this workspace and access the internet without approval", Open: true, Confirm: &chat.Confirm{
		Title: "Enable full access?",
		Body: "When Codex runs with full access, it can edit any file on your computer and run commands with network, without your approval. " +
			"This also allows pending and later command, file and network requests in the current turn. " +
			"Exercise caution when enabling full access. This significantly increases the risk of data loss, leaks, or unexpected behavior.",
		Accept: "Yes, continue anyway", Cancel: "Cancel",
	}}, ":danger-full-access", "never", "user", "dangerFullAccess"},
	{chat.Mode{ID: "read-only", Label: "Read Only", Description: "Read workspace files, with approval required for edits or internet access"},
		":read-only", "on-request", "user", "readOnly"},
}

// LaunchModes are the sandboxes a session can be started in, mildest first,
// under the names Codex's permissions list gives them.
func LaunchModes() []chat.Mode {
	var out []chat.Mode
	for _, id := range []string{"read-only", "workspace-write", fullAccess} {
		for _, one := range presets {
			if one.ID == id {
				out = append(out, one.Mode)
			}
		}
	}
	return out
}

// Again is the sandbox that starts a session with the permissions shown for
// it. "Approve for me" has none of its own: Codex keeps who reviews with the
// thread, and gives it back when the thread is carried on.
func Again(shown chat.Modes) string {
	for _, one := range presets {
		if one.ID == shown.Current && one.sandbox == "workspaceWrite" {
			return "workspace-write"
		}
		if one.ID == shown.Current {
			return one.ID
		}
	}
	return sandboxes[0]
}

// approval is when Codex asks the person, for a session started in a sandbox.
func approval(sandbox string) string {
	if Open(sandbox) {
		return "never"
	}
	return "on-request"
}

// permitted is what Codex says a thread may do: its sandbox and who reviews.
type permitted struct {
	Sandbox  struct{ Type string } `json:"sandbox"`
	Policy   struct{ Type string } `json:"sandboxPolicy"`
	Reviewer string                `json:"approvalsReviewer"`
}

// preset names the row of the list that what Codex reports comes to.
func (p permitted) preset() string {
	kind := p.Policy.Type
	if kind == "" {
		kind = p.Sandbox.Type
	}
	for _, one := range presets {
		if one.sandbox == kind && (one.reviewer == p.Reviewer || one.sandbox != "workspaceWrite") {
			return one.ID
		}
	}
	return ""
}

// allowed takes in what Codex says the thread may do, and tells the window.
func (c *Chat) allowed(raw json.RawMessage) {
	var p permitted
	if json.Unmarshal(raw, &p) != nil {
		return
	}
	id := p.preset()
	c.mu.Lock()
	if id != "" {
		c.permission = id
		if !Open(id) {
			c.fullTurn = ""
		}
	}
	c.mu.Unlock()
	c.publishModes()
	c.keep()
}

// keep passes on what the session is to be started with again.
func (c *Chat) keep() {
	c.mu.Lock()
	if again := Again(chat.Modes{Current: c.permission}); c.permission != "" && (!Open(again) || c.picked) {
		c.kept.Mode = again
	}
	kept := c.kept
	c.mu.Unlock()
	chat.PublishSettings(c.to, kept)
}

// effectiveLocked is what the current turn can do. Codex applies thread
// settings to subsequent turns, even if it reports them immediately.
func (c *Chat) effectiveLocked() string {
	if c.turn != "" && c.turnPermission != "" && c.fullTurn != c.turn {
		return c.turnPermission
	}
	return c.permission
}

// Only the reviewer can be changed live. Full Access has a separate
// confirmation for requests still coming from the old sandbox.
func needsStop(from string, to preset) bool {
	return from != "" && !Open(to.ID) && Again(chat.Modes{Current: from}) != Again(chat.Modes{Current: to.ID})
}

// publishModes tells the window the permissions Codex runs with and the rows
// of its list. Shift+Tab in Codex's terminal steps between its default mode
// and plan mode, and changes no permission.
func (c *Chat) publishModes() {
	c.mu.Lock()
	out := chat.Modes{Current: c.effectiveLocked(), Title: "Update Model Permissions", Cycle: []string{"default", "plan"}, At: "default", Key: "(⇧tab to cycle)"}
	if c.commands.mode == "plan" {
		out.At, out.AtLabel = "plan", "Plan mode"
	}
	for _, one := range presets {
		if one.reviewer == "auto_review" && !c.reviews {
			continue
		}
		m := one.Mode
		if c.turn != "" && needsStop(out.Current, one) {
			m.Confirm = &chat.Confirm{
				Title:  "Stop this turn and switch to " + m.Label + "?",
				Body:   "Codex needs a new turn to change the sandbox. Your conversation and completed changes stay here. Send a message to continue.",
				Accept: "Stop and switch", Cancel: "Cancel",
			}
		}
		if c.turn != "" && c.permission != out.Current && one.ID == c.permission {
			out.AtLabel = "Next turn: " + one.Label
		}
		out.Options = append(out.Options, m)
	}
	c.mu.Unlock()
	if out.Current == "" {
		c.publishAround()
		return
	}
	chat.PublishModes(c.to, out)
	// The /permissions command shows which row is the current one.
	c.publishCommands()
	c.publishAround()
}

// SetMode changes what Codex may do in the running thread to a row the
// person picked, or steps between its default mode and plan mode. Codex
// says what it runs with afterwards, and that is what the window shows.
func (c *Chat) SetMode(id string) error {
	c.mu.Lock()
	s, thread, ready, reviews := c.commands, c.thread, c.ready && c.stdin != nil, c.reviews
	c.mu.Unlock()
	if ready && (id == "plan" || id == "default") {
		return c.updateSetting(id, "", s, thread)
	}
	at := slices.IndexFunc(presets, func(one preset) bool { return one.ID == id })
	switch {
	case !ready:
		return errors.New("wait for Codex to finish opening this thread")
	case at < 0, presets[at].reviewer == "auto_review" && !reviews:
		return errors.New("Codex has no permissions named " + id)
	}
	one := presets[at]
	c.mu.Lock()
	// A later choice revokes the running turn's grant immediately, even
	// if Codex has yet to acknowledge an earlier switch.
	c.picked = c.picked || Open(one.ID)
	c.modeChange++
	change, turn, from := c.modeChange, c.turn, c.effectiveLocked()
	c.fullTurn = ""
	c.mu.Unlock()
	params := map[string]any{"threadId": thread, "permissions": one.profile, "approvalPolicy": one.approval, "approvalsReviewer": one.reviewer}
	return c.call("thread/settings/update", params, func(_ json.RawMessage, no *refusal) {
		c.mu.Lock()
		if change != c.modeChange || thread != c.thread {
			c.mu.Unlock()
			return
		}
		if no != nil {
			c.mu.Unlock()
			c.publishModes()
			c.notice("", "Codex did not change its permissions: "+no.Message)
			return
		}
		c.permission = one.ID
		live := turn != "" && turn == c.turn && !c.stopping
		stop := live && needsStop(from, one)
		review := live && !stop && (c.reviewerPending || (from == "auto-review") != (one.ID == "auto-review"))
		if review {
			c.reviewerPending = true
		}
		if live && Open(one.ID) {
			c.fullTurn = turn
		}
		c.mu.Unlock()
		c.keep()
		if live && Open(one.ID) {
			c.approvePending()
		}
		c.publishModes()
		if stop {
			// Only stop the turn named in the confirmation. No message or
			// command is replayed, even if the previous step was interrupted.
			if err := c.interruptTurn(thread, turn, one.Label); err != nil {
				c.notice("", "Codex could not stop this turn. The new permissions apply on the next turn. "+err.Error())
			}
			return
		}
		if review {
			c.changeReviewer(thread, turn, change, one)
			return
		}
		c.note("", "Permissions updated to "+one.Label, false)
	})
}

// Codex 0.180 supports approvalsReviewer on the running turn. It leaves
// already captured steps and decisions with their original reviewer.
func (c *Chat) changeReviewer(thread, turn string, change int, one preset) {
	params := map[string]string{"threadId": thread, "turnId": turn, "approvalsReviewer": one.reviewer}
	done := func(raw json.RawMessage, no *refusal) {
		var result struct{ Status string }
		applied := no == nil && json.Unmarshal(raw, &result) == nil && result.Status == "applied"
		c.mu.Lock()
		if c.modeChange != change || c.thread != thread || c.turn != turn || c.permission != one.ID {
			c.mu.Unlock()
			return
		}
		c.reviewerPending = false
		if applied && !Open(one.ID) {
			c.turnPermission = one.ID
		}
		c.mu.Unlock()
		c.publishModes()
		if !applied {
			c.notice("", "Codex could not switch reviewers for this turn. The previous reviewer may still handle requests until the next turn.")
			return
		}
		c.note("", "Permissions updated to "+one.Label+". Requests already under review keep their original reviewer.", false)
	}
	if err := c.call("turn/settings/update", params, done); err != nil {
		done(nil, nil)
	}
}

// allowInTurnLocked applies the person's confirmation only to the turn
// they were in. Use the one-off answer Codex offered, never a saved rule.
// Checking and writing under mu keeps a change back from racing the reply.
func (c *Chat) allowInTurnLocked(r request) bool {
	if c.fullTurn == "" || c.turn != c.fullTurn || r.permissionTurn != c.fullTurn ||
		c.thread == "" || r.thread != c.thread || !Open(c.permission) || c.stopping {
		return false
	}
	result, _ := r.answer(chat.Command{Option: optionAllow})
	return result != nil && c.writeLocked(reply{ID: r.id, Result: result}) == nil
}

// approvePending handles requests already visible when Codex confirmed the
// switch. If the reply fails the person can still answer the prompt.
func (c *Chat) approvePending() {
	var settled []string
	c.mu.Lock()
	for _, key := range slices.Sorted(maps.Keys(c.asks)) {
		if c.allowInTurnLocked(c.asks[key]) {
			delete(c.asks, key)
			settled = append(settled, key)
		}
	}
	c.mu.Unlock()
	for _, key := range settled {
		c.settle(key, "Allowed (Full Access)")
	}
	if len(settled) > 0 {
		c.resume()
	}
}

// reviewing asks Codex whether it can review approvals itself, which is
// what the "Approve for me" row needs.
func (c *Chat) reviewing() {
	_ = c.lookup("experimentalFeature/list", map[string]any{}, func(raw json.RawMessage, no *refusal) {
		var list struct {
			Data []struct {
				Name    string
				Enabled bool
			}
		}
		if no != nil || json.Unmarshal(raw, &list) != nil {
			return
		}
		for _, feature := range list.Data {
			if feature.Name == "guardian_approval" && feature.Enabled {
				c.mu.Lock()
				c.reviews = true
				c.mu.Unlock()
				c.publishModes()
			}
		}
	})
}

// baseline is what Codex counts as used before the conversation starts. Its
// terminal leaves it out of the context meter.
const baseline = 12000

// meter words how much of the context is left, as Codex's terminal does:
// a share of what the conversation can use, or the tokens used when the
// size of the window is not known.
func (u tokenUsage) meter() string {
	if u.ModelContextWindow <= baseline {
		if u.Last.TotalTokens <= 0 {
			return "100% context left"
		}
		return compact(u.Last.TotalTokens) + " used"
	}
	return strconv.FormatInt(u.left(), 10) + "% context left"
}

// left is the share of the context that is left, in percent, for a window
// whose size is known.
func (u tokenUsage) left() int64 {
	room := u.ModelContextWindow - baseline
	left := room - max(0, u.Last.TotalTokens-baseline)
	return min(100, max(0, (left*100+room/2)/room))
}

// compact writes a count of tokens the short way: 950, 1.2K, 172K, 1.5M.
func compact(n int64) string {
	switch {
	case n < 1000:
		return strconv.FormatInt(n, 10)
	case n < 10_000:
		return strings.TrimSuffix(strconv.FormatFloat(float64(n)/1000, 'f', 1, 64), ".0") + "K"
	case n < 1_000_000:
		return strconv.FormatInt(n/1000, 10) + "K"
	}
	return strings.TrimSuffix(strconv.FormatFloat(float64(n)/1_000_000, 'f', 1, 64), ".0") + "M"
}

// publishAround tells the window what Codex's terminal shows around its
// box: its placeholder, its configurable status line and title, its goal,
// live background terminals, context meter and key hints.
func (c *Chat) publishAround() {
	c.mu.Lock()
	s := c.commands
	queued := slices.Clone(c.queued)
	goal := c.activeGoal
	tasks := slices.Clone(c.bgTasks)
	var items []string
	for _, key := range c.activeStatusItems() {
		if val := strings.TrimSpace(c.renderStatusValue(key)); val != "" {
			items = append(items, val)
		}
	}
	if mark := c.lasting(); mark != "" {
		items = append(items, mark)
	}
	title := c.buildTitleLocked()
	c.mu.Unlock()
	around := chat.Around{
		Placeholder: "Ask Codex to do anything", Meter: s.usage.meter(),
		Empty: "? for shortcuts", Drafting: "tab to queue message", Working: "esc to interrupt",
		Queue: queued, QueueTitle: "Queued follow-up inputs", Rewind: []string{chat.RewindConversation},
		Items: items, Goal: goal, Title: title, Tasks: tasks,
	}
	around.Context = s.usage.context()
	chat.PublishAround(c.to, around)
}

// context is what fills the context window: Codex's count of its last
// request, whose input includes what was cached and whose output includes
// the thinking. It is nothing until Codex has counted one.
func (u tokenUsage) context() *chat.Context {
	last := u.Last
	if last.TotalTokens <= 0 {
		return nil
	}
	filled := &chat.Context{Used: last.TotalTokens, Parts: chat.Request(last.TotalTokens, last.CachedInputTokens,
		last.InputTokens-last.CachedInputTokens, last.ReasoningOutputTokens, last.OutputTokens-last.ReasoningOutputTokens)}
	if u.ModelContextWindow > baseline {
		filled.Left, filled.Size = u.left(), u.ModelContextWindow
		filled.Note = "Codex leaves its first " + compact(baseline) + " out of the percentage."
	}
	return filled
}

// window words the context window as Codex's status card does: the share
// left, with the tokens used and the size of the window.
func (u tokenUsage) window() string {
	if u.ModelContextWindow <= 0 {
		return u.meter()
	}
	share, _, _ := strings.Cut(u.meter(), " ")
	return share + " left (" + compact(u.Last.TotalTokens) + " used / " + compact(u.ModelContextWindow) + ")"
}

// tilde writes a path the way Codex's terminal does, with the home folder as ~.
func tilde(home, path string) string {
	if inside, err := filepath.Rel(home, path); home != "" && err == nil && filepath.IsLocal(inside) {
		return filepath.Join("~", inside)
	}
	return path
}

// status lays out /status as the card Codex's terminal titles "Session
// status": the model, the folder, what Codex may do, its instruction
// files, the account, the mode, the thread and the context window. The
// account is asked of Codex, and the card is shown without it when Codex
// does not say.
func (c *Chat) status(s commandState, thread string) error {
	c.mu.Lock()
	root, home, permission, threadName, forkedFrom, lims := c.root, c.Home, c.effectiveLocked(), c.threadName, c.forkedFrom, slices.Clone(c.lastLimits)
	c.mu.Unlock()
	allowed := permission
	for _, one := range presets {
		if one.ID != permission {
			continue
		}
		switch one.sandbox {
		case "dangerFullAccess":
			allowed = "Full Access"
		case "readOnly":
			allowed = "Read Only (Ask for approval)"
		default:
			allowed = "Workspace (" + one.Label + ")"
		}
	}
	model := firstText(s.model, "default")
	if s.effort != "" {
		model += " (reasoning " + s.effort + ", summaries auto)"
	}
	sources := "<none>"
	if len(s.sources) > 0 {
		named := make([]string, len(s.sources))
		for i, file := range s.sources {
			named[i] = tilde(home, file)
		}
		sources = strings.Join(named, ", ")
	}
	mode := "Default"
	if s.mode == "plan" {
		mode = "Plan"
	}
	rows := []chat.Row{{Label: "Model:", Value: model}}
	if s.provider != "" {
		rows = append(rows, chat.Row{Label: "Model provider:", Value: s.provider})
	}
	rows = append(rows, chat.Row{Label: "Directory:", Value: tilde(home, root)}, chat.Row{Label: "Permissions:", Value: allowed}, chat.Row{Label: "Agents.md:", Value: sources})
	rest := []chat.Row{{Label: "Collaboration mode:", Value: mode}}
	if threadName != "" {
		rest = append(rest, chat.Row{Label: "Thread name:", Value: threadName})
	}
	rest = append(rest, chat.Row{Label: "Session:", Value: thread})
	if forkedFrom != "" {
		rest = append(rest, chat.Row{Label: "Forked from:", Value: forkedFrom})
	}
	id := "card:status:" + strconv.Itoa(c.next())
	return c.lookup("account/read", map[string]bool{"refreshToken": false}, func(raw json.RawMessage, no *refusal) {
		var read struct {
			Account *struct {
				Type, Email, PlanType string
				Workspace             string `json:"workspaceName"`
			}
		}
		isChatGPT := false
		if no == nil && json.Unmarshal(raw, &read) == nil && read.Account != nil {
			isChatGPT = read.Account.Type == "chatgpt"
			switch account := read.Account; {
			case account.Email != "" && account.PlanType != "":
				rows = append(rows, chat.Row{Label: "Account:", Value: account.Email + " (" + strings.ToUpper(account.PlanType[:1]) + account.PlanType[1:] + ")"})
			case account.Email != "":
				rows = append(rows, chat.Row{Label: "Account:", Value: account.Email})
			case account.Type == "apiKey":
				rows = append(rows, chat.Row{Label: "Account:", Value: "API key configured (run codex login to use ChatGPT)"})
			}
			if read.Account.Workspace != "" {
				rows = append(rows, chat.Row{Label: "ChatGPT workspace:", Value: read.Account.Workspace})
			}
		}
		if !isChatGPT && s.usage.Total.TotalTokens > 0 {
			rest = append(rest, chat.Row{
				Label: "Token usage:",
				Value: fmt.Sprintf("%s total  (%s input + %s output)", compact(s.usage.Total.TotalTokens), compact(s.usage.Total.InputTokens), compact(s.usage.Total.OutputTokens)),
			})
		}
		rest = append(rest, chat.Row{Label: "Context window:", Value: s.usage.window()})
		now := c.now()
		for _, lim := range lims {
			lbl := "Usage limit:"
			switch lim.Key {
			case usage.FiveHour:
				lbl = "5h limit:"
			case usage.Week:
				lbl = "Weekly limit:"
			}
			rest = append(rest, chat.Row{
				Label: lbl,
				Value: fmt.Sprintf("%s %.0f%% left%s", progressBar(lim.Left), lim.Left, formatResetTime(lim.Reset, now)),
			})
		}
		c.to.Put(chat.Item{ID: id, Kind: chat.KindCard, Done: true, AtMs: c.now().UnixMilli(), Card: &chat.Card{
			Title:    "Session status",
			Sections: []chat.Section{{Rows: append(rows, rest...)}},
		}})
	})
}

// next numbers the cards and notes Relay adds to the conversation itself.
func (c *Chat) next() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.notes++
	return c.notes
}

// queueChanged reads Codex's queue of messages for the thread again, and
// tells the window what waits in it.
func (c *Chat) queueChanged() {
	c.mu.Lock()
	thread := c.thread
	c.mu.Unlock()
	_ = c.lookup("thread/queue/list", map[string]string{"threadId": thread}, func(raw json.RawMessage, no *refusal) {
		var list struct {
			Data []struct {
				ID     string
				Client string `json:"clientUserMessageId"`
				Input  []struct{ Type, Text, Name string }
			}
		}
		if no != nil || json.Unmarshal(raw, &list) != nil {
			return
		}
		var queued []chat.Queued
		written := map[string]chat.Draft{}
		c.mu.Lock()
		for _, one := range list.Data {
			var parts []string
			unnamed := map[string]int{}
			for _, piece := range one.Input {
				if piece.Type != "text" && piece.Name == "" {
					unnamed[piece.Type]++
				}
			}
			seen := map[string]int{}
			for _, piece := range one.Input {
				switch {
				case piece.Type == "text" && strings.TrimSpace(piece.Text) != "":
					parts = append(parts, piece.Text)
				case piece.Type != "text" && piece.Name != "":
					parts = append(parts, "["+piece.Name+"]")
				case piece.Type != "text":
					seen[piece.Type]++
					if unnamed[piece.Type] > 1 {
						parts = append(parts, fmt.Sprintf("[%s #%d]", piece.Type, seen[piece.Type]))
					} else {
						parts = append(parts, "["+piece.Type+"]")
					}
				}
			}
			queued = append(queued, chat.Queued{ID: one.ID, Text: chat.Brief(strings.Join(parts, " "))})
			// Codex can hold a message from before this program started. Its
			// text is all there is of that one, with attachments by name.
			draft, known := c.written[one.ID]
			if !known {
				draft, known = c.waiting[one.Client]
				delete(c.waiting, one.Client)
			}
			if !known {
				draft.Text = strings.Join(parts, "\n")
			}
			written[one.ID] = draft
		}
		c.queued, c.written = queued, written
		c.mu.Unlock()
		c.publishAround()
	})
}

// Unqueue takes a message back out of Codex's queue, so that it is never
// sent, and returns it as the person wrote it.
func (c *Chat) Unqueue(id string) (chat.Draft, error) {
	c.mu.Lock()
	thread := c.thread
	draft, known := c.written[id]
	c.mu.Unlock()
	if !known {
		return chat.Draft{}, errors.New("that message is no longer waiting: Codex has taken it")
	}
	return draft, c.call("thread/queue/delete", map[string]string{"threadId": thread, "queuedSubmissionId": id}, func(_ json.RawMessage, no *refusal) {
		if no != nil {
			c.notice("", "Codex did not take the message back: "+no.Message)
		}
	})
}

// Rewind takes the thread back to before a message of the person's, as Esc
// twice does in Codex's terminal: the message and everything after it leave
// the thread. Codex goes back by whole turns, so a message that joined a turn
// is no place to go back to: what came before it in the turn would be
// forgotten too. Codex does not take back what it changed in files.
func (c *Chat) Rewind(item, what string) error {
	c.mu.Lock()
	thread, busy := c.thread, c.turn != ""
	turn, mine := c.began[item]
	c.mu.Unlock()
	switch {
	case what != chat.RewindConversation:
		return errors.New("Codex goes back in the conversation only, and leaves files as they are")
	case !mine:
		return errors.New("pick one of your own messages to go back to")
	case turn == "":
		return errors.New("Codex was already working when you sent this message, and goes back only to before the message that started that work. Pick that one instead")
	case busy:
		return errors.New("wait for this turn to finish, or stop it, before going back")
	}
	return c.call("thread/revert", map[string]string{"threadId": thread, "beforeTurnId": turn}, func(_ json.RawMessage, no *refusal) {
		if no != nil {
			c.notice("", "Codex did not go back: "+no.Message)
			return
		}
		chat.Cut(c.to, item)
	})
}
