// Package desktop is what Relay's window is told and what it may ask.
//
// The window never touches the core, the database or a provider itself.
// It calls the services here, and follows the events they emit.
package desktop

import (
	"context"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/AMohamed0/relay/internal/chat"
	"github.com/AMohamed0/relay/internal/integration"
	"github.com/AMohamed0/relay/internal/session"
	"github.com/AMohamed0/relay/internal/storage"
	"github.com/AMohamed0/relay/internal/wallpaper"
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
	// FilesDragged says where files are held over the window, and
	// FilesDropped where they were let go, the floating thumbnail of a
	// screenshot among them.
	FilesDragged = "relay:files-dragged"
	FilesDropped = "relay:files-dropped"
	// ProvidersChanged carries every provider whenever a tool said anew
	// which models it offers.
	ProvidersChanged = "relay:providers-changed"
	// PullChanged carries updated PR state from Go's background PR monitor to
	// the inspector card so the window never duplicates polling.
	PullChanged = "relay:pull-changed"
	// ComparisonsChanged carries every comparison the person has not
	// settled, whenever one starts, is reviewed or is settled.
	ComparisonsChanged = "relay:comparisons-changed"
	// CompareProgress says in words what a comparison that is being started
	// waits for, since copying a large project takes a while.
	CompareProgress = "relay:compare-progress"
)

func init() {
	application.RegisterEvent[Session](SessionChanged)
	application.RegisterEvent[ChatEvent](ChatUpdated)
	application.RegisterEvent[string](ChatEnded)
	application.RegisterEvent[application.Void](InboxChanged)
	application.RegisterEvent[[]Allowance](UsageChanged)
	application.RegisterEvent[VoiceEvent](VoiceUpdated)
	application.RegisterEvent[string](FocusSession)
	application.RegisterEvent[DraggedFiles](FilesDragged)
	application.RegisterEvent[DroppedFiles](FilesDropped)
	application.RegisterEvent[PullUpdate](PullChanged)
	application.RegisterEvent[[]Provider](ProvidersChanged)
	application.RegisterEvent[[]Comparison](ComparisonsChanged)
	application.RegisterEvent[string](CompareProgress)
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
	// ChooseWallpaper and ChooseTheme open the native file picker for a
	// wallpaper or a theme, and PlaceTheme asks where to save a theme under a
	// suggested name. Each answers nothing when the person changes their mind.
	ChooseWallpaper func() (string, error)
	ChooseTheme     func() (string, error)
	PlaceTheme      func(name string) (string, error)
	// ShowWallpaper changes what is behind the window's page.
	ShowWallpaper func(wallpaper.View) error
	// Capture overrides interactive screenshot capture in tests.
	Capture func(ctx context.Context) (CaptureResult, error)
	// ChooseFiles opens the native file picker for attachments.
	ChooseFiles func() ([]string, error)
	// Clipboard overrides reading the files on the clipboard in tests. cleanup
	// is a folder to remove afterwards, or empty.
	Clipboard func() (paths []string, cleanup string, err error)
	// PullMonitor polls task-linked GitHub PRs in Go and shares results with the inspector.
	PullMonitor *PullMonitor
	// SettingsChanged wakes background watchers when GitHub or Autopilot settings change.
	SettingsChanged func()
	// OnCoreExit is called when Core reports a terminal finished, removed, or reconnected.
	OnCoreExit func()
	// Opened is when the app started. A session whose program was started
	// before then with no version recorded was started by an older Relay,
	// which kept no versions. Zero leaves such sessions where they are.
	Opened time.Time
	// ModelReaders ask a provider's tool for its models again once a new
	// version of it is installed, since that is when new models appear.
	// Nil means the list waits for the next regular reading.
	ModelReaders map[string]ModelReader

	// drops holds the files dropped on the window last.
	drops drops
	// unread marks the providers whose limits Relay last tried to read and
	// could not, by provider ID.
	unread sync.Map
	// freshened is when each workspace's main branch was last fetched, or
	// tried, and fetched when it last worked, by workspace ID.
	freshened, fetched sync.Map
	pullFetch          sync.Map // last attempt to read a missing PR commit, by folder
	// tools are the providers' programs' versions as last read. moving marks
	// the sessions being moved to a newer program now, and moved when each
	// was last moved.
	tools         tools
	moving, moved sync.Map
	// screen is which sessions the window shows, and when each last left it.
	screen screen
	// quiet overrides how long a session must go unused before it is moved
	// to a newer program, in tests. Zero means quietFor.
	quiet time.Duration
	// HostShows overrides reading what a session's host shows, in tests.
	HostShows func(ctx context.Context, session string) (chat.Snapshot, error)

	activeMu      sync.RWMutex
	activeSession string

	core                corePool
	repoStatusFlight    flight[Repository]
	sessionStatusFlight flight[Repository]
	toldMu              sync.Mutex
	lastTold            map[string]Session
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
		application.NewService(&Appearance{Backend: b}),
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
		application.NewService(&Reviews{Backend: b}),
	}, sessions, workspaces
}
