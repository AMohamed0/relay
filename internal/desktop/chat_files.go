package desktop

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/AMohamed0/relay/internal/chat"
	"github.com/AMohamed0/relay/internal/prompts"
	"github.com/AMohamed0/relay/internal/providers/antigravity"
	"github.com/AMohamed0/relay/internal/providers/claude"
	"github.com/AMohamed0/relay/internal/providers/codex"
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

// book is where the providers keep what the person typed into them.
func (b *Backend) book() prompts.Book {
	return prompts.Book{Home: b.Home, CodexHome: os.Getenv("CODEX_HOME")}
}

// History lists what the person typed into a provider before, newest first:
// in its own terminal and in Relay alike, from the provider's own history
// file. Claude Code and Antigravity keep it by folder, and Codex keeps one.
func (p *Providers) History(ctx context.Context, workspace, session, provider string) ([]string, error) {
	if session != "" {
		stored, err := p.Backend.Store.Session(ctx, session)
		if err != nil {
			return nil, err
		}
		provider = stored.Provider
	}
	dir, err := p.Backend.composerRoot(ctx, workspace, session)
	if err != nil {
		return nil, err
	}
	return p.Backend.book().Read(provider, dir, 300)
}

// Conversations lists what the person had with a provider before in a
// workspace's folder, newest first, from the provider's own records: the
// conversations its own /resume would list, whether they were had in its
// terminal or in Relay. One of them is carried on by starting a session
// with its ID.
func (p *Providers) Conversations(ctx context.Context, workspace, provider string) ([]chat.Earlier, error) {
	dir, err := p.Backend.composerRoot(ctx, workspace, "")
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	const most = 40
	switch provider {
	case claude.Provider:
		return claude.Earlier(p.Backend.Home, dir, most)
	case codex.Provider:
		executable, err := p.Backend.Launcher.Executable("codex")
		if err != nil {
			return nil, err
		}
		return codex.Earlier(ctx, executable, dir, most)
	case antigravity.Provider:
		executable, err := p.Backend.Launcher.Executable("agy")
		if err != nil {
			return nil, err
		}
		return antigravity.Earlier(ctx, executable, dir, most)
	}
	return nil, errors.New("no provider named " + provider)
}

// remember adds a message the person sent to the provider's own history, so
// that the provider's terminal recalls it as Relay does. A history that
// cannot be written loses nothing the person sent, so it is let go.
func (b *Backend) remember(ctx context.Context, session, text string) {
	stored, err := b.Store.Session(ctx, session)
	if err != nil {
		return
	}
	dir, err := b.composerRoot(ctx, "", session)
	if err != nil {
		return
	}
	conversation, _ := b.Store.Conversation(ctx, session)
	_ = b.book().Add(stored.Provider, dir, conversation, text, time.Now())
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
		if ref.Path == "" || ref.Kind == "copy" {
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
