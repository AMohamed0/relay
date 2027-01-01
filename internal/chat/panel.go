package chat

import (
	"errors"
	"time"

	"github.com/AMohamed0/relay/internal/screen"
)

// Panel is one of the provider's own command screens, open over the message
// box. An empty Command means none is open.
type Panel struct {
	// Command is what the person ran, with its slash.
	Command string `json:"command"`
	// Waiting means the provider's program has not shown anything yet.
	Waiting bool `json:"waiting,omitempty"`
	// Note says what is waited for, when it is not the program.
	Note string       `json:"note,omitempty"`
	Page *screen.Page `json:"page,omitempty"`
}

// Kinds of press.
const (
	PressPick  = "pick"
	PressTab   = "tab"
	PressKey   = "key"
	PressWrite = "write"
	PressClose = "close"
)

// Press is what the person clicked in a panel. It holds for the page they
// clicked on and no other.
type Press struct {
	Kind string `json:"kind"`
	Page string `json:"page"`
	// Name is the choice, the tab or the key.
	Name string `json:"name,omitempty"`
	// Place is where the choice stands in the list, counted from one. With a
	// key it is the line they had marked, if any, and Text what that says.
	Place int `json:"place,omitempty"`
	// Text is what they wrote, and Enter whether they are done writing.
	Text  string `json:"text,omitempty"`
	Enter bool   `json:"enter,omitempty"`
}

// Stage is where a driver runs the commands only its provider's own program has.
type Stage interface {
	// Warm gets the program ready, as the person has begun to type a command.
	Warm()
	// Press passes on what the person clicked in the open panel.
	Press(Press) error
}

// PublishPanel shows the command screen that is open, or that none is. A sink
// that only records the conversation has no need for it.
func PublishPanel(to Sink, panel Panel) {
	if listener, ok := to.(interface{ Panel(Panel) }); ok {
		listener.Panel(panel)
	}
}

// Menu is what a provider's own program lists when "/" is typed, read once
// for each version of it.
type Menu struct {
	Provider string         `json:"provider"`
	Version  string         `json:"version"`
	Commands []SlashCommand `json:"commands"`
	// Problem is why the program's commands cannot be run by Relay in this
	// version, when they cannot.
	Problem string    `json:"problem,omitempty"`
	Read    time.Time `json:"read"`
}

// PublishMenu passes a menu on to be stored.
func PublishMenu(to Sink, menu Menu) {
	if listener, ok := to.(interface{ Menu(Menu) }); ok {
		listener.Menu(menu)
	}
}

// Panel updates the open command screen for current listeners and anyone
// reconnecting.
func (h *Host) Panel(panel Panel) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.panel = nil
	if panel.Command != "" {
		h.panel = &panel
	}
	h.tell(Update{Panel: &panel})
}

// Menu passes the provider's menu on to be stored.
func (h *Host) Menu(menu Menu) {
	if h.Learnt != nil {
		h.Learnt(menu)
	}
}

// stage carries out what is about the provider's own command screens.
func (h *Host) stage(c Command) error {
	stage, ok := h.Driver.(Stage)
	switch {
	case !ok && c.Op == OpWarm:
		return nil
	case !ok:
		return errors.New("this session has no command screens")
	case c.Op == OpWarm:
		stage.Warm()
		return nil
	case c.Press == nil:
		return errors.New("missing press")
	}
	return stage.Press(*c.Press)
}
