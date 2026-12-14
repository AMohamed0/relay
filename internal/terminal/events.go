package terminal

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"time"
)

// Event types Relay acts on. The core sends others (title, size, foreground,
// labels, keep, turn, restarted, lost, doc); the API only grows, so treat an
// unknown type as news to ignore.
const (
	EventCreated  = "created"
	EventFinished = "finished"
	EventRemoved  = "removed"
	EventStatus   = "status"
	EventTurn     = "turn"
	// EventMissed is not a change but a resync: this subscriber fell behind and
	// the core dropped its backlog. Replace local state with Event.Snapshot.
	EventMissed = "missed"
)

// ErrSilent means the core sent nothing, not even a heartbeat, for longer than
// the subscription tolerates. Terminal state is unknown until a fresh
// subscription succeeds.
var ErrSilent = errors.New("terminal: core went silent")

// defaultSilence is three of the core's 15-second heartbeats.
const defaultSilence = 45 * time.Second

// Filter narrows a subscription.
type Filter struct {
	Terminal string            `json:"terminal,omitempty"`
	Labels   map[string]string `json:"labels,omitempty"`
}

// Event is one change to a terminal, in core order.
type Event struct {
	Seq      uint64
	Type     string
	Terminal string
	Data     json.RawMessage
	// Snapshot is set only for EventMissed.
	Snapshot []Terminal
}

// End is why a terminal's program stopped, from a finished event.
type End struct {
	Reason   string `json:"reason"`
	ExitCode *int   `json:"exit_code"`
	Signal   *int   `json:"signal"`
}

// End decodes a finished event.
func (e Event) End() (End, error) {
	if e.Type != EventFinished {
		return End{}, fmt.Errorf("terminal: %s event has no end", e.Type)
	}
	var end End
	if err := json.Unmarshal(e.Data, &end); err != nil {
		return End{}, fmt.Errorf("terminal: decode finished event: %w", err)
	}
	return end, nil
}

// Status decodes a status event: the program's own report, or nil when it
// cleared its status.
func (e Event) Status() (*Status, error) {
	if e.Type != EventStatus {
		return nil, fmt.Errorf("terminal: %s event has no status", e.Type)
	}
	var data struct {
		Status *Status `json:"status"`
	}
	if err := json.Unmarshal(e.Data, &data); err != nil {
		return nil, fmt.Errorf("terminal: decode status event: %w", err)
	}
	return data.Status, nil
}

// TurnEnd decodes a turn event: the word the program's turn ended on, such as
// done or blocked.
func (e Event) TurnEnd() (string, error) {
	if e.Type != EventTurn {
		return "", fmt.Errorf("terminal: %s event has no turn", e.Type)
	}
	var data struct {
		State string `json:"state"`
	}
	if err := json.Unmarshal(e.Data, &data); err != nil {
		return "", fmt.Errorf("terminal: decode turn event: %w", err)
	}
	return data.State, nil
}

// Subscription is a connection that carries only events. Sequence numbers
// restart with each core process, so after any error other than a context
// cancellation, close it and subscribe again for a fresh snapshot.
type Subscription struct {
	conn     net.Conn
	lines    lineReader
	seq      uint64
	snapshot []Terminal
	silence  time.Duration
}

// Subscribe opens an event stream and returns it with the matching terminals
// as they are now.
func Subscribe(ctx context.Context, socket string, f Filter) (*Subscription, error) {
	c, err := Dial(ctx, socket)
	if err != nil {
		return nil, err
	}
	var result struct {
		Seq       uint64     `json:"seq"`
		Terminals []Terminal `json:"terminals"`
	}
	if err := c.call(ctx, "events.subscribe", f, &result); err != nil {
		c.Close()
		return nil, err
	}
	if err := c.conn.SetDeadline(time.Time{}); err != nil {
		c.Close()
		return nil, fmt.Errorf("terminal: events.subscribe: %w", err)
	}
	return &Subscription{conn: c.conn, lines: c.lines, seq: result.Seq, snapshot: result.Terminals, silence: defaultSilence}, nil
}

// Snapshot returns the matching terminals at the moment of subscribing.
func (s *Subscription) Snapshot() []Terminal { return s.snapshot }

// Close ends the stream. Terminals keep running.
func (s *Subscription) Close() error { return s.conn.Close() }

// Next returns the next event. Duplicates and events older than the last
// snapshot are dropped. It is safe to call again after ctx ends.
func (s *Subscription) Next(ctx context.Context) (Event, error) {
	stop := context.AfterFunc(ctx, func() { _ = s.conn.SetReadDeadline(time.Unix(1, 0)) })
	defer stop()
	for {
		if err := s.conn.SetReadDeadline(time.Now().Add(s.silence)); err != nil {
			return Event{}, fmt.Errorf("terminal: events: %w", err)
		}
		// Checked after arming the deadline: a cancellation that landed first
		// would otherwise have been overwritten.
		if err := ctx.Err(); err != nil {
			return Event{}, err
		}
		raw, err := s.lines.next()
		if err != nil {
			if ctx.Err() != nil {
				return Event{}, ctx.Err()
			}
			var timeout net.Error
			if errors.As(err, &timeout) && timeout.Timeout() {
				return Event{}, ErrSilent
			}
			return Event{}, fmt.Errorf("terminal: events: %w", err)
		}
		event, ok, err := s.decode(raw)
		if err != nil {
			return Event{}, err
		}
		if ok {
			return event, nil
		}
	}
}

// decode turns one notification into an event, or reports false for a
// heartbeat, a stale event or a notification this client does not know.
func (s *Subscription) decode(raw []byte) (Event, bool, error) {
	var note struct {
		Method string `json:"method"`
		Params struct {
			Seq       uint64          `json:"seq"`
			Type      string          `json:"type"`
			Terminal  string          `json:"terminal"`
			Data      json.RawMessage `json:"data"`
			Terminals []Terminal      `json:"terminals"`
		} `json:"params"`
	}
	if err := json.Unmarshal(raw, &note); err != nil {
		return Event{}, false, fmt.Errorf("terminal: events: malformed notification: %w", err)
	}
	p := note.Params
	switch note.Method {
	case "event":
		if p.Seq <= s.seq {
			return Event{}, false, nil
		}
		s.seq = p.Seq
		return Event{Seq: p.Seq, Type: p.Type, Terminal: p.Terminal, Data: p.Data}, true, nil
	case "missed":
		s.seq = p.Seq
		snapshot := p.Terminals
		if snapshot == nil {
			snapshot = []Terminal{}
		}
		return Event{Seq: p.Seq, Type: EventMissed, Snapshot: snapshot}, true, nil
	default:
		return Event{}, false, nil
	}
}
