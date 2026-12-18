package desktop

import (
	"errors"
	"sync"
	"testing"
)

type fakeVoiceBackend struct {
	mu      sync.Mutex
	avail   bool
	err     error
	started []int
	stopped []int
	locales []string
	emit    func(voiceUpdate)
}

func (f *fakeVoiceBackend) available() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.avail
}

func (f *fakeVoiceBackend) start(token int, locale string, emit func(voiceUpdate)) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return f.err
	}
	f.started = append(f.started, token)
	f.locales = append(f.locales, locale)
	f.emit = emit
	return nil
}

func (f *fakeVoiceBackend) stop(token int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stopped = append(f.stopped, token)
}

func TestVoiceStartStreamsAndFinalizes(t *testing.T) {
	var events []VoiceEvent
	var mu sync.Mutex
	backend := &Backend{
		Emit: func(name string, data any) {
			if name != VoiceUpdated {
				t.Errorf("unexpected event %q", name)
			}
			mu.Lock()
			events = append(events, data.(VoiceEvent))
			mu.Unlock()
		},
	}
	fake := &fakeVoiceBackend{avail: true}
	voice := &Voice{Backend: backend, driver: fake}

	if !voice.Available() {
		t.Fatal("expected voice to report available")
	}

	token, err := voice.Start(" en-US ")
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if token != 1 || len(fake.locales) != 1 || fake.locales[0] != "en-US" {
		t.Fatalf("unexpected start state: token=%d locales=%v", token, fake.locales)
	}

	fake.emit(voiceUpdate{token: token, kind: voiceReady})
	fake.emit(voiceUpdate{token: token, kind: voiceInterim, text: "fix the flaky"})
	fake.emit(voiceUpdate{token: token, kind: voiceFinal, text: "fix the flaky test."})
	// Done after final should not emit a duplicate stop event.
	fake.emit(voiceUpdate{token: token, kind: voiceDone})

	mu.Lock()
	defer mu.Unlock()
	if len(events) != 3 {
		t.Fatalf("got %d events, want 3: %+v", len(events), events)
	}
	if !events[0].Listening || events[0].Session != 1 {
		t.Fatalf("event[0] = %+v", events[0])
	}
	if !events[1].Listening || events[1].Interim != "fix the flaky" {
		t.Fatalf("event[1] = %+v", events[1])
	}
	if events[2].Listening || events[2].Final != "fix the flaky test." {
		t.Fatalf("event[2] = %+v", events[2])
	}
}

func TestVoiceFlushesInterimWhenDoneWithoutFinal(t *testing.T) {
	var events []VoiceEvent
	backend := &Backend{
		Emit: func(_ string, data any) { events = append(events, data.(VoiceEvent)) },
	}
	fake := &fakeVoiceBackend{avail: true}
	voice := &Voice{Backend: backend, driver: fake}

	token, err := voice.Start("")
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	fake.emit(voiceUpdate{token: token, kind: voiceInterim, text: "ship the fix"})
	voice.Stop()
	if len(fake.stopped) != 1 || fake.stopped[0] != token {
		t.Fatalf("stopped = %v, want [%d]", fake.stopped, token)
	}
	fake.emit(voiceUpdate{token: token, kind: voiceDone})

	if len(events) != 2 {
		t.Fatalf("got %d events, want 2: %+v", len(events), events)
	}
	if events[1].Listening || events[1].Final != "ship the fix" {
		t.Fatalf("expected flushed interim on done, got %+v", events[1])
	}
}

func TestVoiceStartSwitchesSessionAndIgnoresStaleCallbacks(t *testing.T) {
	var events []VoiceEvent
	backend := &Backend{
		Emit: func(_ string, data any) { events = append(events, data.(VoiceEvent)) },
	}
	fake := &fakeVoiceBackend{avail: true}
	voice := &Voice{Backend: backend, driver: fake}

	first, err := voice.Start("en-US")
	if err != nil {
		t.Fatalf("first Start: %v", err)
	}
	fake.emit(voiceUpdate{token: first, kind: voiceInterim, text: "pane one"})

	second, err := voice.Start("en-US")
	if err != nil {
		t.Fatalf("second Start: %v", err)
	}
	if second != first+1 {
		t.Fatalf("second token = %d, want %d", second, first+1)
	}
	if len(fake.stopped) != 1 || fake.stopped[0] != first {
		t.Fatalf("expected first session to be stopped, got %v", fake.stopped)
	}

	// Late events from the old session must be ignored.
	fake.emit(voiceUpdate{token: first, kind: voiceInterim, text: "stale"})
	fake.emit(voiceUpdate{token: first, kind: voiceError, text: "stale error"})
	fake.emit(voiceUpdate{token: second, kind: voiceReady})

	if len(events) != 3 {
		t.Fatalf("got %d events, want 3: %+v", len(events), events)
	}
	if events[1].Session != first || events[1].Listening || events[1].Final != "pane one" {
		t.Fatalf("expected first session flushed, got %+v", events[1])
	}
	if events[2].Session != second || !events[2].Listening {
		t.Fatalf("expected second session ready, got %+v", events[2])
	}
}

func TestVoiceUnavailableAndErrors(t *testing.T) {
	var events []VoiceEvent
	backend := &Backend{
		Emit: func(_ string, data any) { events = append(events, data.(VoiceEvent)) },
	}
	voice := &Voice{Backend: backend, driver: &fakeVoiceBackend{avail: false}}
	if _, err := voice.Start(""); err == nil {
		t.Fatal("expected error when unavailable")
	}

	fake := &fakeVoiceBackend{avail: true, err: errors.New("boom")}
	voice = &Voice{Backend: backend, driver: fake}
	if _, err := voice.Start(""); err == nil {
		t.Fatal("expected driver start error")
	}

	fake = &fakeVoiceBackend{avail: true}
	voice = &Voice{Backend: backend, driver: fake}
	token, err := voice.Start("")
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	fake.emit(voiceUpdate{token: token, kind: voiceInterim, text: "before error"})
	fake.emit(voiceUpdate{token: token, kind: voiceError, text: "Microphone access was denied."})
	if err := voice.ServiceShutdown(); err != nil {
		t.Fatalf("ServiceShutdown: %v", err)
	}

	if len(events) != 2 {
		t.Fatalf("got %d events, want 2: %+v", len(events), events)
	}
	if events[1].Listening || events[1].Final != "before error" || events[1].Error != "Microphone access was denied." {
		t.Fatalf("unexpected error event: %+v", events[1])
	}
}
