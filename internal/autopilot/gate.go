package autopilot

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/AMohamed0/relay/internal/repo"
)

// How many lines outside tests a change needs before Relay has it checked
// ahead of a push. Each check is a whole session on the most capable models, so a
// bug fix or a small change gets none. A change that was checked is checked
// again only once it has grown by as much.
const (
	reviewMinLines   = 200
	securityMinLines = 50
)

// DiffAssessment summarizes whether a Git diff warrants automatic cross-model
// code review or security auditing.
type DiffAssessment struct {
	CodeFiles int
	CodeLines int
	// Size is CodeLines without the lines of tests.
	Size            int
	ChangedPaths    []string
	NeedsReview     bool
	NeedsSecurity   bool
	SecurityReasons []string
	// Repository is false when Git did not say what changed.
	Repository bool
	// Revision is the commit that is checked out.
	Revision string
	// Since is the commit the changes are counted from. Empty means the last one.
	Since string
	// Unread is why some file's added lines could not be read. A diff that
	// shows no security risk may still hold one then.
	Unread error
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

// securityWords are the words in a file's path that say it guards something.
// They are matched whole, so that "author" is not "auth".
var securityWords = map[string]bool{
	"auth": true, "authn": true, "authz": true, "authenticate": true, "authentication": true, "authenticator": true,
	"authorize": true, "authorization": true, "authorizer": true,
	"login": true, "logout": true, "signin": true, "oauth": true, "oidc": true, "saml": true, "sso": true, "csrf": true, "cookie": true, "cookies": true, "token": true, "tokens": true, "jwt": true,
	"cred": true, "creds": true, "secret": true, "secrets": true, "credential": true, "credentials": true, "password": true, "passwords": true, "passwd": true,
	"crypto": true, "crypt": true, "cryptography": true, "encrypt": true, "encryption": true, "decrypt": true, "decryption": true, "tls": true, "cert": true, "certs": true, "permission": true, "permissions": true,
	"rbac": true, "acl": true, "sandbox": true, "webhook": true, "webhooks": true, "security": true,
}

// securityLines are what an added line may hold that is worth an audit, by
// the name the auditor is given. SQL counts only when it is put together from
// parts: a fixed statement cannot be injected into.
var securityLines = []struct {
	name    string
	pattern *regexp.Regexp
}{
	{"running a program", regexp.MustCompile(`\bexec\.Command|\bos/exec\b|\bchild_process\b|\bsubprocess\.|\bos\.system\(`)},
	{"running text as code", regexp.MustCompile(`\beval\(|\bnew Function\(`)},
	{"raw HTML", regexp.MustCompile(`(?i)innerHTML\b`)},
	{"SQL put together from parts", regexp.MustCompile(`(?i)\b(select\s.+\sfrom|insert\s+into|update\s+\S+\s+set|delete\s+from)\s.*(["'` + "`" + `]\s*\+|%[svq]|\$\{)`)},
	{"weaker TLS checks", regexp.MustCompile(`\bInsecureSkipVerify\b|\brejectUnauthorized\b`)},
	{"a server that listens", regexp.MustCompile(`\bListenAndServe`)},
	{"credentials", regexp.MustCompile(`(?i)\bauthorization\b|\bbearer\s|\bprivate key\b`)},
	{"open permissions", regexp.MustCompile(`--no-sandbox\b|\b0o?(777|666)\b`)},
}

// pathWord is one word of a path, whether they are parted by signs or by case.
var pathWord = regexp.MustCompile(`[A-Z]+[a-z]*|[a-z]+`)

// sensitivePath returns the word that says a path guards something, or "".
func sensitivePath(path string) string {
	before := ""
	for _, word := range pathWord.FindAllString(path, -1) {
		word = strings.ToLower(word)
		if securityWords[word] {
			return word
		}
		if before == "sign" && word == "in" {
			return "sign in"
		}
		before = word
	}
	return ""
}

// quoted lists paths for a prompt. A file may have any name, so each is
// quoted, and none can add lines of its own to what the checker is told.
func quoted(paths []string) string {
	out := make([]string, len(paths))
	for i, path := range paths {
		out[i] = strconv.Quote(path)
	}
	return strings.Join(out, ", ")
}

// isTest reports whether a path holds tests, by the names languages give them.
func isTest(path string) bool {
	lower := strings.ToLower(path)
	base := filepath.Base(lower)
	stem := strings.TrimSuffix(base, filepath.Ext(base))
	if strings.HasSuffix(stem, "_test") || strings.HasSuffix(stem, ".test") || strings.HasSuffix(stem, ".spec") || strings.HasPrefix(stem, "test_") {
		return true
	}
	for _, dir := range strings.Split(filepath.Dir(lower), "/") {
		switch dir {
		case "test", "tests", "__tests__", "testdata", "spec":
			return true
		}
	}
	return false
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

// wideLine is how much text counts as one more changed line. Code squeezed
// into a few huge lines is not a small change.
const wideLine = 1000

// sizeOf counts a diff's changed lines, which Git's status does not do for a
// huge new file.
func sizeOf(lines []repo.Line) int {
	size := 0
	for _, line := range lines {
		if line.Kind == "plus" || line.Kind == "minus" {
			size += 1 + len(line.Text)/wideLine
		}
	}
	return size
}

// InspectDiff classifies a repository's changed files and optional per-file
// diff lines for automatic review and security gating.
func InspectDiff(state repo.State, diffs map[string][]repo.Line) DiffAssessment {
	var out DiffAssessment
	out.Repository = state.Repository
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
		changed := max(f.Added+f.Removed, sizeOf(diffs[f.Path]))
		out.CodeFiles++
		out.CodeLines += changed
		out.ChangedPaths = append(out.ChangedPaths, f.Path)

		// Tests make no change larger or riskier.
		if isTest(f.Path) {
			continue
		}
		out.Size += changed

		if word := sensitivePath(f.Path); word != "" {
			addReason(fmt.Sprintf("path %q matches %q", f.Path, word))
		}
		for _, line := range diffs[f.Path] {
			if line.Kind != "plus" {
				continue
			}
			for _, look := range securityLines {
				if look.pattern.MatchString(line.Text) {
					addReason(fmt.Sprintf("%q adds %s", f.Path, look.name))
				}
			}
		}
	}
	out.NeedsReview = out.Size >= reviewMinLines
	out.NeedsSecurity = out.Size >= securityMinLines && len(out.SecurityReasons) > 0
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

// inspectDir reads Git status, fingerprint, and added lines for code files in
// dir. Outside a Git repo or without git on PATH
// it returns a zero assessment and empty fingerprint. Changes that are on
// main already are left out.
func (e *Engine) inspectDir(ctx context.Context, dir, since string) (DiffAssessment, string, error) {
	git := e.gitPath()
	if git == "" || dir == "" {
		return DiffAssessment{}, "", nil
	}
	reader := repo.Reader{Git: git}
	// A push takes the whole repository along, not only the folder of it that
	// is the workspace.
	dir = reader.Root(ctx, dir)
	since = reader.Unmerged(ctx, dir, since)
	state, err := reader.StatusSince(ctx, dir, since)
	if err != nil || !state.Repository || len(state.Files) == 0 {
		return DiffAssessment{Repository: state.Repository}, "", err
	}
	fp, err := reader.Fingerprint(ctx, dir)
	if err == nil && fp == "" {
		err = errors.New("autopilot: Git stopped answering for " + dir)
	}
	if err != nil {
		return DiffAssessment{}, "", err
	}
	diffs := map[string][]repo.Line{}
	var unread error
	var partly []string
	for _, f := range state.Files {
		if !isCodeFile(f.Path) {
			continue
		}
		lines, whole, err := reader.WholeDiff(ctx, dir, since, f.Path)
		diffs[f.Path] = lines
		if err != nil {
			unread = errors.Join(unread, err)
		} else if !whole && !isTest(f.Path) {
			partly = append(partly, f.Path)
		}
	}
	assess := InspectDiff(state, diffs)
	// What cannot be read here may hold anything, however often it is tried.
	for _, path := range partly {
		assess.NeedsSecurity = true
		assess.SecurityReasons = append(assess.SecurityReasons, fmt.Sprintf("%q is too large to read in full", path))
	}
	assess.Since, assess.Unread, assess.Revision = since, unread, state.Revision
	return assess, fp, nil
}
