package desktop

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"

	"github.com/AMohamed0/relay/internal/storage"
	"github.com/AMohamed0/relay/internal/workspace"
)

// Workspace is a folder the person works in, as the window shows it.
type Workspace struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Path      string `json:"path"`
	CreatedMs int64  `json:"createdMs"`
	// Autopilot means Relay follows the routing here without asking.
	Autopilot bool `json:"autopilot"`
	// AutoReview enables automatic cross-model review on meaningful
	// main-session edits while Autopilot is on.
	AutoReview bool `json:"autoReview"`
	// AutoSecurity enables automatic cross-model security audits on
	// security-sensitive diffs while Autopilot is on.
	AutoSecurity bool `json:"autoSecurity"`
	// Trusted means the person said they trust the folder. Sessions start
	// only in a trusted workspace.
	Trusted bool `json:"trusted"`
	// Setup is run once in each new session folder before the agent starts.
	Setup string `json:"setup"`
}

func shown(w storage.Workspace) Workspace {
	return Workspace{
		ID: w.ID, Name: w.Name, Path: w.Path, CreatedMs: w.Created.UnixMilli(),
		Autopilot: w.Autopilot, AutoReview: w.AutoReview, AutoSecurity: w.AutoSecurity,
		Trusted: w.Trusted, Setup: w.Setup,
	}
}

// WorkspaceRequest is what the New workspace form holds.
type WorkspaceRequest struct {
	// Folder is an existing folder to open in place, or with Create the
	// folder that will hold the new one. It may start with ~/.
	Folder string `json:"folder"`
	Create bool   `json:"create"`
	// Name is the new folder's name. An existing folder keeps its own.
	Name string `json:"name"`
}

// WorkspacePreview is what a request would make, or why it cannot be made.
type WorkspacePreview struct {
	Path string `json:"path"`
	Name string `json:"name"`
	// Problem is empty when the request can go ahead.
	Problem string `json:"problem"`
}

// Workspaces is what the window may ask about workspaces and do with them.
type Workspaces struct {
	Backend *Backend
	// Choose asks the person to pick a folder with the system's own dialog.
	// It returns an empty path when they cancel.
	Choose func() (string, error)
}

// List returns every workspace, oldest first.
func (w *Workspaces) List(ctx context.Context) ([]Workspace, error) {
	stored, err := w.Backend.Store.Workspaces(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]Workspace, 0, len(stored))
	for _, one := range stored {
		out = append(out, shown(one))
	}
	return out, nil
}

// Preview says where a request would put the workspace, as the form is
// filled in. Nothing is created.
func (w *Workspaces) Preview(r WorkspaceRequest) WorkspacePreview {
	path, name, err := workspace.Resolve(w.Backend.Home, workspace.Request{Folder: r.Folder, Create: r.Create, Name: r.Name})
	if err != nil {
		return WorkspacePreview{Problem: sentence(err)}
	}
	return WorkspacePreview{Path: path, Name: name}
}

// Add makes the folder a workspace, creating it when the request says so.
func (w *Workspaces) Add(ctx context.Context, r WorkspaceRequest) (Workspace, error) {
	made, err := workspace.Add(ctx, w.Backend.Store, w.Backend.Home, workspace.Request{Folder: r.Folder, Create: r.Create, Name: r.Name}, time.Now())
	if err != nil {
		return Workspace{}, errors.New(sentence(err))
	}
	return shown(made), nil
}

// Trust records that the person trusts a workspace's folder. A provider run
// without its screen never asks whether a folder is trusted, and it runs the
// folder's own hooks and tools, so Relay asks instead, once for each workspace.
func (w *Workspaces) Trust(ctx context.Context, id string) (Workspace, error) {
	if err := w.Backend.Store.TrustWorkspace(ctx, id, time.Now()); err != nil {
		return Workspace{}, errors.New("That workspace is no longer in Relay.")
	}
	trusted, err := w.Backend.Store.Workspace(ctx, id)
	return shown(trusted), err
}

// maxSetup is the longest setup command Relay keeps.
const maxSetup = 1000

// SetSetup saves the command run once in each new session folder of a
// workspace, before its agent starts. Empty means none. Only the person sets
// it, here: an agent cannot.
func (w *Workspaces) SetSetup(ctx context.Context, id, command string) (Workspace, error) {
	command = strings.TrimSpace(command)
	if len(command) > maxSetup {
		return Workspace{}, fmt.Errorf("Keep the setup command under %d characters.", maxSetup)
	}
	if strings.IndexFunc(command, unicode.IsControl) >= 0 {
		return Workspace{}, errors.New("Write the setup command on one line. Join steps with &&.")
	}
	if err := w.Backend.Store.SetWorkspaceSetup(ctx, id, command); err != nil {
		return Workspace{}, errors.New("That workspace is no longer in Relay.")
	}
	saved, err := w.Backend.Store.Workspace(ctx, id)
	return shown(saved), err
}

// Remove takes a workspace out of Relay. Its folder and files are not
// touched. A workspace that still has sessions is refused: the person ends
// those first, because Relay never stops a program it was not asked to stop.
func (w *Workspaces) Remove(ctx context.Context, id string) error {
	err := w.Backend.Store.RemoveWorkspace(ctx, id, time.Now())
	if errors.Is(err, storage.ErrInUse) {
		return errors.New("End this workspace's sessions first. Relay never stops a program you did not ask it to stop.")
	}
	return err
}

// ChooseFolder opens the system's folder dialog and returns the folder
// picked, or an empty path when the person cancels.
func (w *Workspaces) ChooseFolder() (string, error) {
	if w.Choose == nil {
		return "", errors.New("no folder dialog is available")
	}
	return w.Choose()
}

// sentence turns an error into a line fit for the form: capitalised, with a full stop.
func sentence(err error) string {
	text := err.Error()
	if text == "" {
		return ""
	}
	if text[0] >= 'a' && text[0] <= 'z' {
		text = string(text[0]-'a'+'A') + text[1:]
	}
	if strings.HasSuffix(text, ".") {
		return text
	}
	return text + "."
}
