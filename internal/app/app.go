// Package app puts Relay together: its database, its own core, the services
// the window calls and the window itself.
package app

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"github.com/AMohamed0/relay/frontend"
	"github.com/AMohamed0/relay/internal/autopilot"
	"github.com/AMohamed0/relay/internal/crash"
	"github.com/AMohamed0/relay/internal/desktop"
	"github.com/AMohamed0/relay/internal/handoff"
	"github.com/AMohamed0/relay/internal/integration"
	"github.com/AMohamed0/relay/internal/notify"
	"github.com/AMohamed0/relay/internal/session"
	"github.com/AMohamed0/relay/internal/storage"
	"github.com/AMohamed0/relay/internal/task"
	"github.com/AMohamed0/relay/internal/terminal"
	"github.com/AMohamed0/relay/internal/wallpaper"
)

// Options change how Relay is put together. The zero value is the app as
// people run it. Tests set fields to run the same wiring out of sight and
// away from the person's own data.
type Options struct {
	// Support is the folder for the database, the core and the settings
	// files Relay writes. Empty means Relay's folder in Application Support.
	Support string
	// Socket is a core that is already running. Empty means Relay starts
	// and uses its own.
	Socket string
	// Executable finds a program by name. Nil means the login shell's PATH.
	Executable func(name string) (string, error)
	// Home is the person's home folder. Empty means the real one.
	Home string
	// Host builds the command line that runs a provider without its screen.
	// Nil means the relay command inside the app.
	Host func(provider string, flags []string) []string
	// Chats is the folder where each session's host listens for the window.
	// Empty means a folder in Support. A Unix socket's path is limited to
	// about a hundred characters, so a run whose Support is deep in a
	// temporary folder names a shorter one.
	Chats string
	// Hidden keeps the window and the Dock icon off the screen.
	Hidden bool
	// Middleware sees requests to the page's own server before the pages do.
	Middleware application.Middleware
	// Started is called once the window exists, before the app runs.
	Started func(app *application.App, window *application.WebviewWindow)
}

// Run starts Relay and returns when the app quits. When Relay cannot start,
// the person is told why in a dialog before the error is returned: an app
// opened from Finder has no terminal to print to.
func Run(o Options) error {
	err := run(o)
	var cannot *startError
	if errors.As(err, &cannot) && !o.Hidden {
		explain(cannot)
	}
	return err
}

// startError is a reason Relay cannot start that the person can put right.
type startError struct {
	// say is the reason in plain words, with what to do about it.
	say string
	err error
}

func (e *startError) Error() string { return e.err.Error() }
func (e *startError) Unwrap() error { return e.err }

// explain shows why Relay could not start, then lets the app quit.
func explain(cannot *startError) {
	app := application.New(application.Options{Name: "Relay"})
	app.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(*application.ApplicationEvent) {
		app.Dialog.Error().SetTitle("Relay could not start").SetMessage(cannot.say).Show()
		app.Quit()
	})
	if err := app.Run(); err != nil {
		log.Print(err)
	}
}

func run(o Options) error {
	ctx := context.Background()
	if o.Home == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return err
		}
		o.Home = home
	}
	database, err := storage.DefaultPath()
	if err != nil {
		return err
	}
	if o.Support == "" {
		o.Support = filepath.Dir(database)
		if !o.Hidden && o.Socket == "" && os.Getenv("RELAY_DB") == "" {
			handled, err := reopenInstalled(o.Home, o.Support)
			if err != nil {
				return &startError{err: err, say: "Relay could not reopen your conversations. Quit Relay and replace the copy in Applications with this build, then open it there. " + err.Error()}
			}
			if handled {
				return nil
			}
		}
	} else {
		database = filepath.Join(o.Support, "relay.db")
	}
	store, err := storage.Open(ctx, database)
	if err != nil {
		return err
	}
	defer store.Close()
	if !o.Hidden {
		if err := crash.Start(o.Support); err != nil {
			log.Print("Local crash reporting is unavailable.")
		}
	}

	// The PATH a terminal would have. Without it, a copy of the app opened
	// from Finder could not find the providers or the tools they run.
	path, err := session.LoginPath(ctx, os.Getenv("SHELL"), o.Home)
	if err != nil {
		log.Printf("using a fallback PATH: %v", err)
	}
	if o.Executable == nil {
		o.Executable = func(name string) (string, error) { return session.Find(path, name) }
	}
	// restart brings Relay's own core back if it has gone. A core that was
	// handed in belongs to whoever started it.
	restart := func(context.Context) error { return nil }
	if o.Socket == "" {
		core, err := terminal.FindCore(ctx)
		if err != nil {
			return &startError{err: err, say: "Relay runs its sessions in Herdr Core, which is not installed on this Mac. Install Herdr Core (the hc command), then open Relay again."}
		}
		runtime := terminal.Runtime{Bin: core, Dir: filepath.Join(o.Support, "core"), Session: "relay"}
		restart = func(ctx context.Context) error { return runtime.Start(ctx, coreEnvironment(path)) }
		if err := restart(ctx); err != nil {
			return &startError{err: err, say: "Relay could not start its session runtime, Herdr Core. The reason it gave: " + err.Error()}
		}
		o.Socket = runtime.Socket()
	}
	// The app's own program is the only one a session's host lets follow its
	// conversation.
	self, err := os.Executable()
	if err != nil {
		return err
	}
	reporter, err := findReporter()
	if err != nil {
		return &startError{err: err, say: "This copy of Relay is incomplete: its reporter is missing from inside the app. Install Relay again."}
	}

	backend := &desktop.Backend{
		Preferences: integration.Load(o.Support, o.Executable),
		Store:       store, Socket: o.Socket, Home: o.Home,
		Launcher: &session.Launcher{
			Store: store, Socket: o.Socket, Reporter: reporter, Database: database, Support: o.Support,
			App:        self,
			Host:       o.Host,
			ChatsDir:   o.Chats,
			Notify:     filepath.Join(o.Support, "n.sock"),
			Env:        map[string]string{"PATH": path},
			Executable: o.Executable,
		},
		Opened:       time.Now(),
		ModelReaders: desktop.ModelReaders,
	}
	ho := &handoff.Handoffs{Store: store, Launcher: backend.Launcher, Auto: true}
	tasks := &task.Tasks{Store: store, Launcher: backend.Launcher, Checkpoint: ho.SnapshotLocal}
	// A delegation whose launch was cut short, by a crash or a quit, is
	// settled before anything else starts: its worker is adopted if it runs,
	// and marked as not started if it does not.
	if err := tasks.Reconcile(ctx); err != nil {
		log.Printf("settling unfinished delegations: %v", err)
	}
	if _, err := tasks.ReconcileExits(ctx); err != nil {
		log.Printf("reconciling worker exits: %v", err)
	}
	if err := store.ReleaseGoalClaims(ctx, time.Now()); err != nil {
		log.Printf("settling unfinished goal checks: %v", err)
	}
	if err := backend.SweepCopies(ctx); err != nil {
		log.Printf("removing old copies of attached files: %v", err)
	}
	pullMonitor := desktop.NewPullMonitor(backend)
	backend.PullMonitor = pullMonitor
	services, sessions, workspaces := backend.Services()
	alerts := o.sessionAlerts(backend.Preferences)
	alerts.support = o.Support
	alerts.activeSession = backend.ActiveSession
	if !o.Hidden {
		services = append(services, application.NewService(&notificationStarter{alerts: alerts}))
	}
	engine := &autopilot.Engine{
		Store: store, Socket: o.Socket,
		Router:    &autopilot.Router{Store: store, Tasks: tasks},
		Handoffs:  ho,
		CheckPull: pullMonitor.Actionable,
	}
	// settle lets Autopilot act, in the workspaces where it is on, and then
	// shows the window what it did. One pass runs at a time, and any trigger
	// that arrives mid-pass schedules one more pass when it finishes.
	var settleMu sync.Mutex
	var settleRunning, settlePending, settleStopped bool
	var bg sync.WaitGroup
	var appCtx context.Context
	settle := func() {
		settleMu.Lock()
		if settleStopped {
			settleMu.Unlock()
			return
		}
		if settleRunning {
			settlePending = true
			settleMu.Unlock()
			return
		}
		settleRunning = true
		bg.Add(1)
		settleMu.Unlock()
		defer bg.Done()
		for {
			base := appCtx
			if base == nil {
				base = context.Background()
			}
			if base.Err() == nil {
				sctx, cancel := context.WithTimeout(base, 2*time.Minute)
				if err := engine.Settle(sctx); err != nil && base.Err() == nil {
					log.Printf("autopilot: %v", err)
				}
				if err := desktop.TellAll(sctx, sessions); err != nil && base.Err() == nil {
					log.Printf("telling the window what Autopilot did: %v", err)
				}
				cancel()
				if base.Err() == nil {
					desktop.TellInbox(backend)
				}
			}
			settleMu.Lock()
			if !settlePending || base.Err() != nil {
				settleRunning = false
				settlePending = false
				settleMu.Unlock()
				return
			}
			settlePending = false
			settleMu.Unlock()
		}
	}
	backend.Read = func() { go settle() }
	backend.SettingsChanged = func() {
		pullMonitor.NotifyChanged()
		go settle()
	}
	backend.OnCoreExit = func() {
		go func() {
			base := appCtx
			if base == nil || base.Err() != nil {
				return
			}
			rctx, cancel := context.WithTimeout(base, 15*time.Second)
			created, err := tasks.ReconcileExits(rctx)
			cancel()
			if err != nil {
				return
			}
			if created > 0 && base.Err() == nil {
				desktop.TellInbox(backend)
			}
			if base.Err() == nil {
				settle()
			}
		}()
	}
	options := application.Options{
		// Wails recovers panics in bound methods before the Go runtime
		// can report them. Keep the stack locations without the error value.
		PanicHandler: func(details *application.PanicDetails) {
			_ = crash.Capture(o.Support, "panic:\n"+details.FullStackTrace)
		},
		Name:        "Relay",
		Description: "One workspace. Multiple agents.",
		Services:    services,
		Assets:      application.AssetOptions{Handler: application.AssetFileServerFS(frontend.Assets), Middleware: o.Middleware},
		// Closing the window quits the app. Sessions keep running in the core.
		Mac: application.MacOptions{ApplicationShouldTerminateAfterLastWindowClosed: true},
	}
	if o.Hidden {
		options.Mac = application.MacOptions{ActivationPolicy: application.ActivationPolicyAccessory}
	}
	app := application.New(options)
	appCtx = app.Context()
	app.Menu.Set(appMenu(app))
	backend.Emit = func(event string, data any) {
		app.Event.Emit(event, data)
		if s, ok := data.(desktop.Session); ok && event == desktop.SessionChanged {
			alerts.observe(s)
		}
	}
	workspaces.Choose = func() (string, error) {
		return app.Dialog.OpenFile().
			SetTitle("Open a folder as a workspace").
			CanChooseDirectories(true).CanChooseFiles(false).CanCreateDirectories(true).
			PromptForSingleSelection()
	}
	backend.ChooseAudio = func() (string, error) {
		return app.Dialog.OpenFile().
			SetTitle("Choose a notification sound").
			CanChooseFiles(true).CanChooseDirectories(false).
			AddFilter("Audio Files", "*.mp3;*.m4a;*.wav;*.aiff;*.aif;*.caf").
			PromptForSingleSelection()
	}
	backend.ChooseFiles = func() ([]string, error) {
		return app.Dialog.OpenFile().
			SetTitle("Attach files").
			CanChooseFiles(true).CanChooseDirectories(true).
			PromptForMultipleSelection()
	}
	backend.ChooseWallpaper = func() (string, error) {
		return app.Dialog.OpenFile().
			SetTitle("Choose a wallpaper").
			CanChooseFiles(true).CanChooseDirectories(false).
			AddFilter("Pictures, GIFs and videos", "*.png;*.jpg;*.jpeg;*.heic;*.heif;*.webp;*.gif;*.mp4;*.m4v;*.mov").
			PromptForSingleSelection()
	}
	backend.ChooseTheme = func() (string, error) {
		return app.Dialog.OpenFile().
			SetTitle("Choose a theme").
			CanChooseFiles(true).CanChooseDirectories(false).
			PromptForSingleSelection()
	}
	backend.PlaceTheme = func(name string) (string, error) {
		return app.Dialog.SaveFile().
			SetFilename(name).
			CanCreateDirectories(true).
			PromptForSingleSelection()
	}
	// The window opens where it was last left, if that place is still saved.
	saved, restore := loadFrame(o.Support)
	windowOptions := application.WebviewWindowOptions{
		Title: "Relay", Width: defaultWidth, Height: defaultHeight, MinWidth: minWidth, MinHeight: minHeight,
		Hidden: o.Hidden,
		// The page draws its own title bar. The traffic lights sit over it.
		Mac:              application.MacWindow{TitleBar: application.MacTitleBarHiddenInsetUnified},
		BackgroundColour: application.NewRGB(13, 15, 25),
		URL:              "/",
	}
	if restore {
		windowOptions.Width, windowOptions.Height = saved.Width, saved.Height
		windowOptions.InitialPosition, windowOptions.X, windowOptions.Y = application.WindowXY, saved.X, saved.Y
	}
	window := app.Window.NewWithOptions(windowOptions)
	backend.ShowWallpaper = func(v wallpaper.View) error {
		return wallpaper.Show(window.NativeWindow(), o.Support, v)
	}
	// Screens are known only once the app runs. A saved place that is no
	// longer on any screen falls back to the default size, centred.
	app.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(*application.ApplicationEvent) {
		if restore && !onScreen(saved, app.Screen.GetAll()) {
			window.SetSize(defaultWidth, defaultHeight)
			window.Center()
		}
		installNativeDrop(window, backend)
		setUpWebView(window)
		wallpaper.Install(window.NativeWindow())
	})
	place := &placement{support: o.Support, window: window}
	window.OnWindowEvent(events.Common.WindowDidMove, func(*application.WindowEvent) { place.changed() })
	window.OnWindowEvent(events.Common.WindowDidResize, func(*application.WindowEvent) { place.changed() })
	window.OnWindowEvent(events.Common.WindowClosing, func(*application.WindowEvent) { place.flush() })
	app.OnShutdown(place.flush)

	// Alerts wait while the window has focus, so the person is not told
	// about what is already on their screen.
	alerts.focused.Store(window.IsFocused())
	window.OnWindowEvent(events.Common.WindowFocus, func(*application.WindowEvent) { alerts.focused.Store(true) })
	window.OnWindowEvent(events.Common.WindowLostFocus, func(*application.WindowEvent) { alerts.focused.Store(false) })
	alerts.service.OnNotificationResponse(respond(window, func(name string, data any) { app.Event.Emit(name, data) }))

	if o.Started != nil {
		o.Started(app, window)
	}

	// The relay command says when it has written something: a session's
	// host a report from its provider, a worker its report on a task. The
	// window is then told about that session, with what the report added.
	go func() {
		err := notify.Listen(app.Context(), backend.Launcher.Notify, func(id string) {
			// Two notes are not sessions: a worker's report or a new task, and
			// limits a session's host stored.
			if id == notify.Inbox {
				desktop.TellInbox(backend)
				// A failed task may be one Autopilot moves to another list.
				go settle()
				return
			}
			if id == notify.Quota {
				go settle()
				go func() {
					if err := desktop.RefreshUsage(app.Context(), backend, desktop.Readers); err != nil {
						log.Printf("refresh after quota rejection: %v", err)
					}
				}()
				return
			}
			if id == notify.Turn {
				go settle()
				return
			}
			if id == notify.Models {
				desktop.TellProviders(app.Context(), backend)
				return
			}
			if id == notify.Usage {
				if err := desktop.TellUsage(app.Context(), backend); err != nil {
					log.Printf("telling the window about usage limits: %v", err)
				}
				// A limit may have reached the point where Autopilot hands work on.
				go settle()
				return
			}
			if err := desktop.Tell(app.Context(), sessions, id); err != nil {
				log.Printf("telling the window about %s: %v", id, err)
			}
		})
		if app.Context().Err() == nil {
			log.Printf("no longer hearing from the reporter: %v", err)
		}
	}()

	// Codex and Antigravity are asked for their limits now and every five
	// minutes while the app is open. A provider that cannot be read is no
	// reason to stop: its limits simply stay unknown.
	go desktop.WatchUsage(app.Context(), backend, desktop.Readers, func(err error) {
		log.Printf("reading usage limits: %v", err)
	})

	// Each provider's tool is asked which models it offers now and every six
	// hours. One that cannot be asked keeps the list it gave before.
	go desktop.WatchModels(app.Context(), backend, desktop.ModelReaders, func(err error) {
		log.Printf("reading the providers' models: %v", err)
	})

	// Each provider's program is asked its version now and every ten
	// minutes, so sessions move to a newer one once they are at rest.
	go desktop.WatchTools(app.Context(), backend, func(err error) {
		log.Printf("reading the providers' versions: %v", err)
	})

	// Poll task-linked GitHub PRs in Go (one stream per PR, silent when GitHub is off).
	go pullMonitor.Watch(app.Context())

	// Periodic local checkpointing, exit reconciliation after sleep, and
	// recovery backoff wakeup without busy polling.
	go func() {
		backoffTick := time.NewTicker(15 * time.Second)
		checkpointTick := time.NewTicker(2 * time.Minute)
		defer backoffTick.Stop()
		defer checkpointTick.Stop()
		for {
			select {
			case <-app.Context().Done():
				return
			case <-backoffTick.C:
				nextRetry, err := store.NextIncidentRetry(app.Context())
				if err == nil && !nextRetry.IsZero() && !time.Now().Before(nextRetry) {
					go settle()
				}
			case <-checkpointTick.C:
				cctx, cancel := context.WithTimeout(app.Context(), 15*time.Second)
				_ = tasks.CheckpointActiveTasks(cctx)
				created, _ := tasks.ReconcileExits(cctx)
				cancel()
				if created > 0 && app.Context().Err() == nil {
					desktop.TellInbox(backend)
					go settle()
				}
			}
		}
	}()

	// Follow the core for as long as the app runs. A lost stream is opened
	// again, and the window is told of every session afresh.
	go func() {
		for app.Context().Err() == nil {
			err := desktop.Watch(app.Context(), sessions)
			if app.Context().Err() != nil {
				return
			}
			log.Printf("lost the core's events, watching again: %v", err)
			time.Sleep(time.Second)
			if err := restart(app.Context()); err != nil {
				log.Printf("could not start the core: %v", err)
			}
		}
	}()
	err = app.Run()
	settleMu.Lock()
	settleStopped = true
	settleMu.Unlock()
	bg.Wait()
	return err
}

// coreEnvironment is what Relay's core starts with, and so what every
// session's program inherits unless the session says otherwise.
func coreEnvironment(path string) []string {
	env := []string{"PATH=" + path, "TERM=xterm-256color"}
	for _, name := range []string{"HOME", "USER", "LOGNAME", "SHELL", "TMPDIR", "SSH_AUTH_SOCK"} {
		if value, ok := os.LookupEnv(name); ok {
			env = append(env, name+"="+value)
		}
	}
	// An app opened from Finder has no language set. Programs need UTF-8.
	language := os.Getenv("LANG")
	if language == "" {
		language = "en_US.UTF-8"
	}
	return append(env, "LANG="+language)
}

// findReporter returns the relay command, which hosts each session's
// provider and which sessions run to delegate and to report. It is shipped
// inside the app, beside the app's own program.
func findReporter() (string, error) {
	if path := os.Getenv("RELAY_REPORTER"); path != "" {
		return path, nil
	}
	self, err := os.Executable()
	if err != nil {
		return "", err
	}
	if self, err = filepath.EvalSymlinks(self); err != nil {
		return "", err
	}
	for _, candidate := range []string{
		filepath.Join(filepath.Dir(self), "..", "Helpers", "relay"),
		filepath.Join(filepath.Dir(self), "helpers", "relay"),
	} {
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			return filepath.Clean(candidate), nil
		}
	}
	return "", errors.New(fmt.Sprint("the relay reporter is missing from the app: expected it beside ", self))
}
