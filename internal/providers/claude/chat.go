package claude

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/AMohamed0/relay/internal/backstage"
	"github.com/AMohamed0/relay/internal/chat"
	"github.com/AMohamed0/relay/internal/events"
	"github.com/AMohamed0/relay/internal/usage"
)

// Chat runs Claude Code without its screen and reports the conversation as
// chat items. Claude Code is started in its print mode with JSON on both
// sides: each line it writes is one message, and each line it reads is a
// message from the person or an answer to something it asked.
//
// The messages were recorded from Claude Code 2.1.346 and 2.1.347. Anthropic
// documents them through its SDKs, so the recordings in testdata are what
// this code is held to.
type Chat struct {
	Launch Launch
	// Dir is the folder Claude Code runs in.
	Dir string
	// Env is the environment it runs with. Nil means Relay's own.
	Env []string
	// Home is the person's home folder, where Claude Code keeps its history.
	Home string
	// Now is the clock. Nil means time.Now.
	Now func() time.Time
	// Terminal lets the session run Claude Code's own program, hidden, for
	// the commands only it has. Without it nobody is there to answer one.
	Terminal bool
	// Menu is what that program was last known to list.
	Menu chat.Menu

	// beside runs the commands about the person's settings, and turns those
	// about the conversation, one at a time: turn is the one that waits for
	// the conversation, or has it.
	beside, turns *backstage.Stage
	turn          *turn
	// part lets the running Claude Code go.
	part func()
	// going is true from when a turn begins until its result.
	going bool
	// aside is the command that was last run beside the conversation, and
	// reload means the person chose something in it that Claude Code only
	// takes in when it is told to.
	aside  string
	reload bool
	// allows are the rules the person said yes to for this session only.
	allows []string

	to chat.Sink

	mu    sync.Mutex
	stdin io.Writer
	// commands is replaced when Claude Code loads or reloads its skills.
	commands []chat.SlashCommand
	// pickers are read and changed only by the reader of Claude Code's output.
	pickers map[string][]chat.Choice
	// session settings reported by the running program, and its skill names.
	settings settings
	// answering is the model the last reply came from.
	answering string
	// usageAsked is when the session last asked for every limit.
	usageAsked time.Time
	// soFar is what the program last said the whole conversation used.
	// unsure is set while a carried-on conversation's earlier use is not
	// known yet.
	soFar      events.Tally
	unsure     bool
	skills     []string
	agents     []string
	agentInfos []agentInfo
	// asks are the requests Claude Code waits on, by the ask item's ID.
	asks map[string]request
	// streamed marks the replies whose text arrived piece by piece, so the
	// whole reply that follows is not shown a second time.
	streamed map[string]bool
	// block is the item each piece of the reply being written belongs to.
	block map[int]string
	reply string
	// shown are the ask items still waiting, and steps the tool items, each
	// kept so that its outcome can be added to it.
	shown    map[string]chat.Item
	steps    map[string]chat.Item
	userText map[string]string
	// stopping means the person asked for the turn to stop.
	stopping bool
	// resting means Claude Code has ended its last turn and has not begun
	// another. A turn it begins by itself, such as when a background task it
	// started finishes, comes with no message to say so: its reply does.
	resting bool
	// mode is the permission mode Claude Code last said it is in, and picked
	// the one the person asked for that it has not changed to yet.
	mode, picked string
	modeID       string // latest set_permission_mode request
	// kept is what the session is to be started with again. skips means the
	// person picked the mode that skips checks for this session: one Claude
	// Code entered in any other way is not kept.
	kept  chat.Settings
	skips bool
	// running is the context Claude Code runs in. A command the person
	// typed is stopped with it, and shells are those that still run.
	running context.Context
	shells  chat.Shells
	// asides are the side questions asked and answered so far, which each
	// new one is asked with; questions are those still being answered.
	asides    []map[string]string
	questions map[string]string
	// exports are the file names asked for, in the order /export was given.
	exports []string
	// background are the tasks Claude Code runs in the background, and
	// reporting means one of them ended and no turn has begun since to use
	// its outcome.
	background []backgroundTask
	reporting  bool
	// extraDirs are additional working directories added via /add-dir.
	extraDirs []string
	// statusItems configures which footer items are shown around the box.
	statusItems []string
	// live session flags and indicators shown around the box.
	sandbox, fastOn, thinkingOff, remoteAvailable bool
	remoteURL, goal                               string
	// pendingGoal is a goal Claude Code has not confirmed yet. pendingNext
	// means it was typed while an earlier turn still ran, and waits for its own.
	pendingGoal *events.GoalChange
	pendingNext bool
	// compaction is the notice of a compaction under way, turnName names
	// the turn under way, meter is the context-left warning shown by the
	// box, and suggestion the prompt Claude Code suggests next.
	compaction, turnName, meter, suggestion string
	// filled is what fills the context, as Claude Code last told it.
	filled *chat.Context
}

// request is one thing Claude Code asked the person, kept until it is answered.
type request struct {
	id    string
	tool  string
	input json.RawMessage
	// kind is what the session waits for while this is unanswered: an
	// approval or an answer.
	kind string
	// form is the form an MCP server asked for, when the request is one.
	form *chat.Form
	// main says the request came from the main conversation and not from a
	// subagent, and labels how each remembering answer reads.
	main   bool
	labels map[string]string
	// held says the request needs the person whatever the permission mode.
	held      bool
	localEdit bool
	// rules are what Claude Code offered to remember, already limited to
	// this session.
	rules []json.RawMessage
}

func (c *Chat) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

// Run starts Claude Code and returns when it has gone.
func (c *Chat) Run(ctx context.Context, to chat.Sink) error {
	c.to = to
	c.mu.Lock()
	c.running = ctx
	c.kept = chat.Settings{Mode: c.Launch.Mode, Model: c.Launch.Model, Effort: c.Launch.Effort}
	c.skips = Open(c.Launch.Mode)
	c.mu.Unlock()
	c.asks, c.streamed, c.block = map[string]request{}, map[string]bool{}, map[int]string{}
	c.questions = map[string]string{}
	c.shown, c.steps, c.userText = map[string]chat.Item{}, map[string]chat.Item{}, map[string]string{}
	c.extraDirs = slices.Clone(c.Launch.AddDirs)
	launch := c.Launch
	conversation := launch.Resume
	if conversation == "" {
		id, err := newConversation()
		if err != nil {
			return err
		}
		launch.SessionID, conversation = id, id
	} else {
		c.history(conversation)
		if launch.Fork {
			// The copy is a conversation of its own, under a name of its own.
			id, err := newConversation()
			if err != nil {
				return err
			}
			launch.SessionID, conversation = id, id
		}
	}
	c.prepare(conversation)
	if c.beside != nil {
		defer c.beside.Close()
		defer c.turns.Close()
	}
	source := "startup"
	if launch.Resume != "" {
		source = "resume"
	}
	started := func() {
		to.Report(events.Event{Kind: events.SessionStarted, Provider: Provider, Session: conversation, Detail: source, Digest: digest([]byte("start " + conversation + c.now().String()))})
	}
	for {
		began, err := c.serve(ctx, launch, conversation, started)
		if began && c.yielded() && ctx.Err() == nil {
			c.takeOver(ctx.Done(), conversation)
			if ctx.Err() == nil {
				launch, started = c.again(conversation), func() {}
				continue
			}
		}
		if began {
			to.Report(events.Event{Kind: events.SessionEnded, Provider: Provider, Session: conversation, Detail: "exit", Digest: digest([]byte("end " + conversation + c.now().String()))})
		}
		return err
	}
}

// serve runs Claude Code without its screen until it has gone. It reports
// whether it was up at all.
func (c *Chat) serve(ctx context.Context, launch Launch, conversation string, started func()) (bool, error) {
	to := c.to
	argv, err := launch.ChatArgv()
	if err != nil {
		return false, err
	}
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	// Claude Code keeps the files as they were at each message, so that the
	// person can go back to one.
	env := c.Env
	if env == nil {
		env = os.Environ()
	}
	cmd.Dir, cmd.Env, cmd.Stderr = c.Dir, append(slices.Clone(env), checkpoints), os.Stderr
	// Asked to stop, Claude Code is interrupted first so that it ends its turn.
	cmd.Cancel = func() error { return cmd.Process.Signal(os.Interrupt) }
	cmd.WaitDelay = 5 * time.Second
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return false, fmt.Errorf("claude: %w", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return false, fmt.Errorf("claude: %w", err)
	}
	if err := cmd.Start(); err != nil {
		return false, fmt.Errorf("claude: %w", err)
	}
	c.mu.Lock()
	c.stdin, c.going = stdin, false
	c.part = func() {
		// With nothing more to come it goes by itself.
		_ = stdin.Close()
		time.AfterFunc(goTime, func() { _ = cmd.Process.Kill() })
	}
	back := c.turn != nil
	// What was sent while a command had the conversation comes next.
	var held [][]byte
	if c.turn != nil {
		if next := c.turn.next; next != "" {
			go c.takeTurn(next)
		}
		held, c.turn = c.turn.held, nil
	}
	fast, still, boxed := c.fastOn, c.thinkingOff, c.sandbox
	c.mu.Unlock()
	// Ask the running program for its commands before the first turn. This
	// control request does not send a prompt or start a second Claude process.
	if err := c.write(map[string]any{
		"type": "control_request", "request_id": commandRequest,
		"request": map[string]any{
			"subtype":                "initialize",
			"promptSuggestions":      true,
			"agentProgressSummaries": true,
			"forwardSubagentText":    true,
			"perTaskStopAffordance":  true,
		},
	}); err != nil {
		stdin.Close()
		_ = cmd.Wait()
		return false, fmt.Errorf("claude: initialize: %w", err)
	}
	// Initialize lists model choices, but only get_settings reports what
	// the CLI actually selected, including the person's own defaults.
	_ = c.requestSettings()
	if launch.Resume != "" {
		// What the conversation used before is asked now, so that it is not
		// taken for part of the next turn.
		c.mu.Lock()
		c.unsure = true
		c.mu.Unlock()
		c.askUsage()
		c.askContext()
	}
	started()
	for name, on := range map[string]bool{"fast": fast, "sandbox": boxed} {
		if on && c.pickers != nil {
			_ = c.changeControl(name, "on")
		}
	}
	if still {
		_ = c.changeControl("thinking", "off")
	}
	for _, line := range held {
		_ = c.send(line)
	}
	// It reads its first message as soon as it runs, so it is at rest now.
	c.mu.Lock()
	c.resting = !slices.ContainsFunc(held, func(line []byte) bool { return bytes.Contains(line, []byte(`"type":"user"`)) })
	resting := c.resting
	c.mu.Unlock()
	switch {
	case !resting:
		to.State(chat.State{Status: chat.StatusWorking})
	case back:
		to.State(chat.State{Status: chat.StatusDone})
	default:
		to.State(chat.State{Status: chat.StatusIdle})
	}
	c.moded(named(launch.Mode))

	lines := bufio.NewReader(stdout)
	for {
		line, err := lines.ReadBytes('\n')
		if len(line) > 1 {
			c.read(conversation, line)
		}
		if err != nil {
			break
		}
	}
	gone := cmd.Wait()
	c.mu.Lock()
	c.stdin = nil
	c.mu.Unlock()
	if ctx.Err() != nil {
		// It was asked to stop, so how it left is no failure.
		gone = nil
	}
	if !c.yielded() {
		c.shells.End()
	}
	return true, gone
}

// write sends Claude Code one line.
func (c *Chat) write(v any) error {
	line, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return c.send(line)
}

func (c *Chat) send(line []byte) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.sendLocked(line)
}

func (c *Chat) sendLocked(line []byte) error {
	if c.stdin == nil {
		if c.turn != nil && c.turn.begun {
			// It is given to Claude Code when the command is over.
			c.turn.held = append(c.turn.held, line)
			return nil
		}
		return errors.New("Claude Code is not running")
	}
	_, err := c.stdin.Write(append(line, '\n'))
	return err
}

// Send gives Claude Code a message from the person. A message sent during a
// turn waits its turn inside Claude Code.
//
// A message is never a command. Claude Code runs a message that starts with a
// slash as one of its commands, so such a message is marked as written
// outside Claude Code, which makes it read as plain text. That holds for
// what Relay sends by itself too: a handoff's text can never turn into a
// command or expand a file reference. Commands go through Slash, and only
// when the person picks one. SendDraft carries explicit file and agent references.
func (c *Chat) Send(text string) error {
	if strings.TrimSpace(text) == "" {
		return errors.New("write a message first")
	}
	trimmed := strings.TrimSpace(text)
	if strings.HasPrefix(trimmed, "/") {
		return c.say(text, true)
	}
	// Let explicitly typed @agent-<name> references resolve when every "@" in
	// the message is a valid advertised/local agent mention and not a file.
	if strings.Contains(text, "@") {
		return c.say(text, !c.onlyAgentMentions(text))
	}
	return c.say(text, false)
}

// onlyAgentMentions reports whether every @-token in text is an @agent-<name>
// reference to a known agent whose token does not collide with a workspace path.
func (c *Chat) onlyAgentMentions(text string) bool {
	c.mu.Lock()
	agents := slices.Clone(c.agents)
	dir := c.Dir
	c.mu.Unlock()
	if len(agents) == 0 {
		return false
	}
	found := false
	for field := range strings.FieldsSeq(text) {
		if !strings.Contains(field, "@") {
			continue
		}
		if !strings.HasPrefix(field, "@agent-") {
			return false
		}
		name := strings.TrimRight(strings.TrimPrefix(field, "@agent-"), ".,!?;:)")
		if !slices.Contains(agents, name) {
			return false
		}
		if dir != "" {
			if _, err := os.Lstat(filepath.Join(dir, "agent-"+name)); !os.IsNotExist(err) {
				return false
			}
		}
		found = true
	}
	return found
}

// say writes one user message. plain marks it as text that must not be run
// as a command. Claude Code 2.1.347 takes the mark in its print mode.
func (c *Chat) say(body any, plain bool) error {
	// A suggestion is for the empty box. Once something is sent it is gone.
	c.mu.Lock()
	dropped := c.suggestion != ""
	c.suggestion = ""
	c.mu.Unlock()
	if dropped {
		c.publishAround()
	}
	message := map[string]any{
		"type": "user", "parent_tool_use_id": nil,
		"message": map[string]any{"role": "user", "content": body},
	}
	if plain {
		message["client_composed"] = true
	}
	err := c.write(message)
	if err == nil {
		c.busy()
	}
	return err
}

// Interrupt stops the turn Claude Code is in, and any command of the
// person's own. At rest such a command is all there is to stop.
func (c *Chat) Interrupt() error {
	if c.yielded() {
		return c.turns.Press(chat.Press{Kind: chat.PressClose})
	}
	c.mu.Lock()
	resting := c.resting
	c.mu.Unlock()
	if c.shells.Stop() && resting {
		return nil
	}
	id, err := newConversation()
	if err != nil {
		return err
	}
	c.mu.Lock()
	c.stopping = true
	c.mu.Unlock()
	return c.write(map[string]any{"type": "control_request", "request_id": id, "request": map[string]string{"subtype": "interrupt"}})
}

// Answer gives Claude Code the person's answer to something it asked.
func (c *Chat) Answer(a chat.Command) error {
	c.mu.Lock()
	asked, waiting := c.asks[a.Ask]
	delete(c.asks, a.Ask)
	c.mu.Unlock()
	if !waiting {
		return errors.New("Claude Code is no longer waiting for that answer")
	}
	var response map[string]any
	said := ""
	switch {
	case asked.tool == "elicitation":
		c.mu.Lock()
		shown := c.shown[a.Ask]
		c.mu.Unlock()
		if shown.Ask == nil {
			return errors.New("Claude Code is no longer waiting for that answer")
		}
		var err error
		if response, said, err = elicitAnswer(asked, shown.Ask, a); err != nil {
			c.mu.Lock()
			c.asks[a.Ask] = asked
			c.mu.Unlock()
			return err
		}
	case asked.tool == "AskUserQuestion" && a.Option != optionDeny:
		var input struct {
			Questions []struct {
				Question string `json:"question"`
			} `json:"questions"`
		}
		_ = json.Unmarshal(asked.input, &input)
		answers, told := map[string]string{}, []string{}
		for i, q := range input.Questions {
			picked := strings.Join(a.Answers[strconv.Itoa(i)], ", ")
			if picked == "" {
				picked = strings.TrimSpace(a.Text)
			}
			answers[q.Question] = picked
			told = append(told, picked)
		}
		var updated map[string]any
		_ = json.Unmarshal(asked.input, &updated)
		if updated == nil {
			updated = map[string]any{}
		}
		updated["answers"] = answers
		response, said = map[string]any{"behavior": "allow", "updatedInput": updated}, strings.Join(told, " · ")
	case a.Option == optionAllow:
		response, said = map[string]any{"behavior": "allow", "updatedInput": asked.input}, "Yes"
	case a.Option == optionManual && asked.tool == "ExitPlanMode":
		// The plan is approved and Claude Code goes back to asking before each edit.
		response = map[string]any{"behavior": "allow", "updatedInput": asked.input,
			"updatedPermissions": []map[string]string{{"type": "setMode", "mode": "default", "destination": "session"}}}
		said = "Yes, manually approve edits"
	case a.Option == optionDeny:
		// A no with a reason gives Claude Code the reason, and it goes on.
		// A bare no in the main conversation stops the turn, as in the terminal.
		response, said = map[string]any{"behavior": "deny", "message": "The person said no to this."}, "No"
		if text := strings.TrimSpace(a.Text); text != "" {
			response["message"], said = text, "No: "+text
		} else if asked.main {
			response["interrupt"] = true
			c.mu.Lock()
			c.stopping = true
			c.mu.Unlock()
		}
	default:
		// A yes that also has Claude Code remember what it offered, as it
		// offered it: Claude Code keeps it where it said it would.
		offer, found := asked.remembered(a.Option)
		if found {
			response = map[string]any{"behavior": "allow", "updatedInput": asked.input, "updatedPermissions": []json.RawMessage{offer}}
			c.allowed(offer)
			said = asked.labels[a.Option]
			var to offered
			if json.Unmarshal(offer, &to) == nil && to.Type == "setMode" {
				c.mu.Lock()
				c.modeID, c.picked, c.skips = "", to.Mode, c.skips || Open(to.Mode)
				c.mu.Unlock()
			}
			break
		}
		c.mu.Lock()
		c.asks[a.Ask] = asked
		c.mu.Unlock()
		return errors.New("that is not one of the answers")
	}
	err := c.write(map[string]any{"type": "control_response", "response": map[string]any{
		"subtype": "success", "request_id": asked.id, "response": response,
	}})
	if err != nil {
		c.mu.Lock()
		c.asks[a.Ask] = asked
		c.mu.Unlock()
		return err
	}
	c.settle(a.Ask, said)
	c.resume()
	return nil
}

// settle marks an ask as answered. An ask Claude Code no longer waits on
// stays in the conversation, saying what became of it.
func (c *Chat) settle(ask, said string) {
	c.mu.Lock()
	item, kept := c.shown[ask]
	delete(c.shown, ask)
	c.mu.Unlock()
	if !kept || item.Ask == nil {
		return
	}
	answered := *item.Ask
	answered.Answer = said
	item.Ask, item.Done = &answered, true
	c.to.Put(item)
}

// message is one line Claude Code writes.
type message struct {
	Type      string          `json:"type"`
	Subtype   string          `json:"subtype"`
	UUID      string          `json:"uuid"`
	Parent    string          `json:"parent_tool_use_id"`
	IsReplay  bool            `json:"isReplay"`
	Synthetic bool            `json:"isSynthetic"`
	Meta      bool            `json:"isMeta"`
	Sidechain bool            `json:"isSidechain"`
	Compact   bool            `json:"isCompactSummary"`
	Message   json.RawMessage `json:"message"`
	Event     json.RawMessage `json:"event"`
	// APIMessage names the reply a streamed piece belongs to.
	APIMessage string          `json:"api_message_id"`
	RequestID  string          `json:"request_id"`
	Request    json.RawMessage `json:"request"`
	Response   json.RawMessage `json:"response"`
	Local      *localCommand   `json:"local_command_run"`
	// ToolResult is what a tool returned, in the tool's own shape. The
	// history file spells it toolUseResult.
	ToolResult  json.RawMessage `json:"tool_use_result"`
	ToolResult2 json.RawMessage `json:"toolUseResult"`
	IsError     bool            `json:"is_error"`
	Result      string          `json:"result"`
	Limits      json.RawMessage `json:"rate_limit_info"`
	ToolUseID   string          `json:"tool_use_id"`
}

// content is one block of a message.
type content struct {
	Title     string          `json:"title"`
	Type      string          `json:"type"`
	Text      string          `json:"text"`
	Thinking  string          `json:"thinking"`
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Input     json.RawMessage `json:"input"`
	ToolUseID string          `json:"tool_use_id"`
	Content   json.RawMessage `json:"content"`
	IsError   bool            `json:"is_error"`
}

// read takes in one line from Claude Code.
func (c *Chat) read(conversation string, line []byte) {
	var m message
	if json.Unmarshal(line, &m) != nil {
		return
	}
	switch m.Type {
	case "control_response":
		c.controlResponse(m.Response)
	case "system":
		switch m.Subtype {
		case "commands_changed":
			c.updateCommands(line)
		case "background_tasks_changed":
			c.backgrounded(line)
		case "task_started", "task_progress", "task_updated", "task_notification":
			c.taskEvent(m.Subtype, line)
		case "active_goal":
			c.goalEvent(conversation, line)
		case "compact_boundary":
			c.compacting("", line)
		case "api_retry":
			c.retrying(line)
		case "hook_response":
			c.hooked(line)
		case "init", "status":
			// Claude Code names its permission mode when it starts and
			// whenever the mode changes, and says when it is compacting.
			var said struct {
				Agents []string
				Mode   string  `json:"permissionMode"`
				Status *string `json:"status"`
			}
			if json.Unmarshal(line, &said) == nil {
				if m.Subtype == "init" && m.Parent == "" && said.Agents != nil {
					c.setAgents(said.Agents)
				}
				if m.Subtype == "init" && m.Parent == "" {
					c.mu.Lock()
					c.going = true
					c.mu.Unlock()
					c.woken()
				}
				if m.Parent == "" {
					c.moded(said.Mode)
				}
				if said.Status != nil && *said.Status == "compacting" {
					c.compacting("compacting", line)
				}
			}
		}
	case "user":
		c.user(conversation, m, line, true)
	case "assistant":
		if m.Local != nil && m.Parent == "" {
			c.localCommand(m.UUID, *m.Local)
		} else if m.Parent == "" {
			c.stirred()
		}
		c.answeredBy(m)
		c.assistant(conversation, m, line, true)
	case "stream_event":
		if m.Parent == "" {
			c.stirred()
			c.piece(m)
		}
	case "control_request":
		c.asked(conversation, m, line)
	case "control_cancel_request":
		c.mu.Lock()
		ask := ""
		for id, waiting := range c.asks {
			if waiting.id == m.RequestID {
				ask = id
			}
		}
		delete(c.asks, ask)
		c.mu.Unlock()
		if ask != "" {
			c.settle(ask, "No longer needed")
			c.resume()
		}
	case "active_goal":
		c.goalEvent(conversation, line)
	case "auth_status":
		c.authEvent(line)
	case "prompt_suggestion":
		c.suggested(line)
	case "rate_limit_event":
		c.to.Usage(limits(m.Limits, c.now()))
	case "result":
		c.ended(conversation, m, line)
		if m.Parent == "" {
			c.askUsage()
		}
	}
}

// user takes in a message from the person, or what a tool returned. live is
// false for a line of history, which reports nothing.
func (c *Chat) user(conversation string, m message, line []byte, live bool) {
	var body struct {
		Content json.RawMessage `json:"content"`
	}
	// The summary Claude Code writes when it compacts is filed as a message
	// of the person's too.
	if m.Meta || m.Synthetic || m.Compact || json.Unmarshal(m.Message, &body) != nil {
		return
	}
	var text string
	if json.Unmarshal(body.Content, &text) == nil {
		text = commandText(text)
		if m.Sidechain || !said(text) {
			return
		}
	} else {
		var blocks []content
		if json.Unmarshal(body.Content, &blocks) != nil {
			return
		}
		imageTotal := 0
		for _, b := range blocks {
			if b.Type == "image" {
				imageTotal++
			}
		}
		imageIndex := 0
		var parts []string
		for _, b := range blocks {
			if b.Type == "tool_result" {
				result := m.ToolResult
				if len(result) == 0 {
					result = m.ToolResult2
				}
				c.returned(conversation, b, result, line, live)
			} else if !m.Sidechain && m.Parent == "" {
				if b.Type == "image" {
					imageIndex++
				}
				if shown := displayBlock(b, imageIndex, imageTotal); shown != "" {
					parts = append(parts, shown)
				}
			}
		}
		if len(parts) == 0 {
			return
		}
		text = strings.Join(parts, "\n")
	}
	// Claude Code files a stop as something the person said. In a running
	// turn the end of the turn tells of it.
	if strings.HasPrefix(text, "[Request interrupted by user") {
		if !live {
			c.to.Put(chat.Item{ID: "notice:" + m.UUID, Kind: chat.KindNotice, Text: "Stopped.", Done: true, Parent: m.Parent})
		}
		return
	}
	c.mu.Lock()
	if c.userText == nil {
		c.userText = map[string]string{}
	}
	if m.Parent == "" && m.UUID != "" {
		c.userText["user:"+m.UUID] = text
	}
	c.mu.Unlock()
	c.to.Put(chat.Item{ID: "user:" + m.UUID, Kind: chat.KindUser, Text: text, Done: true, Parent: m.Parent})
	if live {
		c.to.Report(events.Event{Kind: events.PromptSubmitted, Provider: Provider, Session: conversation, Turn: m.UUID, Digest: digest(line)})
		c.busy()
	}
}

// said reports whether a user message is something the person wrote. Claude
// Code files its own notes as user messages too, marked up with these tags.
func said(text string) bool {
	text = strings.TrimSpace(text)
	for _, own := range []string{"<command-", "<local-command-", "<system-reminder>", "<task-notification>", "<bash-"} {
		if strings.HasPrefix(text, own) {
			return false
		}
	}
	return text != ""
}

// assistant takes in a whole reply, or one whole block of it.
func (c *Chat) assistant(conversation string, m message, line []byte, live bool) {
	var body struct {
		ID      string    `json:"id"`
		Model   string    `json:"model"`
		Content []content `json:"content"`
	}
	if json.Unmarshal(m.Message, &body) != nil {
		return
	}
	// Claude Code files this after a turn that was stopped, to keep the two
	// sides in step, and shows it nowhere.
	if body.Model == "<synthetic>" && len(body.Content) == 1 && body.Content[0].Text == "No response requested." {
		return
	}
	c.mu.Lock()
	streamed := c.streamed[body.ID]
	c.mu.Unlock()
	for i, b := range body.Content {
		id := m.UUID + ":" + strconv.Itoa(i)
		switch b.Type {
		case "text":
			if !streamed && strings.TrimSpace(b.Text) != "" {
				c.to.Put(chat.Item{ID: id, Kind: chat.KindText, Text: b.Text, Done: true, Parent: m.Parent})
			}
		case "thinking":
			if !streamed && strings.TrimSpace(b.Thinking) != "" {
				c.to.Put(chat.Item{ID: id, Kind: chat.KindThinking, Text: b.Thinking, Done: true, Parent: m.Parent})
			}
		case "tool_use":
			tool := step(b.Name, b.Input, c.Dir)
			c.mu.Lock()
			c.steps[b.ID] = chat.Item{ID: b.ID, Kind: chat.KindTool, Tool: &tool, Tasks: todos(b.Name, b.Input), Parent: m.Parent}
			item := c.steps[b.ID]
			c.mu.Unlock()
			c.to.Put(item)
			if live {
				c.to.Report(events.Event{Kind: events.ToolStarted, Provider: Provider, Session: conversation, Tool: b.Name, ToolUse: b.ID, Detail: tool.External(), Digest: digest(line)})
			}
		}
	}
}

// piece takes in one piece of a reply as it is written.
func (c *Chat) piece(m message) {
	var e struct {
		Type    string `json:"type"`
		Index   int    `json:"index"`
		Message struct {
			ID string `json:"id"`
		} `json:"message"`
		Block content `json:"content_block"`
		Delta struct {
			Type     string `json:"type"`
			Text     string `json:"text"`
			Thinking string `json:"thinking"`
		} `json:"delta"`
	}
	if json.Unmarshal(m.Event, &e) != nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	switch e.Type {
	case "message_start":
		c.reply, c.block = e.Message.ID, map[int]string{}
	case "content_block_start":
		kind := map[string]string{"text": chat.KindText, "thinking": chat.KindThinking}[e.Block.Type]
		if kind == "" || c.reply == "" {
			return
		}
		id := c.reply + ":" + strconv.Itoa(e.Index)
		c.block[e.Index], c.streamed[c.reply] = id, true
		c.to.Put(chat.Item{ID: id, Kind: kind, Text: e.Block.Text + e.Block.Thinking})
	case "content_block_delta":
		if id := c.block[e.Index]; id != "" {
			c.to.Append(id, e.Delta.Text+e.Delta.Thinking)
		}
	case "content_block_stop":
		id := c.block[e.Index]
		if id == "" {
			return
		}
		delete(c.block, e.Index)
		c.to.Finish(id)
	}
}

// returned takes in what a tool gave back.
func (c *Chat) returned(conversation string, b content, result json.RawMessage, line []byte, live bool) {
	c.mu.Lock()
	item, known := c.steps[b.ToolUseID]
	delete(c.steps, b.ToolUseID)
	c.mu.Unlock()
	if !known || item.Tool == nil {
		return
	}
	tool := *item.Tool
	tool.Status = chat.ToolOK
	if b.IsError {
		tool.Status = chat.ToolFailed
	}
	var text string
	if json.Unmarshal(b.Content, &text) != nil {
		var parts []content
		_ = json.Unmarshal(b.Content, &parts)
		for _, part := range parts {
			text += part.Text
		}
	}
	var shaped struct {
		Stdout *string `json:"stdout"`
		Stderr string  `json:"stderr"`
		Patch  []struct {
			Lines []string `json:"lines"`
		} `json:"structuredPatch"`
	}
	_ = json.Unmarshal(result, &shaped)
	switch {
	case len(shaped.Patch) > 0:
		// The change as it was made, with the lines around it.
		var lines []string
		for i, hunk := range shaped.Patch {
			if i > 0 {
				lines = append(lines, " ⋯")
			}
			lines = append(lines, hunk.Lines...)
		}
		tool.Diff, tool.Added, tool.Removed = strings.Join(lines, "\n"), 0, 0
		for _, l := range lines {
			switch {
			case strings.HasPrefix(l, "+"):
				tool.Added++
			case strings.HasPrefix(l, "-"):
				tool.Removed++
			}
		}
	case b.IsError:
		tool.Output = text
	case shaped.Stdout != nil:
		tool.Output = strings.TrimRight(*shaped.Stdout, "\n")
		if stderr := strings.TrimRight(shaped.Stderr, "\n"); stderr != "" {
			tool.Output = strings.TrimLeft(tool.Output+"\n"+stderr, "\n")
		}
	case tool.Verb == "Read" || tool.Verb == "Edited" || tool.Verb == "Wrote":
		// The file itself is not a result worth showing.
	default:
		tool.Output = text
	}
	item.Tool, item.Done = &tool, true
	c.to.Put(item)
	if live {
		kind := events.ToolFinished
		if b.IsError {
			kind = events.ToolFailed
		}
		c.to.Report(events.Event{Kind: kind, Provider: Provider, Session: conversation, ToolUse: b.ToolUseID, Digest: digest(line)})
	}
}

// asked takes in something Claude Code wants the person to decide.
func (c *Chat) asked(conversation string, m message, line []byte) {
	var r struct {
		Subtype     string            `json:"subtype"`
		Tool        string            `json:"tool_name"`
		Display     string            `json:"display_name"`
		Input       json.RawMessage   `json:"input"`
		Suggestions []json.RawMessage `json:"permission_suggestions"`
		ToolUse     string            `json:"tool_use_id"`
		Agent       string            `json:"agent_id"`
		Title       string            `json:"title"`
		Description string            `json:"description"`
		Why         string            `json:"decision_reason"`
		NoRule      bool              `json:"suppress_always_allow_rule"`
		BlockedPath string            `json:"blocked_path"`
		DefaultNo   bool              `json:"default_to_no"`
		Because     string            `json:"decision_reason_type"`
		Safety      *bool             `json:"classifier_approvable"`
		Person      bool              `json:"requires_user_interaction"`
	}
	if json.Unmarshal(m.Request, &r) != nil {
		return
	}
	if r.Subtype == "elicitation" {
		c.elicited(conversation, m, line)
		return
	}
	if r.Subtype != "can_use_tool" {
		return
	}
	id := "ask:" + m.RequestID
	waiting := request{id: m.RequestID, tool: r.Tool, input: r.Input, main: m.Parent == "" && r.Agent == "", labels: map[string]string{}}
	ask := chat.Ask{Kind: chat.AskPermission}
	state := chat.State{Status: chat.StatusBlocked, Kind: "permission"}
	var input struct {
		Command   string `json:"command"`
		File      string `json:"file_path"`
		Notebook  string `json:"notebook_path"`
		Plan      string `json:"plan"`
		Questions []struct {
			Question string `json:"question"`
			Header   string `json:"header"`
			Many     bool   `json:"multiSelect"`
			Options  []struct {
				Label string `json:"label"`
				Hint  string `json:"description"`
			} `json:"options"`
		} `json:"questions"`
	}
	_ = json.Unmarshal(r.Input, &input)
	switch r.Tool {
	case "AskUserQuestion":
		ask.Kind, ask.Title, state.Kind = chat.AskQuestion, "Has a question", "question"
		for i, q := range input.Questions {
			question := chat.Question{ID: strconv.Itoa(i), Header: q.Header, Text: q.Question, Many: q.Many}
			for _, o := range q.Options {
				question.Options = append(question.Options, chat.Option{ID: o.Label, Label: o.Label, Hint: o.Hint})
			}
			ask.Questions = append(ask.Questions, question)
		}
		ask.Detail = strings.Join(func() (all []string) {
			for _, q := range input.Questions {
				all = append(all, q.Question)
			}
			return
		}(), "\n")
	case "ExitPlanMode":
		ask.Title, ask.Detail = "Has a plan to approve", input.Plan
		ask.Prompt, ask.Reason = "Would you like to proceed?", "Tell Claude Code what to change"
		ask.Options, waiting.rules = planAnswers(r.Suggestions)
	default:
		step := step(r.Tool, r.Input, c.Dir)
		ask.Detail = step.Title
		switch step.Verb {
		case "Ran":
			ask.Title = "Asks before running"
		case "Edited", "Wrote":
			ask.Title = "Asks before changing"
		case "Read":
			ask.Title = "Asks before reading"
		default:
			name := r.Display
			if name == "" {
				name = r.Tool
			}
			ask.Title = "Asks before using " + name
		}
		// The prompt reads as it does in Claude Code's terminal: its own
		// title and what it says about the request, the question, and the
		// answers in its order. What a yes would have it remember is what
		// Claude Code offered, kept where Claude Code said it would keep it.
		ask.Heading, ask.Prompt, ask.Reason = r.Title, "Do you want to proceed?", "Tell Claude Code what to do differently"
		ask.Note = strings.TrimSpace(strings.Join([]string{r.Description, r.Why}, "\n"))
		if step.Diff != "" {
			ask.Diff = step.Diff
		}
		offers := r.Suggestions
		if r.NoRule {
			offers = nil
		}
		ask.Options, waiting.rules = answers(offers)
		if r.BlockedPath == "" && len(waiting.rules) > 0 {
			switch r.Tool {
			case "Edit", "Write":
				waiting.localEdit = workspaceEdit(c.Dir, input.File)
			case "NotebookEdit":
				waiting.localEdit = workspaceEdit(c.Dir, input.Notebook)
			}
		}
		if r.DefaultNo {
			ask.Options[len(ask.Options)-1].Default = true
		}
	}
	if len(ask.Options) > 0 && !slices.ContainsFunc(ask.Options, func(o chat.Option) bool { return o.Default }) {
		ask.Options[0].Default = true
	}
	for _, o := range ask.Options {
		waiting.labels[o.ID] = o.Label
	}
	waiting.kind = state.Kind
	// The person's own ask rules and hooks, and Claude Code's safety checks,
	// ask in every mode, and so do a question and a plan.
	waiting.held = !waiting.main || r.DefaultNo || strings.HasPrefix(r.Tool, "mcp__") || r.Tool == "AskUserQuestion" || r.Tool == "ExitPlanMode" || r.Person || r.Safety != nil ||
		slices.Contains([]string{"rule", "hook", "safetyCheck", "classifier"}, r.Because)
	item := chat.Item{ID: id, Kind: chat.KindAsk, Ask: &ask}
	c.mu.Lock()
	c.asks[id], c.shown[id] = waiting, item
	c.mu.Unlock()
	c.to.Put(item)
	c.to.Report(events.Event{Kind: events.ApprovalRequested, Provider: Provider, Session: conversation, Tool: r.Tool, ToolUse: r.ToolUse, Detail: ask.Detail, Digest: digest(line)})
	c.to.State(state)
}

// ended takes in the end of a turn.
func (c *Chat) ended(conversation string, m message, line []byte) {
	c.mu.Lock()
	stopped := c.stopping
	c.stopping, c.turnName, c.going = false, "", false
	c.mu.Unlock()
	c.askContext()
	c.mu.Lock()
	// Whatever was still waiting or running when the turn ended is over,
	// except what a subagent asks that goes on in the background.
	waiting, running, asks := c.shown, c.steps, c.asks
	c.asks, c.shown, c.steps = map[string]request{}, map[string]chat.Item{}, map[string]chat.Item{}
	for id, asked := range asks {
		if !asked.main && len(c.background) > 0 {
			c.asks[id], c.shown[id] = asked, waiting[id]
			delete(waiting, id)
		}
	}
	c.mu.Unlock()
	for _, item := range waiting {
		answered := *item.Ask
		answered.Answer = "No longer needed"
		item.Ask, item.Done = &answered, true
		c.to.Put(item)
	}
	for _, item := range running {
		tool := *item.Tool
		tool.Status = chat.ToolFailed
		item.Tool, item.Done = &tool, true
		c.to.Put(item)
	}
	failed := m.IsError || (m.Subtype != "" && m.Subtype != "success")
	used, before := c.turnSpent(line)
	spent := func(e events.Event) events.Event {
		e.InputTokens, e.OutputTokens, e.CostUSD, e.Before = used.InputTokens, used.OutputTokens, used.CostUSD, before
		return e
	}
	switch {
	case stopped:
		c.to.Put(chat.Item{ID: "notice:" + m.UUID, Kind: chat.KindNotice, Text: "Stopped.", Done: true})
		c.to.Report(spent(events.Event{Kind: events.Interrupted, Provider: Provider, Session: conversation, Detail: "stopped by the person", Digest: digest(line)}))
	case failed:
		text := strings.TrimSpace(m.Result)
		if text == "" {
			text = "Claude Code could not finish this turn."
		}
		c.to.Put(chat.Item{ID: "notice:" + m.UUID, Kind: chat.KindNotice, Text: text, Warn: true, Done: true})
		c.to.Report(spent(events.Event{Kind: events.TurnFailed, Provider: Provider, Session: conversation, Turn: m.UUID, Detail: text, Digest: digest(line)}))
		if strings.Contains(text, "/login") {
			c.to.State(chat.State{Status: chat.StatusError, Kind: "auth", Message: "Claude Code is signed out. Run claude in Terminal, sign in, then send your message again."})
			return
		}
	default:
		c.to.Report(spent(events.Event{Kind: events.TurnEnded, Provider: Provider, Session: conversation, Turn: m.UUID, Result: m.Result, Digest: digest(line)}))
	}
	c.mu.Lock()
	c.resting = true
	if !c.pendingNext {
		c.pendingGoal = nil
	}
	c.pendingNext = false
	c.mu.Unlock()
	c.resume()
}

// resume says what Claude Code is doing now: waiting, as long as anything it
// asked is unanswered, and otherwise at rest or working. A subagent can ask
// while the conversation itself is at rest, and a command the person typed
// is work too, which they can stop.
func (c *Chat) resume() {
	c.mu.Lock()
	resting, kind := c.resting, ""
	for _, asked := range c.asks {
		// An approval and a question waiting together count as an approval.
		if kind != chat.AskPermission {
			kind = asked.kind
		}
	}
	c.mu.Unlock()
	switch {
	case kind != "":
		c.to.State(chat.State{Status: chat.StatusBlocked, Kind: kind})
	case resting && !c.shells.Running():
		c.rest()
	default:
		c.to.State(chat.State{Status: chat.StatusWorking})
	}
}

// rest says a turn is done, and whether something it started still runs. A
// task that ended during the turn may be about to begin another, so the
// host is told of it as running first and then as over.
func (c *Chat) rest() {
	c.mu.Lock()
	running, reporting := len(c.background) > 0, c.reporting
	c.mu.Unlock()
	if running || reporting {
		c.to.State(chat.State{Status: chat.StatusDone, Background: true})
	}
	if !running {
		c.to.State(chat.State{Status: chat.StatusDone})
	}
}

// woken says Claude Code has begun the turn it takes by itself once a
// background task has ended. It names its mode at the start of every turn,
// before it replies.
func (c *Chat) woken() {
	c.mu.Lock()
	own := c.resting && c.reporting
	c.reporting = false
	c.mu.Unlock()
	if own {
		c.busy()
	}
}

// busy says Claude Code is in a turn.
func (c *Chat) busy() {
	c.mu.Lock()
	c.resting = false
	c.mu.Unlock()
	c.resume()
}

// stirred says Claude Code is in a turn when it replies while at rest: a
// turn it began by itself. A reply within a turn changes nothing, so a turn
// that waits for the person stays waiting.
func (c *Chat) stirred() {
	c.mu.Lock()
	was := c.resting
	c.resting = false
	c.mu.Unlock()
	if was {
		c.resume()
	}
}

// todos reads the list Claude Code keeps of what it means to do, from the
// tool call that sets it. Any other call has none.
func todos(name string, raw json.RawMessage) []chat.Task {
	if name != "TodoWrite" {
		return nil
	}
	var input struct {
		Todos []struct{ Content, Status string } `json:"todos"`
	}
	_ = json.Unmarshal(raw, &input)
	var list []chat.Task
	for _, todo := range input.Todos {
		state := map[string]string{"completed": chat.TaskDone, "in_progress": chat.TaskActive}[todo.Status]
		if state == "" {
			state = chat.TaskPending
		}
		list = append(list, chat.Task{Text: todo.Content, State: state})
	}
	return list
}

// step says how a tool call is shown.
func step(name string, raw json.RawMessage, dir string) chat.Tool {
	var input struct {
		Command      string `json:"command"`
		File         string `json:"file_path"`
		Notebook     string `json:"notebook_path"`
		Old          string `json:"old_string"`
		New          string `json:"new_string"`
		Content      string `json:"content"`
		Pattern      string `json:"pattern"`
		URL          string `json:"url"`
		Query        string `json:"query"`
		Description  string `json:"description"`
		SubagentType string `json:"subagent_type"`
		Edits        []struct {
			Old string `json:"old_string"`
			New string `json:"new_string"`
		} `json:"edits"`
	}
	_ = json.Unmarshal(raw, &input)
	file := input.File
	if file == "" {
		file = input.Notebook
	}
	if inside, err := filepath.Rel(dir, file); err == nil && dir != "" && file != "" && !strings.HasPrefix(inside, "..") {
		file = inside
	}
	tool := chat.Tool{Status: chat.ToolRunning}
	switch name {
	case "TodoWrite":
		// Claude Code's list of what it means to do. The list itself is read by todos.
		tool.Verb = "Update Todos"
	case "Bash":
		tool.Verb, tool.Title = "Ran", input.Command
	case "Edit", "MultiEdit", "NotebookEdit":
		tool.Verb, tool.Title = "Edited", file
		edits := input.Edits
		if input.Old != "" || input.New != "" {
			edits = append(edits, struct {
				Old string `json:"old_string"`
				New string `json:"new_string"`
			}{input.Old, input.New})
		}
		var lines []string
		for _, edit := range edits {
			for _, l := range split(edit.Old) {
				lines = append(lines, "-"+l)
				tool.Removed++
			}
			for _, l := range split(edit.New) {
				lines = append(lines, "+"+l)
				tool.Added++
			}
		}
		tool.Diff = strings.Join(lines, "\n")
	case "Write":
		tool.Verb, tool.Title = "Wrote", file
		lines := split(input.Content)
		tool.Added = len(lines)
		if len(lines) > writeShown {
			lines = append(lines[:writeShown], fmt.Sprintf("⋯ %d more lines", len(lines)-writeShown))
		}
		for i, l := range lines {
			lines[i] = "+" + l
		}
		tool.Diff = strings.Join(lines, "\n")
	case "Read":
		tool.Verb, tool.Title = "Read", file
	case "Grep", "Glob":
		tool.Verb, tool.Title = "Searched", input.Pattern
	case "WebSearch":
		tool.Verb, tool.Title = "Searched", input.Query
	case "WebFetch":
		tool.Verb, tool.Title = "Fetched", input.URL
	case "Task", "Agent":
		tool.Verb, tool.Title, tool.AgentType = "Delegated", input.Description, input.SubagentType
	default:
		tool.Verb, tool.Title = "Used", strings.ReplaceAll(strings.TrimPrefix(name, "mcp__"), "__", ": ")
	}
	return tool
}

// writeShown is how many lines of a new file are shown.
const writeShown = 200

// split cuts text into lines, without a last empty one.
func split(text string) []string {
	if text == "" {
		return nil
	}
	return strings.Split(strings.TrimRight(text, "\n"), "\n")
}

// limits reads the subscription limits Claude Code reports after a reply.
// Each window says how much of it is used, as a part of one.
func limits(raw json.RawMessage, read time.Time) []usage.Reading {
	type window struct {
		Used   *float64 `json:"utilization"`
		Resets float64  `json:"resetsAt"`
	}
	var info struct {
		Windows struct {
			FiveHour *window `json:"five_hour"`
			SevenDay *window `json:"seven_day"`
		} `json:"unifiedWindows"`
	}
	if json.Unmarshal(raw, &info) != nil {
		return nil
	}
	var readings []usage.Reading
	for _, limit := range []struct {
		key, label string
		*window
	}{{usage.FiveHour, "5 hours", info.Windows.FiveHour}, {usage.Week, "Week", info.Windows.SevenDay}} {
		if limit.window == nil || limit.Used == nil || *limit.Used < 0 || *limit.Used > 1 {
			continue
		}
		r := usage.Reading{Provider: Provider, Account: usage.LocalAccount, Key: limit.key, Label: limit.label,
			Left: 100 - *limit.Used*100, Verified: true, Read: read}
		if limit.Resets > 0 {
			r.Reset = time.UnixMilli(int64(limit.Resets * 1000))
		}
		readings = append(readings, r)
	}
	return readings
}

// history shows the earlier part of a conversation that is being carried
// on, from the file Claude Code keeps of it. Claude Code calls that file's
// form its own, so a line that cannot be read is skipped, and a file that
// cannot be found shows nothing.
func (c *Chat) history(conversation string) { c.replay(conversation, 0) }

// replay shows what a conversation's file holds from a place in it on. It
// reports whether that was anything.
func (c *Chat) replay(conversation string, from int64) bool {
	file, err := os.Open(c.transcript(conversation))
	if err != nil {
		return false
	}
	defer file.Close()
	if _, err := file.Seek(from, io.SeekStart); err != nil {
		return false
	}
	shown := false
	lines := bufio.NewReader(file)
	for {
		line, err := lines.ReadBytes('\n')
		if strings.Contains(string(line[:min(len(line), 4096)]), `"type":"`) {
			var m message
			if json.Unmarshal(line, &m) == nil {
				switch m.Type {
				case "user":
					c.user(conversation, m, line, false)
				case "assistant":
					shown = true
					c.assistant(conversation, m, line, false)
				case "system":
					if m.Subtype == "local_command" && !m.Sidechain && !m.Meta {
						shown = c.localOutput(m.UUID, line) || shown
					}
				}
			}
		}
		if err != nil {
			break
		}
	}
	// A step with no result was cut short. How it ended is not known.
	c.mu.Lock()
	open := c.steps
	c.steps = map[string]chat.Item{}
	c.mu.Unlock()
	for _, item := range open {
		tool := *item.Tool
		tool.Status = ""
		item.Tool, item.Done = &tool, true
		c.to.Put(item)
	}
	return shown
}

func digest(line []byte) string {
	sum := sha256.Sum256(line)
	return hex.EncodeToString(sum[:])
}

// newConversation returns a random UUID, the form Claude Code names
// conversations in.
func newConversation() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("claude: %w", err)
	}
	b[6], b[8] = b[6]&0x0f|0x40, b[8]&0x3f|0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16]), nil
}
