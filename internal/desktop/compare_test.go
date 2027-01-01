package desktop

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/AMohamed0/relay/internal/events"
	"github.com/AMohamed0/relay/internal/models"
	"github.com/AMohamed0/relay/internal/storage"
	"github.com/AMohamed0/relay/internal/terminal"
)

func TestTwoModelsGetOneTaskAndTheOneKeptCarriesOn(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	b, _, _ := delegating(t, ctx)
	home := b.workspace.Path
	gitIn(t, home, "init", "-q", "-b", "main")
	writeIn(t, home, "parser.go", "package parser\n")
	gitIn(t, home, "add", ".")
	gitIn(t, home, "commit", "-q", "-m", "start")

	if _, err := b.sessions.Compare(ctx, CompareRequest{
		StartRequest: StartRequest{Workspace: b.workspace.ID, Provider: "claude", Model: "haiku", Mode: "manual", Title: "Parse numbers", Prompt: "Parse numbers"},
		Other:        CompareSide{Provider: "claude", Model: "haiku", Mode: "manual"},
	}); err == nil {
		t.Fatal("comparing a model with itself was not refused")
	}
	made, err := b.sessions.Compare(ctx, CompareRequest{
		StartRequest: StartRequest{Workspace: b.workspace.ID, Provider: "claude", Model: "haiku", Mode: "manual", Title: "Parse numbers", Prompt: "Parse numbers"},
		Other:        CompareSide{Provider: "codex", Model: "gpt-6.2-sol", Mode: "workspace-write"},
	})
	if err != nil {
		t.Fatal(err)
	}
	c := made.Comparison
	if made.First.ID != c.First || made.Second.ID != c.Second {
		t.Fatalf("the sessions returned are not the ones compared: %+v", made)
	}
	first, err := b.sessions.current(ctx, c.First)
	if err != nil {
		t.Fatal(err)
	}
	second, err := b.sessions.current(ctx, c.Second)
	if err != nil {
		t.Fatal(err)
	}
	head := func(dir string) string {
		out, err := exec.Command("git", "-C", dir, "rev-parse", "HEAD").Output()
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(string(out))
	}
	if first.Worktree == "" || second.Worktree == "" || first.Worktree == second.Worktree {
		t.Fatalf("the two work in %q and %q, want a folder each", first.Worktree, second.Worktree)
	}
	if head(first.Worktree) != head(home) || head(second.Worktree) != head(home) {
		t.Error("the two folders do not start from the same commit of main")
	}
	if !strings.HasPrefix(first.Title, "Parse numbers · ") || first.Title == second.Title {
		t.Errorf("titles %q and %q, want the task with each model", first.Title, second.Title)
	}

	// Each makes its change and finishes its turn.
	writeIn(t, first.Worktree, "parser.go", "package parser\n\nfunc Number() {}\n")
	writeIn(t, second.Worktree, "number.go", "package parser\n\nfunc ParseNumber() {}\n")
	client, err := terminal.Dial(ctx, b.backend.Socket)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	for i, one := range []Session{first, second} {
		if _, err := b.backend.Store.Record(ctx, one.ID, events.Event{Kind: events.TurnEnded, Provider: one.Provider, Session: "conv-" + one.ID, Digest: "d", Result: []string{"I added Number.", "I added ParseNumber."}[i]}, time.Now()); err != nil {
			t.Fatal(err)
		}
		// Not yet: a review waits for both.
		if got, _ := b.sessions.Comparisons(ctx); i == 0 && got[0].Ready {
			t.Fatal("a review was offered before both had finished")
		}
		if err := b.sessions.StartReview(ctx, c.ID, "codex", "gpt-6.3-astra"); i == 0 && err == nil {
			t.Fatal("a review started before both had finished")
		}
		if _, err := client.Kill(ctx, one.Terminal); err != nil {
			t.Fatal(err)
		}
	}
	waitFor(t, "both programs to stop", func() bool {
		return b.backend.bothFinished(ctx, mustComparison(t, ctx, b.backend.Store, c.ID))
	})
	b.backend.compared(ctx, first.ID)
	open, err := b.sessions.Comparisons(ctx)
	if err != nil || len(open) != 1 || !open[0].Ready || open[0].Reviewer != "" || open[0].Note != "" {
		t.Fatalf("after both finished the comparison reads %+v, %v; want it to ask for a reviewer and start none", open, err)
	}
	// Neither Haiku nor Sol reviews: the first other model on the Review list is suggested.
	if len(open[0].Reviewers) == 0 || open[0].Reviewers[0].Provider != "codex" || open[0].Reviewers[0].Model != "gpt-6.3-astra" {
		t.Fatalf("the reviewers offered are %+v, want Codex's Astra first", open[0].Reviewers)
	}
	if err := b.sessions.StartReview(ctx, c.ID, "codex", "gpt-6.2-sol"); err == nil {
		t.Fatal("a model that wrote one of the two was let to review them")
	}
	// Skipping is no more than that: a review can still be had.
	if err := b.sessions.SkipReview(ctx, c.ID, true); err != nil {
		t.Fatal(err)
	}
	if open, _ = b.sessions.Comparisons(ctx); !open[0].Skipped || open[0].Reviewer != "" {
		t.Errorf("after skipping, the comparison reads %+v", open[0])
	}
	if err := b.sessions.StartReview(ctx, c.ID, "codex", "gpt-6.3-astra"); err != nil {
		t.Fatal(err)
	}
	if err := b.sessions.StartReview(ctx, c.ID, "codex", "gpt-6.3-astra"); err == nil {
		t.Error("a second review was started")
	}
	open, err = b.sessions.Comparisons(ctx)
	if err != nil || len(open) != 1 || open[0].Reviewer == "" || open[0].Skipped {
		t.Fatalf("once asked for, the comparison reads %+v, %v; want a reviewer", open, err)
	}
	// A reviewer ended before it answered makes room for another.
	if _, err := b.sessions.End(ctx, open[0].Reviewer); err != nil {
		t.Fatal(err)
	}
	if open, _ = b.sessions.Comparisons(ctx); open[0].Reviewer != "" || !open[0].Ready {
		t.Fatalf("without its reviewer the comparison reads %+v, want it to ask again", open[0])
	}
	if err := b.sessions.SkipReview(ctx, c.ID, true); err != nil {
		t.Fatal(err)
	}
	if open, _ = b.sessions.Comparisons(ctx); !open[0].Skipped {
		t.Error("another review could not be skipped")
	}
	if err := b.sessions.StartReview(ctx, c.ID, "codex", "gpt-6.3-astra"); err != nil {
		t.Fatal(err)
	}
	open, _ = b.sessions.Comparisons(ctx)
	reviewer, err := b.backend.Store.Session(ctx, open[0].Reviewer)
	if err != nil {
		t.Fatal(err)
	}
	if reviewer.Provider != "codex" || reviewer.Model != "gpt-6.3-astra" || reviewer.Mode != "read-only" {
		t.Errorf("the reviewer runs %s %s in %s, want Codex's Astra reading only", reviewer.Provider, reviewer.Model, reviewer.Mode)
	}
	for _, want := range []string{"Parse numbers", "<message-A>\nI added Number.\n", "changes of side A", "+func Number() {}", "<message-B>\nI added ParseNumber.\n", "changes of side B", "+func ParseNumber() {}", "where they differ", "Pick: A"} {
		if !strings.Contains(reviewer.Prompt, want) {
			t.Errorf("the review brief lacks %q:\n%s", want, reviewer.Prompt)
		}
	}
	for _, model := range []string{"haiku", "sol"} {
		if strings.Contains(strings.ToLower(reviewer.Prompt), model) {
			t.Errorf("the review brief names %s, which could sway the reviewer", model)
		}
	}

	if _, err := b.backend.Store.Record(ctx, reviewer.ID, events.Event{Kind: events.TurnEnded, Provider: "codex", Session: "conv-review", Digest: "d",
		Result: "B adds a function for the task alone; A changes the existing file.\n\n**Pick: B**"}, time.Now()); err != nil {
		t.Fatal(err)
	}
	open, _ = b.sessions.Comparisons(ctx)
	if open[0].Pick != second.ID || strings.Contains(open[0].Verdict, "Pick") || !strings.HasPrefix(open[0].Verdict, "B adds") {
		t.Errorf("the reviewer's answer reads pick %q, verdict %q; want B and its reasons alone", open[0].Pick, open[0].Verdict)
	}

	if err := b.sessions.Keep(ctx, c.ID, second.ID); err != nil {
		t.Fatal(err)
	}
	if err := b.sessions.Keep(ctx, c.ID, first.ID); err == nil {
		t.Error("a settled comparison was settled again")
	}
	if open, _ := b.sessions.Comparisons(ctx); len(open) != 0 {
		t.Errorf("a settled comparison is still open: %+v", open)
	}
	if _, err := os.Stat(first.Worktree); !os.IsNotExist(err) {
		t.Errorf("the other's folder is still there: %v", err)
	}
	if _, err := os.Stat(second.Worktree); err != nil {
		t.Errorf("the kept session's folder went: %v", err)
	}
	for id, wantEnded := range map[string]bool{first.ID: true, reviewer.ID: true, second.ID: false} {
		if n, err := b.backend.Store.Session(ctx, id); err != nil || n.Ended.IsZero() == wantEnded {
			t.Errorf("session %s ended %v, want %v (%v)", id, !n.Ended.IsZero(), wantEnded, err)
		}
	}
}

func TestAComparisonOfTheSuggestedReviewersLeavesThePickToThePerson(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	b, _, _ := delegating(t, ctx)
	if err := b.backend.Store.SetModels(ctx, models.List{Provider: "codex", Version: "1", Default: "gpt-6.3-astra", Read: time.Now(),
		Models: []models.Model{{ID: "gpt-6.3-astra", Label: "GPT-6.3 Astra"}, {ID: "gpt-6.2-sol", Label: "GPT-6.2 Sol"}, {ID: "gpt-5", Label: "GPT-5", Older: true}}}); err != nil {
		t.Fatal(err)
	}
	// Claude Code's default could be any Claude model, and Astra is the other suggested one.
	made, err := b.sessions.Compare(ctx, CompareRequest{
		StartRequest: StartRequest{Workspace: b.workspace.ID, Provider: "claude", Mode: "manual", Title: "Parse numbers", Prompt: "Parse numbers"},
		Other:        CompareSide{Provider: "codex", Mode: "workspace-write"},
	})
	if err != nil {
		t.Fatal(err)
	}
	all, why := b.backend.reviewers(ctx, mustComparison(t, ctx, b.backend.Store, made.Comparison.ID))
	if why == "" || len(all) != 1 || all[0].Name != "GPT-6.2 Sol" {
		t.Errorf("the reviewers offered are %+v (%q); want Sol alone, and why none is suggested", all, why)
	}
	for _, id := range []string{made.First.ID, made.Second.ID} {
		if _, err := b.sessions.End(ctx, id); err != nil {
			t.Fatal(err)
		}
		gone(t, ctx, id, b.backend.Socket)
	}
}

// A folder that is no Git repository is compared in from private copies, and
// gets the change that is kept.
func TestAProjectWithoutGitIsComparedFromACopy(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	b, _, _ := delegating(t, ctx)
	home := b.workspace.Path
	writeIn(t, home, "notes.md", "one\n")
	writeIn(t, home, "mine.md", "mine\n")
	writeIn(t, home, ".env", "KEY=1\n")
	made, err := b.sessions.Compare(ctx, CompareRequest{
		StartRequest: StartRequest{Workspace: b.workspace.ID, Provider: "claude", Model: "haiku", Mode: "manual", Title: "Tidy the notes", Prompt: "Tidy the notes"},
		Other:        CompareSide{Provider: "codex", Model: "gpt-6.2-sol", Mode: "workspace-write"},
	})
	if err != nil {
		t.Fatal(err)
	}
	first, second := made.First, made.Second
	if !first.Copied || !second.Copied || first.Worktree == second.Worktree || first.Worktree == home {
		t.Fatalf("the two work in %+v and %+v, want a copy each", first.Worktree, second.Worktree)
	}
	read := func(dir, name string) string {
		text, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			return err.Error()
		}
		return string(text)
	}
	if read(first.Worktree, ".env") != "KEY=1\n" || read(second.Worktree, "notes.md") != "one\n" {
		t.Error("the copies lack files of the project")
	}
	writeIn(t, first.Worktree, "notes.md", "one, tidied\n")
	writeIn(t, second.Worktree, "notes.md", "first\n")
	writeIn(t, second.Worktree, "index.md", "index\n")
	if read(home, "notes.md") != "one\n" {
		t.Fatal("the project changed before anything was kept")
	}
	brief, err := b.backend.reviewBrief(ctx, mustComparison(t, ctx, b.backend.Store, made.Comparison.ID))
	if err != nil || !strings.Contains(brief, "+one, tidied") || !strings.Contains(brief, "+first") || !strings.Contains(brief, "+index") {
		t.Errorf("the review brief lacks a side's change (%v):\n%s", err, brief)
	}
	if err := b.sessions.PutChanges(ctx, second.ID); err == nil {
		t.Error("a side was put into the project without being kept")
	}

	// An edit of the person's in the same file keeps everything as it is.
	writeIn(t, home, "notes.md", "my own\n")
	if err := b.sessions.Keep(ctx, made.Comparison.ID, second.ID); err == nil || !strings.Contains(err.Error(), "notes.md") {
		t.Fatalf("keeping over an edit says %v, want it refused for notes.md", err)
	}
	if open, _ := b.sessions.Comparisons(ctx); len(open) != 1 || read(home, "notes.md") != "my own\n" || read(home, "index.md") == "index\n" {
		t.Error("a refused keep settled the comparison or changed the project")
	}
	writeIn(t, home, "notes.md", "one\n")
	writeIn(t, home, "mine.md", "still mine\n")
	if err := b.sessions.Keep(ctx, made.Comparison.ID, second.ID); err != nil {
		t.Fatal(err)
	}
	if read(home, "notes.md") != "first\n" || read(home, "index.md") != "index\n" || read(home, "mine.md") != "still mine\n" {
		t.Errorf("the project reads %q, %q and %q", read(home, "notes.md"), read(home, "index.md"), read(home, "mine.md"))
	}
	if _, err := os.Stat(filepath.Join(home, ".git")); !os.IsNotExist(err) {
		t.Errorf("the project became a repository: %v", err)
	}
	if _, err := os.Stat(first.Worktree); !os.IsNotExist(err) {
		t.Errorf("the copy that was not kept is still there: %v", err)
	}

	// What the kept session does next waits for the person, also in its fork.
	repos := &Repositories{Backend: b.backend}
	writeIn(t, second.Worktree, "later.md", "later\n")
	state, err := repos.SessionStatus(ctx, second.ID)
	if err != nil || !slices.Equal(state.Waiting, []string{"later.md"}) {
		t.Errorf("%q waits (%v), want later.md", state.Waiting, err)
	}
	if err := b.sessions.RemoveFolder(ctx, second.ID, false); err == nil {
		t.Error("a folder whose program runs was removed")
	}
	if err := b.sessions.PutChanges(ctx, second.ID); err != nil || read(home, "later.md") != "later\n" {
		t.Errorf("putting the later change in says %v", err)
	}
	if state, err := repos.SessionStatus(ctx, second.ID); err != nil || len(state.Waiting) != 0 {
		t.Errorf("%q still waits (%v)", state.Waiting, err)
	}
	if _, err := b.sessions.End(ctx, second.ID); err != nil {
		t.Fatal(err)
	}
	gone(t, ctx, second.ID, b.backend.Socket)
	if err := b.sessions.RemoveFolder(ctx, second.ID, false); err != nil {
		t.Errorf("a folder with nothing left to put in stays: %v", err)
	}
	if left, err := os.ReadDir(filepath.Join(b.backend.Launcher.Support, "copies")); err != nil || len(left) != 0 {
		t.Errorf("the private copy is still there: %v, %v", left, err)
	}
}

func TestTheReviewersPickIsItsLastLineThatPicks(t *testing.T) {
	for answer, want := range map[string]string{
		"A is simpler.\nPick: A":                       "A",
		"Pick: B is what I'd say at first.\n\nPick: a": "A",
		"Both work.\n`Pick: B`":                        "B",
		"I can't choose between them.":                 "",
		"> **Pick:** B":                                "B",
	} {
		if got, _ := verdict(answer); got != want {
			t.Errorf("verdict(%q) = %q, want %q", answer, got, want)
		}
	}
}

func mustComparison(t *testing.T, ctx context.Context, store *storage.Store, id string) storage.Comparison {
	t.Helper()
	c, err := store.Comparison(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func waitFor(t *testing.T, what string, done func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !done() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(50 * time.Millisecond)
	}
}
