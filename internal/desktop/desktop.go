// Package desktop is what Relay's window is told and what it may ask.
//
// The window never touches the core, the database or a provider itself.
// It calls the services here, and follows the events they emit.
package desktop

import (
	"sync"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/AMohamed0/relay/internal/integration"
	"github.com/AMohamed0/relay/internal/session"
	"github.com/AMohamed0/relay/internal/storage"
)

// Events the window follows. Each is registered with its data type, so the
// generated TypeScript knows what it carries.
const (
	// SessionChanged carries a session's whole current picture whenever
	// anything about it changes. A window that missed one change loses
	// nothing by taking the next.
	SessionChanged = "relay:session-changed"
	// ChatUpdated carries the next changes to a conversation a view follows.
	ChatUpdated = "relay:chat-updated"
	// ChatEnded says a view of a conversation is over: its provider has gone.
	ChatEnded = "relay:chat-ended"
	// InboxChanged says the inbox or a delegated task changed. It carries
	// nothing: the window reads both again, so a missed one loses nothing.
	InboxChanged = "relay:inbox-changed"
	// UsageChanged carries every provider's allowance whenever a limit is
	// read, and whenever time alone changes what a reading means.
	UsageChanged = "relay:usage-changed"
	// VoiceUpdated carries live speech-to-text transcripts and state from
	// macOS Speech Recognition.
	VoiceUpdated = "relay:voice-updated"
	// FocusSession asks the window to select the session a notification was for.
	FocusSession = "relay:focus-session"
)

func init() {
	application.RegisterEvent[Session](SessionChanged)
	application.RegisterEvent[ChatEvent](ChatUpdated)
	application.RegisterEvent[string](ChatEnded)
	application.RegisterEvent[application.Void](InboxChanged)
	application.RegisterEvent[[]Allowance](UsageChanged)
	application.RegisterEvent[VoiceEvent](VoiceUpdated)
	application.RegisterEvent[string](FocusSession)
}

// Backend is what the services share.
type Backend struct {
	Preferences *integration.Preferences
	Store       *storage.Store
	Launcher    *session.Launcher
	// Socket is the core's socket.
	Socket string
	// Home is the person's home folder, for paths typed with ~.
	Home string
	// Emit sends an event to the window.
	Emit func(event string, data any)
	// Read is called after the providers' limits were read afresh. The app
	// uses it to let Autopilot act on what was read. Nil means nothing to do.
	Read func()
	// ChooseAudio opens the native file picker for a custom notification sound.
	ChooseAudio func() (string, error)

	// unread marks the providers whose limits Relay last tried to read and
	// could not, by provider ID.
	unread sync.Map

	activeMu      sync.RWMutex
	activeSession string
}

// SetActiveSession records which session is currently shown in the window.
func (b *Backend) SetActiveSession(id string) {
	b.activeMu.Lock()
	b.activeSession = id
	b.activeMu.Unlock()
}

// ActiveSession returns the session ID currently shown in the window.
func (b *Backend) ActiveSession() string {
	b.activeMu.RLock()
	defer b.activeMu.RUnlock()
	return b.activeSession
}

// Services is everything the window may call. The Sessions and Workspaces
// services are returned as well, for the parts of them only Go uses.
func (b *Backend) Services() ([]application.Service, *Sessions, *Workspaces) {
	sessions, workspaces := &Sessions{Backend: b}, &Workspaces{Backend: b}
	return []application.Service{
		application.NewService(sessions),
		application.NewService(&Settings{Backend: b}),
		application.NewService(workspaces),
		application.NewService(&Chats{Backend: b}),
		application.NewService(&Providers{Backend: b}),
		application.NewService(&Repositories{Backend: b}),
		application.NewService(&Autopilot{Backend: b}),
		application.NewService(&Tasks{Backend: b}),
		application.NewService(&Handoffs{Backend: b}),
		application.NewService(&Usage{Backend: b}),
		application.NewService(&Crashes{Backend: b}),
		application.NewService(&Voice{Backend: b}),
	}, sessions, workspaces
}
