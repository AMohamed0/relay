package desktop

import (
	"context"

	"github.com/AMohamed0/relay/internal/repo"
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
	out := Repository{Repository: state.Repository, Branch: state.Branch, Files: make([]ChangedFile, 0, len(state.Files))}
	for _, file := range state.Files {
		out.Files = append(out.Files, ChangedFile{Path: file.Path, Kind: file.Kind, Added: file.Added, Removed: file.Removed})
	}
	return out, nil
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
