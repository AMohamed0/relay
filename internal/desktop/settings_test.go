package desktop

import (
	"os"
	"path/filepath"
	"strings"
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

func TestTheVersionComesFromTheBundleRelayRunsIn(t *testing.T) {
	dir := t.TempDir()
	program := filepath.Join(dir, "Relay.app", "Contents", "MacOS", "Relay")
	if err := os.MkdirAll(filepath.Dir(program), 0o700); err != nil {
		t.Fatal(err)
	}
	if got := bundleVersion(program); got != "" {
		t.Fatalf("outside a bundle the version is %q", got)
	}
	template, err := os.ReadFile(filepath.Join("..", "..", "build", "Info.plist"))
	if err != nil {
		t.Fatal(err)
	}
	plist := filepath.Join(dir, "Relay.app", "Contents", "Info.plist")
	for stamped, want := range map[string]string{"0.2.0": "0.2.0", "12.0.31": "12.0.31", "__VERSION__": "", "<b>1.0.0</b>": ""} {
		if err := os.WriteFile(plist, []byte(strings.ReplaceAll(string(template), "__VERSION__", stamped)), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := bundleVersion(program); got != want {
			t.Errorf("a bundle stamped %q reads as %q, want %q", stamped, got, want)
		}
	}
}

func TestNewerVersionComparesNumbers(t *testing.T) {
	for _, c := range []struct {
		latest, current string
		want            bool
	}{
		{"1.10.0", "1.9.0", true},
		{"0.3.0", "0.2.9", true},
		{"1.2.3", "1.2.3", false},
		{"1.2.2", "1.2.3", false},
		{"1.2.3", "", false},
		{"2.0.0", "2.0.0-beta", false},
	} {
		if got := newerVersion(c.latest, c.current); got != c.want {
			t.Errorf("newerVersion(%q, %q) = %v", c.latest, c.current, got)
		}
	}
}
