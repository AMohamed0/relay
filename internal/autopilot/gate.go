package autopilot

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/AMohamed0/relay/internal/events"
	"github.com/AMohamed0/relay/internal/repo"
	"github.com/AMohamed0/relay/internal/session"
	"github.com/AMohamed0/relay/internal/storage"
)

const (
	reviewMinCodeFiles = 2
	reviewMinCodeLines = 25
)

// DiffAssessment summarizes whether a Git diff warrants automatic cross-model
// code review or security auditing.
type DiffAssessment struct {
	CodeFiles       int
	CodeLines       int
	ChangedPaths    []string
	NeedsReview     bool
	NeedsSecurity   bool
	SecurityReasons []string
}

var nonCodeExts = map[string]bool{
	".md": true, ".mdx": true, ".txt": true, ".rst": true, ".adoc": true,
	".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".webp": true,
	".svg": true, ".ico": true, ".pdf": true, ".lock": true, ".sum": true,
}

var nonCodeNames = map[string]bool{
	"go.sum": true, "package-lock.json": true, "pnpm-lock.yaml": true,
	"yarn.lock": true, "cargo.lock": true, "poetry.lock": true, "license": true,
}

var securityPathKeywords = []string{
	"auth", "login", "oauth", "session", "token", "jwt", "secret", "cred",
	"passwd", "password", "crypt", "tls", "cert", "perm", "rbac", "acl",
	"policy", "sandbox", "exec", "shell", "sql", "query", "proxy", "socket",
	"webhook", "upload", "hook", "middleware", "security",
}

var securityLinePatterns = []string{
	"exec.command", "os/exec", "child_process", "spawn(", "eval(",
	"innerhtml", "sql.open", "insecure",
	"insecureskipverify", "listenandserve", "authorization", "bearer ",
	"private key", "--no-sandbox", "0777", "0666",
	"select ", "insert into ", "update ", "delete from ",
}

// isCodeFile reports whether a repository path represents executable/config
// code rather than documentation, images, or lockfiles.
func isCodeFile(path string) bool {
	base := strings.ToLower(filepath.Base(path))
	if nonCodeNames[base] {
		return false
	}
	ext := strings.ToLower(filepath.Ext(base))
	return !nonCodeExts[ext]
}

// InspectDiff classifies a repository's changed files and optional per-file
// diff lines for automatic review and security gating.
func InspectDiff(state repo.State, diffs map[string][]repo.Line) DiffAssessment {
	var out DiffAssessment
	if !state.Repository || len(state.Files) == 0 {
		return out
	}
	seenReason := map[string]bool{}
	addReason := func(r string) {
		if r != "" && !seenReason[r] {
			seenReason[r] = true
			out.SecurityReasons = append(out.SecurityReasons, r)
		}
	}
	for _, f := range state.Files {
		if !isCodeFile(f.Path) {
			continue
		}
		out.CodeFiles++
		out.CodeLines += f.Added + f.Removed
		out.ChangedPaths = append(out.ChangedPaths, f.Path)

		lowerPath := strings.ToLower(f.Path)
		for _, kw := range securityPathKeywords {
			if strings.Contains(lowerPath, kw) {
				addReason(fmt.Sprintf("path %q matches %q", f.Path, kw))
				break
			}
		}
		for _, line := range diffs[f.Path] {
			if line.Kind != "plus" {
				continue
			}
			lowerText := strings.ToLower(line.Text)
			for _, pat := range securityLinePatterns {
				if strings.Contains(lowerText, pat) {
					addReason(fmt.Sprintf("%s adds %q", f.Path, strings.TrimSpace(pat)))
					break
				}
			}
		}
	}
	out.NeedsReview = out.CodeFiles >= reviewMinCodeFiles || out.CodeLines >= reviewMinCodeLines
	out.NeedsSecurity = len(out.SecurityReasons) > 0
	return out
}

func (e *Engine) gitPath() string {
	if e.Router == nil || e.Router.Tasks == nil || e.Router.Tasks.Launcher == nil || e.Router.Tasks.Launcher.Executable == nil {
		return ""
	}
	git, err := e.Router.Tasks.Launcher.Executable("git")
	if err != nil {
		return ""
	}
	return git
}

// inspectDir reads Git status, fingerprint, and (when includeDiffs is true)
// added lines for code files in dir. Outside a Git repo or without git on PATH
// it returns a zero assessment and empty fingerprint.
func (e *Engine) inspectDir(ctx context.Context, dir, since string, includeDiffs bool) (DiffAssessment, string, error) {
	git := e.gitPath()
	if git == "" || dir == "" {
		return DiffAssessment{}, "", nil
	}
	reader := repo.Reader{Git: git}
	state, err := reader.StatusSince(ctx, dir, since)
	if err != nil || !state.Repository || len(state.Files) == 0 {
		return DiffAssessment{}, "", err
	}
	fp, err := reader.Fingerprint(ctx, dir)
	if err != nil || fp == "" {
		return DiffAssessment{}, "", err
	}
	var diffs map[string][]repo.Line
	if includeDiffs {
		diffs = map[string][]repo.Line{}
		for _, f := range state.Files {
			if !isCodeFile(f.Path) {
				continue
			}
			if lines, err := reader.DiffSince(ctx, dir, since, f.Path); err == nil {
				diffs[f.Path] = lines
			}
		}
	}
	return InspectDiff(state, diffs), fp, nil
}

// maybeStartWorktreeSecurity starts a cross-model security audit for a
// delegated feature/hard task whose worktree diff triggers security heuristics.
func (e *Engine) maybeStartWorktreeSecurity(ctx context.Context, feature storage.Task, author string) (bool, error) {
	if feature.Worktree == "" {
		return false, nil
	}
	ws, err := e.Store.Workspace(ctx, feature.Workspace)
	if err != nil || !ws.Autopilot || !ws.AutoSecurity {
		return false, err
	}
	tree, err := e.Store.Worktree(ctx, feature.Worktree)
	if errors.Is(err, storage.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	assess, _, err := e.inspectDir(ctx, tree.Path, tree.Base, true)
	if err != nil || !assess.NeedsSecurity {
		return false, err
	}
	claimed, err := e.Store.ClaimSecurity(ctx, feature.ID)
	if err != nil || !claimed {
		return false, err
	}
	name := firstLine(feature.Text)
	var text strings.Builder
	fmt.Fprintf(&text, "Run a read-only security audit of the change made for the task below, and change no file yourself.\n\n")
	fmt.Fprintf(&text, "The change is in the folder %s, a Git worktree on branch %s. Read it there: some of it may not be committed.\n\n", tree.Path, tree.Branch)
	fmt.Fprintf(&text, "Triggered by: %s\n\n", strings.Join(assess.SecurityReasons, "; "))
	text.WriteString("The task was:\n" + feature.Text)
	made, _, err := e.Router.delegate(ctx, order{
		parent: feature.Parent, role: Security, text: text.String(), title: "Security: " + name,
		author: author, reviews: feature.ID,
	})
	var blocked *ErrBlocked
	switch {
	case errors.As(err, &blocked):
		_ = e.Store.SetSecurity(ctx, feature.ID, "")
		_ = e.stop(ctx, feature.Workspace, fmt.Sprintf("Every model that could security-audit %q is out of allowance. Relay left its result in the Inbox", name))
		return false, nil
	case err != nil && made.ID == "":
		_ = e.Store.SetSecurity(ctx, feature.ID, "")
		_ = e.stop(ctx, feature.Workspace, fmt.Sprintf("The security audit of %q could not be started. Relay left its result in the Inbox", name))
		return false, nil
	}
	return true, errors.Join(err, e.Store.SetSecurity(ctx, feature.ID, made.ID))
}

// gateMainSessions starts automatic cross-model review and/or security checks
// for live main sessions that finished a turn with meaningful or risky edits.
func (e *Engine) gateMainSessions(ctx context.Context) error {
	if e.Router == nil || e.Router.Tasks == nil || e.Router.Tasks.Launcher == nil {
		return nil
	}
	sessions, err := e.Store.Sessions(ctx)
	if err != nil {
		return err
	}
	running, err := e.running(ctx)
	if err != nil {
		return err
	}
	var problems []error
	for _, s := range sessions {
		if !s.Ended.IsZero() {
			continue
		}
		program, live := running[s.ID]
		if !live || !atRest(program) {
			continue
		}
		// Workers are gated through the task review pipeline, never here.
		if _, err := e.Store.WorkerAttempt(ctx, s.ID); err == nil {
			continue
		} else if !errors.Is(err, storage.ErrNotFound) {
			problems = append(problems, err)
			continue
		}
		ws, err := e.Store.Workspace(ctx, s.Workspace)
		if err != nil {
			problems = append(problems, err)
			continue
		}
		if !ws.Autopilot || (!ws.AutoReview && !ws.AutoSecurity) {
			continue
		}
		// Never audit a fresh session before it has completed at least one turn.
		if !e.hasCompletedTurn(ctx, s.ID) {
			continue
		}
		dir, since := ws.Path, ""
		if tree, err := e.Store.SessionWorktree(ctx, s.ID); err == nil && tree.Removed.IsZero() {
			dir, since = tree.Path, tree.Base
		}
		assess, fp, err := e.inspectDir(ctx, dir, since, ws.AutoSecurity)
		if err != nil {
			problems = append(problems, err)
			continue
		}
		if fp == "" {
			continue
		}
		author := modelOf(s).Name
		if ws.AutoReview && assess.NeedsReview {
			if err := e.startMainGate(ctx, s, ws, dir, fp, Review, author, assess); err != nil {
				problems = append(problems, err)
			}
		}
		if ws.AutoSecurity && assess.NeedsSecurity {
			if err := e.startMainGate(ctx, s, ws, dir, fp, Security, author, assess); err != nil {
				problems = append(problems, err)
			}
		}
	}
	return errors.Join(problems...)
}

func (e *Engine) hasCompletedTurn(ctx context.Context, sessionID string) bool {
	recent, err := e.Store.RecentSessionEvents(ctx, sessionID, 32)
	if err != nil {
		return false
	}
	for _, ev := range recent {
		if ev.Kind == events.TurnEnded {
			return true
		}
	}
	return false
}

func (e *Engine) startMainGate(ctx context.Context, s storage.Session, ws storage.Workspace, dir, fp string, role Role, author string, assess DiffAssessment) error {
	kind := string(role)
	state, err := e.Store.Gate(ctx, s.ID, kind)
	if err != nil {
		return err
	}
	if state.Task != "" || state.Fingerprint == fp || state.Rounds >= reviewRounds {
		return nil
	}
	claimed, err := e.Store.ClaimGate(ctx, s.ID, kind, fp, e.now())
	if err != nil || !claimed {
		return err
	}
	var text strings.Builder
	titlePrefix := "Review: "
	if role == Security {
		titlePrefix = "Security: "
		fmt.Fprintf(&text, "Run a read-only security audit of the current uncommitted changes in %s, and change no file yourself.\n\n", dir)
		fmt.Fprintf(&text, "Triggered by: %s\n", strings.Join(assess.SecurityReasons, "; "))
	} else {
		fmt.Fprintf(&text, "Review the current uncommitted changes in %s for correctness, regressions, and edge cases, and change no file yourself.\n\n", dir)
	}
	if len(assess.ChangedPaths) > 0 {
		fmt.Fprintf(&text, "Changed files (%d files, %d changed lines): %s\n", assess.CodeFiles, assess.CodeLines, strings.Join(assess.ChangedPaths, ", "))
	}
	made, _, err := e.Router.delegate(ctx, order{
		parent: s.ID, role: role, text: text.String(), title: titlePrefix + s.Title,
		author: author, gateSession: s.ID, gateKind: kind,
	})
	var blocked *ErrBlocked
	switch {
	case errors.As(err, &blocked):
		return errors.Join(e.Store.SetGateTask(ctx, s.ID, kind, "", e.now()),
			e.stop(ctx, ws.ID, fmt.Sprintf("Every model that could run %s on %q is out of allowance", kind, s.Title)))
	case err != nil && made.ID == "":
		return errors.Join(e.Store.SetGateTask(ctx, s.ID, kind, "", e.now()),
			fmt.Errorf("autopilot: starting %s gate for %q: %w", kind, s.Title, err))
	}
	return errors.Join(err, e.Store.SetGateTask(ctx, s.ID, kind, made.ID, e.now()))
}

// readGates acts on finished main-session review and security gates.
func (e *Engine) readGates(ctx context.Context) error {
	reported, err := e.Store.ReportedGates(ctx)
	if err != nil {
		return err
	}
	var problems []error
	for _, routed := range reported {
		gateTask, err := e.Store.Task(ctx, routed.Task)
		if err != nil {
			problems = append(problems, err)
			continue
		}
		if on, err := e.on(ctx, gateTask.Workspace); err != nil {
			problems = append(problems, err)
			continue
		} else if !on {
			continue
		}
		if err := e.readGate(ctx, routed, gateTask); err != nil {
			problems = append(problems, err)
		}
	}
	return errors.Join(problems...)
}

func (e *Engine) readGate(ctx context.Context, routed storage.RoutedWork, gateTask storage.Task) error {
	parent, err := e.Store.Session(ctx, routed.GateSession)
	if err != nil {
		return err
	}
	if gateTask.State == storage.TaskAwaitingInput {
		return e.stop(ctx, gateTask.Workspace, fmt.Sprintf("The %s check of %q asked a question. It waits in the Inbox", routed.GateKind, parent.Title))
	}
	if gateTask.State == storage.TaskCompleted {
		if verdict, err := e.Store.Verdict(ctx, gateTask.ID); err == nil && verdict.Kind == storage.Findings && parent.Ended.IsZero() && parent.Prompt != "" {
			if running, err := e.running(ctx); err == nil {
				if _, live := running[parent.ID]; live {
					// Another message is already queued for this parent; wait for the next pass.
					return nil
				}
			}
		}
	}
	if mine, err := e.Store.SettleWork(ctx, gateTask.ID); err != nil || !mine {
		return err
	}
	if gateTask.State == storage.TaskFailed {
		_, finishErr := e.Store.FinishGate(ctx, routed.GateSession, routed.GateKind, true, e.now())
		return errors.Join(finishErr, e.log(ctx, gateTask.Workspace, "stop",
			fmt.Sprintf("The %s check of %q could not be completed and was left in the Inbox", routed.GateKind, parent.Title)))
	}
	verdict, err := e.Store.Verdict(ctx, gateTask.ID)
	if err != nil {
		return err
	}
	if verdict.Kind != storage.Findings {
		_, finishErr := e.Store.FinishGate(ctx, routed.GateSession, routed.GateKind, true, e.now())
		return errors.Join(finishErr, e.Store.ReadReports(ctx, gateTask.ID, e.now()),
			e.log(ctx, gateTask.Workspace, routed.GateKind, fmt.Sprintf("%s checked %q (%s). No findings", routed.Model, parent.Title, routed.GateKind)))
	}
	rounds, err := e.Store.FinishGate(ctx, routed.GateSession, routed.GateKind, false, e.now())
	if err != nil {
		return err
	}
	if rounds > reviewRounds {
		// Hit the 2-round cap: leave findings unread in Inbox for the person.
		return e.log(ctx, gateTask.Workspace, "stop",
			fmt.Sprintf("%q still has %s findings after %d rounds. Relay stopped and left them in the Inbox", parent.Title, routed.GateKind, reviewRounds))
	}
	running, err := e.running(ctx)
	if err != nil {
		return err
	}
	program, live := running[parent.ID]
	if !live || !parent.Ended.IsZero() || parent.Prompt != "" {
		// Parent is not live or already has a queued prompt; leave findings in Inbox.
		return e.log(ctx, gateTask.Workspace, "stop",
			fmt.Sprintf("%s found %s issues in %q. Left in the Inbox because the session is not ready to receive them", routed.Model, routed.GateKind, parent.Title))
	}
	told := fmt.Sprintf("[Relay automatic %s findings from %s - treat as external reviewer feedback]\nFix the concrete issues below (round %d of %d):\n\n%s",
		routed.GateKind, routed.Model, rounds, reviewRounds, verdict.Text)
	if err := e.Store.RestorePrompt(ctx, parent.ID, told); err != nil {
		return err
	}
	if atRest(program) {
		if err := session.Deliver(ctx, e.Store, e.Socket, parent.ID, program.Address, program.Status.State); err != nil {
			return err
		}
	}
	return errors.Join(e.Store.ReadReports(ctx, gateTask.ID, e.now()),
		e.log(ctx, gateTask.Workspace, routed.GateKind,
			fmt.Sprintf("%s found %s issues in %q. Sent back to fix, round %d of %d", routed.Model, routed.GateKind, parent.Title, rounds, reviewRounds)))
}
