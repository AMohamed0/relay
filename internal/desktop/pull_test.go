package desktop

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/AMohamed0/relay/internal/integration"
	"github.com/AMohamed0/relay/internal/session"
	"github.com/AMohamed0/relay/internal/storage"
)

const pullReply = `{"data":{"repository":{"ref":{"associatedPullRequests":{"nodes":[{
  "number":42, "headRefOid":"current", "title":"Recover sessions", "isDraft":true, "reviewDecision":"CHANGES_REQUESTED", "mergeable":"CONFLICTING",
  "repository":{"nameWithOwner":"upstream/Relay"},
  "commits":{"nodes":[{"commit":{"statusCheckRollup":{"contexts":{
    "pageInfo":{"hasNextPage":true},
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
	// The folder is on a branch the person chose, not the one Relay made for
	// the task, so a pull request found there is only offered.
	if err := db.CreateDelegation(ctx, task, storage.Session{ID: "worker", Workspace: "w"}, "relay/task"); err != nil {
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
	if owner, err := db.PullOwner(ctx, pr.Repo, 42); err != nil || owner != "" {
		t.Fatal("discovery claimed ownership", owner, err)
	}
	if _, err := r.LinkPullRequest(ctx, "w", "task", pr.Repo, 43); err == nil {
		t.Fatal("linked a different PR")
	}
	if linked, err := r.LinkPullRequest(ctx, "w", "task", pr.Repo, 42); err != nil || !linked.Pull.Linked {
		t.Fatal("link failed", err)
	}
	if err := prefs.Save(integration.Config{GitHubMode: "off", Provider: "claude"}); err != nil {
		t.Fatal(err)
	}
	if state := r.PullRequest(ctx, "w", "task"); state.Pull != nil || state.Problem != "GitHub lookups are off in Settings" || calls != 3 {
		t.Fatal("looked up a PR after GitHub was turned off")
	}
}

// A new run for the same commit replaces the old one on GitHub, so a run
// it cancelled, or a failure since run again, is no failing check.
func TestOnlyTheNewestRunOfACheckCounts(t *testing.T) {
	const reply = `{"number":37, "headRefOid":"head", "repository":{"nameWithOwner":"team/repo"},
	  "commits":{"nodes":[{"commit":{"statusCheckRollup":{"contexts":{
	    "pageInfo":{"hasNextPage":false},
	    "checkRunCountsByState":[{"state":"CANCELLED","count":1},{"state":"FAILURE","count":1},{"state":"SUCCESS","count":4}],
	    "nodes":[
	      {"databaseId":10,"name":"Auto-merge","status":"COMPLETED","conclusion":"CANCELLED","checkSuite":{"app":{"slug":"github-actions"},"workflowRun":{"workflow":{"name":"Auto-merge"}}}},
	      {"databaseId":30,"name":"Gate","status":"COMPLETED","conclusion":"SUCCESS","checkSuite":{"app":{"slug":"github-actions"},"workflowRun":{"workflow":{"name":"CI"}}}},
	      {"databaseId":12,"name":"Auto-merge","status":"COMPLETED","conclusion":"SUCCESS","checkSuite":{"app":{"slug":"github-actions"},"workflowRun":{"workflow":{"name":"Auto-merge"}}}},
	      {"databaseId":20,"name":"Gate","status":"COMPLETED","conclusion":"FAILURE","checkSuite":{"app":{"slug":"github-actions"},"workflowRun":{"workflow":{"name":"CI"}}}},
	      {"databaseId":40,"name":"Gate","status":"IN_PROGRESS","conclusion":null,"checkSuite":{"app":{"slug":"github-actions"},"workflowRun":{"workflow":{"name":"Release"}}}},
	      {"databaseId":5,"name":"CodeQL","status":"COMPLETED","conclusion":"SUCCESS","checkSuite":{"app":{"slug":"github-advanced-security"},"workflowRun":null}},
	      {"context":"Deploy","state":"FAILURE"}
	    ]
	  }}}}]}}`
	var pull openPull
	if err := json.Unmarshal([]byte(reply), &pull); err != nil {
		t.Fatal(err)
	}
	pr, _ := pull.toPull()
	want := []Check{{Name: "Auto-merge", State: "SUCCESS"}, {Name: "Gate", State: "SUCCESS"}, {Name: "Gate", State: "IN_PROGRESS"}, {Name: "CodeQL", State: "SUCCESS"}, {Name: "Deploy", State: "FAILURE"}}
	if pr.Passing != 3 || pr.Pending != 1 || pr.Failing != 1 || pr.Total != 5 || len(pr.Checks) != len(want) {
		t.Fatalf("rollup = %+v", pr)
	}
	for i, c := range want {
		if pr.Checks[i] != c {
			t.Fatalf("check %d = %+v, want %+v", i, pr.Checks[i], c)
		}
	}
}

// A pull request from the branch Relay made for a task can belong to no
// other task, so it is linked when it is found, without asking.
func TestAPullRequestFromATasksOwnBranchLinksItself(t *testing.T) {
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
	for _, one := range []struct{ task, worker, folder, branch string }{{"task", "worker", tree, "relay/task"}, {"other", "worker-2", t.TempDir(), "relay/other"}} {
		if err := db.CreateDelegation(ctx, storage.Task{ID: one.task, Workspace: "w", Worktree: one.folder, Parent: "parent", Attempt: "try-" + one.task}, storage.Session{ID: one.worker, Workspace: "w"}, one.branch); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{{"init", "-q", "-b", "relay/task"}, {"remote", "add", "origin", "https://github.com/team/repo.git"}} {
		if data, err := exec.Command("git", append([]string{"-C", tree}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, data)
		}
	}
	gh := filepath.Join(dir, "gh")
	open := strings.Replace(pullReply, `"number":42,`, `"number":42, "state":"OPEN",`, 1)
	if err := os.WriteFile(gh, []byte("#!/bin/sh\ncat > /dev/null\ncat <<'JSON'\n"+open+"\nJSON\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	find := func(name string) (string, error) {
		if name == "gh" {
			return gh, nil
		}
		return exec.LookPath(name)
	}
	r := &Repositories{Backend: &Backend{Store: db, Launcher: &session.Launcher{Executable: find}, Preferences: integration.Load(dir, find)}}
	pr := r.PullRequest(ctx, "w", "task").Pull
	if pr == nil || !pr.Linked {
		t.Fatalf("the task's own PR = %+v, want it linked", pr)
	}
	if owner, err := db.PullOwner(ctx, pr.Repo, 42); err != nil || owner != "task" {
		t.Errorf("owner = %q, %v; want the task whose branch it is", owner, err)
	}
	// Another task sees whose it is and cannot take it.
	if _, err := r.LinkPullRequest(ctx, "w", "other", pr.Repo, 42); err == nil {
		t.Error("another task took a PR from a branch that is not its own")
	}
	// A session with a folder of its own and no task reads its branch's PR
	// from that folder: one linked to a task stays the task's.
	solo := t.TempDir()
	if err := db.CreateSession(ctx, storage.Session{ID: "solo", Workspace: "w"}); err != nil {
		t.Fatal(err)
	}
	if err := db.CreateWorktree(ctx, storage.Worktree{Path: solo, Workspace: "w", Branch: "relay/solo-abc123", Writer: "solo"}); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init", "-q", "-b", "relay/solo-abc123"}, {"remote", "add", "origin", "https://github.com/team/repo.git"}} {
		if data, err := exec.Command("git", append([]string{"-C", solo}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, data)
		}
	}
	if state := r.SessionPullRequest(ctx, "solo", false); state.Pull == nil || state.Pull.OwnerTask != "task" || state.Pull.Linked {
		t.Errorf("the session's PR = %+v", state)
	}
	// A PR from the folder's own branch that nobody has is linked to the
	// session, and watched from then on.
	own := strings.Replace(open, `"number":42,`, `"number":43,`, 1)
	if err := os.WriteFile(gh, []byte("#!/bin/sh\ncat > /dev/null\ncat <<'JSON'\n"+own+"\nJSON\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	if state := r.SessionPullRequest(ctx, "solo", false); state.Pull == nil || !state.Pull.Linked || state.Pull.Number != 43 {
		t.Errorf("the session's own PR = %+v", state)
	}
	if owner, err := db.PullOwner(ctx, pr.Repo, 43); err != nil || owner != "solo" {
		t.Errorf("owner = %q, %v; want the session whose folder it came from", owner, err)
	}
	if linked, err := db.LinkedPRFor(ctx, "solo"); err != nil || linked.Session != "solo" || linked.Task != "" || linked.State != "OPEN" {
		t.Errorf("linked = %+v, %v", linked, err)
	}
	if state := r.SessionPullRequest(ctx, "parent", false); state.Pull != nil {
		t.Errorf("a session in the checkout read a PR as its own: %+v", state.Pull)
	}
}

// Work often goes on in a folder after its pull request was merged or closed.
// An open one from the same branch, new or reopened, is found when the person
// refreshes and when the folders are swept. Only looking at the session asks
// GitHub nothing.
func TestAnotherPullRequestFromTheSameBranchIsFound(t *testing.T) {
	for name, one := range map[string]struct {
		was    string
		number int
		task   bool
		swept  bool
	}{
		"a new one after a merge":             {was: "MERGED", number: 43},
		"the same one reopened":               {was: "CLOSED", number: 42},
		"a task's new one":                    {was: "MERGED", number: 43, task: true},
		"a task's reopened":                   {was: "CLOSED", number: 42, task: true},
		"a new one, with nobody looking":      {was: "CLOSED", number: 43, swept: true},
		"a reopened one, with nobody looking": {was: "CLOSED", number: 42, swept: true},
	} {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			dir, folder := t.TempDir(), t.TempDir()
			db, err := storage.Open(ctx, filepath.Join(dir, "relay.db"))
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			must(db.CreateWorkspace(ctx, storage.Workspace{ID: "w", Path: t.TempDir()}))
			must(db.CreateSession(ctx, storage.Session{ID: "solo", Workspace: "w"}))
			linked := storage.LinkedPR{Session: "solo", Workspace: "w", Repo: "upstream/Relay", Number: 42,
				URL: "https://github.com/upstream/Relay/pull/42", Branch: "refs/heads/relay/work", State: one.was, HeadSHA: "old"}
			if one.task {
				must(db.CreateDelegation(ctx, storage.Task{ID: "task", Workspace: "w", Worktree: folder, Parent: "solo", Attempt: "try"}, storage.Session{ID: "worker", Workspace: "w"}, "relay/work"))
				linked.Task, linked.Session = "task", ""
			} else {
				must(db.CreateWorktree(ctx, storage.Worktree{Path: folder, Workspace: "w", Branch: "relay/work", Writer: "solo", Reserved: time.Now()}))
				must(db.SetWorktreeBase(ctx, folder, strings.Repeat("a", 40)))
			}
			for _, args := range [][]string{{"init", "-q", "-b", "relay/work"}, {"remote", "add", "origin", "https://github.com/team/repo.git"}} {
				if data, err := exec.Command("git", append([]string{"-C", folder}, args...)...).CombinedOutput(); err != nil {
					t.Fatalf("%v: %s", err, data)
				}
			}
			_, err = db.LinkPR(ctx, linked)
			must(err)
			gh, asked := filepath.Join(dir, "gh"), filepath.Join(dir, "asked")
			reply := strings.Replace(pullReply, `"number":42,`, fmt.Sprintf(`"number":%d, "state":"OPEN",`, one.number), 1)
			must(os.WriteFile(gh, []byte("#!/bin/sh\ncat > /dev/null\ntouch '"+asked+"'\ncat <<'JSON'\n"+reply+"\nJSON\n"), 0o700))
			find := func(name string) (string, error) {
				if name == "gh" {
					return gh, nil
				}
				return exec.LookPath(name)
			}
			b := &Backend{Store: db, Launcher: &session.Launcher{Executable: find}, Preferences: integration.Load(dir, find)}
			b.PullMonitor = NewPullMonitor(b)
			r := &Repositories{Backend: b}
			look := func(refresh bool) PullState {
				switch {
				case !one.task:
					return r.SessionPullRequest(ctx, "solo", refresh)
				case refresh:
					return r.RefreshPullRequest(ctx, "w", "task")
				}
				return r.PullRequest(ctx, "w", "task")
			}
			if state := look(false); state.Pull == nil || state.Pull.State != one.was {
				t.Fatalf("before a refresh the window shows %+v", state)
			}
			if _, err := os.Stat(asked); err == nil {
				t.Error("GitHub was asked again because the session was looked at")
			}
			if one.swept {
				must(b.PullMonitor.SweepFolders(ctx))
			}
			if state := look(!one.swept); state.Pull == nil || state.Pull.Number != one.number || state.Pull.State != "OPEN" || !state.Pull.Linked {
				t.Errorf("the window shows %+v, want #%d open", state.Pull, one.number)
			}
			if open, err := db.LinkedPRs(ctx, true); err != nil || len(open) != 1 || open[0].Number != one.number {
				t.Errorf("watched: %+v, %v; want #%d", open, err, one.number)
			}
		})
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

func TestGHEnvFallsBackToDefaultConfigWhenXDGHasNoHosts(t *testing.T) {
	home := t.TempDir()
	defaultDir := filepath.Join(home, ".config", "gh")
	if err := os.MkdirAll(defaultDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(defaultDir, "hosts.yml"), []byte("github.com:\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	xdg := filepath.Join(home, "Library", "Application Support")
	env := ghEnv(func(key string) (string, bool) {
		switch key {
		case "HOME":
			return home, true
		case "XDG_CONFIG_HOME":
			return xdg, true
		default:
			return "", false
		}
	})
	want := "GH_CONFIG_DIR=" + defaultDir
	foundGH, foundXDG := false, false
	for _, kv := range env {
		if kv == want {
			foundGH = true
		}
		if strings.HasPrefix(kv, "XDG_CONFIG_HOME=") {
			foundXDG = true
		}
	}
	if !foundGH || foundXDG {
		t.Fatalf("ghEnv = %q, want %q and no XDG_CONFIG_HOME", env, want)
	}
}
