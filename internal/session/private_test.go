package session

import (
	"os"
	"path/filepath"
	"testing"
)

// The settings file is replaced whole, through a file of a new name each
// time. A link left at a name Relay might have used is never written through,
// and the file is its owner's alone.
func TestAPrivateFileIsNeverWrittenThroughALink(t *testing.T) {
	dir := t.TempDir()
	victim := filepath.Join(t.TempDir(), "victim")
	if err := os.WriteFile(victim, []byte("untouched"), 0o600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "claude-settings.json")
	// What an earlier version wrote through: the same name with ".new" after it.
	if err := os.Symlink(victim, path+".new"); err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{"first", "second"} {
		if err := writePrivate(path, []byte(text)); err != nil {
			t.Fatal(err)
		}
		if got, err := os.ReadFile(path); err != nil || string(got) != text {
			t.Fatalf("the file holds %q, %v; want %q", got, err, text)
		}
	}
	if got, _ := os.ReadFile(victim); string(got) != "untouched" {
		t.Errorf("the file behind the link was written: %q", got)
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("the file's permissions are %v, %v; want 600", info.Mode().Perm(), err)
	}
	left, _ := os.ReadDir(dir)
	if len(left) != 2 {
		t.Errorf("the folder holds %d entries, want the file and the old link only", len(left))
	}
}
