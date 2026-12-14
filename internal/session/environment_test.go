package session

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// shell writes a stand-in for a login shell that runs its -ilc command with
// sh after doing what a startup file would.
func shell(t *testing.T, startup string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "shell")
	script := "#!/bin/sh\n" + startup + "\n[ \"$1\" = \"-ilc\" ] && exec /bin/sh -c \"$2\"\n"
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestLoginPathIsWhatAShellWouldHave(t *testing.T) {
	ctx := context.Background()
	home := t.TempDir()
	// A startup file that sets the PATH and also prints a greeting.
	chatty := shell(t, `echo "welcome back"; PATH="/opt/tools/bin:$PATH"; export PATH`)
	path, err := LoginPath(ctx, chatty, home)
	if err != nil || !strings.HasPrefix(path, "/opt/tools/bin:") || strings.Contains(path, "welcome") {
		t.Errorf("path = %q, %v; want the shell's PATH and nothing else", path, err)
	}
	// A shell that fails still leaves the usual places to look in.
	for name, broken := range map[string]string{"a shell that fails": shell(t, "exit 3"), "no shell": "", "a shell that says nothing": shell(t, "exit 0")} {
		path, err := LoginPath(ctx, broken, home)
		if err == nil || !strings.Contains(path, "/opt/homebrew/bin") || !strings.Contains(path, filepath.Join(home, ".local", "bin")) {
			t.Errorf("%s: path = %q, %v; want a fallback and the reason", name, path, err)
		}
	}
}

func TestFindLooksOnlyOnThePathGiven(t *testing.T) {
	first, second := t.TempDir(), t.TempDir()
	for path, mode := range map[string]os.FileMode{
		filepath.Join(second, "claude"): 0o755,
		filepath.Join(first, "notes"):   0o644,
	} {
		if err := os.WriteFile(path, []byte("#!/bin/sh\n"), mode); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(first, "claude"), 0o755); err != nil {
		t.Fatal(err)
	}
	path := "relative:" + first + ":" + second
	if got, err := Find(path, "claude"); err != nil || got != filepath.Join(second, "claude") {
		t.Errorf("claude = %q, %v; want the program in the second folder, not the folder of that name in the first", got, err)
	}
	for _, name := range []string{"notes", "codex"} {
		if _, err := Find(path, name); !errors.Is(err, ErrNotInstalled) {
			t.Errorf("%s: %v, want ErrNotInstalled", name, err)
		}
	}
}
