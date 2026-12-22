package app

import (
	"context"
	"log"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/services/notifications"

	"github.com/AMohamed0/relay/internal/desktop"
	"github.com/AMohamed0/relay/internal/integration"
)

// alerts tells the person when a session needs them, or has finished, while
// the window is in the background, and plays their chosen sound alerts.
type alerts struct {
	service *notifications.NotificationService
	// ready is set once the notifications service has started. Until then,
	// and for good when it cannot start, nothing is asked of macOS: a copy of
	// Relay that is not in an app bundle would be stopped for asking.
	ready   atomic.Bool
	focused atomic.Bool
	// asked is set once permission has been requested in this run, so a
	// refusal is never met with a second prompt.
	asked atomic.Bool

	preferences   *integration.Preferences
	support       string
	activeSession func() string
	play          func(support, id string, volume int) error

	mu sync.Mutex
	// last is what each session last said about itself, by session ID.
	last map[string]string
}

// Hidden is used by the smoke harness only. Hiding a regular window at
// runtime must continue to deliver the person's chosen alerts.
func (o Options) sessionAlerts(prefs *integration.Preferences) *alerts {
	a := newAlerts()
	if !o.Hidden {
		a.preferences = prefs
	}
	return a
}

func newAlerts() *alerts {
	return &alerts{
		service: notifications.New(),
		last:    map[string]string{},
		play:    desktop.PlaySoundID,
	}
}

// observe is given every session picture the window is sent. A session's
// first picture is its starting point, not news, and so is a repeat of what
// it said before. Only a change into a state that needs the person is told.
func (a *alerts) observe(s desktop.Session) {
	state, changed := a.transition(s)
	if !changed || state == "" {
		return
	}
	soundID, vol, playSound := a.soundFor(s.ID, state)
	if playSound && a.play != nil {
		go func() {
			if err := a.play(a.support, soundID, vol); err != nil {
				log.Printf("playing notification sound: %v", err)
			}
		}()
	}
	if !a.focused.Load() && a.ready.Load() {
		go a.send(s, state)
	}
}

// transition records the session's current state and reports whether it moved
// into a new noteworthy state.
func (a *alerts) transition(s desktop.Session) (state string, changed bool) {
	state = sessionState(s)
	a.mu.Lock()
	prev, seen := a.last[s.ID]
	a.last[s.ID] = state
	a.mu.Unlock()
	return state, seen && state != "" && state != prev
}

// news records what the session says now and reports whether it is worth a
// system notification banner.
func (a *alerts) news(s desktop.Session) (state string, tell bool) {
	state, changed := a.transition(s)
	return state, changed && !a.focused.Load() && a.ready.Load()
}

// soundFor decides which sound (if any) to play for a state change.
func (a *alerts) soundFor(sessionID, state string) (id string, volume int, ok bool) {
	if a.preferences == nil {
		return "", 0, false
	}
	cfg := a.preferences.Current()
	focused := a.focused.Load()
	active := ""
	if a.activeSession != nil {
		active = a.activeSession()
	}
	switch cfg.SoundMode {
	case "off":
		return "", 0, false
	case "background":
		if focused {
			return "", 0, false
		}
	case "background-or-inactive":
		if focused && active == sessionID {
			return "", 0, false
		}
	case "always":
	default:
		return "", 0, false
	}
	if state == "done" {
		id = cfg.SoundDone
	} else {
		id = cfg.SoundInput
	}
	if id == "" || id == "none" {
		return "", 0, false
	}
	return id, cfg.SoundVol, true
}

// sessionState names what a session is waiting for, or is empty when nothing
// needs the person.
func sessionState(s desktop.Session) string {
	switch s.Status {
	case "blocked":
		return "blocked:" + s.Kind
	case "done":
		// A turn that left something running has not finished the work.
		if !s.Background {
			return "done"
		}
	}
	return ""
}

// describe says what the notification is about. The ID is per kind, so a
// newer notification of the same kind replaces the one still showing.
func describe(state string) (kind, body string) {
	switch state {
	case "done":
		return "done", "Finished its turn and is ready for you"
	case "blocked:permission":
		return "approval", "Needs your approval"
	case "blocked:question":
		return "question", "Has a question for you"
	case "blocked:auth":
		return "sign-in", "Needs you to sign in"
	}
	return "attention", "Needs your attention"
}

func banner(s desktop.Session, state string) notifications.NotificationOptions {
	kind, body := describe(state)
	title := strings.TrimSpace(s.Title)
	if title == "" {
		title = "Relay session"
	}
	return notifications.NotificationOptions{
		// Relay owns audio playback, including the decision to stay silent.
		Sound: &notifications.NotificationSound{Silent: true},
		ID:    "relay-" + kind + "-" + s.ID,
		Title: title,
		Body:  body,
		Data:  map[string]any{"session": s.ID},
	}
}
func (a *alerts) send(s desktop.Session, state string) {
	if !a.allowed() {
		return
	}
	err := a.service.SendNotification(banner(s, state))
	if err != nil {
		log.Printf("showing a notification: %v", err)
	}
}

// allowed asks macOS for permission the first time something is worth
// telling. A decision made in System Settings is respected, and a refusal is
// not asked for again during this run.
func (a *alerts) allowed() bool {
	ok, err := a.service.CheckNotificationAuthorization()
	if err != nil {
		return false
	}
	if ok {
		return true
	}
	if !a.asked.CompareAndSwap(false, true) {
		return false
	}
	ok, err = a.service.RequestNotificationAuthorization()
	return err == nil && ok
}

// respond brings the window forward and focuses the session when the person
// clicks a notification.
func respond(window *application.WebviewWindow, emit func(string, any)) func(notifications.NotificationResult) {
	return func(result notifications.NotificationResult) {
		if result.Error != nil || result.Response.ActionIdentifier != notifications.DefaultActionIdentifier {
			return
		}
		sessionID, _ := result.Response.UserInfo["session"].(string)
		application.InvokeAsync(func() {
			window.Show()
			window.Focus()
		})
		if sessionID != "" && emit != nil {
			emit(desktop.FocusSession, sessionID)
		}
	}
}

// notificationStarter starts the notifications service with Relay. A service
// that cannot start, such as in a development build outside an app bundle,
// must not stop Relay from opening: its alerts stay off instead.
type notificationStarter struct {
	alerts *alerts
}

func (s notificationStarter) ServiceStartup(ctx context.Context, options application.ServiceOptions) error {
	if err := s.alerts.service.ServiceStartup(ctx, options); err != nil {
		log.Printf("notifications are off: %v", err)
		return nil
	}
	s.alerts.ready.Store(true)
	return nil
}

func (s notificationStarter) ServiceShutdown() error {
	if !s.alerts.ready.Swap(false) {
		return nil
	}
	return s.alerts.service.ServiceShutdown()
}
