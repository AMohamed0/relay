package storage

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/AMohamed0/relay/internal/chat"
)

func TestTheLastMenuReadIsKept(t *testing.T) {
	s, ctx := open(t, filepath.Join(t.TempDir(), "relay.db")), context.Background()
	if menu, err := s.Menu(ctx, "codex"); err != nil || len(menu.Commands) != 0 {
		t.Fatalf("a menu nobody read: %+v, %v", menu, err)
	}
	now := time.UnixMilli(1_800_000_000_000)
	newer := chat.Menu{Provider: "codex", Version: "2", Commands: []chat.SlashCommand{{Name: "theme", Description: "choose a theme"}}, Read: now}
	older := chat.Menu{Provider: "codex", Version: "1", Commands: []chat.SlashCommand{{Name: "old"}}, Read: now.Add(-time.Hour)}
	for _, menu := range []chat.Menu{newer, older, {Provider: "codex", Read: now.Add(time.Hour)}} {
		if err := s.SetMenu(ctx, menu); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.Menu(ctx, "codex")
	if err != nil || got.Version != "2" || len(got.Commands) != 1 || got.Commands[0].Name != "theme" {
		t.Fatalf("got %+v, %v", got, err)
	}
}
