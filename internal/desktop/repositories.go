package desktop

import (
	"context"
	"errors"

	"github.com/AMohamed0/relay/internal/repo"
	"github.com/AMohamed0/relay/internal/storage"
)

// Repository is a workspace folder's Git state, as the window shows it.
type Repository struct {
	// Repository is false when the folder is not in a Git repository.
	Repository bool `json:"repository"`
	// Branch is empty when HEAD is detached or the folder has no repository.
	Branch string        `json:"branch"`
	Files  []ChangedFile `json:"files"`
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
	out := Repository{Repository: state.Repository, Branch: state.Branch, Files: make([]ChangedFile, 0, len(state.Files))}
	for _, file := range state.Files {
		out.Files = append(out.Files, ChangedFile{Path: file.Path, Kind: file.Kind, Added: file.Added, Removed: file.Removed})
	}
	return out
}

// Repositories reads what Git knows about workspaces. It never writes.
type Repositories struct {
	Backend *Backend
}

func (r *Repositories) reader() (repo.Reader, error) {
	git, err := r.Backend.Launcher.Executable("git")
	return repo.Reader{Git: git}, err
}

// Status returns a workspace's branch and changed files.
func (r *Repositories) Status(ctx context.Context, workspace string) (Repository, error) {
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
	tree, err := r.Backend.Store.SessionWorktree(ctx, session)
	if err != nil {
		return "", "", err
	}
	if tree.Base != "" {
		return tree.Path, tree.Base, nil
	}
	// A folder made before Relay recorded starting points: the newest commit
	// it shares with the workspace's checkout is the best stand-in.
	w, err := r.Backend.Store.Workspace(ctx, tree.Workspace)
	if err != nil {
		return "", "", err
	}
	head, err := reader.Head(ctx, w.Path)
	if err != nil {
		return tree.Path, "", nil //nolint:nilerr // no commit to compare with: the last commit is used
	}
	since, err = reader.MergeBase(ctx, tree.Path, head)
	if err != nil {
		return tree.Path, "", nil //nolint:nilerr // unrelated histories: the last commit is used
	}
	return tree.Path, since, nil
}

// SessionStatus returns the branch and changed files of a session that
// writes in a worktree of its own, compared with the commit the worktree
// started from. Its own commits are included, and nothing from the
// workspace's checkout or any other session is.
func (r *Repositories) SessionStatus(ctx context.Context, session string) (Repository, error) {
	reader, err := r.reader()
	if err != nil {
		return Repository{}, err
	}
	path, since, err := r.folder(ctx, reader, session)
	if errors.Is(err, storage.ErrNotFound) {
		return Repository{}, errors.New("This session has no folder of its own.")
	}
	if err != nil {
		return Repository{}, err
	}
	state, err := reader.StatusSince(ctx, path, since)
	if err != nil {
		return Repository{}, err
	}
	return repository(state), nil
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
