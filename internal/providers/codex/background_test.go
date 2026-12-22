package codex

import (
	"bytes"
	"testing"

	"github.com/AMohamed0/relay/internal/chat"
)

func TestATurnIsNotTheEndWhileAHelperWorks(t *testing.T) {
	c, rec, _ := midway(threadHelper)
	const helper = "01900000-0000-7000-8000-000000000019"
	state := func(what string, status string, background bool) {
		t.Helper()
		if got := rec.Snapshot().State; got.Status != status || got.Background != background {
			t.Errorf("%s: %+v, want %s with background %v", what, got, status, background)
		}
	}
	c.helpers[helper] = "agent:" + helper
	c.read([]byte(`{"method":"turn/started","params":{"threadId":"` + threadHelper + `","turn":{"id":"t1"}}}`))
	c.read([]byte(`{"method":"turn/started","params":{"threadId":"` + helper + `","turn":{"id":"h1"}}}`))
	state("the helper works within the turn", chat.StatusWorking, false)
	c.read([]byte(`{"method":"turn/completed","params":{"threadId":"` + threadHelper + `","turn":{"id":"t1","status":"completed"}}}`))
	state("the turn ended first", chat.StatusDone, true)
	c.read([]byte(`{"method":"turn/started","params":{"threadId":"` + threadHelper + `","turn":{"id":"t2"}}}`))
	c.read([]byte(`{"method":"turn/completed","params":{"threadId":"` + helper + `","turn":{"id":"h1","status":"completed"}}}`))
	state("the helper ended within another turn", chat.StatusWorking, false)
	c.read([]byte(`{"method":"turn/completed","params":{"threadId":"` + threadHelper + `","turn":{"id":"t2","status":"completed"}}}`))
	state("nothing is left", chat.StatusDone, false)
}

// withHelper returns a driver in a turn that has started a helper, which is
// in a turn of its own.
func withHelper() (*Chat, *recorder, *bytes.Buffer) {
	c, rec, wrote := midway(threadHelper)
	say(c, "turn/started", `{"threadId":"`+threadHelper+`","turn":{"id":"t1","status":"inProgress"}}`)
	say(c, "item/completed", `{"threadId":"`+threadHelper+`","turnId":"t1","item":{"type":"subAgentActivity","id":"a1","kind":"started","agentThreadId":"`+helperThread+`","agentPath":"/root/tests"}}`)
	say(c, "turn/started", `{"threadId":"`+helperThread+`","turn":{"id":"h1","status":"inProgress"}}`)
	return c, rec, wrote
}

const (
	helperThread = "01900000-0000-7000-8000-000000000019"
	helperAsk    = `{"method":"item/commandExecution/requestApproval","id":50,"params":{"threadId":"` + helperThread + `","turnId":"h1","itemId":"c1","command":"make test"}}`
)

func TestAHelpersApprovalOutlivesTheTurnThatStartedIt(t *testing.T) {
	c, rec, wrote := withHelper()
	say(c, "item/started", `{"threadId":"`+threadHelper+`","turnId":"t1","item":{"type":"commandExecution","id":"m1","command":"sleep 9","status":"inProgress"}}`)
	say(c, "item/started", `{"threadId":"`+helperThread+`","turnId":"h1","item":{"type":"commandExecution","id":"c1","command":"make test","status":"inProgress"}}`)
	say(c, "item/agentMessage/delta", `{"threadId":"`+helperThread+`","itemId":"r1","delta":"Running "}`)
	c.read([]byte(helperAsk))
	c.read([]byte(`{"method":"item/commandExecution/requestApproval","id":51,"params":{"threadId":"` + threadHelper + `","turnId":"t1","itemId":"m1","command":"sleep 9"}}`))
	say(c, "turn/completed", `{"threadId":"`+threadHelper+`","turn":{"id":"t1","status":"interrupted"}}`)
	// Only what the thread itself was doing ends with its turn.
	if ask := rec.item("ask:51"); !ask.Done || ask.Ask.Answer != "No longer needed" || rec.item("m1").Tool.Status != chat.ToolFailed {
		t.Errorf("the thread's own ask and step were left open: %+v", ask.Ask)
	}
	if rec.item("ask:50").Ask.Answer != "" || rec.item("c1").Tool.Status != chat.ToolRunning || rec.item("agent:"+helperThread).Tool.Status != chat.ToolRunning {
		t.Errorf("the helper's work was ended with the turn: %q", rec.outline())
	}
	if state := rec.Snapshot().State; state.Status != chat.StatusBlocked || state.Kind != chat.AskPermission {
		t.Errorf("state = %+v, want it waiting for the helper's approval", state)
	}
	say(c, "item/agentMessage/delta", `{"threadId":"`+helperThread+`","itemId":"r1","delta":"the tests"}`)
	if got := rec.item("r1").Text; got != "Running the tests" {
		t.Errorf("the helper's reply reads %q", got)
	}
	sent(wrote)
	if err := c.Answer(chat.Command{Ask: "ask:50", Option: optionAllow}); err != nil {
		t.Fatal(err)
	}
	same(t, "the answer", sent(wrote), []string{`{"id":50,"result":{"decision":"accept"}}`})
}

func TestAnsweringAHelperAtRestDoesNotStartWork(t *testing.T) {
	c, rec, _ := withHelper()
	state := func(what, status string, background bool) {
		t.Helper()
		if got := rec.Snapshot().State; got.Status != status || got.Background != background {
			t.Errorf("%s: %+v, want %s with background %v", what, got, status, background)
		}
	}
	say(c, "turn/completed", `{"threadId":"`+threadHelper+`","turn":{"id":"t1","status":"completed"}}`)
	c.read([]byte(helperAsk))
	state("the helper asks", chat.StatusBlocked, false)
	if err := c.Answer(chat.Command{Ask: "ask:50", Option: optionAllow}); err != nil {
		t.Fatal(err)
	}
	state("the helper goes on", chat.StatusDone, true)
	// An ask left when the helper's own turn ends is over with it.
	c.read([]byte(helperAsk))
	say(c, "turn/completed", `{"threadId":"`+helperThread+`","turn":{"id":"h1","status":"completed"}}`)
	if ask := rec.item("ask:50").Ask; ask.Answer != "No longer needed" {
		t.Errorf("the helper's ask = %+v, want it settled", ask)
	}
	state("the helper has finished", chat.StatusDone, false)
	// A message puts the session to work again before Codex names its turn.
	if err := c.Send("Go on"); err != nil {
		t.Fatal(err)
	}
	state("a message is sent", chat.StatusWorking, false)
	c.read([]byte(`{"id":1,"error":{"code":-32600,"message":"no"}}`))
	state("the message is refused", chat.StatusDone, false)
}
