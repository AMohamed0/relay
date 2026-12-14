package claude

import (
	"bufio"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/AMohamed0/relay/internal/events"
)

// fixture holds the payloads Claude Code 2.1.346 sent during the session proof.
const fixture = "../../../tests/fixtures/claude-code-2.1.346-hooks.jsonl"

func readFixture(t *testing.T) []events.Event {
	t.Helper()
	file, err := os.Open(fixture)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	var out []events.Event
	lines := bufio.NewScanner(file)
	lines.Buffer(nil, 1<<20)
	for lines.Scan() {
		event, err := Parse(lines.Bytes())
		if err != nil {
			t.Fatalf("line %d: %v", len(out)+1, err)
		}
		out = append(out, event)
	}
	if err := lines.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestParseReadsEveryCapturedHook(t *testing.T) {
	got := readFixture(t)
	var kinds []events.Kind
	for _, e := range got {
		kinds = append(kinds, e.Kind)
		if e.Provider != Provider || e.Session == "" || len(e.Digest) != 64 {
			t.Errorf("%s: provider %q, session %q, digest %q", e.Kind, e.Provider, e.Session, e.Digest)
		}
	}
	want := []events.Kind{
		events.SessionStarted, events.PromptSubmitted, events.TurnEnded,
		events.SessionStarted, events.PromptSubmitted, events.ToolStarted, events.ToolFinished, events.TurnEnded, events.HelperEnded,
		events.PromptSubmitted, events.ToolStarted, events.ApprovalRequested, events.Attention, events.Interrupted,
		events.Attention, events.SessionEnded,
	}
	if !slices.Equal(kinds, want) {
		t.Fatalf("kinds = %v\nwant    %v", kinds, want)
	}
}

func TestParseKeepsWhatRelayActsOn(t *testing.T) {
	got := readFixture(t)
	find := func(kind events.Kind, n int) events.Event {
		t.Helper()
		for _, e := range got {
			if e.Kind == kind {
				if n == 0 {
					return e
				}
				n--
			}
		}
		t.Fatalf("no %s in the fixture", kind)
		return events.Event{}
	}

	if e := find(events.TurnEnded, 0); e.Result != "ok" || e.Turn == "" {
		t.Errorf("first result = %q in turn %q, want the final message and its turn", e.Result, e.Turn)
	}
	approval := find(events.ApprovalRequested, 0)
	if approval.Tool != "Bash" || approval.Detail != "touch proof.txt" {
		t.Errorf("approval = %s %q, want Bash and the command to allow", approval.Tool, approval.Detail)
	}
	if e := find(events.Attention, 0); e.Detail != "permission_prompt" {
		t.Errorf("attention = %q, want permission_prompt", e.Detail)
	}
	if e := find(events.Interrupted, 0); e.Detail != "permission_denied" {
		t.Errorf("interrupt = %q, want permission_denied", e.Detail)
	}
	if e := find(events.SessionEnded, 0); e.Detail != "prompt_input_exit" {
		t.Errorf("session end = %q, want prompt_input_exit", e.Detail)
	}
	if e := find(events.HelperEnded, 0); e.Helper == "" {
		t.Error("helper end carries no helper ID")
	}
	started, finished := find(events.ToolStarted, 0), find(events.ToolFinished, 0)
	if started.ToolUse == "" || started.ToolUse != finished.ToolUse {
		t.Errorf("tool call IDs = %q and %q, want one shared ID", started.ToolUse, finished.ToolUse)
	}
}

func TestParseLeavesPrivateContentBehind(t *testing.T) {
	for _, e := range readFixture(t) {
		kept := strings.Join([]string{e.Detail, e.Result, e.Tool}, " ")
		for _, private := range []string{"Reply with the single word", "transcript", "stdout", "/proof/ws/.", ".jsonl"} {
			if strings.Contains(kept, private) {
				t.Errorf("%s keeps %q: prompts, tool output and transcript paths stay with the provider", e.Kind, private)
			}
		}
	}
}

func TestParseRefusesWhatItCannotPlace(t *testing.T) {
	if _, err := Parse([]byte(`{"hook_event_name":"PreCompact","session_id":"s"}`)); !errors.Is(err, events.ErrIgnored) {
		t.Errorf("a hook Relay does not listen to: err = %v, want ErrIgnored", err)
	}
	for name, payload := range map[string]string{
		"not JSON":   `PreToolUse`,
		"no session": `{"hook_event_name":"Stop"}`,
	} {
		if _, err := Parse([]byte(payload)); err == nil || errors.Is(err, events.ErrIgnored) {
			t.Errorf("%s: err = %v, want a failure", name, err)
		}
	}
}

func TestLaunchAlwaysNamesItsPermissionMode(t *testing.T) {
	base := Launch{Executable: "/opt/homebrew/bin/claude", Settings: "/tmp/relay/claude.json", Mode: "manual"}
	argv, err := base.Argv()
	want := []string{"/opt/homebrew/bin/claude", "--settings", "/tmp/relay/claude.json", "--permission-mode", "manual"}
	if err != nil || !slices.Equal(argv, want) {
		t.Fatalf("argv = %q, %v\nwant   %q", argv, err, want)
	}
	withID := base
	withID.SessionID = "0b6c1f0e-4c1e-4d2a-9d3b-2a8a1c5f7e10"
	if argv, _ := withID.Argv(); !slices.Equal(argv[len(argv)-2:], []string{"--session-id", withID.SessionID}) {
		t.Errorf("argv = %q, want the session ID last", argv)
	}

	for name, launch := range map[string]Launch{
		"bare command":      {Executable: "claude", Settings: base.Settings, Mode: "manual"},
		"relative settings": {Executable: base.Executable, Settings: "claude.json", Mode: "manual"},
		"no mode":           {Executable: base.Executable, Settings: base.Settings},
		"bypass":            {Executable: base.Executable, Settings: base.Settings, Mode: "bypassPermissions"},
	} {
		if _, err := launch.Argv(); err == nil {
			t.Errorf("%s: launch was accepted", name)
		}
	}
}

func TestSettingsSubscribeToEveryHookRelayReads(t *testing.T) {
	raw, err := Settings("/Applications/Relay.app/Contents/MacOS/it's relay")
	if err != nil {
		t.Fatal(err)
	}
	var settings struct {
		Hooks map[string][]struct {
			Hooks []struct {
				Type, Command string
				Timeout       int
			}
		}
	}
	if err := json.Unmarshal(raw, &settings); err != nil {
		t.Fatal(err)
	}
	if len(settings.Hooks) != len(kinds) {
		t.Fatalf("%d hooks configured, want %d", len(settings.Hooks), len(kinds))
	}
	const command = `'/Applications/Relay.app/Contents/MacOS/it'\''s relay' hook claude`
	for name := range kinds {
		groups := settings.Hooks[name]
		if len(groups) != 1 || len(groups[0].Hooks) != 1 {
			t.Fatalf("%s: got %+v, want one command hook", name, groups)
		}
		if hook := groups[0].Hooks[0]; hook.Type != "command" || hook.Command != command || hook.Timeout <= 0 {
			t.Errorf("%s: hook = %+v, want the quoted reporter with a timeout", name, hook)
		}
	}
	if _, err := Settings("relay"); err == nil {
		t.Error("a bare reporter name was accepted")
	}
}

func TestSettingsPutRelayOnTheStatusLine(t *testing.T) {
	raw, err := Settings("/Applications/Relay.app/Contents/MacOS/it's relay")
	if err != nil {
		t.Fatal(err)
	}
	var settings struct {
		StatusLine map[string]any
	}
	if err := json.Unmarshal(raw, &settings); err != nil {
		t.Fatal(err)
	}
	const command = `'/Applications/Relay.app/Contents/MacOS/it'\''s relay' statusline claude`
	if len(settings.StatusLine) != 2 || settings.StatusLine["type"] != "command" || settings.StatusLine["command"] != command {
		t.Errorf("statusLine = %+v, want only the quoted reporter as a command", settings.StatusLine)
	}
}

// A worker reports by running Relay's task command. The settings allow that
// one command, written as a task's brief writes it, and nothing else.
func TestSettingsAllowOnlyRelaysOwnTaskCommand(t *testing.T) {
	raw, err := Settings("/Users/pat/My Apps/Relay.app/Contents/Helpers/it's relay")
	if err != nil {
		t.Fatal(err)
	}
	var settings struct {
		Permissions map[string]json.RawMessage
	}
	if err := json.Unmarshal(raw, &settings); err != nil {
		t.Fatal(err)
	}
	var allow []string
	if err := json.Unmarshal(settings.Permissions["allow"], &allow); err != nil {
		t.Fatal(err)
	}
	const rule = `Bash('/Users/pat/My Apps/Relay.app/Contents/Helpers/it'\''s relay' task *)`
	if len(settings.Permissions) != 1 || len(allow) != 1 || allow[0] != rule {
		t.Errorf("permissions = %s\nwant only allow: %s", raw, rule)
	}
	for _, key := range []string{"defaultMode", "bypassPermissions", "skipDangerousModePermissionPrompt", "additionalDirectories"} {
		if strings.Contains(string(raw), key) {
			t.Errorf("the settings set %s, which Relay never does", key)
		}
	}
}

func TestLaunchCanNameAModel(t *testing.T) {
	argv, err := Launch{Executable: "/opt/homebrew/bin/claude", Settings: "/tmp/relay/claude.json", Mode: "plan", Model: "haiku"}.Argv()
	want := []string{"/opt/homebrew/bin/claude", "--settings", "/tmp/relay/claude.json", "--permission-mode", "plan", "--model", "haiku"}
	if err != nil || !slices.Equal(argv, want) {
		t.Errorf("argv = %q, %v\nwant   %q", argv, err, want)
	}
}

func TestLaunchRefusesAConversationThatReadsAsAnOption(t *testing.T) {
	base := Launch{Executable: "/usr/local/bin/claude", Settings: "/tmp/relay.json", Mode: "manual"}
	for _, id := range []string{"--dangerously-skip-permissions", "-p", "a b"} {
		resumed, named := base, base
		resumed.Resume, named.SessionID = id, id
		for _, launch := range []Launch{resumed, named} {
			if argv, err := launch.Argv(); !errors.Is(err, events.ErrUnsafeID) {
				t.Errorf("%q gave %q, %v; want it refused", id, argv, err)
			}
		}
	}
}

func TestLaunchResumesAnEarlierConversation(t *testing.T) {
	base := Launch{Executable: "/usr/local/bin/claude", Settings: "/tmp/relay.json", Mode: "manual"}
	resumed := base
	resumed.Resume = "10000000-0000-4000-8000-000000000003"
	argv, err := resumed.Argv()
	if err != nil || !slices.Equal(argv[len(argv)-2:], []string{"--resume", resumed.Resume}) || slices.Contains(argv, "--session-id") {
		t.Errorf("argv = %q, %v; want it to end with --resume and the ID", argv, err)
	}
	both := resumed
	both.SessionID = "10000000-0000-4000-8000-000000000005"
	if _, err := both.Argv(); err == nil {
		t.Error("a launch that both names and resumes a conversation was accepted")
	}
}

func TestLaunchCanSetTheThinkingLevel(t *testing.T) {
	base := Launch{Executable: "/usr/local/bin/claude", Settings: "/tmp/relay.json", Mode: "manual", Effort: "medium"}
	argv, err := base.Argv()
	if err != nil || !slices.Equal(argv[len(argv)-2:], []string{"--effort", "medium"}) {
		t.Errorf("argv = %q, %v; want it to end with --effort medium", argv, err)
	}
	base.Effort = "enormous"
	if _, err := base.Argv(); err == nil {
		t.Error("a thinking level Claude Code does not have was accepted")
	}
}
