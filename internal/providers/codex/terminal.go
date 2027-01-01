package codex

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/AMohamed0/relay/internal/backstage"
	"github.com/AMohamed0/relay/internal/chat"
	"github.com/AMohamed0/relay/internal/screen"
)

// worked is the line Codex's terminal ends a turn with.
var worked = regexp.MustCompile(`^[\s─•]*Worked for \d`)

// codexManner is how Codex's terminal program shows its message box.
var codexManner = screen.Manner{
	Marks:    "›",
	Noise:    func(text string) bool { return strings.Contains(text, "esc to interrupt") || worked.MatchString(text) },
	Starting: func(screen string) bool { return strings.Contains(screen, "Resuming session…") },
}

// ours are the commands Relay carries out itself over Codex's app server:
// those whose outcome Relay keeps a record of, that open a conversation, or
// that the app server does at once. Every other command Codex lists, now or
// in a later version, runs in Codex's own program.
var ours = []string{
	"permissions", "model", "effort", "fast", "plan", "default", "compact", "review", "context", "pwd", "cwd", "cd", "side", "btw", "recap",
	"agents", "subagents", "archive", "delete", "export", "login", "logout", "ps", "stop", "clean", "init", "goal", "warnings",
}

func isOurs(name string) bool { return slices.Contains(ours, name) }

// outside are the commands of Codex's program that Relay has in its own
// form, such as opening another conversation, and those about the text box
// of a terminal.
var outside = []string{"new", "clear", "resume", "fork", "worktree", "quit", "exit", "copy", "raw", "vim", "diff", "mention", "voice", "tui"}

// hidden reports whether a command runs in Codex's own program.
func (c *Chat) hidden(name, args string) bool {
	if c.stage == nil {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if name == "goal" && args == "" && c.activeGoal == "" && c.stage.Has("persistent") {
		// Where Codex has a persistent mode, /goal by itself turns it on or off.
		return true
	}
	if name == "review" && args == "" && c.stage.Lists(name) && c.stage.Known().Problem == "" {
		// By itself it asks what to review, with the branches and commits to pick from.
		return true
	}
	return c.stage.Has(name) && !slices.ContainsFunc(c.commands.skills, func(one skill) bool { return one.Name == name })
}

// Warm gets Codex's own program ready, as the person has begun to type a command.
func (c *Chat) Warm() {
	c.mu.Lock()
	ready := c.ready && c.stdin != nil
	c.mu.Unlock()
	if c.stage != nil && ready {
		c.stage.Warm()
	}
}

// Press passes on what the person clicked in a command's screen.
func (c *Chat) Press(p chat.Press) error {
	if c.stage == nil {
		return screen.ErrChanged
	}
	return c.stage.Press(p)
}

// prepare sets up the hidden program, when this session may have one.
func (c *Chat) prepare() {
	if c.Terminal == "" {
		return
	}
	c.stage = &backstage.Stage{Name: "Codex", Open: c.openTerminal, Manner: codexManner, To: stageSink{c.to, &c.mirror}, Ours: isOurs, Outside: outside,
		Provider: Provider, Version: func() string { return userAgentVersion(c.version) }, Menu: c.Menu, Listed: c.publishCommands, Check: c.check,
		Acting: func(on bool) {
			c.mu.Lock()
			gate := c.gate
			c.acting = on
			c.mu.Unlock()
			if gate != nil {
				gate.act(on)
			}
		}}
}

// mirror is what the conversation has said lately. Codex's terminal shows the
// conversation as it goes on, also while a command is open, and only what is
// not part of it came of the command.
type mirror struct {
	mu   sync.Mutex
	text []byte
}

// mirrored is how much of the conversation is kept to compare with.
const mirrored = 128 << 10

// letters are what is left of a text however it is wrapped or marked up.
func letters(text string) []byte {
	var all []byte
	for _, r := range text {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			all = utf8.AppendRune(all, r)
		}
	}
	return all
}

// hear takes in every text of a notice about the conversation.
func (m *mirror) hear(params json.RawMessage) {
	m.mu.Lock()
	defer m.mu.Unlock()
	read := json.NewDecoder(bytes.NewReader(params))
	for {
		word, err := read.Token()
		if err != nil {
			break
		}
		if text, ok := word.(string); ok {
			m.text = append(m.text, letters(text)...)
		}
	}
	if over := len(m.text) - mirrored; over > 0 {
		m.text = slices.Delete(m.text, 0, over)
	}
}

// has reports whether all these lines are the conversation's. A step begins
// with what kind it is, which only the terminal says.
func (m *mirror) has(lines []string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return !slices.ContainsFunc(lines, func(line string) bool {
		_, step, _ := strings.Cut(strings.TrimLeft(line, " •└│"), " ")
		rest := letters(step)
		return !bytes.Contains(m.text, letters(line)) && (len(rest) < 4 || !bytes.Contains(m.text, rest))
	})
}

// stageSink leaves out what the terminal shows of the conversation itself.
type stageSink struct {
	chat.Sink
	mirror *mirror
}

func (s stageSink) Panel(panel chat.Panel) { chat.PublishPanel(s.Sink, panel) }
func (s stageSink) Menu(menu chat.Menu)    { chat.PublishMenu(s.Sink, menu) }

func (s stageSink) Put(item chat.Item) {
	lines := []string{item.Text}
	if item.Card != nil {
		lines = lines[:0]
		for _, line := range item.Card.Lines {
			text := ""
			for _, span := range line {
				text += span.Text
			}
			lines = append(lines, text)
		}
	}
	if !item.Warn && s.mirror.has(lines) {
		return
	}
	s.Sink.Put(item)
}

// openTerminal starts Codex's own program on this conversation. It reaches
// Codex through the gateway only, which lets nothing in but this one program.
func (c *Chat) openTerminal() (*screen.Term, func(), error) {
	var leader atomic.Int64
	gate, err := openGateway(c, c.Terminal, func(conn net.Conn) bool { return led(conn, &leader) })
	if err != nil {
		return nil, nil, err
	}
	c.mu.Lock()
	thread, acting := c.thread, c.acting
	c.mu.Unlock()
	gate.act(acting)
	term, err := screen.Start(screen.Program{Path: c.Launch.Executable, Dir: c.Dir, Env: c.Env,
		// Vim keys in the box would change what is typed there.
		Args: []string{"--remote", "unix://" + c.Terminal, "-c", "tui.vim_mode_default=false", "-C", c.Dir, "resume", thread}})
	if err != nil {
		gate.close()
		return nil, nil, err
	}
	leader.Store(int64(term.PID()))
	return term, gate.close, nil
}

// led reports whether a connection comes from the hidden program or a
// process it started. The program leads a process group of its own.
func led(conn net.Conn, leader *atomic.Int64) bool {
	pid, err := chat.PeerPID(conn)
	if err != nil {
		return false
	}
	group, err := syscall.Getpgid(pid)
	if err != nil {
		return false
	}
	// It may connect before the call that started it has returned.
	for range 100 {
		if want := leader.Load(); want != 0 {
			return int64(group) == want
		}
		time.Sleep(10 * time.Millisecond)
	}
	return false
}

// surfaces reads what the person's status line and title show in Codex, so
// that Relay shows the same, also after they changed it in Codex's own screen.
func (c *Chat) surfaces() {
	_ = c.lookup("config/read", map[string]any{"includeLayers": false}, func(raw json.RawMessage, no *refusal) {
		var read struct {
			Config struct {
				TUI struct {
					StatusLine []string `json:"status_line"`
					Title      []string `json:"terminal_title"`
				} `json:"tui"`
			} `json:"config"`
		}
		if no != nil || json.Unmarshal(raw, &read) != nil {
			return
		}
		c.mu.Lock()
		c.statusLine, c.titleLine = read.Config.TUI.StatusLine, read.Config.TUI.Title
		c.mu.Unlock()
		c.publishAround()
	})
}

// lasting is what Codex's terminal shows by its message box of a thread that
// goes on by itself: that it does, or that it sleeps until it goes on. In
// plan mode it does neither. The lock is held.
func (c *Chat) lasting() string {
	switch {
	case c.commands.effort != "persistent" || c.commands.mode == "plan":
		return ""
	case len(c.dozing) > 0:
		return "∞ Sleeping"
	}
	return "∞ Persistent"
}

// slept says how long a sleep is, the way Codex's terminal does.
func slept(ms int64) string {
	d := (time.Duration(ms) * time.Millisecond).Round(time.Second)
	switch {
	case d >= time.Hour:
		return fmt.Sprintf("%dh %02dm", int(d.Hours()), int(d.Minutes())%60)
	case d >= time.Minute:
		return fmt.Sprintf("%dm %02ds", int(d.Minutes()), int(d.Seconds())%60)
	}
	return fmt.Sprintf("%ds", int(d.Seconds()))
}

// spelled turns a name such as imageGeneration into words.
func spelled(name string) string {
	var b strings.Builder
	for i, r := range name {
		switch {
		case r == '_' || r == '-' || r == '/':
			b.WriteByte(' ')
		case unicode.IsUpper(r) && i > 0:
			b.WriteByte(' ')
			b.WriteRune(unicode.ToLower(r))
		case i == 0:
			b.WriteRune(unicode.ToUpper(r))
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}
