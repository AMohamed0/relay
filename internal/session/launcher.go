// Package session starts provider sessions under Relay's core, carries them
// on after their program has gone, and ends them.
package session

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/AMohamed0/relay/internal/chat"
	"github.com/AMohamed0/relay/internal/providers/antigravity"
	"github.com/AMohamed0/relay/internal/providers/claude"
	"github.com/AMohamed0/relay/internal/providers/codex"
	"github.com/AMohamed0/relay/internal/storage"
	"github.com/AMohamed0/relay/internal/terminal"
)

// ErrRunning means the session already has a live program, so starting
// another for it would put two writers in one conversation.
var ErrRunning = errors.New("session: already running")

// ErrNoConversation means the provider never reported a conversation ID for
// the session, so there is nothing of its own to resume.
var ErrNoConversation = errors.New("session: the provider never named a conversation")

// ErrNotWriter means the session's task has moved on and its worktree now
// belongs to another session. A worktree has one writer.
var ErrNotWriter = errors.New("session: another session writes in this worktree now")

// ErrFolderRemoved means the folder a session worked in was removed, so it
// has nowhere to go on.
var ErrFolderRemoved = errors.New("session: its folder was removed")

// Launcher starts and ends sessions.
type Launcher struct {
	Store *storage.Store
	// Socket is the core's socket.
	Socket string
	// Reporter is the absolute path of the relay command, which hosts each
	// session's provider and which sessions run to delegate and to report.
	// Database is the file it writes into.
	Reporter string
	Database string
	// Notify is the socket the reporter tells the app on after it has
	// written a report. Empty means nobody is told.
	Notify string
	// Support is a folder of Relay's own, for the settings files it writes
	// for providers and the worktrees of delegated tasks.
	Support string
	// Env is given to every session's program on top of the core's own
	// environment: the person's PATH, which an app opened from Finder lacks.
	Env map[string]string
	// Executable finds a program by name: a provider's, which is claude,
	// codex or agy, or git.
	Executable func(name string) (string, error)
	// ChatsDir is the folder where each session's host listens for the
	// window. Empty means a folder in Support. A session started from inside
	// another one, as a worker is, uses the folder that session was given, so
	// that the app finds its conversation where it finds the others.
	ChatsDir string
	// App is the path of the app's own program. A session's host lets only
	// that program follow its conversation and answer what the provider asks.
	App string
	// Host builds the command line that runs a provider without its screen,
	// from the provider's name and what it is started with. Nil means the
	// relay command's own host, which is what the app uses.
	Host func(provider string, flags []string) []string
	// Now is the clock. Nil means time.Now.
	Now func() time.Time
}

// Request describes a new session.
type Request struct {
	Workspace string
	Provider  string
	Title     string
	// Model is the provider's own name for a model. Empty means its default.
	Model string
	// Prompt is the first message for the provider. It is kept with the
	// session and typed once the provider says it is ready.
	Prompt string
	// Effort is the thinking level to start the provider at. Empty means the
	// person's own default.
	Effort string
	// Mode is how much the provider may do without asking, in its own terms:
	// a permission mode for Claude Code, a sandbox for Codex, an agent mode
	// for Antigravity. Relay always states one.
	Mode string
	// Resume is a conversation the person had with the provider before, by
	// the provider's own name for it. The session carries it on in place of
	// starting a new one. Empty starts a new conversation.
	Resume string
	// Fork carries the conversation named by Resume on as a copy, and leaves
	// the one it was copied from as it is.
	Fork bool
	// Open says the person picked this session's mode themselves, in the
	// window. A mode in which the provider asks for nothing is started for
	// no other request: Relay never puts a session in one by itself.
	Open bool
	// Stored runs once the session is stored and before its program starts,
	// to make what it needs, such as a folder of its own. An error ends the
	// session before anything runs.
	Stored func(context.Context, storage.Session) error
}

// ErrOpen is returned for a mode that skips the provider's checks when the
// person did not pick it for the session.
var ErrOpen = errors.New("session: only the person can start a session in a mode that skips the provider's checks")

// Open reports whether a provider asks for nothing in a mode.
func Open(provider, mode string) bool {
	switch provider {
	case claude.Provider:
		return claude.Open(mode)
	case codex.Provider:
		return codex.Open(mode)
	case antigravity.Provider:
		return antigravity.Open(mode)
	}
	return false
}

// Again is the mode to start a stored session in when its host shows it in
// another than the stored one. A mode that skips the provider's checks is
// never taken from what is shown: that alone does not say who picked it.
func Again(n storage.Session, shown chat.Modes) string {
	mode := n.Mode
	switch n.Provider {
	case claude.Provider:
		mode = claude.Again(shown)
	case codex.Provider:
		mode = codex.Again(shown)
	case antigravity.Provider:
		mode = antigravity.Again(shown)
	}
	if Open(n.Provider, mode) {
		return n.Mode
	}
	return mode
}

// stored reads a session whose program is to be started again. One from
// before Relay kept changes of mode may have been taken out of a mode that
// skips checks since it was started, so it comes back in its provider's first
// mode that asks. The person can pick the other again.
func (l *Launcher) stored(ctx context.Context, id string) (storage.Session, error) {
	n, err := l.Store.Session(ctx, id)
	if err != nil || !n.Unkept || !Open(n.Provider, n.Mode) {
		return n, err
	}
	switch n.Provider {
	case claude.Provider:
		n.Mode = claude.LaunchModes()[0].ID
	case codex.Provider:
		n.Mode = codex.LaunchModes()[0].ID
	case antigravity.Provider:
		n.Mode = antigravity.LaunchModes()[0].ID
	}
	return n, nil
}

// Start stores a new session and starts its provider in the workspace folder.
func (l *Launcher) Start(ctx context.Context, r Request) (storage.Session, error) {
	n, err := l.Prepare(ctx, r)
	if err != nil {
		return storage.Session{}, err
	}
	// Stored first: a program that starts and is then forgotten would run unseen.
	if err := l.Store.CreateSession(ctx, n); err != nil {
		return storage.Session{}, err
	}
	if r.Stored != nil {
		if err := r.Stored(ctx, n); err != nil {
			return storage.Session{}, errors.Join(err, l.Store.EndSession(ctx, n.ID, l.now()))
		}
	}
	if err := l.launch(ctx, n, r.Resume, r.Fork); err != nil {
		// A session that never started is over. If that cannot be stored
		// either, both failures are told.
		return storage.Session{}, errors.Join(err, l.Store.EndSession(ctx, n.ID, l.now()))
	}
	return n, nil
}

// Prepare builds the session a request asks for, with its ID, without storing
// or starting it. A request Relay cannot run is refused here, so a caller
// that stores more than the session can do so before anything starts.
func (l *Launcher) Prepare(ctx context.Context, r Request) (storage.Session, error) {
	if Open(r.Provider, r.Mode) && !r.Open {
		return storage.Session{}, ErrOpen
	}
	workspace, err := l.Store.Workspace(ctx, r.Workspace)
	if err != nil {
		return storage.Session{}, err
	}
	id, err := newID()
	if err != nil {
		return storage.Session{}, err
	}
	n := storage.Session{
		ID: id, Workspace: workspace.ID, Provider: r.Provider, Title: r.Title, Model: r.Model, Mode: r.Mode,
		Prompt: r.Prompt, Effort: r.Effort, Created: time.UnixMilli(l.now().UnixMilli()),
	}
	if _, err := l.argv(n, r.Resume); err != nil {
		return storage.Session{}, err
	}
	return n, nil
}

// Launch starts the provider for a stored session on a new conversation.
func (l *Launcher) Launch(ctx context.Context, n storage.Session) error {
	return l.launch(ctx, n, "", false)
}

// launch starts the provider for a stored session, on a new conversation
// or on the earlier one it is to carry on.
func (l *Launcher) launch(ctx context.Context, n storage.Session, resume string, fork bool) error {
	workspace, err := l.Store.Workspace(ctx, n.Workspace)
	if err != nil {
		return err
	}
	argv, err := l.argv(n, resume)
	if err != nil {
		return err
	}
	if fork {
		if resume == "" {
			return errors.New("session: a fork needs the conversation to copy")
		}
		argv = append(argv, "--fork")
	}
	return l.run(ctx, n, workspace, argv)
}

// Resume starts the provider again for a session whose program has gone,
// carrying on the conversation the provider itself last named.
func (l *Launcher) Resume(ctx context.Context, id string) error {
	n, err := l.stored(ctx, id)
	if err != nil {
		return err
	}
	workspace, err := l.Store.Workspace(ctx, n.Workspace)
	if err != nil {
		return err
	}
	conversation, err := l.Store.Conversation(ctx, id)
	if err != nil {
		return err
	}
	if conversation == "" {
		return fmt.Errorf("session %s: %w", id, ErrNoConversation)
	}
	argv, err := l.argv(n, conversation)
	if err != nil {
		return err
	}
	return l.run(ctx, n, workspace, argv)
}

// LegacyTerminal reports whether an older Relay launched the provider's
// terminal executable directly, before chat hosts had their own socket.
func LegacyTerminal(provider string, t terminal.Terminal) bool {
	program, known := programs[provider]
	return known && t.Live() && len(t.Argv) > 0 && filepath.Base(t.Argv[0]) == program
}

// RecoverLegacy switches the selected old terminal to a chat host. Validate
// the saved conversation, launch settings and selected terminal before
// stopping anything. Ending the old process does not end the Relay session.
func (l *Launcher) RecoverLegacy(ctx context.Context, id, address string) error {
	n, err := l.stored(ctx, id)
	if err != nil {
		return err
	}
	workspace, err := l.Store.Workspace(ctx, n.Workspace)
	if err != nil {
		return err
	}
	if !workspace.Trusted {
		return errors.New("trust the workspace before resuming this conversation")
	}
	if work, err := l.Store.Work(ctx, id); err == nil && work.Holder != "" && work.Holder != id {
		return errors.New("bring the work back before resuming this conversation")
	} else if err != nil && !errors.Is(err, storage.ErrNotFound) {
		return err
	}
	conversation, err := l.Store.Conversation(ctx, id)
	if err != nil {
		return err
	}
	if conversation == "" {
		return ErrNoConversation
	}
	if _, _, err := l.place(ctx, n, workspace); err != nil {
		return err
	}
	client, err := terminal.Dial(ctx, l.Socket)
	if err != nil {
		return err
	}
	defer client.Close()
	labels := map[string]string{terminal.LabelSession: id}
	running, err := client.List(ctx, labels)
	if err != nil {
		return err
	}
	if len(running) != 1 || running[0].Address != address || !LegacyTerminal(n.Provider, running[0]) {
		return errors.New("the old terminal changed. Reopen the session and check its status")
	}
	latest, err := client.Get(ctx, address)
	if err != nil {
		return err
	}
	if latest.Labels[terminal.LabelSession] != id || !LegacyTerminal(n.Provider, latest) {
		return errors.New("the selected terminal is no longer running this session")
	}
	if status := latest.Status; status != nil && (status.State == "working" || status.State == "blocked") {
		return errors.New("finish the current turn or answer its prompt in the old terminal before resuming in chat")
	}
	argv, err := l.argv(n, conversation)
	if err != nil {
		return err
	}
	if _, err := client.Kill(ctx, address); err != nil {
		return err
	}
	if err := l.run(ctx, n, workspace, argv); err != nil {
		return fmt.Errorf("the old terminal was stopped. Use Resume to try opening the saved conversation again: %w", err)
	}
	return nil
}

// Restart starts the provider afresh for a session whose program has gone,
// in a new conversation. It is for a session with nothing to resume.
func (l *Launcher) Restart(ctx context.Context, id string) error {
	n, err := l.stored(ctx, id)
	if err != nil {
		return err
	}
	workspace, err := l.Store.Workspace(ctx, n.Workspace)
	if err != nil {
		return err
	}
	argv, err := l.argv(n, "")
	if err != nil {
		return err
	}
	return l.run(ctx, n, workspace, argv)
}

// End stops a session's program, if it still runs, and records the session as
// over. Closing a view of the session is different and stops nothing.
func (l *Launcher) End(ctx context.Context, id string) error {
	client, err := terminal.Dial(ctx, l.Socket)
	if err != nil {
		return err
	}
	defer client.Close()
	terminals, err := client.List(ctx, map[string]string{terminal.LabelSession: id})
	if err != nil {
		return err
	}
	for _, t := range terminals {
		if !t.Live() {
			continue
		}
		if _, err := client.Kill(ctx, t.Address); err != nil && !terminal.IsKind(err, terminal.KindNotFound) {
			return err
		}
	}
	return l.Store.EndSession(ctx, id, l.now())
}

// run starts the session's program, refusing when one is already live.
func (l *Launcher) run(ctx context.Context, n storage.Session, workspace storage.Workspace, argv []string) error {
	cwd, env, err := l.place(ctx, n, workspace)
	if err != nil {
		return err
	}
	client, err := terminal.Dial(ctx, l.Socket)
	if err != nil {
		return err
	}
	defer client.Close()
	label := map[string]string{terminal.LabelSession: n.ID}
	running, err := client.List(ctx, label)
	if err != nil {
		return err
	}
	for _, t := range running {
		if t.Live() {
			return fmt.Errorf("session %s: %w", n.ID, ErrRunning)
		}
	}
	if _, err = client.Run(ctx, terminal.RunParams{Argv: argv, Cwd: cwd, Labels: label, Env: env}); err != nil {
		return err
	}
	// A session running again is back in its workspace's list.
	if !n.Archived.IsZero() {
		_ = l.Store.ArchiveSession(ctx, n.ID, time.Time{})
	}
	return nil
}

// place says where a session's program runs and what it is told about
// itself. A delegation's worker is told its task and attempt, and runs in
// the task's worktree when it has one, but only while it is that worktree's
// writer: after its task moved on, carrying it on there would put two
// writers in one folder.
func (l *Launcher) place(ctx context.Context, n storage.Session, workspace storage.Workspace) (string, map[string]string, error) {
	env := map[string]string{"RELAY_SESSION": n.ID, "RELAY_DB": l.Database, "RELAY_SOCKET": l.Socket, "RELAY_NOTIFY": l.Notify, "RELAY_CHATS": l.Chats(), "RELAY_APP": l.App}
	for name, value := range l.Env {
		env[name] = value
	}
	attempt, err := l.Store.WorkerAttempt(ctx, n.ID)
	if errors.Is(err, storage.ErrNotFound) {
		// A session started on its own writes in a folder of its own when it
		// was given one, and in the workspace's checkout otherwise.
		tree, err := l.Store.SessionWorktree(ctx, n.ID)
		if errors.Is(err, storage.ErrNotFound) {
			return workspace.Path, env, nil
		}
		if err != nil {
			return "", nil, err
		}
		// A session that handed its folder on must not write there beside
		// the session that has it now.
		if tree.Writer != n.ID {
			return "", nil, fmt.Errorf("session %s in %s: %w", n.ID, tree.Path, ErrNotWriter)
		}
		if !tree.Removed.IsZero() {
			return "", nil, fmt.Errorf("session %s in %s: %w", n.ID, tree.Path, ErrFolderRemoved)
		}
		return tree.Path, env, nil
	}
	if err != nil {
		return "", nil, err
	}
	task, err := l.Store.Task(ctx, attempt.Task)
	if err != nil {
		return "", nil, err
	}
	env["RELAY_TASK"], env["RELAY_ATTEMPT"] = task.ID, attempt.ID
	if task.Unattended {
		env["RELAY_UNATTENDED"] = "1"
	}
	if task.Worktree == "" {
		return workspace.Path, env, nil
	}
	tree, err := l.Store.Worktree(ctx, task.Worktree)
	if err != nil {
		return "", nil, err
	}
	if tree.Writer != n.ID {
		return "", nil, fmt.Errorf("session %s in %s: %w", n.ID, tree.Path, ErrNotWriter)
	}
	return tree.Path, env, nil
}

// programs names each provider's command.
var programs = map[string]string{claude.Provider: "claude", codex.Provider: "codex", antigravity.Provider: "agy"}

// Installed reports whether a provider's program can be found on this Mac.
func (l *Launcher) Installed(provider string) bool {
	program, known := programs[provider]
	if !known {
		return false
	}
	_, err := l.Executable(program)
	return err == nil
}

// Chats is the folder where each session's host listens for the window.
func (l *Launcher) Chats() string {
	if l.ChatsDir != "" {
		return l.ChatsDir
	}
	return filepath.Join(l.Support, "chats")
}

// argv builds the command line of a session's program: the host that runs
// the provider without its screen. A conversation to resume is the
// provider's own ID for it. Without one, a new conversation starts.
//
// What the session asks for is checked here against what its provider
// accepts, so a session Relay cannot run is refused before it is stored.
func (l *Launcher) argv(n storage.Session, resume string) ([]string, error) {
	program, known := programs[n.Provider]
	if !known {
		return nil, fmt.Errorf("session: no provider named %q", n.Provider)
	}
	executable, err := l.Executable(program)
	if err != nil {
		return nil, err
	}
	flags := []string{"--executable", executable, "--mode", n.Mode}
	switch n.Provider {
	case claude.Provider:
		settings, err := claude.ChatSettings(l.Reporter)
		if err != nil {
			return nil, err
		}
		path := filepath.Join(l.Support, "claude-settings.json")
		if err := writePrivate(path, settings); err != nil {
			return nil, err
		}
		flags = append(flags, "--settings", path)
		_, err = claude.Launch{Executable: executable, Settings: path, Mode: n.Mode, Model: n.Model, Effort: n.Effort, Resume: resume}.ChatArgv()
		if err != nil {
			return nil, err
		}
	case codex.Provider:
		if err := (codex.Launch{Executable: executable, Sandbox: n.Mode, Model: n.Model, Effort: n.Effort, Resume: resume}).Check(); err != nil {
			return nil, err
		}
	case antigravity.Provider:
		if err := (antigravity.Launch{Executable: executable, Mode: n.Mode, Model: n.Model, Effort: n.Effort, Conversation: resume}).Check(); err != nil {
			return nil, err
		}
	}
	for _, flag := range [][2]string{{"--model", n.Model}, {"--effort", n.Effort}, {"--resume", resume}} {
		if flag[1] != "" {
			flags = append(flags, flag[0], flag[1])
		}
	}
	if l.Host != nil {
		return l.Host(n.Provider, flags), nil
	}
	return append([]string{l.Reporter, "host", n.Provider}, flags...), nil
}

func (l *Launcher) now() time.Time {
	if l.Now != nil {
		return l.Now()
	}
	return time.Now()
}

// writePrivate writes a file only its owner can read, replacing it whole so a
// provider never reads half of one.
func writePrivate(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("session: %w", err)
	}
	// The name is new each time and the file must not exist yet, so nothing
	// put there beforehand, a link least of all, is written through. A file
	// made this way is its owner's alone from the start.
	temporary, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+"-*")
	if err != nil {
		return fmt.Errorf("session: %w", err)
	}
	defer os.Remove(temporary.Name())
	_, err = temporary.Write(data)
	if err = errors.Join(err, temporary.Close()); err != nil {
		return fmt.Errorf("session: %w", err)
	}
	if err := os.Rename(temporary.Name(), path); err != nil {
		return fmt.Errorf("session: %w", err)
	}
	return nil
}

// newID returns a random session ID.
func newID() (string, error) {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("session: %w", err)
	}
	return hex.EncodeToString(b[:]), nil
}
