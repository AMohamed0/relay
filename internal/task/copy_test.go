package task

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/AMohamed0/relay/internal/storage"
)

// copied makes a project, takes a copy of it and gives one session a folder.
func copied(t *testing.T, files map[string]string) (Copy, storage.Worktree) {
	t.Helper()
	program, err := exec.LookPath("git")
	if err != nil {
		t.Skip("Git is not installed")
	}
	project := t.TempDir()
	for name, text := range files {
		put(t, project, name, text)
	}
	c := CopyFor(filepath.Join(t.TempDir(), "support"), "w1", program, project)
	return c, folder(t, c, "s1")
}

func folder(t *testing.T, c Copy, name string) storage.Worktree {
	t.Helper()
	commit, err := c.Take(t.Context(), func(int, int64) {})
	if err != nil {
		t.Fatal(err)
	}
	tree := storage.Worktree{Path: filepath.Join(t.TempDir(), name), Branch: "relay/" + name, Base: commit, Copy: c.Dir}
	if _, err := git(t.Context(), c.Git, c.Dir, "worktree", "add", "-b", tree.Branch, tree.Path, commit); err != nil {
		t.Fatal(err)
	}
	return tree
}

func put(t *testing.T, dir, name, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// all is every file of a folder with its text, and where a link points.
func all(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(dir, func(at string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name, _ := filepath.Rel(dir, at)
		if entry.Name() == ".git" {
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if entry.Type()&os.ModeSymlink != 0 {
			out[name], err = os.Readlink(at)
			return err
		}
		if entry.IsDir() {
			return nil
		}
		text, err := os.ReadFile(at)
		out[name] = string(text)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func same(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for name, text := range a {
		if other, ok := b[name]; !ok || other != text {
			return false
		}
	}
	return true
}

func TestACopyHoldsTheProjectAndLeavesItAlone(t *testing.T) {
	program, err := exec.LookPath("git")
	if err != nil {
		t.Skip("Git is not installed")
	}
	project := t.TempDir()
	for name, text := range map[string]string{
		".gitignore": "build/\n", ".gitattributes": "*.txt text eol=crlf filter=missing\n", ".env": "KEY=1\n", "a b.txt": "one\ntwo\r\n", "build/out": "x",
		"node_modules/left/index.js": "x", "inner/main.go": "package inner\n", "inner/.gitignore": "tmp\n", "inner/tmp": "x", "fresh/new.txt": "y", "é/ü.md": "z",
	} {
		put(t, project, name, text)
	}
	if err := os.Symlink("/etc/hosts", filepath.Join(project, "link")); err != nil {
		t.Fatal(err)
	}
	// One project inside has commits, one has none, and the whole has none either.
	for _, args := range [][]string{{"-C", "inner", "init", "-q"}, {"-C", "inner", "add", "."},
		{"-C", "inner", "-c", "user.name=T", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false", "commit", "-qm", "start"}, {"-C", "fresh", "init", "-q"}, {"init", "-q"}} {
		cmd := exec.Command(program, args...)
		cmd.Dir = project
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	before := all(t, project)
	c := CopyFor(filepath.Join(t.TempDir(), "support"), "w1", program, project)
	tree := folder(t, c, "s1")
	want := map[string]string{"link": "/etc/hosts"}
	for _, name := range []string{".gitignore", ".gitattributes", ".env", "a b.txt", "inner/main.go", "inner/.gitignore", "fresh/new.txt", "é/ü.md"} {
		want[name] = before[name]
	}
	if got := all(t, tree.Path); !same(got, want) {
		t.Errorf("the folder holds %q, want %q", got, want)
	}
	if after := all(t, project); !same(before, after) {
		t.Errorf("copying changed the project: %q, was %q", after, before)
	}
	for _, dir := range []string{c.Dir, filepath.Dir(c.Dir)} {
		if info, err := os.Stat(dir); err != nil || info.Mode().Perm() != 0o700 {
			t.Errorf("%s is %v, %v; want it for this account alone", dir, info.Mode(), err)
		}
	}
	// What was deleted and what was added since the last copy counts in the next.
	if err := os.Remove(filepath.Join(project, ".env")); err != nil {
		t.Fatal(err)
	}
	put(t, project, "later.txt", "later")
	second := all(t, folder(t, c, "s2").Path)
	if _, still := second[".env"]; still || second["later.txt"] != "later" {
		t.Errorf("the next copy holds %q", second)
	}
}

func TestACopyOfAnEmptyProjectTakesNewFiles(t *testing.T) {
	c, tree := copied(t, nil)
	put(t, tree.Path, "docs/plan.md", "plan")
	if _, err := c.Put(t.Context(), tree); err != nil {
		t.Fatal(err)
	}
	if got := all(t, c.Project); !same(got, map[string]string{"docs/plan.md": "plan"}) {
		t.Errorf("the project holds %q", got)
	}
}

func TestPutChangesOnlyWhatTheFolderChanged(t *testing.T) {
	c, tree := copied(t, map[string]string{
		".gitignore": "", ".env": "KEY=1", "edit.txt": "old", "run.sh": "echo", "gone/only.txt": "x", "mine.txt": "mine",
		"becomes-folder": "file", "becomes-file/a.txt": "a", "Case.txt": "case", "big.txt": "same",
	})
	private := filepath.Join(c.Project, "edit.txt")
	if err := os.Chmod(private, 0o600); err != nil {
		t.Fatal(err)
	}
	// The session works, commits some of it, and tells Git to ignore .env.
	put(t, tree.Path, "edit.txt", "new")
	put(t, tree.Path, ".gitignore", ".env\n")
	put(t, tree.Path, "fresh/a b.txt", "fresh")
	if err := errors.Join(os.Chmod(filepath.Join(tree.Path, "run.sh"), 0o755), os.RemoveAll(filepath.Join(tree.Path, "gone")),
		os.Remove(filepath.Join(tree.Path, "becomes-folder")), os.RemoveAll(filepath.Join(tree.Path, "becomes-file")),
		os.Rename(filepath.Join(tree.Path, "Case.txt"), filepath.Join(tree.Path, "case.txt"))); err != nil {
		t.Fatal(err)
	}
	put(t, tree.Path, "becomes-folder/in.txt", "in")
	put(t, tree.Path, "becomes-file", "file")
	if _, err := git(t.Context(), c.Git, tree.Path, "-c", "user.name=T", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false", "commit", "-qam", "work"); err != nil {
		t.Fatal(err)
	}
	put(t, tree.Path, "after.txt", "after the commit")
	// Meanwhile the person edits a file the session left alone.
	put(t, c.Project, "mine.txt", "edited by me")

	want := all(t, tree.Path)
	want["mine.txt"] = "edited by me"
	if _, err := c.Put(t.Context(), tree); err != nil {
		t.Fatal(err)
	}
	if got := all(t, c.Project); !same(got, want) {
		t.Errorf("the project holds %q, want %q", got, want)
	}
	if _, err := os.Stat(filepath.Join(c.Project, "gone")); !os.IsNotExist(err) {
		t.Errorf("the emptied folder is still there: %v", err)
	}
	for name, mode := range map[string]os.FileMode{"edit.txt": 0o600, "run.sh": 0o755} {
		if info, err := os.Stat(filepath.Join(c.Project, name)); err != nil || info.Mode().Perm() != mode {
			t.Errorf("%s is %v, %v; want %v", name, info.Mode(), err, mode)
		}
	}
	entries, _ := os.ReadDir(c.Dir)
	if len(entries) != 1 {
		t.Errorf("the copy was left with %v", entries)
	}
	if waiting, err := c.Waiting(t.Context(), tree); err != nil || len(waiting) != 0 {
		t.Errorf("after putting everything in, %q waits (%v)", waiting, err)
	}

	// A fork starts with as much in the project as its source has there.
	fork := storage.Worktree{Path: filepath.Join(t.TempDir(), "s9"), Branch: "relay/s9", Base: tree.Base, Copy: c.Dir}
	if err := os.CopyFS(fork.Path, os.DirFS(tree.Path)); err != nil {
		t.Fatal(err)
	}
	if err := c.Fork(t.Context(), tree, fork); err != nil {
		t.Fatal(err)
	}
	if waiting, err := c.Waiting(t.Context(), fork); err != nil || len(waiting) != 0 {
		t.Errorf("in a fork %q waits (%v), want nothing", waiting, err)
	}

	// Later work goes in the same way, also over what was put in before.
	put(t, tree.Path, "edit.txt", "newer")
	if waiting, err := c.Waiting(t.Context(), tree); err != nil || !slices.Equal(waiting, []string{"edit.txt"}) {
		t.Errorf("%q waits (%v), want edit.txt", waiting, err)
	}
	if done, err := c.Put(t.Context(), tree); err != nil || !slices.Equal(done, []string{"edit.txt"}) {
		t.Errorf("put %q, %v; want edit.txt", done, err)
	}
	if got := all(t, c.Project)["edit.txt"]; got != "newer" {
		t.Errorf("edit.txt reads %q", got)
	}
}

func TestPutOverwritesNoEditOfThePersons(t *testing.T) {
	outside := t.TempDir()
	for name, edit := range map[string]func(t *testing.T, project string){
		"edited":        func(t *testing.T, project string) { put(t, project, "edit.txt", "my edit") },
		"deleted":       func(t *testing.T, project string) { _ = os.Remove(filepath.Join(project, "edit.txt")) },
		"edited, going": func(t *testing.T, project string) { put(t, project, "going.txt", "my edit") },
		"added too":     func(t *testing.T, project string) { put(t, project, "new/added.txt", "mine") },
		"a folder now":  func(t *testing.T, project string) { put(t, project, "new/added.txt/in.txt", "mine") },
		"beyond a link": func(t *testing.T, project string) { _ = os.Symlink(outside, filepath.Join(project, "new")) },
	} {
		t.Run(name, func(t *testing.T) {
			c, tree := copied(t, map[string]string{"edit.txt": "old", "going.txt": "old", "other.txt": "old"})
			put(t, tree.Path, "edit.txt", "new")
			put(t, tree.Path, "other.txt", "new")
			put(t, tree.Path, "new/added.txt", "new")
			if err := os.Remove(filepath.Join(tree.Path, "going.txt")); err != nil {
				t.Fatal(err)
			}
			edit(t, c.Project)
			before := all(t, c.Project)
			_, err := c.Put(t.Context(), tree)
			var edited *EditedError
			if !errors.As(err, &edited) || len(edited.Files) != 1 {
				t.Fatalf("Put says %v, want the one file that was edited", err)
			}
			if after := all(t, c.Project); !same(before, after) {
				t.Errorf("the project changed: %q, was %q", after, before)
			}
			if left, _ := os.ReadDir(outside); len(left) != 0 {
				t.Errorf("something was written outside the project: %v", left)
			}
			// The same change made by hand is no conflict.
			if name == "edited" {
				put(t, c.Project, "edit.txt", "new")
				if _, err := c.Put(t.Context(), tree); err != nil {
					t.Errorf("the same edit in both places is refused: %v", err)
				}
			}
		})
	}
}

func TestACopyGoesWithItsLastFolder(t *testing.T) {
	ctx := context.Background()
	c, first := copied(t, map[string]string{"a.txt": "a"})
	second := folder(t, c, "s2")
	put(t, first.Path, "a.txt", "changed")
	if removed, err := c.Remove(ctx, first, false); err != nil || removed {
		t.Errorf("a folder with changes the project lacks was removed: %v, %v", removed, err)
	}
	if removed, err := c.Remove(ctx, first, true); err != nil || !removed {
		t.Fatalf("discarding says %v, %v", removed, err)
	}
	if left, err := git(ctx, c.Git, c.Dir, "branch", "--list"); err != nil || strings.Contains(left, first.Branch) {
		t.Errorf("the branch of the folder that went is still there: %q, %v", left, err)
	}
	if removed, err := c.Remove(ctx, second, false); err != nil || !removed {
		t.Fatalf("a folder without changes stays: %v, %v", removed, err)
	}
	if _, err := os.Stat(c.Dir); !os.IsNotExist(err) {
		t.Errorf("the copy is still there without a folder: %v", err)
	}
}

func TestAFolderAroundRelaysOwnFilesIsNotCopied(t *testing.T) {
	program, err := exec.LookPath("git")
	if err != nil {
		t.Skip("Git is not installed")
	}
	home := t.TempDir()
	c := CopyFor(filepath.Join(home, "Library", "Relay"), "w1", program, home)
	if _, err := c.Take(t.Context(), func(int, int64) {}); !errors.Is(err, ErrHolds) {
		t.Errorf("copying a folder that holds the copies says %v", err)
	}
}
