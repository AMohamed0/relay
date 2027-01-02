package desktop

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/AMohamed0/relay/internal/repo"
	"github.com/AMohamed0/relay/internal/storage"
	"github.com/AMohamed0/relay/internal/task"
)

// Repository is a workspace folder's Git state, as the window shows it.
type Repository struct {
	// Repository is false when the folder is not in a Git repository.
	Repository bool `json:"repository"`
	// Branch is empty when HEAD is detached or the folder has no repository.
	Branch string        `json:"branch"`
	Files  []ChangedFile `json:"files"`
	// Main names the repository's main branch, for a session's own folder.
	Main string `json:"main"`
	// Behind is how many commits origin's main branch has that a session's
	// own folder lacks, as Git last fetched it.
	Behind int `json:"behind"`
	// PullAhead means the PR includes both this checkout and origin's main.
	PullAhead bool `json:"pullAhead,omitempty"`
	// Stale means the folder started from a main branch Git could not fetch
	// afresh, and no fetch has worked since.
	Stale bool `json:"stale"`
	// StartedMs is when the commit the folder started from was made, in
	// milliseconds since 1970. Zero when not known.
	StartedMs int64 `json:"startedMs"`
	// Pending are the files a session's own folder changed that main does not
	// have yet. Two sessions with the same one here will have to be merged.
	Pending []string `json:"pending"`
	// Waiting are the files whose changes the project does not have, for a
	// folder made from Relay's private copy of a project without Git.
	Waiting []string `json:"waiting"`
}

// ChangedFile is one file that differs from the last commit.
type ChangedFile struct {
	Path string `json:"path"`
	// Kind is modified, added, deleted, renamed or untracked.
	Kind    string `json:"kind"`
	Added   int    `json:"added"`
	Removed int    `json:"removed"`
}

// DiffLine is one line of a changed file's diff.
type DiffLine struct {
	// Kind is context, plus, minus or hunk.
	Kind string `json:"kind"`
	// Old and New are the line's numbers before and after, or zero.
	Old  int    `json:"old"`
	New  int    `json:"new"`
	Text string `json:"text"`
}

func repository(state repo.State) Repository {
	out := Repository{Repository: state.Repository, Branch: state.Branch, Files: make([]ChangedFile, 0, len(state.Files)), Pending: []string{}, Waiting: []string{}}
	for _, file := range state.Files {
		out.Files = append(out.Files, ChangedFile{Path: file.Path, Kind: file.Kind, Added: file.Added, Removed: file.Removed})
	}
	return out
}

// Repositories reads what Git knows about workspaces. It never writes, but
// for fetching origin's main branch and missing linked PR commits.
type Repositories struct {
	Backend *Backend
}

func (r *Repositories) reader() (repo.Reader, error) {
	git, err := r.Backend.Launcher.Executable("git")
	return repo.Reader{Git: git}, err
}

// Status returns a workspace's branch and changed files.
func (r *Repositories) Status(ctx context.Context, workspace string) (Repository, error) {
	return r.Backend.repoStatusFlight.Do(ctx, workspace, func(ctx context.Context) (Repository, error) {
		w, err := r.Backend.Store.Workspace(ctx, workspace)
		if err != nil {
			return Repository{}, err
		}
		reader, err := r.reader()
		if err != nil {
			return Repository{}, err
		}
		state, err := reader.Status(ctx, w.Path)
		if err != nil {
			return Repository{}, err
		}
		return repository(state), nil
	})
}

// Diff returns one changed file's lines against the last commit.
func (r *Repositories) Diff(ctx context.Context, workspace, path string) ([]DiffLine, error) {
	w, err := r.Backend.Store.Workspace(ctx, workspace)
	if err != nil {
		return nil, err
	}
	reader, err := r.reader()
	if err != nil {
		return nil, err
	}
	lines, err := reader.Diff(ctx, w.Path, path)
	if err != nil {
		return nil, err
	}
	out := make([]DiffLine, 0, len(lines))
	for _, line := range lines {
		out = append(out, DiffLine{Kind: line.Kind, Old: line.Old, New: line.New, Text: line.Text})
	}
	return out, nil
}

// folder is where a session's worker writes when it has a worktree of its
// own, and the commit that folder started from. A session without one
// gets storage.ErrNotFound.
func (r *Repositories) folder(ctx context.Context, reader repo.Reader, session string) (path, since string, err error) {
	tree, since, err := r.folderTree(ctx, reader, session)
	if err != nil {
		return "", "", err
	}
	return tree.Path, since, nil
}

func (r *Repositories) folderTree(ctx context.Context, reader repo.Reader, session string) (tree storage.Worktree, since string, err error) {
	tree, err = r.Backend.Store.SessionWorktree(ctx, session)
	if err != nil {
		return storage.Worktree{}, "", err
	}
	if tree.Base != "" {
		return tree, tree.Base, nil
	}
	// A folder made before Relay recorded starting points: the newest commit
	// it shares with the workspace's checkout is the best stand-in.
	w, err := r.Backend.Store.Workspace(ctx, tree.Workspace)
	if err != nil {
		return storage.Worktree{}, "", err
	}
	head, err := reader.Head(ctx, w.Path)
	if err != nil {
		return tree, "", nil //nolint:nilerr // no commit to compare with: the last commit is used
	}
	since, err = reader.MergeBase(ctx, tree.Path, head)
	if err != nil {
		return tree, "", nil //nolint:nilerr // unrelated histories: the last commit is used
	}
	return tree, since, nil
}

// SessionStatus returns the branch and changed files of a session that
// writes in a worktree of its own, compared with the commit the worktree
// started from. Its own commits are included, and nothing from the
// workspace's checkout or any other session is.
func (r *Repositories) SessionStatus(ctx context.Context, session string) (Repository, error) {
	return r.Backend.sessionStatusFlight.Do(ctx, session, func(ctx context.Context) (Repository, error) {
		reader, err := r.reader()
		if err != nil {
			return Repository{}, err
		}
		tree, since, err := r.folderTree(ctx, reader, session)
		if errors.Is(err, storage.ErrNotFound) {
			return Repository{}, errors.New("This session has no folder of its own.")
		}
		if err != nil {
			return Repository{}, err
		}
		inspected, err := reader.InspectSession(ctx, tree.Path, since)
		if err != nil {
			return Repository{}, err
		}
		out := repository(inspected.State)
		if len(inspected.Pending) > 0 {
			out.Pending = append(out.Pending, inspected.Pending...)
		}
		if inspected.BehindOK {
			out.Behind, out.Main = inspected.Behind, inspected.Main
		}
		if inspected.StartedOK {
			out.StartedMs = inspected.Started.UnixMilli()
		}
		if tree.Copy != "" && tree.Removed.IsZero() {
			waiting, err := r.Backend.waiting(ctx, tree)
			if err != nil {
				return Repository{}, err
			}
			out.Waiting = append(out.Waiting, waiting...)
			return out, nil
		}
		if out.Behind > 0 && tree.Branch == inspected.State.Branch {
			out.PullAhead = r.pullAhead(ctx, reader, tree, inspected.State.Revision, out.Main)
		}
		if stale, err := r.Backend.Store.WorktreeStale(ctx, tree.Path); err == nil && stale {
			fetched, ok := r.Backend.fetched.Load(tree.Workspace)
			out.Stale = !ok || fetched.(time.Time).Before(tree.Reserved)
		}
		return out, nil
	})
}

// GitHub's Update branch changes the PR head without changing the local
// worktree. Offer a fast-forward only when both histories are included.
func (r *Repositories) pullAhead(ctx context.Context, reader repo.Reader, tree storage.Worktree, local, main string) bool {
	b := r.Backend
	if b.Preferences.Current().GitHubMode == "off" {
		return false
	}
	owner := tree.MadeFor
	if owner == "" {
		owner, _ = b.Store.WorktreeTask(ctx, tree.Path)
	}
	if owner == "" {
		return false
	}
	pr, err := b.Store.LinkedPRFor(ctx, owner)
	if err != nil || pr.Workspace != tree.Workspace || pr.State != "OPEN" || pr.Branch != "refs/heads/"+tree.Branch || !repo.Commit(pr.HeadSHA) || pr.HeadSHA == local {
		return false
	}
	if _, err := reader.CommitTime(ctx, tree.Path, pr.HeadSHA); err != nil {
		type attempt struct {
			head string
			at   time.Time
		}
		now := attempt{pr.HeadSHA, time.Now()}
		last, loaded := b.pullFetch.LoadOrStore(tree.Path, now)
		if loaded {
			prev := last.(attempt)
			if prev.head == now.head && now.at.Sub(prev.at) < freshenEvery {
				return false
			}
			if !b.pullFetch.CompareAndSwap(tree.Path, prev, now) {
				return false
			}
		}
		if task.FetchPullHead(ctx, reader.Git, tree.Path, pr.HeadSHA) != nil {
			return false
		}
	}
	return reader.Ancestor(ctx, tree.Path, local, pr.HeadSHA) && reader.IncludesMain(ctx, tree.Path, main, pr.HeadSHA)
}

// freshenEvery bounds how often a workspace's main branch is fetched.
const freshenEvery = time.Minute

// Freshen fetches origin's main branch for a workspace, so that each
// session's folder can say how far behind it is. Only main is fetched, as
// when a session's folder is made, and nothing in the checkout or its
// branches moves. The window asks when it comes to the front and when a
// pull request merged; a workspace fetched within the last minute is not
// fetched again.
func (r *Repositories) Freshen(ctx context.Context, workspace string) error {
	w, err := r.Backend.Store.Workspace(ctx, workspace)
	if err != nil {
		return err
	}
	now := time.Now()
	if last, ok := r.Backend.freshened.Load(workspace); ok && now.Sub(last.(time.Time)) < freshenEvery {
		return nil
	}
	r.Backend.freshened.Store(workspace, now)
	reader, err := r.reader()
	if err != nil {
		return err
	}
	if _, err := task.FetchMain(ctx, reader.Git, w.Path); err != nil {
		if errors.Is(err, task.ErrNoOrigin) {
			return nil
		}
		return fmt.Errorf("Relay couldn’t fetch main: %w", err)
	}
	r.Backend.fetched.Store(workspace, time.Now())
	return nil
}

// SessionDiff returns one of a session's changed files, compared with the
// commit its worktree started from.
func (r *Repositories) SessionDiff(ctx context.Context, session, path string) ([]DiffLine, error) {
	reader, err := r.reader()
	if err != nil {
		return nil, err
	}
	dir, since, err := r.folder(ctx, reader, session)
	if errors.Is(err, storage.ErrNotFound) {
		return nil, errors.New("This session has no folder of its own.")
	}
	if err != nil {
		return nil, err
	}
	lines, err := reader.DiffSince(ctx, dir, since, path)
	if err != nil {
		return nil, err
	}
	out := make([]DiffLine, 0, len(lines))
	for _, line := range lines {
		out = append(out, DiffLine{Kind: line.Kind, Old: line.Old, New: line.New, Text: line.Text})
	}
	return out, nil
}
