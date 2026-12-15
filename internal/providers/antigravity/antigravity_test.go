package antigravity

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/AMohamed0/relay/internal/events"
)

func TestLaunchAlwaysNamesItsMode(t *testing.T) {
	good := Launch{Executable: "/opt/homebrew/bin/agy", Mode: "accept-edits", Model: "gemini-4-hydrogen-medium", Conversation: "43d388a6"}
	if err := good.Check(); err != nil {
		t.Fatal(err)
	}
	for name, launch := range map[string]Launch{
		"bare command": {Executable: "agy", Mode: "auto"},
		"no mode":      {Executable: "/opt/homebrew/bin/agy"},
		"unknown mode": {Executable: "/opt/homebrew/bin/agy", Mode: "yolo"},
	} {
		if err := launch.Check(); err == nil {
			t.Errorf("%s: launch was accepted", name)
		}
	}
}

func TestLaunchRefusesAConversationThatReadsAsAnOption(t *testing.T) {
	for _, id := range []string{"--mode=auto", "-x", "a b"} {
		err := Launch{Executable: "/opt/homebrew/bin/agy", Mode: "plan", Conversation: id}.Check()
		if !errors.Is(err, events.ErrUnsafeID) {
			t.Errorf("%q gave %v; want it refused", id, err)
		}
	}
}

func TestLaunchCanSetTheReasoningEffort(t *testing.T) {
	if err := (Launch{Executable: "/opt/homebrew/bin/agy", Mode: "plan", Effort: "high"}).Check(); err != nil {
		t.Errorf("a high effort: %v", err)
	}
	if err := (Launch{Executable: "/opt/homebrew/bin/agy", Mode: "plan", Effort: "none"}).Check(); err == nil {
		t.Error("an effort Relay does not support was accepted")
	}
}

// earlier is the entry an earlier Relay put in a hooks file, for a reporter
// at the given path.
func earlier(reporter string) string {
	report := `[{"type": "command", "command": "'` + reporter + `' hook antigravity", "timeout": 10}]`
	return `{"PostToolUse": [{"matcher": "*", "hooks": ` + report + `}], "PreInvocation": ` + report + `, "SessionStart": ` + report + `, "Stop": ` + report + `}`
}

func TestRemoveTakesOnlyRelaysEntry(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "hooks.json")

	// Nothing to remove from a missing file, and none is created.
	if installed, err := Installed(path); err != nil || installed {
		t.Fatalf("with no file: %v, %v; want no entry", installed, err)
	}
	if err := Remove(path); err != nil {
		t.Fatalf("with no file: %v", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("a missing file was created: %v", err)
	}

	// Relay's entry goes, wherever the app that wrote it was. The person's
	// own entry stays exactly as it was.
	const theirs = `{"my-linter": {"enabled": false, "PostToolUse": [{"matcher": "run_command", "hooks": [{"type": "command", "command": "./lint.sh"}]}]}}`
	for _, reporter := range []string{"/Applications/Relay.app/Contents/Helpers/relay", "/Users/sam/My Apps/Relay.app/Contents/Helpers/relay"} {
		both := theirs[:len(theirs)-1] + `, "relay": ` + earlier(reporter) + `}`
		if err := os.WriteFile(path, []byte(both), 0o644); err != nil {
			t.Fatal(err)
		}
		if installed, err := Installed(path); err != nil || !installed {
			t.Fatalf("with the entry of %s: %v, %v; want it found", reporter, installed, err)
		}
		if err := Remove(path); err != nil {
			t.Fatal(err)
		}
		if installed, err := Installed(path); err != nil || installed {
			t.Fatalf("after removing: %v, %v; want no entry", installed, err)
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var before, after map[string]any
		json.Unmarshal([]byte(theirs), &before)
		if err := json.Unmarshal(raw, &after); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(before, after) {
			t.Errorf("the file after removing = %s, want only the person's entry", raw)
		}
	}

	// An entry named relay that is not Relay's is left alone.
	const taken = `{"relay": {"Stop": [{"type": "command", "command": "./relay-race.sh"}]}}`
	if err := os.WriteFile(path, []byte(taken), 0o644); err != nil {
		t.Fatal(err)
	}
	if installed, err := Installed(path); err != nil || installed {
		t.Errorf("an entry named relay that Relay did not write: %v, %v; want it not taken for Relay's", installed, err)
	}
	if err := Remove(path); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != taken {
		t.Errorf("an entry Relay did not write was changed: %s, %v", got, err)
	}

	// A file that is not a hooks file is refused and left as it is.
	if err := os.WriteFile(path, []byte("[1, 2"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Remove(path); err == nil {
		t.Error("a broken file was rewritten")
	}
	if kept, _ := os.ReadFile(path); string(kept) != "[1, 2" {
		t.Errorf("the broken file was changed to %q", kept)
	}
	// A file that holds the word null has no entries, and is not a crash.
	if err := os.WriteFile(path, []byte("null\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if installed, err := Installed(path); err != nil || installed {
		t.Errorf("a file that holds null: %v, %v; want no entry", installed, err)
	}
	if err := Remove(path); err != nil {
		t.Errorf("a file that holds null: %v", err)
	}
}

// The hooks file is the person's own. Taking Relay's entry out changes
// nothing else about it.
func TestRemoveLeavesThePersonsFileTheirs(t *testing.T) {
	dir := t.TempDir()
	entry := `{"relay": ` + earlier("/Applications/Relay.app/Contents/Helpers/relay") + `}`

	// The file keeps who may read it.
	shared := filepath.Join(dir, "shared.json")
	if err := os.WriteFile(shared, []byte(entry), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := Remove(shared); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(shared); err != nil || info.Mode().Perm() != 0o640 {
		t.Errorf("the file's permissions became %v, %v; want them kept at 640", info.Mode().Perm(), err)
	}

	// A hooks file that is a link stays one, and what it points to is rewritten.
	kept := filepath.Join(dir, "dotfiles", "hooks.json")
	if err := os.MkdirAll(filepath.Dir(kept), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(kept, []byte(entry), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "linked.json")
	if err := os.Symlink(kept, link); err != nil {
		t.Fatal(err)
	}
	if installed, err := Installed(link); err != nil || !installed {
		t.Fatalf("through the link: %v, %v; want Relay's entry found", installed, err)
	}
	if err := Remove(link); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Lstat(link); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Errorf("the link was replaced by a file: %v, %v", info, err)
	}
	if installed, err := Installed(kept); err != nil || installed {
		t.Errorf("the file the link points to: %v, %v; want Relay's entry gone from it", installed, err)
	}
	// Nothing is left beside the files.
	for _, pattern := range []string{filepath.Join(dir, ".relay-hooks-*"), filepath.Join(dir, "*", ".relay-hooks-*")} {
		if left, _ := filepath.Glob(pattern); len(left) != 0 {
			t.Errorf("temporary files were left behind: %q", left)
		}
	}
}
