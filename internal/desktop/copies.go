package desktop

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/AMohamed0/relay/internal/storage"
	"github.com/AMohamed0/relay/internal/task"
)

// A project without a Git commit has nothing two sessions' folders could
// start from, so a comparison there works from Relay's private copy of it.
// The project changes only when the person keeps a side, or asks for what
// the kept session did after that.

// privateCopy is the private copy a folder was made from.
func privateCopy(git, project string, tree storage.Worktree) task.Copy {
	return task.Copy{Git: git, Dir: tree.Copy, Project: project}
}

// copyProject takes a private copy of a project and returns what folders can
// start from. The caller holds the copy's lock.
func (b *Backend) copyProject(ctx context.Context, c task.Copy) (*startPoint, error) {
	b.compareProgress("Looking through the project")
	commit, err := c.Take(ctx, func(files int, bytes int64) {
		if files == 1 {
			b.compareProgress("Copying 1 file")
			return
		}
		b.compareProgress(fmt.Sprintf("Copying %s files, %s", grouped(files), size(bytes)))
	})
	switch {
	case errors.Is(err, task.ErrHolds):
		return nil, errors.New("This folder is too wide to copy: it holds Relay’s own files. Open the project’s own folder as a workspace and compare there.")
	case errors.Is(err, task.ErrSpace):
		return nil, errors.New("This Mac has too little free space for each model to have a copy of this project.")
	case err != nil:
		return nil, errors.New("Relay couldn’t copy the project: " + plain(err))
	}
	return &startPoint{commit: commit, copy: c.Dir}, nil
}

// grouped writes a count with a comma between its thousands.
func grouped(n int) string {
	text := strconv.Itoa(n)
	for at := len(text) - 3; at > 0; at -= 3 {
		text = text[:at] + "," + text[at:]
	}
	return text
}

// size says how large something is, as Finder counts.
func size(bytes int64) string {
	switch {
	case bytes >= 1e9:
		return fmt.Sprintf("%.1f GB", float64(bytes)/1e9)
	case bytes >= 1e6:
		return fmt.Sprintf("%d MB", bytes/1e6)
	}
	return fmt.Sprintf("%d KB", (bytes+999)/1000)
}

func (b *Backend) compareProgress(text string) {
	if b.Emit != nil {
		b.Emit(CompareProgress, text)
	}
}

// copyOf is the private copy behind a folder that was made from one.
func (b *Backend) copyOf(ctx context.Context, tree storage.Worktree) (task.Copy, error) {
	w, err := b.Store.Workspace(ctx, tree.Workspace)
	if err != nil {
		return task.Copy{}, err
	}
	reader, err := (&Repositories{Backend: b}).reader()
	return privateCopy(reader.Git, w.Path, tree), err
}

// waiting names the files of such a folder that the project does not have.
func (b *Backend) waiting(ctx context.Context, tree storage.Worktree) ([]string, error) {
	c, err := b.copyOf(ctx, tree)
	if err != nil {
		return nil, err
	}
	defer c.Lock()()
	return c.Waiting(ctx, tree)
}

// putChanges puts such a folder's changes into the project.
func (b *Backend) putChanges(ctx context.Context, tree storage.Worktree) error {
	c, err := b.copyOf(ctx, tree)
	if err != nil {
		return err
	}
	defer c.Lock()()
	_, err = c.Put(ctx, tree)
	var edited *task.EditedError
	if errors.As(err, &edited) {
		return errors.New(editedToo(edited.Files))
	}
	if err != nil {
		return errors.New("Relay couldn’t put the changes into your project: " + plain(err))
	}
	return nil
}

// editedToo says which files are in the way of putting changes in.
func editedToo(files []string) string {
	named := files[0]
	switch n := len(files); {
	case n == 2:
		named += " and " + files[1]
	case n > 2:
		named = fmt.Sprintf("%s and %d more", strings.Join(files[:2], ", "), n-2)
	}
	if len(files) == 1 {
		return named + " also changed in your project since the comparison started, so nothing was overwritten. Move your version aside, then try again."
	}
	return named + " also changed in your project since the comparison started, so nothing was overwritten. Move your versions aside, then try again."
}

// PutChanges puts what a session did in a private copy into the project:
// for one that was kept, what it changed since. A side of an open comparison
// is kept or not as a whole.
func (s *Sessions) PutChanges(ctx context.Context, id string) error {
	tree, err := s.Backend.Store.SessionWorktree(ctx, id)
	if err != nil && !errors.Is(err, storage.ErrNotFound) {
		return err
	}
	if tree.Copy == "" || !tree.Removed.IsZero() {
		return errors.New("This session has no changes of its own to put into the project.")
	}
	open, err := s.Backend.Store.OpenComparisons(ctx)
	if err != nil {
		return err
	}
	for _, c := range open {
		if c.First == id || c.Second == id {
			return errors.New("Keep one of the two sides first. That puts its changes into your project.")
		}
	}
	return s.Backend.putChanges(ctx, tree)
}
