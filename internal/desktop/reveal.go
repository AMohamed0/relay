package desktop

import (
	"context"
	"errors"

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
