package crash

import (
	"encoding/json"
	"io/fs"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// As in the desktop binary, the monitor child stops here.
func TestMain(m *testing.M) {
	if Monitor() {
		return
	}
	os.Exit(m.Run())
}

func TestMonitorCapturesAWorkerPanic(t *testing.T) {
	if support := os.Getenv("RELAY_TEST_CRASH"); support != "" {
		if err := Start(support); err != nil {
			t.Fatal(err)
		}
		go func() { panic("private opening message") }()
		select {}
	}

	dir := t.TempDir()
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestMonitorCapturesAWorkerPanic$")
	cmd.Env = []string{"RELAY_TEST_CRASH=" + dir}
	if out, err := cmd.CombinedOutput(); err == nil || !strings.Contains(string(out), "panic: private opening message") {
		t.Fatalf("the worker failed to panic: %v, %s", err, out)
	}
	// The monitor finishes writing after the crashing process exits.
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if got := Latest(dir); got != nil {
			if got.Kind != "Panic" || strings.Contains(got.Text(), "private") {
				t.Fatalf("report = %q", got.Text())
			}
			return
		}
	}
	t.Fatal("no report from the monitor")
}

func TestScrubOnDiskAndAgainBeforeOpeningAnIssue(t *testing.T) {
	dir := t.TempDir()
	private := []string{
		"sk-ant-private", "sk-proj-private", "AIzaPrivate", "ghp_private", "github_pat_private", "Bearer private",
		"/Users/sam", "pat@example.com", "MY_ENV=private", "write this feature", "func secret() {}",
	}
	trace := "panic: " + strings.Join(private, "\n") + "\n\t/Users/sam/Relay/internal/desktop/sessions.go:172 +0xbeef\n" +
		"\tgithub.com/AMohamed0/relay/internal/app/app.go:210\n\t/Users/sam/internal/desktop/secret.go:42"
	if err := Capture(dir, trace); err != nil {
		t.Fatal(err)
	}
	r := Latest(dir)
	if r == nil || !strings.Contains(r.Text(), "internal/desktop/sessions.go:172\ninternal/app/app.go:210") {
		t.Fatalf("expected scrubbed source locations, got %+v", r)
	}
	path := filepath.Join(dir, r.name)
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("report permissions: %v, %v", info, err)
	}
	assertClean := func(s string) {
		t.Helper()
		for _, secret := range append(private, "secret.go", "+0xbeef") {
			if strings.Contains(s, secret) {
				t.Errorf("report leaked %q", secret)
			}
		}
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	assertClean(string(data))

	// Even an edited report cannot supply arbitrary text to the banner or URL.
	r.Kind, r.Build = private[0], private[2]
	r.Frames = append(r.Frames, private...)
	changed, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, changed, 0o600); err != nil {
		t.Fatal(err)
	}
	r = Latest(dir)
	if r == nil {
		t.Fatal("missing report")
	}
	assertClean(r.Text())
	issue, err := url.Parse(r.IssueURL())
	if err != nil || issue.Scheme != "https" || issue.Host != "github.com" || issue.Path != "/AMohamed0/relay/issues/new" {
		t.Fatalf("unexpected issue target %v, %v", issue, err)
	}
	if issue.Query().Get("body") != r.Text() || issue.Query().Get("title") != "Relay crash" || len(issue.Query()) != 2 {
		t.Error("the issue must contain exactly the reviewed report")
	}
}

func TestDismissOnlyTheReviewedReport(t *testing.T) {
	dir := t.TempDir()
	if Latest(dir) != nil {
		t.Fatal("a clean launch should be quiet")
	}
	if err := Capture(dir, "fatal error: private"); err != nil {
		t.Fatal(err)
	}
	first := Latest(dir)
	if first == nil {
		t.Fatal("missing runtime crash")
	}
	if err := Capture(dir, "panic: private"); err != nil {
		t.Fatal(err)
	}
	if err := first.Dismiss(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "crashes", "report-9999999999999999999-A.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	second := Latest(dir)
	if second == nil || second.Kind != "Panic" {
		t.Fatal("lost another report")
	}
	if err := second.Dismiss(); err != nil || Latest(dir) != nil {
		t.Fatalf("dismissed report still pending: %v", err)
	}
}

func TestReportsStayInApplicationSupport(t *testing.T) {
	dir, outside := t.TempDir(), t.TempDir()
	if err := os.Symlink(outside, filepath.Join(dir, "crashes")); err != nil {
		t.Fatal(err)
	}
	if err := Capture(dir, "panic: private"); err == nil {
		t.Fatal("wrote through a symlink outside Application Support")
	}
}

// A file left off the allowlist drops out of every report without a sign.
func TestEverySourceFileInTheAppCanAppearInAReport(t *testing.T) {
	// None of these is built into the Mac app: some are for other systems,
	// and two only help tests.
	skip := []string{
		"internal/chat/peer_other.go", "internal/desktop/reviews_other.go", "internal/desktop/sound_other.go", "internal/desktop/voice_other.go", "internal/integration/keychain_other.go",
		"internal/session/sessiontest/sessiontest.go", "internal/terminal/coretest/coretest.go",
	}
	root := filepath.Join("..", "..")
	for _, dir := range []string{"cmd/relay-desktop", "internal"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			name, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			name = filepath.ToSlash(name)
			if !slices.Contains(skip, name) && !location.MatchString(name+":1") {
				t.Errorf("%s is missing from the source allowlist in report.go", name)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

func TestListNewestFirstAndRemoveByID(t *testing.T) {
	dir := t.TempDir()
	for _, trace := range []string{"fatal error: one", "panic: two", "fatal error: three"} {
		if err := Capture(dir, trace); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Millisecond)
	}
	reports := List(dir)
	if len(reports) != 3 || !reports[0].When.After(reports[1].When) || !reports[1].When.After(reports[2].When) {
		t.Fatalf("reports not newest first: %d", len(reports))
	}
	if err := Remove(dir, reports[1].ID()); err != nil {
		t.Fatal(err)
	}
	if got := List(dir); len(got) != 2 || got[0].ID() != reports[0].ID() || got[1].ID() != reports[2].ID() {
		t.Fatal("removed the wrong report")
	}
	if err := Remove(dir, "../report-1-A"); err == nil {
		t.Fatal("accepted a path as an ID")
	}
	if err := Remove(dir, "report-9999-NOTHERE"); err != nil {
		t.Fatalf("removing a missing report: %v", err)
	}
	if _, err := os.Stat(reports[0].Path()); err != nil {
		t.Fatal("listed path is not the saved report", err)
	}
}
