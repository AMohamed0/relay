package codex

import (
	"bufio"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/AMohamed0/relay/internal/events"
)

// These payloads follow the Codex hooks documentation, for the hooks the
// captured session did not exercise.
func TestParseFollowsTheDocumentedPayloads(t *testing.T) {
	stop, err := Parse([]byte(`{"session_id":"s-1","turn_id":"t-1","cwd":"/work","hook_event_name":"Stop","model":"gpt-6.2-sol","stop_hook_active":false,"last_assistant_message":"Tests pass."}`))
	if err != nil || stop.Kind != events.TurnEnded || stop.Turn != "t-1" || stop.Result != "Tests pass." || stop.Provider != Provider {
		t.Errorf("stop = %+v, %v", stop, err)
	}
	approval, err := Parse([]byte(`{"session_id":"s-1","turn_id":"t-2","hook_event_name":"PermissionRequest","tool_name":"Bash","tool_input":{"command":"git push origin main","description":null}}`))
	if err != nil || approval.Kind != events.ApprovalRequested || approval.Tool != "Bash" || approval.Detail != "git push origin main" {
		t.Errorf("approval = %+v, %v", approval, err)
	}
	tool, err := Parse([]byte(`{"session_id":"s-1","turn_id":"t-2","hook_event_name":"PostToolUse","tool_name":"Bash","tool_use_id":"call-9","tool_input":{"command":"make test"},"tool_response":"ok"}`))
	if err != nil || tool.Kind != events.ToolFinished || tool.ToolUse != "call-9" || tool.Detail != "" || tool.Result != "" {
		t.Errorf("tool = %+v, %v; tool output must not be kept", tool, err)
	}
	helper, err := Parse([]byte(`{"session_id":"s-1","turn_id":"t-2","hook_event_name":"SubagentStop","agent_id":"a-3","agent_type":"worker","last_assistant_message":"done"}`))
	if err != nil || helper.Kind != events.HelperEnded || helper.Helper != "a-3" {
		t.Errorf("helper = %+v, %v", helper, err)
	}
	if _, err := Parse([]byte(`{"session_id":"s-1","hook_event_name":"PreModelRequest"}`)); !errors.Is(err, events.ErrIgnored) {
		t.Errorf("a hook Relay does not listen to: err = %v, want ErrIgnored", err)
	}
	if _, err := Parse([]byte(`{"hook_event_name":"Stop"}`)); err == nil || errors.Is(err, events.ErrIgnored) {
		t.Errorf("no session: err = %v, want a failure", err)
	}
}

func TestLaunchPassesHooksWithoutTouchingCodexFiles(t *testing.T) {
	argv, err := Launch{Executable: "/opt/homebrew/bin/codex", Reporter: `/Apps/Relay "beta"/relay`, Sandbox: "workspace-write", Model: "gpt-6.2-sol"}.Argv()
	if err != nil {
		t.Fatal(err)
	}
	head := []string{"/opt/homebrew/bin/codex", "--sandbox", "workspace-write", "--ask-for-approval", "on-request", "--model", "gpt-6.2-sol"}
	if !slices.Equal(argv[:len(head)], head) {
		t.Fatalf("argv starts %q\nwant        %q", argv[:len(head)], head)
	}
	overrides := argv[len(head):]
	if len(overrides) != 2*len(kinds) {
		t.Fatalf("%d override arguments, want one -c pair for each of %d hooks", len(overrides), len(kinds))
	}
	const stop = `hooks.Stop=[{hooks=[{type="command",command="'/Apps/Relay \"beta\"/relay' hook codex",timeout=10}]}]`
	if !slices.Contains(overrides, stop) {
		t.Errorf("no override reads %s\ngot %q", stop, overrides)
	}
	for _, arg := range argv {
		if strings.Contains(arg, "bypass") || strings.Contains(arg, "never") || strings.Contains(arg, "danger") {
			t.Errorf("argument %q removes one of Codex's own checks", arg)
		}
	}
	for name, launch := range map[string]Launch{
		"bare command":  {Executable: "codex", Reporter: "/relay", Sandbox: "read-only"},
		"bare reporter": {Executable: "/opt/homebrew/bin/codex", Reporter: "relay", Sandbox: "read-only"},
		"full access":   {Executable: "/opt/homebrew/bin/codex", Reporter: "/relay", Sandbox: "danger-full-access"},
		"no sandbox":    {Executable: "/opt/homebrew/bin/codex", Reporter: "/relay"},
	} {
		if _, err := launch.Argv(); err == nil {
			t.Errorf("%s: launch was accepted", name)
		}
	}
}

func TestLaunchResumesAnEarlierSession(t *testing.T) {
	argv, err := Launch{Executable: "/opt/homebrew/bin/codex", Reporter: "/relay", Sandbox: "read-only", Resume: "0199-abc"}.Argv()
	if err != nil {
		t.Fatal(err)
	}
	// The options follow the subcommand and the session ID comes last.
	if argv[1] != "resume" || argv[2] != "--sandbox" || argv[len(argv)-1] != "0199-abc" {
		t.Errorf("argv = %q, want codex resume <options> <session>", argv)
	}
}

// The session to resume is Codex's last argument, with nothing before it to
// say what it is. A stored ID that reads as an option must never get there.
func TestLaunchRefusesASessionThatReadsAsAnOption(t *testing.T) {
	for _, id := range []string{"--dangerously-bypass-approvals-and-sandbox", "-c", "--sandbox=danger-full-access", "a b"} {
		argv, err := Launch{Executable: "/opt/homebrew/bin/codex", Reporter: "/relay", Sandbox: "read-only", Resume: id}.Argv()
		if !errors.Is(err, events.ErrUnsafeID) {
			t.Errorf("resuming %q gave %q, %v; want it refused", id, argv, err)
		}
	}
}

// fixture holds the payloads Codex CLI 0.177.4 sent during the session proof:
// a plain turn, a command the sandbox refused, an approval prompt that was
// declined, an interrupted turn and a clean quit, then a second session that
// was quit at once.
const fixture = "../../../tests/fixtures/codex-0.177.4-hooks.jsonl"

func TestParseReadsTheCapturedHooks(t *testing.T) {
	file, err := os.Open(fixture)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	var kinds []events.Kind
	var parsed []events.Event
	lines := bufio.NewScanner(file)
	lines.Buffer(nil, 1<<20)
	for lines.Scan() {
		event, err := Parse(lines.Bytes())
		if err != nil {
			t.Fatal(err)
		}
		if event.Provider != Provider || event.Session == "" || len(event.Digest) != 64 {
			t.Errorf("%s: provider %q, session %q", event.Kind, event.Provider, event.Session)
		}
		for _, private := range []string{"Reply with", "Count slowly", "rollout-", "operation not permitted"} {
			if strings.Contains(event.Detail+event.Result+event.Tool, private) {
				t.Errorf("%s keeps %q: prompts, tool output and paths stay with the provider", event.Kind, private)
			}
		}
		kinds = append(kinds, event.Kind)
		parsed = append(parsed, event)
	}
	if err := lines.Err(); err != nil {
		t.Fatal(err)
	}
	want := []events.Kind{
		events.SessionStarted,
		events.PromptSubmitted, events.TurnEnded,
		events.PromptSubmitted, events.ToolStarted, events.ToolFinished, events.TurnEnded,
		events.PromptSubmitted, events.ToolStarted, events.ApprovalRequested, events.Interrupted,
		events.PromptSubmitted, events.Interrupted,
		events.SessionEnded,
		// A second session that was quit before its first prompt. Codex
		// reports a session's start only with that prompt, and its end always.
		events.SessionEnded,
	}
	if !slices.Equal(kinds, want) {
		t.Fatalf("kinds = %v\nwant    %v", kinds, want)
	}
	if first := parsed[2]; first.Result != "ok" || first.Turn == "" || first.Key() == "" {
		t.Errorf("the first result = %+v, want ok with a turn that identifies it", first)
	}
	if asked := parsed[9]; asked.Tool != "Bash" || asked.Detail != "touch proof.txt" {
		t.Errorf("the approval = %+v, want the command Codex asked about", asked)
	}
	if started, finished := parsed[4], parsed[5]; started.ToolUse == "" || started.ToolUse != finished.ToolUse {
		t.Errorf("tool IDs %q and %q, want one ID for the start and the finish", started.ToolUse, finished.ToolUse)
	}
	if parsed[14].Session == parsed[0].Session {
		t.Error("the second session's end carries the first session's ID")
	}
	if parsed[0].Detail != "startup" || parsed[13].Detail != "other" {
		t.Errorf("start %q and end %q, want Codex's own words", parsed[0].Detail, parsed[13].Detail)
	}
}

func TestLaunchCanSetTheReasoningEffort(t *testing.T) {
	argv, err := Launch{Executable: "/opt/homebrew/bin/codex", Reporter: "/relay", Sandbox: "read-only", Effort: "medium"}.Argv()
	if err != nil || !slices.Contains(argv, `model_reasoning_effort="medium"`) {
		t.Errorf("argv = %q, %v; want the effort passed as a config override", argv, err)
	}
	if _, err := (Launch{Executable: "/opt/homebrew/bin/codex", Reporter: "/relay", Sandbox: "read-only", Effort: "none"}).Argv(); err == nil {
		t.Error("an effort Relay does not support was accepted")
	}
}
