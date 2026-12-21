package desktop

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/AMohamed0/relay/internal/events"
	"github.com/AMohamed0/relay/internal/storage"
)

func TestWordsAreFoundInWhatEachProviderKeepsOfASession(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	b := newBench(t, ctx)
	t.Setenv("CODEX_HOME", "")
	home, dir := b.home, b.workspace.Path
	now := time.Now()
	write := func(path, content string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// Each provider keeps its conversations its own way, in the person's home.
	claudeFolder := strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			return r
		}
		return '-'
	}, dir)
	write(filepath.Join(home, ".claude", "projects", claudeFolder, "conv-claude.jsonl"), strings.Join([]string{
		`{"type":"user","message":{"role":"user","content":"Why does the parser reject empty input?"}}`,
		`{"type":"user","isMeta":true,"message":{"role":"user","content":"Caveat: the parser note Claude Code adds itself"}}`,
		`{"type":"assistant","message":{"role":"assistant","content":[{"type":"thinking","thinking":"the parser is odd"},{"type":"text","text":"The parser returns early when the buffer is empty, before the tokenizer runs."}]}}`,
		`{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"t1","content":"parser.go:12"}]}}`,
	}, "\n")+"\n")
	write(filepath.Join(home, ".codex", "sessions", "2026", "12", "21", "rollout-2026-12-21T09-00-00-conv-codex.jsonl"), strings.Join([]string{
		`{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"# AGENTS.md instructions about the parser"}]}}`,
		`{"type":"event_msg","payload":{"type":"item_completed","item":{"type":"UserMessage","content":[{"type":"text","text":"Make the lexer faster"}]}}}`,
		`{"type":"event_msg","payload":{"type":"item_completed","item":{"type":"AgentMessage","content":[{"type":"Text","text":"The lexer now reads the parser's buffer once."}]}}}`,
	}, "\n")+"\n")
	for i, n := range []storage.Session{
		{ID: "claude-one", Workspace: b.workspace.ID, Provider: "claude", Title: "Parser", Mode: "manual", Created: now.Add(-3 * time.Hour)},
		{ID: "codex-one", Workspace: b.workspace.ID, Provider: "codex", Title: "Lexer", Mode: "read-only", Created: now.Add(-2 * time.Hour)},
		{ID: "agy-one", Workspace: b.workspace.ID, Provider: "antigravity", Title: "Docs", Mode: "plan", Created: now.Add(-time.Hour)},
		{ID: "gone", Workspace: b.workspace.ID, Provider: "antigravity", Title: "Ended", Mode: "plan", Created: now.Add(-time.Hour)},
	} {
		if err := b.backend.Store.CreateSession(ctx, n); err != nil {
			t.Fatal(err)
		}
		conversation := map[string]string{"claude-one": "conv-claude", "codex-one": "conv-codex", "agy-one": "conv-agy", "gone": "conv-gone"}[n.ID]
		e := events.Event{Kind: events.TurnEnded, Provider: n.Provider, Session: conversation, Turn: "t" + n.ID, Digest: n.ID, Result: []string{"", "", "Wrote a note on how the parser handles comments.", "The parser is done."}[i]}
		if _, err := b.backend.Store.Record(ctx, n.ID, e, now); err != nil {
			t.Fatal(err)
		}
	}
	if err := b.backend.Store.EndSession(ctx, "gone", now); err != nil {
		t.Fatal(err)
	}

	found, err := b.sessions.Find(ctx, "PARSER")
	if err != nil {
		t.Fatal(err)
	}
	got := []string{}
	for _, f := range found {
		got = append(got, f.Session+" "+f.Who+": "+f.Snippet)
	}
	want := []string{
		"agy-one Antigravity: Wrote a note on how the parser handles comments.",
		"codex-one Codex: The lexer now reads the parser's buffer once.",
		"claude-one You: Why does the parser reject empty input?",
		"claude-one Claude Code: The parser returns early when the buffer is empty, before the tokenizer runs.",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("found\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if none, err := b.sessions.Find(ctx, "p"); err != nil || len(none) != 0 {
		t.Errorf("one letter found %+v, %v; want nothing looked for", none, err)
	}
}

func TestSnippetsKeepTheWordsAroundWhatWasFound(t *testing.T) {
	long := strings.Repeat("alpha ", 20) + "the Parser\nbreaks here " + strings.Repeat("omega ", 30)
	got, ok := snippetOf(long, "parser")
	if !ok || !strings.HasPrefix(got, "…") || !strings.HasSuffix(got, "…") || !strings.Contains(got, "the Parser breaks here") || strings.Contains(got, "\n") {
		t.Errorf("snippet = %q, %v", got, ok)
	}
	if _, ok := snippetOf("nothing to see", "parser"); ok {
		t.Error("found what is not there")
	}
}

func TestPinnedAndArchivedSessionsStaySoUntilTheyRunAgain(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	b := newBench(t, ctx)
	n := storage.Session{ID: "parser", Workspace: b.workspace.ID, Provider: "claude", Title: "Parser", Mode: "manual", Created: time.Now()}
	if err := b.backend.Store.CreateSession(ctx, n); err != nil {
		t.Fatal(err)
	}
	if _, err := b.backend.Store.Record(ctx, n.ID, events.Event{Kind: events.SessionStarted, Provider: "claude", Session: "conv-1", Digest: "d"}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if pinned, err := b.sessions.Pin(ctx, n.ID, true); err != nil || pinned.PinnedMs == 0 {
		t.Fatalf("pinning gave %+v, %v", pinned, err)
	}
	if archived, err := b.sessions.Archive(ctx, n.ID, true); err != nil || !archived.Archived || archived.PinnedMs == 0 {
		t.Fatalf("archiving a session that is not running gave %+v, %v; want it archived and still pinned", archived, err)
	}
	// Running again, it is back in the list.
	running, err := b.sessions.Resume(ctx, n.ID)
	if err != nil {
		t.Fatal(err)
	}
	if running.Archived || !running.Live {
		t.Errorf("a resumed session reads %+v; want it running and out of the archive", running)
	}
	if _, err := b.sessions.Archive(ctx, n.ID, true); err == nil || !strings.Contains(err.Error(), "isn't running") {
		t.Errorf("archiving a running session: %v; want it refused", err)
	}
	if unpinned, err := b.sessions.Pin(ctx, n.ID, false); err != nil || unpinned.PinnedMs != 0 {
		t.Errorf("unpinning gave %+v, %v", unpinned, err)
	}
	if _, err := b.sessions.End(ctx, n.ID); err != nil {
		t.Fatal(err)
	}
	gone(t, ctx, n.ID, b.backend.Socket)
}
