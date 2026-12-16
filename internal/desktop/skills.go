package desktop

import (
	"bufio"
	"context"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/AMohamed0/relay/internal/providers/antigravity"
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
		files := root.FS()
		// Personal skill libraries can use symlinks into a package manager's
		// store. Workspace discovery stays inside the trusted project root.
		if base == p.Backend.Home {
			files = os.DirFS(base)
		}
		switch provider {
		case claude.Provider:
			names = append(names, skillNames(files, ".claude/skills", 1)...)
			if base == p.Backend.Home {
				names = append(names, skillNames(files, ".claude/skills/synced", 2)...)
			}
			entries, _ := fs.ReadDir(files, ".claude/commands")
			for _, entry := range entries {
				if name, ok := strings.CutSuffix(entry.Name(), ".md"); ok && entry.Type().IsRegular() && validSkill(name) {
					names = append(names, name)
				}
			}
		case codex.Provider:
			names = append(names, skillNames(files, ".agents/skills", 3)...)
			if base == p.Backend.Home {
				names = append(names, skillNames(files, ".codex/skills", 3)...)
			}
		case antigravity.Provider:
			paths := []string{".agents/skills"}
			if base == p.Backend.Home {
				paths = append(paths, ".gemini/config/skills", ".gemini/antigravity-cli/skills", ".gemini/skills")
			}
			for _, path := range paths {
				names = append(names, skillNames(files, path, 3)...)
			}
		}
		root.Close()
	}
	slices.Sort(names)
	return slices.Compact(names)
}

func skillNames(root fs.FS, dir string, depth int) []string {
	scanned := 0
	var names []string
	var visit func(string, int)
	visit = func(path string, remaining int) {
		entries, _ := fs.ReadDir(root, path)
		for _, entry := range entries {
			if scanned++; scanned > 3000 {
				return
			}
			if !validSkill(entry.Name()) || (!entry.IsDir() && entry.Type()&fs.ModeSymlink == 0) {
				continue
			}
			sub := filepath.Join(path, entry.Name())
			if info, err := fs.Stat(root, filepath.Join(sub, "SKILL.md")); err == nil && info.Mode().IsRegular() {
				if skillOffered(root, filepath.Join(sub, "SKILL.md")) {
					names = append(names, entry.Name())
				}
				continue
			}
			if remaining > 1 {
				visit(sub, remaining-1)
			}
		}
	}
	visit(dir, depth)
	return names
}

var hiddenSkill = regexp.MustCompile(`(?i)^(disable-slash-command\s*:\s*["']?true|user-invocable\s*:\s*["']?false)(["']?)(\s*(#.*)?$)`)

// Inspect just the bounded metadata header; skill instructions stay with
// the provider and are never returned by this service.
func skillOffered(root fs.FS, path string) bool {
	f, err := root.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	scanner := bufio.NewScanner(io.LimitReader(f, 16<<10))
	if !scanner.Scan() || strings.TrimSpace(scanner.Text()) != "---" {
		return true
	}
	for scanner.Scan() && strings.TrimSpace(scanner.Text()) != "---" {
		if hiddenSkill.MatchString(scanner.Text()) {
			return false
		}
	}
	return true
}

func validSkill(name string) bool {
	return name != "" && !strings.HasPrefix(name, ".") && strings.IndexFunc(name, unicode.IsSpace) < 0 && strings.IndexFunc(name, unicode.IsControl) < 0
}
