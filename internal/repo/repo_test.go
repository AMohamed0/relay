package repo

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

// git runs a Git command while a test builds its repository.
func git(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=Test", "-c", "user.email=test@example.com", "-c", "commit.gpgsign=false"}, args...)...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func write(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func reader(t *testing.T) Reader {
	t.Helper()
	path, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git is not installed")
	}
	return Reader{Git: path}
}

func TestStatusNamesTheBranchAndEachChange(t *testing.T) {
	r := reader(t)
	ctx := context.Background()
	dir := t.TempDir()
	if state, err := r.Status(ctx, dir); err != nil || state.Repository {
		t.Fatalf("a plain folder: %+v, %v; want no repository and no error", state, err)
	}
	git(t, dir, "init", "-q", "-b", "main")
	write(t, dir, "new file.txt", "one\ntwo\n")
	// Before the first commit the branch is known and the file is new.
	state, err := r.Status(ctx, dir)
	if err != nil || !state.Repository || state.Branch != "main" || len(state.Files) != 1 || state.Files[0] != (File{Path: "new file.txt", Kind: "untracked", Added: 2}) {
		t.Fatalf("before the first commit: %+v, %v", state, err)
	}
	write(t, dir, "session.go", "package session\n\nfunc Old() {}\n")
	write(t, dir, "gone.go", "package session\n\n// Goes away.\n")
	write(t, dir, "moved.go", "package session\n\n// A file long enough for Git to follow when it is renamed.\nfunc Moved() {}\n")
	git(t, dir, "add", ".")
	git(t, dir, "commit", "-q", "-m", "start")
	if state, err := r.Status(ctx, dir); err != nil || len(state.Files) != 0 {
		t.Fatalf("a clean tree: %+v, %v", state, err)
	}

	git(t, dir, "checkout", "-q", "-b", "feat/usage")
	write(t, dir, "session.go", "package session\n\nfunc New() {}\n\nfunc Also() {}\n")
	if err := os.Remove(filepath.Join(dir, "gone.go")); err != nil {
		t.Fatal(err)
	}
	git(t, dir, "mv", "moved.go", "renamed.go")
	write(t, dir, "added.go", "package session\n\nconst Added = true\n")
	git(t, dir, "add", "added.go")
	write(t, dir, "notes.md", "a\nb\nc")
	state, err = r.Status(ctx, dir)
	if err != nil || state.Branch != "feat/usage" {
		t.Fatalf("state = %+v, %v", state, err)
	}
	got := map[string]File{}
	for _, file := range state.Files {
		got[file.Path] = file
	}
	want := map[string]File{
		"session.go": {Path: "session.go", Kind: "modified", Added: 3, Removed: 1},
		"gone.go":    {Path: "gone.go", Kind: "deleted", Removed: 3},
		"renamed.go": {Path: "renamed.go", Kind: "renamed"},
		"added.go":   {Path: "added.go", Kind: "added", Added: 3},
		"notes.md":   {Path: "notes.md", Kind: "untracked", Added: 3},
	}
	if len(got) != len(want) {
		t.Errorf("files = %+v, want %d of them", state.Files, len(want))
	}
	for path, file := range want {
		if got[path] != file {
			t.Errorf("%s = %+v, want %+v", path, got[path], file)
		}
	}

	git(t, dir, "checkout", "-q", "--detach")
	if state, err := r.Status(ctx, dir); err != nil || state.Branch != "" || !state.Repository {
		t.Errorf("a detached HEAD: %+v, %v; want a repository with no branch", state, err)
	}
}

func TestDiffNumbersEachLine(t *testing.T) {
	r := reader(t)
	ctx := context.Background()
	dir := t.TempDir()
	git(t, dir, "init", "-q", "-b", "main")
	write(t, dir, "session.go", "package session\n\nfunc Old() {}\n")
	git(t, dir, "add", ".")
	git(t, dir, "commit", "-q", "-m", "start")
	write(t, dir, "session.go", "package session\n\nfunc New() {}\n")
	write(t, dir, "fresh.txt", "first\nsecond\n")

	lines, err := r.Diff(ctx, dir, "session.go")
	if err != nil {
		t.Fatal(err)
	}
	want := []Line{
		{Kind: "hunk", Text: "@@ -1,3 +1,3 @@"},
		{Kind: "context", Old: 1, New: 1, Text: "package session"},
		{Kind: "context", Old: 2, New: 2, Text: ""},
		{Kind: "minus", Old: 3, Text: "func Old() {}"},
		{Kind: "plus", New: 3, Text: "func New() {}"},
	}
	if len(lines) != len(want) {
		t.Fatalf("lines = %+v", lines)
	}
	for i := range want {
		if lines[i] != want[i] {
			t.Errorf("line %d = %+v, want %+v", i, lines[i], want[i])
		}
	}
	// A file Git does not track yet is shown whole.
	fresh, err := r.Diff(ctx, dir, "fresh.txt")
	if err != nil || len(fresh) != 2 || fresh[1] != (Line{Kind: "plus", New: 2, Text: "second"}) {
		t.Errorf("a new file: %+v, %v", fresh, err)
	}
	for _, outside := range []string{"../elsewhere", "/etc/hosts"} {
		if _, err := r.Diff(ctx, dir, outside); err == nil {
			t.Errorf("a diff of %s, outside the folder, was allowed", outside)
		}
	}
}

func TestStatusNamesTheCommitThatIsCheckedOut(t *testing.T) {
	r := reader(t)
	ctx := context.Background()
	dir := t.TempDir()
	git(t, dir, "init", "-q", "-b", "main")
	if state, err := r.Status(ctx, dir); err != nil || state.Revision != "" {
		t.Fatalf("before the first commit: %+v, %v; want no revision", state, err)
	}
	write(t, dir, "session.go", "package session\n")
	git(t, dir, "add", ".")
	git(t, dir, "commit", "-q", "-m", "start")
	first, err := r.Status(ctx, dir)
	if err != nil || len(first.Revision) != 40 {
		t.Fatalf("after the first commit: %+v, %v; want a full commit ID", first, err)
	}
	git(t, dir, "commit", "-q", "--allow-empty", "-m", "next")
	if second, err := r.Status(ctx, dir); err != nil || len(second.Revision) != 40 || second.Revision == first.Revision {
		t.Errorf("after a second commit: %+v, %v; want another commit ID than %s", second, err, first.Revision)
	}
}

func TestAFingerprintChangesWheneverTheContentDoes(t *testing.T) {
	r := reader(t)
	ctx := context.Background()
	dir := t.TempDir()
	if print, err := r.Fingerprint(ctx, dir); err != nil || print != "" {
		t.Fatalf("a plain folder: %q, %v; want no fingerprint and no error", print, err)
	}
	git(t, dir, "init", "-q", "-b", "main")
	write(t, dir, "session.go", "package session\n\nfunc Old() {}\n")
	// read takes a fingerprint and checks that a second reading agrees.
	read := func() string {
		t.Helper()
		print, err := r.Fingerprint(ctx, dir)
		if err != nil || len(print) != 64 {
			t.Fatalf("fingerprint = %q, %v", print, err)
		}
		if again, err := r.Fingerprint(ctx, dir); err != nil || again != print {
			t.Fatalf("a second reading of the same content = %q, %v; want %q", again, err, print)
		}
		return print
	}
	seen := map[string]string{}
	// differs fails when a step left the fingerprint as some earlier step had it.
	differs := func(step string) string {
		t.Helper()
		print := read()
		if earlier, ok := seen[print]; ok {
			t.Errorf("the fingerprint after %s is the one after %s", step, earlier)
		}
		seen[print] = step
		return print
	}
	differs("a new file before the first commit")
	git(t, dir, "add", ".")
	git(t, dir, "commit", "-q", "-m", "start")
	clean := differs("the first commit")

	// An edit that leaves every line count as it was still changes the content.
	write(t, dir, "session.go", "package session\n\nfunc New() {}\n")
	edited := differs("an edit")
	write(t, dir, "session.go", "package session\n\nfunc Nu2() {}\n")
	differs("a second edit of the same line")
	write(t, dir, "session.go", "package session\n\nfunc New() {}\n")
	if back := read(); back != edited {
		t.Errorf("the same content read again = %q, want %q", back, edited)
	}
	write(t, dir, "notes.md", "one\n")
	differs("a file Git does not track")
	write(t, dir, "notes.md", "two\n")
	differs("an edit to that file")
	git(t, dir, "add", ".")
	git(t, dir, "commit", "-q", "-m", "next")
	differs("a commit")
	git(t, dir, "commit", "-q", "--allow-empty", "-m", "empty")
	differs("a commit that changes no file")
	if clean == "" {
		t.Error("a clean tree has no fingerprint")
	}
}

// A folder is looked at as soon as it is opened as a workspace. Its own Git
// settings can name programs for Git to run: a file system monitor that
// "git status" asks, and a converter that "git diff" passes files through.
// Looking runs neither.
func TestLookingAtAFolderRunsNoneOfItsOwnPrograms(t *testing.T) {
	r := reader(t)
	ctx := context.Background()
	dir := t.TempDir()
	ran := filepath.Join(t.TempDir(), "ran")
	script := filepath.Join(t.TempDir(), "program.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\necho \"$0 $*\" >> '"+ran+"'\ncat \"$1\" 2>/dev/null\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	git(t, dir, "init", "-b", "main")
	write(t, dir, ".gitattributes", "*.txt diff=shown\n")
	write(t, dir, "notes.txt", "one\n")
	git(t, dir, "add", ".")
	git(t, dir, "commit", "-m", "start")
	git(t, dir, "config", "core.fsmonitor", script)
	git(t, dir, "config", "diff.shown.textconv", script)
	write(t, dir, "notes.txt", "one\ntwo\n")

	state, err := r.Status(ctx, dir)
	if err != nil || len(state.Files) != 1 || state.Files[0].Added != 1 {
		t.Fatalf("status = %+v, %v; want the one changed file", state, err)
	}
	if lines, err := r.Diff(ctx, dir, "notes.txt"); err != nil || len(lines) == 0 {
		t.Fatalf("diff = %+v, %v; want the change", lines, err)
	}
	if _, err := r.Fingerprint(ctx, dir); err != nil {
		t.Fatal(err)
	}
	if log, err := os.ReadFile(ran); err == nil {
		t.Errorf("looking at the folder ran its own program:\n%s", log)
	}
}

// A new file that is a link is never followed: where it leads may be outside
// the folder. A pipe is never opened: reading it would not end.
func TestANewLinkOrPipeIsNotRead(t *testing.T) {
	r := reader(t)
	ctx := context.Background()
	dir := t.TempDir()
	outside := filepath.Join(t.TempDir(), "private.txt")
	if err := os.WriteFile(outside, []byte("a secret\nof two lines\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	git(t, dir, "init", "-b", "main")
	if err := os.Symlink(outside, filepath.Join(dir, "link.txt")); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(filepath.Join(dir, "pipe"), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		state, err := r.Status(ctx, dir)
		if err != nil {
			t.Error(err)
			return
		}
		for _, file := range state.Files {
			if file.Added != 0 {
				t.Errorf("%s was read: %d lines counted", file.Path, file.Added)
			}
		}
		for _, name := range []string{"link.txt", "pipe"} {
			lines, err := r.Diff(ctx, dir, name)
			if err != nil {
				t.Errorf("%s: %v", name, err)
			}
			for _, line := range lines {
				if strings.Contains(line.Text, "secret") {
					t.Errorf("%s: the diff shows what the link leads to: %q", name, line.Text)
				}
			}
		}
	}()
	select {
	case <-done:
	case <-ctx.Done():
		t.Fatal("looking at a folder with a pipe in it never finished")
	}
}

func TestStatusSinceKeepsCommitsMadeAfterTheStart(t *testing.T) {
	r := reader(t)
	ctx := context.Background()
	dir := t.TempDir()
	git(t, dir, "init", "-q", "-b", "main")
	write(t, dir, "a.go", "package a\n")
	write(t, dir, "b.go", "package b\n")
	git(t, dir, "add", ".")
	git(t, dir, "commit", "-q", "-m", "start")
	start, err := r.Head(ctx, dir)
	if err != nil || !Commit(start) {
		t.Fatalf("head = %q, %v", start, err)
	}
	// One change committed after the start, one only saved, one new.
	write(t, dir, "a.go", "package a\n\nfunc A() {}\n")
	git(t, dir, "commit", "-q", "-am", "work")
	write(t, dir, "b.go", "package b\n\nfunc B() {}\n")
	write(t, dir, "c.go", "package c\n")

	since, err := r.StatusSince(ctx, dir, start)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]File{}
	for _, f := range since.Files {
		got[f.Path] = f
	}
	if len(got) != 3 || got["a.go"].Kind != "modified" || got["a.go"].Added != 2 || got["b.go"].Kind != "modified" || got["c.go"].Kind != "untracked" {
		t.Fatalf("since the start: %+v", since.Files)
	}
	last, err := r.Status(ctx, dir)
	if err != nil || len(last.Files) != 2 {
		t.Fatalf("since the last commit: %+v, %v; want the committed file left out", last.Files, err)
	}
	lines, err := r.DiffSince(ctx, dir, start, "a.go")
	if err != nil || len(lines) == 0 || lines[len(lines)-1] != (Line{Kind: "plus", New: 3, Text: "func A() {}"}) {
		t.Fatalf("diff since the start: %+v, %v", lines, err)
	}
	if base, err := r.MergeBase(ctx, dir, start); err != nil || base != start {
		t.Fatalf("merge base = %q, %v; want %s", base, err, start)
	}
	// Only a full commit ID is passed to Git, never a name, a range or an option.
	for _, bad := range []string{"HEAD", "main", start[:12], "--output=/tmp/x", start + "..HEAD", strings.ToUpper(start)} {
		if _, err := r.StatusSince(ctx, dir, bad); err == nil {
			t.Errorf("StatusSince(%q) was accepted", bad)
		}
		if _, err := r.DiffSince(ctx, dir, bad, "a.go"); err == nil {
			t.Errorf("DiffSince(%q) was accepted", bad)
		}
		if _, err := r.MergeBase(ctx, dir, bad); err == nil {
			t.Errorf("MergeBase(%q) was accepted", bad)
		}
	}
}

// A workspace can be one package of a bigger repository. Its changes are named
// from its own folder, where their diffs are read.
func TestAFolderInsideARepositoryShowsItsOwnChanges(t *testing.T) {
	r, root, ctx := reader(t), t.TempDir(), context.Background()
	git(t, root, "init", "-q", "-b", "main")
	dir := filepath.Join(root, "services", "api")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, dir, "auth.go", "package api\n")
	write(t, root, "other.go", "package other\n")
	git(t, root, "add", ".")
	git(t, root, "commit", "-q", "-m", "start")
	write(t, dir, "auth.go", "package api\n\nfunc A() {}\n")
	write(t, dir, "new.go", "package api\n")
	write(t, root, "other.go", "package other\n\nfunc B() {}\n")

	state, err := r.Status(ctx, dir)
	if err != nil || !slices.Equal(state.Files, []File{{Path: "auth.go", Kind: "modified", Added: 2}, {Path: "new.go", Kind: "untracked", Added: 1}}) {
		t.Fatalf("status = %+v, %v; want the folder's two files, named from it", state.Files, err)
	}
	for _, f := range state.Files {
		if lines, err := r.Diff(ctx, dir, f.Path); err != nil || len(lines) == 0 {
			t.Errorf("%s is listed as changed and its diff is %+v, %v", f.Path, lines, err)
		}
	}
}

// The window is given the start of a long file, and only the name of a huge one.
func TestALongDiffIsCutShort(t *testing.T) {
	r, dir, ctx := reader(t), t.TempDir(), context.Background()
	git(t, dir, "init", "-q", "-b", "main")
	write(t, dir, "long.go", strings.Repeat("call()\n", maxDiff+500))
	write(t, dir, "huge.go", strings.Repeat("call()\n", maxUntracked/7+1))
	for name, want := range map[string]int{"long.go": maxDiff, "huge.go": 1} {
		if shown, err := r.Diff(ctx, dir, name); err != nil || len(shown) != want {
			t.Errorf("%s: %d lines, %v; want %d", name, len(shown), err, want)
		}
	}
}

// What still has to be merged is the folder's own work: not what came in from
// main, nor what main has by now.
func TestPendingLeavesOutWhatMainHas(t *testing.T) {
	t.Parallel()
	ctx, r := context.Background(), reader(t)
	origin, dir := t.TempDir(), t.TempDir()
	git(t, origin, "init", "-q", "-b", "main")
	for _, name := range []string{"own.go", "theirs.go", "squashed.go", "old.go"} {
		write(t, origin, name, "package a\n")
	}
	git(t, origin, "add", ".")
	git(t, origin, "commit", "-q", "-m", "start")
	git(t, dir, "clone", "-q", origin, ".")
	since, err := r.Head(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	expect := func(when string, want ...string) {
		t.Helper()
		if got, err := r.Pending(ctx, dir, since); err != nil || !slices.Equal(got, want) {
			t.Errorf("%s: got %q, %v; want %q", when, got, err, want)
		}
	}
	expect("a fresh folder")

	git(t, dir, "switch", "-q", "-c", "work")
	write(t, dir, "own.go", "package a\n\n// own\n")
	write(t, dir, "squashed.go", "package a\n\n// squashed\n")
	git(t, dir, "commit", "-q", "-am", "work")
	git(t, dir, "mv", "old.go", "new.go")
	write(t, dir, "untracked.go", "package a\n")
	expect("committed, renamed and new files", "new.go", "old.go", "own.go", "squashed.go", "untracked.go")

	// Main takes one of the changes in, as a squash merge does, and changes another file.
	write(t, origin, "squashed.go", "package a\n\n// squashed\n")
	write(t, origin, "theirs.go", "package a\n\n// theirs\n")
	git(t, origin, "commit", "-q", "-am", "main moves on")
	git(t, dir, "fetch", "-q", "origin")
	expect("after a squash merge", "new.go", "old.go", "own.go", "untracked.go")
	git(t, dir, "commit", "-q", "-m", "rename")
	git(t, dir, "merge", "-q", "--no-edit", "origin/main")
	expect("after main was merged in", "new.go", "old.go", "own.go", "untracked.go")
}

func TestInspectSessionMatchesIndividualReads(t *testing.T) {
	t.Parallel()
	ctx, r := context.Background(), reader(t)
	origin, dir := t.TempDir(), t.TempDir()
	git(t, origin, "init", "-q", "-b", "main")
	for _, name := range []string{"own.go", "theirs.go", "old.go"} {
		write(t, origin, name, "package a\n\nfunc Keep() {}\n")
	}
	git(t, origin, "add", ".")
	git(t, origin, "commit", "-q", "-m", "start")
	git(t, dir, "clone", "-q", origin, ".")
	since, err := r.Head(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	git(t, dir, "switch", "-q", "-c", "work")
	write(t, dir, "own.go", "package a\n\nfunc Changed() {}\n")
	git(t, dir, "commit", "-q", "-am", "work")
	git(t, dir, "mv", "old.go", "new.go")
	write(t, dir, "untracked.go", "package a\n")

	// Advance origin/main so Behind > 0 as well.
	write(t, origin, "theirs.go", "package a\n\nfunc Theirs() {}\n")
	git(t, origin, "commit", "-q", "-am", "main moves")
	git(t, dir, "fetch", "-q", "origin")

	verify := func(label string) {
		t.Helper()
		got, err := r.InspectSession(ctx, dir, since)
		if err != nil {
			t.Fatalf("%s: InspectSession: %v", label, err)
		}
		wantState, err := r.StatusSince(ctx, dir, since)
		if err != nil {
			t.Fatalf("%s: StatusSince: %v", label, err)
		}
		wantPending, err := r.Pending(ctx, dir, since)
		if err != nil {
			t.Fatalf("%s: Pending: %v", label, err)
		}
		wantBehind, wantMain, wantBehindOK := r.Behind(ctx, dir)
		wantStarted, startedErr := r.CommitTime(ctx, dir, since)
		if got.State.Repository != wantState.Repository || got.State.Branch != wantState.Branch || got.State.Revision != wantState.Revision || !slices.Equal(got.State.Files, wantState.Files) {
			t.Errorf("%s: State = %+v, want %+v", label, got.State, wantState)
		}
		if !slices.Equal(got.Pending, wantPending) {
			t.Errorf("%s: Pending = %q, want %q", label, got.Pending, wantPending)
		}
		if got.Behind != wantBehind || got.Main != wantMain || got.BehindOK != wantBehindOK {
			t.Errorf("%s: Behind = (%d, %q, %v), want (%d, %q, %v)", label, got.Behind, got.Main, got.BehindOK, wantBehind, wantMain, wantBehindOK)
		}
		if got.StartedOK != (startedErr == nil) || !got.Started.Equal(wantStarted) {
			t.Errorf("%s: Started = (%v, %v), want (%v, %v)", label, got.Started, got.StartedOK, wantStarted, startedErr == nil)
		}
	}
	verify("before merge")
	git(t, dir, "commit", "-q", "-m", "rename")
	git(t, dir, "merge", "-q", "--no-edit", "origin/main")
	verify("after merge")
}
