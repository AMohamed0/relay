package antigravity

import (
	"bufio"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/AMohamed0/relay/internal/events"
)

// fixture holds the payloads Antigravity CLI 1.5.30 sent during the session proof.
const fixture = "../../../tests/fixtures/antigravity-1.5.30-hooks.jsonl"

func TestParseReadsTheCapturedHooks(t *testing.T) {
	file, err := os.Open(fixture)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	var kinds []events.Kind
	var tool events.Event
	lines := bufio.NewScanner(file)
	lines.Buffer(nil, 1<<20)
	ignored := 0
	for lines.Scan() {
		event, err := Parse(lines.Bytes())
		if errors.Is(err, events.ErrIgnored) {
			ignored++
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		if event.Provider != Provider || event.Session == "" || len(event.Digest) != 64 {
			t.Errorf("%s: provider %q, session %q", event.Kind, event.Provider, event.Session)
		}
		for _, private := range []string{"Reply with", "Run exactly", "transcript", "chmod"} {
			if strings.Contains(event.Detail+event.Result+event.Tool, private) {
				t.Errorf("%s keeps %q: prompts, tool arguments and paths stay with the provider", event.Kind, private)
			}
		}
		if event.Kind == events.ToolFinished {
			tool = event
		}
		kinds = append(kinds, event.Kind)
	}
	if err := lines.Err(); err != nil {
		t.Fatal(err)
	}
	// Two turns in the first conversation, then a second conversation that was declined.
	want := []events.Kind{
		events.SessionStarted, events.PromptSubmitted, events.TurnEnded,
		events.PromptSubmitted, events.ToolFinished, events.TurnEnded,
		events.SessionStarted, events.PromptSubmitted,
	}
	if !slices.Equal(kinds, want) {
		t.Fatalf("kinds = %v\nwant    %v", kinds, want)
	}
	if ignored != 4 {
		t.Errorf("%d payloads ignored, want the 4 later model calls", ignored)
	}
	if tool.Tool != "run_command" || tool.ToolUse == "" {
		t.Errorf("tool = %q with ID %q, want run_command and its call ID", tool.Tool, tool.ToolUse)
	}
}

func TestParseNamesHowATurnEnded(t *testing.T) {
	for reason, want := range map[string]events.Kind{
		"NO_TOOL_CALL":  events.TurnEnded,
		"ERROR":         events.TurnFailed,
		"USER_CANCELED": events.Interrupted,
	} {
		event, err := Parse([]byte(`{"hookEventName":"Stop","conversationId":"c","terminationReason":"` + reason + `"}`))
		if err != nil || event.Kind != want || event.Detail != reason {
			t.Errorf("%s: got %s %q, %v; want %s", reason, event.Kind, event.Detail, err, want)
		}
	}
	failed, err := Parse([]byte(`{"hookEventName":"PostToolUse","conversationId":"c","toolCall":{"id":"1","name":"run_command"},"error":"exit 1"}`))
	if err != nil || failed.Kind != events.ToolFailed {
		t.Errorf("a tool error: got %s, %v; want tool_failed", failed.Kind, err)
	}
	if _, err := Parse([]byte(`{"hookEventName":"PreToolUse","conversationId":"c"}`)); !errors.Is(err, events.ErrIgnored) {
		t.Errorf("PreToolUse: err = %v, want ErrIgnored", err)
	}
	if _, err := Parse([]byte(`{"hookEventName":"Stop"}`)); err == nil || errors.Is(err, events.ErrIgnored) {
		t.Errorf("no conversation: err = %v, want a failure", err)
	}
}

func TestHooksNeverSubscribeToPermissionDecisions(t *testing.T) {
	raw, err := Hooks("/Applications/Relay.app/Contents/MacOS/relay")
	if err != nil {
		t.Fatal(err)
	}
	var file map[string]map[string]json.RawMessage
	if err := json.Unmarshal(raw, &file); err != nil {
		t.Fatal(err)
	}
	relay := file["relay"]
	var names []string
	for name := range relay {
		names = append(names, name)
	}
	slices.Sort(names)
	if !slices.Equal(names, []string{"PostToolUse", "PreInvocation", "SessionStart", "Stop"}) {
		t.Fatalf("hooks = %v: PreToolUse must stay out, it would have to decide a permission", names)
	}
	const command = `'/Applications/Relay.app/Contents/MacOS/relay' hook antigravity`
	if !strings.Contains(string(relay["Stop"]), command) || !strings.Contains(string(relay["PostToolUse"]), `"matcher": "*"`) {
		t.Errorf("hooks file = %s", raw)
	}
	if _, err := Hooks("relay"); err == nil {
		t.Error("a bare reporter name was accepted")
	}
}

func TestLaunchAlwaysNamesItsMode(t *testing.T) {
	argv, err := Launch{Executable: "/opt/homebrew/bin/agy", Mode: "accept-edits", Model: "gemini-4-hydrogen-medium", Conversation: "43d388a6"}.Argv()
	want := []string{"/opt/homebrew/bin/agy", "--mode", "accept-edits", "--model", "gemini-4-hydrogen-medium", "--conversation", "43d388a6"}
	if err != nil || !slices.Equal(argv, want) {
		t.Fatalf("argv = %q, %v\nwant   %q", argv, err, want)
	}
	for name, launch := range map[string]Launch{
		"bare command": {Executable: "agy", Mode: "auto"},
		"no mode":      {Executable: "/opt/homebrew/bin/agy"},
		"unknown mode": {Executable: "/opt/homebrew/bin/agy", Mode: "yolo"},
	} {
		if _, err := launch.Argv(); err == nil {
			t.Errorf("%s: launch was accepted", name)
		}
	}
}

func TestLaunchRefusesAConversationThatReadsAsAnOption(t *testing.T) {
	for _, id := range []string{"--mode=auto", "-x", "a b"} {
		argv, err := Launch{Executable: "/opt/homebrew/bin/agy", Mode: "plan", Conversation: id}.Argv()
		if !errors.Is(err, events.ErrUnsafeID) {
			t.Errorf("%q gave %q, %v; want it refused", id, argv, err)
		}
	}
}

func TestInstallAddsRelayAndLeavesTheRestAlone(t *testing.T) {
	const reporter = "/Applications/Relay.app/Contents/Helpers/relay"
	path := filepath.Join(t.TempDir(), "config", "hooks.json")
	if installed, err := Installed(path, reporter); err != nil || installed {
		t.Fatalf("with no file: %v, %v; want not installed", installed, err)
	}
	// A hooks file of the person's own, with an entry Relay must not disturb.
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	const theirs = `{"my-linter": {"enabled": false, "PostToolUse": [{"matcher": "run_command", "hooks": [{"type": "command", "command": "./lint.sh"}]}]}}`
	if err := os.WriteFile(path, []byte(theirs), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Install(path, reporter); err != nil {
		t.Fatal(err)
	}
	if installed, err := Installed(path, reporter); err != nil || !installed {
		t.Fatalf("after installing: %v, %v", installed, err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var file map[string]json.RawMessage
	if err := json.Unmarshal(raw, &file); err != nil {
		t.Fatal(err)
	}
	var before, after any
	json.Unmarshal([]byte(theirs), &before)
	json.Unmarshal(raw, &after)
	if len(file) != 2 || !reflect.DeepEqual(before.(map[string]any)["my-linter"], after.(map[string]any)["my-linter"]) {
		t.Errorf("the person's own entry changed: %s", raw)
	}
	if strings.Contains(string(file["relay"]), "PreToolUse") {
		t.Error("Relay's entry subscribes to PreToolUse, which would have to decide a permission")
	}
	// Installing again changes nothing, and a moved app is noticed.
	if err := Install(path, reporter); err != nil {
		t.Fatal(err)
	}
	if again, _ := os.ReadFile(path); string(again) != string(raw) {
		t.Error("installing twice rewrote the file differently")
	}
	if installed, err := Installed(path, "/Users/sam/Applications/Relay.app/Contents/Helpers/relay"); err != nil || installed {
		t.Errorf("for a reporter somewhere else: %v, %v; want not installed", installed, err)
	}
	// A file that is not a hooks file is refused and left as it is.
	if err := os.WriteFile(path, []byte("[1, 2"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Install(path, reporter); err == nil {
		t.Error("a broken file was overwritten")
	}
	if kept, _ := os.ReadFile(path); string(kept) != "[1, 2" {
		t.Errorf("the broken file was changed to %q", kept)
	}
}

// The hooks file is the person's own. Relay's entry goes in beside whatever
// is there, and nothing about the file changes that Relay was not asked for.
func TestInstallLeavesThePersonsFileTheirs(t *testing.T) {
	const reporter = "/Applications/Relay.app/Contents/Helpers/relay"
	dir := t.TempDir()
	mode := func(path string) os.FileMode {
		t.Helper()
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		return info.Mode().Perm()
	}

	// A file that holds the word null has no entries, and is not a crash.
	null := filepath.Join(dir, "null.json")
	if err := os.WriteFile(null, []byte("null\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := Install(null, reporter); err != nil {
		t.Fatalf("a file that holds null: %v", err)
	}
	if installed, err := Installed(null, reporter); err != nil || !installed {
		t.Errorf("after installing into it: %v, %v", installed, err)
	}
	// It keeps who may read it, and a new file is the person's alone.
	if got := mode(null); got != 0o640 {
		t.Errorf("the file's permissions became %o, want them kept at 640", got)
	}
	fresh := filepath.Join(dir, "fresh", "hooks.json")
	if err := Install(fresh, reporter); err != nil {
		t.Fatal(err)
	}
	if got := mode(fresh); got != 0o600 {
		t.Errorf("a new hooks file has permissions %o, want 600", got)
	}

	// An entry named relay that is somebody else's is not replaced.
	const theirs = `{"relay": {"Stop": [{"type": "command", "command": "./relay-race.sh"}]}}`
	taken := filepath.Join(dir, "taken.json")
	if err := os.WriteFile(taken, []byte(theirs), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Install(taken, reporter); err == nil {
		t.Error("an entry named relay that Relay did not write was replaced")
	}
	if kept, _ := os.ReadFile(taken); string(kept) != theirs {
		t.Errorf("their entry was changed to %s", kept)
	}
	// Relay's own entry for an app that has moved is.
	if err := Install(fresh, "/Users/sam/Applications/Relay.app/Contents/Helpers/relay"); err != nil {
		t.Errorf("Relay's own older entry was not replaced: %v", err)
	}

	// A hooks file that is a link stays one, and what it points to is rewritten.
	kept := filepath.Join(dir, "dotfiles", "hooks.json")
	if err := os.MkdirAll(filepath.Dir(kept), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(kept, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "linked.json")
	if err := os.Symlink(kept, link); err != nil {
		t.Fatal(err)
	}
	if err := Install(link, reporter); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Lstat(link); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Errorf("the link was replaced by a file: %v, %v", info, err)
	}
	if installed, err := Installed(kept, reporter); err != nil || !installed {
		t.Errorf("the file the link points to: %v, %v; want Relay's entry in it", installed, err)
	}
	// Nothing is left beside the files.
	if left, _ := filepath.Glob(filepath.Join(dir, "*", ".relay-hooks-*")); len(left) != 0 {
		t.Errorf("temporary files were left behind: %q", left)
	}
}

func TestLaunchCanSetTheReasoningEffort(t *testing.T) {
	argv, err := Launch{Executable: "/opt/homebrew/bin/agy", Mode: "plan", Effort: "high"}.Argv()
	if err != nil || !slices.Equal(argv[len(argv)-2:], []string{"--effort", "high"}) {
		t.Errorf("argv = %q, %v; want it to end with --effort high", argv, err)
	}
	if _, err := (Launch{Executable: "/opt/homebrew/bin/agy", Mode: "plan", Effort: "none"}).Argv(); err == nil {
		t.Error("an effort Relay does not support was accepted")
	}
}

func TestRemoveTakesOnlyRelaysEntry(t *testing.T) {
	const reporter = "/Applications/Relay.app/Contents/Helpers/relay"
	dir := t.TempDir()
	path := filepath.Join(dir, "hooks.json")

	// Nothing to remove from a missing file, and none is created.
	if err := Remove(path); err != nil {
		t.Fatalf("with no file: %v", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("a missing file was created: %v", err)
	}

	// Relay's entry goes; the person's own entry stays exactly as it was.
	const theirs = `{"my-linter": {"enabled": false, "PostToolUse": [{"matcher": "run_command", "hooks": [{"type": "command", "command": "./lint.sh"}]}]}}`
	if err := os.WriteFile(path, []byte(theirs), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Install(path, reporter); err != nil {
		t.Fatal(err)
	}
	if err := Remove(path); err != nil {
		t.Fatal(err)
	}
	if installed, err := Installed(path, reporter); err != nil || installed {
		t.Fatalf("after removing: %v, %v; want not installed", installed, err)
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

	// An entry named relay that is not Relay's is left alone.
	const taken = `{"relay": {"Stop": [{"type": "command", "command": "./relay-race.sh"}]}}`
	if err := os.WriteFile(path, []byte(taken), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Remove(path); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != taken {
		t.Errorf("an entry Relay did not write was changed: %s, %v", got, err)
	}
}
