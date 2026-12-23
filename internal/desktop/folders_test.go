package desktop

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/AMohamed0/relay/internal/events"
	"github.com/AMohamed0/relay/internal/integration"
	"github.com/AMohamed0/relay/internal/session"
	"github.com/AMohamed0/relay/internal/storage"
	"github.com/AMohamed0/relay/internal/terminal"
)

// A folder whose pull request merged goes once nothing runs in it and its
// work is all in the pull request. One with more than that stays, and is
// only removed when the person asks.
func TestAMergedFolderIsRemovedOnlyWhenItsWorkIsSafe(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	b, tasks, _ := delegating(t, ctx)
	home := b.workspace.Path
	gitIn(t, home, "init", "-q", "-b", "main")
	writeIn(t, home, "parser.go", "package parser\n")
	gitIn(t, home, "add", ".")
	gitIn(t, home, "commit", "-q", "-m", "start")
	monitor := NewPullMonitor(b.backend)
	b.backend.PullMonitor = monitor

	// merged starts a session in a folder of its own, commits there, and
	// records its pull request as merged at that commit.
	number := 0
	merged := func(title string) (Session, storage.Worktree) {
		t.Helper()
		one, err := b.sessions.Start(ctx, StartRequest{Workspace: b.workspace.ID, Provider: "claude", Title: title, Mode: "manual", OwnFolder: true})
		if err != nil {
			t.Fatal(err)
		}
		writeIn(t, one.Worktree, "parser.go", "package parser\n\n// "+title+"\n")
		gitIn(t, one.Worktree, "commit", "-q", "-am", title)
		head, err := exec.Command("git", "-C", one.Worktree, "rev-parse", "HEAD").Output()
		if err != nil {
			t.Fatal(err)
		}
		number++
		if _, err := b.backend.Store.LinkPR(ctx, storage.LinkedPR{
			Session: one.ID, Workspace: b.workspace.ID, Repo: "team/repo", Number: number,
			URL: "https://github.com/team/repo/pull/1", Branch: one.Branch, State: "MERGED",
			HeadSHA: strings.TrimSpace(string(head)),
		}); err != nil {
			t.Fatal(err)
		}
		tree, err := b.backend.Store.SessionWorktree(ctx, one.ID)
		if err != nil {
			t.Fatal(err)
		}
		return one, tree
	}

	one, tree := merged("Tidy the parser")
	// While its program runs, the folder stays.
	if err := monitor.SweepFolders(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(tree.Path); err != nil {
		t.Fatalf("the folder went while its session ran: %v", err)
	}
	if _, err := b.sessions.End(ctx, one.ID); err != nil {
		t.Fatal(err)
	}
	gone(t, ctx, one.ID, b.backend.Socket)
	if err := monitor.SweepFolders(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(tree.Path); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the merged, clean folder is still there: %v", err)
	}
	if after, _ := b.backend.Store.SessionWorktree(ctx, one.ID); after.Removed.IsZero() {
		t.Error("the folder's removal was not recorded")
	}
	// Its branch was never merged into this checkout, so Git keeps it.
	if err := exec.Command("git", "-C", home, "rev-parse", "--verify", "-q", "refs/heads/"+tree.Branch).Run(); err != nil {
		t.Errorf("the branch with unmerged commits was deleted: %v", err)
	}
	// The session has nowhere to go on.
	if _, err := b.backend.Store.Record(ctx, one.ID, events.Event{Kind: events.SessionStarted, Provider: "claude", Session: "conv-1", Digest: "d-conv-1"}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := b.sessions.Resume(ctx, one.ID); err == nil || !strings.Contains(err.Error(), "folder was removed") {
		t.Errorf("resuming a session whose folder is gone = %v", err)
	}

	// A folder with a file that is in no commit stays, and the Inbox says so.
	two, kept := merged("Name the parser")
	writeIn(t, two.Worktree, "draft.md", "not saved anywhere\n")
	if _, err := b.sessions.End(ctx, two.ID); err != nil {
		t.Fatal(err)
	}
	gone(t, ctx, two.ID, b.backend.Socket)
	if err := monitor.SweepFolders(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(kept.Path, "draft.md")); err != nil {
		t.Fatalf("a folder with unsaved work was removed: %v", err)
	}
	items, err := tasks.Incidents(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var keptItem *IncidentItem
	for i := range items {
		if items[i].Kind == string(storage.IncidentFolderKept) && items[i].Session == two.ID {
			keptItem = &items[i]
		}
	}
	if keptItem == nil || !keptItem.CanRemoveFolder || !keptItem.CanDecideClosed {
		t.Fatalf("the Inbox item for the kept folder = %+v", keptItem)
	}
	if err := tasks.RemoveIncidentFolder(ctx, keptItem.ID, false); !errors.Is(err, errFolderChanged) {
		t.Errorf("removing a folder with unsaved work without asking = %v", err)
	}
	if err := tasks.RemoveIncidentFolder(ctx, keptItem.ID, true); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(kept.Path); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the folder the person chose to discard is still there: %v", err)
	}
	if inc, err := b.backend.Store.Incident(ctx, keptItem.ID); err != nil || inc.Status != storage.IncidentResolved {
		t.Errorf("the kept-folder item = %+v, %v; want it resolved", inc, err)
	}
}

// A folder often goes on after its pull request: to the newest main, or to a
// follow-up. It goes too once that work is merged, and not before.
func TestAMergedFolderThatWentOnIsRemovedOnceThatIsMergedToo(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	b, _, _ := delegating(t, ctx)
	home := b.workspace.Path
	gitIn(t, home, "init", "-q", "-b", "main")
	writeIn(t, home, "parser.go", "package parser\n")
	gitIn(t, home, "add", ".")
	gitIn(t, home, "commit", "-q", "-m", "start")
	gitIn(t, home, "remote", "add", "origin", "https://github.com/team/repo.git")
	at := func(dir string) string {
		t.Helper()
		out, err := exec.Command("git", "-C", dir, "rev-parse", "HEAD").Output()
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(string(out))
	}

	// GitHub answers with whatever pull request the test last gave it.
	bin := t.TempDir()
	gh, reply := filepath.Join(bin, "gh"), filepath.Join(bin, "reply")
	if err := os.WriteFile(gh, []byte("#!/bin/sh\ncat > /dev/null\ncat '"+reply+"'\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	find := b.backend.Launcher.Executable
	b.backend.Launcher.Executable = func(name string) (string, error) {
		if name == "gh" {
			return gh, nil
		}
		return find(name)
	}
	b.backend.Preferences = integration.Load(t.TempDir(), b.backend.Launcher.Executable)
	says := func(state, head, in string) {
		t.Helper()
		if err := os.WriteFile(reply, []byte(`{"data":{"repository":{"object":{"associatedPullRequests":{"nodes":[{"state":"`+state+`","headRefOid":"`+head+`","repository":{"nameWithOwner":"`+in+`"}}]}}}}}`), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	says("OPEN", "", "team/repo")

	monitor := NewPullMonitor(b.backend)
	number := 0
	// went is a session that ended after its merged folder went on.
	went := func(on func(dir string)) string {
		t.Helper()
		one, err := b.sessions.Start(ctx, StartRequest{Workspace: b.workspace.ID, Provider: "claude", Title: "Parser", Mode: "manual", OwnFolder: true})
		if err != nil {
			t.Fatal(err)
		}
		writeIn(t, one.Worktree, "parser.go", "package parser\n\n// first\n")
		gitIn(t, one.Worktree, "commit", "-q", "-am", "first")
		number++
		if _, err := b.backend.Store.LinkPR(ctx, storage.LinkedPR{
			Session: one.ID, Workspace: b.workspace.ID, Repo: "team/repo", Number: number,
			URL: "https://github.com/team/repo/pull/1", Branch: one.Branch, State: "MERGED", HeadSHA: at(one.Worktree),
		}); err != nil {
			t.Fatal(err)
		}
		on(one.Worktree)
		if _, err := b.sessions.End(ctx, one.ID); err != nil {
			t.Fatal(err)
		}
		gone(t, ctx, one.ID, b.backend.Socket)
		return one.Worktree
	}
	sweep := func(dir string, stays bool, why string) {
		t.Helper()
		if err := monitor.SweepFolders(ctx); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(dir); (err == nil) != stays {
			t.Errorf("%s: the folder is there: %v; want %v", why, err == nil, stays)
		}
	}

	onMain := went(func(dir string) {
		writeIn(t, home, "parser.go", "package parser\n\n// merged\n")
		gitIn(t, home, "commit", "-q", "-am", "merged")
		gitIn(t, home, "update-ref", "refs/remotes/origin/main", "HEAD")
		gitIn(t, dir, "checkout", "-q", "--detach", "refs/remotes/origin/main")
	})
	sweep(onMain, false, "on the newest main")

	next := went(func(dir string) {
		gitIn(t, dir, "checkout", "-q", "-b", "follow-up")
		writeIn(t, dir, "parser.go", "package parser\n\n// second\n")
		gitIn(t, dir, "commit", "-q", "-am", "second")
	})
	head := at(next)
	sweep(next, true, "a follow-up that was never pushed")
	says("OPEN", head, "team/repo")
	sweep(next, true, "a follow-up still open")
	says("MERGED", at(home), "team/repo")
	sweep(next, true, "a merged pull request without its last commit")
	says("MERGED", head, "someone/else")
	sweep(next, true, "merged in another repository")
	says("MERGED", head, "team/repo")
	writeIn(t, next, "draft.md", "not saved anywhere\n")
	sweep(next, true, "a merged follow-up with an unsaved file")
	if err := os.Remove(filepath.Join(next, "draft.md")); err != nil {
		t.Fatal(err)
	}
	sweep(next, false, "a merged follow-up")
}

// gone waits for a session's program to stop.
func gone(t *testing.T, ctx context.Context, id, socket string) {
	t.Helper()
	for {
		_, live, err := session.Program(ctx, socket, id)
		if err != nil {
			t.Fatal(err)
		}
		if !live {
			return
		}
		select {
		case <-ctx.Done():
			t.Fatalf("session %s never stopped", id)
		case <-time.After(20 * time.Millisecond):
		}
	}
}

// Fixing a failing check on a session's own pull request asks that session,
// in its own chat, once it is at rest. It never starts a task for it.
func TestASessionsPullRequestIsFixedInThatSession(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	b, tasks, _ := delegating(t, ctx)
	home := b.workspace.Path
	gitIn(t, home, "init", "-q", "-b", "main")
	writeIn(t, home, "parser.go", "package parser\n")
	gitIn(t, home, "add", ".")
	gitIn(t, home, "commit", "-q", "-m", "start")
	one, err := b.sessions.Start(ctx, StartRequest{Workspace: b.workspace.ID, Provider: "antigravity", Title: "Speed up the parser", Mode: "accept-edits", OwnFolder: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.backend.Store.LinkPR(ctx, storage.LinkedPR{
		Session: one.ID, Workspace: b.workspace.ID, Repo: "team/repo", Number: 7,
		URL: "https://github.com/team/repo/pull/7", Branch: one.Branch, State: "OPEN", HeadSHA: "abc1234",
	}); err != nil {
		t.Fatal(err)
	}
	inc, _, err := b.backend.Store.RecordIncident(ctx, storage.Incident{
		Key: "pr:team/repo#7:fail:abc1234:x", Workspace: b.workspace.ID, Session: one.ID,
		Kind: storage.IncidentPRFailing, Status: storage.IncidentOpen, Title: "PR #7 · Checks failing",
		Detail: "1 check(s) failed on PR #7 (abc1234): test.", PRRepo: "team/repo", PRNumber: 7, PRHead: "abc1234",
	})
	if err != nil {
		t.Fatal(err)
	}
	items, err := tasks.Incidents(ctx)
	if err != nil || len(items) != 1 || !items[0].CanFix {
		t.Fatalf("the Inbox = %+v, %v; want one item that can be fixed", items, err)
	}
	// While the session waits on its own question, nothing is typed.
	if _, err := tasks.FixPRIncident(ctx, inc.ID); err == nil || !strings.Contains(err.Error(), "busy") {
		t.Fatalf("fixing while the session is busy = %v", err)
	}
	b.answer(t, one.ID)
	for {
		program, live, err := session.Program(ctx, b.backend.Socket, one.ID)
		if err != nil || !live {
			t.Fatalf("the session's program = %+v, %v, %v", program, live, err)
		}
		if program.Status != nil && program.Status.State == "idle" {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("the session never came to rest")
		case <-time.After(20 * time.Millisecond):
		}
	}
	got, err := tasks.FixPRIncident(ctx, inc.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != one.ID || got.Task != "" {
		t.Errorf("the fix went to %+v, want the session itself", got)
	}
	client, err := terminal.Dial(ctx, b.backend.Socket)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	deadline := time.Now().Add(15 * time.Second)
	for {
		read, err := client.Read(ctx, one.Terminal)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(read.Text, "Investigate the failing CI checks") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the fix was never typed; screen:\n%s", read.Text)
		}
		time.Sleep(50 * time.Millisecond)
	}
	if after, err := b.backend.Store.Incident(ctx, inc.ID); err != nil || after.Status != storage.IncidentResolved {
		t.Errorf("the incident = %+v, %v; want it resolved", after, err)
	}
}

// A mode that skips checks is picked for one session at a time. A copy of a
// session the person changed to one starts asking.
func TestAForkDoesNotStartInAModeThatSkipsChecks(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	b := newBench(t, ctx)
	one, err := b.sessions.Start(ctx, StartRequest{Workspace: b.workspace.ID, Provider: "claude", Title: "Parser", Mode: "plan", Model: "haiku"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.backend.Store.KeepSettings(ctx, one.ID, "bypassPermissions", "opus", "high"); err != nil {
		t.Fatal(err)
	}
	if _, err := b.backend.Store.Record(ctx, one.ID, events.Event{Kind: events.SessionStarted, Provider: "claude", Session: "conv-1", Digest: "d-conv-1"}, time.Now()); err != nil {
		t.Fatal(err)
	}
	fork, err := b.sessions.Fork(ctx, one.ID)
	if err != nil {
		t.Fatal(err)
	}
	if n, err := b.backend.Store.Session(ctx, fork.ID); err != nil || n.Mode != "manual" || n.Model != "opus" || n.Effort != "high" {
		t.Errorf("the copy = %+v, %v; want it asking, on the model and thinking level the first is on", n, err)
	}
}

// A fork of a session with a folder of its own gets a copy of that folder,
// with what is not committed yet, and leaves the first folder as it was.
func TestAForkCarriesItsFolderOnAsACopy(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	b, _, _ := delegating(t, ctx)
	home := b.workspace.Path
	gitIn(t, home, "init", "-q", "-b", "main")
	writeIn(t, home, "parser.go", "package parser\n")
	writeIn(t, home, "lexer.go", "package parser\n")
	gitIn(t, home, "add", ".")
	gitIn(t, home, "commit", "-q", "-m", "start")
	one, err := b.sessions.Start(ctx, StartRequest{Workspace: b.workspace.ID, Provider: "claude", Title: "Parser", Mode: "manual", OwnFolder: true})
	if err != nil {
		t.Fatal(err)
	}
	writeIn(t, one.Worktree, "parser.go", "package parser\n\nfunc Parse() {}\n")
	gitIn(t, one.Worktree, "commit", "-q", "-am", "parse")
	writeIn(t, one.Worktree, "lexer.go", "package parser\n\nfunc Lex() {}\n")
	gitIn(t, one.Worktree, "add", "lexer.go")
	writeIn(t, one.Worktree, "parser.go", "package parser\n\nfunc Parse() {}\n\nfunc More() {}\n")
	if err := os.MkdirAll(filepath.Join(one.Worktree, "notes"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeIn(t, one.Worktree, "notes/ideas.md", "untracked\n")
	before, err := exec.Command("git", "-C", one.Worktree, "status", "--porcelain").Output()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.backend.Store.Record(ctx, one.ID, events.Event{Kind: events.SessionStarted, Provider: "claude", Session: "conv-1", Digest: "d-conv-1"}, time.Now()); err != nil {
		t.Fatal(err)
	}

	fork, err := b.sessions.Fork(ctx, one.ID)
	if err != nil {
		t.Fatal(err)
	}
	if fork.Worktree == "" || fork.Worktree == one.Worktree || fork.Branch == one.Branch {
		t.Fatalf("the fork = %+v, want a folder and branch of its own", fork)
	}
	for name, want := range map[string]string{
		"parser.go":      "package parser\n\nfunc Parse() {}\n\nfunc More() {}\n",
		"lexer.go":       "package parser\n\nfunc Lex() {}\n",
		"notes/ideas.md": "untracked\n",
	} {
		if got, err := os.ReadFile(filepath.Join(fork.Worktree, name)); err != nil || string(got) != want {
			t.Errorf("the fork's %s = %q, %v; want %q", name, got, err, want)
		}
	}
	if staged, _ := exec.Command("git", "-C", fork.Worktree, "diff", "--cached", "--name-only").Output(); strings.TrimSpace(string(staged)) != "lexer.go" {
		t.Errorf("the fork has %q staged, want what the first folder had staged", staged)
	}
	after, err := exec.Command("git", "-C", one.Worktree, "status", "--porcelain").Output()
	if err != nil || string(after) != string(before) {
		t.Errorf("the first folder changed: %q, was %q", after, before)
	}
	if stashes, _ := exec.Command("git", "-C", home, "stash", "list").Output(); len(stashes) != 0 {
		t.Errorf("copying left a stash behind: %q", stashes)
	}
	from, _ := b.backend.Store.SessionWorktree(ctx, one.ID)
	copied, err := b.backend.Store.SessionWorktree(ctx, fork.ID)
	if err != nil || copied.Base != from.Base || copied.Writer != fork.ID {
		t.Errorf("the fork's folder = %+v, %v; want it to start where the first did", copied, err)
	}
	if running := b.running(t, ctx, fork.ID); running.Cwd != fork.Worktree {
		t.Errorf("the fork runs in %s, want %s", running.Cwd, fork.Worktree)
	}
	// The fork's changes are the work the conversation did, and its own.
	if status, err := (&Repositories{Backend: b.backend}).SessionStatus(ctx, fork.ID); err != nil || len(status.Files) != 3 {
		t.Errorf("the fork's changes = %+v, %v", status.Files, err)
	}
}

// A session in a folder of its own starts from main, even while the checkout
// is on another branch.
func TestASessionsOwnFolderStartsFromMain(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	b, _, _ := delegating(t, ctx)
	home := b.workspace.Path
	gitIn(t, home, "init", "-q", "-b", "main")
	writeIn(t, home, "parser.go", "package parser\n")
	gitIn(t, home, "add", ".")
	gitIn(t, home, "commit", "-q", "-m", "start")
	gitIn(t, home, "switch", "-q", "-c", "old-feature")
	writeIn(t, home, "parser.go", "package parser\n\n// old feature\n")
	gitIn(t, home, "commit", "-q", "-am", "old feature")

	one, err := b.sessions.Start(ctx, StartRequest{Workspace: b.workspace.ID, Provider: "claude", Title: "Fresh start", Mode: "manual", OwnFolder: true})
	if err != nil {
		t.Fatal(err)
	}
	commit := func(dir, rev string) string {
		out, err := exec.Command("git", "-C", dir, "rev-parse", rev).Output()
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(string(out))
	}
	if got, want := commit(one.Worktree, "HEAD"), commit(home, "main"); got != want {
		t.Errorf("the session's folder starts at %s, want main at %s", got, want)
	}
	if branch, err := exec.Command("git", "-C", home, "branch", "--show-current").Output(); err != nil || strings.TrimSpace(string(branch)) != "old-feature" {
		t.Errorf("the checkout moved: %q %v", branch, err)
	}
	if _, err := b.sessions.End(ctx, one.ID); err != nil {
		t.Fatal(err)
	}
	gone(t, ctx, one.ID, b.backend.Socket)
}

func TestASessionsFolderSaysHowFarBehindMainItIs(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	b, _, _ := delegating(t, ctx)
	repos := &Repositories{Backend: b.backend}
	home, origin, other := b.workspace.Path, t.TempDir(), t.TempDir()
	gitIn(t, origin, "init", "-q", "--bare", "-b", "main")
	gitIn(t, home, "init", "-q", "-b", "main")
	writeIn(t, home, "parser.go", "package parser\n")
	gitIn(t, home, "add", ".")
	gitIn(t, home, "commit", "-q", "-m", "start")
	gitIn(t, home, "remote", "add", "origin", origin)
	gitIn(t, home, "push", "-q", "origin", "main")
	gitIn(t, other, "clone", "-q", origin, ".")
	push := func(name string) {
		t.Helper()
		writeIn(t, other, name, "package parser\n")
		gitIn(t, other, "add", ".")
		gitIn(t, other, "commit", "-q", "-m", name)
		gitIn(t, other, "push", "-q", "origin", "main")
	}

	one, err := b.sessions.Start(ctx, StartRequest{Workspace: b.workspace.ID, Provider: "claude", Title: "Fresh start", Mode: "manual", OwnFolder: true})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := repos.SessionStatus(ctx, one.ID); err != nil || got.Behind != 0 || got.Main != "main" || got.Stale || got.StartedMs == 0 {
		t.Fatalf("a fresh folder reads %+v, %v; want level with main, not stale, with a start time", got, err)
	}
	push("lexer.go")
	push("token.go")
	if err := repos.Freshen(ctx, b.workspace.ID); err != nil {
		t.Fatal(err)
	}
	if got, err := repos.SessionStatus(ctx, one.ID); err != nil || got.Behind != 2 {
		t.Fatalf("after main moved on twice the folder reads %+v, %v; want 2 behind", got, err)
	}
	// Within a minute of the last fetch, main is not fetched again.
	push("ast.go")
	if err := repos.Freshen(ctx, b.workspace.ID); err != nil {
		t.Fatal(err)
	}
	if got, _ := repos.SessionStatus(ctx, one.ID); got.Behind != 2 {
		t.Errorf("a second fetch within the minute gave %d behind, want it skipped at 2", got.Behind)
	}
	if branch, err := exec.Command("git", "-C", home, "rev-parse", "main").Output(); err != nil {
		t.Fatal(err)
	} else if head, _ := exec.Command("git", "-C", one.Worktree, "rev-parse", "HEAD").Output(); string(head) != string(branch) {
		t.Errorf("fetching moved a branch: main %s, folder %s", branch, head)
	}

	// Without origin to reach, a new folder starts from main as last fetched, and says so until a fetch works.
	gitIn(t, home, "remote", "set-url", "origin", filepath.Join(t.TempDir(), "gone"))
	two, err := b.sessions.Start(ctx, StartRequest{Workspace: b.workspace.ID, Provider: "claude", Title: "Offline start", Mode: "manual", OwnFolder: true})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := repos.SessionStatus(ctx, two.ID); err != nil || !got.Stale || got.Behind != 0 {
		t.Fatalf("a folder made offline reads %+v, %v; want stale and level with main as last fetched", got, err)
	}
	gitIn(t, home, "remote", "set-url", "origin", origin)
	b.backend.freshened.Delete(b.workspace.ID)
	if err := repos.Freshen(ctx, b.workspace.ID); err != nil {
		t.Fatal(err)
	}
	if got, err := repos.SessionStatus(ctx, two.ID); err != nil || got.Stale || got.Behind != 1 {
		t.Errorf("once main is fetched again the folder reads %+v, %v; want not stale and 1 behind", got, err)
	}
	for _, s := range []Session{one, two} {
		if _, err := b.sessions.End(ctx, s.ID); err != nil {
			t.Fatal(err)
		}
		gone(t, ctx, s.ID, b.backend.Socket)
	}
}

// GitHub updates the PR in another clone. The local branch must stay put
// until the person syncs it, even with a dirty working tree.
func TestGitHubUpdateAndSquashMerge(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	b, _, _ := delegating(t, ctx)
	b.backend.Preferences = integration.Load(t.TempDir(), b.backend.Launcher.Executable)
	repos := &Repositories{Backend: b.backend}
	home, origin, other := b.workspace.Path, t.TempDir(), t.TempDir()
	gitIn(t, origin, "init", "-q", "--bare", "-b", "main")
	gitIn(t, home, "init", "-q", "-b", "main")
	writeIn(t, home, "base", "base")
	gitIn(t, home, "add", ".")
	gitIn(t, home, "commit", "-qm", "base")
	gitIn(t, home, "remote", "add", "origin", origin)
	gitIn(t, home, "push", "-q", "origin", "main")
	one, err := b.sessions.Start(ctx, StartRequest{Workspace: b.workspace.ID, Provider: "claude", Title: "PR", Mode: "manual", OwnFolder: true})
	if err != nil {
		t.Fatal(err)
	}
	tree, err := b.backend.Store.SessionWorktree(ctx, one.ID)
	if err != nil {
		t.Fatal(err)
	}
	head := func(dir string) string {
		t.Helper()
		out, err := exec.Command("git", "-C", dir, "rev-parse", "HEAD").Output()
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(string(out))
	}
	commit := func(dir, name string) {
		t.Helper()
		writeIn(t, dir, name, name)
		gitIn(t, dir, "add", name)
		gitIn(t, dir, "commit", "-qm", name)
	}
	commit(tree.Path, "feature")
	local := head(tree.Path)
	gitIn(t, tree.Path, "push", "-q", "origin", "HEAD")
	gitIn(t, other, "clone", "-q", origin, ".")
	commit(other, "upstream")
	gitIn(t, other, "push", "-q", "origin", "main")
	gitIn(t, other, "checkout", "-q", tree.Branch)
	gitIn(t, other, "merge", "-q", "--no-edit", "main")
	gitIn(t, other, "push", "-q", "origin", "HEAD")
	tip := head(other)
	_, err = b.backend.Store.LinkPR(ctx, storage.LinkedPR{Session: one.ID, Workspace: tree.Workspace, Number: 72, Repo: "org/repo", Branch: "refs/heads/" + tree.Branch, State: "OPEN", HeadSHA: tip})
	if err != nil {
		t.Fatal(err)
	}
	if err := repos.Freshen(ctx, tree.Workspace); err != nil {
		t.Fatal(err)
	}
	check := func(behind int, sync bool) {
		t.Helper()
		got, err := repos.SessionStatus(ctx, one.ID)
		if err != nil || got.Behind != behind || got.PullAhead != sync {
			t.Fatalf("status %+v, %v; want behind %d and sync %v", got, err, behind, sync)
		}
	}
	writeIn(t, tree.Path, "base", "unsaved")
	check(1, true)
	if head(tree.Path) != local {
		t.Fatal("reading status moved the local branch")
	}
	if data, err := os.ReadFile(filepath.Join(tree.Path, "base")); err != nil || string(data) != "unsaved" {
		t.Fatal("local edit lost")
	}
	gitIn(t, tree.Path, "merge", "--ff-only", tip)
	check(0, false)
	gitIn(t, other, "checkout", "-q", "main")
	gitIn(t, other, "merge", "--squash", tree.Branch)
	gitIn(t, other, "commit", "-qm", "squashed")
	gitIn(t, other, "push", "-q", "origin", "main")
	gitIn(t, home, "fetch", "origin", "main")
	check(0, false)
	commit(other, "next")
	gitIn(t, other, "push", "-q", "origin", "main")
	gitIn(t, home, "fetch", "origin", "main")
	check(2, false)
}
