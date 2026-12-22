package antigravity

import (
	"testing"
	"time"

	"github.com/AMohamed0/relay/internal/chat"
)

// hosted puts a driver's reports on a real host, which decides when a
// session that left something running has finished.
func hosted(c *Chat, state chat.State) *chat.Host {
	h := &chat.Host{Settle: 20 * time.Millisecond}
	c.to, c.rest = h, state
	h.State(state)
	return h
}

// becomes waits for the host to show a state.
func becomes(t *testing.T, h *chat.Host, what string, want chat.State) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
		now := h.Snapshot().State
		now.SinceMs = 0
		if now == want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s: the session is %+v, want %+v", what, now, want)
		}
	}
}

var (
	idle = chat.State{Status: chat.StatusIdle}
	done = chat.State{Status: chat.StatusDone}
	busy = chat.State{Status: chat.StatusDone, Background: true}
)

// An answer to a side question's approval begins no turn, so the session is
// at rest again as it was before, whichever way the approval is answered.
func TestAnsweringASideQuestionLeavesTheSessionAsItWas(t *testing.T) {
	for name, answer := range map[string]func(c *Chat) error{
		"allowed":          func(c *Chat) error { return c.Answer(chat.Command{Ask: "ask:1", Option: "allow"}) },
		"denied":           func(c *Chat) error { return c.Answer(chat.Command{Ask: "ask:1", Option: "deny"}) },
		"skip permissions": func(c *Chat) error { return c.SetMode(proceeding) },
	} {
		for _, before := range []chat.State{idle, done} {
			c, _, _ := resting(t, 4)
			h := hosted(c, before)
			if err := c.Slash("btw", "what files are here?"); err != nil {
				t.Fatal(err)
			}
			for _, line := range []string{
				`{"id":5,"result":{"sessionId":"side-1"}}`,
				`{"id":6,"result":{}}`,
				`{"id":"1","method":"session/request_permission","params":{"sessionId":"side-1","toolCall":{"toolCallId":"x","name":"run_command","kind":"execute","rawInput":{"CommandLine":"ls -la"}},"options":[{"optionId":"allow","name":"Allow","kind":"allow_once"},{"optionId":"deny","name":"Deny","kind":"reject_once"}]}}`,
			} {
				c.read([]byte(line))
			}
			becomes(t, h, name+", asked", chat.State{Status: chat.StatusBlocked, Kind: "permission"})
			if err := answer(c); err != nil {
				t.Fatal(err)
			}
			becomes(t, h, name+", answered", before)
		}
	}
}

// The recording is of a command that finishes after its turn.
func TestAStepThatFinishesAfterItsTurnLeavesTheSessionDone(t *testing.T) {
	c, _, _ := resting(t, 4)
	h := hosted(c, idle)
	if err := c.Send("Run the shell command `echo one; sleep 8; echo two` and then say done."); err != nil {
		t.Fatal(err)
	}
	for _, line := range recording(t, "late-output.ndjson") {
		c.read(line)
		if len(c.asks) > 0 {
			if err := c.Answer(chat.Command{Ask: "ask:1", Option: "allow"}); err != nil {
				t.Fatal(err)
			}
			becomes(t, h, "allowed within the turn", chat.State{Status: chat.StatusWorking})
		}
	}
	becomes(t, h, "the command finished", done)
}

// agy can go on by itself, as when a timer it set wakes it. The session is
// at work while a step of it runs, and finished once nothing more comes.
func TestAgyWorkingByItselfIsShownUntilItIsThrough(t *testing.T) {
	c, _, _ := resting(t, 4)
	h := hosted(c, idle)
	step := func(status string) {
		c.read([]byte(`{"method":"session/update","params":{"sessionId":"` + conversation + `","update":{"sessionUpdate":"tool_call","toolCallId":"y","name":"run_command","kind":"execute","status":"` + status + `","rawInput":{"CommandLine":"make"}}}}`))
	}
	step("in_progress")
	c.read([]byte(`{"id":"2","method":"session/request_permission","params":{"sessionId":"` + conversation + `","toolCall":{"toolCallId":"y"},"options":[{"optionId":"allow","name":"Allow","kind":"allow_once"}]}}`))
	becomes(t, h, "it asks", chat.State{Status: chat.StatusBlocked, Kind: "permission"})
	if err := c.Answer(chat.Command{Ask: "ask:2", Option: "allow"}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(60 * time.Millisecond)
	becomes(t, h, "its command runs", busy)
	step("completed")
	c.read([]byte(`{"method":"session/update","params":{"sessionId":"` + conversation + `","update":{"sessionUpdate":"agent_message_chunk","messageId":"step-9","content":{"type":"text","text":"Built."}}}}`))
	becomes(t, h, "it is through", done)
}
