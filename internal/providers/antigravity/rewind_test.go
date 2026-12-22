package antigravity

import (
	"fmt"
	"strings"
	"testing"

	"github.com/AMohamed0/relay/internal/chat"
	"github.com/AMohamed0/relay/internal/events"
)

// cutRecord also notes where the conversation was cut.
type cutRecord struct {
	record
	cuts []string
}

func (r *cutRecord) Cut(id string) { r.cuts = append(r.cuts, id) }

// recalled is a driver that carries on the recorded conversation, at rest.
// Its three messages follow nothing, a reply of agy's, and a denied step.
func recalled(t *testing.T) (*Chat, *cutRecord, func() []string) {
	t.Helper()
	c, told, typed := began(t, Launch{Mode: "plan", Model: "gemini-4-hydrogen-low", Conversation: conversation})
	play(t, c, told, recording(t, "resume.ndjson"), nil)
	if !c.ready || len(c.userMessages) != 3 {
		t.Fatalf("ready %v with %d messages", c.ready, len(c.userMessages))
	}
	cut := &cutRecord{}
	c.to = cut
	asked := func() []string {
		lines := written(typed)
		typed.Reset()
		return lines
	}
	asked()
	return c, cut, asked
}

const (
	setModel = `{"jsonrpc":"2.0","id":%d,"method":"session/set_model","params":{"sessionId":"%s","modelId":"gemini-4-hydrogen-low"}}`
	setLevel = `{"jsonrpc":"2.0","id":%d,"method":"session/set_config_option","params":{"sessionId":"%s","configId":"thought_level","value":"low"}}`
	setMode  = `{"jsonrpc":"2.0","id":%d,"method":"session/set_config_option","params":{"sessionId":"%s","configId":"mode","value":"%s"}}`
	closing  = `{"jsonrpc":"2.0","id":%d,"method":"session/close","params":{"sessionId":"%s"}}`
	took     = `{"id":%d,"result":{"configOptions":[{"id":"mode","currentValue":"%s"}]}}`
)

// Going back is a copy that ends at the message of agy's own before the one
// picked, by the ID agy gave it, in the settings the session has now.
func TestRewindGoesOnInACopyThatEndsBeforeTheMessage(t *testing.T) {
	c, told, asked := recalled(t)
	picked := c.userMessages[1].itemID
	// The mode was changed since the session was launched in plan mode.
	c.menu.mode = "accept-edits"
	if err := c.Rewind(picked, chat.RewindConversation); err != nil {
		t.Fatal(err)
	}
	same(t, "going back", asked(), []string{
		`{"jsonrpc":"2.0","id":5,"method":"session/fork","params":{"_meta":{"jetbrains":{"air":{"fork":{"messageId":"step-5"}}}},"cwd":"/Users/sam/project","mcpServers":[],"sessionId":"` + conversation + `"}}`,
	})
	if len(told.cuts) != 0 {
		t.Error("the window was cut before agy made the copy")
	}
	if err := c.Send("Something else"); err == nil {
		t.Error("a message was taken for the conversation being left")
	}
	c.read([]byte(`{"id":5,"result":{"sessionId":"copy-1"}}`))
	c.read([]byte(`{"id":7,"result":{}}`))
	c.read([]byte(`{"id":8,"result":{}}`))
	c.read([]byte(fmt.Sprintf(took, 9, "accept-edits")))
	same(t, "moving over", asked(), []string{
		fmt.Sprintf(closing, 6, conversation), fmt.Sprintf(setModel, 7, "copy-1"), fmt.Sprintf(setLevel, 8, "copy-1"), fmt.Sprintf(setMode, 9, "copy-1", "accept-edits"),
	})
	same(t, "cuts", told.cuts, []string{picked})
	same(t, "reports", told.kinds(), []events.Kind{events.SessionStarted})
	if told.reports[0].Session != "copy-1" || !c.ready || c.broken != nil {
		t.Errorf("reported %+v, ready %v, broken %v", told.reports[0], c.ready, c.broken)
	}
	// What is sent next takes the picked message's place, after the same reply.
	if err := c.Send("Something else"); err != nil {
		t.Fatal(err)
	}
	if last := c.userMessages[1]; len(c.userMessages) != 2 || last.after != "step-5" {
		t.Errorf("the messages are now %+v", c.userMessages)
	}
}

func TestRewindToTheFirstMessageBeginsANewConversation(t *testing.T) {
	c, told, asked := recalled(t)
	if err := c.Rewind(c.userMessages[0].itemID, chat.RewindConversation); err != nil {
		t.Fatal(err)
	}
	same(t, "going back", asked(), []string{`{"jsonrpc":"2.0","id":5,"method":"session/new","params":{"cwd":"/Users/sam/project","mcpServers":[]}}`})
	c.read([]byte(`{"id":5,"result":{"sessionId":"new-1"}}`))
	if c.session != "new-1" || len(told.cuts) != 1 || len(c.userMessages) != 0 {
		t.Errorf("in session %q with cuts %q and messages %+v", c.session, told.cuts, c.userMessages)
	}
}

// Where agy names no point just before the message, or makes no copy, the
// conversation stays whole in the window as it does with agy.
func TestRewindThatCannotBeDoneLeavesTheConversation(t *testing.T) {
	c, told, asked := recalled(t)
	if err := c.Rewind(c.userMessages[2].itemID, chat.RewindConversation); err == nil || !strings.Contains(err.Error(), "nothing was rewound") {
		t.Errorf("a message that follows a step: %v", err)
	}
	if lines := asked(); len(lines) != 0 {
		t.Errorf("agy was asked %q", lines)
	}
	if err := c.Rewind(c.userMessages[1].itemID, chat.RewindConversation); err != nil {
		t.Fatal(err)
	}
	c.read([]byte(`{"id":5,"error":{"code":-32602,"message":"Unknown message."}}`))
	same(t, "conversation", told.shown(), []string{"notice: Antigravity could not rewind the conversation. Unknown message."})
	if len(told.cuts) != 0 || c.session != conversation || len(c.userMessages) != 3 {
		t.Errorf("in session %q with cuts %q and %d messages", c.session, told.cuts, len(c.userMessages))
	}
	if err := c.Send("Go on"); err != nil {
		t.Errorf("the session takes no message afterwards: %v", err)
	}
}

// A message sent live follows the reply agy named as it wrote it. One that
// steers a turn lands in the middle of one, so there is no going back to it.
func TestRewindUsesTheIDsOfRepliesInThisSession(t *testing.T) {
	c, _, _ := resting(t, 4)
	reply := func(step string) {
		c.read([]byte(`{"method":"session/update","params":{"sessionId":"` + conversation + `","update":{"sessionUpdate":"agent_message_chunk","messageId":"` + step + `","content":{"type":"text","text":"Noted."}}}}`))
	}
	for _, d := range []chat.Draft{{Text: "first"}, {Text: "second"}, {Text: "steer", Steer: true}} {
		if err := c.SendDraft(d); err != nil {
			t.Fatal(err)
		}
		reply("step-" + d.Text)
		if d.Text == "first" {
			c.read([]byte(`{"id":5,"result":{"stopReason":"end_turn"}}`))
		}
	}
	var after []string
	for _, m := range c.userMessages {
		after = append(after, m.after)
	}
	same(t, "what each message follows", after, []string{"", "step-first", ""})
}
