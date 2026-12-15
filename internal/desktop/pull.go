package desktop

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"time"

	"github.com/AMohamed0/relay/internal/integration"
)

// PullState is the open PR for a checked-out branch. When there is none, Pull
// is nil and Problem says why in one plain sentence.
type PullState struct {
	Pull    *PullRequest `json:"pull"`
	Problem string       `json:"problem"`
}

// PullRequest is the open PR for a checked-out branch. Counts include checks
// beyond the first hundred shown in the inspector.
type PullRequest struct {
	Number int    `json:"number"`
	Title  string `json:"title"`
	Draft  bool   `json:"draft"`
	Review string `json:"review"`
	// Mergeable is GitHub's view of merging: MERGEABLE, CONFLICTING or UNKNOWN.
	Mergeable string  `json:"mergeable"`
	URL       string  `json:"url"`
	Passing   int     `json:"passing"`
	Pending   int     `json:"pending"`
	Failing   int     `json:"failing"`
	Total     int     `json:"total"`
	Checks    []Check `json:"checks"`
}

// Check covers both Actions check runs and commit statuses. URL is the
// check's own page, when GitHub gives one.
type Check struct {
	Name  string `json:"name"`
	State string `json:"state"`
	URL   string `json:"url"`
}

// Accept only GitHub.com origins. Neither credentials in HTTPS remotes nor
// an arbitrary hostname from a workspace can reach the request.
const originPattern = `(?i)^(?:https://(?:[^/@\s]+@)?github\.com(?::443)?/|git@github\.com:|ssh://git@github\.com(?::22)?/)([a-z0-9-]+)/([a-z0-9_.-]+)/?$`

var githubOrigin = regexp.MustCompile(originPattern)
var githubRepo = regexp.MustCompile(`^[a-zA-Z0-9-]+/\.*[a-zA-Z0-9_-][a-zA-Z0-9_.-]*$`)

// The reasons a PR cannot be shown, in the words the window shows.
const (
	problemOff      = "GitHub lookups are off in Settings"
	problemNoRemote = "This folder has no GitHub remote"
	problemNoPR     = "This branch has no open pull request"
	problemNoAnswer = "GitHub did not answer. Try again"
)

// PullRequest reads only the visible checkout, independently of the local
// file refresh. A missing tool, a sign-in or a network failure is reported
// as a Problem, not as an error.
func (r *Repositories) PullRequest(ctx context.Context, workspace, task string) PullState {
	if r.Backend.Preferences.Current().GitHubMode == "off" {
		return PullState{Problem: problemOff}
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	w, err := r.Backend.Store.Workspace(ctx, workspace)
	if err != nil {
		return PullState{Problem: problemNoRemote}
	}
	folder := w.Path
	if task != "" {
		t, err := r.Backend.Store.Task(ctx, task)
		if err != nil || t.Workspace != workspace {
			return PullState{Problem: problemNoRemote}
		}
		if t.Worktree != "" {
			folder = t.Worktree
		}
	}
	reader, err := r.reader()
	if err != nil {
		return PullState{Problem: problemNoRemote}
	}
	remote, ref := reader.Origin(ctx, folder)
	match := githubOrigin.FindStringSubmatch(remote)
	if match == nil {
		return PullState{Problem: problemNoRemote}
	}
	name := strings.TrimSuffix(match[2], ".git")
	if !githubRepo.MatchString(match[1] + "/" + name) {
		return PullState{Problem: problemNoRemote}
	}
	request := map[string]any{
		"query":     pullQuery,
		"variables": map[string]string{"owner": match[1], "name": name, "ref": ref},
	}
	mode, token := r.Backend.Preferences.GitHub()
	var result pullResponse
	switch mode {
	case "gh":
		gh, err := r.Backend.Launcher.Executable("gh")
		if err != nil {
			return PullState{Problem: "Install the GitHub CLI (gh) to see pull requests"}
		}
		if err := readPull(ctx, gh, request, &result); err != nil {
			var exited *exec.ExitError
			if errors.As(err, &exited) && exited.ExitCode() == 4 {
				return PullState{Problem: "Sign in with gh auth login to see pull requests"}
			}
			return PullState{Problem: problemNoAnswer}
		}
	case "api":
		if token == "" {
			return PullState{Problem: "Add a GitHub token in Settings to see pull requests"}
		}
		headers := map[string]string{"Authorization": "Bearer " + token}
		if integration.Post(ctx, integration.GitHubURL, headers, request, &result) != nil {
			return PullState{Problem: problemNoAnswer}
		}
	default:
		return PullState{Problem: problemOff}
	}
	pull, problem := result.pull()
	return PullState{Pull: pull, Problem: problem}
}

// stdin keeps the branch out of flags and gh's placeholder expansion.
// Use gh's own sign-in even if Relay inherited tokens or GH_HOST. Exit code 4
// from gh means it has no sign-in for GitHub.
func readPull(ctx context.Context, gh string, request map[string]any, result *pullResponse) error {
	body, err := json.Marshal(request)
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, gh, "api", "graphql", "--hostname", "github.com", "--method", "POST", "--input", "-")
	cmd.Stdin = bytes.NewReader(body)
	cmd.Env = []string{"GH_PROMPT_DISABLED=1", "GH_NO_UPDATE_NOTIFIER=1"}
	for _, key := range []string{"HOME", "PATH", "USER", "TMPDIR", "XDG_CONFIG_HOME", "GH_CONFIG_DIR"} {
		if value, ok := os.LookupEnv(key); ok {
			cmd.Env = append(cmd.Env, key+"="+value)
		}
	}
	cmd.WaitDelay = time.Second
	data, err := integration.Output(cmd, 1<<20)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, result)
}

// Asking for the ref's own PR avoids matching a branch with the same
// name from a different fork. The PR can itself target an upstream repo.
const pullQuery = `query RelayPull($owner: String!, $name: String!, $ref: String!) {
  repository(owner: $owner, name: $name) {
    ref(qualifiedName: $ref) {
      associatedPullRequests(first: 1, states: [OPEN], orderBy: {field: UPDATED_AT, direction: DESC}) {
        nodes {
          number title isDraft reviewDecision mergeable
          repository { nameWithOwner }
          commits(last: 1) {
            nodes {
              commit {
                statusCheckRollup {
                  contexts(first: 100) {
                    checkRunCountsByState { count state }
                    statusContextCountsByState { count state }
                    nodes {
                      ... on CheckRun { name status conclusion detailsUrl }
                      ... on StatusContext { context state targetUrl }
                    }
                  }
                }
              }
            }
          }
        }
      }
    }
  }
}`

type pullResponse struct {
	Errors []json.RawMessage
	Data   struct {
		Repository struct {
			Ref struct {
				AssociatedPullRequests struct {
					Nodes []openPull
				}
			}
		}
	}
}

type openPull struct {
	Number                           int
	Title, ReviewDecision, Mergeable string
	IsDraft                          bool
	Repository                       struct{ NameWithOwner string }
	Commits                          struct {
		Nodes []struct {
			Commit struct {
				StatusCheckRollup struct{ Contexts checkContexts }
			}
		}
	}
}

type checkCount struct {
	Count int
	State string
}

type checkContexts struct {
	CheckRunCountsByState, StatusContextCountsByState []checkCount
	Nodes                                             []struct {
		Name, Status, Conclusion, DetailsURL string
		Context, State, TargetURL            string
	}
}

// pull returns the open PR, or nil with the reason it cannot be shown.
func (r pullResponse) pull() (*PullRequest, string) {
	if len(r.Errors) > 0 {
		return nil, problemNoAnswer
	}
	nodes := r.Data.Repository.Ref.AssociatedPullRequests.Nodes
	if len(nodes) == 0 {
		return nil, problemNoPR
	}
	pr := nodes[0]
	if pr.Number <= 0 || !githubRepo.MatchString(pr.Repository.NameWithOwner) {
		return nil, problemNoAnswer
	}
	out := &PullRequest{
		Number: pr.Number, Title: pr.Title, Draft: pr.IsDraft, Review: pr.ReviewDecision,
		Mergeable: mergeableState(pr.Mergeable),
		URL:       fmt.Sprintf("https://github.com/%s/pull/%d", pr.Repository.NameWithOwner, pr.Number),
		Checks:    []Check{},
	}
	if len(pr.Commits.Nodes) == 0 {
		return out, ""
	}
	checks := pr.Commits.Nodes[0].Commit.StatusCheckRollup.Contexts
	for _, count := range append(checks.CheckRunCountsByState, checks.StatusContextCountsByState...) {
		out.Total += count.Count
		switch count.State {
		case "SUCCESS":
			out.Passing += count.Count
		case "SKIPPED", "NEUTRAL":
			// Neither a successful run nor a blocker. Details say why.
		case "FAILURE", "ERROR", "CANCELLED", "TIMED_OUT", "ACTION_REQUIRED", "STALE", "STARTUP_FAILURE":
			out.Failing += count.Count
		default:
			out.Pending += count.Count
		}
	}
	for _, c := range checks.Nodes {
		check := Check{Name: c.Name, State: c.Conclusion, URL: secureLink(c.DetailsURL)}
		if c.Context != "" {
			check = Check{Name: c.Context, State: c.State, URL: secureLink(c.TargetURL)}
		} else if c.Conclusion == "" {
			check.State = c.Status
		}
		out.Checks = append(out.Checks, check)
	}
	return out, ""
}

// mergeableState keeps only the three values GitHub defines.
func mergeableState(value string) string {
	switch value {
	case "MERGEABLE", "CONFLICTING":
		return value
	}
	return "UNKNOWN"
}

// secureLink passes on only https links, so the window never opens anything else.
func secureLink(url string) string {
	if strings.HasPrefix(url, "https://") {
		return url
	}
	return ""
}
