package desktop

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/AMohamed0/relay/internal/storage"
)

func TestNewSessionSkillsRespectWorkspaceTrust(t *testing.T) {
	ctx := t.Context()
	home, project := t.TempDir(), t.TempDir()
	store, err := storage.Open(ctx, filepath.Join(t.TempDir(), "relay.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.CreateWorkspace(ctx, storage.Workspace{ID: "w", Name: "project", Path: project, Created: time.Now()}); err != nil {
		t.Fatal(err)
	}
	p := Providers{Backend: &Backend{Store: store, Home: home}}
	for _, file := range []string{filepath.Join(home, ".agents/skills/global/SKILL.md"), filepath.Join(project, ".agents/skills/project/SKILL.md"), filepath.Join(project, ".agents/skills/global/SKILL.md"), filepath.Join(project, ".claude/commands/notes.md"), filepath.Join(project, ".claude/skills/find-errors/SKILL.md"), filepath.Join(project, ".agents/skills/empty/readme.md")} {
		if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte("private instructions"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if got := p.Skills(ctx, "w", "codex"); len(got) != 0 {
		t.Fatalf("untrusted skills %v", got)
	}
	if err := store.TrustWorkspace(ctx, "w", time.Now()); err != nil {
		t.Fatal(err)
	}
	for provider, want := range map[string][]string{"claude": {"find-errors", "notes"}, "codex": {"global", "project"}, "unknown": {}} {
		if got := p.Skills(ctx, "w", provider); !slices.Equal(got, want) {
			t.Errorf("%s skills = %v, want %v", provider, got, want)
		}
	}
}
