package terminal

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"time"
)

// A framed connection carries [channel u32][kind u8][length u32][payload],
// little-endian. Channel 0 is JSON-RPC. A view has a channel of its own.
const (
	frameHeader = 9
	frameLimit  = 16 << 20

	frameData   = 0 // terminal bytes, or JSON-RPC on channel 0
	frameCredit = 1 // u32: the receiver consumed this many bytes
	frameClose  = 2 // the channel is over
	frameResize = 3 // u16 columns, u16 rows
	frameFocus  = 4 // 1 gained, 0 lost
)

// ViewOptions describes the screen that will show a terminal.
type ViewOptions struct {
	// Cols and Rows are the screen's size in cells.
	Cols, Rows int
	// History is how many lines of scrollback to paint first.
	History int
	// Observe makes the view watch only: it can neither type nor resize.
	Observe bool
}

// ErrViewEnded means the core closed the view: the terminal's program ended,
// or the core lost the terminal. The terminal's record says which.
var ErrViewEnded = errors.New("terminal: view ended")

// View is a live view of one terminal's screen. Closing it detaches and
// leaves the program running: only Client.Kill ends a program.
//
// Next is for one goroutine. Type, Resize, Focus and Close may be called from others.
type View struct {
	// Terminal is the terminal's record when the view opened.
	Terminal Terminal

	conn    net.Conn
	r       *bufio.Reader
	channel uint32
	unread  int // bytes handed out by Next and not yet acknowledged

	mu     sync.Mutex // guards writes to conn
	closed bool
}

// Attach opens a view of a live terminal. The first bytes repaint its screen
// as it is, and the rest follow as the program prints them.
func Attach(ctx context.Context, socket, terminal string, o ViewOptions) (*View, error) {
	if o.Cols <= 0 || o.Rows <= 0 || o.Cols > 0xffff || o.Rows > 0xffff {
		return nil, errors.New("terminal: a view needs a size in cells")
	}
	var d net.Dialer
	conn, err := d.DialContext(ctx, "unix", socket)
	if err != nil {
		return nil, fmt.Errorf("terminal: connect to core: %w", err)
	}
	stop := context.AfterFunc(ctx, func() { _ = conn.SetDeadline(time.Unix(1, 0)) })
	v := &View{conn: conn, r: bufio.NewReader(conn)}
	if err := v.open(terminal, o); err != nil {
		conn.Close()
		if !stop() {
			return nil, fmt.Errorf("terminal: attach: %w", context.Cause(ctx))
		}
		return nil, err
	}
	if !stop() {
		conn.Close()
		return nil, fmt.Errorf("terminal: attach: %w", context.Cause(ctx))
	}
	return v, nil
}

func (v *View) open(terminal string, o ViewOptions) error {
	// The handshake is the last plain line. Everything after its reply is framed.
	hello, err := json.Marshal(request{Version: "2.0", ID: 1, Method: "hello", Params: map[string]any{"generation": Generation, "framed": true}})
	if err != nil {
		return err
	}
	if _, err := v.conn.Write(append(hello, '\n')); err != nil {
		return fmt.Errorf("terminal: attach: %w", err)
	}
	line, err := v.r.ReadBytes('\n')
	if err != nil {
		return fmt.Errorf("terminal: attach: %w", err)
	}
	var greeted response
	if err := json.Unmarshal(line, &greeted); err != nil {
		return fmt.Errorf("terminal: attach: malformed reply: %w", err)
	}
	if e := greeted.Error; e != nil {
		return &Error{Method: "hello", Code: e.Code, Kind: e.Data.Kind, Message: e.Message, Hint: e.Data.Hint}
	}

	attach, err := json.Marshal(request{Version: "2.0", ID: 2, Method: "terminal.attach", Params: map[string]any{
		"terminal": terminal, "cols": o.Cols, "rows": o.Rows, "history": o.History, "observe": o.Observe,
	}})
	if err != nil {
		return err
	}
	if err := v.send(0, frameData, attach); err != nil {
		return err
	}
	for {
		channel, kind, payload, err := v.frame()
		if err != nil {
			return fmt.Errorf("terminal: attach: %w", err)
		}
		if channel != 0 || kind != frameData {
			continue
		}
		var resp response
		if err := json.Unmarshal(payload, &resp); err != nil {
			return fmt.Errorf("terminal: attach: malformed reply: %w", err)
		}
		if e := resp.Error; e != nil {
			return &Error{Method: "terminal.attach", Code: e.Code, Kind: e.Data.Kind, Message: e.Message, Hint: e.Data.Hint}
		}
		var result struct {
			Channel  uint32   `json:"channel"`
			Terminal Terminal `json:"terminal"`
		}
		if err := json.Unmarshal(resp.Result, &result); err != nil {
			return fmt.Errorf("terminal: decode terminal.attach result: %w", err)
		}
		v.channel, v.Terminal = result.Channel, result.Terminal
		return nil
	}
}

// Next returns the next bytes for the screen. Calling it again says the
// previous bytes were shown, which is what lets the core send more: a screen
// that falls behind slows only its own view, never the program.
func (v *View) Next() ([]byte, error) {
	if v.unread > 0 {
		var consumed [4]byte
		binary.LittleEndian.PutUint32(consumed[:], uint32(v.unread))
		v.unread = 0
		if err := v.send(v.channel, frameCredit, consumed[:]); err != nil {
			return nil, err
		}
	}
	for {
		channel, kind, payload, err := v.frame()
		if err != nil {
			return nil, fmt.Errorf("terminal: view: %w", err)
		}
		if channel != v.channel {
			continue
		}
		switch kind {
		case frameData:
			if len(payload) == 0 {
				continue
			}
			v.unread = len(payload)
			return payload, nil
		case frameClose:
			return nil, ErrViewEnded
		}
	}
}

// Type sends keys to the program, exactly as a keyboard would.
func (v *View) Type(keys []byte) error {
	return v.send(v.channel, frameData, keys)
}

// Resize tells the program its screen changed size.
func (v *View) Resize(cols, rows int) error {
	if cols <= 0 || rows <= 0 || cols > 0xffff || rows > 0xffff {
		return errors.New("terminal: a view needs a size in cells")
	}
	var size [4]byte
	binary.LittleEndian.PutUint16(size[0:], uint16(cols))
	binary.LittleEndian.PutUint16(size[2:], uint16(rows))
	return v.send(v.channel, frameResize, size[:])
}

// Focus tells the core whether this view has the person's attention. With
// several views open, the focused one decides the terminal's size.
func (v *View) Focus(focused bool) error {
	state := []byte{0}
	if focused {
		state[0] = 1
	}
	return v.send(v.channel, frameFocus, state)
}

// Close detaches the view. The program keeps running.
func (v *View) Close() error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.closed {
		return nil
	}
	v.closed = true
	// A goodbye the core does not get costs nothing: closing the connection ends the view too.
	_ = v.conn.SetWriteDeadline(time.Now().Add(time.Second))
	_, _ = v.conn.Write(encodeFrame(v.channel, frameClose, nil))
	return v.conn.Close()
}

func (v *View) send(channel uint32, kind byte, payload []byte) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.closed {
		return net.ErrClosed
	}
	if _, err := v.conn.Write(encodeFrame(channel, kind, payload)); err != nil {
		return fmt.Errorf("terminal: view: %w", err)
	}
	return nil
}

func (v *View) frame() (channel uint32, kind byte, payload []byte, err error) {
	var header [frameHeader]byte
	if _, err := io.ReadFull(v.r, header[:]); err != nil {
		return 0, 0, nil, err
	}
	size := binary.LittleEndian.Uint32(header[5:])
	if size > frameLimit {
		return 0, 0, nil, fmt.Errorf("frame of %d bytes is over the limit", size)
	}
	payload = make([]byte, size)
	if _, err := io.ReadFull(v.r, payload); err != nil {
		return 0, 0, nil, err
	}
	return binary.LittleEndian.Uint32(header[0:]), header[4], payload, nil
}

func encodeFrame(channel uint32, kind byte, payload []byte) []byte {
	out := make([]byte, frameHeader, frameHeader+len(payload))
	binary.LittleEndian.PutUint32(out[0:], channel)
	out[4] = kind
	binary.LittleEndian.PutUint32(out[5:], uint32(len(payload)))
	return append(out, payload...)
}
