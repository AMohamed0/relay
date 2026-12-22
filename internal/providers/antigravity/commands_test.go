package antigravity

import (
	"bytes"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/AMohamed0/relay/internal/chat"
	"github.com/AMohamed0/relay/internal/events"
)

// Use a session whose recorded startup includes both the model list and
// available_commands_update. No prompts go to an installed provider.
func commandSession(t *testing.T) (*Chat, *record, *bytes.Buffer) {
	t.Helper()
	c, told, typed := began(t, Launch{Mode: "accept-edits", Model: "gemini-4-hydrogen-low", Effort: "low"})
	play(t, c, told, recording(t, "start.ndjson"), nil)
	typed.Reset()
	return c, told, typed
}

func lastKinds(told *record, count int) []events.Kind {
	var kinds []events.Kind
	for _, e := range told.reports[len(told.reports)-count:] {
		kinds = append(kinds, e.Kind)
	}
	return kinds
}

func TestSlashUsesOnlyTheCommandsAgyCurrentlyOffers(t *testing.T) {
	c, told, typed := commandSession(t)
	var names []string
	for _, cmd := range told.commands {
		names = append(names, cmd.Name)
	}
	want := []string{"model", "effort", "status", "context", "goal", "compact"}
	for _, cmd := range hostCommands {
		want = append(want, cmd.Name)
	}
	same(t, "menu", names, want)
	if model := told.commands[0]; model.Current != "gemini-4-hydrogen" || len(model.Choices) != 8 || model.Choices[0] != (chat.Choice{ID: "gemini-4-neon", Label: "Gemini 4 Neon"}) {
		t.Fatalf("model choices %+v", model)
	}
	for _, name := range []string{"unknown", "goal", "mode"} {
		if err := c.Slash(name, ""); err == nil {
			t.Fatalf("/%s without arguments was accepted", name)
		}
	}
	if typed.Len() != 0 {
		t.Fatalf("agy got %s", typed)
	}
	if err := c.Slash("goal", "fix the tests"); err != nil {
		t.Fatal(err)
	}
	same(t, "command", written(typed), []string{prompt(6, "/goal fix the tests")})
	c.read([]byte(`{"jsonrpc":"2.0","result":{"stopReason":"end_turn"},"id":6}`))
	same(t, "end of the goal", lastKinds(told, 2), []events.Kind{events.GoalEnded, events.TurnEnded})
	c.read([]byte(`{"method":"session/update","params":{"sessionId":"` + conversation + `","update":{"sessionUpdate":"available_commands_update","availableCommands":[{"name":"check","description":"Run checks","input":{"hint":"package"}},{"name":"bad name"},{"name":"model"},{"name":"check"}]}}}`))
	if len(told.commands) != 5+len(hostCommands) || told.commands[4].Name != "check" || told.commands[4].Argument != "package" {
		t.Fatalf("updated menu %+v", told.commands)
	}
	if err := c.Slash("compact", ""); err == nil {
		t.Fatal("a removed command still ran")
	}
	if err := c.Slash("check", "internal/chat"); err != nil {
		t.Fatal(err)
	}
	same(t, "commands", written(typed), []string{prompt(6, "/goal fix the tests"), prompt(7, "/check internal/chat")})
	same(t, "conversation", told.shown(), []string{"user: /goal fix the tests", "user: /check internal/chat"})
}

func TestLiveModelAndEffortUseConfigurationCalls(t *testing.T) {
	c, told, typed := commandSession(t)
	for _, name := range []string{"model", "effort"} {
		if err := c.Slash(name, "invalid"); err == nil {
			t.Fatalf("accepted an invalid %s", name)
		}
	}
	if err := c.Slash("model", "gemini-4-carbon"); err != nil {
		t.Fatal(err)
	}
	if err := c.Slash("effort", "medium"); err == nil {
		t.Fatal("changed the thinking level before the model was set")
	}
	if err := c.Send("a message"); err == nil {
		t.Fatal("a message could be sent to the wrong model")
	}
	if len(told.order) != 0 {
		t.Fatalf("claimed success without an answer: %q", told.shown())
	}
	c.read([]byte(`{"id":6,"result":{"configOptions":[{"id":"model","currentValue":"gemini-4-carbon"},{"id":"thought_level","currentValue":"low"},{"id":"mode","currentValue":"accept-edits"}]}}`))
	if err := c.Slash("effort", "xhigh"); err == nil {
		t.Fatal("offered a thinking level the new model lacks")
	}
	if err := c.Slash("effort", "medium"); err != nil {
		t.Fatal(err)
	}
	c.read([]byte(`{"id":7,"result":{"configOptions":[{"id":"model","currentValue":"gemini-4-carbon"},{"id":"thought_level","currentValue":"medium"},{"id":"mode","currentValue":"accept-edits"}]}}`))
	same(t, "requests", written(typed), []string{
		`{"jsonrpc":"2.0","id":6,"method":"session/set_config_option","params":{"sessionId":"` + conversation + `","configId":"model","value":"gemini-4-carbon"}}`,
		`{"jsonrpc":"2.0","id":7,"method":"session/set_config_option","params":{"sessionId":"` + conversation + `","configId":"thought_level","value":"medium"}}`,
	})
	if err := c.Slash("status", ""); err != nil {
		t.Fatal(err)
	}
	if err := c.Slash("context", ""); err != nil {
		t.Fatal(err)
	}
	lines := told.shown()
	if len(lines) != 4 || !strings.Contains(lines[2], "gemini-4-carbon") || !strings.Contains(lines[2], "medium") || !strings.Contains(lines[3], "1048576") {
		t.Fatalf("unexpected session details: %q", lines)
	}
	same(t, "reports", told.kinds(), []events.Kind{events.SessionStarted})
}

func TestARejectedLiveChangeLeavesTheOldModelInUse(t *testing.T) {
	c, told, typed := commandSession(t)
	if err := c.Slash("model", "gemini-4-carbon"); err != nil {
		t.Fatal(err)
	}
	c.read([]byte(`{"id":6,"error":{"code":-32602,"message":"Unavailable"}}`))
	if len(told.order) != 1 || !told.items[told.order[0]].Warn {
		t.Fatalf("missing warning: %q", told.shown())
	}
	if err := c.Slash("status", ""); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(told.shown()[1], "gemini-4-hydrogen") {
		t.Fatalf("model changed after failure: %q", told.shown())
	}
	if err := c.Slash("compact", ""); err != nil {
		t.Fatal(err)
	}
	if err := c.Slash("model", "gemini-4-carbon"); err == nil {
		t.Fatal("changed the model mid-turn")
	}
	if !slices.Contains(written(typed), prompt(7, "/compact")) {
		t.Fatalf("missing /compact: %q", written(typed))
	}
}

func TestSlashCommandsCannotAnswerAnApproval(t *testing.T) {
	c, told, typed := commandSession(t)
	if err := c.Send("Run a command."); err != nil {
		t.Fatal(err)
	}
	typed.Reset()
	play(t, c, told, recording(t, "command.ndjson")[:7], nil)
	if err := c.Slash("context", ""); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(told.shown()[len(told.order)-1], "16632") {
		t.Fatalf("missing context update: %q", told.shown())
	}
	for _, name := range []string{"goal", "compact", "allow"} {
		if err := c.Slash(name, "allow"); err == nil {
			t.Errorf("accepted /%s during an approval", name)
		}
	}
	if len(c.asks) != 1 || typed.Len() != 0 {
		t.Fatalf("approval changed: %d pending, sent %q", len(c.asks), typed.String())
	}
}

func TestAMessageIsNeverRunAsACommand(t *testing.T) {
	c, _, typed := commandSession(t)
	typed.Reset()
	// agy would run these as its own commands. Only the menu may ask for one.
	for _, text := range []string{"/goal ship it", "  /compact", "/goal\nship it"} {
		if err := c.Send(text); !errors.Is(err, errCommand) {
			t.Errorf("the message %q was taken: %v", text, err)
		}
	}
	if typed.Len() != 0 || len(c.queue) != 0 {
		t.Fatalf("a refused message was sent or kept: %q, %d queued", typed.String(), len(c.queue))
	}
	// A slash that names no command of agy's is only text.
	if err := c.Send("/tmp/build.log has the failure"); err != nil || !strings.Contains(typed.String(), "/tmp/build.log has the failure") {
		t.Errorf("a path at the start of a message: %v, sent %q", err, typed.String())
	}
}
