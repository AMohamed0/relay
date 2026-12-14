package release

import (
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// "make release" builds on this machine, has the workflow draft the release,
// then attaches the app and publishes. Git and shasum are real here. GitHub,
// the build and the Mac-only tools are stand-ins.
func TestReleaseBuildsHereAndPublishesOnlyTheWorkflowsDraft(t *testing.T) {
	dir := t.TempDir()
	repo, stubs := filepath.Join(dir, "repo"), filepath.Join(dir, "stubs")
	for _, d := range []string{filepath.Join(repo, "scripts"), stubs, filepath.Join(dir, "uploaded")} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	write := func(path, content string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(content), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"release.sh", "trigger-release.sh"} {
		data, err := os.ReadFile(filepath.Join("..", "..", "scripts", name))
		if err != nil {
			t.Fatal(err)
		}
		write(filepath.Join(repo, "scripts", name), string(data))
	}
	write(filepath.Join(repo, ".gitignore"), "bin\n")

	real, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	isolated := []string{"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1", "HOME=" + dir}
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command(real, append([]string{"-C", repo, "-c", "user.name=Sam", "-c", "user.email=sam@example.com"}, args...)...)
		cmd.Env = append(os.Environ(), isolated...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-q", "-b", "main")
	git("add", ".")
	git("commit", "-q", "-m", "feat: first")
	git("init", "-q", "--bare", filepath.Join(dir, "origin.git"))
	git("remote", "add", "origin", filepath.Join(dir, "origin.git"))
	git("push", "-q", "origin", "main")
	sha := git("rev-parse", "HEAD")

	stub := func(name, body string) {
		write(filepath.Join(stubs, name), "#!/bin/sh\nset -eu\n"+body)
	}
	stub("uname", `case "$1" in
		-s) echo Darwin ;;
		-m) echo "${ARCH:-arm64}" ;;
		*) exit 1 ;;
	esac`)
	stub("make", `[ "$*" = app ]
		echo "$VERSION" >> "$ROOT/built"
		mkdir -p bin/Relay.app/Contents
		echo "$VERSION" > bin/Relay.app/Contents/Info.plist`)
	stub("plutil", `cat "$4"`)
	stub("codesign", `[ "$1 $2 $3" = "--verify --deep --strict" ]`)
	stub("ditto", `for last; do :; done
		printf bundle > "$last"`)
	stub("sleep", ``)
	// The first "run list" is the run before this release, the second the new one.
	stub("gh", `echo "$*" >> "$ROOT/gh"
		case "$1 $2" in
			"run list") cat "$ROOT/run" 2>/dev/null || echo 0
				echo 7 > "$ROOT/run" ;;
			"workflow run") ;;
			"run watch") [ "$3" = 7 ] ;;
			"release view") cat "$ROOT/target" ;;
			"release upload") shift 3
				cp "$@" "$ROOT/uploaded/" ;;
			"release edit") ;;
			*) exit 1 ;;
		esac`)

	built, calls, target := filepath.Join(dir, "built"), filepath.Join(dir, "gh"), filepath.Join(dir, "target")
	run := func(success bool, extra ...string) string {
		t.Helper()
		for _, stale := range []string{built, calls, filepath.Join(dir, "run")} {
			if err := os.Remove(stale); err != nil && !os.IsNotExist(err) {
				t.Fatal(err)
			}
		}
		cmd := exec.Command("sh", "scripts/trigger-release.sh")
		cmd.Dir = repo
		cmd.Env = append(append([]string{
			"PATH=" + stubs + ":" + filepath.Dir(real) + ":/usr/bin:/bin", "ROOT=" + dir,
		}, isolated...), extra...)
		out, err := cmd.CombinedOutput()
		if (err == nil) != success {
			t.Fatalf("%v: %v\n%s", extra, err, out)
		}
		data, err := os.ReadFile(calls)
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		return string(data)
	}
	absent := func(path string) {
		t.Helper()
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("expected %s to be absent, got %v", path, err)
		}
	}

	// Nothing is built or started from the wrong machine or the wrong tree.
	run(false, "ARCH=x86_64")
	write(filepath.Join(repo, "stray"), "edit")
	run(false)
	if err := os.Remove(filepath.Join(repo, "stray")); err != nil {
		t.Fatal(err)
	}
	git("commit", "-q", "--allow-empty", "-m", "fix: not pushed")
	if calls := run(false); calls != "" {
		t.Fatalf("released a commit main does not have: %s", calls)
	}
	absent(built)
	git("reset", "-q", "--hard", "origin/main")

	// A dry run builds and plans, and stops there.
	write(target, sha)
	if calls := run(true, "DRY_RUN=1"); !strings.Contains(calls, "workflow run release.yml --ref main -f version=0.1.0 -f dry_run=true -f full_checks=false") || strings.Contains(calls, "release ") {
		t.Fatalf("dry run: %s", calls)
	}

	// A draft for another commit is never published.
	write(target, "another")
	if calls := run(false); strings.Contains(calls, "release upload") || strings.Contains(calls, "release edit") {
		t.Fatalf("published a draft for another commit: %s", calls)
	}

	write(target, sha)
	calls2 := run(true, "VERSION=0.3.0")
	const archive = "Relay-v0.3.0-darwin-arm64.zip"
	for _, want := range []string{
		"workflow run release.yml --ref main -f version=0.3.0 -f dry_run=false -f full_checks=false",
		"release upload v0.3.0 ",
		"release edit v0.3.0 --draft=false --latest",
	} {
		if !strings.Contains(calls2, want) {
			t.Errorf("missing %q in:\n%s", want, calls2)
		}
	}
	if got, err := os.ReadFile(built); err != nil || strings.TrimSpace(string(got)) != "0.3.0" {
		t.Fatalf("built version %q, %v", got, err)
	}
	sums, err := os.ReadFile(filepath.Join(dir, "uploaded", "checksums.txt"))
	if want := fmt.Sprintf("%x  %s\n", sha256.Sum256([]byte("bundle")), archive); err != nil || string(sums) != want {
		t.Fatalf("checksums %q, %v, want %q", sums, err, want)
	}
	if got, err := os.ReadFile(filepath.Join(dir, "uploaded", archive)); err != nil || string(got) != "bundle" {
		t.Fatalf("archive %q, %v", got, err)
	}
}
