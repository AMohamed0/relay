//go:build appsmoke

// Command standin is a session's host for the window tests. Where Relay's
// own host runs a real provider without its screen, this one runs a test's
// stand-in: a small shell script that reports its status to the core's way
// (OSC 7501), prints lines and reads lines. What the script prints becomes
// the conversation, a message becomes a line it reads, and a prompt of its
// own becomes an ask that only a click in the window answers. It offers one
// command of its own, /echo, as a provider offers its commands. No
// subscription is used.
//
// It is started as: standin <provider> --executable <script> [other flags].
//
// Started as standin serve <folder>, it is the small server an agent starts
// for a page it wrote: it serves the folder, notes its port and what is sent
// to it in files there, and stops after the first answers.
package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"github.com/AMohamed0/relay/internal/chat"
)

func main() {
	if len(os.Args) == 3 && os.Args[1] == "serve" {
		serve(os.Args[2])
		return
	}
	script := ""
	for i, arg := range os.Args {
		if arg == "--executable" && i+1 < len(os.Args) {
			script = os.Args[i+1]
		}
	}
	if script == "" {
		fmt.Fprintln(os.Stderr, "standin: no --executable")
		os.Exit(2)
	}
	host := &chat.Host{Driver: &bridge{script: script}}
	if err := host.Run(context.Background(), os.Getenv("RELAY_CHATS"), os.Getenv("RELAY_SESSION"), os.Getenv("RELAY_APP")); err != nil {
		fmt.Fprintln(os.Stderr, "standin:", err)
		os.Exit(1)
	}
}

func serve(folder string) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		fmt.Fprintln(os.Stderr, "standin:", err)
		os.Exit(1)
	}
	note := func(name, text string) {
		if err := os.WriteFile(filepath.Join(folder, name), []byte(text), 0o600); err != nil {
			fmt.Fprintln(os.Stderr, "standin:", err)
			os.Exit(1)
		}
	}
	files := http.FileServer(http.Dir(folder))
	server := &http.Server{}
	stopped := make(chan struct{})
	server.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			files.ServeHTTP(w, r)
			return
		}
		body, _ := io.ReadAll(r.Body)
		note("answers", r.URL.Path+" "+string(body))
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"saved":true}`)
		go func() {
			_ = server.Shutdown(context.Background())
			close(stopped)
		}()
	})
	note("port", strconv.Itoa(listener.Addr().(*net.TCPAddr).Port))
	_ = server.Serve(listener)
	<-stopped
}

// bridge is a Driver over a stand-in script.
type bridge struct {
	script string
	to     chat.Sink

	mu    sync.Mutex
	stdin io.Writer
	count int
	// said is the script's last line, which is what a prompt of its own asks.
	said string
	ask  *chat.Item
}

func (b *bridge) id(kind string) string {
	b.count++
	return kind + ":" + strconv.Itoa(b.count)
}

func (b *bridge) Run(ctx context.Context, to chat.Sink) error {
	b.to = to
	// A command of the stand-in's own, as a real provider offers its commands.
	chat.Publish(to, []chat.SlashCommand{{Name: "echo", Description: "Say the words back", Argument: "[words]"}})
	chat.PublishModes(to, modes("careful"))
	chat.PublishAround(to, chat.Around{Placeholder: "Ask the stand-in", Items: []string{"stand-in 1"}, Meter: "90% context left", Context: &chat.Context{Left: 90, Used: 20000, Size: 200000, Held: 30000, Parts: []chat.ContextPart{{Name: "Instructions", Tokens: 5000}, {Name: "Messages", Tokens: 15000}}}, Empty: "? for shortcuts", Working: "esc to interrupt"})
	cmd := exec.CommandContext(ctx, b.script, os.Args[2:]...)
	cmd.Stderr = os.Stderr
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	b.mu.Lock()
	b.stdin = stdin
	b.mu.Unlock()
	out := bufio.NewReader(stdout)
	var line []byte
	flush := func() {
		if text := strings.TrimRight(string(line), "\r"); text != "" {
			b.mu.Lock()
			b.said = text
			id := b.id("text")
			b.mu.Unlock()
			to.Put(chat.Item{ID: id, Kind: chat.KindText, Text: text, Done: true})
		}
		line = line[:0]
	}
	for {
		c, err := out.ReadByte()
		if err != nil {
			break
		}
		switch c {
		case '\n':
			flush()
		case 0x1b:
			// A status report: ESC ] 7501 ; state=... ESC \
			report, _ := out.ReadString('\\')
			flush()
			b.status(strings.TrimSuffix(strings.TrimPrefix(report, "]7501;state="), "\x1b\\"))
		default:
			line = append(line, c)
		}
	}
	flush()
	if err := cmd.Wait(); err != nil && ctx.Err() == nil {
		return err
	}
	return nil
}

// status takes in what the script says of itself. A prompt of its own is
// shown as an ask, and stays one until the window answers it.
func (b *bridge) status(word string) {
	state, kind, _ := strings.Cut(word, ":kind=")
	b.mu.Lock()
	open := b.ask
	if state == chat.StatusBlocked && open == nil {
		item := chat.Item{ID: b.id("ask"), Kind: chat.KindAsk, Ask: &chat.Ask{
			Kind: chat.AskPermission, Title: "Asks before running", Detail: b.said,
			Options: []chat.Option{{ID: "allow", Label: "Allow once", Style: chat.StyleAllow}, {ID: "deny", Label: "Deny", Style: chat.StyleDeny}},
		}}
		b.ask, open = &item, &item
		b.mu.Unlock()
		b.to.Put(item)
	} else {
		b.mu.Unlock()
	}
	b.to.State(chat.State{Status: state, Kind: kind})
}

func (b *bridge) write(line string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.stdin == nil {
		return errors.New("the stand-in is not running")
	}
	_, err := io.WriteString(b.stdin, line+"\n")
	return err
}

func (b *bridge) Send(text string) error {
	b.mu.Lock()
	if b.ask != nil {
		// The script reads its next line as the answer. A message must
		// never be that line.
		b.mu.Unlock()
		return errors.New("the stand-in is waiting for an answer, and a message is not one")
	}
	id := b.id("user")
	b.mu.Unlock()
	b.to.Put(chat.Item{ID: id, Kind: chat.KindUser, Text: text, Done: true})
	return b.write(strings.ReplaceAll(text, "\n", " "))
}

func (b *bridge) Answer(c chat.Command) error {
	b.mu.Lock()
	open := b.ask
	if open == nil || open.ID != c.Ask {
		b.mu.Unlock()
		return errors.New("the stand-in is no longer waiting for that answer")
	}
	b.ask = nil
	b.mu.Unlock()
	answered := *open.Ask
	answered.Answer = map[string]string{"allow": "Allowed", "deny": "Denied"}[c.Option]
	if answered.Answer == "" {
		return errors.New("that is not one of the answers")
	}
	item := *open
	item.Ask, item.Done = &answered, true
	b.to.Put(item)
	return b.write(c.Option)
}

func (b *bridge) Interrupt() error { return nil }

// SendDraft takes a message with what the person attached to it. The script
// is told the message and each attachment by name and kind.
func (b *bridge) SendDraft(d chat.Draft) error {
	b.mu.Lock()
	if b.ask != nil {
		b.mu.Unlock()
		return errors.New("the stand-in is waiting for an answer, and a message is not one")
	}
	id := b.id("user")
	b.mu.Unlock()
	b.to.Put(chat.Item{ID: id, Kind: chat.KindUser, Text: d.Display(), Done: true})
	line := "draft " + strings.ReplaceAll(d.Text, "\n", " ")
	for _, a := range d.Attachments {
		line += " +" + a.Kind + ":" + a.Name
	}
	return b.write(line)
}

// modes are the stand-in's own: one that asks, one that edits, and one that
// asks for nothing and comes with a warning, as a real provider's does.
func modes(current string) chat.Modes {
	return chat.Modes{Current: current, Key: "(shift+tab to cycle)", Cycle: []string{"careful", "edits"}, Options: []chat.Mode{
		{ID: "careful", Label: "Careful", Hint: "careful mode on", Description: "Ask before everything"},
		{ID: "edits", Label: "Edits", Hint: "edits mode on", Description: "Edit without asking"},
		{ID: "open", Label: "Wide open", Hint: "wide open", Description: "Ask for nothing", Open: true,
			Confirm: &chat.Confirm{Title: "Run wide open?", Body: "The stand-in will ask for nothing.", Accept: "Yes, wide open", Cancel: "Cancel"}},
	}}
}

// Shell takes a command the person typed after "!". The stand-in runs
// nothing: it shows the command as a step and tells the script.
func (b *bridge) Shell(command string) error {
	b.mu.Lock()
	id := b.id("shell")
	b.mu.Unlock()
	b.to.Put(chat.Item{ID: id, Kind: chat.KindTool, Done: true, Tool: &chat.Tool{Verb: "!", Title: command, Output: "ran " + command, Status: chat.ToolOK}})
	return b.write("shell " + command)
}

// SetMode takes the person's pick of a mode, tells the script, and says
// which mode it is in now.
func (b *bridge) SetMode(id string) error {
	if id != "careful" && id != "edits" && id != "open" {
		return errors.New("the stand-in has no mode named " + id)
	}
	chat.PublishModes(b.to, modes(id))
	return b.write("mode " + id)
}

// Slash runs the stand-in's one command: the script is given a line that
// says a command was picked, which no message can be mistaken for.
func (b *bridge) Slash(name, args string) error {
	if name != "echo" {
		return errors.New("/" + name + " is unavailable in this stand-in")
	}
	b.mu.Lock()
	if b.ask != nil {
		b.mu.Unlock()
		return errors.New("the stand-in is waiting for an answer, and a command is not one")
	}
	id := b.id("user")
	b.mu.Unlock()
	b.to.Put(chat.Item{ID: id, Kind: chat.KindUser, Text: strings.TrimSpace("/echo " + args), Done: true})
	return b.write("command echo " + strings.ReplaceAll(args, "\n", " "))
}
