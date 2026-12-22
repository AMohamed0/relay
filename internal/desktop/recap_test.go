package desktop

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/AMohamed0/relay/internal/events"
	"github.com/AMohamed0/relay/internal/storage"
)

func TestAGistIsHowAMessageBeginsInPlainWords(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ name, text, want string }{
		{"plain", "The tests pass.", "The tests pass."},
		{"nothing", " \n\n", ""},
		{"markdown", "## Summary\n\nFixed **both** calls in `attach.go`, see [the test](attach_test.go).\n\n- One lock\n2. No new API\n", "Fixed both calls in attach.go, see the test. One lock No new API"},
		{"code left out", "Run this:\n```sh\ngo test ./...\n```\nThen push.", "Run this: Then push."},
		{"only a heading", "# All done", "All done"},
		{"a rule between", "Done.\n\n---\n\nNext: docs.", "Done. Next: docs."},
		{"names keep their marks", "Renamed __init__.py and #42 is next.", "Renamed __init__.py and #42 is next."},
		{"long", strings.Repeat("é", 300), strings.Repeat("é", gistLength-1) + "…"},
	} {
		if got := gist(c.text); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

func TestRecapsHoldTheLastMessageOfEachListedSession(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	b := newBench(t, ctx)
	store := b.backend.Store
	start := time.UnixMilli(1_700_000_000_000)
	for _, id := range []string{"twice", "silent", "ended", "archived"} {
		if err := store.CreateSession(ctx, storage.Session{ID: id, Workspace: b.workspace.ID, Provider: "claude", Title: id, Mode: "manual", Created: start}); err != nil {
			t.Fatal(err)
		}
	}
	for i, e := range []struct{ session, result string }{
		{"twice", "The first answer."}, {"twice", "The **second** answer."}, {"twice", ""}, {"silent", ""}, {"ended", "Over."}, {"archived", "Put away."},
	} {
		at := start.Add(time.Duration(i) * time.Minute)
		if _, err := store.Record(ctx, e.session, events.Event{Kind: events.TurnEnded, Provider: "claude", Session: "c-" + e.session, Turn: at.String(), Digest: at.String(), Result: e.result}, at); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.EndSession(ctx, "ended", start); err != nil {
		t.Fatal(err)
	}
	if err := store.ArchiveSession(ctx, "archived", start); err != nil {
		t.Fatal(err)
	}
	got, err := b.sessions.Recaps(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := []Recap{{Session: "twice", Said: "The second answer.", SaidMs: start.Add(time.Minute).UnixMilli()}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

// Only what was written after the person left counts, the session's own
// commits included, and a session in the checkout says that it shares it.
func TestChangedSinceListsOnlyWhatWasWrittenAfterwards(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	b, tasks, parent := delegating(t, ctx)
	repos := &Repositories{Backend: b.backend}
	home := b.workspace.Path
	gitIn(t, home, "init", "-q", "-b", "main")
	if err := os.Mkdir(filepath.Join(home, "old"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeIn(t, home, "parser.go", "package parser\n")
	writeIn(t, home, "old/gone.go", "package old\n")
	gitIn(t, home, "add", ".")
	gitIn(t, home, "commit", "-q", "-m", "start")
	worker, err := tasks.Delegate(ctx, DelegateRequest{Session: parent.ID, Provider: "claude", Task: "Add Parse.", Writes: true})
	if err != nil {
		t.Fatal(err)
	}
	left := time.Now().Add(time.Hour).Truncate(time.Second)
	stamp := func(at time.Time, dir string, names ...string) {
		t.Helper()
		for _, name := range names {
			if err := os.Chtimes(filepath.Join(dir, name), at, at); err != nil {
				t.Fatal(err)
			}
		}
	}
	// Written before the person left, then after: one committed, one not, and one deleted.
	tree := worker.Worktree
	writeIn(t, tree, "before.go", "package parser\n")
	writeIn(t, tree, "parser.go", "package parser\n\nfunc Parse() {}\n")
	gitIn(t, tree, "add", ".")
	gitIn(t, tree, "commit", "-q", "-m", "parse")
	writeIn(t, tree, "after.go", "package parser\n")
	if err := os.Remove(filepath.Join(tree, "old", "gone.go")); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(tree, "old")); err != nil {
		t.Fatal(err)
	}
	stamp(left.Add(-time.Minute), tree, "before.go")
	stamp(left.Add(time.Minute), tree, "parser.go")
	stamp(left.Add(2*time.Minute), tree, "after.go")
	stamp(left.Add(3*time.Minute), tree, ".")
	writeIn(t, home, "notes.md", "mine\n")
	stamp(left.Add(time.Minute), home, "notes.md")

	for _, c := range []struct {
		session string
		want    Changed
	}{
		{worker.ID, Changed{Files: []string{"old/gone.go", "after.go", "parser.go"}}},
		{parent.ID, Changed{Files: []string{"notes.md"}, Shared: true}},
	} {
		got, err := repos.ChangedSince(ctx, c.session, left.UnixMilli())
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %+v, want %+v", c.session, got, c.want)
		}
	}
	if got, err := repos.ChangedSince(ctx, worker.ID, left.Add(time.Hour).UnixMilli()); err != nil || len(got.Files) != 0 {
		t.Errorf("later than every write: got %+v, %v", got, err)
	}
}
