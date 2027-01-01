package desktop

import (
	"cmp"
	"context"
	"errors"
	"strings"
	"sync"
)

// VoiceEvent carries what is heard, and who listens, to the window.
type VoiceEvent struct {
	Session   int    `json:"session"`
	Listening bool   `json:"listening"`
	Interim   string `json:"interim,omitempty"`
	Final     string `json:"final,omitempty"`
	Error     string `json:"error,omitempty"`
	// By is who listens: "claude" or "apple". Note says why it is not the
	// one the person would expect.
	By   string `json:"by,omitempty"`
	Note string `json:"note,omitempty"`
	// Level is how loud the microphone is, from 0 to 8.
	Level int `json:"level,omitempty"`
}

type voiceUpdateKind int

const (
	voiceReady voiceUpdateKind = iota + 1
	voiceInterim
	voiceFinal
	voiceDone
	voiceError
	// voiceLevel says only how loud the microphone is. The words stay.
	voiceLevel
)

type voiceUpdate struct {
	token int
	kind  voiceUpdateKind
	text  string
	// words are what was heard before an error, when more than the last update.
	words    string
	by, note string
	level    int
}

// voiceAsk is what a dictation is started with.
type voiceAsk struct {
	token  int
	locale string
	// folders are where a provider's program may be started to listen.
	folders []string
}

type voiceBackend interface {
	available() bool
	start(ask voiceAsk, emit func(voiceUpdate)) error
	stop(token int)
}

// Voice turns speech into text for the message box. The person's own Claude
// Code listens, which sends the sound to Anthropic, or macOS does, which may
// send it to Apple. Relay itself neither keeps nor sends any sound.
type Voice struct {
	Backend *Backend
	driver  voiceBackend
	once    sync.Once

	callMu      sync.Mutex
	mu          sync.Mutex
	seq         int
	active      int
	lastInterim string
	finalized   bool
}

func (v *Voice) engine() voiceBackend {
	v.once.Do(func() {
		if v.driver == nil {
			v.driver = v.Backend.listenClaude(defaultVoiceBackend())
		}
	})
	return v.driver
}

// Available reports whether native voice dictation is supported on this host.
func (v *Voice) Available() bool {
	return v.engine().available()
}

// Start begins dictating speech in the requested locale (or the system locale
// when empty) for the message box of a session or workspace. It returns the
// token that matching VoiceUpdated events carry.
func (v *Voice) Start(ctx context.Context, locale, workspace, session string) (int, error) {
	eng := v.engine()
	if !eng.available() {
		return 0, errors.New("Native voice dictation is only available on macOS.")
	}

	folders := v.Backend.voiceFolders(ctx, workspace, session)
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

	if err := eng.start(voiceAsk{token: token, locale: strings.TrimSpace(locale), folders: folders}, v.handle); err != nil {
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
	case voiceLevel:
		if !v.finalized {
			ev = VoiceEvent{Session: update.token, Listening: true, Interim: strings.TrimSpace(v.lastInterim)}
			send = true
		}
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
			flushed = strings.TrimSpace(cmp.Or(update.words, v.lastInterim))
		}
		v.active = 0
		v.lastInterim = ""
		v.finalized = false
		ev = VoiceEvent{Session: update.token, Listening: false, Final: flushed, Error: strings.TrimSpace(update.text)}
		send = true
	}
	v.mu.Unlock()

	if send {
		ev.By, ev.Note, ev.Level = update.by, update.note, update.level
		v.emit(ev)
	}
}

func (v *Voice) emit(event VoiceEvent) {
	if v.Backend != nil && v.Backend.Emit != nil {
		v.Backend.Emit(VoiceUpdated, event)
	}
}
