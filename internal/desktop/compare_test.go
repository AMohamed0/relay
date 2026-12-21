package desktop

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/AMohamed0/relay/internal/events"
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
		if _, err := b.backend.Store.Record(ctx, one.ID, events.Event{Kind: events.TurnEnded, Provider: one.Provider, Session: "conv-" + one.ID, Digest: "d", Result: "Done."}, time.Now()); err != nil {
			t.Fatal(err)
		}
		// Not yet: the review waits for both.
		b.backend.compared(ctx, one.ID)
		if got, _ := b.sessions.Comparisons(ctx); i == 0 && got[0].Reviewer != "" {
			t.Fatal("the review started before both had finished")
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
	if err != nil || len(open) != 1 || open[0].Reviewer == "" {
		t.Fatalf("after both finished the comparison reads %+v, %v; want a reviewer", open, err)
	}
	reviewer, err := b.backend.Store.Session(ctx, open[0].Reviewer)
	if err != nil {
		t.Fatal(err)
	}
	// Neither Haiku nor Sol reviews: the first other model on the Review list does, reading only.
	if reviewer.Provider != "codex" || reviewer.Model != "gpt-6.3-astra" || reviewer.Mode != "read-only" {
		t.Errorf("the reviewer runs %s %s in %s, want Codex's Astra reading only", reviewer.Provider, reviewer.Model, reviewer.Mode)
	}
	for _, want := range []string{"Parse numbers", "Change A", "+func Number() {}", "Change B", "+func ParseNumber() {}", "Pick: A"} {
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

func TestAComparisonOfTheOnlyReviewersHasNoReview(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	b, _, _ := delegating(t, ctx)
	home := b.workspace.Path
	gitIn(t, home, "init", "-q", "-b", "main")
	writeIn(t, home, "parser.go", "package parser\n")
	gitIn(t, home, "add", ".")
	gitIn(t, home, "commit", "-q", "-m", "start")
	// Claude Code's default could be any Claude model, and Astra is the other reviewer.
	made, err := b.sessions.Compare(ctx, CompareRequest{
		StartRequest: StartRequest{Workspace: b.workspace.ID, Provider: "claude", Mode: "manual", Title: "Parse numbers", Prompt: "Parse numbers"},
		Other:        CompareSide{Provider: "codex", Model: "gpt-6.3-astra", Mode: "workspace-write"},
	})
	if err != nil {
		t.Fatal(err)
	}
	c := made.Comparison
	b.backend.startComparisonReview(ctx, mustComparison(t, ctx, b.backend.Store, c.ID))
	open, _ := b.sessions.Comparisons(ctx)
	if len(open) != 1 || open[0].Reviewer != "" || !strings.Contains(open[0].Note, "Pick the one to keep yourself") {
		t.Fatalf("the comparison reads %+v; want no reviewer and a note saying why", open)
	}
	for _, id := range []string{c.First, c.Second} {
		if _, err := b.sessions.End(ctx, id); err != nil {
			t.Fatal(err)
		}
		gone(t, ctx, id, b.backend.Socket)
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
