package desktop

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"

	"github.com/AMohamed0/relay/internal/providers/claude"
	"github.com/AMohamed0/relay/internal/providers/codex"
)

// Skills suggests local command names without starting a provider, executing
// workspace hooks or reading instructions. The live provider decides which
// of these may actually run, including any plugin and account restrictions.
func (p *Providers) Skills(ctx context.Context, workspace, provider string) []string {
	w, err := p.Backend.Store.Workspace(ctx, workspace)
	if err != nil || !w.Trusted {
		return nil
	}
	var names []string
	for _, base := range []string{w.Path, p.Backend.Home} {
		if base == "" {
			continue
		}
		root, err := os.OpenRoot(base)
		if err != nil {
			continue
		}
		switch provider {
		case claude.Provider:
			names = append(names, skillNames(root.FS(), ".claude/skills")...)
			entries, _ := fs.ReadDir(root.FS(), ".claude/commands")
			for _, entry := range entries {
				if name, ok := strings.CutSuffix(entry.Name(), ".md"); ok && entry.Type().IsRegular() && validSkill(name) {
					names = append(names, name)
				}
			}
		case codex.Provider:
			names = append(names, skillNames(root.FS(), ".agents/skills")...)
			if base == p.Backend.Home {
				names = append(names, skillNames(root.FS(), ".codex/skills")...)
			}
		}
		root.Close()
	}
	slices.Sort(names)
	return slices.Compact(names)
}

func skillNames(root fs.FS, dir string) []string {
	entries, _ := fs.ReadDir(root, dir)
	var names []string
	for _, e := range entries {
		if !validSkill(e.Name()) {
			continue
		}
		if info, err := fs.Stat(root, filepath.Join(dir, e.Name(), "SKILL.md")); err == nil && info.Mode().IsRegular() {
			names = append(names, e.Name())
		}
	}
	return names
}

func validSkill(name string) bool {
	return name != "" && !strings.HasPrefix(name, ".") && strings.IndexFunc(name, unicode.IsSpace) < 0 && strings.IndexFunc(name, unicode.IsControl) < 0
}
