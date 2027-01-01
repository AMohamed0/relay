package claude

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/AMohamed0/relay/internal/backstage"
	"github.com/AMohamed0/relay/internal/chat"
	"github.com/AMohamed0/relay/internal/events"
	"github.com/AMohamed0/relay/internal/screen"
)

// footLine is what Claude Code's status line is set to in its hidden
// terminal, so that Relay can tell where its own lines begin.
const footLine = "relay-foot"

// spokenManner is how Claude Code's terminal shows its message box when it
// writes for a screen reader: one thing on each line, and nothing drawn.
var spokenManner = screen.Manner{
	Marks: "$", Spoken: true, Foot: footLine,
	// Its first line says how it writes, before there is anything to answer.
	Starting: func(text string) bool { return !strings.Contains(strings.TrimSpace(text), "\n") },
	Noise: func(text string) bool {
		return strings.HasPrefix(text, "[Screen Reader Mode") || strings.HasPrefix(text, "you: /") ||
			strings.HasSuffix(text, " dismissed") || strings.HasPrefix(text, "⚠ Transcript saving is off") ||
			// The editor is Relay's to choose, not a setting to change here.
			strings.HasPrefix(text, "quoted: Using $EDITOR")
	},
	Working: func(foot string) bool {
		return strings.Contains(foot, "esc to interrupt") || strings.Contains(foot, "↓ to manage")
	},
}

// drawnManner is its message box the way it usually is. Only then does it
// list its commands.
var drawnManner = screen.Manner{Marks: "❯"}

// outside are the commands of Claude Code's terminal that Relay has in its
// own form, and those about the terminal itself.
var outside = []string{"new", "clear", "resume", "continue", "fork", "branch", "exit", "quit", "copy", "diff", "rewind", "checkpoint", "undo", "voice", "tui", "focus", "scroll-speed", "terminal-setup"}

// screens are the commands Relay has a form of its own for, whose screen in
// Claude Code does more. Given by themselves they open that screen.
var screens = []string{"config", "settings", "permissions", "allowed-tools", "plugin", "plugins", "memory", "hooks", "skills"}

// dialogs are like screens, for commands about the conversation.
var dialogs = []string{"advisor", "autocompact", "auto-mode-setup", "import"}

// apart are the commands that are about the person's settings and account and
// not about the conversation. They run beside it, also while Claude Code
// replies. Every other command only the terminal has takes the conversation
// over for as long as it is open.
var apart = append([]string{
	"theme", "keybindings", "privacy-settings", "install-github-app", "install-slack-app", "mobile", "ios", "android", "passes", "powerup",
	"stickers", "letter", "help", "remote-env", "web-setup", "upgrade", "rate-limit-options", "radio",
}, screens...)

// reloaded are the commands whose screen changes what a running Claude Code
// only takes in when it is told to.
var reloaded = []string{"plugin", "plugins", "skills"}

// turn is a command that takes the conversation over from Claude Code
// without its screen.
type turn struct {
	command string
	// begun means Claude Code was told to go, and over is told when the
	// command has ended.
	begun bool
	over  chan struct{}
	// ended means the conversation is on its way back, and next is a command
	// that came meanwhile and takes it over again.
	ended bool
	next  string
	// held is what was sent meanwhile, and said what the command told.
	held [][]byte
	said []chat.Item
}

// Warm gets Claude Code's own program ready, as the person has begun to type
// a command.
func (c *Chat) Warm() {
	c.mu.Lock()
	ready := c.stdin != nil && c.turn == nil
	c.mu.Unlock()
	if c.beside != nil && ready {
		c.beside.Warm()
	}
}

// Press passes on what the person clicked in a command's screen.
func (c *Chat) Press(p chat.Press) error {
	switch {
	case c.beside == nil:
		return screen.ErrChanged
	case c.turns.Busy():
		return c.turns.Press(p)
	}
	if p.Kind == chat.PressPick {
		c.mu.Lock()
		c.reload = c.reload || slices.Contains(reloaded, c.aside)
		c.mu.Unlock()
	}
	return c.beside.Press(p)
}

// prepare sets up the hidden programs, when this session may have them.
func (c *Chat) prepare(conversation string) {
	if !c.Terminal {
		return
	}
	version := func() string {
		c.mu.Lock()
		defer c.mu.Unlock()
		return c.settings.version
	}
	c.beside = &backstage.Stage{Name: "Claude Code", Kind: "beside:", Open: c.openBeside, Manner: spokenManner, To: c.to,
		Lesson: c.openDrawn, LessonManner: drawnManner, Closed: c.besideClosed, Ours: c.serves, Outside: outside, Keep: c.lasts,
		Provider: Provider, Version: version, Menu: c.Menu, Listed: func() {
			c.mu.Lock()
			commands := c.commands
			c.mu.Unlock()
			c.publishCommands(commands)
		}}
	c.turns = &backstage.Stage{Name: "Claude Code", Kind: "turn:", Manner: spokenManner, To: turnSink{c.to, c},
		Lesson: c.openDrawn, Ours: c.serves, Closed: c.turnClosed,
		Open: func() (*screen.Term, func(), error) { return c.openTurn(conversation) }}
}

// serves reports a command Claude Code runs without its screen, or that Relay
// draws from what it hands out.
func (c *Chat) serves(name string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.ContainsFunc(c.commands, func(one chat.SlashCommand) bool { return one.Name == name })
}

// lasts reports a command that belongs to this version of Claude Code. A
// skill, a plugin's command and a server's prompt come and go with the
// folder and the person's settings, and are listed without the screen.
func (c *Chat) lasts(name string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return !strings.Contains(name, ":") && !slices.Contains(c.skills, "/"+name)
}

// staged runs a command in Claude Code's own program, when that is where it
// belongs. It reports whether it did.
func (c *Chat) staged(name, args string) bool {
	if c.beside == nil {
		return false
	}
	bare := strings.TrimSpace(args) == ""
	works := c.beside.Known().Problem == ""
	opens := bare && works && (slices.Contains(screens, name) || slices.Contains(dialogs, name))
	if !opens && !c.beside.Has(name) {
		return false
	}
	command := strings.TrimSpace(commandLine(name, args))
	if slices.Contains(apart, name) {
		c.mu.Lock()
		c.aside, c.reload = name, false
		c.mu.Unlock()
		c.beside.Run(command)
		return true
	}
	c.takeTurn(command)
	return true
}

// takeTurn has a command take the conversation over as soon as Claude Code
// has finished what it is doing. Two programs on one conversation would each
// go on without what the other did.
func (c *Chat) takeTurn(command string) {
	if c.beside.Busy() {
		_ = c.beside.Press(chat.Press{Kind: chat.PressClose})
	}
	c.mu.Lock()
	if t := c.turn; t != nil {
		// The one before it gives way, as in the terminal.
		running := t.begun && !t.ended
		if t.ended {
			t.next = command
		} else {
			t.command = command
		}
		c.mu.Unlock()
		if running {
			c.turns.Run(command)
		} else {
			c.turns.Hold(command, turnNote)
		}
		return
	}
	t := &turn{command: command, over: make(chan struct{}, 1)}
	c.turn = t
	c.mu.Unlock()
	c.turns.Hold(command, turnNote)
	go func() {
		for free := 0; free < 2; time.Sleep(turnTick) {
			c.mu.Lock()
			if c.turn != t || c.stdin == nil {
				c.mu.Unlock()
				return
			}
			c.mu.Unlock()
			if free++; !c.free() {
				free = 0
			}
		}
		c.mu.Lock()
		if c.turn != t || c.stdin == nil {
			c.mu.Unlock()
			return
		}
		t.begun = true
		c.stdin = nil
		c.mu.Unlock()
		c.part()
	}()
}

const (
	turnNote = "Runs once Claude Code has finished what it is doing."
	turnTick = 150 * time.Millisecond
	// goTime is how long Claude Code may take to go before it is ended.
	goTime = 5 * time.Second
)

// free reports whether Claude Code is doing nothing that would be lost if it
// were closed now.
func (c *Chat) free() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.resting && !c.going && !c.reporting && len(c.asks) == 0 && len(c.background) == 0 && len(c.questions) == 0 && !c.shells.Running()
}

// besideClosed is told when a command beside the conversation is over. The
// stage's lock is held.
func (c *Chat) besideClosed() {
	c.mu.Lock()
	reload := c.reload && c.stdin != nil
	c.reload = false
	c.mu.Unlock()
	if reload {
		go func() { _ = c.reloadPlugins() }()
	}
}

// turnClosed is told when the command that takes a turn is over. The stage's
// lock is held.
func (c *Chat) turnClosed() {
	c.mu.Lock()
	defer c.mu.Unlock()
	switch t := c.turn; {
	case t == nil:
	case !t.begun:
		c.turn = nil
	case t.ended:
		t.next = ""
	default:
		t.ended = true
		select {
		case t.over <- struct{}{}:
		default:
		}
	}
}

// yielded reports whether Claude Code went to make way for a command.
func (c *Chat) yielded() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.turn != nil && c.turn.begun
}

// takeOver runs the command, in Claude Code's own program on this
// conversation, and shows what it left there.
func (c *Chat) takeOver(done <-chan struct{}, conversation string) {
	c.mu.Lock()
	t := c.turn
	c.mu.Unlock()
	from := int64(0)
	if info, err := os.Stat(c.transcript(conversation)); err == nil {
		from = info.Size()
	}
	c.turns.Run(t.command)
	select {
	case <-t.over:
	case <-done:
	}
	c.turns.Quit()
	c.mu.Lock()
	said := t.said
	c.mu.Unlock()
	// What the conversation keeps of the command is what it shows from now
	// on, also when it is opened again.
	if c.replay(conversation, from) {
		return
	}
	for _, item := range said {
		c.to.Put(item)
	}
}

// turnSink keeps what a command says until it is known whether the
// conversation has it too.
type turnSink struct {
	chat.Sink
	c *Chat
}

func (s turnSink) Panel(panel chat.Panel) { chat.PublishPanel(s.Sink, panel) }

func (s turnSink) Put(item chat.Item) {
	if !item.Warn {
		s.c.mu.Lock()
		defer s.c.mu.Unlock()
		if s.c.turn != nil {
			s.c.turn.said = append(s.c.turn.said, item)
		}
		return
	}
	s.Sink.Put(item)
}

// transcript is the file Claude Code keeps a conversation in, or nothing when
// it has none yet.
func (c *Chat) transcript(conversation string) string {
	if !events.SafeID(conversation) || c.Home == "" {
		return ""
	}
	found, _ := filepath.Glob(filepath.Join(c.Home, ".claude", "projects", "*", conversation+".jsonl"))
	if len(found) == 0 {
		return ""
	}
	return found[0]
}

// allowed takes in a yes the person gave for the rest of the session, which
// Claude Code keeps only for as long as it runs.
func (c *Chat) allowed(offer json.RawMessage) {
	var to struct {
		Type, Behavior, Destination string
		Directories                 []string
		Rules                       []struct{ ToolName, RuleContent string }
	}
	if json.Unmarshal(offer, &to) != nil || to.Destination != "session" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	switch {
	case to.Type == "addDirectories":
		for _, dir := range to.Directories {
			if filepath.IsAbs(dir) && !slices.Contains(c.extraDirs, dir) {
				c.extraDirs = append(c.extraDirs, dir)
			}
		}
	case to.Type == "addRules" && to.Behavior == "allow":
		for _, rule := range to.Rules {
			text := rule.ToolName
			if rule.RuleContent != "" {
				text += "(" + rule.RuleContent + ")"
			}
			if !slices.Contains(c.allows, text) {
				c.allows = append(c.allows, text)
			}
		}
	}
}

// again is how Claude Code is started once more on the same conversation: as
// it was when it went.
func (c *Chat) again(conversation string) Launch {
	c.mu.Lock()
	defer c.mu.Unlock()
	l := c.Launch
	l.Fork, l.Teleport, l.SessionID, l.Resume = false, "", "", ""
	if c.transcript(conversation) == "" {
		l.SessionID = conversation
	} else {
		l.Resume = conversation
	}
	if shown := (chat.Modes{Current: c.mode}); c.mode != "" {
		l.Mode = Again(shown)
	}
	l.Model, l.Effort = c.kept.Model, c.kept.Effort
	l.AddDirs = slices.Clone(c.extraDirs)
	l.Inline = c.inline(nil)
	return l
}

// inline is the session's settings with what the person allowed in it since,
// and with more. It is empty when the settings file says it all. The lock is
// held.
func (c *Chat) inline(more map[string]any) string {
	if len(c.allows) == 0 && more == nil {
		return ""
	}
	all := map[string]any{}
	if raw, err := os.ReadFile(c.Launch.Settings); err == nil {
		_ = json.Unmarshal(raw, &all)
	}
	rules, _ := all["permissions"].(map[string]any)
	if rules == nil {
		rules = map[string]any{}
	}
	allow, _ := rules["allow"].([]any)
	for _, rule := range c.allows {
		allow = append(allow, rule)
	}
	if allow != nil {
		rules["allow"] = allow
	}
	if more != nil && !c.hasDefaultMode() {
		// Its terminal asks a person who has not chosen a mode to start in
		// whether to make auto that mode. Relay's own picker is for that.
		rules["defaultMode"] = "default"
	}
	all["permissions"] = rules
	maps.Copy(all, more)
	raw, err := json.Marshal(all)
	if err != nil {
		return ""
	}
	return string(raw)
}

// hasDefaultMode reports whether the person set the mode Claude Code starts in.
func (c *Chat) hasDefaultMode() bool {
	var own struct {
		Permissions struct{ DefaultMode string }
	}
	raw, err := os.ReadFile(filepath.Join(c.Home, ".claude", "settings.json"))
	return err == nil && json.Unmarshal(raw, &own) == nil && own.Permissions.DefaultMode != ""
}

// openTurn starts Claude Code's own program on this conversation.
func (c *Chat) openTurn(conversation string) (*screen.Term, func(), error) {
	l := c.again(conversation)
	c.mu.Lock()
	l.Inline = c.inline(marked)
	c.mu.Unlock()
	return c.open(l, spokenSize, nil, "--ax-screen-reader")
}

// marked has its status line say where its own lines begin.
var marked = map[string]any{"statusLine": map[string]string{"type": "command", "command": "echo " + footLine}}

// openBeside starts it on nothing, for the person's settings. It leaves no
// conversation behind, and starts none of the servers a conversation uses.
func (c *Chat) openBeside() (*screen.Term, func(), error) {
	return c.open(c.blank(marked), spokenSize, []string{"CLAUDE_CODE_SKIP_PROMPT_HISTORY=1"}, "--ax-screen-reader")
}

// openDrawn starts it the way it usually looks, to read what it lists.
func (c *Chat) openDrawn() (*screen.Term, error) {
	term, _, err := c.open(c.blank(map[string]any{}), screen.Program{}, []string{"CLAUDE_CODE_SKIP_PROMPT_HISTORY=1"})
	return term, err
}

func (c *Chat) blank(more map[string]any) Launch {
	c.mu.Lock()
	defer c.mu.Unlock()
	return Launch{Executable: c.Launch.Executable, Settings: c.Launch.Settings, Mode: "manual", AddDirs: slices.Clone(c.extraDirs), Inline: c.inline(more), NoServers: true}
}

// spokenSize is wide and tall, so that a list is on the screen whole. The
// longest by far is that of all its releases, one line each.
var spokenSize = screen.Program{Cols: 200, Rows: 1000}

func (c *Chat) open(l Launch, p screen.Program, env []string, args ...string) (*screen.Term, func(), error) {
	argv, err := l.TerminalArgv()
	if err != nil {
		return nil, nil, err
	}
	from := c.Env
	if from == nil {
		from = os.Environ()
	}
	from = append(slices.Clone(from), checkpoints,
		// It would wait for a screen reader to finish its first words.
		"CLAUDE_AX_STARTUP_QUIET_MS=1", "DISABLE_AUTOUPDATER=1")
	p.Path, p.Args, p.Dir, p.Env = argv[0], append(argv[1:], args...), c.Dir, append(from, env...)
	term, err := screen.Start(p)
	return term, func() {}, err
}
