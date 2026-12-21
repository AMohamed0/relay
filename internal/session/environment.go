package session

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// An app opened from Finder is given a bare PATH, without Homebrew or the
// person's own tool folders. Providers and the tools they run need the PATH
// a terminal would have, so Relay asks the login shell for it once.

const pathMark = "__relay_path__"

// LoginPath returns the PATH the person's shell sets up for a terminal. When
// the shell cannot be asked, it returns the current PATH with the usual
// places for installed tools added, and the reason.
func LoginPath(ctx context.Context, shell, home string) (string, error) {
	fallback := strings.Join([]string{
		os.Getenv("PATH"), "/opt/homebrew/bin", "/usr/local/bin", filepath.Join(home, ".local", "bin"),
	}, string(os.PathListSeparator))
	if shell == "" {
		return fallback, errors.New("session: no login shell is set")
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	// Interactive and login, so the files where people set their PATH are read.
	// The marks fence the answer off from anything those files print.
	cmd := exec.CommandContext(ctx, shell, "-ilc", `printf '%s%s%s' `+pathMark+` "$PATH" `+pathMark)
	cmd.Dir = home
	out, err := cmd.Output()
	if err != nil {
		return fallback, err
	}
	_, after, found := strings.Cut(string(out), pathMark)
	path, _, closed := strings.Cut(after, pathMark)
	if !found || !closed || path == "" {
		return fallback, errors.New("session: the login shell did not report a PATH")
	}
	return path, nil
}

// ErrNotInstalled means a provider's program is nowhere on the PATH.
var ErrNotInstalled = errors.New("session: not installed")

// Find returns the absolute path of a program on the given PATH.
func Find(path, name string) (string, error) {
	for _, dir := range filepath.SplitList(path) {
		if !filepath.IsAbs(dir) {
			continue
		}
		candidate := filepath.Join(dir, name)
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() && info.Mode().Perm()&0o111 != 0 {
			return candidate, nil
		}
	}
	return "", errors.Join(ErrNotInstalled, errors.New(name))
}

// coreFolders are the variables Relay's core is started with to keep its own
// settings and state apart from the person's. The core's terminals inherit
// them, but they are the core's alone.
var coreFolders = []string{"XDG_CONFIG_HOME", "XDG_STATE_HOME"}

// LeaveCoreFolders takes out of this process's environment the folders
// Relay's core set for itself, found beside its socket, so that a session's
// provider and every tool it runs, such as gh, read the person's own
// settings where they always keep them. A folder the person set themselves
// is kept.
func LeaveCoreFolders(socket string) error {
	if socket == "" {
		return nil
	}
	core := filepath.Dir(socket)
	for _, name := range coreFolders {
		value, set := os.LookupEnv(name)
		if !set {
			continue
		}
		if rel, err := filepath.Rel(core, value); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			if err := os.Unsetenv(name); err != nil {
				return err
			}
		}
	}
	return nil
}
