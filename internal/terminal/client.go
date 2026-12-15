// Package terminal is Relay's client for Herdr Core (hc), the background
// runtime that owns agent terminals and keeps them alive while Relay is closed.
//
// It speaks plain-mode JSON-RPC 2.0, one message per line on the core's Unix
// socket, at protocol generation 1 as pinned at herdr-core v0.1.23
// (schema/README.md and schema/hc.openrpc.json in that repository).
package terminal

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"path/filepath"
	"sync"
	"time"
)

// Generation is the Herdr Core protocol generation this client speaks.
const Generation = 1

// maxLine bounds one JSON-RPC message, matching the core's 16 MiB frame limit.
const maxLine = 16 << 20

// Stable error kinds the core reports in error.data.kind.
const (
	KindNotFound    = "not_found"
	KindUnavailable = "unavailable"
	KindBlocked     = "blocked"
)

// Error is a JSON-RPC error from the core.
type Error struct {
	Method  string
	Code    int
	Kind    string
	Message string
	Hint    string
}

func (e *Error) Error() string {
	if e.Kind == "" {
		return fmt.Sprintf("terminal: %s: %s", e.Method, e.Message)
	}
	return fmt.Sprintf("terminal: %s: %s (%s)", e.Method, e.Message, e.Kind)
}

// IsKind reports whether err is a core error of the given kind.
func IsKind(err error, kind string) bool {
	var e *Error
	return errors.As(err, &e) && e.Kind == kind
}

// Client is one request connection to a core. Calls are serialized; use one
// client per goroutine that needs to call side by side. A call that is
// cancelled or fails on the wire closes the connection, because the next
// reply could no longer be matched to its request: dial again.
type Client struct {
	conn  net.Conn
	lines lineReader
	hello Hello

	mu     sync.Mutex
	nextID uint64
	broken error
}

// Dial connects to the core listening on socket and checks that it speaks
// this client's protocol generation.
func Dial(ctx context.Context, socket string) (*Client, error) {
	var d net.Dialer
	conn, err := d.DialContext(ctx, "unix", socket)
	if err != nil {
		return nil, fmt.Errorf("terminal: connect to core: %w", err)
	}
	c := &Client{conn: conn, lines: lineReader{r: bufio.NewReader(conn)}}
	params := struct {
		Generation int `json:"generation"`
	}{Generation}
	if err := c.call(ctx, "hello", params, &c.hello); err != nil {
		conn.Close()
		return nil, err
	}
	if c.hello.Generation != Generation {
		conn.Close()
		return nil, fmt.Errorf("terminal: core speaks protocol generation %d, want %d", c.hello.Generation, Generation)
	}
	return c, nil
}

// Hello returns what the core said about itself when the connection opened.
func (c *Client) Hello() Hello { return c.hello }

// Close ends the connection. Terminals keep running.
func (c *Client) Close() error { return c.conn.Close() }

// RunParams describes a program to start in a new terminal.
type RunParams struct {
	// Argv is the executable, as an absolute path, and its arguments. No shell
	// is involved, and an absolute path can never name a core template.
	Argv []string `json:"argv"`
	// Cwd is the absolute working directory.
	Cwd    string            `json:"cwd"`
	Name   string            `json:"name,omitempty"`
	Env    map[string]string `json:"env,omitempty"`
	Labels map[string]string `json:"labels,omitempty"`
}

// Run starts a program in a new terminal and returns without waiting for it.
// The terminal has no parent terminal and types no notes into one: Relay
// keeps parent links and delivers results itself.
func (c *Client) Run(ctx context.Context, p RunParams) (Terminal, error) {
	if len(p.Argv) == 0 || !filepath.IsAbs(p.Argv[0]) {
		return Terminal{}, errors.New("terminal: run needs an absolute executable path")
	}
	if !filepath.IsAbs(p.Cwd) {
		return Terminal{}, errors.New("terminal: run needs an absolute working directory")
	}
	params := struct {
		RunParams
		NoParent bool `json:"no_parent"`
		NoNotify bool `json:"no_notify"`
		Wait     bool `json:"wait"`
	}{RunParams: p, NoParent: true, NoNotify: true, Wait: false}
	var t Terminal
	err := c.call(ctx, "terminal.run", params, &t)
	return t, err
}

// List returns the live terminals carrying all of the given labels.
func (c *Client) List(ctx context.Context, labels map[string]string) ([]Terminal, error) {
	return c.list(ctx, labels, false)
}

// ListAll is List with the terminals whose programs have ended, for as long
// as the core keeps their records.
func (c *Client) ListAll(ctx context.Context, labels map[string]string) ([]Terminal, error) {
	return c.list(ctx, labels, true)
}

func (c *Client) list(ctx context.Context, labels map[string]string, all bool) ([]Terminal, error) {
	params := struct {
		Labels map[string]string `json:"labels,omitempty"`
		All    bool              `json:"all,omitempty"`
	}{labels, all}
	var result struct {
		Terminals []Terminal `json:"terminals"`
	}
	err := c.call(ctx, "terminal.list", params, &result)
	return result.Terminals, err
}

// Get returns one terminal, live or finished, by address or name.
func (c *Client) Get(ctx context.Context, terminal string) (Terminal, error) {
	var t Terminal
	err := c.call(ctx, "terminal.get", target{terminal}, &t)
	return t, err
}

// Kill ends a terminal's program on purpose. Closing a client never does.
func (c *Client) Kill(ctx context.Context, terminal string) (Terminal, error) {
	var t Terminal
	err := c.call(ctx, "terminal.kill", target{terminal}, &t)
	return t, err
}

// Send types text into the terminal's program and submits it. The core
// refuses with KindBlocked while the program waits on a prompt of its own, so
// a send can never answer a permission dialog.
//
// Text with line breaks goes as it is. The core pastes it, in a bracketed
// paste when the program asked for one, and then submits it once. Paste
// marks added here would reach the program as part of the message.
func (c *Client) Send(ctx context.Context, terminal, text string) error {
	params := struct {
		Terminal string `json:"terminal"`
		Text     string `json:"text"`
	}{terminal, text}
	return c.call(ctx, "terminal.send", params, nil)
}

// SendIfIdle is Send for a first message: the core types it only if the
// program's own status is exactly idle, and refuses otherwise.
func (c *Client) SendIfIdle(ctx context.Context, terminal, text string) error {
	return c.SendIf(ctx, terminal, text, "idle")
}

// SendIf types text only if the program's own status is exactly state, and
// the core refuses otherwise. The core knows this condition for idle and
// for working only: it cannot be asked to type into a program that is done.
func (c *Client) SendIf(ctx context.Context, terminal, text, state string) error {
	params := struct {
		Terminal string `json:"terminal"`
		Text     string `json:"text"`
		If       string `json:"if"`
	}{terminal, text, state}
	return c.call(ctx, "terminal.send", params, nil)
}

// Read returns the terminal's screen text without attaching to it.
func (c *Client) Read(ctx context.Context, terminal string) (ReadResult, error) {
	var r ReadResult
	err := c.call(ctx, "terminal.read", target{terminal}, &r)
	return r, err
}

type target struct {
	Terminal string `json:"terminal"`
}

type request struct {
	Version string `json:"jsonrpc"`
	ID      uint64 `json:"id"`
	Method  string `json:"method"`
	Params  any    `json:"params"`
}

type response struct {
	ID     *uint64         `json:"id"`
	Result json.RawMessage `json:"result"`
	Error  *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Data    struct {
			Kind string `json:"kind"`
			Hint string `json:"hint"`
		} `json:"data"`
	} `json:"error"`
}

func (c *Client) call(ctx context.Context, method string, params, result any) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.broken != nil {
		return c.broken
	}
	c.nextID++
	id := c.nextID
	line, err := json.Marshal(request{Version: "2.0", ID: id, Method: method, Params: params})
	if err != nil {
		return fmt.Errorf("terminal: encode %s: %w", method, err)
	}

	stop := context.AfterFunc(ctx, func() { _ = c.conn.SetDeadline(time.Unix(1, 0)) })
	resp, err := c.roundTrip(append(line, '\n'), id)
	if !stop() {
		// Cancellation reached the connection, so it may be mid-message.
		c.fail(context.Cause(ctx))
		if err != nil {
			return fmt.Errorf("terminal: %s: %w", method, context.Cause(ctx))
		}
	}
	if err != nil {
		c.fail(err)
		return fmt.Errorf("terminal: %s: %w", method, err)
	}
	if e := resp.Error; e != nil {
		return &Error{Method: method, Code: e.Code, Kind: e.Data.Kind, Message: e.Message, Hint: e.Data.Hint}
	}
	if result == nil {
		return nil
	}
	if err := json.Unmarshal(resp.Result, result); err != nil {
		return fmt.Errorf("terminal: decode %s result: %w", method, err)
	}
	return nil
}

func (c *Client) roundTrip(line []byte, id uint64) (response, error) {
	if _, err := c.conn.Write(line); err != nil {
		return response{}, err
	}
	for {
		raw, err := c.lines.next()
		if err != nil {
			return response{}, err
		}
		var resp response
		if err := json.Unmarshal(raw, &resp); err != nil {
			return response{}, fmt.Errorf("malformed reply: %w", err)
		}
		if resp.ID != nil && *resp.ID == id {
			return resp, nil
		}
	}
}

func (c *Client) fail(err error) {
	if c.broken == nil {
		c.broken = fmt.Errorf("terminal: connection closed: %w", err)
		c.conn.Close()
	}
}

// lineReader reads newline-terminated messages. An unfinished line survives a
// read error, so a reader interrupted by a deadline can carry on afterwards.
type lineReader struct {
	r    *bufio.Reader
	part []byte
}

func (l *lineReader) next() ([]byte, error) {
	for {
		chunk, err := l.r.ReadSlice('\n')
		l.part = append(l.part, chunk...)
		switch {
		case err == nil:
			line := l.part
			l.part = nil
			return line, nil
		case !errors.Is(err, bufio.ErrBufferFull):
			return nil, err
		case len(l.part) > maxLine:
			return nil, fmt.Errorf("message exceeds %d bytes", maxLine)
		}
	}
}
