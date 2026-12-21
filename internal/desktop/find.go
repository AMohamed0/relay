package desktop

import (
	"cmp"
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/AMohamed0/relay/internal/providers/claude"
	"github.com/AMohamed0/relay/internal/providers/codex"
	"github.com/AMohamed0/relay/internal/storage"
)

// Found is a place in a session's conversation where what was searched for
// was said.
type Found struct {
	Session string `json:"session"`
	// Who said it: "You", or the provider's name.
	Who string `json:"who"`
	// Snippet is the words around it, on one line.
	Snippet string `json:"snippet"`
}

const (
	// foundEach and foundAll bound how many places are given for one
	// session and in all.
	foundEach, foundAll = 3, 60
	// before and after are how many characters a snippet keeps around what
	// was found.
	before, after = 50, 90
)

// Find looks for words in what was said in each session that is not ended,
// the most recent first. A conversation is read where its provider keeps
// it, Claude Code's and Codex's in full, at the moment it is asked for, and
// nothing of it is kept. Where that cannot be read, as for Antigravity, the
// closing message of each turn that Relay keeps is searched instead.
func (s *Sessions) Find(ctx context.Context, query string) ([]Found, error) {
	query = strings.TrimSpace(query)
	if utf8.RuneCountInString(query) < 2 {
		return []Found{}, nil
	}
	wanted := strings.ToLower(query)
	stored, err := s.Backend.Store.Sessions(ctx)
	if err != nil {
		return nil, err
	}
	slices.SortFunc(stored, func(a, b storage.Session) int {
		return cmp.Or(latest(b).Compare(latest(a)), strings.Compare(a.ID, b.ID))
	})
	out := []Found{}
	for _, n := range stored {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if !n.Ended.IsZero() {
			continue
		}
		seen := map[string]bool{}
		name := providerTitle(n.Provider)
		look := func(who, text string) bool {
			if len(seen) >= foundEach || len(out) >= foundAll {
				return false
			}
			snippet, ok := snippetOf(text, wanted)
			if ok && !seen[snippet] {
				seen[snippet] = true
				if who == "you" {
					who = "You"
				} else {
					who = name
				}
				out = append(out, Found{Session: n.ID, Who: who, Snippet: snippet})
			}
			return true
		}
		if !s.readSaid(ctx, n, look) {
			results, err := s.Backend.Store.TurnResults(ctx, n.ID)
			if err != nil {
				return nil, err
			}
			for _, text := range results {
				if !look("reply", text) {
					break
				}
			}
		}
		if len(out) >= foundAll {
			break
		}
	}
	return out, nil
}

// latest is when the person last used a session, or else started it.
func latest(n storage.Session) time.Time {
	if n.Updated.After(n.Created) {
		return n.Updated
	}
	return n.Created
}

// readSaid reads a session's conversations where its provider keeps them,
// and reports whether any could be read.
func (s *Sessions) readSaid(ctx context.Context, n storage.Session, each func(who, text string) bool) bool {
	conversations, err := s.Backend.Store.SessionConversations(ctx, n.ID)
	if err != nil || len(conversations) == 0 {
		return false
	}
	read := false
	for _, conversation := range conversations {
		switch n.Provider {
		case claude.Provider:
			dir, err := s.searchFolder(ctx, n)
			if err == nil {
				err = claude.Said(s.Backend.Home, dir, conversation, each)
			}
			read = read || err == nil
		case codex.Provider:
			err := codex.Said(s.Backend.Home, os.Getenv("CODEX_HOME"), conversation, each)
			read = read || err == nil
		}
	}
	return read
}

// searchFolder is the folder a session's provider ran in, which Claude Code
// files its conversations under: the session's own folder, even once it is
// removed, the folder of the task it was started for, or its workspace's.
func (s *Sessions) searchFolder(ctx context.Context, n storage.Session) (string, error) {
	if tree, err := s.Backend.Store.SessionWorktree(ctx, n.ID); err == nil {
		return tree.Path, nil
	} else if !errors.Is(err, storage.ErrNotFound) {
		return "", err
	}
	task := ""
	if attempt, err := s.Backend.Store.WorkerAttempt(ctx, n.ID); err == nil {
		task = attempt.Task
	}
	return (&Workspaces{Backend: s.Backend}).folder(ctx, n.Workspace, task)
}

// providerTitle is a provider's name as the window shows it.
func providerTitle(id string) string {
	for _, p := range catalogue {
		if p.ID == id {
			return p.Name
		}
	}
	return id
}

// snippetOf finds wanted, already in lower case, in text, and gives the
// words around it on one line. A cut is marked with an ellipsis.
func snippetOf(text, wanted string) (string, bool) {
	lower := strings.ToLower(text)
	at := strings.Index(lower, wanted)
	if at < 0 {
		return "", false
	}
	// Lower case is almost always as long as the text. When it is not,
	// the snippet is taken from the lower case, so the place is right.
	if len(lower) != len(text) {
		text = lower
	}
	start, end := at, at+len(wanted)
	for n := 0; n < before && start > 0; n++ {
		_, size := utf8.DecodeLastRuneInString(text[:start])
		start -= size
	}
	for n := 0; n < after && end < len(text); n++ {
		_, size := utf8.DecodeRuneInString(text[end:])
		end += size
	}
	snippet := strings.Join(strings.Fields(text[start:end]), " ")
	if start > 0 {
		snippet = "…" + snippet
	}
	if end < len(text) {
		snippet += "…"
	}
	return snippet, true
}
