package repo

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func BenchmarkSessionGitInspection(b *testing.B) {
	git, err := exec.LookPath("git")
	if err != nil {
		b.Skip("git not installed")
	}
	run := func(dir string, args ...string) string {
		b.Helper()
		cmd := exec.Command(git, append([]string{"-C", dir}, args...)...)
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=Sam", "GIT_AUTHOR_EMAIL=sam@example.com",
			"GIT_COMMITTER_NAME=Sam", "GIT_COMMITTER_EMAIL=sam@example.com",
		)
		out, err := cmd.CombinedOutput()
		if err != nil {
			b.Fatalf("git %v: %v: %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	origin := b.TempDir()
	home := b.TempDir()
	wt := filepath.Join(b.TempDir(), "wt")
	run(origin, "init", "-q", "--bare", "-b", "main")
	run(home, "init", "-q", "-b", "main")
	for i := range 20 {
		name := filepath.Join(home, "file_"+string(rune('a'+i))+".txt")
		if err := os.WriteFile(name, []byte("hello world\nline 2\n"), 0o600); err != nil {
			b.Fatal(err)
		}
	}
	run(home, "add", ".")
	run(home, "commit", "-q", "-m", "initial")
	run(home, "remote", "add", "origin", origin)
	run(home, "push", "-q", "origin", "main")
	base := run(home, "rev-parse", "HEAD")
	run(home, "worktree", "add", "-q", "-b", "relay/bench", wt, base)
	if err := os.WriteFile(filepath.Join(wt, "file_a.txt"), []byte("hello world\nmodified\nline 3\n"), 0o600); err != nil {
		b.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wt, "new_file.txt"), []byte("untracked\nfile\n"), 0o600); err != nil {
		b.Fatal(err)
	}
	reader := Reader{Git: git}
	ctx := context.Background()
	b.Run("Separate", func(b *testing.B) {
		for range b.N {
			if _, err := reader.StatusSince(ctx, wt, base); err != nil {
				b.Fatal(err)
			}
			if _, err := reader.Pending(ctx, wt, base); err != nil {
				b.Fatal(err)
			}
			reader.Behind(ctx, wt)
			if _, err := reader.CommitTime(ctx, wt, base); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("InspectSession", func(b *testing.B) {
		for range b.N {
			if _, err := reader.InspectSession(ctx, wt, base); err != nil {
				b.Fatal(err)
			}
		}
	})
}
