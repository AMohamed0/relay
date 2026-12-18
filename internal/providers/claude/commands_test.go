package claude

import (
	"bytes"
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/AMohamed0/relay/internal/chat"
)

type menuRecord struct {
	record
	menu map[string]chat.SlashCommand
}

func (r *menuRecord) Commands(commands []chat.SlashCommand) {
	r.menu = make(map[string]chat.SlashCommand)
	for _, command := range commands {
		r.menu[command.Name] = command
	}
}

// These fields are from Claude Code 2.1.347 in print mode, before a prompt.
const initialized = `{"type":"control_response","response":{"request_id":"relay-commands","subtype":"success","response":{
"commands":[{"name":"check","description":"Run checks (user)","argumentHint":"[scope]"},
{"name":"model","argumentHint":"<model>"},{"name":"effort"},{"name":"usage","menuDescription":"Show usage","aliases":["cost","stats"]},
{"name":"config","aliases":["settings"]},{"name":"focus"},{"name":"fast"},{"name":"clear","aliases":["new","reset"]}],
"fast_mode_disabled_reason":"sdk_opt_in_required",
"models":[{"value":"default","displayName":"Default (recommended)"},{"value":"haiku","displayName":"Haiku"}]}}}`

func TestClaudeCodeCommandsFollowTheRunningSession(t *testing.T) {
	told, typed := &menuRecord{}, &bytes.Buffer{}
	c := &Chat{to: told, stdin: typed, Launch: Launch{Model: "haiku"}}
	c.read("s", []byte(initialized))
	if len(told.order) != 0 || len(told.reports) != 0 || typed.Len() != 0 {
		t.Fatal("discovering commands sent or displayed a prompt")
	}
	model := told.menu["model"]
	if model.Current != "haiku" || !slices.Equal(model.Choices, []chat.Choice{{ID: "default", Label: "Default (recommended)"}, {ID: "haiku", Label: "Haiku"}}) {
		t.Fatalf("model picker = %+v", model)
	}
	if told.menu["check"].Argument != "[scope]" || told.menu["cost"].Description != "Show usage" || len(told.menu["effort"].Choices) == 0 {
		t.Fatalf("missing commands, aliases or hints in %+v", told.menu)
	}
	for _, name := range []string{"focus", "fast", "new", "clear", "reset", "unknown", "check extra"} {
		if _, exists := told.menu[name]; exists || c.Slash(name, "") == nil {
			t.Errorf("offered or sent unsupported command %q", name)
		}
	}
	// The same line sent as a message stays a message: it is marked so that
	// Claude Code reads it as text and runs nothing.
	if err := c.Send("/config permissionMode=auto"); err != nil {
		t.Fatal(err)
	}
	var plain struct {
		Composed bool `json:"client_composed"`
		Message  struct{ Content string }
	}
	if err := json.Unmarshal(typed.Bytes(), &plain); err != nil || !plain.Composed || plain.Message.Content != "/config permissionMode=auto" {
		t.Fatalf("a message that looks like a command was sent as %q", typed.String())
	}
	typed.Reset()
	if err := c.Send("please run /config for me"); err != nil || strings.Contains(typed.String(), "client_composed") {
		t.Fatalf("an ordinary message was sent as %q, %v", typed.String(), err)
	}
	typed.Reset()
	for _, pair := range [][2]string{{"model", "haiku"}, {"effort", "high"}, {"check", "two words\nnext"}, {"config", ""}} {
		if err := c.Slash(pair[0], pair[1]); err != nil {
			t.Fatal(err)
		}
		var out struct {
			Type    string
			Message struct{ Role, Content string }
		}
		if err := json.Unmarshal(typed.Bytes(), &out); err != nil || out.Type != "user" || out.Message.Role != "user" || out.Message.Content != strings.TrimSpace("/"+pair[0]+" "+pair[1]) {
			t.Fatalf("command sent as %q", typed.String())
		}
		typed.Reset()
	}
	c.read("s", []byte(`{"type":"system","subtype":"commands_changed","commands":[{"name":"model"},{"name":"new-skill"}]}`))
	if len(told.menu["model"].Choices) != 2 || told.menu["new-skill"].Name != "new-skill" || c.Slash("check", "") == nil {
		t.Errorf("stale or incomplete commands after a reload: %+v", told.menu)
	}
}

func TestClaudeCodeShowsCommandsAndLocalReplies(t *testing.T) {
	told := &menuRecord{}
	c := &Chat{to: told}
	c.read("s", []byte(initialized))
	c.read("s", []byte(`{"type":"assistant","uuid":"a1","local_command_run":{"command":"model","args":"haiku","form":"note"},"message":{"id":"m1","content":[{"type":"text","text":"Set model to Haiku"}]}}`))
	c.read("s", []byte(`{"type":"user","uuid":"u1","message":{"role":"user","content":"<command-message>check</command-message>\n<command-name>/check</command-name>\n<command-args>my file</command-args>"}}`))
	if got := told.shown(); !slices.Equal(got, []string{"user: /model haiku", "text: Set model to Haiku", "user: /check my file"}) || told.menu["model"].Current != "haiku" {
		t.Fatalf("shown = %q, model = %+v", got, told.menu["model"])
	}
}

func TestClaudeStatusUsesAppliedSettingsWithoutStartingATurn(t *testing.T) {
	told, typed := &menuRecord{}, &bytes.Buffer{}
	c := &Chat{to: told, stdin: typed, Launch: Launch{Mode: "manual", Model: "opus", Effort: "medium"}}
	c.read("s", []byte(`{"type":"control_response","response":{"request_id":"relay-commands","subtype":"success","response":{
	"commands":[{"name":"model","builtin":true},{"name":"effort","builtin":true},{"name":"docx","description":"Edit documents"}],
	"current_permission_mode":"default","output_style":"Concise","claude_code_version":"2.1.347",
	"models":[{"value":"default","resolvedModel":"claude-opus-5-5"},{"value":"haiku","resolvedModel":"claude-haiku-5-5"}]}}}`))
	if told.menu["status"].Name != "status" || told.menu["docx"].Name != "docx" {
		t.Fatal("missing status or synced docx skill")
	}
	// /status is a panel in the terminal. Its facts are asked of Claude Code,
	// which starts no turn, and what it answers is laid out as it gave it.
	if err := c.Slash("status", ""); err != nil {
		t.Fatal(err)
	}
	var request struct {
		Type    string
		ID      string `json:"request_id"`
		Request struct{ Subtype string }
	}
	if err := json.Unmarshal(typed.Bytes(), &request); err != nil || request.Type != "control_request" || request.Request.Subtype != "get_status" {
		t.Fatalf("expected a status request, got %s", typed)
	}
	c.read("s", []byte(`{"type":"control_response","response":{"request_id":"`+request.ID+`","subtype":"success","response":{"sections":[
	{"title":"Session","rows":[{"label":"Version","value":"2.1.348"},{"label":"cwd","value":"/Users/sam/project"}]},
	{"title":"Environment","rows":[{"label":"Model","value":"claude-haiku-5-5"}]}]}}}`))
	card := told.items["card:"+request.ID].Card
	if card == nil || card.Title != "Status" || len(card.Sections) != 2 || !reflect.DeepEqual(card.Sections[0].Rows[0], chat.Row{Label: "Version", Value: "2.1.348"}) || card.Sections[1].Rows[0].Value != "claude-haiku-5-5" {
		t.Fatalf("the status card is %+v", card)
	}
	if len(told.states) != 0 || len(told.reports) != 0 {
		t.Fatal("status started a turn")
	}
	// The settings Claude Code applied keep the pickers true, and what else
	// its answer holds is never shown.
	c.read("s", []byte(`{"type":"control_response","response":{"request_id":"relay-settings","subtype":"success","response":{"applied":{"model":"claude-haiku-5-5","effort":"high"},"effective":{"env":{"SECRET":"must not appear"}}}}}`))
	if told.menu["model"].Current != "haiku" || told.menu["effort"].Current != "high" {
		t.Fatalf("stale pickers: %+v", told.menu)
	}
	if shown := strings.Join(told.shown(), " "); strings.Contains(shown, "must not appear") {
		t.Fatal("the settings answer was shown")
	}
	typed.Reset()
	if err := c.Slash("skills", ""); err != nil || typed.Len() != 0 || !strings.Contains(strings.Join(told.shown(), " "), "/docx") {
		t.Errorf("missing skill list: %v %q", err, told.shown())
	}
}

func TestComposerControlsUseClaudeCodeRequests(t *testing.T) {
	told, typed := &menuRecord{}, &bytes.Buffer{}
	agent := &Chat{to: told, stdin: typed}
	agent.read("s", []byte(strings.Replace(initialized, `"value":"default"`, `"value":"default","supportsFastMode":true`, 1)))
	for _, test := range []struct {
		name, value, wire string
	}{
		{"background", "", `"subtype":"background_tasks"`},
		{"fast", "on", `"settings":{"fastMode":true}`},
		{"thinking", "off", `"max_thinking_tokens":0`},
		{"thinking", "on", `"max_thinking_tokens":null`},
	} {
		typed.Reset()
		if err := agent.Slash(test.name, test.value); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(typed.String(), test.wire) {
			t.Fatalf("/%s sent %s", test.name, typed.String())
		}
		var request struct {
			ID string `json:"request_id"`
		}
		if err := json.Unmarshal(typed.Bytes(), &request); err != nil {
			t.Fatal(err)
		}
		agent.controlApplied(request.ID, true, "")
		if test.value != "" && told.menu[test.name].Current != test.value {
			t.Fatalf("/%s current = %q, want %q", test.name, told.menu[test.name].Current, test.value)
		}
	}
	agent.settings.model = "claude-opus-5-5"
	typed.Reset()
	if err := agent.Slash("thinking", "off"); err == nil || typed.Len() != 0 {
		t.Fatal("Relay tried to disable an always-thinking model")
	}
}
