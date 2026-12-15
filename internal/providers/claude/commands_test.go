package claude

import (
	"bytes"
	"encoding/json"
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
	for _, line := range [][2]string{{"settings", "verbose=true permissionMode=auto"}, {"config", "permissions.defaultMode=auto"}, {"config", "PermissionMode=plan"}} {
		if c.Slash(line[0], line[1]) == nil || typed.Len() != 0 {
			t.Fatalf("/%s %s could change what the session may do without asking", line[0], line[1])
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
	for _, pair := range [][2]string{{"model", "haiku"}, {"effort", "high"}, {"check", "two words\nnext"}, {"cost", ""}} {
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
