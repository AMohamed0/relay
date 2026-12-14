package desktop

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"time"

	"github.com/AMohamed0/relay/internal/integration"
)

// PullRequest is the open PR for a checked-out branch. Counts include checks
// beyond the first hundred shown in the inspector.
type PullRequest struct {
	Number  int     `json:"number"`
	Title   string  `json:"title"`
	Draft   bool    `json:"draft"`
	Review  string  `json:"review"`
	URL     string  `json:"url"`
	Passing int     `json:"passing"`
	Pending int     `json:"pending"`
	Failing int     `json:"failing"`
	Total   int     `json:"total"`
	Checks  []Check `json:"checks"`
}

// Check covers both Actions check runs and commit statuses.
type Check struct {
	Name  string `json:"name"`
	State string `json:"state"`
}

// Accept only GitHub.com origins. Neither credentials in HTTPS remotes nor
// an arbitrary hostname from a workspace can reach the request.
const originPattern = `(?i)^(?:https://(?:[^/@\s]+@)?github\.com(?::443)?/|git@github\.com:|ssh://git@github\.com(?::22)?/)([a-z0-9-]+)/([a-z0-9_.-]+)/?$`

var githubOrigin = regexp.MustCompile(originPattern)
var githubRepo = regexp.MustCompile(`^[a-zA-Z0-9-]+/\.*[a-zA-Z0-9_-][a-zA-Z0-9_.-]*$`)

// PullRequest reads only the visible checkout, independently of the local
// file refresh. Missing tools, authorisation or connectivity hide the card.
func (r *Repositories) PullRequest(ctx context.Context, workspace, task string) *PullRequest {
	if r.Backend.Preferences.Current().GitHubMode == "off" {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	w, err := r.Backend.Store.Workspace(ctx, workspace)
	if err != nil {
		return nil
	}
	folder := w.Path
	if task != "" {
		t, err := r.Backend.Store.Task(ctx, task)
		if err != nil || t.Workspace != workspace {
			return nil
		}
		if t.Worktree != "" {
			folder = t.Worktree
		}
	}
	reader, err := r.reader()
	if err != nil {
		return nil
	}
	remote, ref := reader.Origin(ctx, folder)
	match := githubOrigin.FindStringSubmatch(remote)
	if match == nil {
		return nil
	}
	name := strings.TrimSuffix(match[2], ".git")
	if !githubRepo.MatchString(match[1] + "/" + name) {
		return nil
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
			return nil
		}
		if !readPull(ctx, gh, request, &result) {
			return nil
		}
	case "api":
		headers := map[string]string{"Authorization": "Bearer " + token}
		if token == "" || integration.Post(ctx, integration.GitHubURL, headers, request, &result) != nil {
			return nil
		}
	default:
		return nil
	}
	return result.pull()
}

// stdin keeps the branch out of flags and gh's placeholder expansion.
// Use gh's own sign-in even if Relay inherited tokens or GH_HOST.
func readPull(ctx context.Context, gh string, request map[string]any, result *pullResponse) bool {
	body, err := json.Marshal(request)
	if err != nil {
		return false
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
	return err == nil && json.Unmarshal(data, result) == nil
}

// Asking for the ref's own PR avoids matching a branch with the same
// name from a different fork. The PR can itself target an upstream repo.
const pullQuery = `query RelayPull($owner: String!, $name: String!, $ref: String!) {
  repository(owner: $owner, name: $name) {
    ref(qualifiedName: $ref) {
      associatedPullRequests(first: 1, states: [OPEN], orderBy: {field: UPDATED_AT, direction: DESC}) {
        nodes {
          number title isDraft reviewDecision
          repository { nameWithOwner }
          commits(last: 1) {
            nodes {
              commit {
                statusCheckRollup {
                  contexts(first: 100) {
                    checkRunCountsByState { count state }
                    statusContextCountsByState { count state }
                    nodes {
                      ... on CheckRun { name status conclusion }
                      ... on StatusContext { context state }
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
	Number                int
	Title, ReviewDecision string
	IsDraft               bool
	Repository            struct{ NameWithOwner string }
	Commits               struct {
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
		Name, Status, Conclusion string
		Context, State           string
	}
}

func (r pullResponse) pull() *PullRequest {
	nodes := r.Data.Repository.Ref.AssociatedPullRequests.Nodes
	if len(r.Errors) > 0 || len(nodes) == 0 {
		return nil
	}
	pr := nodes[0]
	if pr.Number <= 0 || !githubRepo.MatchString(pr.Repository.NameWithOwner) {
		return nil
	}
	out := &PullRequest{
		Number: pr.Number, Title: pr.Title, Draft: pr.IsDraft, Review: pr.ReviewDecision,
		URL:    fmt.Sprintf("https://github.com/%s/pull/%d", pr.Repository.NameWithOwner, pr.Number),
		Checks: []Check{},
	}
	if len(pr.Commits.Nodes) == 0 {
		return out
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
		check := Check{Name: c.Name, State: c.Conclusion}
		if c.Context != "" {
			check = Check{Name: c.Context, State: c.State}
		} else if c.Conclusion == "" {
			check.State = c.Status
		}
		out.Checks = append(out.Checks, check)
	}
	return out
}
