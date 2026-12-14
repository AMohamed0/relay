package terminal

// LabelSession is the terminal label holding the Relay session ID. Relay finds
// a session's terminal again by this label after the app is reopened.
const LabelSession = "relay.session"

// Terminal states.
const (
	StateLive     = "live"
	StateFinished = "finished"
)

// Hello is the core's answer to the opening handshake.
type Hello struct {
	Version    string   `json:"version"`
	Generation int      `json:"generation"`
	Core       CoreInfo `json:"core"`
	Features   []string `json:"features"`
}

// CoreInfo identifies a core. ID is permanent until its state is wiped.
type CoreInfo struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Terminal is the core's record of one terminal. Fields the core reports as
// null are left at their zero value.
type Terminal struct {
	// Address names this terminal forever on its core, such as "t7".
	Address   string            `json:"address"`
	Name      string            `json:"name"`
	Argv      []string          `json:"argv"`
	Cwd       string            `json:"cwd"`
	Labels    map[string]string `json:"labels"`
	State     string            `json:"state"`
	PID       int               `json:"pid"`
	CreatedMS int64             `json:"created_ms"`

	// Reason, ExitCode and Signal say why the program ended.
	Reason   string `json:"reason"`
	ExitCode *int   `json:"exit_code"`
	Signal   *int   `json:"signal"`

	// Status is the program's own OSC 7501 report. The core never infers it
	// from the screen, so nil means unknown, not idle.
	Status   *Status `json:"status"`
	Reported bool    `json:"reported"`
	// StatusMS is when the status word last changed, and FinishedMS when the
	// program ended. Both are zero until that has happened.
	StatusMS   int64 `json:"status_ms"`
	FinishedMS int64 `json:"finished_ms"`
}

// Live reports whether the terminal's program is still running.
func (t Terminal) Live() bool { return t.State == StateLive }

// Status is one OSC 7501 record, in the program's own words.
type Status struct {
	// State is idle, working, done, blocked or error.
	State string `json:"state"`
	// Kind is permission, question or auth, when blocked and the program said.
	Kind string `json:"kind"`
	Msg  string `json:"msg"`
}

// ReadResult is a terminal's text, read without attaching.
type ReadResult struct {
	Text string `json:"text"`
	// Complete is false when part of what was asked for may be missing.
	Complete bool `json:"complete"`
}
