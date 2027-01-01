package antigravity

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/AMohamed0/relay/internal/backstage"
	"github.com/AMohamed0/relay/internal/chat"
	"github.com/AMohamed0/relay/internal/screen"
)

// manner is how agy's terminal shows its message box: between two lines,
// with its pages under it.
var manner = screen.Manner{
	Marks: ">", Under: true, Echo: "> ",
	Noise: func(text string) bool {
		told := strings.TrimLeft(text, " ⎿")
		return strings.HasPrefix(text, strings.Repeat(" ", 40)) || strings.HasPrefix(text, "? for shortcuts") || strings.HasPrefix(text, "esc to cancel") ||
			strings.HasPrefix(text, "> /") || strings.HasPrefix(told, "Exited /") || strings.TrimLeft(text, spinner) != text
	},
	Working: func(below string) bool { return strings.HasPrefix(strings.TrimSpace(below), "esc to cancel") },
}

// spinner are the signs that turn while agy works.
const spinner = "⣷⣯⣟⡿⢿⣻⣽⣾"

// outside are the commands of agy's terminal that Relay has in its own form,
// and those about the terminal itself.
var outside = []string{"clear", "new", "resume", "switch", "fork", "branch", "rewind", "undo", "exit", "quit", "copy", "diff", "voice", "record", "detach", "remote-control"}

// screens are the commands that can do without agy's screen, but whose screen
// does more. Given by themselves they open it. Those that are true have a form
// of Relay's own that does not wait for agy to finish, and is used until then.
var screens = map[string]bool{"mcp": true, "hooks": true, "permissions": true, "credits": true, "context": true, "agents": true, "usage": false}

// visit is a command that has agy's own program take the conversation over.
type visit struct {
	command string
	// begun means the agy without a screen was told to go, and over is told
	// when the command has ended.
	begun bool
	over  chan struct{}
	// ended means the conversation is on its way back, and next is a command
	// that came meanwhile and takes it over again.
	ended bool
	next  string
	// said is what the command told.
	said []chat.Item
}

// askFirst are the settings that start agy's terminal in its Default mode, for
// one start and never saved. --mode has no name for it, and without either the
// terminal goes into Auto by itself, where it asks less than the session does.
const askFirst = `{"agentMode":""}`

const (
	visitNote = "Runs once Antigravity has finished what it is doing."
	visitTick = 150 * time.Millisecond
	// goTime is how long agy may take to go before it is ended.
	goTime = 5 * time.Second
)

// Warm does nothing. agy's own program opens on the conversation, which only
// one of them can have, so it is started for a command and not before.
func (c *Chat) Warm() {}

// Press passes on what the person clicked in a command's screen.
func (c *Chat) Press(p chat.Press) error {
	if c.stage == nil {
		return screen.ErrChanged
	}
	return c.stage.Press(p)
}

// prepare sets up the hidden program, when this session may have it.
func (c *Chat) prepare(to chat.Sink) {
	if !c.Terminal {
		return
	}
	c.stage = &backstage.Stage{Name: "Antigravity", Kind: "visit:", Open: c.openVisit, Manner: manner, To: visitSink{to, c},
		Lesson: c.openBlank, LessonManner: manner, Closed: c.visitClosed, Outside: outside,
		Ours: func(name string) bool { return slices.Contains(c.known().own, name) },
		// A skill or a workflow comes and goes with the folder. agy lists those
		// without its screen.
		Keep: func(name string) bool {
			_, screen := screens[name]
			return screen || !slices.Contains(c.known().advertised, name)
		},
		Provider: Provider, Version: func() string { return c.known().version }, Menu: c.Menu,
		Listed: func() {
			c.mu.Lock()
			defer c.mu.Unlock()
			c.publish()
		}}
}

// facts are what the stage asks for from within its own callbacks, where the
// conversation may be in use.
type facts struct {
	version string
	// own are the commands that need no screen, and advertised those of them
	// that agy lists itself.
	own, advertised []string
}

func (c *Chat) known() facts {
	if f := c.facts.Load(); f != nil {
		return *f
	}
	return facts{}
}

// staged runs a command in agy's own program, when that is where it belongs.
// It reports whether it did. The caller does not hold the lock.
func (c *Chat) staged(name, args string) bool {
	if c.stage == nil {
		return false
	}
	c.mu.Lock()
	quick, screen := screens[name]
	// The agents at work are the running agy's, and Relay's form shows them.
	screen = screen && args == "" && (!quick || !c.ready || c.free()) && (name != "agents" || len(c.subagents) == 0)
	// A picker of Relay's takes one choice. With more it is agy's to read.
	more := (name == "model" || name == "effort") && strings.Contains(args, " ")
	c.mu.Unlock()
	opens := (screen || more) && c.stage.Known().Problem == "" && c.stage.Lists(name)
	if !opens && !c.stage.Has(name) {
		return false
	}
	c.take(strings.TrimSpace("/" + name + " " + args))
	return true
}

// take has a command take the conversation over as soon as agy has finished
// what it is doing. Two programs on one conversation would each go on without
// what the other did.
func (c *Chat) take(command string) {
	c.mu.Lock()
	if v := c.visit; v != nil {
		// The one before it gives way, as in the terminal.
		running := v.begun && !v.ended
		if v.ended {
			v.next = command
		} else {
			v.command = command
		}
		c.mu.Unlock()
		if running {
			c.stage.Run(command)
		} else {
			c.stage.Hold(command, visitNote)
		}
		return
	}
	v := &visit{command: command, over: make(chan struct{}, 1)}
	c.visit = v
	c.mu.Unlock()
	c.stage.Hold(command, visitNote)
	go func() {
		for free := 0; ; time.Sleep(visitTick) {
			c.mu.Lock()
			if c.visit != v || c.stdin == nil {
				c.mu.Unlock()
				return
			}
			if free++; !c.free() {
				free = 0
			}
			if free == 2 {
				v.begun = true
				c.part()
				c.stdin, c.ready = nil, false
				c.mu.Unlock()
				return
			}
			c.mu.Unlock()
		}
	}()
}

// free reports whether agy is doing nothing that would be lost if it were
// closed now. The caller holds the lock.
func (c *Chat) free() bool {
	return c.ready && c.turn == nil && !c.menu.changing && len(c.steps) == 0 && len(c.asks) == 0 && len(c.btws) == 0 && len(c.queue) == 0 && !c.shells.Running()
}

// away reports whether agy went to make way for a command. The caller holds
// the lock.
func (c *Chat) away() bool { return c.visit != nil && c.visit.begun }

// visitClosed is told when the command is over. The stage's lock is held.
func (c *Chat) visitClosed() {
	c.mu.Lock()
	defer c.mu.Unlock()
	switch v := c.visit; {
	case v == nil:
	case !v.begun:
		c.visit = nil
	case v.ended:
		v.next = ""
	default:
		v.ended = true
		select {
		case v.over <- struct{}{}:
		default:
		}
	}
}

// takeOver runs the command in agy's own program, and has the next agy
// without a screen carry the conversation on from there.
func (c *Chat) takeOver(done <-chan struct{}) {
	c.mu.Lock()
	v := c.visit
	command := v.command
	c.mu.Unlock()
	c.stage.Run(command)
	select {
	case <-v.over:
	case <-done:
	}
	c.stage.Quit()

	c.mu.Lock()
	defer c.mu.Unlock()
	now, l := c.current(), &c.Launch
	l.Conversation, l.Model, l.Effort = c.session, now.model, now.effort
	l.AddDirs, l.Sandbox = slices.Clone(c.extraDirs), c.sandbox
	if !Open(l.Mode) {
		l.Mode = now.mode
	}
	// Its first message was sent long ago, and a copy was made when it was asked for.
	c.First, l.Fork = nil, false
	c.recall = &recall{known: c.userMessages, said: v.said}
	c.userMessages, c.point = nil, ""
}

// openVisit starts agy's own program on this conversation, as the session is
// set now. One that was switched to skip permissions while it ran asks there.
func (c *Chat) openVisit() (*screen.Term, func(), error) {
	c.mu.Lock()
	now := c.current()
	args := []string{"--conversation", c.session}
	if now.model != "" {
		args = append(args, "--model", now.model)
	}
	if now.effort != "" {
		args = append(args, "--effort", now.effort)
	}
	args = append(args, c.Launch.open()...)
	switch {
	case Open(c.Launch.Mode):
	case now.mode == "" || now.mode == "default":
		args = append(args, "--settings", askFirst)
	default:
		args = append(args, "--mode", now.mode)
	}
	if c.sandbox {
		args = append(args, "--sandbox")
	}
	if c.Launch.Agent != "" {
		args = append(args, "--agent", c.Launch.Agent)
	}
	for _, dir := range c.extraDirs {
		args = append(args, "--add-dir", dir)
	}
	c.mu.Unlock()
	term, err := c.terminal(c.Dir, args...)
	return term, func() {}, err
}

// openBlank starts it on nothing, to read what it lists. It leaves no
// conversation behind as long as no command is run in it. An empty folder of
// Relay's own is all it is given to trust, for this one start.
func (c *Chat) openBlank() (*screen.Term, error) {
	dir, err := os.MkdirTemp("", "relay-agy-menu-")
	if err != nil {
		return nil, err
	}
	// agy knows a folder by its real name.
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return nil, err
	}
	trust, _ := json.Marshal(map[string][]string{"trustedWorkspaces": {real}})
	term, err := c.terminal(real, "--settings", string(trust))
	if err != nil {
		_ = os.RemoveAll(dir)
		return nil, err
	}
	go func() {
		<-term.Done()
		_ = os.RemoveAll(dir)
	}()
	return term, nil
}

func (c *Chat) terminal(dir string, args ...string) (*screen.Term, error) {
	env := c.Env
	if env == nil {
		env = os.Environ()
	}
	return screen.Start(screen.Program{
		// A server of its own is of no use to a program that is about to go.
		Path: c.Launch.Executable, Args: append([]string{"--no-server"}, args...), Dir: dir, Cols: 200, Rows: 120,
		Env: append(slices.Clone(env), "AGY_CLI_DISABLE_AUTO_UPDATE=true"),
	})
}

// visitSink keeps what a command says until it is known whether the
// conversation has it too.
type visitSink struct {
	chat.Sink
	c *Chat
}

func (s visitSink) Panel(panel chat.Panel) { chat.PublishPanel(s.Sink, panel) }
func (s visitSink) Menu(menu chat.Menu)    { chat.PublishMenu(s.Sink, menu) }

func (s visitSink) Put(item chat.Item) {
	if item.Warn {
		s.Sink.Put(item)
		return
	}
	s.c.mu.Lock()
	defer s.c.mu.Unlock()
	if s.c.visit != nil {
		s.c.visit.said = append(s.c.visit.said, item)
	}
}

// recall takes in the conversation as agy tells it again after a command had
// it, so that only what is new in it is shown.
type recall struct {
	chat.Sink
	// known are the person's messages the window has, and said what the
	// command told.
	known []userMessage
	said  []chat.Item
	items []chat.Item
}

func (r *recall) Around(around chat.Around) { chat.PublishAround(r.Sink, around) }
func (r *recall) Modes(modes chat.Modes)    { chat.PublishModes(r.Sink, modes) }

func (r *recall) Put(item chat.Item) {
	if at := r.at(item.ID); at >= 0 {
		r.items[at] = item
		return
	}
	r.items = append(r.items, item)
}

func (r *recall) Append(id, text string) {
	if at := r.at(id); at >= 0 {
		r.items[at].Text += text
	}
}

func (r *recall) Finish(id string) {
	if at := r.at(id); at >= 0 {
		r.items[at].Done = true
	}
}

func (r *recall) at(id string) int {
	return slices.IndexFunc(r.items, func(one chat.Item) bool { return one.ID == id })
}

// sent reports whether the command told of sending a prompt.
func (r *recall) sent(prompt string) bool {
	prompt = strings.Join(strings.Fields(prompt), " ")
	return prompt != "" && slices.ContainsFunc(r.said, func(item chat.Item) bool {
		text := item.Text
		if item.Card != nil {
			for _, line := range item.Card.Lines {
				text += "\n"
				for _, span := range line {
					text += span.Text
				}
			}
		}
		return strings.Contains(strings.Join(strings.Fields(text), " "), prompt)
	})
}

// recollect goes on with the conversation the window has, and adds what a
// command left in it. The caller holds the lock.
func (c *Chat) recollect(r *recall) {
	told := c.userMessages
	c.userMessages = r.known
	from, last := 0, -1
	for i, mine := range r.known {
		at := slices.IndexFunc(told[from:], func(u userMessage) bool { return strings.TrimSpace(u.text) == strings.TrimSpace(mine.text) })
		if last = -1; at >= 0 {
			last, from = from+at, from+at+1
			r.known[i].after = told[last].after
		}
	}
	// What is new begins with the first message of the person's after the
	// last one the window has. One that follows it at once may be a file that
	// went with it, unless the command told of sending it. Where that one is not found nothing is taken
	// for new, rather than shown twice.
	fresh := r.items[len(r.items):]
	if len(r.known) == 0 {
		fresh = r.items
	} else if last >= 0 {
		answered := false
		for at := r.at(told[last].itemID) + 1; at < len(r.items); at++ {
			if r.items[at].Kind != chat.KindUser {
				answered = true
			} else if answered || r.sent(r.items[at].Text) {
				fresh = r.items[at:]
				break
			}
		}
	}
	for _, item := range fresh {
		c.to.Put(item)
		if at := slices.IndexFunc(told, func(u userMessage) bool { return u.itemID == item.ID }); at >= 0 {
			c.userMessages = append(c.userMessages, told[at])
		}
	}
	if len(fresh) > 0 {
		return
	}
	for _, item := range r.said {
		c.to.Put(item)
	}
}
