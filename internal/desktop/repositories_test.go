package desktop

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/AMohamed0/relay/internal/terminal"
)

func gitIn(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=Test", "-c", "user.email=test@example.com", "-c", "commit.gpgsign=false"}, args...)...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func writeIn(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// Two sessions with folders of their own edit the same file. Each sees only
// its own edit, its commits included, and nothing that was already waiting
// in the checkout.
func TestEachWorktreeSessionSeesOnlyItsOwnChanges(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	b, tasks, parent := delegating(t, ctx)
	repos := &Repositories{Backend: b.backend}
	home := b.workspace.Path
	gitIn(t, home, "init", "-q", "-b", "main")
	writeIn(t, home, "parser.go", "package parser\n")
	gitIn(t, home, "add", ".")
	gitIn(t, home, "commit", "-q", "-m", "start")
	// The person's own unsaved edit in the checkout, from before either session.
	writeIn(t, home, "notes.md", "mine\n")

	first, err := tasks.Delegate(ctx, DelegateRequest{Session: parent.ID, Provider: "claude", Task: "Add Parse.", Writes: true})
	if err != nil {
		t.Fatal(err)
	}
	second, err := tasks.Delegate(ctx, DelegateRequest{Session: parent.ID, Provider: "codex", Task: "Add Format.", Writes: true})
	if err != nil {
		t.Fatal(err)
	}
	writeIn(t, first.Worktree, "parser.go", "package parser\n\nfunc Parse() {}\n")
	gitIn(t, first.Worktree, "commit", "-q", "-am", "parse")
	writeIn(t, second.Worktree, "parser.go", "package parser\n\nfunc Format() {}\n\nfunc Tidy() {}\n")

	for _, c := range []struct {
		session Session
		added   int
		line    string
	}{{first, 2, "func Parse() {}"}, {second, 4, "func Tidy() {}"}} {
		got, err := repos.SessionStatus(ctx, c.session.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.Branch != c.session.Branch || len(got.Files) != 1 || got.Files[0] != (ChangedFile{Path: "parser.go", Kind: "modified", Added: c.added}) {
			t.Errorf("%s's changes = %+v, want only its own edit to parser.go", c.session.Title, got)
		}
		// Both have it still to merge, which is what the window warns of.
		if len(got.Pending) != 1 || got.Pending[0] != "parser.go" {
			t.Errorf("%s has %q still to merge, want parser.go", c.session.Title, got.Pending)
		}
		lines, err := repos.SessionDiff(ctx, c.session.ID, "parser.go")
		if err != nil || len(lines) == 0 || lines[len(lines)-1].Text != c.line {
			t.Errorf("%s's diff = %+v, %v; want it to end with %q", c.session.Title, lines, err, c.line)
		}
	}
	// The checkout still shows the person's edit, and neither session's.
	if checkout, err := repos.Status(ctx, b.workspace.ID); err != nil || len(checkout.Files) != 1 || checkout.Files[0].Path != "notes.md" {
		t.Errorf("the checkout's changes = %+v, %v; want only notes.md", checkout, err)
	}
	// A session that works in the checkout has no folder of its own to read.
	if _, err := repos.SessionStatus(ctx, parent.ID); err == nil {
		t.Error("the checkout's own session was given a folder")
	}
}

func TestTheSetupCommandIsOneLineAndKeptPerWorkspace(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	b := newBench(t, ctx)
	workspaces := &Workspaces{Backend: b.backend}
	saved, err := workspaces.SetSetup(ctx, b.workspace.ID, "  cd frontend && npm ci  ")
	if err != nil || saved.Setup != "cd frontend && npm ci" {
		t.Fatalf("saved = %+v, %v", saved, err)
	}
	for _, bad := range []string{"npm ci\nrm -rf ~", "npm ci\x00", string(make([]byte, maxSetup+1))} {
		if _, err := workspaces.SetSetup(ctx, b.workspace.ID, bad); err == nil {
			t.Errorf("SetSetup(%q) was accepted", bad[:min(len(bad), 20)])
		}
	}
	if _, err := workspaces.SetSetup(ctx, "gone", "npm ci"); err == nil {
		t.Error("a workspace that does not exist took a setup command")
	}
	listed, err := workspaces.List(ctx)
	if err != nil || len(listed) != 1 || listed[0].Setup != "cd frontend && npm ci" {
		t.Errorf("listed = %+v, %v", listed, err)
	}
	if cleared, err := workspaces.SetSetup(ctx, b.workspace.ID, ""); err != nil || cleared.Setup != "" {
		t.Errorf("clearing = %+v, %v", cleared, err)
	}
}

// A session started with a folder of its own runs there, on its own branch,
// and leaves the checkout and the person's edits in it alone.
func TestASessionStartedWithItsOwnFolderWorksApart(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	b, _, _ := delegating(t, ctx)
	repos := &Repositories{Backend: b.backend}
	home := b.workspace.Path

	// Without a commit there is nothing to make a folder from, and nothing starts.
	gitIn(t, home, "init", "-q", "-b", "main")
	if _, err := b.sessions.Start(ctx, StartRequest{Workspace: b.workspace.ID, Provider: "claude", Title: "Too early", Mode: "manual", OwnFolder: true}); err == nil {
		t.Fatal("a session got a folder of its own in a repository with no commit")
	}
	writeIn(t, home, "parser.go", "package parser\n")
	gitIn(t, home, "add", ".")
	gitIn(t, home, "commit", "-q", "-m", "start")
	writeIn(t, home, "notes.md", "mine\n")

	one, err := b.sessions.Start(ctx, StartRequest{Workspace: b.workspace.ID, Provider: "claude", Title: "Fix the flaky PR test!", Mode: "manual", OwnFolder: true})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(one.Branch, "relay/fix-the-flaky-pr-test-") || !strings.HasSuffix(one.Worktree, "/"+one.ID) {
		t.Fatalf("the session = %+v, want a folder and branch of its own", one)
	}
	if _, err := os.Stat(filepath.Join(one.Worktree, "parser.go")); err != nil {
		t.Errorf("the folder lacks the checkout's files: %v", err)
	}
	if _, err := os.Stat(filepath.Join(one.Worktree, "notes.md")); err == nil {
		t.Error("the person's unsaved edit was copied into the session's folder")
	}
	tree, err := b.backend.Store.SessionWorktree(ctx, one.ID)
	if err != nil || tree.Writer != one.ID || tree.Base == "" {
		t.Errorf("the folder's record = %+v, %v", tree, err)
	}
	// The program runs in the session's folder.
	running := b.running(t, ctx, one.ID)
	if running.Cwd != one.Worktree {
		t.Errorf("the session runs in %s, want %s", running.Cwd, one.Worktree)
	}
	writeIn(t, one.Worktree, "parser.go", "package parser\n\nfunc Parse() {}\n")
	if got, err := repos.SessionStatus(ctx, one.ID); err != nil || len(got.Files) != 1 || got.Files[0].Path != "parser.go" {
		t.Errorf("the session's changes = %+v, %v", got, err)
	}
	if checkout, err := repos.Status(ctx, b.workspace.ID); err != nil || len(checkout.Files) != 1 || checkout.Files[0].Path != "notes.md" {
		t.Errorf("the checkout's changes = %+v, %v; want only the person's edit", checkout, err)
	}
	// Without the choice, a session works in the checkout as before.
	plain, err := b.sessions.Start(ctx, StartRequest{Workspace: b.workspace.ID, Provider: "codex", Title: "Plain", Mode: "read-only"})
	if err != nil {
		t.Fatal(err)
	}
	if plain.Worktree != "" || plain.Branch != "" {
		t.Errorf("a session without its own folder = %+v", plain)
	}
}

func TestBranchNamesAreAlwaysValid(t *testing.T) {
	t.Parallel()
	for title, want := range map[string]string{
		"Fix the flaky PR test!":    "relay/fix-the-flaky-pr-test-a1b2c3",
		"  ":                        "relay/session-a1b2c3",
		"Ünïcode → only":            "relay/n-code-only-a1b2c3",
		"--leading..and//slashes--": "relay/leading-and-slashes-a1b2c3",
		strings.Repeat("long ", 30): "relay/long-long-long-long-long-long-long-long-a1b2c3",
	} {
		if got := branchFor(title, "A1B2C3D4"); got != want {
			t.Errorf("branchFor(%q) = %q, want %q", title, got, want)
		}
	}
}

// running returns a session's live terminal, as the core reports it.
func (b *bench) running(t *testing.T, ctx context.Context, session string) terminal.Terminal {
	t.Helper()
	client, err := terminal.Dial(ctx, b.backend.Socket)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	found, err := client.List(ctx, map[string]string{terminal.LabelSession: session})
	if err != nil || len(found) != 1 {
		t.Fatalf("session %s has terminals %+v, %v; want one", session, found, err)
	}
	return found[0]
}
