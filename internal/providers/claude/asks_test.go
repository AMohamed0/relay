package claude

import (
	"bytes"
	"slices"
	"strings"
	"testing"

	"github.com/AMohamed0/relay/internal/chat"
	"github.com/AMohamed0/relay/internal/events"
)

// asking is a session in a turn, and what was told and typed so far.
func asking() (*Chat, *record, *bytes.Buffer) {
	told, typed := &record{}, &bytes.Buffer{}
	c := &Chat{to: told, stdin: typed}
	c.asks, c.streamed, c.block = map[string]request{}, map[string]bool{}, map[int]string{}
	c.shown, c.steps = map[string]chat.Item{}, map[string]chat.Item{}
	return c, told, typed
}

// approval is Claude Code asking to run make. more adds to the request.
func approval(id, more string) []byte {
	return []byte(`{"type":"control_request","request_id":"` + id + `","request":{"subtype":"can_use_tool","tool_name":"Bash","input":{"command":"make"}` + more + `}}`)
}

// Subagents and parallel steps ask at the same time. As long as one of them
// waits, so does the session, whatever happens to the others.
func TestTheSessionWaitsUntilEveryAskIsAnswered(t *testing.T) {
	c, told, _ := asking()
	last := func() string { return told.states[len(told.states)-1] }
	c.read("s", approval("p1", ""))
	c.read("s", approval("p2", ""))
	c.read("s", approval("p3", ""))
	if err := c.Answer(chat.Command{Ask: "ask:p1", Option: optionAllow}); err != nil {
		t.Fatal(err)
	}
	if last() != "blocked:permission" {
		t.Errorf("with one of three answered the session says it is %q", last())
	}
	c.read("s", []byte(`{"type":"control_cancel_request","request_id":"p2"}`))
	if last() != "blocked:permission" {
		t.Errorf("with one taken back and one waiting the session says it is %q", last())
	}
	if err := c.Send("also fix the docs"); err != nil {
		t.Fatal(err)
	}
	if last() != "blocked:permission" {
		t.Errorf("after a message with one waiting the session says it is %q", last())
	}
	if err := c.Answer(chat.Command{Ask: "ask:p3", Option: optionAllow}); err != nil {
		t.Fatal(err)
	}
	if last() != "working" {
		t.Errorf("with all answered the session says it is %q", last())
	}
}

// A subagent in the background goes on waiting for its answer when the
// conversation's own turn ends, and once it has it the conversation is at
// rest with the subagent still running.
func TestABackgroundSubagentsAskOutlivesTheTurn(t *testing.T) {
	seen := &steps{}
	c, _, typed := asking()
	c.to = seen
	c.read("s", []byte(`{"type":"system","subtype":"background_tasks_changed","tasks":[{"task_id":"a1","task_type":"local_agent"}]}`))
	c.read("s", approval("own", ""))
	c.read("s", approval("sub", `,"agent_id":"a1"`))
	c.read("s", []byte(`{"type":"result","subtype":"success","uuid":"r1","result":"Started it."}`))
	if last := seen.told[len(seen.told)-1]; last != "blocked" {
		t.Errorf("the turn ended with the subagent waiting, and the session says it is %q", last)
	}
	if err := c.Answer(chat.Command{Ask: "ask:own", Option: optionAllow}); err == nil {
		t.Error("an ask of the turn that ended was answered")
	}
	typed.Reset()
	// A no stops only what the subagent asked about, not the conversation's turn.
	if err := c.Answer(chat.Command{Ask: "ask:sub", Option: optionDeny}); err != nil || !strings.Contains(typed.String(), `"behavior":"deny"`) || strings.Contains(typed.String(), "interrupt") {
		t.Errorf("the subagent was answered %s, %v", typed.String(), err)
	}
	if last := seen.told[len(seen.told)-1]; last != "done+" {
		t.Errorf("once it is answered the session says it is %q", last)
	}
}

// A plain no stops the turn because the person said so. Claude Code ends it
// the way it ends any interrupted turn, and that is no failure.
func TestATurnEndedByAPlainNoIsStoppedNotFailed(t *testing.T) {
	c, told, _ := asking()
	c.read("s", approval("p1", ""))
	if err := c.Answer(chat.Command{Ask: "ask:p1", Option: optionDeny}); err != nil {
		t.Fatal(err)
	}
	const interrupted = `{"type":"result","subtype":"error_during_execution","is_error":true,"uuid":"`
	c.read("s", []byte(interrupted+`r1"}`))
	if notice := told.items["notice:r1"]; notice.Warn || notice.Text != "Stopped." || !slices.Equal(told.kinds(), []events.Kind{events.ApprovalRequested, events.Interrupted}) {
		t.Errorf("after a plain no the chat says %q and records %v", notice.Text, told.kinds())
	}
	// A no with a reason lets the turn go on, so one that then fails has failed.
	c.read("s", approval("p2", ""))
	if err := c.Answer(chat.Command{Ask: "ask:p2", Option: optionDeny, Text: "use make -j"}); err != nil {
		t.Fatal(err)
	}
	c.read("s", []byte(interrupted+`r2"}`))
	if notice := told.items["notice:r2"]; !notice.Warn {
		t.Errorf("a turn that failed after a no with a reason says %q", notice.Text)
	}
}
