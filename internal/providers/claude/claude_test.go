package claude

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/AMohamed0/relay/internal/events"
)

// options returns what a launch adds to the fixed start of the command line:
// everything from the settings file on.
func options(t *testing.T, l Launch) []string {
	t.Helper()
	argv, err := l.ChatArgv()
	if err != nil {
		t.Fatal(err)
	}
	at := slices.Index(argv, "--settings")
	if at < 0 || argv[0] != l.Executable {
		t.Fatalf("argv = %q, want the program first and its settings named", argv)
	}
	return argv[at:]
}

func TestLaunchAlwaysNamesItsPermissionMode(t *testing.T) {
	base := Launch{Executable: "/opt/homebrew/bin/claude", Settings: "/tmp/relay/claude.json", Mode: "manual"}
	want := []string{"--settings", "/tmp/relay/claude.json", "--permission-mode", "manual"}
	if got := options(t, base); !slices.Equal(got, want) {
		t.Fatalf("options = %q\nwant      %q", got, want)
	}
	withID := base
	withID.SessionID = "0b6c1f0e-4c1e-4d2a-9d3b-2a8a1c5f7e10"
	if got := options(t, withID); !slices.Equal(got[len(got)-2:], []string{"--session-id", withID.SessionID}) {
		t.Errorf("options = %q, want the session ID last", got)
	}

	for name, launch := range map[string]Launch{
		"bare command":      {Executable: "claude", Settings: base.Settings, Mode: "manual"},
		"relative settings": {Executable: base.Executable, Settings: "claude.json", Mode: "manual"},
		"no mode":           {Executable: base.Executable, Settings: base.Settings},
		"unknown mode":      {Executable: base.Executable, Settings: base.Settings, Mode: "yes"},
	} {
		if _, err := launch.ChatArgv(); err == nil {
			t.Errorf("%s: launch was accepted", name)
		}
	}
}

// A worker reports by running Relay's task command. The settings allow that
// one command, written as a task's brief writes it, and nothing else.
func TestSettingsAllowOnlyRelaysOwnTaskCommand(t *testing.T) {
	raw, err := ChatSettings("/Users/pat/My Apps/Relay.app/Contents/Helpers/it's relay")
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
	if len(settings.Permissions) != 1 || len(allow) != 2 || allow[0] != rule || allow[1] != "mcp__relay__*" {
		t.Errorf("permissions = %s\nwant only allow: [%s, mcp__relay__*]", raw, rule)
	}
	for _, key := range []string{"defaultMode", "bypassPermissions", "skipDangerousModePermissionPrompt", "additionalDirectories"} {
		if strings.Contains(string(raw), key) {
			t.Errorf("the settings set %s, which Relay never does", key)
		}
	}
	if _, err := ChatSettings("relay"); err == nil {
		t.Error("a bare reporter name was accepted")
	}
	mcpRaw, err := MCPConfigJSON("/Applications/Relay.app/Contents/Helpers/relay")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(mcpRaw), `"relay"`) || !strings.Contains(string(mcpRaw), `"mcp"`) {
		t.Errorf("unexpected mcp config: %s", mcpRaw)
	}
	argv, err := Launch{
		Executable: "/opt/homebrew/bin/claude", Settings: "/tmp/relay/claude.json", Mode: "plan",
		MCPConfig: "/tmp/relay/claude-mcp.json", AppendSystemPrompt: "Use relay_delegate.",
	}.ChatArgv()
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(argv, " ")
	if !strings.Contains(joined, "--mcp-config /tmp/relay/claude-mcp.json") || !strings.Contains(joined, "--append-system-prompt Use relay_delegate.") {
		t.Errorf("argv missing MCP/system prompt flags: %q", argv)
	}
}

func TestLaunchCanNameAModel(t *testing.T) {
	got := options(t, Launch{Executable: "/opt/homebrew/bin/claude", Settings: "/tmp/relay/claude.json", Mode: "plan", Model: "haiku"})
	want := []string{"--settings", "/tmp/relay/claude.json", "--permission-mode", "plan", "--model", "haiku"}
	if !slices.Equal(got, want) {
		t.Errorf("options = %q\nwant      %q", got, want)
	}
}

func TestLaunchRefusesAConversationThatReadsAsAnOption(t *testing.T) {
	base := Launch{Executable: "/usr/local/bin/claude", Settings: "/tmp/relay.json", Mode: "manual"}
	for _, id := range []string{"--dangerously-skip-permissions", "-p", "a b"} {
		resumed, named := base, base
		resumed.Resume, named.SessionID = id, id
		for _, launch := range []Launch{resumed, named} {
			if argv, err := launch.ChatArgv(); !errors.Is(err, events.ErrUnsafeID) {
				t.Errorf("%q gave %q, %v; want it refused", id, argv, err)
			}
		}
	}
}

func TestLaunchResumesAnEarlierConversation(t *testing.T) {
	base := Launch{Executable: "/usr/local/bin/claude", Settings: "/tmp/relay.json", Mode: "manual"}
	resumed := base
	resumed.Resume = "10000000-0000-4000-8000-000000000003"
	if got := options(t, resumed); !slices.Equal(got[len(got)-2:], []string{"--resume", resumed.Resume}) || slices.Contains(got, "--session-id") {
		t.Errorf("options = %q, want them to end with --resume and the ID", got)
	}
	both := resumed
	both.SessionID = "10000000-0000-4000-8000-000000000005"
	if _, err := both.ChatArgv(); err == nil {
		t.Error("a launch that both names and resumes a conversation was accepted")
	}
}

func TestLaunchCanSetTheThinkingLevel(t *testing.T) {
	base := Launch{Executable: "/usr/local/bin/claude", Settings: "/tmp/relay.json", Mode: "manual", Effort: "medium"}
	if got := options(t, base); !slices.Equal(got[len(got)-2:], []string{"--effort", "medium"}) {
		t.Errorf("options = %q, want them to end with --effort medium", got)
	}
	base.Effort = "enormous"
	if _, err := base.ChatArgv(); err == nil {
		t.Error("a thinking level Claude Code does not have was accepted")
	}
}

// A checker runs by itself: in auto mode whatever the session names, and
// without the tools that change files, the person's own MCP servers, or Git's
// commit and push.
func TestAnUnattendedLaunchIsAutomaticAndCannotEdit(t *testing.T) {
	l := Launch{Executable: "/opt/homebrew/bin/claude", Settings: "/tmp/relay/claude.json", Mode: "plan", Unattended: true}
	want := []string{"--settings", "/tmp/relay/claude.json", "--permission-mode", "auto", "--permission-prompts", "none", "--strict-mcp-config", "--disallowedTools",
		"Edit,Write,NotebookEdit,Bash(git commit:*),Bash(git push:*),Bash(git -C * commit),Bash(git -C * commit *),Bash(git -C * push),Bash(git -C * push *)"}
	if got := options(t, l); !slices.Equal(got, want) {
		t.Errorf("options = %q\nwant      %q", got, want)
	}
}
