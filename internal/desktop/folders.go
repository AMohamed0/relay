package desktop

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/AMohamed0/relay/internal/session"
	"github.com/AMohamed0/relay/internal/storage"
	"github.com/AMohamed0/relay/internal/task"
)

const (
	// folderSweep is how often folders are looked at: for a pull request from
	// their own branch, and for removal once it merged.
	folderSweep = 5 * time.Minute
	// folderWatch is how long after it was made a folder with no pull request
	// is still looked at for one.
	folderWatch = 14 * 24 * time.Hour
)

// errFolderChanged is what removing a folder says when the folder holds work
// that is not saved anywhere else.
var errFolderChanged = errors.New("This folder has changes that are not in a merged pull request. Remove it anyway to discard them.")

// errCopyChanged is the same for a folder made from a private copy.
var errCopyChanged = errors.New("This folder has changes that are not in your project. Remove it anyway to discard them.")

// SweepFolders looks at every folder Relay made that is still there. One from
// a branch with a pull request that is not linked yet gets it linked, so it
// is watched without the inspector being open, also after an earlier one was
// merged or closed. One whose pull request merged is removed once no program
// runs in it and its work is safe in the pull request; one with more than
// that is kept, and the Inbox says so.
func (m *PullMonitor) SweepFolders(ctx context.Context) error {
	if m.Backend == nil || m.Backend.Store == nil || m.Backend.Launcher == nil {
		return nil
	}
	folders, err := m.Backend.Store.Folders(ctx)
	if err != nil {
		return err
	}
	github := m.Backend.Preferences == nil || m.Backend.Preferences.Current().GitHubMode != "off"
	repos := &Repositories{Backend: m.Backend}
	now := m.now()
	changed := false
	var errs []error
	for _, folder := range folders {
		owner := folder.Owner()
		if owner == "" || folder.Copy != "" {
			// A folder made from a private copy has nowhere to push to.
			continue
		}
		pr, err := m.Backend.Store.LinkedPRFor(ctx, owner)
		if errors.Is(err, storage.ErrNotFound) {
			if github && folder.Base != "" && now.Sub(folder.Reserved) < folderWatch {
				repos.discoverFolder(ctx, folder)
			}
			continue
		}
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if pr.State != "OPEN" && github && folder.Base != "" && now.Sub(folder.Reserved) < folderWatch {
			// Work that went on in the folder may have a pull request again.
			who := pullOwner{task: pr.Task, session: pr.Session}
			if _, found := repos.discoverFollowUp(ctx, folder.Workspace, who, folder.Path, pr.Branch, true); found {
				continue
			}
		}
		if pr.State != "MERGED" {
			continue
		}
		if _, live, err := session.Program(ctx, m.Backend.Socket, folder.Writer); err != nil || live {
			// A program still works there. The folder goes once it stops.
			continue
		}
		removed, err := m.Backend.removeFolder(ctx, folder.Worktree, pr.HeadSHA, false)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if removed {
			_ = m.Backend.Store.ResolveOwnerIncidents(ctx, owner, []storage.IncidentKind{storage.IncidentFolderKept}, now)
			continue
		}
		_, created, err := m.Backend.Store.RecordIncident(ctx, storage.Incident{
			Key:       fmt.Sprintf("pr:%s#%d:kept", pr.Repo, pr.Number),
			Workspace: folder.Workspace,
			Task:      pr.Task,
			Session:   pr.Session,
			Kind:      storage.IncidentFolderKept,
			Status:    storage.IncidentOpen,
			Title:     fmt.Sprintf("PR #%d · Merged, folder kept", pr.Number),
			Detail:    "Its folder has changes that are not in a merged pull request, so Relay left it where it is.",
			PRRepo:    pr.Repo,
			PRNumber:  pr.Number,
			PRHead:    pr.HeadSHA,
			PRURL:     pr.URL,
			Created:   now,
		})
		if err != nil {
			errs = append(errs, err)
		}
		changed = changed || created
	}
	if changed && m.Backend.Emit != nil {
		TellInbox(m.Backend)
	}
	return errors.Join(errs...)
}

// removeFolder removes a worktree's folder and records that it is gone.
// merged is the commit of its linked pull request once that merged. A folder
// that went on to something else goes too, when that is on main or in a merged
// pull request of its own. discard removes the folder even with changes that
// are nowhere else.
func (b *Backend) removeFolder(ctx context.Context, tree storage.Worktree, merged string, discard bool) (bool, error) {
	w, err := b.Store.Workspace(ctx, tree.Workspace)
	if err != nil {
		return false, err
	}
	repos := &Repositories{Backend: b}
	reader, err := repos.reader()
	if err != nil {
		return false, err
	}
	if tree.Copy != "" {
		c := privateCopy(reader.Git, w.Path, tree)
		defer c.Lock()()
		removed, err := c.Remove(ctx, tree, discard)
		if !removed {
			return false, err
		}
		return true, errors.Join(err, b.Store.WorktreeRemoved(ctx, tree.Path, time.Now()))
	}
	saved := []string{merged}
	if !discard {
		saved = append(saved, reader.Unmerged(ctx, tree.Path, ""))
	}
	removed, err := task.RemoveWorktree(ctx, reader.Git, w.Path, tree, saved, discard)
	if err == nil && !removed && !discard {
		if later := repos.mergedHead(ctx, reader, tree.Path); later != "" {
			removed, err = task.RemoveWorktree(ctx, reader.Git, w.Path, tree, []string{later}, false)
		}
	}
	if err != nil || !removed {
		return false, err
	}
	return true, b.Store.WorktreeRemoved(ctx, tree.Path, time.Now())
}

// RemoveFolder removes the folder of its own a session works in. It is
// refused while the session's program runs. Without discard, a folder whose
// work is not all in a merged pull request stays, and the error says so.
func (s *Sessions) RemoveFolder(ctx context.Context, id string, discard bool) error {
	tree, err := s.Backend.Store.SessionWorktree(ctx, id)
	if errors.Is(err, storage.ErrNotFound) {
		return errors.New("This session has no folder of its own.")
	}
	if err != nil {
		return err
	}
	if !tree.Removed.IsZero() {
		return nil
	}
	return s.Backend.removeFolderOf(ctx, tree, discard)
}

func (b *Backend) removeFolderOf(ctx context.Context, tree storage.Worktree, discard bool) error {
	if _, live, err := session.Program(ctx, b.Socket, tree.Writer); err != nil {
		return err
	} else if live {
		return errors.New("Stop the session working in this folder first.")
	}
	merged := ""
	owner := tree.MadeFor
	if owner == "" {
		owner, _ = b.Store.WorktreeTask(ctx, tree.Path)
	}
	if pr, err := b.Store.LinkedPRFor(ctx, owner); err == nil && pr.State == "MERGED" {
		merged = pr.HeadSHA
	}
	removed, err := b.removeFolder(ctx, tree, merged, discard)
	if err != nil {
		return errors.New(plain(err))
	}
	if !removed && tree.Copy != "" {
		return errCopyChanged
	}
	if !removed {
		return errFolderChanged
	}
	if owner != "" {
		_ = b.Store.ResolveOwnerIncidents(ctx, owner, []storage.IncidentKind{storage.IncidentFolderKept, storage.IncidentPRClosed}, time.Now())
		if b.Emit != nil {
			TellInbox(b)
		}
	}
	return nil
}

// RemoveIncidentFolder removes the folder an Inbox incident is about.
func (t *Tasks) RemoveIncidentFolder(ctx context.Context, id string, discard bool) error {
	inc, err := t.Backend.Store.Incident(ctx, id)
	if err != nil {
		return err
	}
	tree, err := t.Backend.incidentFolder(ctx, inc)
	if err != nil {
		return err
	}
	return t.Backend.removeFolderOf(ctx, tree, discard)
}

// incidentFolder is the folder of the task or session an incident is about,
// while it is still there.
func (b *Backend) incidentFolder(ctx context.Context, inc storage.Incident) (storage.Worktree, error) {
	var tree storage.Worktree
	var err error
	if inc.Task != "" {
		var tk storage.Task
		if tk, err = b.Store.Task(ctx, inc.Task); err == nil {
			if tk.Worktree == "" {
				err = storage.ErrNotFound
			} else {
				tree, err = b.Store.Worktree(ctx, tk.Worktree)
			}
		}
	} else if inc.Session != "" {
		tree, err = b.Store.SessionWorktree(ctx, inc.Session)
	} else {
		err = storage.ErrNotFound
	}
	if err == nil && !tree.Removed.IsZero() {
		err = storage.ErrNotFound
	}
	if errors.Is(err, storage.ErrNotFound) {
		return storage.Worktree{}, errors.New("This work has no folder of its own any more.")
	}
	return tree, err
}
