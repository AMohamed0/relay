package desktop

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// Reveal shows in Finder the folder a session works in, selected: the
// workspace's folder, or the worktree of the task a worker writes in.
func (w *Workspaces) Reveal(ctx context.Context, id, task string) error {
	folder, err := w.folder(ctx, id, task)
	if err != nil {
		return err
	}
	return revealInFinder(folder)
}

// RevealSession shows in Finder the folder a session works in: its own
// folder while that is there, and its workspace's otherwise.
func (w *Workspaces) RevealSession(ctx context.Context, session string) error {
	n, err := w.Backend.Store.Session(ctx, session)
	if err != nil {
		return errors.New("That session is no longer in Relay.")
	}
	if tree, err := w.Backend.Store.SessionWorktree(ctx, session); err == nil && tree.Removed.IsZero() {
		return revealInFinder(tree.Path)
	}
	return w.Reveal(ctx, n.Workspace, "")
}

// vscodeApps are where VS Code is installed on a Mac.
var vscodeApps = []string{"/Applications/Visual Studio Code.app", "~/Applications/Visual Studio Code.app"}

// HasVSCode reports whether VS Code is installed, so the window offers to
// open a session's folder in it.
func (w *Workspaces) HasVSCode() bool {
	for _, app := range vscodeApps {
		if strings.HasPrefix(app, "~/") {
			app = filepath.Join(w.Backend.Home, app[2:])
		}
		if info, err := os.Stat(app); err == nil && info.IsDir() {
			return true
		}
	}
	return false
}

// OpenInVSCode opens the folder a session works in with VS Code, whose
// Source Control view then lists every change the session made. With a
// path, it opens that one file of the folder instead. VS Code is asked
// through its own vscode:// link, as macOS hands such links to it.
func (w *Workspaces) OpenInVSCode(ctx context.Context, session, path string) error {
	n, err := w.Backend.Store.Session(ctx, session)
	if err != nil {
		return errors.New("That session is no longer in Relay.")
	}
	folder, err := w.sessionFolder(ctx, n.Workspace, session)
	if err != nil {
		return err
	}
	target, err := inside(folder, path)
	if err != nil {
		return err
	}
	app := application.Get()
	if app == nil {
		return errors.New("Relay is not running.")
	}
	return app.Browser.OpenURL(vscodeLink(target))
}

// sessionFolder is where a session works: its own folder while that is
// there, the folder of the task it was started for, or its workspace's.
func (w *Workspaces) sessionFolder(ctx context.Context, workspace, session string) (string, error) {
	if tree, err := w.Backend.Store.SessionWorktree(ctx, session); err == nil && tree.Removed.IsZero() {
		return tree.Path, nil
	}
	task := ""
	if attempt, err := w.Backend.Store.WorkerAttempt(ctx, session); err == nil {
		task = attempt.Task
	}
	return w.folder(ctx, workspace, task)
}

// inside joins a path of the window's, slash-separated and relative, to a
// folder, refusing one that leads out of it. An empty path is the folder.
func inside(folder, path string) (string, error) {
	if path == "" {
		return folder, nil
	}
	target := filepath.Join(folder, filepath.FromSlash(path))
	rel, err := filepath.Rel(folder, target)
	if err != nil || filepath.IsAbs(path) || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", errors.New("That file is outside the session's folder.")
	}
	return target, nil
}

// vscodeLink is VS Code's own link for opening a file or folder. Every byte
// of the path but letters, digits, "-._~" and "/" is percent-encoded.
func vscodeLink(path string) string {
	var link strings.Builder
	link.WriteString("vscode://file")
	for _, c := range []byte(path) {
		switch {
		case 'a' <= c && c <= 'z', 'A' <= c && c <= 'Z', '0' <= c && c <= '9', strings.IndexByte("-._~/", c) >= 0:
			link.WriteByte(c)
		default:
			fmt.Fprintf(&link, "%%%02X", c)
		}
	}
	return link.String()
}

// folder is where a session of the workspace works. A task names the worker's
// worktree, when it has one. Only a task of this workspace is accepted.
func (w *Workspaces) folder(ctx context.Context, id, task string) (string, error) {
	workspace, err := w.Backend.Store.Workspace(ctx, id)
	if err != nil {
		return "", errors.New("That workspace is no longer in Relay.")
	}
	if task == "" {
		return workspace.Path, nil
	}
	t, err := w.Backend.Store.Task(ctx, task)
	if err != nil || t.Workspace != id {
		return "", errors.New("That task is no longer in Relay.")
	}
	if t.Worktree != "" {
		return t.Worktree, nil
	}
	return workspace.Path, nil
}

// revealInFinder selects the item in its folder, using the app's own file
// manager support.
func revealInFinder(path string) error {
	app := application.Get()
	if app == nil {
		return errors.New("Relay is not running.")
	}
	return app.Env.OpenFileManager(path, true)
}
