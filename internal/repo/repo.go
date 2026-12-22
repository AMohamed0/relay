// Package repo reads what Git knows about a workspace folder: its branch, the
// commit it has checked out and the files changed since that commit. It only
// ever reads.
package repo

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// State is a folder's Git state.
type State struct {
	// Repository is false when the folder is not inside a Git repository.
	Repository bool
	// Branch is the checked-out branch, or empty when HEAD is detached.
	Branch string
	// Revision is the commit that is checked out, by its full ID. It is empty
	// in a repository that has no commit yet.
	Revision string
	// Files are the files that differ from the last commit, by path.
	Files []File
}

// File is one changed file.
type File struct {
	Path string
	// Kind is modified, added, deleted, renamed or untracked.
	Kind string
	// Added and Removed count lines. They are zero for binary files.
	Added, Removed int
}

// Reader runs Git.
type Reader struct {
	// Git is the absolute path of the git program.
	Git string
}

// maxUntracked keeps Relay from counting the lines of a huge new file.
const maxUntracked = 1 << 20

// quiet switches off what a folder's own Git settings could have Git run
// while Relay only looks: the file system monitor that "git status" asks, and
// hooks. A folder is looked at as soon as it is opened as a workspace, before
// anyone has said they trust what is in it. A clean filter the folder names
// for some of its files cannot be switched off this way, and still runs when
// Git has to compare such a file.
var quiet = []string{"-c", "core.fsmonitor=false", "-c", "core.hooksPath=/dev/null"}

func (r Reader) run(ctx context.Context, dir string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, r.Git, append(append([]string{"-C", dir, "--no-optional-locks"}, quiet...), args...)...)
	// Never wait for a password or an editor: this only reads.
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("repo: git %s: %w: %s", args[0], err, strings.TrimSpace(stderr.String()))
	}
	return out, nil
}

// Origin returns the remote URL and the fully qualified branch for this
// checkout, or two empty strings without an origin or on a detached HEAD.
// The URL may contain credentials. Never log it or return it to the window.
func (r Reader) Origin(ctx context.Context, dir string) (remote, ref string) {
	head, err := r.run(ctx, dir, "symbolic-ref", "-q", "HEAD")
	if err != nil || !bytes.HasPrefix(head, []byte("refs/heads/")) {
		return "", ""
	}
	url, err := r.run(ctx, dir, "remote", "get-url", "origin")
	if err != nil {
		return "", ""
	}
	return strings.TrimSuffix(string(url), "\n"), strings.TrimSuffix(string(head), "\n")
}

// Status reads the folder's branch and changed files.
func (r Reader) Status(ctx context.Context, dir string) (State, error) {
	return r.StatusSince(ctx, dir, "")
}

// StatusSince reads the folder's branch and the files that differ from the
// commit since, committed or not. An empty since means the last commit. A
// folder made for one session compares with the commit it started from, so
// that the session's own commits stay in its changes.
func (r Reader) StatusSince(ctx context.Context, dir, since string) (State, error) {
	if since != "" && !Commit(since) {
		return State{}, errors.New("repo: a starting point must be a full commit ID")
	}
	if inside, err := r.run(ctx, dir, "rev-parse", "--is-inside-work-tree"); err != nil || strings.TrimSpace(string(inside)) != "true" {
		var exit *exec.ExitError
		if err == nil || errors.As(err, &exit) {
			return State{}, nil
		}
		return State{}, err
	}
	state := State{Repository: true, Files: []File{}}
	// The branch has a name even before its first commit. A detached HEAD has none.
	if branch, err := r.run(ctx, dir, "symbolic-ref", "--short", "-q", "HEAD"); err == nil {
		state.Branch = strings.TrimSpace(string(branch))
	}
	base, revision, err := r.base(ctx, dir)
	if err != nil {
		return State{}, err
	}
	state.Revision = revision
	if since != "" {
		base = since
	}
	// Kinds and line counts come from the same comparison, so a rename is a
	// rename in both. Paths are relative to dir, as a diff of one is asked
	// for, and a change outside dir is left out.
	names, err := r.run(ctx, dir, "diff", "--no-ext-diff", "--no-textconv", "--relative", "--name-status", "-z", "-M", base)
	if err != nil {
		return State{}, err
	}
	byPath := map[string]int{}
	fields := strings.Split(string(names), "\x00")
	for i := 0; i+1 < len(fields); i += 2 {
		letter, path := fields[i], fields[i+1]
		kind := map[byte]string{'A': "added", 'D': "deleted", 'R': "renamed", 'C': "added"}[letter[0]]
		if kind == "" {
			kind = "modified"
		}
		if (letter[0] == 'R' || letter[0] == 'C') && i+2 < len(fields) {
			// A rename or copy lists the old path, then the new one.
			path = fields[i+2]
			i++
		}
		byPath[path] = len(state.Files)
		state.Files = append(state.Files, File{Path: path, Kind: kind})
	}
	counts, err := r.run(ctx, dir, "diff", "--no-ext-diff", "--no-textconv", "--relative", "--numstat", "-z", "-M", base)
	if err != nil {
		return State{}, err
	}
	fields = strings.Split(string(counts), "\x00")
	for i := 0; i < len(fields); i++ {
		parts := strings.SplitN(fields[i], "\t", 3)
		if len(parts) != 3 {
			continue
		}
		path := parts[2]
		if path == "" && i+2 < len(fields) {
			path = fields[i+2]
			i += 2
		}
		if at, ok := byPath[path]; ok {
			// A binary file's counts are dashes, which leave these at zero.
			state.Files[at].Added, _ = strconv.Atoi(parts[0])
			state.Files[at].Removed, _ = strconv.Atoi(parts[1])
		}
	}
	// Files Git does not track yet are in no comparison. Ignored files stay out.
	others, err := r.run(ctx, dir, "ls-files", "--others", "--exclude-standard", "-z")
	if err != nil {
		return State{}, err
	}
	for _, path := range strings.Split(string(others), "\x00") {
		if path != "" {
			state.Files = append(state.Files, File{Path: path, Kind: "untracked", Added: countLines(filepath.Join(dir, path))})
		}
	}
	return state, nil
}

// Commit reports whether s is a full commit ID, SHA-1 or SHA-256. Only such
// an ID is given to Git as a starting point, so it can never be read as an
// option or a range.
func Commit(s string) bool {
	if len(s) != 40 && len(s) != 64 {
		return false
	}
	for _, c := range s {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// Head returns the full ID of the commit checked out in dir.
func (r Reader) Head(ctx context.Context, dir string) (string, error) {
	out, err := r.run(ctx, dir, "rev-parse", "--verify", "-q", "HEAD^{commit}")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

// MainBranch names the repository's main branch: the one origin calls its
// own, else main or master where Git has either. It is "" when the
// repository has none.
func (r Reader) MainBranch(ctx context.Context, dir string) string {
	if out, err := r.run(ctx, dir, "symbolic-ref", "-q", "refs/remotes/origin/HEAD"); err == nil {
		if branch, ok := strings.CutPrefix(strings.TrimSpace(string(out)), "refs/remotes/origin/"); ok && branch != "" && branch != "HEAD" {
			return branch
		}
	}
	for _, branch := range []string{"main", "master"} {
		for _, ref := range []string{"refs/remotes/origin/", "refs/heads/"} {
			if _, err := r.run(ctx, dir, "rev-parse", "--verify", "-q", ref+branch+"^{commit}"); err == nil {
				return branch
			}
		}
	}
	return ""
}

// Behind counts the commits on origin's main branch, as Git last fetched it,
// that HEAD in dir does not have. ok is false when there is no origin main
// to compare with.
func (r Reader) Behind(ctx context.Context, dir string) (count int, branch string, ok bool) {
	branch = r.MainBranch(ctx, dir)
	if branch == "" {
		return 0, "", false
	}
	out, err := r.run(ctx, dir, "rev-list", "--count", "HEAD..refs/remotes/origin/"+branch)
	if err != nil {
		return 0, branch, false
	}
	count, err = strconv.Atoi(strings.TrimSpace(string(out)))
	return count, branch, err == nil
}

// CommitTime returns when a commit was made, by its committer's clock.
func (r Reader) CommitTime(ctx context.Context, dir, commit string) (time.Time, error) {
	if !Commit(commit) {
		return time.Time{}, errors.New("repo: a commit time needs a full commit ID")
	}
	out, err := r.run(ctx, dir, "rev-list", "--max-count=1", "--timestamp", commit)
	if err != nil {
		return time.Time{}, err
	}
	stamp, _, _ := strings.Cut(strings.TrimSpace(string(out)), " ")
	seconds, err := strconv.ParseInt(stamp, 10, 64)
	if err != nil {
		return time.Time{}, fmt.Errorf("repo: commit time: %w", err)
	}
	return time.Unix(seconds, 0), nil
}

// MergeBase returns the newest commit that HEAD in dir shares with other.
func (r Reader) MergeBase(ctx context.Context, dir, other string) (string, error) {
	if !Commit(other) {
		return "", errors.New("repo: a merge base needs a full commit ID")
	}
	out, err := r.run(ctx, dir, "merge-base", "HEAD", other)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

// Root returns the top folder of the repository dir is in, or dir itself
// when Git does not say.
func (r Reader) Root(ctx context.Context, dir string) string {
	out, err := r.run(ctx, dir, "rev-parse", "--show-toplevel")
	if root := strings.TrimSuffix(string(out), "\n"); err == nil && root != "" {
		return root
	}
	return dir
}

// Unmerged returns where the work in dir that origin's main branch does not
// have starts: since, or the newest commit shared with main when that came
// later, as it does once main was merged into the branch or the branch into
// main. It is since when there is no origin main to compare with. An empty
// since means the work has no recorded start.
func (r Reader) Unmerged(ctx context.Context, dir, since string) string {
	branch := r.MainBranch(ctx, dir)
	if branch == "" {
		return since
	}
	out, err := r.run(ctx, dir, "merge-base", "HEAD", "refs/remotes/origin/"+branch)
	shared := strings.TrimSpace(string(out))
	if err != nil || !Commit(shared) {
		return since
	}
	if since != "" && !r.Ancestor(ctx, dir, since, shared) {
		return since
	}
	return shared
}

// Pending returns the files whose changes in dir origin's main branch does not
// have yet, sorted. What came in from main is left out, and so is a file that
// is the same there by now, as after a squash merge. A renamed file counts
// under both names, since either can be in the way of someone else's change.
func (r Reader) Pending(ctx context.Context, dir, since string) ([]string, error) {
	start := r.Unmerged(ctx, dir, since)
	if start == "" {
		var err error
		if start, _, err = r.base(ctx, dir); err != nil {
			return nil, err
		}
	}
	changed, err := r.differing(ctx, dir, start)
	if err != nil {
		return nil, err
	}
	if branch := r.MainBranch(ctx, dir); branch != "" {
		// Without an origin there is no main to compare with.
		if apart, err := r.differing(ctx, dir, "refs/remotes/origin/"+branch); err == nil {
			changed = slices.DeleteFunc(changed, func(path string) bool { return !slices.Contains(apart, path) })
		}
	}
	others, err := r.run(ctx, dir, "ls-files", "--others", "--exclude-standard", "-z")
	if err != nil {
		return nil, err
	}
	changed = append(changed, split(others)...)
	slices.Sort(changed)
	return slices.Compact(changed), nil
}

// differing lists the tracked files in dir that are not as they are in base.
func (r Reader) differing(ctx context.Context, dir, base string) ([]string, error) {
	out, err := r.run(ctx, dir, "diff", "--no-ext-diff", "--no-textconv", "--relative", "--no-renames", "--name-only", "-z", base, "--")
	if err != nil {
		return nil, err
	}
	return split(out), nil
}

// split takes apart paths that Git ended with a zero byte each.
func split(paths []byte) []string {
	return slices.DeleteFunc(strings.Split(string(paths), "\x00"), func(path string) bool { return path == "" })
}

// Ancestor reports whether the commit earlier is in the history of later.
func (r Reader) Ancestor(ctx context.Context, dir, earlier, later string) bool {
	if !Commit(earlier) || !Commit(later) {
		return false
	}
	_, err := r.run(ctx, dir, "merge-base", "--is-ancestor", earlier, later)
	return err == nil
}

// base is what the working tree is compared with: the last commit, or the
// empty tree in a repository that has no commit yet. With a commit it also
// returns that commit's ID.
func (r Reader) base(ctx context.Context, dir string) (base, revision string, err error) {
	if head, err := r.run(ctx, dir, "rev-parse", "--verify", "-q", "HEAD"); err == nil {
		return "HEAD", strings.TrimSpace(string(head)), nil
	}
	empty, err := r.run(ctx, dir, "hash-object", "-t", "tree", os.DevNull)
	if err != nil {
		return "", "", err
	}
	return strings.TrimSpace(string(empty)), "", nil
}

// Patch returns tracked edits, including staged changes, without invoking
// a custom diff program or text converter. Untracked files stay private.
func (r Reader) Patch(ctx context.Context, dir string) (string, error) {
	base, _, err := r.base(ctx, dir)
	if err != nil {
		return "", err
	}
	data, err := r.run(ctx, dir, "diff", "--no-color", "--no-ext-diff", "--no-textconv", "--unified=1", base)
	return string(data[:min(16000, len(data))]), err
}

// Fingerprint returns a digest of the folder's content as Git sees it: the
// commit that is checked out and everything that differs from it, tracked or
// not. Two readings with the same digest saw the same content, so a preview
// made from one still holds at the other. The changed files and their line
// counts cannot say that: an edit can leave both as they were. It is empty
// outside a repository.
func (r Reader) Fingerprint(ctx context.Context, dir string) (string, error) {
	if inside, err := r.run(ctx, dir, "rev-parse", "--is-inside-work-tree"); err != nil || strings.TrimSpace(string(inside)) != "true" {
		var exit *exec.ExitError
		if err == nil || errors.As(err, &exit) {
			return "", nil
		}
		return "", err
	}
	base, revision, err := r.base(ctx, dir)
	if err != nil {
		return "", err
	}
	// The person's own diff tools and filters are left out: the digest has to
	// come from the files alone.
	changes, err := r.run(ctx, dir, "diff", "--binary", "--no-color", "--no-ext-diff", "--no-textconv", base)
	if err != nil {
		return "", err
	}
	others, err := r.run(ctx, dir, "ls-files", "--others", "--exclude-standard", "-z")
	if err != nil {
		return "", err
	}
	digest := sha256.New()
	fmt.Fprintf(digest, "revision %s\nchanges %d\n", revision, len(changes))
	digest.Write(changes)
	for _, path := range strings.Split(string(others), "\x00") {
		if path == "" {
			continue
		}
		content, err := contentDigest(filepath.Join(dir, path))
		if err != nil {
			return "", err
		}
		fmt.Fprintf(digest, "untracked %q %s\n", path, content)
	}
	return hex.EncodeToString(digest.Sum(nil)), nil
}

// contentDigest is a digest of one new file: of its bytes, or of where it
// points when it is a symbolic link. A file that went away while this ran
// has none, which differs from any reading that still saw it.
func contentDigest(path string) (string, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return "gone", nil
	}
	if err != nil {
		return "", fmt.Errorf("repo: %w", err)
	}
	digest := sha256.New()
	switch {
	case info.Mode()&os.ModeSymlink != 0:
		target, err := os.Readlink(path)
		if err != nil {
			return "", fmt.Errorf("repo: %w", err)
		}
		fmt.Fprintf(digest, "link %s", target)
	case info.Mode().IsRegular():
		file, err := os.Open(path)
		if err != nil {
			return "", fmt.Errorf("repo: %w", err)
		}
		defer file.Close()
		if _, err := io.Copy(digest, file); err != nil {
			return "", fmt.Errorf("repo: %w", err)
		}
	default:
		// A folder Git lists whole, such as another repository inside this one.
		fmt.Fprintf(digest, "other %s", info.Mode().Type())
	}
	return hex.EncodeToString(digest.Sum(nil)), nil
}

// countLines counts the lines of a new file, or returns zero for one that is
// large, unreadable or not text.
func countLines(path string) int {
	// Only a plain file is read. A link could lead out of the folder, and a
	// pipe or a device would never finish being read.
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxUntracked {
		return 0
	}
	data, err := os.ReadFile(path)
	if err != nil || bytes.IndexByte(data, 0) >= 0 {
		return 0
	}
	lines := bytes.Count(data, []byte("\n"))
	if len(data) > 0 && data[len(data)-1] != '\n' {
		lines++
	}
	return lines
}

// Line is one line of a file's diff.
type Line struct {
	// Kind is context, plus, minus or hunk.
	Kind string
	// Old and New are the line's numbers before and after, or zero.
	Old, New int
	Text     string
}

// maxDiff keeps one file's diff to a size the window can show.
const maxDiff = 2000

// maxWhole is the largest new file WholeDiff reads.
const maxWhole = 16 << 20

// errTooLarge means a new file is over the size its reader takes.
var errTooLarge = errors.New("repo: this new file is too large to read")

// Diff returns a changed file's lines against the last commit. A new file
// that Git does not track yet comes back whole, as added lines.
func (r Reader) Diff(ctx context.Context, dir, path string) ([]Line, error) {
	return r.DiffSince(ctx, dir, "", path)
}

// DiffSince returns a changed file's lines against the commit since, or the
// last commit when since is empty. It stops where the window does: a long
// diff is cut short, and a huge new file is only named as one.
func (r Reader) DiffSince(ctx context.Context, dir, since, path string) ([]Line, error) {
	lines, err := r.diff(ctx, dir, since, path, maxDiff, maxUntracked)
	if errors.Is(err, errTooLarge) {
		return tooLarge, nil
	}
	return lines, err
}

// WholeDiff is DiffSince with nothing left out, for deciding on a change
// rather than showing it. It reports false for a new file too large to read.
func (r Reader) WholeDiff(ctx context.Context, dir, since, path string) (lines []Line, whole bool, err error) {
	lines, err = r.diff(ctx, dir, since, path, math.MaxInt, maxWhole)
	if errors.Is(err, errTooLarge) {
		return nil, false, nil
	}
	return lines, err == nil, err
}

// diff reads at most limit lines, and no new file over size bytes. With no
// limit on the lines there is none on the length of one either.
func (r Reader) diff(ctx context.Context, dir, since, path string, limit int, size int64) ([]Line, error) {
	if filepath.IsAbs(path) || strings.HasPrefix(filepath.Clean(path), "..") {
		return nil, errors.New("repo: a diff needs a path inside the folder")
	}
	if since != "" && !Commit(since) {
		return nil, errors.New("repo: a starting point must be a full commit ID")
	}
	base, _, err := r.base(ctx, dir)
	if err != nil {
		return nil, err
	}
	if since != "" {
		base = since
	}
	out, err := r.run(ctx, dir, "diff", "--no-color", "--no-ext-diff", "--no-textconv", "-M", base, "--", path)
	if err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return untracked(filepath.Join(dir, path), limit, size)
	}
	lines := []Line{}
	var old, new int
	longest := 1 << 20
	if limit == math.MaxInt {
		longest = len(out) + 1
	}
	scanner := bufio.NewScanner(bytes.NewReader(out))
	scanner.Buffer(nil, longest)
	started := false
	for len(lines) < limit && scanner.Scan() {
		text := scanner.Text()
		switch {
		case strings.HasPrefix(text, "@@"):
			started = true
			old, new = hunkStart(text)
			lines = append(lines, Line{Kind: "hunk", Text: text})
		case !started:
		case strings.HasPrefix(text, "+"):
			lines = append(lines, Line{Kind: "plus", New: new, Text: text[1:]})
			new++
		case strings.HasPrefix(text, "-"):
			lines = append(lines, Line{Kind: "minus", Old: old, Text: text[1:]})
			old++
		case strings.HasPrefix(text, " "):
			lines = append(lines, Line{Kind: "context", Old: old, New: new, Text: text[1:]})
			old++
			new++
		}
	}
	return lines, scanner.Err()
}

// hunkStart reads the first old and new line numbers from "@@ -a,b +c,d @@".
func hunkStart(header string) (old, new int) {
	for _, field := range strings.Fields(header) {
		number, _, _ := strings.Cut(strings.TrimLeft(field, "-+"), ",")
		switch {
		case strings.HasPrefix(field, "-"):
			old, _ = strconv.Atoi(number)
		case strings.HasPrefix(field, "+"):
			new, _ = strconv.Atoi(number)
		}
	}
	return old, new
}

// tooLarge stands in for the lines of a new file that is not shown.
var tooLarge = []Line{{Kind: "hunk", Text: "This new file is too large to show."}}

// untracked reads a new file as added lines, at most limit of them. A text
// file over size bytes is errTooLarge.
func untracked(path string, limit int, size int64) ([]Line, error) {
	info, err := os.Lstat(path)
	if err != nil || info.IsDir() {
		// A file that went away since it was listed has no lines to show.
		return []Line{}, nil //nolint:nilerr
	}
	if !info.Mode().IsRegular() {
		// A link is not followed, wherever it leads, and nothing else can be read as text.
		return []Line{{Kind: "hunk", Text: "This new file is a link or a special file, and is not shown."}}, nil
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("repo: %w", err)
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, size+1))
	if err != nil {
		return nil, fmt.Errorf("repo: %w", err)
	}
	if bytes.IndexByte(data, 0) >= 0 {
		return []Line{{Kind: "hunk", Text: "This new file is not text."}}, nil
	}
	if int64(len(data)) > size {
		return nil, errTooLarge
	}
	lines := []Line{}
	for i, text := range strings.Split(strings.TrimSuffix(string(data), "\n"), "\n") {
		if i >= limit {
			break
		}
		lines = append(lines, Line{Kind: "plus", New: i + 1, Text: text})
	}
	return lines, nil
}

// Change returns a folder's change since a commit as one patch, for a model
// to read: committed and uncommitted edits, and each new file Git does not
// track yet in full. A custom diff program or text converter is never run.
// A patch longer than limit bytes is cut there, and cut says so.
func (r Reader) Change(ctx context.Context, dir, since string, limit int) (patch string, cut bool, err error) {
	if !Commit(since) {
		return "", false, errors.New("repo: a change needs the full commit it started from")
	}
	tracked, err := r.run(ctx, dir, "diff", "--no-color", "--no-ext-diff", "--no-textconv", "-M", since)
	if err != nil {
		return "", false, err
	}
	var out strings.Builder
	out.Write(tracked)
	others, err := r.run(ctx, dir, "ls-files", "--others", "--exclude-standard", "-z")
	if err != nil {
		return "", false, err
	}
	for _, path := range strings.Split(string(others), "\x00") {
		if path == "" || out.Len() > limit {
			continue
		}
		lines, err := untracked(filepath.Join(dir, path), maxDiff, maxUntracked)
		if errors.Is(err, errTooLarge) {
			lines, err = tooLarge, nil
		}
		if err != nil {
			return "", false, err
		}
		fmt.Fprintf(&out, "diff --git a/%s b/%s\nnew file, not added to Git yet\n--- /dev/null\n+++ b/%s\n", path, path, path)
		for _, line := range lines {
			if line.Kind == "hunk" {
				out.WriteString(line.Text + "\n")
				continue
			}
			out.WriteString("+" + line.Text + "\n")
		}
	}
	whole := out.String()
	if len(whole) <= limit {
		return whole, false, nil
	}
	// Cut at a line's end, so no line arrives half read.
	end := strings.LastIndexByte(whole[:limit], '\n') + 1
	return whole[:end], true, nil
}
