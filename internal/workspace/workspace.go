// Package workspace turns a folder into a place Relay works in.
package workspace

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/AMohamed0/relay/internal/storage"
)

// What can be wrong with a request for a workspace. Each is something the
// person can put right, so the window shows them as they are.
var (
	ErrPath   = errors.New("use an absolute folder path starting with ~/ or /")
	ErrName   = errors.New("use a name without slashes or colons")
	ErrTaken  = errors.New("that name or folder is already in Workspaces")
	ErrExists = errors.New("that folder already exists: open it as an existing folder")
	ErrAbsent = errors.New("that folder does not exist")
)

// Request names the folder for a new workspace.
type Request struct {
	// Folder is an existing folder to open in place, or with Create the
	// folder that will hold the new one. It may start with ~/.
	Folder string
	// Create makes a new folder called Name inside Folder.
	Create bool
	// Name is the new folder's name. An existing folder keeps its own.
	Name string
}

// Resolve works out the folder and name a request means, without touching
// the disk. home is the person's home folder.
func Resolve(home string, r Request) (path, name string, err error) {
	folder := strings.TrimRight(strings.TrimSpace(r.Folder), "/")
	if folder == "~" || strings.HasPrefix(folder, "~/") {
		folder = home + folder[1:]
	}
	if !filepath.IsAbs(folder) || slicesAny(strings.Split(folder, "/")[1:], badPart) {
		return "", "", ErrPath
	}
	if !r.Create {
		return folder, filepath.Base(folder), nil
	}
	name = strings.TrimSpace(r.Name)
	if badPart(name) || strings.Contains(name, "/") {
		return "", "", ErrName
	}
	return filepath.Join(folder, name), name, nil
}

// badPart reports a path component no folder should be given.
func badPart(part string) bool {
	return part == "" || part == "." || part == ".." || strings.ContainsFunc(part, func(r rune) bool { return r < 0x20 || r == ':' })
}

func slicesAny(parts []string, bad func(string) bool) bool {
	for _, part := range parts {
		if bad(part) {
			return true
		}
	}
	return false
}

// Add makes the folder a workspace: it creates a new folder when asked to,
// and otherwise leaves an existing one exactly as it is.
func Add(ctx context.Context, store *storage.Store, home string, r Request, now time.Time) (storage.Workspace, error) {
	path, name, err := Resolve(home, r)
	if err != nil {
		return storage.Workspace{}, err
	}
	existing, err := store.Workspaces(ctx)
	if err != nil {
		return storage.Workspace{}, err
	}
	for _, w := range existing {
		if strings.EqualFold(w.Name, name) {
			return storage.Workspace{}, ErrTaken
		}
	}
	info, err := os.Stat(path)
	switch {
	case r.Create && err == nil:
		return storage.Workspace{}, ErrExists
	case r.Create && errors.Is(err, fs.ErrNotExist):
		// A project folder gets what a folder made by hand would: the person's settings narrow it.
		if err := os.MkdirAll(path, 0o755); err != nil { //nolint:gosec
			return storage.Workspace{}, fmt.Errorf("workspace: create folder: %w", err)
		}
	case errors.Is(err, fs.ErrNotExist) || (err == nil && !info.IsDir()):
		return storage.Workspace{}, ErrAbsent
	case err != nil:
		return storage.Workspace{}, fmt.Errorf("workspace: %w", err)
	}
	// One folder reached by two names is still one workspace.
	if path, err = filepath.EvalSymlinks(path); err != nil {
		return storage.Workspace{}, fmt.Errorf("workspace: %w", err)
	}
	// A folder that was removed from Relay comes back as the workspace it was.
	if back, ok, err := store.RestoreWorkspace(ctx, path, name); err != nil || ok {
		return back, err
	}
	var id [8]byte
	if _, err := rand.Read(id[:]); err != nil {
		return storage.Workspace{}, fmt.Errorf("workspace: %w", err)
	}
	// Stored to the millisecond, which is what reading it back returns.
	w := storage.Workspace{ID: hex.EncodeToString(id[:]), Name: name, Path: path, Created: time.UnixMilli(now.UnixMilli())}
	if err := store.CreateWorkspace(ctx, w); err != nil {
		if errors.Is(err, storage.ErrExists) {
			return storage.Workspace{}, ErrTaken
		}
		return storage.Workspace{}, err
	}
	return w, nil
}
