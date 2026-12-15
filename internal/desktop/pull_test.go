package desktop

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/AMohamed0/relay/internal/integration"
	"github.com/AMohamed0/relay/internal/session"
	"github.com/AMohamed0/relay/internal/storage"
)

const pullReply = `{"data":{"repository":{"ref":{"associatedPullRequests":{"nodes":[{
  "number":42, "title":"Recover sessions", "isDraft":true, "reviewDecision":"CHANGES_REQUESTED", "mergeable":"CONFLICTING",
  "repository":{"nameWithOwner":"upstream/Relay"},
  "commits":{"nodes":[{"commit":{"statusCheckRollup":{"contexts":{
    "checkRunCountsByState":[{"state":"SUCCESS","count":101},{"state":"IN_PROGRESS","count":1},{"state":"SKIPPED","count":1},{"state":"TIMED_OUT","count":1}],
    "statusContextCountsByState":[{"state":"SUCCESS","count":1},{"state":"ERROR","count":1}],
    "nodes":[{"name":"Build","status":"COMPLETED","conclusion":"SUCCESS","detailsUrl":"https://github.com/upstream/Relay/actions/runs/1"},{"name":"Test","status":"IN_PROGRESS","conclusion":null},{"context":"Deploy","state":"ERROR"}]
  }}}}]}
}]}}}}}`

func TestPullRequestUsesTheCheckoutAndOnlyGhsOwnSignIn(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	workspace, tree := t.TempDir(), t.TempDir()
	db, err := storage.Open(ctx, filepath.Join(dir, "relay.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.CreateWorkspace(ctx, storage.Workspace{ID: "w", Path: workspace}); err != nil {
		t.Fatal(err)
	}
	if err := db.CreateSession(ctx, storage.Session{ID: "parent", Workspace: "w"}); err != nil {
		t.Fatal(err)
	}
	task := storage.Task{ID: "task", Workspace: "w", Worktree: tree, Parent: "parent", Attempt: "try"}
	if err := db.CreateDelegation(ctx, task, storage.Session{ID: "worker", Workspace: "w"}, "feat/worker"); err != nil {
		t.Fatal(err)
	}
	git := func(args ...string) {
		t.Helper()
		if data, err := exec.Command("git", append([]string{"-C", tree}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, data)
		}
	}
	git("init", "-q", "-b", "feat/worker")
	git("remote", "add", "origin", "https://github.com.example.invalid/team/repo.git")
	t.Setenv("GH_TOKEN", "shell")
	t.Setenv("GITHUB_TOKEN", "shell")
	t.Setenv("GH_HOST", "example.invalid")
	t.Setenv("ANTHROPIC_API_KEY", "private")
	gh := filepath.Join(dir, "gh")
	script := `#!/bin/sh
set -eu
[ "$*" = "api graphql --hostname github.com --method POST --input -" ]
[ -z "${GH_TOKEN-}${GITHUB_TOKEN-}${GH_HOST-}${ANTHROPIC_API_KEY-}" ]
[ "$GH_PROMPT_DISABLED" = 1 ]
cat > "$0.input"
cat <<'JSON'
` + pullReply + `
JSON
`
	if err := os.WriteFile(gh, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	calls := 0
	find := func(name string) (string, error) {
		if name == "gh" {
			calls++
			return gh, nil
		}
		return exec.LookPath(name)
	}
	prefs := integration.Load(dir, find)
	r := &Repositories{Backend: &Backend{Store: db, Launcher: &session.Launcher{Executable: find}, Preferences: prefs}}
	if r.PullRequest(ctx, "w", "").Pull != nil || r.PullRequest(ctx, "w", "task").Pull != nil || calls != 0 {
		t.Fatal("looked up a PR outside GitHub")
	}
	git("remote", "set-url", "origin", "https://pat:password@"+"github.com/team/repo.git")
	pr := r.PullRequest(ctx, "w", "task").Pull
	if pr == nil || pr.Mergeable != "CONFLICTING" || pr.Title != "Recover sessions" || pr.Number != 42 || !pr.Draft || pr.Review != "CHANGES_REQUESTED" || pr.URL != "https://github.com/upstream/Relay/pull/42" {
		t.Fatalf("PR = %+v", pr)
	}
	if pr.Passing != 102 || pr.Pending != 1 || pr.Failing != 2 || pr.Total != 106 || len(pr.Checks) != 3 ||
		pr.Checks[0].State != "SUCCESS" || pr.Checks[1].State != "IN_PROGRESS" || pr.Checks[2] != (Check{Name: "Deploy", State: "ERROR"}) || pr.Checks[0].URL != "https://github.com/upstream/Relay/actions/runs/1" || pr.Checks[2].URL != "" {
		t.Fatalf("rollup = %+v", pr)
	}
	var request struct {
		Query     string
		Variables struct{ Owner, Name, Ref string }
	}
	data, err := os.ReadFile(gh + ".input")
	if err != nil || json.Unmarshal(data, &request) != nil || strings.Contains(string(data), "password") ||
		request.Query != pullQuery || request.Variables.Owner != "team" || request.Variables.Name != "repo" || request.Variables.Ref != "refs/heads/feat/worker" {
		t.Fatalf("request = %s, %v", data, err)
	}
	if err := prefs.Save(integration.Config{GitHubMode: "off", Provider: "claude"}); err != nil {
		t.Fatal(err)
	}
	if state := r.PullRequest(ctx, "w", "task"); state.Pull != nil || state.Problem != "GitHub lookups are off in Settings" || calls != 1 {
		t.Fatal("looked up a PR after GitHub was turned off")
	}
}

func TestPullRequestSkipsUnavailableOrUnsafeResults(t *testing.T) {
	for _, raw := range []string{
		`{"data":{"repository":{"ref":null}}}`,
		`{"data":{"repository":{"ref":{"associatedPullRequests":{"nodes":[]}}}}}`,
		strings.Replace(pullReply, `{"data":`, `{"errors":[{"message":"denied"}],"data":`, 1),
		strings.Replace(pullReply, "upstream/Relay", "upstream/../../other", 1),
	} {
		var reply pullResponse
		err := json.Unmarshal([]byte(raw), &reply)
		if pull, _ := reply.pull(); err != nil || pull != nil {
			t.Fatalf("expected no PR from %s: %v", raw, err)
		}
	}
}

func TestGitHubOrigin(t *testing.T) {
	for _, remote := range []string{"git@" + "github.com:team/repo.git", "ssh://git@" + "github.com/team/repo", "https://github.com/team/repo/"} {
		if !githubOrigin.MatchString(remote) {
			t.Errorf("missed %s", remote)
		}
	}
	for _, remote := range []string{"https://example.invalid/github.com/team/repo", "https://github.com@" + "other.invalid/team/repo", "https://github.com/team/repo?x", "/tmp/team/repo"} {
		if githubOrigin.MatchString(remote) {
			t.Errorf("accepted %s", remote)
		}
	}
}
