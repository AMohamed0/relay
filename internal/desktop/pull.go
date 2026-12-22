package desktop

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/AMohamed0/relay/internal/integration"
	"github.com/AMohamed0/relay/internal/repo"
	"github.com/AMohamed0/relay/internal/storage"
)

// PullState is the PR for a checked-out branch or linked task. When there is
// none, Pull is nil and Problem says why in one plain sentence.
type PullState struct {
	Pull    *PullRequest `json:"pull"`
	Problem string       `json:"problem"`
}

// PullUpdate notifies the inspector when Go's PR poller updates a linked PR.
// Task names the task the PR is linked to, or Session the session whose own
// folder it came from.
type PullUpdate struct {
	Workspace string    `json:"workspace"`
	Task      string    `json:"task"`
	Session   string    `json:"session"`
	State     PullState `json:"state"`
}

// PullRequest is the PR for a checked-out branch or linked task. Counts include
// checks beyond the first hundred shown in the inspector.
type PullRequest struct {
	Number int    `json:"number"`
	Title  string `json:"title"`
	State  string `json:"state"`
	Draft  bool   `json:"draft"`
	Review string `json:"review"`
	// Mergeable is GitHub's view of merging: MERGEABLE, CONFLICTING or UNKNOWN.
	Mergeable string `json:"mergeable"`
	HeadSHA   string `json:"headSha"`
	Repo      string `json:"repo"`
	Linked    bool   `json:"linked"`
	// OwnerTask is the task, or the session, the PR is linked to.
	OwnerTask string  `json:"ownerTask,omitempty"`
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

// PullRequest returns the shared PR state for a linked task (from Go's poller)
// or performs on-demand branch discovery for an unlinked checkout.
func (r *Repositories) PullRequest(ctx context.Context, workspace, task string) PullState {
	if r.Backend.Preferences.Current().GitHubMode == "off" {
		return PullState{Problem: problemOff}
	}
	if task != "" && r.Backend.Store != nil {
		if linked, err := r.Backend.Store.LinkedPRByTask(ctx, task); err == nil && linked.Workspace == workspace {
			if state, ok := r.followUpTaskPR(ctx, workspace, task, linked, false); ok {
				return state
			}
			return linkedPRToState(linked)
		}
	}
	return r.discoverPullRequest(ctx, workspace, task, "", 0)
}

// RefreshPullRequest forces an immediate refresh: for a linked task it goes
// through the shared Go PullMonitor (one stream per PR); for an unlinked branch
// it performs discovery without changing ownership.
func (r *Repositories) RefreshPullRequest(ctx context.Context, workspace, task string) PullState {
	if r.Backend.Preferences.Current().GitHubMode == "off" {
		return PullState{Problem: problemOff}
	}
	if task != "" && r.Backend.Store != nil {
		if linked, err := r.Backend.Store.LinkedPRByTask(ctx, task); err == nil && linked.Workspace == workspace {
			if state, ok := r.followUpTaskPR(ctx, workspace, task, linked, true); ok {
				return state
			}
			if r.Backend.PullMonitor != nil {
				if state, ok := r.Backend.PullMonitor.PollTask(ctx, task); ok {
					return state
				}
			}
			return linkedPRToState(linked)
		}
	}
	return r.discoverPullRequest(ctx, workspace, task, "", 0)
}

// LinkPullRequest repeats discovery so a branch switch cannot link an unseen PR.
func (r *Repositories) LinkPullRequest(ctx context.Context, workspace, task, repo string, number int) (PullState, error) {
	if task == "" || !githubRepo.MatchString(repo) || number <= 0 || r.Backend.Preferences.Current().GitHubMode == "off" {
		return PullState{}, errors.New("Select a task and enable GitHub before linking")
	}
	state := r.discoverPullRequest(ctx, workspace, task, repo, number)
	if state.Pull == nil || !state.Pull.Linked {
		return PullState{}, errors.New("Could not link this pull request. Refresh and check the branch and owner.")
	}
	return state, nil
}

func (r *Repositories) discoverPullRequest(ctx context.Context, workspace, task, expectedRepo string, expectedNumber int) PullState {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	w, err := r.Backend.Store.Workspace(ctx, workspace)
	if err != nil {
		return PullState{Problem: problemNoRemote}
	}
	folder := w.Path
	// ownRef is the branch only this task's worktree is on. A pull request
	// from it can belong to no other task, so it is linked without asking.
	ownRef := ""
	if task != "" {
		t, err := r.Backend.Store.Task(ctx, task)
		if err != nil || t.Workspace != workspace {
			return PullState{Problem: problemNoRemote}
		}
		if t.Worktree != "" {
			folder = t.Worktree
			if tree, err := r.Backend.Store.Worktree(ctx, t.Worktree); err == nil && tree.Branch != "" {
				ownRef = "refs/heads/" + tree.Branch
			}
		}
	}
	return r.discoverIn(ctx, workspace, pullOwner{task: task}, folder, ownRef, expectedRepo, expectedNumber)
}

// pullOwner is whose a pull request would be once linked: a task's, or the
// session's whose own folder it came from. At most one is set.
type pullOwner struct{ task, session string }

func (o pullOwner) id() string {
	if o.task != "" {
		return o.task
	}
	return o.session
}

// SessionPullRequest returns the pull request of a session that works in a
// folder of its own and is not a delegated task. A pull request from the
// folder's own branch is linked to the session the folder was made for, and
// watched from then on like a task's. refresh asks GitHub now.
func (r *Repositories) SessionPullRequest(ctx context.Context, session string, refresh bool) PullState {
	if r.Backend.Preferences.Current().GitHubMode == "off" {
		return PullState{Problem: problemOff}
	}
	tree, err := r.Backend.Store.SessionWorktree(ctx, session)
	if err != nil || tree.MadeFor == "" {
		return PullState{Problem: problemNoRemote}
	}
	if linked, err := r.Backend.Store.LinkedPRFor(ctx, tree.MadeFor); err == nil {
		if (linked.State == "MERGED" || linked.State == "CLOSED") && tree.Removed.IsZero() {
			if state, ok := r.discoverFollowUp(ctx, tree.Workspace, pullOwner{session: tree.MadeFor}, tree.Path, linked.Branch, refresh); ok {
				return state
			}
		}
		if refresh && r.Backend.PullMonitor != nil {
			if state, ok := r.Backend.PullMonitor.PollTask(ctx, tree.MadeFor); ok {
				return state
			}
		}
		return linkedPRToState(linked)
	}
	if !tree.Removed.IsZero() {
		return PullState{Problem: problemNoPR}
	}
	return r.discoverFolder(ctx, storage.FolderWork{Worktree: tree})
}

// followUpTaskPR checks whether a task whose linked PR is already MERGED or
// CLOSED has an open one from its dedicated worktree now.
func (r *Repositories) followUpTaskPR(ctx context.Context, workspace, task string, linked storage.LinkedPR, refresh bool) (PullState, bool) {
	if linked.State != "MERGED" && linked.State != "CLOSED" {
		return PullState{}, false
	}
	t, err := r.Backend.Store.Task(ctx, task)
	if err != nil || t.Workspace != workspace || t.Worktree == "" {
		return PullState{}, false
	}
	return r.discoverFollowUp(ctx, workspace, pullOwner{task: task}, t.Worktree, linked.Branch, refresh)
}

// discoverFollowUp discovers and links the open PR of a dedicated worktree
// whose linked PR was merged or closed: a new one, or the same one reopened.
// A worktree still on that PR's branch usually has none, so GitHub is asked
// about it only when the person refreshes and when the folders are swept.
func (r *Repositories) discoverFollowUp(ctx context.Context, workspace string, who pullOwner, folder, prevBranch string, sameBranch bool) (PullState, bool) {
	reader, err := r.reader()
	if err != nil {
		return PullState{}, false
	}
	_, ref := reader.Origin(ctx, folder)
	if ref == "" || (ref == prevBranch && !sameBranch) {
		return PullState{}, false
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	state := r.discoverIn(ctx, workspace, who, folder, ref, "", 0)
	if state.Pull != nil && state.Pull.State == "OPEN" && (state.Pull.Linked || state.Pull.OwnerTask == "") {
		return state, true
	}
	return PullState{}, false
}

// discoverFolder looks for a pull request from a folder's own branch, and
// links it to the folder's task or session when there is one.
func (r *Repositories) discoverFolder(ctx context.Context, folder storage.FolderWork) PullState {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	owner := pullOwner{task: folder.Task}
	if folder.Task == "" {
		owner.session = folder.MadeFor
	}
	ownRef := ""
	if folder.Branch != "" {
		ownRef = "refs/heads/" + folder.Branch
	}
	return r.discoverIn(ctx, folder.Workspace, owner, folder.Path, ownRef, "", 0)
}

func (r *Repositories) discoverIn(ctx context.Context, workspace string, who pullOwner, folder, ownRef, expectedRepo string, expectedNumber int) PullState {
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
	var result pullResponse
	if problem, err := r.executeGraphQL(ctx, request, &result); err != nil || problem != "" {
		return PullState{Problem: problem}
	}
	pull, reviews, problem := result.pullWithReviews()
	if pull != nil && r.Backend.Store != nil {
		owner, err := r.Backend.Store.PullOwner(ctx, pull.Repo, pull.Number)
		if err != nil {
			return PullState{Problem: "Could not check pull request ownership"}
		}
		pull.OwnerTask = owner
		if owner != "" {
			pull.Linked = owner == who.id()
			if !pull.Linked {
				return PullState{Pull: pull}
			}
			// One that was reopened is linked again, which has it watched.
			if stored, err := r.Backend.Store.LinkedPRFor(ctx, owner); err != nil || stored.State == pull.State {
				return PullState{Pull: pull}
			}
		}
	}
	confirmed := expectedNumber > 0 && pull != nil && pull.Repo == expectedRepo && pull.Number == expectedNumber
	own := ownRef != "" && ref == ownRef
	if pull != nil && who.id() != "" && (confirmed || own) && pull.State == "OPEN" && pull.HeadSHA != "" {
		now := time.Now()
		linked := pullToLinkedPR(who.task, who.session, workspace, ref, pull, reviews, now)
		if saved, err := r.Backend.Store.LinkPR(ctx, linked); err == nil {
			pull.Linked = true
			if r.Backend.PullMonitor != nil {
				r.Backend.PullMonitor.NotifyChanged()
			}
			return linkedPRToState(saved)
		}
	}
	return PullState{Pull: pull, Problem: problem}
}

func (r *Repositories) executeGraphQL(ctx context.Context, request map[string]any, result any) (string, error) {
	mode, token := r.Backend.Preferences.GitHub()
	switch mode {
	case "gh":
		gh, err := r.Backend.Launcher.Executable("gh")
		if err != nil {
			return "Install the GitHub CLI (gh) to see pull requests", err
		}
		if err := readPull(ctx, gh, request, result); err != nil {
			var exited *exec.ExitError
			if errors.As(err, &exited) && exited.ExitCode() == 4 {
				return "Sign in with gh auth login to see pull requests", err
			}
			return problemNoAnswer, err
		}
		return "", nil
	case "api":
		if token == "" {
			return "Add a GitHub token in Settings to see pull requests", errors.New("missing github token")
		}
		headers := map[string]string{"Authorization": "Bearer " + token}
		if err := integration.Post(ctx, integration.GitHubURL, headers, request, result); err != nil {
			return problemNoAnswer, err
		}
		return "", nil
	default:
		return problemOff, errors.New("github off")
	}
}

// mergedQuery asks by commit, since a merged pull request's branch is gone.
const mergedQuery = `query RelayMerged($owner: String!, $name: String!, $head: GitObjectID!) {
  repository(owner: $owner, name: $name) {
    object(oid: $head) {
      ... on Commit {
        associatedPullRequests(first: 10) { nodes { state headRefOid repository { nameWithOwner } } }
      }
    }
  }
}`

// mergedHead returns the commit a folder has checked out when it is the last
// one of a merged pull request in the folder's own repository and the folder
// has no other change. Otherwise, or when GitHub does not say, it is "".
func (r *Repositories) mergedHead(ctx context.Context, reader repo.Reader, folder string) string {
	if r.Backend.Preferences == nil {
		return ""
	}
	state, err := reader.Status(ctx, folder)
	if err != nil || state.Revision == "" || len(state.Files) > 0 {
		return ""
	}
	remote, _ := reader.Origin(ctx, folder)
	match := githubOrigin.FindStringSubmatch(remote)
	if match == nil {
		return ""
	}
	owner, name := match[1], strings.TrimSuffix(match[2], ".git")
	if !githubRepo.MatchString(owner + "/" + name) {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var result struct {
		Data struct {
			Repository struct {
				Object struct {
					AssociatedPullRequests struct {
						Nodes []struct {
							State      string
							HeadRefOid string
							Repository struct{ NameWithOwner string }
						}
					}
				}
			}
		}
	}
	if problem, err := r.executeGraphQL(ctx, map[string]any{
		"query":     mergedQuery,
		"variables": map[string]string{"owner": owner, "name": name, "head": state.Revision},
	}, &result); err != nil || problem != "" {
		return ""
	}
	for _, pr := range result.Data.Repository.Object.AssociatedPullRequests.Nodes {
		if pr.State == "MERGED" && pr.HeadRefOid == state.Revision && strings.EqualFold(pr.Repository.NameWithOwner, owner+"/"+name) {
			return state.Revision
		}
	}
	return ""
}

// fetchLinkedPR queries GitHub for a specific repository + PR number across
// OPEN, MERGED and CLOSED states so monitoring survives local branch switches.
func (r *Repositories) fetchLinkedPR(ctx context.Context, repoName string, number int) (*PullSnapshot, error) {
	owner, name, ok := strings.Cut(repoName, "/")
	if !ok || !githubRepo.MatchString(repoName) || number <= 0 {
		return nil, errors.New("invalid github pull request reference")
	}
	request := map[string]any{
		"query":     pullByNumberQuery,
		"variables": map[string]any{"owner": owner, "name": name, "number": number},
	}
	var result pullByNumberResponse
	if _, err := r.executeGraphQL(ctx, request, &result); err != nil {
		return nil, err
	}
	if len(result.Errors) > 0 {
		for _, raw := range result.Errors {
			if strings.Contains(strings.ToLower(string(raw)), "rate limit") {
				return nil, &integration.HTTPStatusError{Status: 429, RetryAfter: 2 * time.Minute}
			}
		}
		return nil, errors.New(problemNoAnswer)
	}
	pr := result.Data.Repository.PullRequest
	if pr.Number <= 0 || !githubRepo.MatchString(pr.Repository.NameWithOwner) {
		return nil, errors.New(problemNoPR)
	}
	pull, reviews := pr.toPull()
	return &PullSnapshot{Pull: pull, Reviews: reviews}, nil
}

// stdin keeps the branch out of flags and gh's placeholder expansion.
// Use gh's own sign-in even if Relay inherited tokens or GH_HOST. Exit code 4
// from gh means it has no sign-in for GitHub.
func readPull(ctx context.Context, gh string, request map[string]any, result any) error {
	body, err := json.Marshal(request)
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, gh, "api", "graphql", "--hostname", "github.com", "--method", "POST", "--input", "-")
	cmd.Stdin = bytes.NewReader(body)
	cmd.Env = ghEnv(os.LookupEnv)
	cmd.WaitDelay = time.Second
	data, err := integration.Output(cmd, 1<<20)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, result)
}

// ghEnv builds the environment for gh CLI calls. If Relay inherited an
// XDG_CONFIG_HOME that has no gh/hosts.yml (common when launched from another
// app or wrapper) while ~/.config/gh/hosts.yml exists, prefer ~/.config/gh so
// gh finds the person's existing sign-in.
func ghEnv(lookup func(string) (string, bool)) []string {
	env := []string{"GH_PROMPT_DISABLED=1", "GH_NO_UPDATE_NOTIFIER=1"}
	home, hasHome := lookup("HOME")
	ghDir, hasGHDir := lookup("GH_CONFIG_DIR")
	xdg, hasXDG := lookup("XDG_CONFIG_HOME")
	if !hasGHDir && hasXDG && hasHome && home != "" {
		xdgHosts := filepath.Join(xdg, "gh", "hosts.yml")
		defaultDir := filepath.Join(home, ".config", "gh")
		defaultHosts := filepath.Join(defaultDir, "hosts.yml")
		if _, err := os.Stat(xdgHosts); err != nil {
			if _, err := os.Stat(defaultHosts); err == nil {
				ghDir, hasGHDir = defaultDir, true
				hasXDG = false
			}
		}
	}
	for _, key := range []string{"HOME", "PATH", "USER", "TMPDIR"} {
		if value, ok := lookup(key); ok {
			env = append(env, key+"="+value)
		}
	}
	if hasXDG {
		env = append(env, "XDG_CONFIG_HOME="+xdg)
	}
	if hasGHDir {
		env = append(env, "GH_CONFIG_DIR="+ghDir)
	}
	return env
}

// Asking for the ref's own PR avoids matching a branch with the same
// name from a different fork. The PR can itself target an upstream repo.
const pullQuery = `query RelayPull($owner: String!, $name: String!, $ref: String!) {
  repository(owner: $owner, name: $name) {
    ref(qualifiedName: $ref) {
      associatedPullRequests(first: 1, states: [OPEN], orderBy: {field: UPDATED_AT, direction: DESC}) {
        nodes {
          number title state isDraft reviewDecision mergeable headRefOid
          repository { nameWithOwner }
          latestReviews(last: 10) {
            nodes { id state body submittedAt authorAssociation author { login } commit { oid } }
          }
          commits(last: 1) {
            nodes {
              commit {
                oid
                statusCheckRollup {
                  contexts(first: 100) {
                    pageInfo { hasNextPage }
                    checkRunCountsByState { count state }
                    statusContextCountsByState { count state }
                    nodes {
                      ... on CheckRun { databaseId name status conclusion detailsUrl checkSuite { app { slug } workflowRun { workflow { name } } } }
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

const pullByNumberQuery = `query RelayLinkedPull($owner: String!, $name: String!, $number: Int!) {
  repository(owner: $owner, name: $name) {
    pullRequest(number: $number) {
      number title state isDraft reviewDecision mergeable headRefOid
      repository { nameWithOwner }
      latestReviews(last: 10) {
        nodes { id state body submittedAt authorAssociation author { login } commit { oid } }
      }
      commits(last: 1) {
        nodes {
          commit {
            oid
            statusCheckRollup {
              contexts(first: 100) {
                pageInfo { hasNextPage }
                checkRunCountsByState { count state }
                statusContextCountsByState { count state }
                nodes {
                  ... on CheckRun { databaseId name status conclusion detailsUrl checkSuite { app { slug } workflowRun { workflow { name } } } }
                  ... on StatusContext { context state targetUrl }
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

type pullByNumberResponse struct {
	Errors []json.RawMessage
	Data   struct {
		Repository struct {
			PullRequest openPull
		}
	}
}

type openPull struct {
	Number                                        int
	Title, State, ReviewDecision, Mergeable, Head string
	HeadRefOid                                    string
	IsDraft                                       bool
	Repository                                    struct{ NameWithOwner string }
	LatestReviews                                 struct {
		Nodes []struct {
			ID                string
			State             string
			Body              string
			SubmittedAt       string
			AuthorAssociation string
			Author            struct{ Login string }
			Commit            struct{ Oid string }
		}
	}
	Commits struct {
		Nodes []struct {
			Commit struct {
				Oid               string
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
	PageInfo                                          struct{ HasNextPage bool }
	CheckRunCountsByState, StatusContextCountsByState []checkCount
	Nodes                                             []checkNode
}

type checkNode struct {
	// DatabaseID grows with each run, so the larger one is the newer.
	DatabaseID                           int64
	Name, Status, Conclusion, DetailsURL string
	CheckSuite                           struct {
		App         struct{ Slug string }
		WorkflowRun struct{ Workflow struct{ Name string } }
	}
	Context, State, TargetURL string
}

// state is the check's result, or where it has got to while it has none.
func (c checkNode) state() string {
	switch {
	case c.Context != "":
		return c.State
	case c.Conclusion != "":
		return c.Conclusion
	}
	return c.Status
}

// newestRuns keeps one check run per app, workflow and name: the newest. A
// commit can carry several, when a run is started again or a newer one for
// the same commit cancels the older, and only the newest counts, as on GitHub.
// Commit statuses come one per name already.
func newestRuns(nodes []checkNode) []checkNode {
	out := make([]checkNode, 0, len(nodes))
	at := map[string]int{}
	for _, c := range nodes {
		if c.Context != "" {
			out = append(out, c)
			continue
		}
		key := strings.Join([]string{c.CheckSuite.App.Slug, c.CheckSuite.WorkflowRun.Workflow.Name, c.Name}, "\x00")
		if i, seen := at[key]; seen {
			if c.DatabaseID > out[i].DatabaseID {
				out[i] = c
			}
			continue
		}
		at[key] = len(out)
		out = append(out, c)
	}
	return out
}

// pull returns the open PR, or nil with the reason it cannot be shown.
func (r pullResponse) pull() (*PullRequest, string) {
	pr, _, problem := r.pullWithReviews()
	return pr, problem
}

func (r pullResponse) pullWithReviews() (*PullRequest, []storage.PRReview, string) {
	if len(r.Errors) > 0 {
		return nil, nil, problemNoAnswer
	}
	nodes := r.Data.Repository.Ref.AssociatedPullRequests.Nodes
	if len(nodes) == 0 {
		return nil, nil, problemNoPR
	}
	pr := nodes[0]
	if pr.Number <= 0 || !githubRepo.MatchString(pr.Repository.NameWithOwner) {
		return nil, nil, problemNoAnswer
	}
	out, reviews := pr.toPull()
	return out, reviews, ""
}

func (pr openPull) toPull() (*PullRequest, []storage.PRReview) {
	state := pr.State
	if state == "" {
		state = "OPEN"
	}
	head := pr.HeadRefOid
	if head == "" && len(pr.Commits.Nodes) > 0 {
		head = pr.Commits.Nodes[0].Commit.Oid
	}
	out := &PullRequest{
		Number: pr.Number, Title: pr.Title, State: state, Draft: pr.IsDraft, Review: pr.ReviewDecision,
		Mergeable: mergeableState(pr.Mergeable),
		HeadSHA:   head,
		Repo:      pr.Repository.NameWithOwner,
		URL:       fmt.Sprintf("https://github.com/%s/pull/%d", pr.Repository.NameWithOwner, pr.Number),
		Checks:    []Check{},
	}
	reviews := make([]storage.PRReview, 0, len(pr.LatestReviews.Nodes))
	for _, rev := range pr.LatestReviews.Nodes {
		reviews = append(reviews, storage.PRReview{
			ID:          rev.ID,
			State:       rev.State,
			Author:      rev.Author.Login,
			Association: rev.AuthorAssociation,
			Body:        rev.Body,
			SubmittedAt: rev.SubmittedAt,
			CommitOID:   rev.Commit.Oid,
		})
	}
	if len(pr.Commits.Nodes) == 0 {
		return out, reviews
	}
	checks := pr.Commits.Nodes[0].Commit.StatusCheckRollup.Contexts
	nodes := newestRuns(checks.Nodes)
	if checks.PageInfo.HasNextPage {
		// Over a hundred checks. Only GitHub's totals cover them all, though
		// they count runs that newer ones replaced.
		for _, count := range append(checks.CheckRunCountsByState, checks.StatusContextCountsByState...) {
			out.tally(count.State, count.Count)
		}
	} else {
		for _, c := range nodes {
			out.tally(c.state(), 1)
		}
	}
	for _, c := range nodes {
		check := Check{Name: c.Name, State: c.state(), URL: secureLink(c.DetailsURL)}
		if c.Context != "" {
			check = Check{Name: c.Context, State: c.State, URL: secureLink(c.TargetURL)}
		}
		out.Checks = append(out.Checks, check)
	}
	return out, reviews
}

func (out *PullRequest) tally(state string, count int) {
	out.Total += count
	switch state {
	case "SUCCESS":
		out.Passing += count
	case "SKIPPED", "NEUTRAL":
		// Neither a successful run nor a blocker. Details say why.
	case "FAILURE", "ERROR", "CANCELLED", "TIMED_OUT", "ACTION_REQUIRED", "STALE", "STARTUP_FAILURE":
		out.Failing += count
	default:
		out.Pending += count
	}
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
