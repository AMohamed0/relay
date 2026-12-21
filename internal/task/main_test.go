package task

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func gitAt(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=Test", "-c", "user.email=test@example.com", "-c", "commit.gpgsign=false"}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func commitIn(t *testing.T, dir, message string) string {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "notes.txt"), []byte(message+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitAt(t, dir, "add", ".")
	gitAt(t, dir, "commit", "-q", "-m", message)
	return gitAt(t, dir, "rev-parse", "HEAD")
}

// A new session starts from main as origin has it now, not from the branch
// the checkout happens to be on, and from the main Git last saw when origin
// cannot be reached.
func TestANewSessionStartsFromTheLatestMain(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git is not installed")
	}
	root := t.TempDir()
	origin, checkout, other := filepath.Join(root, "origin.git"), filepath.Join(root, "checkout"), filepath.Join(root, "other")
	gitAt(t, root, "init", "-q", "--bare", "-b", "main", origin)
	gitAt(t, root, "clone", "-q", origin, other)
	commitIn(t, other, "start")
	gitAt(t, other, "push", "-q", "origin", "main")
	gitAt(t, root, "clone", "-q", origin, checkout)

	// The checkout stays on an old feature branch while main moves on.
	gitAt(t, checkout, "switch", "-q", "-c", "feature")
	commitIn(t, checkout, "old feature work")
	latest := commitIn(t, other, "merged meanwhile")
	gitAt(t, other, "push", "-q", "origin", "main")

	if got := MainCommit(ctx, git, checkout); got != latest {
		t.Fatalf("started from %s, want origin's latest main %s", got, latest)
	}
	if branch := gitAt(t, checkout, "branch", "--show-current"); branch != "feature" {
		t.Errorf("the checkout moved to %q", branch)
	}
	if local := gitAt(t, checkout, "rev-parse", "main"); local == latest {
		t.Error("the checkout's own main branch was moved")
	}

	// Offline, the main Git already has is used.
	gitAt(t, checkout, "remote", "set-url", "origin", filepath.Join(root, "gone.git"))
	if got := MainCommit(ctx, git, checkout); got != latest {
		t.Errorf("offline it started from %s, want the main last fetched %s", got, latest)
	}

	// Without a remote, the local main.
	gitAt(t, checkout, "remote", "remove", "origin")
	if got, want := MainCommit(ctx, git, checkout), gitAt(t, checkout, "rev-parse", "main"); got != want {
		t.Errorf("without a remote it started from %s, want the local main %s", got, want)
	}

	// Without any main branch, the folder starts from what is checked out.
	gitAt(t, checkout, "branch", "-q", "-D", "main")
	if got := MainCommit(ctx, git, checkout); got != "" {
		t.Errorf("with no main branch it named %s, want the checkout's own commit", got)
	}
}
