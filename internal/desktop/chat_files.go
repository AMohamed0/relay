package desktop

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/AMohamed0/relay/internal/chat"
)

const maxFileMatches = 18

// ComposerFiles lists names for @ completion inside the trusted workspace.
// It reads directory entries only and never follows links out of the tree.
func (p *Providers) ComposerFiles(ctx context.Context, workspace, session, query string) ([]string, error) {
	base, err := p.Backend.composerRoot(ctx, workspace, session)
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(base)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	query = strings.ToLower(strings.TrimSpace(query))
	var names []string
	visited := 0
	err = fs.WalkDir(root.FS(), ".", func(path string, entry fs.DirEntry, problem error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if visited++; visited > 20_000 {
			return fs.SkipAll
		}
		if problem != nil {
			// A folder that cannot be read is passed over. The rest is still listed.
			return fs.SkipDir
		}
		if path == "." {
			return nil
		}
		if entry.IsDir() {
			switch entry.Name() {
			case ".git", "node_modules", ".venv", "vendor":
				return fs.SkipDir
			}
		}
		if (entry.IsDir() || entry.Type().IsRegular()) && strings.Contains(strings.ToLower(path), query) {
			names = append(names, path)
		}
		return nil
	})
	slices.SortFunc(names, func(a, b string) int {
		aFirst := strings.HasPrefix(strings.ToLower(filepath.Base(a)), query)
		bFirst := strings.HasPrefix(strings.ToLower(filepath.Base(b)), query)
		if aFirst != bFirst {
			if aFirst {
				return -1
			}
			return 1
		}
		return strings.Compare(a, b)
	})
	return names[:min(len(names), maxFileMatches)], err
}

func (b *Backend) composerRoot(ctx context.Context, workspace, session string) (string, error) {
	var s Session
	if session != "" {
		stored, err := b.Store.Session(ctx, session)
		if err != nil {
			return "", err
		}
		workspace = stored.Workspace
		s.ID = session
		if err := (&Sessions{Backend: b}).delegated(ctx, &s); err != nil {
			return "", err
		}
	}
	w, err := b.Store.Workspace(ctx, workspace)
	if err != nil {
		return "", err
	}
	if !w.Trusted {
		return "", errors.New("trust this folder before adding workspace files")
	}
	if s.Worktree != "" {
		return s.Worktree, nil
	}
	return w.Path, nil
}

func (c *Chats) resolveAttachments(ctx context.Context, session string, draft *chat.Draft) error {
	for i := range draft.Attachments {
		ref := &draft.Attachments[i]
		if ref.Path == "" {
			continue
		}
		if !filepath.IsLocal(ref.Path) || filepath.Clean(ref.Path) == "." || strings.ContainsAny(ref.Path, "\n\r\x00") {
			return errors.New("select a file inside this workspace")
		}
		base, err := c.Backend.composerRoot(ctx, "", session)
		if err != nil {
			return err
		}
		real, err := filepath.EvalSymlinks(filepath.Join(base, ref.Path))
		if err != nil {
			return errors.New("that workspace file is no longer available")
		}
		relative, err := filepath.Rel(base, real)
		if err != nil || !filepath.IsLocal(relative) || relative == "." {
			return errors.New("select a file inside this workspace")
		}
		info, err := os.Stat(real)
		if err != nil || (!info.IsDir() && !info.Mode().IsRegular()) {
			return errors.New("that workspace file is no longer available")
		}
		ref.Path = real
	}
	return nil
}
