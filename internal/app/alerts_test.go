package app

import (
	"testing"

	"github.com/AMohamed0/relay/internal/desktop"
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
	a.focused.Store(true)
	a.news(working)
	if _, tell := a.news(desktop.Session{ID: "s", Status: "done"}); tell {
		t.Error("told of a session while the window had the focus")
	}
}
