package codex

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/AMohamed0/relay/internal/backstage"
	"github.com/AMohamed0/relay/internal/chat"
	"github.com/AMohamed0/relay/internal/events"
	"github.com/AMohamed0/relay/internal/models"
	"github.com/AMohamed0/relay/internal/usage"
)

// Chat runs Codex without its screen and reports the conversation as chat
// items. Codex is started as its app server, which speaks JSON-RPC over its
// standard input and output, one message a line: Relay opens a thread and
// sends each message as a turn, Codex says what it does as notices, and asks
// the person as requests of its own that wait for an answer.
//
// The messages are those Codex CLI 0.177.4 prints with "codex app-server
// generate-json-schema". The recordings in testdata were made with that
// version, and are what this code is held to.
//
// No hooks are passed: the host records what happens itself.
type Chat struct {
	Launch Launch
	// Dir is the folder Codex runs in.
	Dir string
	// Home is the person's home folder, which Codex's status line writes as ~.
	Home string
	// Env is the environment it runs with. Nil means Relay's own.
	Env []string
	// Now is the clock. Nil means time.Now.
	Now func() time.Time
	// Terminal is the path of a socket on which Codex's own program may join
	// this conversation, hidden, for the commands only it has. Empty means
	// this session has no such program: nobody is there to answer it.
	Terminal string
	// Menu is what Codex's own program was last known to list.
	Menu chat.Menu

	// stage runs the hidden program. acting is true while a command the
	// person picked is open in it.
	stage  *backstage.Stage
	mirror mirror
	acting bool
	// dozing are the sleeps Codex is in, by their item.
	dozing map[string]bool

	to chat.Sink
	// seen is the thread's token count as Codex last told it, spent what
	// each turn used since it started, and before the thread's count when
	// each began. All are kept under mu.
	seen          tokenCount
	spent, before map[string]tokenCount

	mu    sync.Mutex
	stdin io.Writer
	// calls are the requests Codex has not answered yet, by the ID Relay
	// gave each, with what to do with the answer.
	calls map[int]func(json.RawMessage, *refusal)
	last  int
	// thread is the conversation, and root the folder Codex says it runs in.
	thread, root string
	// ready means the thread takes messages. One sent earlier is held.
	ready    bool
	held     []string
	commands commandState
	// permission is the row of Codex's permissions list the thread runs
	// with, and reviews whether Codex can review approvals itself.
	permission string
	reviews    bool
	// A permission change applies to future turns in Codex. fullTurn is the
	// running turn the person also included when confirming Full Access.
	turnPermission  string // sandbox and reviewer captured by the live turn
	fullTurn        string
	modeChange      int
	reviewerPending bool
	// kept is what the session is to be started with again. picked means the
	// person picked full access for this session: a thread that got it in any
	// other way is not kept in it.
	kept   chat.Settings
	picked bool
	// looked counts the lookups asked of Codex, and guested what the hidden
	// terminal program asked of it through gate.
	looked, guested int
	gate            *gateway
	// hello is what Codex answered to Relay's greeting, opened what it
	// answered when the thread was opened, and settled the thread's settings
	// as it last told them. The gateway answers with them.
	hello, opened, settled json.RawMessage
	// warnings are what Codex warned of in this session, kept for /warnings.
	warnings []chat.Row
	// began is the turn each message of the person's began, by the message's
	// item. It is empty for a message that joined a turn already under way.
	began map[string]string
	// queued are the messages that wait in Codex's queue for the turn to end.
	// written holds each of them as the person wrote it, by the same ID.
	// waiting are those Codex has not listed yet, by the ID it echoes back.
	queued  []chat.Queued
	written map[string]chat.Draft
	waiting map[string]chat.Draft
	// drafts is how each draft the person sent with attachments reads in the
	// conversation, by the ID Codex echoes it back under.
	drafts map[string]string
	// steered are the messages sent into a running turn that Codex has not
	// echoed back yet, in the order they were sent.
	steered []steer
	// turn is the turn Codex is in, and over is closed when it ends.
	turn string
	over chan struct{}
	// asks are the requests Codex waits on, by the ask item's ID, and shown
	// the ask items themselves, each kept so that its outcome can be added.
	asks  map[string]request
	shown map[string]chat.Item
	// steps are the tool items still running.
	steps map[string]chat.Item
	// writing are the replies and thoughts that arrive piece by piece, each
	// with the tool item of the helper that writes it.
	writing map[string]string
	// helpers are the threads of Codex's own helpers, each with the tool
	// item that stands for it.
	helpers map[string]string
	// helping are the threads other than the conversation's own that are in
	// a turn now.
	helping map[string]bool
	// done means the last turn ended and none has begun since.
	done bool
	// said is the last thing Codex said in the turn, and problem the last
	// error it gave for it.
	said, problem string
	// stopping means the person asked for the turn to stop.
	stopping bool
	// account and general are whose limits Codex last gave in full, and
	// which of them is the general allowance.
	account, general string
	notes            int
	failed           error
	// parity state: version, thread metadata, configurable status/title,
	// active goal, recent auto-review denials, side conversations, subagents,
	// live background terminals and rate limit readings.
	version, threadName, forkedFrom, gitBranch, activeGoal string
	statusLine, titleLine                                  []string
	planDone, planTotal                                    int
	lastLimits                                             []usage.Reading
	sides                                                  map[string]*sideSession
	denials                                                []deniedAction
	subagents                                              []subagentInfo
	subIndex                                               int
	bgTasks                                                []chat.BackgroundTask
}

// refusal is one side saying no to the other's request.
type refusal struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

// request is one thing Codex asked the person, kept until it is answered.
type request struct {
	// id is the ID Codex gave its request, as it wrote it.
	id     json.RawMessage
	method string
	// thread is the thread that waits for the answer.
	thread string
	// permissionTurn is set only for sandbox requests covered by Full Access.
	permissionTurn string
	// wire is the decision each answer stands for, as Codex listed it, and
	// labels how each answer reads.
	wire   map[string]json.RawMessage
	labels map[string]string
	// permissions are what a request for more access asked for.
	permissions json.RawMessage
	// questions are the IDs of what a question asked, in its order.
	questions []string
	// form is the form an MCP server asked for, when the request is one,
	// and asked the questions it was laid out as.
	form  *chat.Form
	asked *chat.Ask
}

// call is a request Relay makes, and reply its answer to one of Codex's.
type call struct {
	ID     int    `json:"id"`
	Method string `json:"method"`
	Params any    `json:"params,omitempty"`
}

type reply struct {
	ID     json.RawMessage `json:"id"`
	Result any             `json:"result,omitempty"`
	Error  *refusal        `json:"error,omitempty"`
}

// signedOut is what the person is told when Codex has no account to work with.
const signedOut = "Codex is signed out. Run codex in Terminal, sign in, then send your message again."

func (c *Chat) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

// Run starts Codex and returns when it has gone.
func (c *Chat) Run(ctx context.Context, to chat.Sink) error {
	if err := c.Launch.Check(); err != nil {
		return err
	}
	c.attach(to)
	c.prepare()
	if c.stage != nil {
		defer c.stage.Close()
	}
	cmd := exec.CommandContext(ctx, c.Launch.Executable, "app-server")
	cmd.Dir, cmd.Env, cmd.Stderr = c.Dir, c.Env, os.Stderr
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return fmt.Errorf("codex: %w", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return fmt.Errorf("codex: %w", err)
	}
	// Asked to stop, Codex is told to end its turn first, so that its own
	// record of the conversation ends cleanly. It leaves by itself once its
	// input closes.
	cmd.Cancel = func() error {
		c.stop()
		return stdin.Close()
	}
	cmd.WaitDelay = 5 * time.Second
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("codex: %w", err)
	}
	c.mu.Lock()
	c.stdin = stdin
	c.mu.Unlock()
	c.begin()

	lines := bufio.NewReader(stdout)
	for {
		line, err := lines.ReadBytes('\n')
		if len(line) > 1 {
			c.read(line)
		}
		if err != nil {
			break
		}
	}
	gone := cmd.Wait()
	c.mu.Lock()
	c.stdin = nil
	thread, failed := c.thread, c.failed
	c.mu.Unlock()
	if thread != "" {
		to.Report(events.Event{Kind: events.SessionEnded, Provider: Provider, Session: thread, Detail: "exit", Digest: digest([]byte("end " + thread + c.now().String()))})
	}
	if ctx.Err() != nil {
		// It was asked to stop, so how it left is no failure.
		gone, failed = nil, nil
	}
	if failed != nil {
		return failed
	}
	return gone
}

// attach says where the conversation is reported, before anything is.
func (c *Chat) attach(to chat.Sink) {
	c.to, c.dozing = to, map[string]bool{}
	c.commands.initialEffort = c.Launch.Effort
	c.kept = chat.Settings{Mode: c.Launch.Sandbox, Model: c.Launch.Model, Effort: c.Launch.Effort}
	c.picked = Open(c.Launch.Sandbox)
	c.calls = map[int]func(json.RawMessage, *refusal){}
	c.asks, c.shown, c.steps = map[string]request{}, map[string]chat.Item{}, map[string]chat.Item{}
	c.writing, c.helpers = map[string]string{}, map[string]string{}
}

// stop ends the turn Codex is in and gives it a moment to say that it did.
func (c *Chat) stop() {
	c.mu.Lock()
	over := c.over
	c.mu.Unlock()
	if over == nil || c.Interrupt() != nil {
		return
	}
	select {
	case <-over:
	case <-time.After(2 * time.Second):
	}
}

// write sends Codex one line.
func (c *Chat) write(v any) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.writeLocked(v)
}

func (c *Chat) writeLocked(v any) error {
	line, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if c.stdin == nil {
		return errors.New("Codex is not running")
	}
	_, err = c.stdin.Write(append(line, '\n'))
	return err
}

// call asks Codex for something. then is given the answer, or the refusal.
func (c *Chat) call(method string, params any, then func(json.RawMessage, *refusal)) error {
	c.mu.Lock()
	c.last++
	id := c.last
	c.mu.Unlock()
	return c.ask(id, method, params, then)
}

// asides is where the numbers of lookups begin.
const asides = 1 << 20

// lookup asks Codex something that is no part of the conversation, such as
// what this account can do. Lookups are numbered apart from the thread's own
// requests, so that one more or one fewer never moves the numbers the
// thread's requests are known by in Relay's recordings of Codex.
func (c *Chat) lookup(method string, params any, then func(json.RawMessage, *refusal)) error {
	c.mu.Lock()
	c.looked++
	id := asides + c.looked
	c.mu.Unlock()
	return c.ask(id, method, params, then)
}

// ask writes one request under an ID and keeps what to do with its answer.
func (c *Chat) ask(id int, method string, params any, then func(json.RawMessage, *refusal)) error {
	c.mu.Lock()
	c.calls[id] = then
	c.mu.Unlock()
	err := c.write(call{ID: id, Method: method, Params: params})
	if err != nil {
		c.mu.Lock()
		delete(c.calls, id)
		c.mu.Unlock()
	}
	return err
}

// begin opens the conversation: the greeting every client owes Codex, then
// the thread. Each step waits for the answer to the one before. A step that
// cannot be written means Codex has gone, which ends Run by itself.
func (c *Chat) begin() {
	// Codex asks every client for a name and version. They only label Relay
	// in Codex's own records.
	// Codex 0.177.4 gates thread/settings/update, including plan mode,
	// on this capability. No extra approval handlers are requested.
	client := map[string]any{
		"clientInfo":   map[string]string{"name": "relay", "title": "Relay", "version": "1"},
		"capabilities": map[string]bool{"experimentalApi": true, "requestAttestation": false},
	}
	_ = c.call("initialize", client, func(raw json.RawMessage, no *refusal) {
		if no != nil {
			c.fail(fmt.Errorf("codex: initialize refused: %s", no.Message))
			return
		}
		var initResp struct {
			UserAgent string `json:"userAgent"`
		}
		c.mu.Lock()
		c.hello = slices.Clone(raw)
		if json.Unmarshal(raw, &initResp) == nil && initResp.UserAgent != "" {
			c.version = initResp.UserAgent
		}
		c.mu.Unlock()
		_ = c.write(struct {
			Method string `json:"method"`
		}{"initialized"})
		// Relay has no use for the reset credits, so it spares Codex that lookup.
		_ = c.call("account/rateLimits/read", map[string]bool{"excludeResetCreditDetails": true}, c.limits)
		c.open()
	})
}

// open starts a thread, or takes up the one to carry on. Codex asks on
// request in every sandbox but full access, which the person picks knowing
// that Codex asks for nothing there.
func (c *Chat) open() {
	method, source := "thread/start", "startup"
	params := map[string]any{"approvalPolicy": approval(c.Launch.Sandbox), "sandbox": c.Launch.Sandbox}
	if c.Launch.Unattended {
		params["approvalsReviewer"] = "auto_review"
	}
	if c.Dir != "" {
		params["cwd"] = c.Dir
	}
	if c.Launch.Model != "" {
		params["model"] = c.Launch.Model
	}
	if c.Launch.DeveloperInstructions != "" {
		params["developerInstructions"] = c.Launch.DeveloperInstructions
	}
	if c.Launch.MCPCommand != "" {
		// A checker's report changes nothing outside Relay, so Codex does
		// not ask the person first.
		approved := map[string]any{}
		if c.Launch.Unattended {
			approved["relay_report"] = map[string]string{"approval_mode": "approve"}
		}
		params["config"] = map[string]any{
			"mcp_servers": map[string]any{
				"relay": map[string]any{
					"command": c.Launch.MCPCommand,
					"args":    c.Launch.MCPArgs,
					"tools":   approved,
				},
			},
		}
	}
	if c.Launch.Resume != "" {
		method, source = "thread/resume", "resume"
		// The earlier turns are read a page at a time afterwards. Codex no
		// longer gives them whole with the thread.
		params["threadId"], params["excludeTurns"] = c.Launch.Resume, true
		if c.Launch.Fork {
			// Codex copies the thread and answers with the copy.
			method = "thread/fork"
		}
	}
	_ = c.call(method, params, func(result json.RawMessage, no *refusal) {
		var opened struct {
			Thread struct {
				ID         string `json:"id"`
				Name       string `json:"name"`
				ForkedFrom string `json:"forkedFromId"`
				GitInfo    struct {
					Branch string `json:"branch"`
				} `json:"gitInfo"`
			} `json:"thread"`
			Cwd      string   `json:"cwd"`
			Model    string   `json:"model"`
			Effort   string   `json:"reasoningEffort"`
			Tier     string   `json:"serviceTier"`
			Provider string   `json:"modelProvider"`
			Sources  []string `json:"instructionSources"`
		}
		switch {
		case no != nil:
			c.fail(fmt.Errorf("codex: %s refused: %s", method, no.Message))
			return
		case json.Unmarshal(result, &opened) != nil:
			c.fail(fmt.Errorf("codex: %s gave no thread", method))
			return
		case !events.SafeID(opened.Thread.ID):
			// Stored, the ID is given back to Codex when the session is resumed.
			c.fail(fmt.Errorf("codex: %s: %w", method, events.ErrUnsafeID))
			return
		}
		thread := opened.Thread.ID
		c.mu.Lock()
		c.thread, c.root, c.permission = thread, opened.Cwd, c.Launch.Sandbox
		c.opened = slices.Clone(result)
		c.threadName, c.forkedFrom, c.gitBranch = opened.Thread.Name, opened.Thread.ForkedFrom, opened.Thread.GitInfo.Branch
		c.commands.model, c.commands.effort, c.commands.tier = opened.Model, opened.Effort, opened.Tier
		c.commands.provider, c.commands.sources = opened.Provider, opened.Sources
		if c.commands.initialEffort != "" {
			c.commands.effort = c.commands.initialEffort
		}
		if c.root == "" {
			c.root = c.Dir
		}
		c.mu.Unlock()
		c.allowed(result)
		c.to.Report(events.Event{Kind: events.SessionStarted, Provider: Provider, Session: thread, Detail: source, Digest: digest([]byte("start " + thread + c.now().String()))})
		if c.Launch.Resume == "" {
			c.admit()
			return
		}
		c.history(thread, "")
	})
}

// admit lets the person in: the thread takes messages from here on. One sent
// while Codex was still starting goes first.
func (c *Chat) admit() {
	c.mu.Lock()
	c.ready = true
	held := c.held
	c.held = nil
	c.mu.Unlock()
	c.discover()
	c.publishAround()
	c.to.State(chat.State{Status: chat.StatusIdle})
	for _, text := range held {
		if err := c.Send(text); err != nil {
			c.notice("", "Codex did not take the message: "+err.Error())
		}
	}
	if c.stage != nil {
		c.stage.Learn()
	}
}

// fail gives up on a conversation that could not be opened. Codex leaves
// once its input closes, and Run returns why.
func (c *Chat) fail(err error) {
	c.mu.Lock()
	c.failed = err
	closer, _ := c.stdin.(io.Closer)
	c.mu.Unlock()
	if closer != nil {
		_ = closer.Close()
	}
}

// history shows the earlier part of a conversation that is being carried on,
// as Codex itself keeps it, a page of turns at a time. Relay stores none of
// it. A page that cannot be read ends the history there: the thread carries
// on without it.
func (c *Chat) history(thread, cursor string) {
	params := map[string]any{"threadId": thread, "sortDirection": "asc", "itemsView": "full"}
	if cursor != "" {
		params["cursor"] = cursor
	}
	err := c.call("thread/turns/list", params, func(result json.RawMessage, no *refusal) {
		var page struct {
			Data []turn `json:"data"`
			Next string `json:"nextCursor"`
		}
		if no != nil || json.Unmarshal(result, &page) != nil {
			c.admit()
			return
		}
		for _, t := range page.Data {
			for _, item := range t.Items {
				c.item(item, thread, t.ID, past, nil)
			}
			switch t.Status {
			case "interrupted":
				c.notice("notice:"+t.ID, stoppedNote)
			case "failed":
				c.notice("notice:"+t.ID, t.Error.text())
			}
		}
		if page.Next != "" && page.Next != cursor {
			c.history(thread, page.Next)
			return
		}
		c.admit()
	})
	if err != nil {
		c.admit()
	}
}

// Send gives Codex a message from the person. Codex takes a message sent
// during a turn into that turn, so one request serves for both: it starts a
// turn when Codex is at rest and adds to the turn when it is not.
func (c *Chat) Send(text string) error {
	if strings.TrimSpace(text) == "" {
		return errors.New("write a message first")
	}
	c.mu.Lock()
	running, ready := c.stdin != nil, c.ready
	if running && !ready {
		c.held = append(c.held, text)
	}
	c.mu.Unlock()
	switch {
	case !running:
		return errors.New("Codex is not running")
	case !ready:
		return nil
	}
	return c.sendInput([]map[string]string{{"type": "text", "text": text}})
}

func (c *Chat) sendInput(input []map[string]string) error {
	c.mu.Lock()
	thread, effort := c.thread, c.commands.initialEffort
	c.mu.Unlock()
	params := map[string]any{
		"threadId": thread,
		"input":    input,
		// Without this Codex keeps its reasoning to itself, and the
		// conversation has no thinking to show.
		"summary": "auto",
	}
	if effort != "" {
		params["effort"] = effort
	}
	c.mu.Lock()
	c.done = false
	c.mu.Unlock()
	err := c.call("turn/start", params, c.taken)
	if err == nil {
		c.resume()
	}
	return err
}

// taken reads what Codex answered to a message: the turn it went into.
func (c *Chat) taken(result json.RawMessage, no *refusal) {
	if no != nil {
		c.mu.Lock()
		busy := c.turn != ""
		c.mu.Unlock()
		c.notice("", "Codex did not take the message: "+no.Message)
		if !busy {
			c.rest()
		}
		return
	}
	var started struct {
		Turn turn `json:"turn"`
	}
	if json.Unmarshal(result, &started) == nil {
		c.enter(started.Turn.ID)
	}
}

// enter notes the turn Codex is in.
func (c *Chat) enter(turn string) {
	if turn == "" {
		return
	}
	c.mu.Lock()
	if c.turn != turn {
		c.turnPermission = firstText(c.permission, c.Launch.Sandbox)
		c.fullTurn, c.reviewerPending, c.stopping = "", false, false
	}
	c.turn, c.done = turn, false
	if c.over == nil {
		c.over = make(chan struct{})
	}
	c.mu.Unlock()
	c.publishModes()
}

// Interrupt stops the turn Codex is in. With no turn there is nothing to stop.
func (c *Chat) Interrupt() error {
	c.mu.Lock()
	thread, turn := c.thread, c.turn
	c.mu.Unlock()
	return c.interruptTurn(thread, turn, "")
}

// A delayed settings reply must never stop a replacement turn. A refused
// interrupt leaves the current sandbox in force and the stop button usable.
func (c *Chat) interruptTurn(thread, turn, nextMode string) error {
	c.mu.Lock()
	if turn == "" || c.thread != thread || c.turn != turn || c.stopping {
		c.mu.Unlock()
		return nil
	}
	c.stopping = true
	c.mu.Unlock()
	failed := func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.thread != thread || c.turn != turn {
			return false
		}
		c.stopping = false
		return true
	}
	err := c.call("turn/interrupt", map[string]string{"threadId": thread, "turnId": turn}, func(_ json.RawMessage, no *refusal) {
		if no != nil {
			if failed() {
				text := "Codex could not stop this turn. "
				if nextMode != "" {
					text += "The new sandbox applies on the next turn. "
				}
				c.notice("", text+no.Message)
			}
		} else if nextMode != "" {
			c.note("", "Switching to "+nextMode+". Send a message to continue in the new sandbox.", false)
		}
	})
	if err != nil {
		failed()
	}
	return err
}

// Answer gives Codex the person's answer to something it asked.
func (c *Chat) Answer(a chat.Command) error {
	c.mu.Lock()
	asked, waiting := c.asks[a.Ask]
	delete(c.asks, a.Ask)
	c.mu.Unlock()
	if !waiting {
		return errors.New("Codex is no longer waiting for that answer")
	}
	again := func() {
		c.mu.Lock()
		c.asks[a.Ask] = asked
		c.mu.Unlock()
	}
	result, said := asked.answer(a)
	if result == nil {
		again()
		return errors.New("that is not one of the answers")
	}
	if err := c.write(reply{ID: asked.id, Result: result}); err != nil {
		again()
		return err
	}
	c.settle(a.Ask, said)
	c.resume()
	return nil
}

// answer puts the person's answer in the form Codex takes for what it
// asked, and says how the conversation words it. Nil means the answer is
// not one Codex offered.
func (r request) answer(a chat.Command) (result any, said string) {
	said = r.labels[a.Option]
	switch r.method {
	case "mcpServer/elicitation/request":
		switch {
		case r.wire != nil:
			if picked, offered := r.wire[a.Option]; offered {
				return picked, said
			}
		case r.form == nil && (a.Option == "accept" || a.Option == "decline" || a.Option == "cancel"):
			return map[string]any{"action": a.Option, "content": nil, "_meta": nil}, said
		case r.form != nil && a.Option == optionDeny:
			return map[string]any{"action": "decline", "content": nil, "_meta": nil}, "Skipped"
		case r.form != nil:
			content, err := r.form.Content(r.asked, a)
			if err != nil {
				return nil, ""
			}
			return map[string]any{"action": "accept", "content": content, "_meta": nil}, "Answered"
		}
		return nil, ""
	case "item/tool/requestUserInput":
		answers, told := map[string]map[string][]string{}, []string{}
		for _, question := range r.questions {
			picked := append([]string{}, a.Answers[question]...)
			if text := strings.TrimSpace(a.Text); len(picked) == 0 && text != "" {
				picked = []string{text}
			}
			answers[question] = map[string][]string{"answers": picked}
			if len(picked) > 0 {
				told = append(told, strings.Join(picked, ", "))
			}
		}
		if len(told) == 0 {
			return nil, ""
		}
		return map[string]any{"answers": answers}, strings.Join(told, " · ")
	case "item/permissions/requestApproval":
		// Codex is granted what it asked for or nothing. Relay never widens
		// a request.
		granted := struct {
			Permissions json.RawMessage `json:"permissions"`
			Scope       string          `json:"scope"`
			Strict      bool            `json:"strictAutoReview,omitempty"`
		}{r.permissions, "turn", false}
		switch a.Option {
		case optionAllow:
		case optionStrict:
			granted.Strict = true
		case optionAlways:
			granted.Scope = "session"
		case optionDeny:
			granted.Permissions = nil
		default:
			return nil, ""
		}
		if len(granted.Permissions) == 0 {
			granted.Permissions = json.RawMessage(`{}`)
		}
		return granted, said
	case "execCommandApproval", "applyPatchApproval":
		// The older requests have their own words for the same answers.
		why := "The person said no to this."
		if text := strings.TrimSpace(a.Text); text != "" {
			why = text
		}
		decision, known := map[string]any{
			optionAllow: "approved", optionAlways: "approved_for_session", optionCancel: "abort",
			optionDeny: map[string]any{"denied": map[string]string{"rejection": why}},
		}[a.Option]
		if !known {
			return nil, ""
		}
		return map[string]any{"decision": decision}, said
	}
	// The decision goes back as Codex listed it. One that also changes what
	// Codex asks about in future is Codex's own to keep.
	decision, offered := r.wire[a.Option]
	if !offered {
		return nil, ""
	}
	return map[string]any{"decision": decision}, said
}

// settle marks an ask as answered. An ask Codex no longer waits on stays in
// the conversation, saying what became of it.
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
	c.publishAround()
}

// resume says what Codex is doing: waiting, as long as anything it asked is
// unanswered, and otherwise working, or done once the turn has ended. A
// helper may ask, and may still work, after the turn that started it.
func (c *Chat) resume() {
	state := chat.State{Status: chat.StatusWorking}
	c.mu.Lock()
	if c.done && c.turn == "" {
		state.Status = chat.StatusDone
		for thread := range c.helping {
			_, ours := c.helpers[thread]
			state.Background = state.Background || ours
		}
	}
	kind := ""
	for _, item := range c.shown {
		// An approval and a question waiting together count as an approval.
		if kind != chat.AskPermission {
			kind = item.Ask.Kind
		}
		state = chat.State{Status: chat.StatusBlocked, Kind: kind}
	}
	c.mu.Unlock()
	c.to.State(state)
}

// stoppedNote is what a turn the person stopped says of itself.
const stoppedNote = "Stopped."

// notice tells the person something nobody said. Without an ID it gets one
// of its own.
func (c *Chat) notice(id, text string) {
	c.note(id, text, text != stoppedNote)
}

func (c *Chat) note(id, text string, warn bool) {
	if id == "" {
		c.mu.Lock()
		c.notes++
		id = "notice:" + strconv.Itoa(c.notes)
		c.mu.Unlock()
	}
	c.to.Put(chat.Item{ID: id, Kind: chat.KindNotice, Text: text, Warn: warn, Done: true})
}

// message is one line Codex writes: an answer to a request of Relay's, a
// notice, or a request of its own, which has both an ID and a method.
type message struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
	Result json.RawMessage `json:"result"`
	Error  *refusal        `json:"error"`
}

// turn is one turn of a thread.
type turn struct {
	ID     string            `json:"id"`
	Status string            `json:"status"`
	Error  *failure          `json:"error"`
	Items  []json.RawMessage `json:"items"`
}

// failure is why a turn failed.
type failure struct {
	Message string          `json:"message"`
	Info    json.RawMessage `json:"codexErrorInfo"`
}

// text is the failure in Codex's own words.
func (f *failure) text() string {
	if f == nil || strings.TrimSpace(f.Message) == "" {
		return "Codex could not finish this turn."
	}
	return strings.TrimSpace(f.Message)
}

// unsigned reports whether a turn failed because nobody is signed in. Codex
// either says so, or passes on the 401 its service answered with.
func (f *failure) unsigned() bool {
	if f == nil {
		return false
	}
	var word string
	if json.Unmarshal(f.Info, &word) == nil {
		return word == "unauthorized"
	}
	var passed map[string]struct {
		Status int `json:"httpStatusCode"`
	}
	if json.Unmarshal(f.Info, &passed) != nil {
		return false
	}
	for _, from := range passed {
		if from.Status == 401 {
			return true
		}
	}
	return false
}

// read takes in one line from Codex.
func (c *Chat) read(line []byte) {
	var m message
	if json.Unmarshal(line, &m) != nil {
		return
	}
	named := len(m.ID) > 0 && string(m.ID) != "null"
	switch {
	case m.Method != "" && named:
		c.asked(m, line)
	case m.Method != "":
		c.told(m, line)
		c.mu.Lock()
		gate := c.gate
		c.mu.Unlock()
		if gate != nil {
			gate.overheard(m.Method, bytes.TrimSpace(line))
		}
	case named:
		id, err := strconv.Atoi(string(m.ID))
		if err != nil {
			return
		}
		c.mu.Lock()
		then := c.calls[id]
		delete(c.calls, id)
		c.mu.Unlock()
		if then != nil {
			then(m.Result, m.Error)
		}
	}
}

// told takes in a notice. Codex sends many kinds, and the ones Relay has no
// use for are passed over.
func (c *Chat) told(m message, line []byte) {
	var p struct {
		Thread     string          `json:"threadId"`
		TurnID     string          `json:"turnId"`
		Turn       turn            `json:"turn"`
		Item       json.RawMessage `json:"item"`
		ItemID     string          `json:"itemId"`
		Delta      string          `json:"delta"`
		Part       int             `json:"summaryIndex"`
		Message    string          `json:"message"`
		Changes    []change        `json:"changes"`
		Request    json.RawMessage `json:"requestId"`
		Limits     json.RawMessage `json:"rateLimits"`
		TokenUsage tokenUsage      `json:"tokenUsage"`
		Error      *failure        `json:"error"`
		WillRetry  bool            `json:"willRetry"`
		Why        string          `json:"explanation"`
		Plan       []struct {
			Step   string `json:"step"`
			Status string `json:"status"`
		} `json:"plan"`
	}
	// A kind of notice Relay does not read may use one of these names for
	// something else. What could be read is enough.
	_ = json.Unmarshal(m.Params, &p)
	c.mu.Lock()
	main := p.Thread == c.thread
	if main && m.Method == "thread/tokenUsage/updated" {
		c.commands.usage = p.TokenUsage
		c.counted(p.TurnID, p.TokenUsage)
	}
	c.mu.Unlock()
	if main && m.Method == "thread/tokenUsage/updated" {
		c.publishAround()
	}
	// Route ephemeral /side and /recap forked threads directly to their cards.
	if p.Thread != "" && !main && c.handleSideEvent(m.Method, p.Thread, p.Delta, p.Item) {
		return
	}
	if main && c.stage != nil && strings.HasPrefix(m.Method, "item/") {
		c.mirror.hear(m.Params)
	}
	switch m.Method {
	case "thread/name/updated":
		if main {
			var n struct {
				Name string `json:"threadName"`
			}
			if json.Unmarshal(m.Params, &n) == nil {
				c.mu.Lock()
				c.threadName = n.Name
				c.mu.Unlock()
				c.publishAround()
			}
		}
	case "item/commandExecution/terminalInteraction":
		var ti struct {
			ProcessID string `json:"processId"`
			Command   string `json:"command"`
			Stdin     string `json:"stdin"`
		}
		if json.Unmarshal(m.Params, &ti) == nil {
			title := firstText(ti.Command, ti.ProcessID)
			out := ""
			if strings.TrimSpace(ti.Stdin) != "" {
				out = "└ " + strings.TrimSpace(ti.Stdin)
			}
			tool := chat.Tool{Verb: "Interacted with background terminal", Title: title, Output: out, Status: chat.ToolOK}
			c.to.Put(chat.Item{ID: "term:" + strconv.Itoa(c.next()), Kind: chat.KindTool, Tool: &tool, Done: true, AtMs: c.now().UnixMilli()})
		}
	case "item/autoApprovalReview/completed":
		if one, denied := denial(m.Params); denied {
			c.mu.Lock()
			c.denials = append(c.denials, one)
			c.mu.Unlock()
		}
	case "account/login/completed":
		var done struct {
			Success bool   `json:"success"`
			Error   string `json:"error"`
		}
		if json.Unmarshal(m.Params, &done) == nil {
			if done.Error != "" {
				c.notice("", "Codex sign-in failed: "+done.Error)
			} else if done.Success {
				c.note("", "Signed in to Codex.", false)
			}
		}
	case "warning", "configWarning", "deprecationNotice", "guardianWarning":
		// Codex's terminal keeps these for /warnings.
		var w struct {
			Thread  *string `json:"threadId"`
			Message string  `json:"message"`
			Summary string  `json:"summary"`
			Details *string `json:"details"`
		}
		if json.Unmarshal(m.Params, &w) == nil && (w.Thread == nil || *w.Thread == c.thread) {
			row := chat.Row{Label: map[string]string{"warning": "Warning", "configWarning": "Config", "deprecationNotice": "Deprecated", "guardianWarning": "Auto review"}[m.Method], Value: firstText(w.Message, w.Summary), Warn: true}
			if w.Details != nil {
				row.Note = *w.Details
			}
			if row.Value != "" {
				c.mu.Lock()
				if len(c.warnings) < 100 {
					c.warnings = append(c.warnings, row)
				}
				c.mu.Unlock()
			}
		}
	case "skills/changed":
		if c.thread != "" {
			c.loadSkills()
		}
	case "thread/settings/updated":
		if main {
			c.settingsUpdated(m.Params)
		}
	case "thread/goal/updated", "thread/goal/cleared":
		if main {
			c.goalUpdated(m.Params, line)
		}
	case "thread/queue/changed":
		if main {
			c.queueChanged()
		}
	case "turn/started":
		// A helper's turns are its own. Only the thread's turn is the
		// person's.
		if main {
			c.enter(p.Turn.ID)
			c.resume()
		} else {
			c.helps(p.Thread, true)
		}
	case "turn/completed":
		if main {
			c.ended(p.Turn, line)
		} else {
			c.helps(p.Thread, false)
		}
	case "item/started":
		c.item(p.Item, p.Thread, p.TurnID, began, line)
	case "item/completed":
		c.item(p.Item, p.Thread, p.TurnID, finished, line)
	case "item/agentMessage/delta", "item/plan/delta":
		c.grow(p.Thread, p.ItemID, chat.KindText, p.Delta)
	case "item/reasoning/summaryTextDelta":
		// Only the summary is shown. The reasoning itself, which comes as
		// item/reasoning/textDelta, is never read.
		c.grow(p.Thread, p.ItemID, chat.KindThinking, p.Delta)
	case "item/reasoning/summaryPartAdded":
		c.mu.Lock()
		_, writing := c.writing[p.ItemID]
		c.mu.Unlock()
		if writing && p.Part > 0 {
			c.to.Append(p.ItemID, "\n\n")
		}
	case "item/commandExecution/outputDelta":
		c.output(p.ItemID, p.Delta)
	case "item/mcpToolCall/progress":
		c.output(p.ItemID, p.Message+"\n")
	case "item/fileChange/patchUpdated":
		c.mu.Lock()
		item, running := c.steps[p.ItemID]
		if running {
			tool := changed(p.Changes, c.root)
			tool.Status = chat.ToolRunning
			item.Tool = &tool
			c.steps[p.ItemID] = item
		}
		c.mu.Unlock()
		if running {
			c.to.Put(item)
		}
	case "turn/plan/updated":
		parent, ours := c.where(p.Thread)
		if !ours || len(p.Plan) == 0 {
			return
		}
		// The plan is shown as the checklist Codex's terminal titles
		// "Updated Plan", with what Codex says about the change.
		var list []chat.Task
		for _, part := range p.Plan {
			state := map[string]string{"completed": chat.TaskDone, "inProgress": chat.TaskActive}[part.Status]
			if state == "" {
				state = chat.TaskPending
			}
			list = append(list, chat.Task{Text: part.Step, State: state})
		}
		// One item a turn, which each new form of the plan takes the place of.
		doneCount := 0
		for _, one := range list {
			if one.State == chat.TaskDone {
				doneCount++
			}
		}
		if main {
			c.mu.Lock()
			c.planDone, c.planTotal = doneCount, len(list)
			c.mu.Unlock()
			c.publishAround()
		}
		tool := chat.Tool{Verb: "Updated Plan", Output: strings.TrimSpace(p.Why), Status: chat.ToolOK}
		c.to.Put(chat.Item{ID: "plan:" + p.TurnID, Kind: chat.KindTool, Tool: &tool, Tasks: list, Done: true, Parent: parent})
	case "serverRequest/resolved":
		c.mu.Lock()
		ask := ""
		for id, waiting := range c.asks {
			if bytes.Equal(waiting.id, p.Request) {
				ask = id
			}
		}
		delete(c.asks, ask)
		c.mu.Unlock()
		if ask != "" {
			c.settle(ask, "No longer needed")
			c.resume()
		}
	case "account/rateLimits/updated":
		c.limit(p.Limits)
	case "error":
		// Codex tries again by itself first. Only what it gives up on is
		// kept, for the end of the turn to tell.
		if main && !p.WillRetry && p.Error != nil {
			c.mu.Lock()
			c.problem = p.Error.text()
			c.mu.Unlock()
		}
	}
}

// where says whether a thread is part of this conversation, and which tool
// item its entries belong under: none for the thread itself, the helper's
// for a helper Codex started.
func (c *Chat) where(thread string) (parent string, ours bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if thread == "" || thread == c.thread {
		return "", true
	}
	parent, ours = c.helpers[thread]
	return parent, ours
}

// When an item is taken in: as Codex begins it, as it finishes it, or as a
// part of the history, which reports nothing.
const (
	began = iota
	finished
	past
)

// item takes in one entry of a thread. A kind Relay does not show is
// passed over.
func (c *Chat) item(raw json.RawMessage, thread, turn string, when int, line []byte) {
	var head struct {
		Type      string `json:"type"`
		ID        string `json:"id"`
		Started   int64  `json:"startedAtMs"`
		Completed int64  `json:"completedAtMs"`
	}
	if json.Unmarshal(raw, &head) != nil || head.ID == "" {
		return
	}
	parent, ours := c.where(thread)
	if !ours {
		return
	}
	c.mu.Lock()
	session, root := c.thread, c.root
	c.mu.Unlock()
	// History is shown at the time it happened.
	var at int64
	if when == past {
		at = head.Started
	}
	switch head.Type {
	case "userMessage":
		var m struct {
			Client  string `json:"clientId"`
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
		}
		if when == began || json.Unmarshal(raw, &m) != nil {
			return
		}
		imageTotal := 0
		for _, part := range m.Content {
			if part.Type == "image" {
				imageTotal++
			}
		}
		imageIndex := 0
		var parts []string
		for _, part := range m.Content {
			switch part.Type {
			case "text":
				parts = append(parts, part.Text)
			case "image":
				imageIndex++
				if imageTotal > 1 {
					parts = append(parts, fmt.Sprintf("[Image #%d]", imageIndex))
				} else {
					parts = append(parts, "[Image]")
				}
			}
		}
		text := strings.Join(parts, "\n")
		// A draft sent with attachments is shown as the person wrote it,
		// with each attachment by name.
		c.mu.Lock()
		if shown, known := c.drafts[m.Client]; known && m.Client != "" {
			text = shown
			delete(c.drafts, m.Client)
		}
		delete(c.waiting, m.Client)
		c.steered = slices.DeleteFunc(c.steered, func(s steer) bool { return s.id == m.Client })
		c.mu.Unlock()
		if strings.TrimSpace(text) == "" {
			return
		}
		c.to.Put(chat.Item{ID: "user:" + head.ID, Kind: chat.KindUser, Text: text, Done: true, Parent: parent, AtMs: at})
		if parent == "" && turn != "" {
			// The turn a message of the person's began is where the thread
			// is taken back to when they go back to that message.
			c.mu.Lock()
			if c.began == nil {
				c.began = map[string]string{}
			}
			opened := turn
			for item, other := range c.began {
				if other == turn && item != "user:"+head.ID {
					opened = ""
				}
			}
			c.began["user:"+head.ID] = opened
			c.mu.Unlock()
		}
		if when == finished && parent == "" {
			c.to.Report(events.Event{Kind: events.PromptSubmitted, Provider: Provider, Session: session, Turn: turn, Digest: digest(line)})
			c.resume()
		}
	case "agentMessage", "plan":
		var m struct {
			Text string `json:"text"`
		}
		// A reply is shown when its first piece comes, not when Codex
		// begins it: some stay empty.
		if when == began || json.Unmarshal(raw, &m) != nil {
			return
		}
		empty := strings.TrimSpace(m.Text) == ""
		c.mu.Lock()
		_, streamed := c.writing[head.ID]
		delete(c.writing, head.ID)
		if when == finished && parent == "" && head.Type == "agentMessage" && !empty {
			c.said = m.Text
		}
		c.mu.Unlock()
		switch {
		case !empty:
			c.to.Put(chat.Item{ID: head.ID, Kind: chat.KindText, Text: m.Text, Done: true, Parent: parent, AtMs: at})
		case streamed:
			c.to.Finish(head.ID)
		}
	case "reasoning":
		var m struct {
			Summary []string `json:"summary"`
		}
		if when == began || json.Unmarshal(raw, &m) != nil {
			return
		}
		c.mu.Lock()
		_, streamed := c.writing[head.ID]
		delete(c.writing, head.ID)
		c.mu.Unlock()
		if streamed {
			c.to.Finish(head.ID)
			return
		}
		// Only the summary: what Codex gives as content is the reasoning itself.
		text := strings.TrimSpace(strings.Join(m.Summary, "\n\n"))
		if text == "" {
			return
		}
		thought := chat.Item{ID: head.ID, Kind: chat.KindThinking, Text: text, Done: true, Parent: parent, AtMs: head.Started}
		if head.Started > 0 && head.Completed > head.Started {
			thought.TookMs = head.Completed - head.Started
		}
		c.to.Put(thought)
	case "enteredReviewMode", "exitedReviewMode":
		var review struct {
			Review string `json:"review"`
		}
		if when != began && json.Unmarshal(raw, &review) == nil && review.Review != "" {
			c.to.Put(chat.Item{ID: head.ID, Kind: chat.KindText, Text: review.Review, Done: true, Parent: parent, AtMs: at})
		}
	case "contextCompaction":
		if when != began {
			c.note(head.ID, "Codex compacted the conversation.", false)
		}
	case "subAgentActivity":
		if when != began {
			c.helper(raw, session, turn, parent, when, at, line)
		}
	default:
		if head.Type == "sleep" && parent == "" {
			c.mu.Lock()
			if c.dozing[head.ID] = when == began; !c.dozing[head.ID] {
				delete(c.dozing, head.ID)
			}
			c.mu.Unlock()
			defer c.publishAround()
		}
		tool, name, status, shown := step(head.Type, raw, root)
		if !shown {
			return
		}
		item := chat.Item{ID: head.ID, Kind: chat.KindTool, Tool: &tool, Parent: parent, AtMs: at}
		switch when {
		case began:
			tool.Status = chat.ToolRunning
			c.mu.Lock()
			c.steps[head.ID] = item
			if head.Type == "collabAgentToolCall" {
				c.lead(raw, head.ID)
			}
			c.mu.Unlock()
			c.to.Put(item)
			c.to.Report(events.Event{Kind: events.ToolStarted, Provider: Provider, Session: session, Turn: turn, Tool: name, ToolUse: head.ID, Detail: tool.External(), Digest: digest(line)})
		case finished:
			if tool.Status = outcome(status); tool.Status == chat.ToolRunning {
				tool.Status = chat.ToolOK
			}
			c.mu.Lock()
			// What a command printed as it ran stands when Codex does not
			// give it again whole.
			if running, known := c.steps[head.ID]; known && tool.Output == "" {
				tool.Output = strings.TrimRight(running.Tool.Output, "\n")
			}
			delete(c.steps, head.ID)
			if head.Type == "collabAgentToolCall" {
				c.lead(raw, head.ID)
			}
			c.mu.Unlock()
			item.Done = true
			c.to.Put(item)
			kind := events.ToolFinished
			if tool.Status != chat.ToolOK {
				kind = events.ToolFailed
			}
			c.to.Report(events.Event{Kind: kind, Provider: Provider, Session: session, Turn: turn, Tool: name, ToolUse: head.ID, Digest: digest(line)})
		case past:
			// A step still running in the history was cut short. How it
			// ended is not known.
			if tool.Status = outcome(status); tool.Status == chat.ToolRunning {
				tool.Status = ""
			}
			item.Done = true
			c.to.Put(item)
		}
	}
}

// lead notes the threads of the helpers a step started, so that what they
// do is shown under it. The lock is held.
func (c *Chat) lead(raw json.RawMessage, id string) {
	var m struct {
		Tool    string   `json:"tool"`
		Threads []string `json:"receiverThreadIds"`
	}
	if json.Unmarshal(raw, &m) != nil || m.Tool != "spawnAgent" {
		return
	}
	for _, thread := range m.Threads {
		if _, known := c.helpers[thread]; !known {
			c.helpers[thread] = id
		}
	}
}

// helper takes in what Codex says of a helper of its own: that it started
// one, and that the helper is done. The helper is one tool item, and what it
// does in its own thread is shown under it.
func (c *Chat) helper(raw json.RawMessage, session, turn, parent string, when int, at int64, line []byte) {
	var m struct {
		Kind   string `json:"kind"`
		Thread string `json:"agentThreadId"`
		Path   string `json:"agentPath"`
		Role   string `json:"agentRole"`
	}
	if json.Unmarshal(raw, &m) != nil || m.Thread == "" {
		return
	}
	// Codex names a helper by its place under the first one: /root/name.
	name := path.Base(m.Path)
	if m.Path == "" {
		name = "a helper"
	}
	tool := chat.Tool{Verb: "Delegated", Title: name, AgentType: m.Role}
	c.mu.Lock()
	idx := slices.IndexFunc(c.subagents, func(s subagentInfo) bool { return s.ThreadID == m.Thread })
	if idx >= 0 {
		c.subagents[idx].Status = m.Kind
		if m.Role != "" {
			c.subagents[idx].Role = m.Role
		}
	} else {
		c.subagents = append(c.subagents, subagentInfo{ThreadID: m.Thread, Name: name, Role: m.Role, Status: m.Kind})
	}
	c.mu.Unlock()
	kind := events.HelperEnded
	switch m.Kind {
	case "started":
		kind, tool.Status = events.HelperStarted, chat.ToolRunning
		if when == past {
			tool.Status = ""
		}
	case "completed":
		tool.Status = chat.ToolOK
	case "interrupted":
		tool.Status = chat.ToolFailed
	default:
		return
	}
	id := "agent:" + m.Thread
	item := chat.Item{ID: id, Kind: chat.KindTool, Tool: &tool, Parent: parent, Done: tool.Status != chat.ToolRunning, AtMs: at}
	c.mu.Lock()
	known, led := c.helpers[m.Thread]
	if !led {
		c.helpers[m.Thread], known = id, id
	}
	// A helper that a step of its own already stands for is not shown twice.
	own := known == id
	if own && !item.Done {
		c.steps[id] = item
	} else if own {
		delete(c.steps, id)
	}
	c.mu.Unlock()
	if own {
		c.to.Put(item)
	}
	if when != past {
		c.to.Report(events.Event{Kind: kind, Provider: Provider, Session: session, Turn: turn, Helper: m.Thread, Digest: digest(line)})
	}
}

// grow adds a piece to a reply or a thought as Codex writes it. The item is
// shown when its first piece comes.
func (c *Chat) grow(thread, id, kind, piece string) {
	parent, ours := c.where(thread)
	if !ours || id == "" || piece == "" {
		return
	}
	c.mu.Lock()
	_, writing := c.writing[id]
	c.writing[id] = parent
	c.mu.Unlock()
	if writing {
		c.to.Append(id, piece)
		return
	}
	c.to.Put(chat.Item{ID: id, Kind: kind, Text: piece, Parent: parent})
}

// output adds to what a running step printed. Relay keeps its own copy,
// because Codex does not always give the whole again when the step ends. A
// command the turn left behind may go on printing, and is no longer heard.
func (c *Chat) output(id, text string) {
	c.mu.Lock()
	item, running := c.steps[id]
	if running && item.Tool != nil {
		tool := *item.Tool
		tool.Output = chat.Clip(tool.Output + text)
		item.Tool = &tool
		c.steps[id] = item
	}
	c.mu.Unlock()
	if running {
		c.to.Output(id, text)
	}
}

// ended takes in the end of a turn.
func (c *Chat) ended(t turn, line []byte) {
	c.mu.Lock()
	session, stopped, said, problem := c.thread, c.stopping, c.said, c.problem
	c.stopping, c.said, c.problem, c.turn, c.done = false, "", "", "", true
	c.fullTurn, c.turnPermission = "", ""
	if c.over != nil {
		close(c.over)
		c.over = nil
	}
	var unread []string
	c.steered = slices.DeleteFunc(c.steered, func(s steer) bool {
		if s.turn == t.ID {
			unread = append(unread, s.text)
		}
		return s.turn == t.ID
	})
	model := c.commands.model
	c.mu.Unlock()
	c.publishModes()
	c.leave(session)
	used, before := c.turnSpent(t.ID)
	spent := func(e events.Event) events.Event {
		e.InputTokens, e.OutputTokens = used.InputTokens, used.OutputTokens
		e.CostUSD = models.APIPrice(model, used.InputTokens, used.CachedInputTokens, used.OutputTokens)
		e.Before = events.Tally{InputTokens: before.InputTokens, OutputTokens: before.OutputTokens}
		return e
	}
	switch t.Status {
	case "interrupted":
		why := "interrupted"
		if stopped {
			why = "stopped by the person"
		}
		c.notice("notice:"+t.ID, stoppedNote)
		// Codex drops what it had not read yet when a turn is stopped, and
		// leaves it to its client to say so.
		for _, text := range unread {
			c.notice("", "Codex stopped before it read this message. Press Up in the message box to bring it back.\n\n"+text)
		}
		c.to.Report(spent(events.Event{Kind: events.Interrupted, Provider: Provider, Session: session, Turn: t.ID, Detail: why, Digest: digest(line)}))
	case "failed":
		text := t.Error.text()
		if t.Error == nil && problem != "" {
			text = problem
		}
		unsigned := t.Error.unsigned()
		if unsigned {
			text = signedOut
		}
		c.notice("notice:"+t.ID, text)
		c.to.Report(spent(events.Event{Kind: events.TurnFailed, Provider: Provider, Session: session, Turn: t.ID, Detail: text, Digest: digest(line)}))
		if unsigned {
			c.to.State(chat.State{Status: chat.StatusError, Kind: "auth", Message: signedOut})
			return
		}
	default:
		c.to.Report(spent(events.Event{Kind: events.TurnEnded, Provider: Provider, Session: session, Turn: t.ID, Result: said, Digest: digest(line)}))
	}
	c.rest()
}

// leave settles what a thread was still waiting on, running or writing when
// its turn ended. A helper that is still in a turn of its own keeps what is
// its own: Codex goes on waiting for the answers it asked for.
func (c *Chat) leave(thread string) {
	c.mu.Lock()
	main, own := thread == c.thread, c.helpers[thread]
	working := map[string]bool{}
	for helper := range c.helping {
		if step := c.helpers[helper]; step != "" {
			working[step] = true
		}
	}
	over := func(parent string) bool { return !working[parent] && (main || own != "" && parent == own) }
	var waiting, written []string
	var running []chat.Item
	for id, asked := range c.asks {
		if asked.thread == thread || main && asked.thread == "" {
			waiting = append(waiting, id)
			delete(c.asks, id)
		}
	}
	for id, item := range c.steps {
		if over(item.Parent) && !working[id] {
			running = append(running, item)
			delete(c.steps, id)
		}
	}
	for id, parent := range c.writing {
		if over(parent) {
			written = append(written, id)
			delete(c.writing, id)
		}
	}
	c.mu.Unlock()
	for _, id := range waiting {
		c.settle(id, "No longer needed")
	}
	for _, item := range running {
		tool := *item.Tool
		tool.Status = chat.ToolFailed
		item.Tool, item.Done = &tool, true
		c.to.Put(item)
	}
	for _, id := range written {
		c.to.Finish(id)
	}
	if len(waiting) > 0 && !main {
		c.resume()
	}
}

// rest says that no turn runs, and what is left of the last one.
func (c *Chat) rest() {
	c.mu.Lock()
	c.done = true
	c.mu.Unlock()
	c.resume()
}

// helps notes whether a thread that is not the conversation's own is in a
// turn. A helper may go on after the turn that started it.
func (c *Chat) helps(thread string, working bool) {
	c.mu.Lock()
	if working && c.helping == nil {
		c.helping = map[string]bool{}
	}
	if working {
		c.helping[thread] = true
	} else {
		delete(c.helping, thread)
	}
	_, ours := c.helpers[thread]
	after := ours && c.turn == "" && c.done
	c.mu.Unlock()
	if !working {
		c.leave(thread)
	}
	if after {
		c.resume()
	}
}

// asked takes in something Codex wants from Relay. What the person can
// decide is put to them. Everything else is refused at once, so that Codex
// is never left waiting.
func (c *Chat) asked(m message, line []byte) {
	switch m.Method {
	case "item/commandExecution/requestApproval", "item/fileChange/requestApproval", "item/permissions/requestApproval",
		"execCommandApproval", "applyPatchApproval":
		c.approval(m, line)
	case "item/tool/requestUserInput":
		c.question(m, line)
	case "mcpServer/elicitation/request":
		c.elicitation(m, line)
	default:
		c.refuse(m)
		if !slices.Contains(unasked, m.Method) {
			c.notice("", "Codex asked for something this version of Relay cannot show, and was told no: "+spelled(m.Method)+".")
		}
	}
}

// unasked are requests Codex makes of its client, not of the person.
var unasked = []string{"account/chatgptAuthTokens/refresh", "attestation/generate", "item/tool/call"}

// refuse turns down a request of Codex's that Relay has no answer to. If
// it cannot be written Codex has gone, and waits for nothing.
func (c *Chat) refuse(m message) {
	_ = c.write(reply{ID: m.ID, Error: &refusal{Code: -32601, Message: "Relay does not answer " + m.Method}})
}

// approval takes in a step Codex will not take without the person's word.
func (c *Chat) approval(m message, line []byte) {
	var p struct {
		Kind      string          `json:"kind"`
		GrantRoot *string         `json:"grantRoot"`
		Thread    string          `json:"threadId"`
		Turn      string          `json:"turnId"`
		Item      string          `json:"itemId"`
		Reason    string          `json:"reason"`
		Command   json.RawMessage `json:"command"`
		Network   *struct {
			Host     string `json:"host"`
			Protocol string `json:"protocol"`
		} `json:"networkApprovalContext"`
		Offered     []json.RawMessage `json:"availableDecisions"`
		Permissions json.RawMessage   `json:"permissions"`
		More        json.RawMessage   `json:"additionalPermissions"`
		// The older requests name the thread and the step differently,
		// and carry the changes themselves.
		Conversation string                     `json:"conversationId"`
		Call         string                     `json:"callId"`
		Changes      map[string]json.RawMessage `json:"fileChanges"`
	}
	if json.Unmarshal(m.Params, &p) != nil {
		c.refuse(m)
		return
	}
	if p.Thread == "" {
		p.Thread, p.Item = p.Conversation, p.Call
	}
	c.mu.Lock()
	root, changing := c.root, c.steps[p.Item]
	c.mu.Unlock()
	// The prompt reads as in Codex's terminal: its question, what it is
	// about, and the answers Codex listed, in its order and its words.
	ask := chat.Ask{Kind: chat.AskPermission, Reason: "Tell Codex what to do differently"}
	waiting := request{id: m.ID, method: m.Method, labels: map[string]string{}}
	tool := "Bash"
	switch m.Method {
	case "item/commandExecution/requestApproval", "execCommandApproval":
		if p.Kind == "" || p.Kind == "command" {
			waiting.permissionTurn = p.Turn
		}
		kind := "command"
		ask.Title, ask.Detail, ask.Prompt = "Asks before running", command(p.Command), "Would you like to run the following command?"
		if ask.Detail == "" && p.Network != nil {
			kind = "network"
			ask.Title, ask.Detail = "Asks before using the network", p.Network.Protocol+"://"+p.Network.Host
			ask.Prompt = `Do you want to approve network access to "` + p.Network.Host + `"?`
		}
		ask.Options, waiting.wire = choices(kind, len(p.More) > 0 && string(p.More) != "null", p.Offered)
		if m.Method == "execCommandApproval" {
			ask.Options, waiting.wire = older, nil
		}
	case "item/fileChange/requestApproval", "applyPatchApproval":
		if p.GrantRoot == nil {
			waiting.permissionTurn = p.Turn
		}
		tool, ask.Title, ask.Prompt = "apply_patch", "Asks before changing", "Would you like to make the following edits?"
		ask.Options, waiting.wire = choices("file", false, nil)
		if m.Method == "applyPatchApproval" {
			ask.Options, waiting.wire = older, nil
		}
		if changing.Tool != nil {
			ask.Diff = changing.Tool.Diff
		}
		// The request names the step, and the step said which files.
		if changing.Tool != nil {
			ask.Detail = strings.ReplaceAll(changing.Tool.Title, ", ", "\n")
		}
		var files []string
		for file := range p.Changes {
			files = append(files, inside(root, file))
		}
		if slices.Sort(files); len(files) > 0 {
			ask.Detail = strings.Join(files, "\n")
		}
	case "item/permissions/requestApproval":
		var permissions map[string]json.RawMessage
		if json.Unmarshal(p.Permissions, &permissions) == nil && len(permissions) > 0 {
			delete(permissions, "network")
			delete(permissions, "fileSystem")
			if len(permissions) == 0 {
				waiting.permissionTurn = p.Turn
			}
		}
		tool, ask.Title, ask.Detail = "request_permissions", "Asks before using more access", access(p.Permissions, root)
		ask.Prompt, ask.Options, ask.Reason = "Would you like to grant these permissions?", granting, ""
		waiting.permissions = p.Permissions
	}
	if why := strings.TrimSpace(p.Reason); why != "" {
		ask.Note = "Reason: " + why
	}
	ask.Options = slices.Clone(ask.Options)
	if len(ask.Options) > 0 {
		ask.Options[0].Default = true
	}
	for _, o := range ask.Options {
		waiting.labels[o.ID] = o.Label
	}
	c.put(m, waiting, ask, p.Thread, p.Turn, tool, p.Item, line)
}

// question takes in something Codex asks the person to choose or say.
func (c *Chat) question(m message, line []byte) {
	var p struct {
		Thread    string `json:"threadId"`
		Turn      string `json:"turnId"`
		Item      string `json:"itemId"`
		Questions []struct {
			ID       string `json:"id"`
			Header   string `json:"header"`
			Question string `json:"question"`
			Options  []struct {
				Label string `json:"label"`
				Hint  string `json:"description"`
			} `json:"options"`
		} `json:"questions"`
	}
	if json.Unmarshal(m.Params, &p) != nil || len(p.Questions) == 0 {
		c.refuse(m)
		return
	}
	ask := chat.Ask{Kind: chat.AskQuestion, Title: "Has a question"}
	waiting := request{id: m.ID, method: m.Method}
	var all []string
	for _, q := range p.Questions {
		question := chat.Question{ID: q.ID, Header: q.Header, Text: q.Question}
		for _, o := range q.Options {
			question.Options = append(question.Options, chat.Option{ID: o.Label, Label: o.Label, Hint: o.Hint})
		}
		ask.Questions = append(ask.Questions, question)
		waiting.questions = append(waiting.questions, q.ID)
		all = append(all, q.Question)
	}
	ask.Detail = strings.Join(all, "\n")
	c.put(m, waiting, ask, p.Thread, p.Turn, "request_user_input", p.Item, line)
}

// put shows an ask and says that Codex waits on it. An ask from a thread
// Relay does not know is shown all the same: Codex waits on it either way.
func (c *Chat) put(m message, waiting request, ask chat.Ask, thread, turn, tool, use string, line []byte) {
	parent, _ := c.where(thread)
	id := "ask:" + strings.Trim(string(m.ID), `"`)
	item := chat.Item{ID: id, Kind: chat.KindAsk, Ask: &ask, Parent: parent}
	waiting.thread = thread
	c.mu.Lock()
	if c.allowInTurnLocked(waiting) {
		c.mu.Unlock()
		return
	}
	session := c.thread
	c.asks[id], c.shown[id] = waiting, item
	c.mu.Unlock()
	c.to.Put(item)
	c.to.Report(events.Event{Kind: events.ApprovalRequested, Provider: Provider, Session: session, Turn: turn, Tool: tool, ToolUse: use, Detail: ask.Detail, Digest: digest(line)})
	c.resume()
	c.publishAround()
}

// command reads the command an approval is for. The older request gives it
// as its words, the newer one as a line.
func command(raw json.RawMessage) string {
	var line string
	if json.Unmarshal(raw, &line) == nil {
		return spoken(line)
	}
	var words []string
	if json.Unmarshal(raw, &words) != nil {
		return ""
	}
	if len(words) == 3 && shell(words[0]) && (words[1] == "-lc" || words[1] == "-c") {
		return words[2]
	}
	return strings.Join(words, " ")
}

// access says what a request for more access asks for, a line each.
func access(raw json.RawMessage, root string) string {
	var p struct {
		Files *struct {
			Read    []string `json:"read"`
			Write   []string `json:"write"`
			Entries []struct {
				Access string `json:"access"`
				Path   struct {
					Path    string `json:"path"`
					Pattern string `json:"pattern"`
				} `json:"path"`
			} `json:"entries"`
		} `json:"fileSystem"`
		Network *struct {
			Enabled *bool `json:"enabled"`
		} `json:"network"`
	}
	_ = json.Unmarshal(raw, &p)
	var lines []string
	if p.Files != nil {
		for _, file := range p.Files.Read {
			lines = append(lines, "Read "+inside(root, file))
		}
		for _, file := range p.Files.Write {
			lines = append(lines, "Write "+inside(root, file))
		}
		for _, entry := range p.Files.Entries {
			verb := map[string]string{"read": "Read ", "write": "Write "}[entry.Access]
			if where := entry.Path.Path + entry.Path.Pattern; verb != "" && where != "" {
				lines = append(lines, verb+inside(root, where))
			}
		}
	}
	if p.Network != nil && p.Network.Enabled != nil && *p.Network.Enabled {
		lines = append(lines, "Use the network")
	}
	return strings.Join(lines, "\n")
}

// change is what a step does to one file.
type change struct {
	Path string `json:"path"`
	Kind struct {
		Type string `json:"type"`
		Move string `json:"move_path"`
	} `json:"kind"`
	Diff string `json:"diff"`
}

// step says how an item that is one step of the work is shown, the name
// Relay records for its tool, and how Codex says it stands. A kind of item
// that is not shown as a step is not ok.
func step(kind string, raw json.RawMessage, root string) (tool chat.Tool, name, status string, ok bool) {
	var m struct {
		Status string `json:"status"`
		// A command.
		Command string  `json:"command"`
		Output  *string `json:"aggregatedOutput"`
		Exit    *int    `json:"exitCode"`
		// A change to files.
		Changes []change `json:"changes"`
		// A tool of an MCP server, of the client or of Codex's helpers.
		Server    string `json:"server"`
		Tool      string `json:"tool"`
		Namespace string `json:"namespace"`
		Success   *bool  `json:"success"`
		Prompt    string `json:"prompt"`
		// A search of the web, or a picture looked at.
		Query  string `json:"query"`
		Action *struct {
			Type string `json:"type"`
			URL  string `json:"url"`
		} `json:"action"`
		Path string `json:"path"`
		// A sleep, and what an unknown step may say of itself.
		Duration int64  `json:"durationMs"`
		Title    string `json:"title"`
		Name     string `json:"name"`
		Text     string `json:"text"`
	}
	// The returns of a tool are read apart: every tool shapes its own.
	var returned struct {
		Result *struct {
			Content []json.RawMessage `json:"content"`
		} `json:"result"`
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
		Items []json.RawMessage `json:"contentItems"`
	}
	if json.Unmarshal(raw, &m) != nil {
		return tool, "", "", false
	}
	status = m.Status
	switch kind {
	case "commandExecution":
		tool.Verb, tool.Title, name = "Ran", spoken(m.Command), "Bash"
		if m.Output != nil {
			tool.Output = strings.TrimRight(*m.Output, "\n")
		}
		if status == "completed" && m.Exit != nil && *m.Exit != 0 {
			status = "failed"
		}
	case "fileChange":
		tool, name = changed(m.Changes, root), "apply_patch"
	case "mcpToolCall":
		tool.Verb, tool.Title, name = "Used", m.Server+": "+m.Tool, "mcp__"+m.Server+"__"+m.Tool
		_ = json.Unmarshal(raw, &returned)
		if returned.Result != nil {
			tool.Output = texts(returned.Result.Content)
		}
		if returned.Error != nil {
			tool.Output = returned.Error.Message
		}
	case "dynamicToolCall":
		tool.Verb, tool.Title, name = "Used", m.Tool, m.Tool
		if m.Namespace != "" {
			tool.Title = m.Namespace + ": " + m.Tool
		}
		_ = json.Unmarshal(raw, &returned)
		tool.Output = texts(returned.Items)
		if status == "completed" && m.Success != nil && !*m.Success {
			status = "failed"
		}
	case "webSearch":
		tool.Verb, tool.Title, name = "Searched", m.Query, "web_search"
		if m.Action != nil && m.Action.Type == "openPage" && m.Action.URL != "" {
			tool.Verb, tool.Title = "Fetched", m.Action.URL
		}
	case "imageView":
		tool.Verb, tool.Title, name = "Read", inside(root, m.Path), "view_image"
	case "collabAgentToolCall":
		// Of what Codex does with its helpers, only the work it hands
		// them is a step worth showing. Waiting on them and closing them
		// is housekeeping.
		handed := slices.Contains([]string{"spawnAgent", "sendInput", "sendMessage", "followupTask"}, m.Tool)
		if !handed || strings.TrimSpace(m.Prompt) == "" {
			return tool, "", "", false
		}
		tool.Verb, tool.Title, name = "Delegated", strings.TrimSpace(m.Prompt), m.Tool
	case "sleep":
		tool.Verb, tool.Title, name = "Sleeping", "for "+slept(m.Duration), "clock.sleep"
	default:
		// A kind of step from after this was written. That it happened is
		// told, with whatever Codex says of it in words.
		tool.Verb, name = spelled(kind), kind
		tool.Title = firstText(m.Title, m.Name, m.Text, m.Query, m.Path)
	}
	return tool, name, status, true
}

// outcome turns how Codex says a step stands into Relay's word for it. A
// step Codex gives no standing for is done when it is given.
func outcome(status string) string {
	switch status {
	case "inProgress":
		return chat.ToolRunning
	case "failed", "interrupted":
		return chat.ToolFailed
	case "declined":
		return chat.ToolDenied
	}
	return chat.ToolOK
}

// texts joins the text in what a tool returned. The rest, pictures and
// such, is left out.
func texts(parts []json.RawMessage) string {
	var all []string
	for _, raw := range parts {
		var part struct {
			Text string `json:"text"`
		}
		if json.Unmarshal(raw, &part) == nil && part.Text != "" {
			all = append(all, part.Text)
		}
	}
	return strings.TrimRight(strings.Join(all, "\n"), "\n")
}

// writeShown is how many lines of a new file are shown.
const writeShown = 200

// changed says how a change to files is shown. Codex gives a new file, and
// one it removes, as the text itself, and a changed file as the hunks of a
// diff.
func changed(changes []change, root string) chat.Tool {
	tool := chat.Tool{Verb: "Edited", Status: chat.ToolRunning}
	if len(changes) == 1 && changes[0].Kind.Type == "add" {
		tool.Verb = "Wrote"
	}
	var titles, lines []string
	whole := func(text, sign string) int {
		all := split(text)
		shown := all
		if len(shown) > writeShown {
			shown = shown[:writeShown]
		}
		for _, l := range shown {
			lines = append(lines, sign+l)
		}
		if len(all) > len(shown) {
			lines = append(lines, fmt.Sprintf(" ⋯ %d more lines", len(all)-len(shown)))
		}
		return len(all)
	}
	for _, ch := range changes {
		title := inside(root, ch.Path)
		if ch.Kind.Move != "" {
			title += " → " + inside(root, ch.Kind.Move)
		}
		titles = append(titles, title)
		if len(changes) > 1 {
			lines = append(lines, " ⋯ "+title)
		}
		switch ch.Kind.Type {
		case "add":
			tool.Added += whole(ch.Diff, "+")
		case "delete":
			tool.Removed += whole(ch.Diff, "-")
		default:
			hunks := 0
			for _, l := range split(ch.Diff) {
				switch {
				case strings.HasPrefix(l, "@@"):
					if hunks > 0 {
						lines = append(lines, " ⋯")
					}
					hunks++
				case hunks == 0 && heading(l), strings.HasPrefix(l, `\`):
					// What names the file, or says its last line has no
					// end, is not a line of the change.
				case strings.HasPrefix(l, "+"):
					lines = append(lines, l)
					tool.Added++
				case strings.HasPrefix(l, "-"):
					lines = append(lines, l)
					tool.Removed++
				case strings.HasPrefix(l, " "):
					lines = append(lines, l)
				default:
					lines = append(lines, " "+l)
				}
			}
		}
	}
	tool.Title, tool.Diff = strings.Join(titles, ", "), strings.Join(lines, "\n")
	return tool
}

// heading reports whether a line of a diff, before its first hunk, names
// the file and is no part of the change.
func heading(line string) bool {
	for _, start := range []string{"diff ", "index ", "--- ", "+++ ", "new file", "deleted file", "similarity ", "rename "} {
		if strings.HasPrefix(line, start) {
			return true
		}
	}
	return false
}

// split cuts text into lines, without a last empty one.
func split(text string) []string {
	if text == "" {
		return nil
	}
	return strings.Split(strings.TrimRight(text, "\n"), "\n")
}

// inside gives a file as the person knows it: from the folder Codex runs
// in, when it is in there.
func inside(root, file string) string {
	if within, err := filepath.Rel(root, file); err == nil && root != "" && file != "" && !strings.HasPrefix(within, "..") {
		return within
	}
	return file
}

// shell reports whether a program is a shell Codex runs commands through.
func shell(program string) bool {
	return slices.Contains([]string{"sh", "bash", "zsh"}, path.Base(program))
}

// spoken gives a command as the person would read it. Codex runs every
// command through a login shell and says so: /bin/zsh -lc 'cat note.txt'.
// Anything that is not that form is left as it is.
func spoken(command string) string {
	for _, flag := range []string{" -lc ", " -c "} {
		program, script, found := strings.Cut(command, flag)
		if !found || strings.ContainsAny(program, " '\"") || !shell(program) {
			continue
		}
		if plain, one := unquote(script); one {
			return plain
		}
	}
	return command
}

// unquote reads one word of a POSIX shell command, and reports whether the
// text was exactly one.
func unquote(word string) (string, bool) {
	var plain strings.Builder
	quote := byte(0)
	for i := 0; i < len(word); i++ {
		ch := word[i]
		switch {
		case quote == '\'':
			if ch == '\'' {
				quote = 0
				continue
			}
		case quote == '"':
			if ch == '"' {
				quote = 0
				continue
			}
			if ch == '\\' && i+1 < len(word) && strings.IndexByte("$`\"\\", word[i+1]) >= 0 {
				i++
				ch = word[i]
			}
		case ch == '\'' || ch == '"':
			quote = ch
			continue
		case ch == '\\' && i+1 < len(word):
			i++
			ch = word[i]
		case ch == ' ' || ch == '\t' || ch == '\n':
			return "", false
		}
		plain.WriteByte(ch)
	}
	return plain.String(), quote == 0 && plain.Len() > 0
}

// limits reads what Codex answers when asked for the account's limits, and
// keeps whose they are for the changes that follow.
func (c *Chat) limits(result json.RawMessage, no *refusal) {
	var whole struct {
		Account string `json:"accountId"`
		General struct {
			ID string `json:"limitId"`
		} `json:"rateLimits"`
	}
	if no != nil || json.Unmarshal(result, &whole) != nil {
		return
	}
	readings, err := ParseRateLimits(result, c.now())
	if err != nil {
		return
	}
	c.mu.Lock()
	c.account, c.general, c.lastLimits = whole.Account, whole.General.ID, readings
	c.mu.Unlock()
	c.to.Usage(readings)
	c.publishAround()
}

// limit reads a change to one limit, which Codex sends after each reply.
// It gives the one limit and leaves out whose it is, so it is put back into
// the form of the whole answer and read the way that is: there is one
// reading of Codex's limits, not two.
func (c *Chat) limit(changed json.RawMessage) {
	var one struct {
		ID string `json:"limitId"`
	}
	if len(changed) == 0 || json.Unmarshal(changed, &one) != nil {
		return
	}
	c.mu.Lock()
	account, general := c.account, c.general
	c.mu.Unlock()
	if one.ID == "" {
		one.ID = general
	}
	if general == "" {
		general = one.ID
	}
	whole := map[string]any{
		"rateLimits":          map[string]string{"limitId": general},
		"rateLimitsByLimitId": map[string]json.RawMessage{one.ID: changed},
	}
	if account != "" {
		whole["accountId"] = account
	}
	answer, err := json.Marshal(whole)
	if err != nil {
		return
	}
	if readings, err := ParseRateLimits(answer, c.now()); err == nil {
		c.mu.Lock()
		c.lastLimits = readings
		c.mu.Unlock()
		c.to.Usage(readings)
		c.publishAround()
	}
}

func digest(line []byte) string {
	sum := sha256.Sum256(line)
	return hex.EncodeToString(sum[:])
}
