package app

import (
	"testing"

	"github.com/AMohamed0/relay/internal/desktop"
	"github.com/AMohamed0/relay/internal/integration"
)

func TestAlertsTellOnlyNewsAndOnlyOnceNotificationsStarted(t *testing.T) {
	working := desktop.Session{ID: "s", Status: "working"}
	asking := desktop.Session{ID: "s", Status: "blocked", Kind: "permission"}

	// Outside an app bundle the service never starts, and macOS must not be asked.
	off := newAlerts()
	off.news(working)
	if _, tell := off.news(asking); tell {
		t.Error("told of a session before the notifications service had started")
	}

	a := newAlerts()
	a.ready.Store(true)
	if _, tell := a.news(asking); tell {
		t.Error("a session's first picture counted as news")
	}
	if _, tell := a.news(asking); tell {
		t.Error("a repeat of the same state counted as news")
	}
	if _, tell := a.news(working); tell {
		t.Error("a session at work counted as needing the person")
	}
	if state, tell := a.news(asking); !tell || state != "blocked:permission" {
		t.Errorf("a session that came to need approval: %q, %v", state, tell)
	}
	if _, tell := a.news(desktop.Session{ID: "s", Status: "done", Background: true}); tell {
		t.Error("told that a session finished while something it started still ran")
	}
	if state, tell := a.news(desktop.Session{ID: "s", Status: "done"}); !tell || state != "done" {
		t.Errorf("a session that finished once nothing ran: %q, %v", state, tell)
	}
	a.focused.Store(true)
	a.news(working)
	if _, tell := a.news(desktop.Session{ID: "s", Status: "done"}); tell {
		t.Error("told of a session while the window had the focus")
	}
}

func TestAlertsSoundModes(t *testing.T) {
	prefs := integration.Load(t.TempDir(), nil)
	a := newAlerts()
	a.preferences = prefs
	active := "s1"
	a.activeSession = func() string { return active }

	// Default mode: background-or-inactive. Focused on s1 stays quiet for s1,
	// but plays for background session s2.
	a.focused.Store(true)
	if _, _, ok := a.soundFor("s1", "blocked:permission"); ok {
		t.Error("played sound for the currently focused active session")
	}
	if id, vol, ok := a.soundFor("s2", "blocked:permission"); !ok || id != integration.DefaultSoundInput || vol != integration.DefaultSoundVol {
		t.Errorf("inactive session input sound = %q %d %v", id, vol, ok)
	}
	if id, _, ok := a.soundFor("s2", "done"); !ok || id != integration.DefaultSoundDone {
		t.Errorf("inactive session done sound = %q %v", id, ok)
	}

	// Unfocused window plays for active session s1 too.
	a.focused.Store(false)
	if id, _, ok := a.soundFor("s1", "done"); !ok || id != integration.DefaultSoundDone {
		t.Errorf("unfocused window done sound = %q %v", id, ok)
	}

	// Off mode stays silent.
	cfg := prefs.Current()
	cfg.SoundMode = "off"
	if err := prefs.Save(cfg); err != nil {
		t.Fatal(err)
	}
	if _, _, ok := a.soundFor("s2", "blocked:question"); ok {
		t.Error("played sound when SoundMode is off")
	}
}

func TestSmokeAppNeverPlaysDefaultSounds(t *testing.T) {
	prefs := integration.Load(t.TempDir(), nil)
	hidden := Options{Hidden: true}.sessionAlerts(prefs)
	normal := Options{}.sessionAlerts(prefs)
	for _, state := range []string{"blocked:permission", "done"} {
		if id, _, ok := hidden.soundFor("worker", state); ok {
			t.Errorf("hidden worker played %s", id)
		}
		if _, _, ok := normal.soundFor("worker", state); !ok {
			t.Error("background app lost alert")
		}
		if sound := banner(desktop.Session{ID: "worker"}, state).Sound; sound == nil || !sound.Silent {
			t.Error("macOS would add a default sound")
		}
	}
}
