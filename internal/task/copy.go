package task

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"golang.org/x/sys/unix"

	"github.com/AMohamed0/relay/internal/repo"
	"github.com/AMohamed0/relay/internal/storage"
)

// Copy is Relay's private copy of a project that has no Git commit to start
// a session's own folder from. It is a repository under Relay's support
// folder that only this account can read. The project itself gets no
// repository, and nothing in it changes until Put is asked for.
type Copy struct {
	// Git is the git program.
	Git string
	// Dir is the repository's folder, in which nothing is ever checked out.
	// Project is the folder it is a copy of.
	Dir     string
	Project string
}

// CopyFor is the private copy of a workspace.
func CopyFor(support, workspace, program, project string) Copy {
	return Copy{Git: program, Dir: filepath.Join(support, "copies", workspace), Project: project}
}

// copyLocks has one lock for each private copy.
var copyLocks sync.Map

// Lock keeps a private copy to the caller until unlock is called. A copy
// goes with its last folder, so whoever makes folders from one keeps the
// lock from taking the copy until they are made.
func (c Copy) Lock() (unlock func()) {
	lock, _ := copyLocks.LoadOrStore(c.Dir, &sync.Mutex{})
	lock.(*sync.Mutex).Lock()
	return lock.(*sync.Mutex).Unlock
}

// leftOut are folders a tool makes again from the project, which are often
// larger than the project itself. What .gitignore lists is left out too.
var leftOut = []string{"node_modules/", ".venv/", "venv/", "__pycache__/", ".tox/", ".next/", ".gradle/", "DerivedData/", ".DS_Store"}

// ErrHolds means the project holds Relay's own copies, so that a copy of it
// would hold itself.
var ErrHolds = errors.New("task: the folder holds Relay's own files, so it is too wide to copy. Open the project's own folder instead")

// ErrSpace means the disk has no room for a folder for each side.
var ErrSpace = errors.New("task: there is not enough free space for a copy for each model")

// Take copies the project as it is now and returns the commit of the copy
// that a folder can be made from. tell hears how much there is to copy. The
// caller holds the lock.
func (c Copy) Take(ctx context.Context, tell func(files int, bytes int64)) (string, error) {
	if inside, err := holds(c.Project, c.Dir); err != nil {
		return "", err
	} else if inside {
		return "", ErrHolds
	}
	if err := os.MkdirAll(c.Dir, 0o700); err != nil {
		return "", fmt.Errorf("task: %w", err)
	}
	if err := c.setUp(ctx); err != nil {
		return "", err
	}
	files, err := c.list(ctx, c.Project)
	if err != nil {
		return "", err
	}
	var size int64
	for _, name := range files {
		if info, err := os.Lstat(filepath.Join(c.Project, name)); err == nil {
			size += info.Size()
		}
	}
	tell(len(files), size)
	// Once in the copy, and once in each side's folder.
	var disk unix.Statfs_t
	if err := unix.Statfs(c.Dir, &disk); err == nil && uint64(disk.Bsize)*disk.Bavail < 3*uint64(size) { //nolint:gosec // neither is negative
		return "", ErrSpace
	}
	tree, err := c.record(ctx, c.Project, c.index("project"), files)
	if err != nil {
		return "", err
	}
	return c.commit(ctx, tree, "The project as it was")
}

// holds reports whether a folder is, or is above, another.
func holds(folder, inner string) (bool, error) {
	folder, err := filepath.EvalSymlinks(folder)
	if err != nil {
		return false, fmt.Errorf("task: %w", err)
	}
	// The copy's own folder may not be there yet.
	for {
		if real, err := filepath.EvalSymlinks(inner); err == nil {
			inner = real
			break
		}
		if inner == filepath.Dir(inner) {
			break
		}
		inner = filepath.Dir(inner)
	}
	relative, err := filepath.Rel(folder, inner)
	return err == nil && filepath.IsLocal(relative), nil
}

// setUp makes the copy's repository, or finds the one that is there. A file
// goes in and comes out byte for byte: no filter of the project's runs, and
// no line end changes. Git never tidies it up by itself, since Relay keeps
// objects there that only it knows of, and does not compress them, which
// takes half as long for a copy that is not kept for good.
func (c Copy) setUp(ctx context.Context) error {
	if _, err := c.git(ctx, c.Dir, "", "", "init", "--quiet", "--template=", "--object-format=sha1", "--initial-branch=main"); err != nil {
		return err
	}
	for name, value := range map[string]string{"gc.auto": "0", "maintenance.auto": "false", "core.autocrlf": "false", "core.looseCompression": "0"} {
		if _, err := c.git(ctx, c.Dir, "", "", "config", name, value); err != nil {
			return err
		}
	}
	info := filepath.Join(c.Dir, ".git", "info")
	if err := os.MkdirAll(info, 0o700); err != nil {
		return fmt.Errorf("task: %w", err)
	}
	for name, text := range map[string]string{
		"exclude":    strings.Join(leftOut, "\n") + "\n",
		"attributes": "* -text -filter -ident -working-tree-encoding\n",
	} {
		if err := os.WriteFile(filepath.Join(info, name), []byte(text), 0o600); err != nil {
			return fmt.Errorf("task: %w", err)
		}
	}
	return nil
}

// index is the file in which Git remembers what it last saw in one folder,
// so that only files that changed since are read again.
func (c Copy) index(name string) string {
	return filepath.Join(c.Dir, ".git", "relay-"+name+".index")
}

// git runs one Git command on the copy. tree is the folder whose files it
// is about, and index what Git remembers of it; both are empty for a command
// about neither.
func (c Copy) git(ctx context.Context, tree, index, input string, args ...string) (string, error) {
	all := []string{"-c", "core.fsmonitor=false", "-c", "core.hooksPath=/dev/null", "-c", "user.name=Relay", "-c", "user.email=relay@localhost", "--git-dir=" + filepath.Join(c.Dir, ".git")}
	dir, env := c.Dir, []string(nil)
	if index != "" {
		dir, env = tree, []string{"GIT_INDEX_FILE=" + index}
		all = append(all, "--work-tree="+tree)
	}
	return gitFed(ctx, c.Git, dir, env, input, append(all, args...)...)
}

// list names every file in a folder that Git would not ignore. Git does not
// look inside another repository it finds there, so each of those is listed
// on its own, by the same rules and without reading its settings.
func (c Copy) list(ctx context.Context, folder string) ([]string, error) {
	var out []string
	pending := []string{""}
	for len(pending) > 0 {
		at := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		// An index that is not there: every file counts as new.
		found, err := c.git(ctx, filepath.Join(folder, at), c.index("none"), "", "ls-files", "--others", "--exclude-standard", "-z")
		if err != nil {
			return nil, err
		}
		for _, name := range split(found) {
			if strings.HasSuffix(name, "/") {
				pending = append(pending, at+name)
			} else {
				out = append(out, at+name)
			}
		}
	}
	return out, nil
}

// record stores a folder's files in the copy and returns the tree they make.
func (c Copy) record(ctx context.Context, folder, index string, files []string) (string, error) {
	// The lock is the caller's, so one that Git left is from a run cut short.
	if err := os.Remove(index + ".lock"); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", fmt.Errorf("task: %w", err)
	}
	before, err := c.git(ctx, folder, index, "", "ls-files", "-z")
	if err != nil {
		return "", err
	}
	now := make(map[string]bool, len(files))
	for _, name := range files {
		now[name] = true
	}
	var gone strings.Builder
	for _, name := range split(before) {
		if !now[name] {
			// Mode 0 takes a file out.
			gone.WriteString("0 " + strings.Repeat("0", 40) + "\t" + name + "\x00")
		}
	}
	if gone.Len() > 0 {
		if _, err := c.git(ctx, folder, index, gone.String(), "update-index", "-z", "--index-info"); err != nil {
			return "", err
		}
	}
	if len(files) > 0 {
		if _, err := c.git(ctx, folder, index, strings.Join(files, "\x00")+"\x00", "update-index", "--add", "--remove", "--replace", "-z", "--stdin"); err != nil {
			return "", err
		}
	}
	return c.git(ctx, folder, index, "", "write-tree")
}

func (c Copy) commit(ctx context.Context, tree, message string) (string, error) {
	commit, err := c.git(ctx, "", "", "", "commit-tree", "-m", message, tree)
	if err == nil && !repo.Commit(commit) {
		err = errors.New("task: the copy has no commit")
	}
	return commit, err
}

// side is the name a folder made from the copy goes by in it.
func side(tree storage.Worktree) string {
	return filepath.Base(tree.Path)
}

// placedRef marks what of a folder was last put into the project.
func placedRef(tree storage.Worktree) string {
	return "refs/relay/placed/" + side(tree)
}

// placed is the commit that says what the project has of a folder's work:
// what was last put there, or the copy it started from when nothing was.
func (c Copy) placed(ctx context.Context, tree storage.Worktree) (string, error) {
	if commit := commitAt(ctx, c.Git, c.Dir, placedRef(tree)); commit != "" {
		return commit, nil
	}
	if !repo.Commit(tree.Base) {
		return "", errors.New("task: the folder has no starting point")
	}
	return tree.Base, nil
}

// change is one file that differs between two states of a folder.
type change struct {
	path string
	// was and is are the file's mode and content by Git's ID. A file that is
	// not there has neither.
	was, is string
}

// changes compares a folder as it is now with what the project has of it. It
// returns the tree the folder makes now.
func (c Copy) changes(ctx context.Context, tree storage.Worktree) (tip string, out []change, err error) {
	from, err := c.placed(ctx, tree)
	if err != nil {
		return "", nil, err
	}
	files, err := c.list(ctx, tree.Path)
	if err != nil {
		return "", nil, err
	}
	known, err := c.git(ctx, "", "", "", "ls-tree", "-r", "-z", "--name-only", from)
	if err != nil {
		return "", nil, err
	}
	// A file the project has is still there when the session only told Git to
	// ignore it. Taking it for deleted would delete the person's own file.
	listed := make(map[string]bool, len(files))
	for _, name := range files {
		listed[strings.ToLower(name)] = true
	}
	for _, name := range split(known) {
		if listed[strings.ToLower(name)] {
			continue
		}
		if kind, _ := look(tree.Path, name); kind == aFile {
			files = append(files, name)
		}
	}
	tip, err = c.record(ctx, tree.Path, c.index(side(tree)), files)
	if err != nil {
		return "", nil, err
	}
	raw, err := c.git(ctx, "", "", "", "diff-tree", "-r", "-z", "--raw", "--no-abbrev", "--no-renames", "--no-ext-diff", from, tip)
	if err != nil {
		return "", nil, err
	}
	fields := split(raw)
	for i := 0; i+1 < len(fields); i += 2 {
		// :100644 100755 <content before> <content after> M
		parts := strings.Fields(strings.TrimPrefix(fields[i], ":"))
		if len(parts) != 5 {
			return "", nil, fmt.Errorf("task: unexpected change %q", fields[i])
		}
		one := change{path: fields[i+1]}
		if parts[0] != "000000" {
			one.was = parts[0] + " " + parts[2]
		}
		if parts[1] != "000000" {
			one.is = parts[1] + " " + parts[3]
		}
		out = append(out, one)
	}
	return tip, out, nil
}

// Waiting names the files of a folder whose changes the project does not
// have. The caller holds the lock.
func (c Copy) Waiting(ctx context.Context, tree storage.Worktree) ([]string, error) {
	_, changed, err := c.changes(ctx, tree)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(changed))
	for _, one := range changed {
		out = append(out, one.path)
	}
	return out, nil
}

// EditedError names the files that were edited in the project too, so that
// putting a folder's changes there would lose those edits.
type EditedError struct{ Files []string }

func (e *EditedError) Error() string {
	return "task: edited in the project meanwhile: " + strings.Join(e.Files, ", ")
}

// Put puts a folder's changes into the project: only the files that changed,
// and only when each is still as the folder found it, or already as the
// folder has it. When one is neither, nothing is written and the error is an
// EditedError. Put again after a failure, it carries on where it stopped. It
// names the files it changed. The caller holds the lock.
func (c Copy) Put(ctx context.Context, tree storage.Worktree) ([]string, error) {
	tip, changed, err := c.changes(ctx, tree)
	if err != nil || len(changed) == 0 {
		return nil, err
	}
	todo, seen, err := c.check(ctx, changed)
	if err != nil {
		return nil, err
	}
	staging, err := os.MkdirTemp(c.Dir, "put-")
	if err != nil {
		return nil, fmt.Errorf("task: %w", err)
	}
	defer os.RemoveAll(staging)
	var writes strings.Builder
	for _, one := range todo {
		if one.is != "" {
			writes.WriteString(one.path + "\x00")
		}
	}
	if writes.Len() > 0 {
		// From what was recorded, not from the folder, where the session may
		// be writing right now.
		if _, err := c.git(ctx, tree.Path, c.index(side(tree)), writes.String(), "checkout-index", "-z", "--stdin", "--prefix="+staging+"/"); err != nil {
			return nil, err
		}
	}
	project, err := os.OpenRoot(c.Project)
	if err != nil {
		return nil, fmt.Errorf("task: %w", err)
	}
	defer project.Close()
	done := make([]string, 0, len(todo))
	// Deletions first: a folder may take the place of a file, or a file of a folder.
	slices.SortStableFunc(todo, func(a, b change) int { return strings.Compare(a.is, b.is) })
	for _, one := range todo {
		kind, info := look(c.Project, one.path)
		before := seen[one.path]
		same := before == nil && kind == nothing ||
			before != nil && kind == aFile && info.ModTime().Equal(before.ModTime()) && info.Size() == before.Size()
		if !same {
			return done, &EditedError{Files: []string{one.path}}
		}
		if one.is == "" {
			err = remove(project, one.path)
		} else {
			err = write(project, staging, one, info)
		}
		if err != nil {
			return done, fmt.Errorf("task: put %s into the project: %w", one.path, err)
		}
		done = append(done, one.path)
	}
	commit, err := c.commit(ctx, tip, "What the project has")
	if err != nil {
		return done, err
	}
	_, err = c.git(ctx, "", "", "", "update-ref", placedRef(tree), commit)
	return done, err
}

// check compares each changed file with the project's own. It returns the
// changes still to make, and each file as it was when compared.
func (c Copy) check(ctx context.Context, changed []change) (todo []change, seen map[string]os.FileInfo, err error) {
	seen = map[string]os.FileInfo{}
	going := map[string]os.FileInfo{}
	for _, one := range changed {
		if one.is == "" {
			_, going[one.path] = look(c.Project, one.path)
		}
	}
	var edited, there []string
	var compare []change
	for _, one := range changed {
		switch kind, info := look(c.Project, one.path); {
		case kind == beyondLink:
			edited = append(edited, one.path)
		case kind == aFolder && one.is != "" && c.empties(one.path, going), kind == aFile && one.was == "" && recased(one.path, info, going):
			// What is in the way goes first.
			todo = append(todo, one)
		case kind == aFolder:
			edited = append(edited, one.path)
		case kind == aFile:
			seen[one.path] = info
			there = append(there, one.path)
			compare = append(compare, one)
		default:
			compare = append(compare, one)
		}
	}
	has, err := c.contents(ctx, there)
	if err != nil {
		return nil, nil, err
	}
	for _, one := range compare {
		switch has[one.path] {
		case one.is:
			// The project has it already.
		case one.was:
			todo = append(todo, one)
		default:
			edited = append(edited, one.path)
		}
	}
	if len(edited) > 0 {
		slices.Sort(edited)
		return nil, nil, &EditedError{Files: edited}
	}
	return todo, seen, nil
}

// contents is the mode and content of files of the project, by Git's IDs.
func (c Copy) contents(ctx context.Context, files []string) (map[string]string, error) {
	out := map[string]string{}
	if len(files) == 0 {
		return out, nil
	}
	index := c.index("check")
	if err := os.Remove(index); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("task: %w", err)
	}
	if _, err := c.record(ctx, c.Project, index, files); err != nil {
		return nil, err
	}
	staged, err := c.git(ctx, c.Project, index, "", "ls-files", "--stage", "-z")
	if err != nil {
		return nil, err
	}
	for _, line := range split(staged) {
		// 100644 <content> 0<tab>path
		about, name, _ := strings.Cut(line, "\t")
		if parts := strings.Fields(about); len(parts) == 3 {
			out[name] = parts[0] + " " + parts[1]
		}
	}
	return out, nil
}

// recased reports whether a file is one that is about to go, on a disk that
// does not tell upper from lower case.
func recased(name string, info os.FileInfo, going map[string]os.FileInfo) bool {
	for other, its := range going {
		if its != nil && strings.EqualFold(other, name) && os.SameFile(its, info) {
			return true
		}
	}
	return false
}

// empties reports whether nothing is left in a folder of the project once
// the given files are gone.
func (c Copy) empties(folder string, going map[string]os.FileInfo) bool {
	left := errors.New("left")
	err := filepath.WalkDir(filepath.Join(c.Project, folder), func(at string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		name, err := filepath.Rel(c.Project, at)
		if err != nil || going[filepath.ToSlash(name)] == nil {
			return left
		}
		return nil
	})
	return err == nil
}

// kind is what a name in a folder stands for.
type kind int

const (
	nothing kind = iota
	aFile        // or a symbolic link
	aFolder
	beyondLink // below a symbolic link, so perhaps outside the folder
)

// look says what a name in a folder is without following any link.
func look(folder, name string) (kind, os.FileInfo) {
	if !filepath.IsLocal(name) {
		return beyondLink, nil
	}
	parts := strings.Split(name, "/")
	at := folder
	for i, part := range parts {
		at = filepath.Join(at, part)
		info, err := os.Lstat(at)
		switch {
		case err != nil:
			return nothing, nil
		case i == len(parts)-1 && info.IsDir():
			return aFolder, info
		case i == len(parts)-1:
			return aFile, info
		case info.Mode()&os.ModeSymlink != 0:
			return beyondLink, nil
		case !info.IsDir():
			return nothing, nil
		}
	}
	return nothing, nil
}

// remove deletes a file of the project, and the folders that leaves empty.
func remove(project *os.Root, name string) error {
	if err := project.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	// A folder that holds anything else is not removed, which ends it.
	dir := path.Dir(name)
	for dir != "." && project.Remove(dir) == nil {
		dir = path.Dir(dir)
	}
	return nil
}

// write puts one file into the project in a single step, so that nothing
// ever reads half of it. A file that was there keeps who may read it.
func write(project *os.Root, staging string, one change, before os.FileInfo) error {
	source := filepath.Join(staging, one.path)
	info, err := os.Lstat(source)
	if err != nil {
		return err
	}
	if err := project.MkdirAll(path.Dir(one.path), 0o755); err != nil {
		return err
	}
	var random [6]byte
	if _, err := rand.Read(random[:]); err != nil {
		return err
	}
	temporary := path.Join(path.Dir(one.path), ".relay-"+hex.EncodeToString(random[:]))
	if info.Mode()&os.ModeSymlink != 0 {
		link, err := os.Readlink(source)
		if err != nil {
			return err
		}
		if err := project.Symlink(link, temporary); err != nil {
			return err
		}
		return settle(project, temporary, one.path)
	}
	mode := info.Mode().Perm()
	if before != nil && before.Mode().IsRegular() {
		mode = before.Mode().Perm() &^ 0o111
		if strings.HasPrefix(one.is, "100755 ") {
			mode |= (mode & 0o444) >> 2
		}
	}
	in, err := os.Open(source)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := project.OpenFile(temporary, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if err = errors.Join(err, out.Chmod(mode), out.Close()); err != nil {
		return errors.Join(err, project.Remove(temporary))
	}
	return settle(project, temporary, one.path)
}

func settle(project *os.Root, temporary, name string) error {
	if err := project.Rename(temporary, name); err != nil {
		return errors.Join(err, project.Remove(temporary))
	}
	return nil
}

// Fork records for a copy of a folder that the project has as much of its
// work as it has of the folder's. The caller holds the lock.
func (c Copy) Fork(ctx context.Context, from, tree storage.Worktree) error {
	commit := commitAt(ctx, c.Git, c.Dir, placedRef(from))
	if commit == "" {
		return nil
	}
	_, err := c.git(ctx, "", "", "", "update-ref", placedRef(tree), commit)
	return err
}

// Remove removes a folder made from the copy, and the copy itself with the
// last of them. Without discard, a folder with changes the project does not
// have stays. It reports whether the folder is gone. The caller holds the
// lock.
func (c Copy) Remove(ctx context.Context, tree storage.Worktree, discard bool) (bool, error) {
	if _, err := os.Stat(c.Dir); errors.Is(err, fs.ErrNotExist) {
		// Without its copy the folder is only files.
		if _, err := os.Stat(tree.Path); err == nil && !discard {
			return false, nil
		}
		return true, os.RemoveAll(tree.Path)
	}
	if _, err := os.Stat(tree.Path); err == nil && !discard {
		if waiting, err := c.Waiting(ctx, tree); err != nil || len(waiting) > 0 {
			return false, err
		}
	}
	if removed, err := RemoveWorktree(ctx, c.Git, c.Dir, tree, nil, true); err != nil || !removed {
		return false, err
	}
	// Nothing of it is kept: the project has it, or the person let it go.
	if commitAt(ctx, c.Git, c.Dir, "refs/heads/"+tree.Branch) != "" {
		if _, err := c.git(ctx, "", "", "", "branch", "-D", tree.Branch); err != nil {
			return true, err
		}
	}
	if _, err := c.git(ctx, "", "", "", "update-ref", "-d", placedRef(tree)); err != nil {
		return true, err
	}
	if err := os.Remove(c.index(side(tree))); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return true, fmt.Errorf("task: %w", err)
	}
	return true, c.Drop(ctx)
}

// Drop deletes the copy unless a folder made from it is still there. The
// caller holds the lock.
func (c Copy) Drop(ctx context.Context) error {
	if _, err := os.Stat(c.Dir); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	listed, err := c.git(ctx, "", "", "", "worktree", "list", "--porcelain")
	if err != nil {
		return err
	}
	// The first is the copy itself.
	if strings.Count("\n"+listed, "\nworktree ") > 1 {
		return nil
	}
	if err := os.RemoveAll(c.Dir); err != nil {
		return fmt.Errorf("task: %w", err)
	}
	return nil
}

// split takes apart names that Git ended with a zero byte each.
func split(names string) []string {
	return slices.DeleteFunc(strings.Split(names, "\x00"), func(name string) bool { return name == "" })
}
