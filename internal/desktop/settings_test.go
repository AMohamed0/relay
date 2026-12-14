package desktop

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/AMohamed0/relay/internal/integration"
)

func TestSuggestedTitleReachesTheWindowWithoutOverwritingARename(t *testing.T) {
	ctx := t.Context()
	b := newBench(t, ctx)
	dir := t.TempDir()
	helper := filepath.Join(dir, "helper")
	if err := os.WriteFile(helper, []byte("#!/bin/sh\ncat >/dev/null\necho Improve Session Recovery\n"), 0700); err != nil {
		t.Fatal(err)
	}
	prefs := integration.Load(dir, func(name string) (string, error) { return helper, nil })
	b.backend.Preferences = prefs
	c := prefs.Current()
	c.AutoTitle = true
	if err := prefs.Save(c); err != nil {
		t.Fatal(err)
	}
	s, err := b.sessions.Start(ctx, StartRequest{Workspace: b.workspace.ID, Title: "Opening", Prompt: "Opening", Provider: "claude", Mode: "manual"})
	if err != nil || s.Title != "Opening" {
		t.Fatal("missing immediate title", err)
	}
	b.change(t, "suggested title", func(now Session) bool { return s.ID == now.ID && now.Title == "Improve Session Recovery" })
	if _, err := b.sessions.Rename(ctx, s.ID, "Manual"); err != nil {
		t.Fatal(err)
	}
	b.sessions.suggestTitle(ctx, s.ID, s.Title, "Opening")
	if got, err := b.backend.Store.Session(ctx, s.ID); err != nil || got.Title != "Manual" {
		t.Fatal("stale title overwrote the manual rename", err)
	}
}
