package desktop

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/AMohamed0/relay/internal/repo"
	"github.com/AMohamed0/relay/internal/storage"
)

// Recap is what a session said last, for the Home page.
type Recap struct {
	Session string `json:"session"`
	// Said is how its latest closing message begins, on one line.
	Said string `json:"said"`
	// SaidMs is when that message arrived, in milliseconds since 1970.
	SaidMs int64 `json:"saidMs"`
}

// Recaps returns what each session that is in the list said last. A session
// that has not finished a turn with a message is left out.
func (s *Sessions) Recaps(ctx context.Context) ([]Recap, error) {
	stored, err := s.Backend.Store.Sessions(ctx)
	if err != nil {
		return nil, err
	}
	out := []Recap{}
	for _, n := range stored {
		if !n.Ended.IsZero() || !n.Archived.IsZero() {
			continue
		}
		said, at, err := s.Backend.Store.LastResult(ctx, n.ID)
		if err != nil {
			return nil, err
		}
		if said = gist(said); said != "" {
			out = append(out, Recap{Session: n.ID, Said: said, SaidMs: at.UnixMilli()})
		}
	}
	return out, nil
}

// gistLength is how many characters of a closing message are shown.
const gistLength = 240

var (
	listMark = regexp.MustCompile(`^(?:[-*+>]|\d+[.)])\s+`)
	link     = regexp.MustCompile(`!?\[([^\]]*)\]\([^)]*\)`)
	marks    = strings.NewReplacer("**", "", "`", "")
)

// gist is how a message begins, as plain words on one line. Its headings and
// code blocks are left out, unless it holds nothing else.
func gist(text string) string {
	var words, headings []string
	fenced := false
	for line := range strings.Lines(text) {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "```") || strings.HasPrefix(line, "~~~") {
			fenced = !fenced
			continue
		}
		if fenced || line == "" || strings.Trim(line, "-*_ ") == "" {
			continue
		}
		heading := strings.TrimLeft(line, "#")
		if heading != line && strings.HasPrefix(heading, " ") {
			headings = append(headings, strings.Fields(heading)...)
			continue
		}
		words = append(words, strings.Fields(listMark.ReplaceAllString(line, ""))...)
	}
	if len(words) == 0 {
		words = headings
	}
	plain := marks.Replace(link.ReplaceAllString(strings.Join(words, " "), "$1"))
	if runes := []rune(plain); len(runes) > gistLength {
		return strings.TrimSpace(string(runes[:gistLength-1])) + "…"
	}
	return plain
}

// Changed is which files changed in a session's folder since a moment.
type Changed struct {
	// Files are their paths in the folder, the latest change first.
	Files []string `json:"files"`
	// Shared means the folder is the workspace's checkout, where other
	// sessions and the person work too.
	Shared bool `json:"shared"`
}

// ChangedSince returns the files of a session's folder that Git counts as
// changed and that were written after a moment, in milliseconds since 1970.
func (r *Repositories) ChangedSince(ctx context.Context, session string, sinceMs int64) (Changed, error) {
	reader, err := r.reader()
	if err != nil {
		return Changed{}, err
	}
	out := Changed{Files: []string{}}
	path, base, err := r.folder(ctx, reader, session)
	if errors.Is(err, storage.ErrNotFound) {
		out.Shared = true
		path, err = r.checkout(ctx, session)
	}
	if err != nil {
		return Changed{}, err
	}
	state, err := reader.StatusSince(ctx, path, base)
	if err != nil {
		return Changed{}, err
	}
	since := time.UnixMilli(sinceMs)
	written := map[string]time.Time{}
	for _, file := range state.Files {
		if at := writtenAt(path, file); at.After(since) {
			written[file.Path] = at
			out.Files = append(out.Files, file.Path)
		}
	}
	slices.SortStableFunc(out.Files, func(a, b string) int { return written[b].Compare(written[a]) })
	return out, nil
}

// checkout is the folder of a session's workspace.
func (r *Repositories) checkout(ctx context.Context, session string) (string, error) {
	n, err := r.Backend.Store.Session(ctx, session)
	if err != nil {
		return "", err
	}
	w, err := r.Backend.Store.Workspace(ctx, n.Workspace)
	return w.Path, err
}

// writtenAt is when a changed file was last written. A deleted file left its
// mark on the folder it was in, or on the nearest one that is still there.
func writtenAt(root string, file repo.File) time.Time {
	path := filepath.Join(root, file.Path)
	for {
		if info, err := os.Lstat(path); err == nil {
			return info.ModTime()
		}
		if path == root || path == filepath.Dir(path) {
			return time.Time{}
		}
		path = filepath.Dir(path)
	}
}
