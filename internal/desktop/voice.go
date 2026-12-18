package desktop

import (
	"errors"
	"strings"
	"sync"
)

// VoiceEvent carries native speech-to-text state and transcripts to the window.
type VoiceEvent struct {
	Session   int    `json:"session"`
	Listening bool   `json:"listening"`
	Interim   string `json:"interim,omitempty"`
	Final     string `json:"final,omitempty"`
	Error     string `json:"error,omitempty"`
}

type voiceUpdateKind int

const (
	voiceReady voiceUpdateKind = iota + 1
	voiceInterim
	voiceFinal
	voiceDone
	voiceError
)

type voiceUpdate struct {
	token int
	kind  voiceUpdateKind
	text  string
}

type voiceBackend interface {
	available() bool
	start(token int, locale string, emit func(voiceUpdate)) error
	stop(token int)
}

// Voice turns microphone speech into text for the active message box using
// macOS Speech Recognition. Audio stays local to macOS's own speech engine.
type Voice struct {
	Backend *Backend
	driver  voiceBackend

	callMu      sync.Mutex
	mu          sync.Mutex
	seq         int
	active      int
	lastInterim string
	finalized   bool
}

func (v *Voice) engine() voiceBackend {
	if v.driver != nil {
		return v.driver
	}
	return defaultVoiceBackend()
}

// Available reports whether native voice dictation is supported on this host.
func (v *Voice) Available() bool {
	return v.engine().available()
}

// Start begins dictating speech in the requested locale (or the system locale
// when empty) and returns the session token that matching VoiceUpdated events carry.
func (v *Voice) Start(locale string) (int, error) {
	eng := v.engine()
	if !eng.available() {
		return 0, errors.New("Native voice dictation is only available on macOS.")
	}

	v.callMu.Lock()
	defer v.callMu.Unlock()

	var prev int
	var flushed string
	var token int

	v.mu.Lock()
	if v.active != 0 {
		prev = v.active
		if !v.finalized {
			flushed = strings.TrimSpace(v.lastInterim)
		}
		v.active = 0
		v.lastInterim = ""
		v.finalized = false
	}
	v.seq++
	token = v.seq
	v.active = token
	v.lastInterim = ""
	v.finalized = false
	v.mu.Unlock()

	if prev != 0 {
		eng.stop(prev)
		v.emit(VoiceEvent{Session: prev, Listening: false, Final: flushed})
	}

	if err := eng.start(token, strings.TrimSpace(locale), v.handle); err != nil {
		v.mu.Lock()
		if v.active == token {
			v.active = 0
			v.lastInterim = ""
			v.finalized = false
		}
		v.mu.Unlock()
		return 0, err
	}
	return token, nil
}

// Stop ends the active dictation session, flushing any pending speech.
func (v *Voice) Stop() {
	v.callMu.Lock()
	defer v.callMu.Unlock()
	v.mu.Lock()
	token := v.active
	v.mu.Unlock()
	if token == 0 {
		return
	}
	v.engine().stop(token)
}

// ServiceShutdown releases the microphone if the app quits while dictating.
func (v *Voice) ServiceShutdown() error {
	v.Stop()
	return nil
}

func (v *Voice) handle(update voiceUpdate) {
	v.mu.Lock()
	if update.token == 0 || update.token != v.active {
		v.mu.Unlock()
		return
	}
	var ev VoiceEvent
	var send bool
	switch update.kind {
	case voiceReady:
		ev = VoiceEvent{Session: update.token, Listening: true}
		send = true
	case voiceInterim:
		v.lastInterim = update.text
		ev = VoiceEvent{Session: update.token, Listening: true, Interim: strings.TrimSpace(update.text)}
		send = true
	case voiceFinal:
		v.finalized = true
		v.lastInterim = ""
		ev = VoiceEvent{Session: update.token, Listening: false, Final: strings.TrimSpace(update.text)}
		send = true
	case voiceDone:
		var flushed string
		if !v.finalized {
			flushed = strings.TrimSpace(v.lastInterim)
			ev = VoiceEvent{Session: update.token, Listening: false, Final: flushed}
			send = true
		}
		v.active = 0
		v.lastInterim = ""
		v.finalized = false
	case voiceError:
		var flushed string
		if !v.finalized {
			flushed = strings.TrimSpace(v.lastInterim)
		}
		v.active = 0
		v.lastInterim = ""
		v.finalized = false
		ev = VoiceEvent{Session: update.token, Listening: false, Final: flushed, Error: strings.TrimSpace(update.text)}
		send = true
	}
	v.mu.Unlock()

	if send {
		v.emit(ev)
	}
}

func (v *Voice) emit(event VoiceEvent) {
	if v.Backend != nil && v.Backend.Emit != nil {
		v.Backend.Emit(VoiceUpdated, event)
	}
}
