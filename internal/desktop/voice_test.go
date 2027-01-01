package desktop

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/AMohamed0/relay/internal/providers/claude"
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

func (f *fakeVoiceBackend) start(ask voiceAsk, emit func(voiceUpdate)) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return f.err
	}
	f.started = append(f.started, ask.token)
	f.locales = append(f.locales, ask.locale)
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

	token, err := voice.Start(t.Context(), " en-US ", "", "")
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

	token, err := voice.Start(t.Context(), "", "", "")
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

	first, err := voice.Start(t.Context(), "en-US", "", "")
	if err != nil {
		t.Fatalf("first Start: %v", err)
	}
	fake.emit(voiceUpdate{token: first, kind: voiceInterim, text: "pane one"})

	second, err := voice.Start(t.Context(), "en-US", "", "")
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
	if _, err := voice.Start(t.Context(), "", "", ""); err == nil {
		t.Fatal("expected error when unavailable")
	}

	fake := &fakeVoiceBackend{avail: true, err: errors.New("boom")}
	voice = &Voice{Backend: backend, driver: fake}
	if _, err := voice.Start(t.Context(), "", "", ""); err == nil {
		t.Fatal("expected driver start error")
	}

	fake = &fakeVoiceBackend{avail: true}
	voice = &Voice{Backend: backend, driver: fake}
	token, err := voice.Start(t.Context(), "", "", "")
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

// claudeVoice is claudeFirst with a Claude Code that does what a test says.
func claudeVoice(listen func(dir string, stop <-chan struct{}, hear func(claude.Heard)) (string, error)) (*claudeFirst, *fakeVoiceBackend, chan voiceUpdate) {
	apple := &fakeVoiceBackend{avail: true}
	return &claudeFirst{apple: apple, wanted: func() bool { return true }, permit: func() string { return "" },
		listen: func(_ context.Context, dir, _ string, stop <-chan struct{}, hear func(claude.Heard)) (string, error) {
			return listen(dir, stop, hear)
		}}, apple, make(chan voiceUpdate, 16)
}

func (f *fakeVoiceBackend) starts() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.started)
}

func next(t *testing.T, updates chan voiceUpdate) voiceUpdate {
	t.Helper()
	select {
	case u := <-updates:
		return u
	case <-time.After(5 * time.Second):
		t.Fatal("nothing more was heard")
		return voiceUpdate{}
	}
}

func TestClaudeCodeListensInAFolderItTrusts(t *testing.T) {
	var tried []string
	c, apple, updates := claudeVoice(func(dir string, stop <-chan struct{}, hear func(claude.Heard)) (string, error) {
		if tried = append(tried, dir); dir != "/trusted" {
			return "", claude.ErrUntrusted
		}
		hear(claude.Heard{})
		hear(claude.Heard{Words: "fix the", Level: 4})
		<-stop
		return "Fix the test.", nil
	})
	emit := func(u voiceUpdate) { updates <- u }
	for token := 1; token <= 2; token++ {
		tried = nil
		if err := c.start(voiceAsk{token: token, folders: []string{"/new", "/other", "/trusted"}}, emit); err != nil {
			t.Fatal(err)
		}
		for _, want := range []voiceUpdate{{kind: voiceReady}, {kind: voiceInterim}, {kind: voiceInterim, text: "fix the", level: 4}} {
			if want.token, want.by = token, voiceClaude; next(t, updates) != want {
				t.Fatalf("dictation %d did not go on with %+v", token, want)
			}
		}
		c.stop(token)
		c.stop(token)
		if u := next(t, updates); u.kind != voiceFinal || u.text != "Fix the test." {
			t.Errorf("the last words were %+v", u)
		}
		if u := next(t, updates); u.kind != voiceDone {
			t.Errorf("it ended with %+v", u)
		}
		// The second time it goes straight on to the folder that worked.
		if want := map[int]string{1: "/new,/other,/trusted", 2: "/new,/trusted"}[token]; strings.Join(tried, ",") != want {
			t.Errorf("dictation %d tried %v, want %s", token, tried, want)
		}
	}
	if apple.starts() != 0 {
		t.Error("Apple listened as well")
	}
}

func TestAppleListensWhenClaudeCodeCannotAndSaysWhy(t *testing.T) {
	asked := 0
	c, apple, updates := claudeVoice(func(string, <-chan struct{}, func(claude.Heard)) (string, error) {
		asked++
		return "", claude.Deaf{Why: "Run /login to sign in."}
	})
	emit := func(u voiceUpdate) { updates <- u }
	for token := 1; token <= 2; token++ {
		if err := c.start(voiceAsk{token: token, folders: []string{"/work"}}, emit); err != nil {
			t.Fatal(err)
		}
		for end := time.Now().Add(5 * time.Second); apple.starts() < token; time.Sleep(time.Millisecond) {
			if time.Now().After(end) {
				t.Fatal("Apple did not take over")
			}
		}
		apple.mu.Lock()
		heard := apple.emit
		apple.mu.Unlock()
		heard(voiceUpdate{token: token, kind: voiceReady})
		if u := next(t, updates); u.by != voiceApple || u.note != "Run /login to sign in." {
			t.Errorf("the window was told %+v", u)
		}
		c.stop(token)
		if len(apple.stopped) != token {
			t.Error("Apple was not told to stop")
		}
	}
	if asked != 1 {
		t.Errorf("Claude Code was tried %d times in a row", asked)
	}
}

func TestStoppingBeforeAnyoneListensStartsNobody(t *testing.T) {
	c, apple, updates := claudeVoice(func(_ string, stop <-chan struct{}, _ func(claude.Heard)) (string, error) {
		<-stop
		return "", claude.Deaf{Why: "too late"}
	})
	if err := c.start(voiceAsk{token: 1, folders: []string{"/work"}}, func(u voiceUpdate) { updates <- u }); err != nil {
		t.Fatal(err)
	}
	c.stop(1)
	if u := next(t, updates); u.kind != voiceDone || apple.starts() != 0 {
		t.Errorf("it ended with %+v, and Apple was started %d times", u, apple.starts())
	}
}

func TestAnErrorKeepsWhatClaudeCodeHeard(t *testing.T) {
	c, apple, _ := claudeVoice(func(_ string, _ <-chan struct{}, hear func(claude.Heard)) (string, error) {
		hear(claude.Heard{Words: "first"})
		return "First and second.", claude.ErrSilence
	})
	events := make(chan VoiceEvent, 16)
	voice := &Voice{Backend: &Backend{Emit: func(_ string, data any) { events <- data.(VoiceEvent) }}, driver: c}
	c.wanted = func() bool { return true }
	start := func() {
		if _, err := voice.Start(t.Context(), "en-US", "", ""); err != nil {
			t.Fatal(err)
		}
	}
	c.trusted = "/work"
	start()
	for {
		if e := <-events; !e.Listening {
			if e.Final != "First and second." || e.Error != claude.ErrSilence.Error() || e.By != voiceClaude {
				t.Errorf("the window was told %+v", e)
			}
			break
		}
	}
	// A refused microphone is the same for both, so Apple is not tried.
	c.permit = func() string { return "Microphone access was denied." }
	start()
	if e := <-events; e.Error != "Microphone access was denied." || apple.starts() != 0 {
		t.Errorf("the window was told %+v", e)
	}
	// The person's choice of Apple starts no Claude Code.
	c.wanted = func() bool { return false }
	start()
	if apple.starts() != 1 {
		t.Error("Apple did not listen although it was chosen")
	}
}
