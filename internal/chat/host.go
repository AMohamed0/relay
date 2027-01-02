package chat

import (
	"bufio"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/AMohamed0/relay/internal/events"
	"github.com/AMohamed0/relay/internal/models"
	"github.com/AMohamed0/relay/internal/usage"
)

// Host keeps one provider's conversation while the provider runs. It is the
// Sink its Driver reports to, and it tells every listener what changes.
//
// The conversation is held in memory and nowhere else: it goes when the
// provider does, and the provider's own history is what is read after that.
type Host struct {
	Driver Driver
	// Terminal is where the core reads the provider's status: the standard
	// output of the program the core started. Nil means nobody is told.
	Terminal io.Writer
	// Record stores a report for Relay's own account of the session, and
	// Limits stores subscription limits. Either may be nil.
	Record func(events.Event)
	Limits func([]usage.Reading)
	// Keep stores what the session is to be started with again. Nil means it
	// is not kept.
	Keep func(Settings)
	// Background is told, each time a turn is done, whether something it
	// started still runs. It is told before the core hears of the turn's end,
	// so that nobody takes the session for finished in between. Nil means
	// nobody is told.
	Background func(bool)
	// Settle is how long the last thing left running may be over before the
	// session counts as finished: a provider usually begins a turn of its own
	// to use the outcome, and says so a moment later. Zero means settleTime.
	Settle time.Duration
	// Catalogue stores the models the provider's tool said it offers. Nil
	// means they are not kept.
	Catalogue func(models.List)
	// Learnt stores the commands the provider's own program lists. Nil means
	// they are not kept.
	Learnt func(Menu)
	// Allow says whether a connection may follow the conversation and act
	// in it. An answer to an ask is the person's alone to give, so the app
	// lets in the window and nothing else: least of all the provider, which
	// could otherwise approve its own requests. Nil lets nobody in.
	Allow func(net.Conn) bool
	// Now is the clock. Nil means time.Now.
	Now func() time.Time
	// Setup runs before the provider starts, when the session's folder is
	// new and its workspace has a setup command. Nil means none.
	Setup *Setup

	mu        sync.Mutex
	setup     *setupState
	termMu    sync.Mutex
	items     []Item
	builders  map[string]*strings.Builder
	commands  []SlashCommand
	modes     *Modes
	around    *Around
	panel     *Panel
	index     map[string]int
	state     State
	said      string
	listeners map[*listener]struct{}
	// opening are notices waiting for the provider to be first at rest,
	// which rested says it has been.
	opening []Item
	rested  bool
	// told counts the states given so far, so that a wait to call the session
	// finished can tell whether anything was said since it began.
	told int
}

// settleTime is how long a session at rest is still shown at work after the
// last thing it left running is over.
const settleTime = 3 * time.Second

// listener is one connection that follows the conversation.
type listener struct {
	updates chan Update
	// behind means updates were dropped because the listener was slow. It is
	// told the whole conversation again in their place.
	behind bool
}

// backlog is how many updates wait for a listener before it counts as behind.
const backlog = 1024

func (h *Host) now() time.Time {
	if h.Now != nil {
		return h.Now()
	}
	return time.Now()
}

// Put adds an item, or replaces the one with the same ID.
func (h *Host) Put(item Item) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.index == nil {
		h.index = map[string]int{}
	}
	if item.Tool != nil {
		item.Tool.Output = Clip(item.Tool.Output)
	}
	if at, known := h.index[item.ID]; known {
		if item.AtMs == 0 {
			item.AtMs = h.items[at].AtMs
		}
		delete(h.builders, item.ID)
		h.items[at] = item
	} else {
		if item.AtMs == 0 {
			item.AtMs = h.now().UnixMilli()
		}
		h.index[item.ID] = len(h.items)
		h.items = append(h.items, item)
	}
	h.tell(Update{Item: &item})
}

// Cut takes an item and everything after it out of the conversation, and
// tells every listener the conversation as it now is.
func (h *Host) Cut(id string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	at, known := h.index[id]
	if !known {
		return
	}
	for _, gone := range h.items[at:] {
		delete(h.index, gone.ID)
		delete(h.builders, gone.ID)
	}
	h.items = h.items[:at]
	h.tell(Update{Snapshot: h.snapshot()})
}

// flushText materializes any buffered streaming chunks into h.items[at].Text.
// The lock is held.
func (h *Host) flushText(id string) {
	b, ok := h.builders[id]
	if !ok {
		return
	}
	if at, known := h.index[id]; known {
		h.items[at].Text = b.String()
	}
	delete(h.builders, id)
}

// Append adds text to an item that is being written. Text for an item
// nobody put is dropped.
func (h *Host) Append(id, text string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	at, known := h.index[id]
	if !known || text == "" {
		return
	}
	if h.builders == nil {
		h.builders = map[string]*strings.Builder{}
	}
	b := h.builders[id]
	if b == nil {
		b = &strings.Builder{}
		if h.items[at].Text != "" {
			b.WriteString(h.items[at].Text)
		}
		h.builders[id] = b
	}
	b.WriteString(text)
	h.tell(Update{Append: &Append{ID: id, Text: text}})
}

// Finish marks an item as complete. Thinking is given how long it took.
func (h *Host) Finish(id string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	at, known := h.index[id]
	if !known || h.items[at].Done {
		return
	}
	h.flushText(id)
	h.items[at].Done = true
	if h.items[at].Kind == KindThinking {
		h.items[at].TookMs = max(h.now().UnixMilli()-h.items[at].AtMs, 1)
	}
	item := h.items[at]
	h.tell(Update{Item: &item})
}

// Output adds to what a tool item printed.
func (h *Host) Output(id, text string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	at, known := h.index[id]
	if !known || text == "" || h.items[at].Tool == nil {
		return
	}
	tool := *h.items[at].Tool
	whole := tool.Output + text
	tool.Output = Clip(whole)
	h.items[at].Tool = &tool
	if tool.Output != whole {
		// The start was cut, so the listener's copy is replaced, not added to.
		h.flushText(id)
		item := h.items[at]
		h.tell(Update{Item: &item})
		return
	}
	h.tell(Update{Append: &Append{ID: id, Output: text}})
}

// State says what the provider is doing, to the listeners and to the core.
func (h *Host) State(s State) {
	h.mu.Lock()
	h.told++
	if s.Status == StatusDone && !s.Background && h.state.Status == StatusDone && h.state.Background {
		told := h.told
		time.AfterFunc(cmp.Or(h.Settle, settleTime), func() { h.settled(told, s) })
		h.mu.Unlock()
		return
	}
	h.became(s)
}

// settled says a session is finished, unless anything was said since the
// wait began.
func (h *Host) settled(told int, s State) {
	h.mu.Lock()
	if h.told != told {
		h.mu.Unlock()
		return
	}
	h.became(s)
}

// became tells everyone a new state. It is called with the lock held, and
// lets it go.
func (h *Host) became(s State) {
	var osc string
	var opening []Item
	if s.Status == StatusIdle || s.Status == StatusDone {
		opening, h.opening, h.rested = h.opening, nil, true
	}
	defer func() {
		for _, item := range opening {
			h.Put(item)
		}
	}()
	if s.Status == StatusWorking && s.SinceMs == 0 {
		if h.state.Status == StatusWorking {
			s.SinceMs = h.state.SinceMs
		} else {
			s.SinceMs = h.now().UnixMilli()
		}
	}
	if s == h.state {
		h.mu.Unlock()
		return
	}
	h.state = s
	h.tell(Update{State: &s})
	word := s.Status
	if s.Status == StatusBlocked && s.Kind != "" {
		word += ":kind=" + s.Kind
	}
	if h.Terminal != nil && word != "" && word != h.said {
		h.said = word
		osc = "\x1b]7501;state=" + word + "\x1b\\"
	}
	// Taken before the other lock is let go, so that states are told in order.
	h.termMu.Lock()
	defer h.termMu.Unlock()
	h.mu.Unlock()
	if s.Status == StatusDone && h.Background != nil {
		h.Background(s.Background)
	}
	if osc != "" {
		// OSC 7501 is how a program tells Relay's core its own status.
		_, _ = io.WriteString(h.Terminal, osc)
	}
}

// Open adds a notice once the provider is first at rest, so that it follows
// the earlier part of a conversation the provider carries on: at once, when
// the provider has been at rest already.
func (h *Host) Open(item Item) {
	h.mu.Lock()
	if !h.rested {
		h.opening = append(h.opening, item)
		h.mu.Unlock()
		return
	}
	h.mu.Unlock()
	h.Put(item)
}

// Report passes a provider's report on to Relay's own record.
func (h *Host) Report(e events.Event) {
	if h.Record != nil {
		h.Record(e)
	}
}

// Usage passes subscription limits on to be stored.
func (h *Host) Usage(readings []usage.Reading) {
	if h.Limits != nil && len(readings) > 0 {
		h.Limits(readings)
	}
}

// Models passes the models the provider's tool offers on to be stored.
func (h *Host) Models(list models.List) {
	if h.Catalogue != nil && len(list.Models) > 0 {
		h.Catalogue(list)
	}
}

// tell queues an update for every listener. The lock is held.
func (h *Host) tell(u Update) {
	for l := range h.listeners {
		if l.behind {
			continue
		}
		select {
		case l.updates <- u:
		default:
			l.behind = true
		}
	}
}

// Around updates what is shown around the message box, for current
// listeners and anyone reconnecting. Telling the same thing twice tells nobody.
func (h *Host) Around(around Around) {
	h.mu.Lock()
	defer h.mu.Unlock()
	around.Items, around.Queue = append([]string(nil), around.Items...), append([]Queued(nil), around.Queue...)
	around.Agents = slices.Clone(around.Agents)
	around.Rewind = slices.Clone(around.Rewind)
	around.Tasks = slices.Clone(around.Tasks)
	if h.around != nil && slices.Equal(h.around.Agents, around.Agents) && h.around.Placeholder == around.Placeholder && h.around.Meter == around.Meter && reflect.DeepEqual(h.around.Context, around.Context) && h.around.Empty == around.Empty &&
		h.around.Drafting == around.Drafting && h.around.Working == around.Working && h.around.QueueTitle == around.QueueTitle && h.around.Suggestion == around.Suggestion &&
		h.around.Goal == around.Goal && h.around.Title == around.Title &&
		slices.Equal(h.around.Items, around.Items) && slices.Equal(h.around.Queue, around.Queue) && slices.Equal(h.around.Rewind, around.Rewind) && slices.Equal(h.around.Tasks, around.Tasks) {
		return
	}
	h.around = &around
	h.tell(Update{Around: h.around})
}

// Modes updates the provider's mode for current listeners and anyone reconnecting.
func (h *Host) Modes(modes Modes) {
	h.mu.Lock()
	defer h.mu.Unlock()
	modes.Options, modes.Cycle = append([]Mode(nil), modes.Options...), append([]string(nil), modes.Cycle...)
	h.modes = &modes
	h.tell(Update{Modes: h.modes})
}

// Settings passes what the session is to be started with again on to be stored.
func (h *Host) Settings(settings Settings) {
	if h.Keep != nil {
		h.Keep(settings)
	}
}

// Commands updates the menu for current listeners and anyone reconnecting.
func (h *Host) Commands(commands []SlashCommand) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.commands = append([]SlashCommand{}, commands...)
	for i := range h.commands {
		h.commands[i].Choices = append([]Choice(nil), commands[i].Choices...)
	}
	h.tell(Update{Commands: h.commands})
}

// snapshot is the whole conversation as it is now. The lock is held.
func (h *Host) snapshot() *Snapshot {
	items := append([]Item{}, h.items...)
	for id, b := range h.builders {
		if at, known := h.index[id]; known {
			items[at].Text = b.String()
		}
	}
	return &Snapshot{Commands: h.commands, Modes: h.modes, Around: h.around, Panel: h.panel, Items: items, State: h.state}
}

// Snapshot returns the whole conversation as it is now.
func (h *Host) Snapshot() Snapshot {
	h.mu.Lock()
	defer h.mu.Unlock()
	return *h.snapshot()
}

// Serve lets listeners follow the conversation and act in it, one connection
// each, until the context ends. Every line either way is one JSON value: an
// Update to the listener, a Command from it.
func (h *Host) Serve(ctx context.Context, on net.Listener) error {
	go func() {
		<-ctx.Done()
		on.Close()
	}()
	for {
		conn, err := on.Accept()
		if err != nil {
			select {
			case <-ctx.Done():
				// Closed because the host is done, which is no failure.
				return nil
			default:
				return err
			}
		}
		if h.Allow == nil || !h.Allow(conn) {
			conn.Close()
			continue
		}
		go h.follow(ctx, conn)
	}
}

// Reply is what a listener is told about a command of its own that failed, or
// that it asked to hear the outcome of.
type Reply struct {
	Op      string `json:"op"`
	Problem string `json:"problem"`
	Request string `json:"request,omitempty"`
	// Draft is the message a listener took back out of the queue, whole.
	Draft *Draft `json:"draft,omitempty"`
}

// follow serves one listener until it leaves.
func (h *Host) follow(ctx context.Context, conn net.Conn) {
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	one := &listener{updates: make(chan Update, backlog)}
	h.mu.Lock()
	if h.listeners == nil {
		h.listeners = map[*listener]struct{}{}
	}
	first := Update{Snapshot: h.snapshot()}
	h.listeners[one] = struct{}{}
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		delete(h.listeners, one)
		h.mu.Unlock()
	}()

	var writing sync.Mutex
	write := func(v any) error {
		line, err := json.Marshal(v)
		if err != nil {
			return err
		}
		writing.Lock()
		defer writing.Unlock()
		_, err = conn.Write(append(line, '\n'))
		return err
	}
	gone := make(chan struct{})
	go func() {
		defer close(gone)
		lines := bufio.NewScanner(conn)
		lines.Buffer(make([]byte, 64<<10), MaxCommandBytes)
		for lines.Scan() {
			var c Command
			if json.Unmarshal(lines.Bytes(), &c) != nil {
				continue
			}
			var back *Draft
			var err error
			if c.Op == OpUnqueue {
				back, err = h.unqueue(c.Name)
			} else {
				err = h.Do(c)
			}
			if err != nil || c.Request != "" {
				var problem string
				if err != nil {
					problem = err.Error()
				}
				_ = write(struct {
					Reply Reply `json:"reply"`
				}{Reply{Op: c.Op, Problem: problem, Request: c.Request, Draft: back}})
			}
		}
	}()
	if write(first) != nil {
		return
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-gone:
			return
		case u := <-one.updates:
			h.mu.Lock()
			if one.behind {
				// What was dropped cannot be told in order any more. The
				// whole conversation, as it is now, takes its place.
				for len(one.updates) > 0 {
					<-one.updates
				}
				one.behind = false
				u = Update{Snapshot: h.snapshot()}
			}
			h.mu.Unlock()
			if write(u) != nil {
				return
			}
		}
	}
}

// unqueue takes a waiting message back from the provider, whole, so that the
// person can change it.
func (h *Host) unqueue(id string) (*Draft, error) {
	driver, ok := h.Driver.(interface {
		Unqueue(id string) (Draft, error)
	})
	if !ok {
		return nil, errors.New("this session keeps no queue of messages")
	}
	back, err := driver.Unqueue(id)
	if err != nil {
		return nil, err
	}
	return &back, nil
}

// Do carries out one command from the person. Taking a message back is not
// one of them, as it has the message to return.
func (h *Host) Do(c Command) error {
	if handled, err := h.setupCommand(c); handled {
		return err
	}
	switch c.Op {
	case OpSend:
		return h.Driver.Send(c.Text)
	case OpDraft:
		if c.Draft == nil {
			return errors.New("missing draft")
		}
		if err := c.Draft.Validate(); err != nil {
			return err
		}
		driver, ok := h.Driver.(interface{ SendDraft(Draft) error })
		if !ok {
			return errors.New("this session does not support attachments or steering")
		}
		return driver.SendDraft(*c.Draft)
	case OpSlash:
		if c.Name == "" || strings.Contains(c.Name, "/") || strings.IndexFunc(c.Name, unicode.IsSpace) >= 0 || strings.IndexFunc(c.Name, unicode.IsControl) >= 0 {
			return errors.New("invalid slash command")
		}
		if c.Name == "goal" && c.Goal != nil {
			driver, ok := h.Driver.(interface {
				GoalCommand(string, events.GoalChange) error
			})
			if !ok {
				return errors.New("this session does not support goal checks")
			}
			return driver.GoalCommand(c.Text, *c.Goal)
		}
		driver, ok := h.Driver.(interface{ Slash(name, args string) error })
		if !ok {
			return errors.New("this session does not support provider commands")
		}
		return driver.Slash(c.Name, c.Text)
	case OpRewind:
		driver, ok := h.Driver.(interface{ Rewind(item, what string) error })
		if !ok {
			return errors.New("this provider cannot go back to an earlier message")
		}
		return driver.Rewind(c.Ask, c.Option)
	case OpSteerQueued:
		driver, ok := h.Driver.(interface{ SteerQueued() error })
		if !ok {
			return errors.New("this session cannot send queued messages into the running turn")
		}
		return driver.SteerQueued()
	case OpShell:
		driver, ok := h.Driver.(interface{ Shell(command string) error })
		if !ok {
			return errors.New("this session does not run shell commands")
		}
		return driver.Shell(c.Text)
	case OpMode:
		driver, ok := h.Driver.(interface{ SetMode(id string) error })
		if !ok {
			return errors.New("this provider's mode cannot be changed while it runs")
		}
		return driver.SetMode(c.Name)
	case OpAnswer:
		return h.Driver.Answer(c)
	case OpInterrupt:
		return h.Driver.Interrupt()
	case OpWarm, OpPress:
		return h.stage(c)
	}
	return errors.New("chat: unknown command")
}
