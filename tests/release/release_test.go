// Package release tests scripts/release.sh: version bumps, validation,
// grouped release notes, and stamping versions from tags and git archives.
package release

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const script = "../../scripts/release.sh"

func runScript(t *testing.T, stdin string, env []string, args ...string) (string, string, error) {
	t.Helper()
	cmd := exec.Command("sh", append([]string{script}, args...)...)
	cmd.Stdin = strings.NewReader(stdin)
	if len(env) > 0 {
		cmd.Env = append(os.Environ(), env...)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	return strings.TrimSpace(stdout.String()), strings.TrimSpace(stderr.String()), err
}

func TestNextVersion(t *testing.T) {
	cases := []struct {
		name      string
		lastTag   string
		requested string
		commits   string
		want      string
		wantErr   string
	}{
		{
			name:    "first release defaults to 0.1.0",
			lastTag: "",
			commits: "feat: initial commit\nci: add gate\n",
			want:    "0.1.0",
		},
		{
			name:      "first release honours explicit version",
			lastTag:   "",
			requested: "0.3.0",
			want:      "0.3.0",
		},
		{
			name:    "fix raises patch",
			lastTag: "v0.1.0",
			commits: "docs: tighten README\nfix: keep sidebar clear\n",
			want:    "0.1.1",
		},
		{
			name:    "perf raises patch",
			lastTag: "v0.1.4",
			commits: "perf(terminal): trim redraws\n",
			want:    "0.1.5",
		},
		{
			name:    "feat raises minor and resets patch",
			lastTag: "v0.1.4",
			commits: "fix: small bug\nfeat(handoff): show diff\n",
			want:    "0.2.0",
		},
		{
			name:    "breaking below 1.0 raises minor",
			lastTag: "v0.2.3",
			commits: "refactor(api)!: rename checkpoint field\n",
			want:    "0.3.0",
		},
		{
			name:    "breaking at or above 1.0 raises major",
			lastTag: "v1.2.3",
			commits: "feat!: change hook protocol\nfix: minor fix\n",
			want:    "2.0.0",
		},
		{
			name:    "nothing releasable stops clearly",
			lastTag: "v0.1.0",
			commits: "docs: clarify rules\nci: speed up build\nchore: clean notes\nrefactor: tidy helper\ntest: add case\n",
			wantErr: "Nothing releasable",
		},
		{
			name:      "explicit higher version accepted",
			lastTag:   "v0.1.2",
			requested: "0.2.0",
			want:      "0.2.0",
		},
		{
			name:      "explicit version equal to last tag rejected",
			lastTag:   "v0.1.2",
			requested: "0.1.2",
			wantErr:   "must be higher",
		},
		{
			name:      "explicit version lower than last tag rejected",
			lastTag:   "v0.2.0",
			requested: "0.1.9",
			wantErr:   "must be higher",
		},
		{
			name:      "explicit version with v prefix rejected",
			lastTag:   "v0.1.0",
			requested: "v0.2.0",
			wantErr:   "Invalid version",
		},
		{
			name:      "explicit zero version rejected",
			lastTag:   "",
			requested: "0.0.0",
			wantErr:   "Invalid version",
		},
		{
			name:      "explicit leading zero version rejected",
			lastTag:   "v0.1.0",
			requested: "0.02.0",
			wantErr:   "Invalid version",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			args := []string{"next", tc.lastTag}
			if tc.requested != "" {
				args = append(args, tc.requested)
			}
			got, stderr, err := runScript(t, tc.commits, nil, args...)
			if tc.wantErr != "" {
				if err == nil {
					t.Fatalf("got version %q, want error containing %q", got, tc.wantErr)
				}
				if !strings.Contains(stderr, tc.wantErr) {
					t.Fatalf("stderr = %q, want substring %q", stderr, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v (stderr: %s)", err, stderr)
			}
			if got != tc.want {
				t.Fatalf("version = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestReleaseNotesGrouping(t *testing.T) {
	commits := strings.Join([]string{
		"feat: add checkpoints",
		"fix(ui): align split headings",
		"perf: cache window builds",
		"docs: shorten README",
		"feat(autopilot)!: change default list",
		"ci: add release workflow",
	}, "\n") + "\n"

	got, stderr, err := runScript(t, commits, nil, "notes")
	if err != nil {
		t.Fatalf("notes failed: %v (stderr: %s)", err, stderr)
	}
	want := strings.Join([]string{
		"## Features",
		"",
		"- feat: add checkpoints",
		"- feat(autopilot)!: change default list",
		"",
		"## Fixes",
		"",
		"- fix(ui): align split headings",
		"- perf: cache window builds",
		"",
		"## Other changes",
		"",
		"- docs: shorten README",
		"- ci: add release workflow",
	}, "\n")
	if got != want {
		t.Fatalf("notes =\n%s\n\nwant:\n%s", got, want)
	}
}

func TestReleaseNotesOmitsEmptySections(t *testing.T) {
	got, stderr, err := runScript(t, "fix: patch crash\n", nil, "notes")
	if err != nil {
		t.Fatalf("notes failed: %v (stderr: %s)", err, stderr)
	}
	want := "## Fixes\n\n- fix: patch crash"
	if got != want {
		t.Fatalf("notes =\n%s\n\nwant:\n%s", got, want)
	}
}

func TestAppVersionFromTagAndGitArchive(t *testing.T) {
	repo := t.TempDir()
	git := func(args ...string) []byte {
		t.Helper()
		cmd := exec.Command("git", append([]string{
			"-C", repo,
			"-c", "user.name=Test",
			"-c", "user.email=test@example.com",
			"-c", "commit.gpgsign=false",
		}, args...)...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return out
	}

	git("init", "-q", "-b", "main")
	if err := os.MkdirAll(filepath.Join(repo, "build"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, ".gitattributes"), []byte("build/VERSION export-subst\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "build", "VERSION"), []byte("$Format:%D$\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git("add", ".")
	git("commit", "-q", "-m", "feat: initial")

	// Before any tag exists, app-version falls back to 0.0.0.
	got, stderr, err := runScript(t, "", []string{"VERSION="}, "app-version", repo)
	if err != nil || got != "0.0.0" {
		t.Fatalf("untagged repo: got %q (%v, %s), want 0.0.0", got, err, stderr)
	}

	// Explicit VERSION env var wins.
	got, stderr, err = runScript(t, "", []string{"VERSION=1.2.3"}, "app-version", repo)
	if err != nil || got != "1.2.3" {
		t.Fatalf("explicit VERSION: got %q (%v, %s), want 1.2.3", got, err, stderr)
	}

	// Tagged git checkout reads the tag.
	git("tag", "v0.4.2")
	got, stderr, err = runScript(t, "", []string{"VERSION="}, "app-version", repo)
	if err != nil || got != "0.4.2" {
		t.Fatalf("tagged repo: got %q (%v, %s), want 0.4.2", got, err, stderr)
	}

	// Exported source archive (no .git directory) carries the tag via export-subst.
	archive := git("archive", "--format=tar", "v0.4.2")
	exported := t.TempDir()
	untar := exec.Command("tar", "-xf", "-", "-C", exported)
	untar.Stdin = bytes.NewReader(archive)
	if out, err := untar.CombinedOutput(); err != nil {
		t.Fatalf("tar extract: %v\n%s", err, out)
	}
	got, stderr, err = runScript(t, "", []string{"VERSION="}, "app-version", exported)
	if err != nil || got != "0.4.2" {
		t.Fatalf("git archive without .git: got %q (%v, %s), want 0.4.2", got, err, stderr)
	}
}
