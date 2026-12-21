package session

import (
	"os"
	"path/filepath"
	"testing"
)

func TestASessionLeavesTheCoresOwnFoldersBehind(t *testing.T) {
	core := filepath.Join(t.TempDir(), "core")
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(core, "config"))
	t.Setenv("XDG_STATE_HOME", "/Users/sam/.local/state")
	if err := LeaveCoreFolders(filepath.Join(core, "c.sock")); err != nil {
		t.Fatal(err)
	}
	if value, set := os.LookupEnv("XDG_CONFIG_HOME"); set {
		t.Errorf("XDG_CONFIG_HOME is still %q; gh would look for its sign-in in the core's folder", value)
	}
	if got := os.Getenv("XDG_STATE_HOME"); got != "/Users/sam/.local/state" {
		t.Errorf("XDG_STATE_HOME the person set is now %q, want it kept", got)
	}
	// A folder beside the core's, whose name only starts the same, is not the core's.
	t.Setenv("XDG_CONFIG_HOME", core+"-other/config")
	if err := LeaveCoreFolders(filepath.Join(core, "c.sock")); err != nil {
		t.Fatal(err)
	}
	if got := os.Getenv("XDG_CONFIG_HOME"); got != core+"-other/config" {
		t.Errorf("XDG_CONFIG_HOME %q was taken out, but it is not the core's", got)
	}
}
