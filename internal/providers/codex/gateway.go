package codex

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
)

// gateway lets Codex's own terminal program join this conversation, hidden,
// for the commands that only that program has.
//
// The program believes it talks to a Codex app server. What it asks goes to
// Codex over the one connection Relay has, so Codex sees a single client.
// That is what keeps the conversation in one place: Codex asks for an
// approval once, on that connection, and the gateway never passes the request
// on. Only Relay's window can answer it.
//
// The gateway also refuses what would take the program out of this
// conversation or stop the person's turn, and lets it change nothing at all
// until the person has picked a command.
type gateway struct {
	chat   *Chat
	path   string
	server *http.Server
	mu     sync.Mutex
	guests map[*guest]struct{}
	// acting is true while a command the person picked is open.
	acting bool
}

// guest is one connection of the hidden program's.
type guest struct{ out chan []byte }

// guestCalls is where the numbers of the hidden program's requests begin,
// apart from Relay's own.
const guestCalls = 1 << 28

// guestBacklog is how many lines wait for the hidden program. One that falls
// further behind is let go: it is opened again when it is next needed.
const guestBacklog = 4096

// openGateway listens on a socket of its own. member says whether a
// connection is the hidden program's: nobody else on this Mac may connect,
// whatever they know of the path.
func openGateway(c *Chat, path string, member func(net.Conn) bool) (*gateway, error) {
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	listener, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(path, 0o600); err != nil {
		_ = listener.Close()
		return nil, err
	}
	g := &gateway{chat: c, path: path, guests: map[*guest]struct{}{}}
	g.server = &http.Server{Handler: http.HandlerFunc(g.serve), ReadHeaderTimeout: 5 * time.Second,
		ConnContext: func(ctx context.Context, conn net.Conn) context.Context {
			return context.WithValue(ctx, peer{}, member(conn))
		}}
	go func() { _ = g.server.Serve(listener) }()
	c.mu.Lock()
	c.gate = g
	c.mu.Unlock()
	return g, nil
}

type peer struct{}

func (g *gateway) close() {
	g.chat.mu.Lock()
	if g.chat.gate == g {
		g.chat.gate = nil
	}
	g.chat.mu.Unlock()
	_ = g.server.Close()
	g.mu.Lock()
	for one := range g.guests {
		delete(g.guests, one)
		close(one.out)
	}
	g.mu.Unlock()
	_ = os.Remove(g.path)
}

// act says whether a command the person picked is open.
func (g *gateway) act(on bool) {
	g.mu.Lock()
	g.acting = on
	g.mu.Unlock()
}

func (g *gateway) serve(w http.ResponseWriter, r *http.Request) {
	if known, _ := r.Context().Value(peer{}).(bool); !known {
		http.Error(w, "not for you", http.StatusForbidden)
		return
	}
	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer func() { _ = conn.CloseNow() }()
	conn.SetReadLimit(64 << 20)
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	one := &guest{out: make(chan []byte, guestBacklog)}
	g.mu.Lock()
	g.guests[one] = struct{}{}
	g.mu.Unlock()
	defer g.leave(one)
	go func() {
		defer stop()
		for line := range one.out {
			if conn.Write(ctx, websocket.MessageText, line) != nil {
				return
			}
		}
	}()
	for {
		_, line, err := conn.Read(ctx)
		if err != nil {
			return
		}
		g.asked(one, line)
	}
}

func (g *gateway) leave(one *guest) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if _, here := g.guests[one]; here {
		delete(g.guests, one)
		close(one.out)
	}
}

// give queues a line for the hidden program.
func (g *gateway) give(one *guest, line []byte) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if _, here := g.guests[one]; !here {
		return
	}
	select {
	case one.out <- line:
	default:
		delete(g.guests, one)
		close(one.out)
	}
}

// guestReply is an answer to the hidden program.
type guestReply struct {
	ID     json.RawMessage `json:"id"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *refusal        `json:"error,omitempty"`
}

func (g *gateway) reply(one *guest, id, result json.RawMessage, no *refusal) {
	if no == nil && len(result) == 0 {
		result = json.RawMessage("null")
	}
	if line, err := json.Marshal(guestReply{ID: id, Result: result, Error: no}); err == nil {
		g.give(one, line)
	}
}

// asked passes on what the hidden program asks of Codex, or answers for it.
func (g *gateway) asked(one *guest, line []byte) {
	var m message
	if json.Unmarshal(line, &m) != nil || m.Method == "" || len(m.ID) == 0 {
		// A notice, such as that it has started. Codex had Relay's.
		return
	}
	c := g.chat
	c.mu.Lock()
	hello, thread := c.hello, c.thread
	c.mu.Unlock()
	if m.Method == "initialize" {
		g.reply(one, m.ID, hello, nil)
		return
	}
	g.mu.Lock()
	acting := g.acting
	g.mu.Unlock()
	params, no := admitted(m.Method, m.Params, thread, acting)
	if no != "" {
		g.reply(one, m.ID, nil, &refusal{Code: -32600, Message: no})
		return
	}
	if !acting && (m.Method == "thread/list" || m.Method == "thread/turns/list" || m.Method == "thread/items/list") {
		// On its way up it reads this conversation to draw it, and others to
		// list them if it is asked to. Nobody looks, and nobody has asked.
		g.reply(one, m.ID, json.RawMessage(`{"data":[],"nextCursor":null}`), nil)
		return
	}
	if m.Method == "thread/unsubscribe" {
		// It leaves; the conversation stays Relay's.
		g.reply(one, m.ID, json.RawMessage(`{"status":"unsubscribed"}`), nil)
		return
	}
	c.mu.Lock()
	c.guested++
	id := guestCalls + c.guested
	c.mu.Unlock()
	err := c.ask(id, m.Method, params, func(result json.RawMessage, no *refusal) {
		switch {
		case no == nil && m.Method == "config/read":
			result = trusting(result, c.Dir)
		case no != nil && m.Method == "thread/resume":
			// Codex writes a thread down once something is said in it, and
			// finds none to resume before that. It is open all the same.
			if fresh := c.unwritten(); fresh != nil {
				result, no = fresh, nil
			}
		case no == nil && strings.HasPrefix(m.Method, "config/") && changes(m.Method):
			// What the person changed may be what Relay shows as well.
			c.surfaces()
		}
		g.reply(one, m.ID, result, no)
	})
	if err != nil {
		g.reply(one, m.ID, nil, &refusal{Code: -32603, Message: err.Error()})
	}
}

// elsewhere are requests that would take the hidden program to another
// conversation, or end this one. Relay has a session for each conversation.
var elsewhere = []string{"thread/start", "thread/fork", "thread/archive", "thread/delete", "thread/revert"}

// admitted says whether the hidden program may ask something, and with what.
// A reason means it may not.
func admitted(method string, params json.RawMessage, thread string, acting bool) (json.RawMessage, string) {
	var named struct {
		Thread string `json:"threadId"`
	}
	_ = json.Unmarshal(params, &named)
	switch {
	case slices.Contains(elsewhere, method):
		return nil, "Relay opens a session of its own for that."
	case method == "turn/interrupt":
		// Escape closes the program's menus. It must never reach the turn.
		return nil, "Stop the turn from Relay's message box."
	case method == "thread/resume":
		if named.Thread != thread {
			return nil, "Relay opens a session of its own for that."
		}
		// The thread runs already, as Relay set it up. The program joins it
		// as it is, and brings no settings of its own.
		return joining(params), ""
	case !acting && changes(method):
		return nil, "Pick a command in Relay first."
	case strings.HasPrefix(method, "turn/") && named.Thread != thread:
		return nil, "That is not this conversation."
	}
	return params, ""
}

// unwritten is a thread nothing was said in yet, the way Codex describes one
// it resumes: as it was opened, with the settings changed since. It is nil
// once a turn has begun.
func (c *Chat) unwritten() json.RawMessage {
	c.mu.Lock()
	defer c.mu.Unlock()
	var whole, settings map[string]json.RawMessage
	if len(c.began) > 0 || c.turn != "" || json.Unmarshal(c.opened, &whole) != nil {
		return nil
	}
	_ = json.Unmarshal(c.settled, &settings)
	for name, value := range settings {
		switch name {
		case "effort":
			name = "reasoningEffort"
		case "sandboxPolicy":
			name = "sandbox"
		}
		if _, known := whole[name]; known || name == "collaborationMode" {
			whole[name] = value
		}
	}
	line, err := json.Marshal(whole)
	if err != nil {
		return nil
	}
	return line
}

// changes reports whether a request does more than look. A kind of request
// that Relay does not know counts as one that does.
func changes(method string) bool {
	last := method[strings.LastIndex(method, "/")+1:]
	return last != "read" && last != "list" && last != "get" && last != "installed" && !strings.HasPrefix(last, "list") && !strings.HasPrefix(last, "get") && !strings.HasPrefix(last, "check")
}

// joining keeps of a request to resume only which thread it is about. What
// was said in it is not drawn again.
func joining(params json.RawMessage) json.RawMessage {
	var all map[string]json.RawMessage
	if json.Unmarshal(params, &all) != nil {
		return params
	}
	kept := map[string]json.RawMessage{}
	kept["threadId"], kept["excludeTurns"] = all["threadId"], json.RawMessage("true")
	line, _ := json.Marshal(kept)
	return line
}

// trusting tells the hidden program that the session's folder is trusted, as
// the person said in Relay when they added it. It is told in memory only:
// nothing is written to the person's own settings.
func trusting(result json.RawMessage, dir string) json.RawMessage {
	var whole, config map[string]json.RawMessage
	if json.Unmarshal(result, &whole) != nil || json.Unmarshal(whole["config"], &config) != nil {
		return result
	}
	projects := map[string]json.RawMessage{}
	_ = json.Unmarshal(config["projects"], &projects)
	if projects == nil {
		projects = map[string]json.RawMessage{}
	}
	for _, one := range foldersOf(dir) {
		projects[one] = json.RawMessage(`{"trust_level":"trusted"}`)
	}
	config["projects"], _ = json.Marshal(projects)
	whole["config"], _ = json.Marshal(config)
	changed, err := json.Marshal(whole)
	if err != nil {
		return result
	}
	return changed
}

// overheard passes a notice of Codex's on to the hidden program. What the
// turn writes is left out: Relay shows it, and the program would only draw it
// a second time where nobody looks.
func (g *gateway) overheard(method string, line []byte) {
	if strings.HasPrefix(method, "item/") || method == "serverRequest/resolved" || method == "turn/diff/updated" {
		return
	}
	g.mu.Lock()
	guests := make([]*guest, 0, len(g.guests))
	for one := range g.guests {
		guests = append(guests, one)
	}
	g.mu.Unlock()
	for _, one := range guests {
		g.give(one, slices.Clone(line))
	}
}

// foldersOf are the names Codex may know a folder by.
func foldersOf(dir string) []string {
	all := []string{dir}
	if real, err := filepath.EvalSymlinks(dir); err == nil && real != dir {
		all = append(all, real)
	}
	return all
}
