package antigravity

import (
	"bufio"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/AMohamed0/relay/internal/backstage"
	"github.com/AMohamed0/relay/internal/chat"
	"github.com/AMohamed0/relay/internal/events"
	"github.com/AMohamed0/relay/internal/models"
)

// Chat runs Antigravity without its screen and reports the conversation as
// chat items. agy is started as an Agent Client Protocol server, where each
// line either way is one JSON-RPC message: Relay asks for a session and sends
// the person's messages as prompts, and agy tells what happens in
// notifications and asks for approvals in requests of its own.
//
// The protocol is described at agentclientprotocol.com. What agy makes of it
// was recorded from Antigravity CLI 1.5.30, and the recordings in testdata
// are what this code is held to.
type Chat struct {
	Launch Launch
	// Dir is the folder agy runs in.
	Dir string
	// Env is the environment it runs with. Nil means Relay's own.
	Env []string
	// Home is the person's home folder, where agy keeps its settings.
	Home string
	// Terminal lets the session run agy's own program, hidden, for the
	// commands only it has. Without it nobody is there to answer one.
	Terminal bool
	// Menu is what that program was last known to list.
	Menu      chat.Menu
	serverPID int
	serverLog string
	// First hands over the message the session was started with, when Relay
	// still keeps it to send once agy is ready. Nil means Relay keeps none.
	First func() string
	// Now is the clock. Nil means time.Now.
	Now func() time.Time

	// stage runs the commands only agy's own program has. It is called
	// without mu held, as it calls back with its own lock held.
	stage *backstage.Stage
	facts atomic.Pointer[facts]

	to chat.Sink

	// mu guards everything below. It is held while one line from agy is
	// taken in and while one thing the person did is carried out, so each
	// sees the conversation whole.
	mu    sync.Mutex
	stdin io.Writer
	// part lets the running agy go. visit is the command that waits for the
	// conversation, or has it, and recall takes in what it left there. resumed
	// is true until agy is ready again after one.
	part    func()
	visit   *visit
	recall  *recall
	resumed bool
	// calls are the requests Relay made that agy has not answered, by their
	// ID, each with what to do with the answer.
	calls map[int]func(result json.RawMessage, failed *problem, line []byte)
	last  int
	// session is agy's ID for the conversation, once there is one.
	session string
	// menu tracks the choices and commands agy advertises for this session.
	menu menu
	// greeted means agy answered the first request. opening means a session
	// was asked for and not given yet, recalling that what agy tells is the
	// earlier part of a conversation being carried on, and ready that the
	// session has the model, thinking level and mode it was launched with.
	greeted, opening, recalling, ready bool
	// A normal message waits for the current turn. Only an explicit steer
	// may send a second prompt before the first one ends.
	queue  []chat.Draft
	inputs promptCapabilities
	// turn is the prompt agy is working on. Nil means it is at rest.
	turn *turn
	// rest is the state agy was last in with no turn open.
	rest chat.State
	// forked means the conversation to carry on has been copied already.
	forked bool
	// running is the context agy runs in. A command the person typed is
	// stopped with it, and shells are those that still run.
	running context.Context
	shells  chat.Shells
	// turns and items count what was shown, to name each item.
	turns, items int
	// writing is the message or the thinking that is still arriving.
	writing stream
	// steps are the tool calls that have not finished, and asks the
	// approvals agy waits on, by the ask item's ID.
	steps map[string]*call
	asks  map[string]approval
	// denied are the tool calls the person said no to.
	denied map[string]bool
	// broken is why the session cannot go on.
	broken error
	// parity state: auth methods, plan tier, user prompts (for /rewind),
	// artifacts, subagents, background tasks, /btw forks and extra dirs.
	authMethods  []authMethod
	tier         planTier
	userMessages []userMessage
	// point is agy's ID for the message it has just written, the one place a
	// conversation can be cut at. It is empty once anything has followed.
	point          string
	artifacts      []artifactRecord
	subagents      []subagentRecord
	bgTasks        []bgTaskRecord
	btws           map[string]*btwSession
	closedSessions map[string]bool
	extraDirs      []string
	// adds means agy takes folders beside the session's own, in a new session
	// and in a copy of one.
	adds    bool
	sandbox bool
	// skipping auto-approves incoming tool permission requests when the person
	// switched this running session into Skip permissions.
	skipping bool
}

// turn is one prompt and what agy makes of it.
type turn struct {
	logOffset int64
	id        string
	// Each steering prompt has its own reply, all within this turn.
	pending int
	// said is the last message agy wrote in the turn.
	said string
	// stopping means the person asked for the turn to stop.
	stopping bool
	// goal means the turn was started with /goal: agy works until it judges
	// the goal met, and the end of the turn is all it says about it.
	goal events.GoalChange
}

// stream is an item whose text arrives piece by piece.
type stream struct {
	id, kind, message, text string
}

// approval is one request for permission, kept until it is answered.
type approval struct {
	form *chat.Form
	id   json.RawMessage
	tool string
	// allow is agy's allow_once (or allow_always) option ID for tool permission
	// requests that can be auto-approved if the person switches to Skip permissions.
	allow string
	item  chat.Item
	// kept are the answers Relay added, as agy's terminal offers them.
	kept map[string]remembered
}

func (c *Chat) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

// signedOut is what the person is told when agy has no account to work with.
var signedOut = chat.State{Status: chat.StatusError, Kind: "auth", Message: "Antigravity is signed out. Run agy in Terminal, sign in, then send your message again."}

// What the person is told when something they did cannot be carried out.
// The window shows each as it is, so each is written as a sentence.
var (
	errGone     = errors.New("Antigravity is not running")
	errAway     = errors.New("close the command that is open first")
	errAnswered = errors.New("Antigravity is no longer waiting for that answer")
)

// Errors of the protocol that Relay sends or acts on.
const (
	authRequired   = -32000
	methodNotFound = -32601
	invalidParams  = -32602
)

// message is one line agy writes: a request, a notification or an answer.
type message struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
	Result json.RawMessage `json:"result"`
	Error  *problem        `json:"error"`
}

// frame is one line Relay writes.
type frame struct {
	Version string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  any             `json:"params,omitempty"`
	Result  any             `json:"result,omitempty"`
	Error   *problem        `json:"error,omitempty"`
}

// problem is why a request failed.
type problem struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// Run starts agy and returns when it has gone.
func (c *Chat) Run(ctx context.Context, to chat.Sink) error {
	// An absolute program, a mode Relay supports, a conversation ID that is
	// only a name.
	if err := c.Launch.Check(); err != nil {
		return err
	}
	c.prepare(to)
	if c.stage != nil {
		defer c.stage.Close()
	}
	for {
		err := c.serve(ctx, to)
		c.mu.Lock()
		away, session := c.away(), c.session
		c.mu.Unlock()
		if away && ctx.Err() == nil {
			c.takeOver(ctx.Done())
			if ctx.Err() == nil {
				continue
			}
		}
		if session != "" {
			to.Report(events.Event{Kind: events.SessionEnded, Provider: Provider, Session: session, Detail: "exit", Digest: digest([]byte("end " + session + c.now().String()))})
		}
		if ctx.Err() != nil {
			// Relay ended the session, so how agy left is not a failure.
			return nil
		}
		return err
	}
}

// serve runs agy without its screen until it has gone.
func (c *Chat) serve(ctx context.Context, to chat.Sink) error {
	// The mode is set once the session is open. agy has no way to name it
	// here, and the flags it does have are none Relay wants.
	argv := []string{"acp"}
	if c.Launch.Sandbox {
		argv = append(argv, "--sandbox")
	}
	if c.Launch.Agent != "" {
		argv = append(argv, "--agent", c.Launch.Agent)
	}
	for _, dir := range c.Launch.AddDirs {
		argv = append(argv, "--add-dir", dir)
	}
	cmd := exec.CommandContext(ctx, c.Launch.Executable, argv...)
	cmd.Dir, cmd.Env, cmd.Stderr = c.Dir, c.Env, os.Stderr
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return fmt.Errorf("antigravity: %w", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return fmt.Errorf("antigravity: %w", err)
	}
	// Asked to stop, agy is told to end its turn first and then that
	// nothing more is coming, which is how it is told to leave. It is done
	// to one side so that a stuck agy cannot hold up the wait that ends it.
	cmd.Cancel = func() error {
		go func() {
			c.mu.Lock()
			_ = c.stop()
			if c.session != "" {
				_ = c.call("session/close", map[string]string{"sessionId": c.session}, func(json.RawMessage, *problem, []byte) {})
			}
			c.mu.Unlock()
			_ = stdin.Close()
		}()
		return nil
	}
	cmd.WaitDelay = 5 * time.Second
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("antigravity: %w", err)
	}
	c.mu.Lock()
	c.running = ctx
	c.serverPID, c.serverLog = cmd.Process.Pid, ""
	c.part = func() {
		_ = c.call("session/close", map[string]string{"sessionId": c.session}, func(json.RawMessage, *problem, []byte) {})
		_ = stdin.Close()
		time.AfterFunc(goTime, func() { _ = cmd.Process.Kill() })
	}
	c.broken = c.start(to, stdin)
	c.mu.Unlock()

	lines := bufio.NewReader(stdout)
	for {
		c.mu.Lock()
		broken := c.broken
		c.mu.Unlock()
		if broken != nil {
			break
		}
		line, err := lines.ReadBytes('\n')
		if len(line) > 1 {
			c.mu.Lock()
			c.read(line)
			c.mu.Unlock()
		}
		if err != nil {
			break
		}
	}
	c.mu.Lock()
	c.stdin = nil
	broken, away := c.broken, c.away()
	c.mu.Unlock()
	if !away {
		c.shells.End()
	}
	if broken != nil {
		// Nothing was asked of it yet, so there is no turn to end first.
		_ = cmd.Process.Kill()
	}
	err = cmd.Wait()
	if broken != nil {
		return broken
	}
	return err
}

// start takes agy's input and greets it. The session is asked for once it
// has answered.
func (c *Chat) start(to chat.Sink, stdin io.Writer) error {
	c.to, c.stdin = to, stdin
	if Open(c.Launch.Mode) {
		c.skipping = true
		c.Launch.Mode = "default"
	}
	c.greeted, c.opening, c.ready, c.menu.changing = false, false, false, false
	if v := c.visit; v != nil {
		if c.visit = nil; v.next != "" {
			go c.take(v.next)
		}
	}
	if c.recall != nil {
		c.recall.Sink, c.to = to, c.recall
	}
	c.calls = map[int]func(json.RawMessage, *problem, []byte){}
	c.steps, c.asks, c.denied = map[string]*call{}, map[string]approval{}, map[string]bool{}
	c.extraDirs = slices.Clone(c.Launch.AddDirs)
	c.sandbox = c.Launch.Sandbox
	type files struct {
		Read  bool `json:"readTextFile"`
		Write bool `json:"writeTextFile"`
	}
	type elicitation struct {
		Form struct{} `json:"form"`
	}
	type capabilities struct {
		Files       files       `json:"fs"`
		Terminal    bool        `json:"terminal"`
		Elicitation elicitation `json:"elicitation"`
	}
	type client struct {
		Name    string `json:"name"`
		Title   string `json:"title"`
		Version string `json:"version"`
	}
	// Relay lends agy no files and no terminals: it uses its own, under its
	// own permission checks.
	return c.call("initialize", struct {
		Version      int          `json:"protocolVersion"`
		Capabilities capabilities `json:"clientCapabilities"`
		Client       client       `json:"clientInfo"`
	}{Version: 1, Client: client{Name: "relay", Title: "Relay", Version: "1"}}, c.met)
}

// write sends agy one line.
func (c *Chat) write(f frame) error {
	f.Version = "2.0"
	line, err := json.Marshal(f)
	if err != nil {
		return err
	}
	if c.stdin == nil {
		return errGone
	}
	_, err = c.stdin.Write(append(line, '\n'))
	return err
}

// call asks agy for something, and keeps what to do with its answer.
func (c *Chat) call(method string, params any, then func(json.RawMessage, *problem, []byte)) error {
	id := c.last + 1
	if err := c.write(frame{ID: json.RawMessage(strconv.Itoa(id)), Method: method, Params: params}); err != nil {
		return err
	}
	c.last, c.calls[id] = id, then
	return nil
}

// fail ends the session over a request agy would not carry out.
func (c *Chat) fail(method string, failed *problem) {
	c.broken = fmt.Errorf("antigravity: %s: %s", method, failed.Message)
}

// met takes in agy's answer to the greeting.
func (c *Chat) met(result json.RawMessage, failed *problem, _ []byte) {
	if failed != nil {
		c.fail("initialize", failed)
		return
	}
	var r struct {
		Version     int          `json:"protocolVersion"`
		AuthMethods []authMethod `json:"authMethods"`
		Info        struct {
			Version string `json:"version"`
		} `json:"agentInfo"`
		Agent struct {
			Load     bool               `json:"loadSession"`
			Inputs   promptCapabilities `json:"promptCapabilities"`
			Sessions struct {
				Fork *struct{} `json:"fork"`
				Dirs *struct{} `json:"additionalDirectories"`
			} `json:"sessionCapabilities"`
		} `json:"agentCapabilities"`
	}
	if json.Unmarshal(result, &r) != nil || r.Version != 1 {
		c.broken = errors.New("antigravity: agy speaks a version of the protocol that Relay does not")
		return
	}
	if c.Launch.Conversation != "" && !r.Agent.Load {
		c.broken = errors.New("antigravity: this agy cannot carry on an earlier conversation")
		return
	}
	seen := c.known()
	seen.version = r.Info.Version
	c.facts.Store(&seen)
	c.authMethods = r.AuthMethods
	c.inputs = r.Agent.Inputs
	c.adds = r.Agent.Sessions.Fork != nil && r.Agent.Sessions.Dirs != nil
	c.greeted = true
	c.open()
}

type acpMCPServer struct {
	Name    string   `json:"name"`
	Command string   `json:"command"`
	Args    []string `json:"args"`
	Env     []any    `json:"env"`
}

func (c *Chat) mcpServers() []acpMCPServer {
	if c.Launch.MCPCommand == "" {
		return []acpMCPServer{}
	}
	args := c.Launch.MCPArgs
	if args == nil {
		args = []string{}
	}
	return []acpMCPServer{{
		Name:    "relay",
		Command: c.Launch.MCPCommand,
		Args:    args,
		Env:     []any{},
	}}
}

// open asks for the session: a new one, or the earlier conversation that is
// being carried on. Loading one makes agy tell all of it again, which is the
// only place its text is kept, and calls no model.
func (c *Chat) open() {
	method, params := "session/new", struct {
		Session string         `json:"sessionId,omitempty"`
		Dir     string         `json:"cwd"`
		Servers []acpMCPServer `json:"mcpServers"`
		Extra   []string       `json:"additionalDirectories,omitempty"`
	}{Dir: c.Dir, Servers: c.mcpServers(), Extra: c.extraDirs}
	if c.Launch.Conversation != "" {
		method, params.Session = "session/load", c.Launch.Conversation
	}
	if c.Launch.Fork && c.Launch.Conversation != "" && !c.forked {
		// agy copies the conversation and names the copy. The copy is then
		// loaded like any earlier conversation, which tells all of it again.
		if err := c.call("session/fork", params, func(result json.RawMessage, failed *problem, _ []byte) {
			var copied struct {
				Session string `json:"sessionId"`
			}
			switch {
			case failed != nil:
				c.fail("session/fork", failed)
				return
			case json.Unmarshal(result, &copied) != nil || !events.SafeID(copied.Session):
				c.broken = errors.New("antigravity: session/fork named no copy")
				return
			}
			c.forked, c.Launch.Conversation = true, copied.Session
			c.open()
		}); err != nil {
			c.broken = err
		}
		return
	}
	if err := c.call(method, params, func(result json.RawMessage, failed *problem, line []byte) {
		c.opened(method, result, failed)
	}); err != nil {
		c.broken = err
		return
	}
	c.opening, c.recalling = true, c.Launch.Conversation != ""
}

// opened takes in the session agy gave, or why it gave none.
func (c *Chat) opened(method string, result json.RawMessage, failed *problem) {
	c.opening = false
	again := c.recall
	c.recall = nil
	c.resumed = again != nil
	if failed != nil {
		c.recalling = false
		if again != nil {
			// It is asked for again with the next message.
			c.to, c.userMessages, c.session = again.Sink, again.known, ""
			for _, item := range again.said {
				c.to.Put(item)
			}
		}
		if !unsigned(failed) {
			c.fail(method, failed)
			return
		}
		// agy stays, and is asked again when the person sends a message. They
		// are told to send the first one again too, so Relay's copy of it must
		// not follow theirs.
		if c.First != nil {
			if text := c.First(); text != "" {
				c.queue = slices.Insert(c.queue, 0, chat.Draft{Text: text})
			}
		}
		c.unsent()
		return
	}
	var r struct {
		Session string `json:"sessionId"`
		Meta    struct {
			Antigravity struct {
				Tier planTier `json:"tier"`
			} `json:"antigravity"`
		} `json:"_meta"`
		Models struct {
			Available []struct {
				ID   string `json:"modelId"`
				Name string `json:"name"`
			} `json:"availableModels"`
		} `json:"models"`
	}
	_ = json.Unmarshal(result, &r)
	if r.Meta.Antigravity.Tier.Name != "" {
		c.tier = r.Meta.Antigravity.Tier
	}
	source := "startup"
	if c.recalling {
		r.Session, source = c.Launch.Conversation, "resume"
		c.recalled()
		if again != nil {
			c.to = again.Sink
			c.recollect(again)
		}
	}
	// Stored, the ID is given back to agy when the session is resumed.
	if !events.SafeID(r.Session) {
		c.broken = fmt.Errorf("antigravity: %s: %w", method, events.ErrUnsafeID)
		return
	}
	c.session = r.Session
	c.menu.offered(result)
	offered := models.List{Provider: Provider, Read: c.now()}
	for _, m := range r.Models.Available {
		offered.Models = append(offered.Models, model(m.ID, m.Name))
	}
	models.MarkOlder(offered.Models)
	c.menu.models = Offered(offered.Models)
	c.to.Models(offered)
	if again == nil {
		c.to.Report(events.Event{Kind: events.SessionStarted, Provider: Provider, Session: c.session, Detail: source, Digest: digest([]byte("start " + c.session + c.now().String()))})
	}
	given := settings{model: c.Launch.Model, effort: c.Launch.Effort, mode: c.Launch.Mode}
	c.configure(0, given)
}

// recalled ends the telling of an earlier conversation.
func (c *Chat) recalled() {
	c.close()
	c.recalling = false
	// A step with no result was cut short. How it ended is not known.
	for _, id := range slices.Sorted(maps.Keys(c.steps)) {
		tool := c.shown(*c.steps[id])
		tool.Status = ""
		c.to.Put(chat.Item{ID: id, Kind: chat.KindTool, Tool: &tool, Done: true})
	}
	c.steps = map[string]*call{}
}

// settings are what a session is given once it is open. An empty one is left
// to agy.
type settings struct{ model, effort, mode string }

// configure gives the session its settings, one after the other, and then
// says it is ready. A session starts with the person's own model and with
// agy's default mode, a loaded one too, so the mode is always set.
func (c *Chat) configure(step int, given settings) {
	var err error
	switch {
	case step == 0 && given.model != "":
		// The ID may name the thinking level too, as "agy models" lists
		// them. agy takes a model with and without it.
		err = c.call("session/set_model", modelRequest{c.session, given.model}, func(_ json.RawMessage, failed *problem, _ []byte) {
			if failed != nil {
				c.fail("session/set_model", failed)
				return
			}
			c.configure(1, given)
		})
	case step == 1 && given.effort != "":
		err = c.call("session/set_config_option", option{c.session, "thought_level", given.effort}, func(_ json.RawMessage, failed *problem, _ []byte) {
			if failed != nil {
				// Each model offers its own levels. One it does not offer
				// leaves the model at its own, and the person is told.
				text := "Antigravity could not set the thinking level."
				if failed.Message != "" {
					text = failed.Message + ". Antigravity uses the model's own level."
				}
				c.to.Put(chat.Item{ID: "notice:effort", Kind: chat.KindNotice, Text: text, Warn: true, Done: true})
			}
			c.configure(2, given)
		})
	case step == 2 && given.mode != "":
		err = c.call("session/set_config_option", option{c.session, "mode", given.mode}, func(result json.RawMessage, failed *problem, _ []byte) {
			if failed != nil {
				c.fail("session/set_config_option", failed)
				return
			}
			// The mode decides what agy asks before doing, so nothing is
			// sent until agy says it is in the one that was asked for.
			if c.took(result) == given.mode {
				c.configure(3, given)
				return
			}
			c.broken = errors.New("antigravity: agy did not take the mode it was asked for")
		})
	case step < 3:
		c.configure(step+1, given)
	default:
		c.ready, c.menu.changing = true, false
		c.publish()
		rest := chat.State{Status: chat.StatusIdle}
		if c.resumed {
			c.resumed, rest = false, chat.State{Status: chat.StatusDone}
		}
		c.rested(rest)
		// A message sent while the session was opening is sent now.
		c.advance()
	}
	if err != nil {
		c.broken = err
	}
}

// unsent says that nobody is signed in. A message that waited is not kept
// for later: it is shown, and the person is told it was not sent, and to send
// it again.
func (c *Chat) unsent() {
	for _, d := range c.queue {
		c.items++
		c.to.Put(chat.Item{ID: "unsent:" + strconv.Itoa(c.items), Kind: chat.KindUser, Text: d.Display(), Done: true})
	}
	if len(c.queue) > 0 {
		c.items++
		c.to.Put(chat.Item{ID: "notice:" + strconv.Itoa(c.items), Kind: chat.KindNotice, Text: "Antigravity is signed out, so your message was not sent.", Warn: true, Done: true})
	}
	c.queue = nil
	c.publishAround()
	c.rested(signedOut)
}

// rested says agy is at rest, and how. A command the person typed may still
// run.
func (c *Chat) rested(s chat.State) {
	c.rest = s
	if c.shells.Running() {
		s = chat.State{Status: chat.StatusWorking}
	}
	c.to.State(s)
}

// resume says what the session is doing once agy waits for no answer. A side
// question asks for approval with no turn open, so agy may be back at rest. A
// command the person typed is work too, which they can stop.
func (c *Chat) resume() {
	switch {
	case len(c.asks) > 0:
	case c.turn != nil || c.shells.Running():
		c.to.State(chat.State{Status: chat.StatusWorking})
	case len(c.steps) > 0:
		c.to.State(chat.State{Status: chat.StatusDone, Background: true})
	default:
		c.to.State(c.rest)
	}
}

// stirred says agy did something with no turn open: a command outlived its
// turn, or agy goes on by itself. It never says when it is through, so once
// no step runs the host is told so each time, and it calls the session
// finished when nothing more has come for a moment.
func (c *Chat) stirred() {
	if c.recalling || !c.ready || c.turn != nil {
		return
	}
	c.rest = chat.State{Status: chat.StatusDone}
	if len(c.asks) > 0 || c.shells.Running() {
		return
	}
	c.to.State(chat.State{Status: chat.StatusDone, Background: true})
	if len(c.steps) == 0 {
		c.to.State(c.rest)
	}
}

// unsigned reports whether a request failed because nobody is signed in.
func unsigned(failed *problem) bool {
	return failed.Code == authRequired || strings.Contains(strings.ToLower(failed.Message), "authentication required")
}

// Interrupt stops the turn agy is in, and any command of the person's own.
func (c *Chat) Interrupt() error {
	c.shells.Stop()
	c.mu.Lock()
	if c.away() {
		c.mu.Unlock()
		return c.stage.Press(chat.Press{Kind: chat.PressClose})
	}
	defer c.mu.Unlock()
	return c.stop()
}

// stop asks agy to end its turn. At rest there is nothing to stop.
func (c *Chat) stop() error {
	if c.turn == nil || c.stdin == nil {
		return nil
	}
	c.turn.stopping = true
	err := c.write(frame{Method: "session/cancel", Params: struct {
		Session string `json:"sessionId"`
	}{c.session}})
	if len(c.asks) > 0 {
		c.dismiss()
		c.resume()
	}
	return err
}

// decision is the answer to a request for permission.
type decision struct {
	Outcome struct {
		Outcome string `json:"outcome"`
		Option  string `json:"optionId,omitempty"`
	} `json:"outcome"`
}

// dismiss answers every approval that still waits as cancelled, which the
// protocol asks for when a turn is stopped, so agy is never left waiting.
func (c *Chat) dismiss() {
	var nobody decision
	nobody.Outcome.Outcome = "cancelled"
	for _, id := range slices.Sorted(maps.Keys(c.asks)) {
		req := c.asks[id]
		if req.form != nil {
			_ = c.write(frame{ID: req.id, Result: formReply{Action: "cancel"}})
		} else {
			_ = c.write(frame{ID: req.id, Result: nobody})
		}
		c.settle(id, "No longer needed")
	}
}

// Answer gives agy the person's answer to an approval.
func (c *Chat) Answer(a chat.Command) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	asked, waiting := c.asks[a.Ask]
	if !waiting {
		return errAnswered
	}
	if asked.form != nil {
		return c.formAnswer(asked, a)
	}
	at := slices.IndexFunc(asked.item.Ask.Options, func(o chat.Option) bool { return o.ID == a.Option })
	if at < 0 {
		return errors.New("that is not one of the answers")
	}
	option := asked.item.Ask.Options[at]
	answer, extra := a.Option, asked.kept[a.Option]
	if extra.answer != "" {
		answer = extra.answer
	}
	// A rule is saved before agy is answered, so that agy finds it for the
	// next step like it. Not saved, nothing is answered.
	if extra.rule != "" {
		if err := persist(settingsPath(c.Home), extra.list, extra.rule); err != nil {
			return err
		}
	}
	var chosen decision
	chosen.Outcome.Outcome, chosen.Outcome.Option = "selected", answer
	if err := c.write(frame{ID: asked.id, Result: chosen}); err != nil {
		return err
	}
	said := option.Label
	refused := slices.ContainsFunc(asked.item.Ask.Options, func(o chat.Option) bool { return o.ID == answer && o.Style == chat.StyleDeny })
	if refused {
		c.denied[asked.tool] = true
	}
	if text := strings.TrimSpace(a.Text); refused && text != "" {
		said += ": " + text
	}
	c.settle(a.Ask, said)
	if extra.auto {
		if err := c.setMode("auto"); err != nil {
			c.notice("Antigravity could not change to Auto mode. "+err.Error(), true)
		}
	}
	// A no with a reason tells agy what to do differently, in the running turn.
	if text := strings.TrimSpace(a.Text); refused && text != "" && c.turn != nil {
		if err := c.dispatch(chat.Draft{Text: text, Steer: true}); err != nil {
			c.notice("Antigravity did not receive what to do differently. "+err.Error(), true)
		}
	}
	c.resume()
	return nil
}

// settle marks an ask as answered. An ask agy no longer waits on stays in
// the conversation, saying what became of it.
func (c *Chat) settle(ask, said string) {
	asked, waiting := c.asks[ask]
	delete(c.asks, ask)
	if !waiting {
		return
	}
	answered := *asked.item.Ask
	answered.Answer = said
	asked.item.Ask, asked.item.Done = &answered, true
	c.to.Put(asked.item)
}

// read takes in one line from agy.
func (c *Chat) read(line []byte) {
	var m message
	if json.Unmarshal(line, &m) != nil {
		return
	}
	asks := len(m.ID) > 0 && string(m.ID) != "null"
	switch {
	case m.Method == "elicitation/create" && asks:
		c.form(m, line)
	case m.Method == "session/request_permission" && asks:
		c.asked(m, line)
	case m.Method != "" && asks:
		// Files and terminals of Relay's, and whatever else agy may ask
		// for, are not on offer. It is told so, never left waiting.
		_ = c.write(frame{ID: m.ID, Error: &problem{Code: methodNotFound, Message: "Method not found"}})
	case m.Method == "session/update":
		c.update(m.Params, line)
	case m.Method == "" && asks:
		id, err := strconv.Atoi(string(m.ID))
		then, waiting := c.calls[id]
		if err != nil || !waiting {
			return
		}
		delete(c.calls, id)
		then(m.Result, m.Error, line)
	}
}

// update takes in one thing agy tells about the session.
func (c *Chat) update(params json.RawMessage, line []byte) {
	var p struct {
		Session string          `json:"sessionId"`
		Update  json.RawMessage `json:"update"`
	}
	var kind struct {
		Is string `json:"sessionUpdate"`
	}
	if json.Unmarshal(params, &p) != nil || json.Unmarshal(p.Update, &kind) != nil {
		return
	}
	if p.Session != "" && p.Session != c.session {
		if c.handleBTWUpdate(p.Session, p.Update) || c.closedSessions[p.Session] {
			return
		}
	}
	switch kind.Is {
	case "available_commands_update":
		c.menu.advertise(p.Update)
		c.publish()
		if c.stage != nil {
			// To one side: it takes the stage's lock.
			go c.stage.Learn()
		}
	case "config_option_update":
		c.took(p.Update)
		c.publish()
	case "usage_update":
		c.menu.filled(p.Update)
		c.publishAround()
	case "agent_message_chunk":
		c.piece(chat.KindText, p.Update)
	case "agent_thought_chunk":
		c.piece(chat.KindThinking, p.Update)
	case "user_message_chunk":
		// Only an earlier conversation's messages are told. One the
		// person sends now is shown as it is sent.
		if c.recalling {
			c.piece(chat.KindUser, p.Update)
		}
	case "tool_call", "tool_call_update":
		c.step(p.Update, line)
	case "plan":
		c.plan(p.Update)
	}
}

// piece takes in one piece of a message or of thinking. Pieces of one
// message follow each other and carry its ID.
func (c *Chat) piece(kind string, raw json.RawMessage) {
	var u struct {
		Message string `json:"messageId"`
		Content struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	}
	if json.Unmarshal(raw, &u) != nil || u.Content.Type != "text" || u.Content.Text == "" {
		return
	}
	if kind == chat.KindText {
		c.stirred()
	}
	// agy 1.5.30 gives the person's messages no ID and tells each in one
	// piece, so two in a row are two messages.
	whole := kind == chat.KindUser && u.Message == ""
	w := &c.writing
	if w.id != "" && w.kind == kind && w.message == u.Message && !whole {
		w.text += u.Content.Text
		c.to.Append(w.id, u.Content.Text)
		return
	}
	c.close()
	c.items++
	itemID := kind + ":" + strconv.Itoa(c.items)
	switch kind {
	case chat.KindUser:
		c.turns++
		c.userMessages = append(c.userMessages, userMessage{itemID: itemID, after: c.point, text: u.Content.Text})
		c.point = ""
	case chat.KindText:
		c.point = u.Message
	default:
		c.point = ""
	}
	if whole {
		c.to.Put(chat.Item{ID: itemID, Kind: kind, Text: u.Content.Text, Done: true})
		return
	}
	*w = stream{id: itemID, kind: kind, message: u.Message, text: u.Content.Text}
	c.to.Put(chat.Item{ID: w.id, Kind: kind, Text: w.text})
}

// close ends the message or the thinking that was arriving.
func (c *Chat) close() {
	w := c.writing
	if w.id == "" {
		return
	}
	c.writing = stream{}
	if w.kind == chat.KindText && c.turn != nil {
		c.turn.said = w.text
	}
	if c.recalling {
		// What is told again was written long ago, so it is not timed.
		c.to.Put(chat.Item{ID: w.id, Kind: w.kind, Text: w.text, Done: true})
		return
	}
	c.to.Finish(w.id)
}

// call is a tool call as agy tells it. The protocol has an update carry
// only what changed. agy 1.5.30 tells all of it every time.
type call struct {
	ID string `json:"toolCallId"`
	// Name is agy's own name for the tool, which the protocol does not have.
	Name      string `json:"name"`
	Kind      string `json:"kind"`
	Title     string `json:"title"`
	Status    string `json:"status"`
	Locations []struct {
		Path string `json:"path"`
	} `json:"locations"`
	Input   json.RawMessage `json:"rawInput"`
	Output  json.RawMessage `json:"rawOutput"`
	Content []part          `json:"content"`
	// told is the step as it was last shown.
	told chat.Tool
}

// part is one piece of what a tool call produced: text, image, or a change to a file.
type part struct {
	Type    string `json:"type"`
	Content struct {
		Type     string `json:"type"`
		Text     string `json:"text"`
		MimeType string `json:"mimeType"`
		Data     string `json:"data"`
	} `json:"content"`
	// Old is nil for a file that was not there before.
	Old *string `json:"oldText"`
	New string  `json:"newText"`
}

// merge adds what an update tells to what is known of a tool call.
func (s *call) merge(u call) {
	if u.Name != "" {
		s.Name = u.Name
	}
	if u.Kind != "" {
		s.Kind = u.Kind
	}
	if u.Title != "" {
		s.Title = u.Title
	}
	if u.Status != "" {
		s.Status = u.Status
	}
	if u.Locations != nil {
		s.Locations = u.Locations
	}
	if len(u.Input) > 0 {
		s.Input = u.Input
	}
	if len(u.Output) > 0 {
		s.Output = u.Output
	}
	if u.Content != nil {
		s.Content = u.Content
	}
}

// step takes in a tool call, or what became of one. A call of an earlier
// conversation is shown and reports nothing.
func (c *Chat) step(raw json.RawMessage, line []byte) {
	var u call
	if json.Unmarshal(raw, &u) != nil || u.ID == "" {
		return
	}
	live := !c.recalling
	known, running := c.steps[u.ID]
	if !running {
		c.close()
		c.point = ""
		known = &call{ID: u.ID}
		c.steps[u.ID] = known
	}
	known.merge(u)
	tool := c.shown(*known)
	c.trackSubagentAndTasks(*known, &tool)
	if !running && live {
		c.stirred()
		c.to.Report(events.Event{Kind: events.ToolStarted, Provider: Provider, Session: c.session, Tool: known.Name, ToolUse: u.ID, Detail: tool.External(), Digest: digest(line)})
	}
	if running && tool.Equal(known.told) {
		return
	}
	known.told = tool
	item := chat.Item{ID: u.ID, Kind: chat.KindTool, Tool: &tool, Done: tool.Status != chat.ToolRunning}
	c.to.Put(item)
	if item.Done && tool.Status == chat.ToolOK {
		c.recordArtifact(*known)
	}
	if !item.Done {
		return
	}
	delete(c.steps, u.ID)
	delete(c.denied, u.ID)
	if live {
		kind := events.ToolFinished
		if tool.Status != chat.ToolOK {
			kind = events.ToolFailed
		}
		c.to.Report(events.Event{Kind: kind, Provider: Provider, Session: c.session, ToolUse: u.ID, Digest: digest(line)})
		c.stirred()
	}
}

// verbs says what kind of step each of the protocol's kinds of tool is.
var verbs = map[string]string{
	"execute": "Ran", "edit": "Edited", "delete": "Edited", "move": "Edited",
	"read": "Read", "search": "Searched", "fetch": "Fetched",
}

// refusal is in what agy 1.5.30 tells the model about a step the person
// said no to. A refusal in an earlier conversation is known by it.
const refusal = "user denied permission"

// shown says how a tool call is shown.
func (c *Chat) shown(s call) chat.Tool {
	tool := chat.Tool{Verb: verbs[s.Kind], Title: s.Title, Status: chat.ToolRunning}
	if tool.Verb == "" {
		tool.Verb = "Used"
	}
	var input struct {
		Command string `json:"CommandLine"`
	}
	_ = json.Unmarshal(s.Input, &input)
	switch {
	case tool.Verb == "Ran" && input.Command != "":
		tool.Title = input.Command
	case (tool.Verb == "Edited" || tool.Verb == "Read") && len(s.Locations) > 0 && s.Locations[0].Path != "":
		file := s.Locations[0].Path
		if inside, err := filepath.Rel(c.Dir, file); err == nil && c.Dir != "" && !strings.HasPrefix(inside, "..") {
			file = inside
		}
		tool.Title = file
	case tool.Title == "":
		tool.Title = s.Name
	}

	var said, lines []string
	for i, p := range s.Content {
		switch p.Type {
		case "content":
			if p.Content.Type == "text" {
				said = append(said, p.Content.Text)
			} else if p.Content.Type == "image" && p.Content.Data != "" && len(p.Content.Data) <= 700_000 && len(tool.Images) < 4 {
				mime := p.Content.MimeType
				if mime == "" {
					mime = "image/png"
				}
				if strings.HasPrefix(mime, "image/") && !strings.ContainsAny(mime, "; \r\n") {
					tool.Images = append(tool.Images, "data:"+mime+";base64,"+p.Content.Data)
				}
			}
		case "diff":
			if len(lines) > 0 {
				lines = append(lines, " ⋯")
			}
			if p.Old == nil && i == 0 && tool.Verb == "Edited" {
				tool.Verb = "Wrote"
			}
			changed, added, removed := change(p.Old, p.New)
			lines = append(lines, changed...)
			tool.Added, tool.Removed = tool.Added+added, tool.Removed+removed
		}
	}
	tool.Diff = strings.Join(lines, "\n")
	text := strings.Join(said, "\n")
	if text == "" {
		// Without text of its own, a result is a sentence or has one.
		var whole struct {
			Output string `json:"output"`
		}
		if json.Unmarshal(s.Output, &text) != nil && json.Unmarshal(s.Output, &whole) == nil {
			text = whole.Output
		}
	}
	switch s.Status {
	case "completed":
		tool.Status = chat.ToolOK
	case "failed":
		tool.Status = chat.ToolFailed
		if c.denied[s.ID] || strings.Contains(text, refusal) {
			// What agy tells the model about a refusal is not for the person.
			tool.Status = chat.ToolDenied
			return tool
		}
	}
	switch {
	case tool.Verb == "Ran":
		tool.Output = printed(text)
	case tool.Status == chat.ToolFailed:
		tool.Output = text
	case tool.Verb == "Read" || tool.Verb == "Edited" || tool.Verb == "Wrote":
		// The file itself is not a result worth showing.
	default:
		tool.Output = text
	}
	return tool
}

// printed is what a command printed, without the sentences agy 1.5.30 puts
// around it for the model. A command that failed keeps how it ended.
func printed(text string) string {
	text = strings.TrimRight(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	text = strings.TrimPrefix(text, "Command exited with code 0.\n\n")
	text = strings.TrimPrefix(text, "Command output:\n")
	if text == "No output from the command." {
		return ""
	}
	return text
}

// Limits of what is shown of a change.
const (
	// writeShown is how many lines of a new file are shown.
	writeShown = 200
	// beside is how many unchanged lines are shown on each side of a change.
	beside = 3
	// compared is the most lines, one side times the other, that are
	// matched up one by one. A bigger change is shown as all of the old
	// lines and then all of the new.
	compared = 1 << 20
)

// change says how a file's text changed, a line each: "-" before a line that
// went, "+" before one that came and a space before one that stayed. agy
// tells the whole file before and after, so the lines that stayed are found
// here and only the ones beside a change are kept.
func change(old *string, text string) (lines []string, added, removed int) {
	after := split(text)
	if old == nil {
		added = len(after)
		if len(after) > writeShown {
			after = append(after[:writeShown:writeShown], fmt.Sprintf("⋯ %d more lines", len(after)-writeShown))
		}
		for _, l := range after {
			lines = append(lines, "+"+l)
		}
		return lines, added, 0
	}
	before := split(*old)
	// The lines that are the same at both ends are not part of the change.
	head := 0
	for head < len(before) && head < len(after) && before[head] == after[head] {
		head++
	}
	tail := 0
	for tail < len(before)-head && tail < len(after)-head && before[len(before)-1-tail] == after[len(after)-1-tail] {
		tail++
	}
	went, came := before[head:len(before)-tail], after[head:len(after)-tail]
	if len(went) == 0 && len(came) == 0 {
		return nil, 0, 0
	}
	for _, l := range before[max(0, head-beside):head] {
		lines = append(lines, " "+l)
	}
	kept := 0
	for _, l := range match(went, came) {
		if l[0] != ' ' {
			kept = 0
		} else if kept++; kept > 2*beside {
			continue
		}
		lines = append(lines, l)
		switch l[0] {
		case '+':
			added++
		case '-':
			removed++
		}
	}
	for _, l := range before[len(before)-tail : min(len(before), len(before)-tail+beside)] {
		lines = append(lines, " "+l)
	}
	return lines, added, removed
}

// match lines up two runs of lines that begin and end with a difference,
// by the longest run of lines they share.
func match(went, came []string) []string {
	var lines []string
	if len(went)*len(came) > compared {
		for _, l := range went {
			lines = append(lines, "-"+l)
		}
		for _, l := range came {
			lines = append(lines, "+"+l)
		}
		return lines
	}
	// shared[i][j] is how many lines went[i:] and came[j:] share, in order.
	width := len(came) + 1
	shared := make([]int32, (len(went)+1)*width)
	for i := len(went) - 1; i >= 0; i-- {
		for j := len(came) - 1; j >= 0; j-- {
			if went[i] == came[j] {
				shared[i*width+j] = shared[(i+1)*width+j+1] + 1
			} else {
				shared[i*width+j] = max(shared[(i+1)*width+j], shared[i*width+j+1])
			}
		}
	}
	i, j := 0, 0
	for i < len(went) && j < len(came) {
		switch {
		case went[i] == came[j]:
			lines = append(lines, " "+went[i])
			i, j = i+1, j+1
		case shared[(i+1)*width+j] >= shared[i*width+j+1]:
			lines = append(lines, "-"+went[i])
			i++
		default:
			lines = append(lines, "+"+came[j])
			j++
		}
	}
	for ; i < len(went); i++ {
		lines = append(lines, "-"+went[i])
	}
	for ; j < len(came); j++ {
		lines = append(lines, "+"+came[j])
	}
	return lines
}

// split cuts text into lines, without a last empty one.
func split(text string) []string {
	if text == "" {
		return nil
	}
	return strings.Split(strings.TrimRight(text, "\n"), "\n")
}

// asked takes in a step agy wants the person to allow.
func (c *Chat) asked(m message, line []byte) {
	var r struct {
		Session string `json:"sessionId"`
		Tool    call   `json:"toolCall"`
		Options []struct {
			ID   string `json:"optionId"`
			Name string `json:"name"`
			Kind string `json:"kind"`
		} `json:"options"`
		Meta struct {
			Antigravity struct {
				AutoReview *struct {
					Decision string `json:"decision"`
					Mode     string `json:"mode"`
					Trigger  struct {
						Type   string `json:"type"`
						Reason string `json:"reason"`
					} `json:"trigger"`
				} `json:"autoReview"`
				SandboxElevation bool `json:"sandboxElevation"`
			} `json:"antigravity"`
		} `json:"_meta"`
	}
	if json.Unmarshal(m.Params, &r) != nil {
		_ = c.write(frame{ID: m.ID, Error: &problem{Code: invalidParams, Message: "Invalid params"}})
		return
	}
	// The step is usually known already, and the request tells it again.
	step := r.Tool
	if known := c.steps[r.Tool.ID]; known != nil {
		step = *known
		step.merge(r.Tool)
	}
	autoAllow := ""
	// A /btw question belongs to this conversation while its fork is live.
	ours := r.Session != "" && (r.Session == c.session || c.btws[r.Session] != nil)
	if ours && step.Kind != "switch_mode" {
		for _, o := range r.Options {
			if o.Kind == "allow_once" {
				autoAllow = o.ID
				break
			}
		}
	}
	if c.skipping && autoAllow != "" {
		var chosen decision
		chosen.Outcome.Outcome, chosen.Outcome.Option = "selected", autoAllow
		if c.write(frame{ID: m.ID, Result: chosen}) == nil {
			return
		}
	}
	c.close()
	tool := c.shown(step)
	// The prompt reads as in agy's terminal: its question for the kind of
	// step, and its words for yes and no.
	ask := chat.Ask{Kind: chat.AskPermission, Detail: tool.Title, Diff: tool.Diff}
	yes, no := "Yes, allow tool call", "No, deny tool call"
	switch tool.Verb {
	case "Ran":
		ask.Title, ask.Prompt, yes, no = "Asks before running", "Run this command?", "Yes", "No"
	case "Edited":
		ask.Title, ask.Prompt, yes, no = "Asks before changing", "Accept this file edit?", "Yes, accept this change", "No, reject this change"
	case "Wrote":
		ask.Title, ask.Prompt, yes, no = "Asks before changing", "Accept this file edit?", "Yes, allow creation", "No, deny creation"
	case "Read":
		ask.Title, ask.Prompt, yes, no = "Asks before reading", "Allow access to this file?", "Yes, allow access", "No, deny access"
	default:
		name := step.Name
		if name == "" {
			name = step.Title
		}
		ask.Title, ask.Prompt = "Asks before using "+name, "Allow this tool call?"
	}
	// The answers are agy's own, in its order, and Relay adds none. agy
	// names a plain yes and no only "Allow" and "Deny" here, where its
	// terminal words them for the kind of step. Any other name it gives is
	// its own wording, and is kept.
	plain := func(name string) bool { return name == "" || name == "Allow" || name == "Deny" || name == "Reject" }
	allow, deny := "", ""
	for _, o := range r.Options {
		switch {
		case o.Kind == "allow_once" && allow == "":
			allow = o.ID
		case o.Kind == "reject_once" && deny == "":
			deny = o.ID
		}
	}
	path := ""
	if len(step.Locations) > 0 {
		path = step.Locations[0].Path
	}
	extraYes, extraNo, kept := c.rememberings(tool, path, allow, deny)
	for _, o := range r.Options {
		option := chat.Option{ID: o.ID, Label: o.Name}
		switch o.Kind {
		case "allow_once":
			option.Style = chat.StyleAllow
			if plain(o.Name) {
				option.Label = yes
			}
		case "allow_always":
			option.Style = chat.StyleAlways
			if o.Name == "" {
				option.Label = "Always allow"
			}
		case "reject_once":
			option.Style = chat.StyleDeny
			if plain(o.Name) {
				option.Label = no
			}
		case "reject_always":
			option.Style = chat.StyleDeny
			if o.Name == "" {
				option.Label = "Always deny"
			}
		}
		ask.Options = append(ask.Options, option)
		// The answers agy's terminal adds go beside agy's own yes and no.
		switch o.ID {
		case allow:
			ask.Options = append(ask.Options, extraYes...)
		case deny:
			ask.Options = append(ask.Options, extraNo...)
		}
	}
	if deny != "" {
		ask.Reason = "Tell agy what to do differently"
	}
	var notes []string
	if rev := r.Meta.Antigravity.AutoReview; rev != nil && rev.Decision == "escalated" {
		why := strings.TrimSpace(rev.Trigger.Reason)
		if why == "" {
			why = rev.Trigger.Type
		}
		if why != "" {
			notes = append(notes, "Auto-review escalated: "+why)
		} else {
			notes = append(notes, "Escalated by auto-review.")
		}
	}
	if r.Meta.Antigravity.SandboxElevation {
		notes = append(notes, "This command requests running outside the terminal sandbox.")
	}
	if len(notes) > 0 {
		ask.Note = strings.Join(notes, "\n")
	}
	if len(ask.Options) > 0 {
		ask.Options[0].Default = true
	}
	item := chat.Item{ID: "ask:" + strings.Trim(string(m.ID), `"`), Kind: chat.KindAsk, Ask: &ask}
	c.asks[item.ID] = approval{id: m.ID, tool: r.Tool.ID, allow: autoAllow, item: item, kept: kept}
	c.to.Put(item)
	c.to.Report(events.Event{Kind: events.ApprovalRequested, Provider: Provider, Session: c.session, Tool: step.Name, ToolUse: r.Tool.ID, Detail: ask.Detail, Digest: digest(line)})
	c.to.State(chat.State{Status: chat.StatusBlocked, Kind: "permission"})
}

// plan takes in agy's list of what it means to do. Each time it is told
// whole, so one item a turn holds it, and is replaced as the plan changes.
func (c *Chat) plan(raw json.RawMessage) {
	var u struct {
		Entries []struct {
			Content string `json:"content"`
			Status  string `json:"status"`
		} `json:"entries"`
	}
	if json.Unmarshal(raw, &u) != nil || len(u.Entries) == 0 {
		return
	}
	var list []chat.Task
	for _, e := range u.Entries {
		state := map[string]string{"completed": chat.TaskDone, "in_progress": chat.TaskActive}[e.Status]
		if state == "" {
			state = chat.TaskPending
		}
		list = append(list, chat.Task{Text: e.Content, State: state})
	}
	// One list a turn, which each new form of it takes the place of.
	c.to.Put(chat.Item{ID: "plan:" + strconv.Itoa(c.turns), Kind: chat.KindTool, Done: true, Tasks: list, Tool: &chat.Tool{Verb: "Tasks", Status: chat.ToolOK}})
}

// short says why agy ended a turn early for a reason of its own. A turn
// that ended as it should, or that the person stopped, has nothing to say.
func short(reason string) string {
	switch reason {
	case "refusal":
		return "Antigravity refused to go on with this turn."
	case "max_tokens":
		return "Antigravity reached the most it can write in one turn."
	case "max_turn_requests":
		return "Antigravity reached the most steps it takes in one turn."
	}
	return ""
}

// spent is what a turn used. agy counts what it read from a cache, or wrote
// to one, apart from the other input.
type spent struct {
	Input        int64 `json:"inputTokens"`
	CacheRead    int64 `json:"cachedReadTokens"`
	CacheWritten int64 `json:"cachedWriteTokens"`
	Output       int64 `json:"outputTokens"`
	// Thought is the part of the output that was thinking.
	Thought int64 `json:"thoughtTokens"`
}

// parts lays out one request's count as what fills the context.
func (s spent) parts(used int64) []chat.ContextPart {
	return chat.Request(used, s.CacheRead, s.Input+s.CacheWritten, s.Thought, s.Output-s.Thought)
}

// ended takes in the end of a turn: agy's answer to the prompt.
func (c *Chat) ended(result json.RawMessage, failed *problem, line []byte) {
	turn := c.turn
	if turn == nil {
		return
	}
	// A steer can end the earlier request while its tools are still
	// running. Keep their output, pending asks and queued messages intact.
	turn.pending--
	if turn.pending > 0 {
		if failed != nil && !turn.stopping {
			c.notice("Antigravity could not process a prompt. "+failed.Message, true)
		}
		return
	}
	c.close()
	c.turn = nil
	// Whatever was still waiting or running when the turn ended is over.
	c.dismiss()
	for _, id := range slices.Sorted(maps.Keys(c.steps)) {
		tool := c.shown(*c.steps[id])
		tool.Status = chat.ToolFailed
		c.to.Put(chat.Item{ID: id, Kind: chat.KindTool, Tool: &tool, Done: true})
	}
	c.steps, c.denied = map[string]*call{}, map[string]bool{}
	changedBg := false
	for i := range c.bgTasks {
		if c.bgTasks[i].Status == "" || c.bgTasks[i].Status == "running" || c.bgTasks[i].Status == "in_progress" || c.bgTasks[i].Status == "pending" {
			c.bgTasks[i].Status = "completed"
			changedBg = true
		}
	}
	if changedBg {
		c.publishAround()
	}
	var r struct {
		Stop  string `json:"stopReason"`
		Usage *spent `json:"usage"`
		Meta  struct {
			Antigravity struct {
				TurnUsage *spent `json:"turnUsage"`
			} `json:"antigravity"`
		} `json:"_meta"`
	}
	_ = json.Unmarshal(result, &r)
	event := events.Event{Provider: Provider, Session: c.session, Turn: turn.id, Digest: digest(line)}
	// What the turn used: agy's own count of it, or the protocol's.
	if used := cmp.Or(r.Meta.Antigravity.TurnUsage, r.Usage); used != nil {
		event.InputTokens, event.OutputTokens = used.Input+used.CacheRead+used.CacheWritten, used.Output
		event.CostUSD = models.APIPrice(cmp.Or(c.menu.model, c.Launch.Model), event.InputTokens, used.CacheRead, event.OutputTokens)
	}
	text := short(r.Stop)
	switch {
	case r.Stop == "cancelled" || (turn.stopping && failed != nil):
		c.to.Put(chat.Item{ID: "notice:" + turn.id, Kind: chat.KindNotice, Text: "Stopped.", Done: true})
		event.Kind, event.Turn, event.Detail = events.Interrupted, "", "stopped by the person"
		c.to.Report(event)
	case failed == nil && !turn.stopping && c.confirmedQuota(turn):
		// agy already displayed its warning as the final assistant message.
		event.Kind, event.Detail = events.TurnFailed, "Individual quota reached"
		c.to.Report(event)
		c.rested(chat.State{Status: chat.StatusDone})
		return
	case failed != nil || text != "":
		if failed != nil {
			text = strings.TrimSpace(failed.Message)
		}
		if text == "" {
			text = "Antigravity could not finish this turn."
		}
		c.to.Put(chat.Item{ID: "notice:" + turn.id, Kind: chat.KindNotice, Text: text, Warn: true, Done: true})
		event.Kind, event.Detail = events.TurnFailed, text
		c.to.Report(event)
		if event.QuotaRejected() {
			c.rested(chat.State{Status: chat.StatusDone})
			return
		}
		if failed != nil && unsigned(failed) {
			c.unsent()
			return
		}
	default:
		if turn.goal.Objective != "" {
			c.to.Report(events.Event{Kind: events.GoalChanged, Provider: Provider, Session: c.session, Goal: turn.goal})
			c.to.Report(events.Event{Kind: events.GoalEnded, Goal: turn.goal, Provider: Provider, Session: c.session, Digest: digest([]byte("goal " + turn.id))})
		}
		event.Kind, event.Result = events.TurnEnded, strings.TrimSpace(turn.said)
		c.to.Report(event)
	}
	c.rested(chat.State{Status: chat.StatusDone})
	// A message that waited for this turn is sent now.
	c.advance()
}

func digest(line []byte) string {
	sum := sha256.Sum256(line)
	return hex.EncodeToString(sum[:])
}

// agy can end a rejected prompt successfully and put its 429 warning in
// ordinary assistant text. Only trust a matching error from this process
// after the current prompt. Never copy the provider log into Relay.
func (c *Chat) logPosition() int64 {
	if c.serverPID <= 0 || c.Home == "" {
		return -1
	}
	if c.serverLog == "" {
		dir := filepath.Join(c.Home, ".gemini", "antigravity-cli", "log")
		files, err := os.ReadDir(dir)
		if err != nil {
			return -1
		}
		suffix := "-" + strconv.Itoa(c.serverPID) + ".log"
		for _, file := range files {
			if file.Type().IsRegular() && strings.HasPrefix(file.Name(), "acp-server-") && strings.HasSuffix(file.Name(), suffix) {
				c.serverLog = filepath.Join(dir, file.Name())
				break
			}
		}
	}
	info, err := os.Stat(c.serverLog)
	if err != nil || !info.Mode().IsRegular() {
		return -1
	}
	return info.Size()
}

func (c *Chat) confirmedQuota(t *turn) bool {
	warning, ok := strings.CutPrefix(strings.TrimSpace(t.said), "⚠ ")
	if !ok || t.logOffset < 0 || !strings.HasPrefix(warning, "Individual quota reached.") || len(warning) > 512 || strings.ContainsAny(warning, "\r\n") {
		return false
	}
	f, err := os.Open(c.serverLog)
	if err != nil {
		return false
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || info.Size() <= t.logOffset {
		return false
	}
	const maxLogScan = 512 << 10
	start := max(t.logOffset, info.Size()-maxLogScan)
	lines := bufio.NewScanner(io.NewSectionReader(f, start, info.Size()-start))
	lines.Buffer(make([]byte, 0, 64<<10), maxLogScan)
	// When the turn logged more than maxLogScan bytes, the initial send line
	// may precede start; stay matched until a different conversation logs a send.
	matched := start > t.logOffset
	for lines.Scan() {
		line := lines.Text()
		if strings.Contains(line, "] Sending user message to conversation ") {
			matched = strings.Contains(line, "] Sending user message to conversation "+c.session+" ")
		}
		if matched && strings.HasPrefix(line, "E") && strings.Contains(line, " errorreport.go:") && strings.Contains(line, "transport error (ResourceExhausted, HTTP 429): "+warning) {
			return true
		}
	}
	return false
}
