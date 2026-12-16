package antigravity

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/AMohamed0/relay/internal/chat"
	"github.com/AMohamed0/relay/internal/events"
)

func TestDraftKeepsAttachmentsSeparateFromText(t *testing.T) {
	c, told, typed := commandSession(t)
	d := chat.Draft{Text: "Review", Attachments: []chat.Attachment{
		{Kind: "mention", Name: "text", Path: "src/日本 #1.txt"},
		{Kind: "image", Name: "picture.png", MediaType: "image/png", Data: "aW1hZ2U="},
		{Kind: "file", Name: "input.txt", MediaType: "text/plain", Data: "aGVsbG8="},
		{Kind: "file", Name: "document.pdf", MediaType: "application/pdf", Data: "cGRm"},
		{Kind: "audio", Name: "speech.wav", MediaType: "audio/wav", Data: "d2F2"},
	}}
	if err := c.SendDraft(d); err != nil {
		t.Fatal(err)
	}
	var sent struct {
		Params struct {
			Prompt []json.RawMessage `json:"prompt"`
		} `json:"params"`
	}
	if err := json.Unmarshal(typed.Bytes(), &sent); err != nil {
		t.Fatal(err)
	}
	var blocks []string
	for _, raw := range sent.Params.Prompt {
		blocks = append(blocks, string(raw))
	}
	same(t, "content", blocks, []string{
		`{"type":"text","text":"Review"}`,
		`{"type":"resource_link","uri":"file:///Users/sam/project/src/%E6%97%A5%E6%9C%AC%20%231.txt","name":"text"}`,
		`{"type":"image","mimeType":"image/png","data":"aW1hZ2U="}`,
		`{"type":"resource","resource":{"uri":"attachment:///input.txt","mimeType":"text/plain","text":"hello"}}`,
		`{"type":"resource","resource":{"uri":"attachment:///document.pdf","mimeType":"application/pdf","blob":"cGRm"}}`,
		`{"type":"audio","mimeType":"audio/wav","data":"d2F2"}`,
	})
	same(t, "shown", told.shown(), []string{"user: " + d.Display()})
}

func TestUnsupportedAttachmentsNeverBecomeText(t *testing.T) {
	c, _, typed := resting(t, 4)
	for _, a := range []chat.Attachment{
		{Kind: "image", Name: "x.png", MediaType: "image/png", Data: "cG5n"},
		{Kind: "file", Name: "a.txt", MediaType: "text/plain", Data: "YQ=="},
		{Kind: "audio", Name: "a.wav", MediaType: "audio/wav", Data: "YQ=="},
		{Kind: "mention", Name: "x", Path: "../x"},
		{Kind: "skill", Name: "goal"},
	} {
		if err := c.SendDraft(chat.Draft{Text: "read", Attachments: []chat.Attachment{a}}); err == nil {
			t.Errorf("accepted unsupported %s", a.Kind)
		}
	}
	if typed.Len() != 0 || len(c.queue) != 0 {
		t.Fatal("invalid content was sent or kept")
	}
}

func TestMessageCannotBecomeACommandDuringStartupOrQueueing(t *testing.T) {
	c, told, typed := began(t, Launch{Mode: "accept-edits", Model: "gemini-4-hydrogen-low", Effort: "low"})
	if err := c.Send("/goal\tship it"); !errors.Is(err, errCommand) {
		t.Errorf("before startup: %v", err)
	}
	play(t, c, told, recording(t, "start.ndjson"), nil)
	if err := c.Send("ordinary"); err != nil {
		t.Fatal(err)
	}
	if err := c.Send(" /new-tool\u2003run"); !errors.Is(err, errCommand) {
		t.Errorf("before discovery: %v", err)
	}
	c.read([]byte(`{"method":"session/update","params":{"sessionId":"` + conversation + `","update":{"sessionUpdate":"available_commands_update","availableCommands":[{"name":"new-tool"}]}}}`))
	c.read([]byte(`{"id":6,"result":{"stopReason":"end_turn"}}`))
	if strings.Count(typed.String(), "session/prompt") != 1 || !strings.Contains(typed.String(), prompt(6, "ordinary")) {
		t.Errorf("unexpected requests: %q", typed.String())
	}
}

// Recorded with two session/prompt requests in flight. agy acknowledges
// the first while its command is still running, then reports the output.
func TestSteeringDoesNotFinishOrFlushAnActiveTurn(t *testing.T) {
	c, told, typed := resting(t, 4)
	if err := c.SendDraft(chat.Draft{Text: "too late", Steer: true}); err == nil {
		t.Fatal("a late steer started a new turn")
	}
	if err := c.Send("first"); err != nil {
		t.Fatal(err)
	}
	lines := recording(t, "late-output.ndjson")
	play(t, c, told, lines[:10], func(ask chat.Item) {
		if err := c.SendDraft(chat.Draft{Text: "allow", Steer: true}); err == nil {
			t.Error("steered through an approval")
		}
		if err := c.Answer(chat.Command{Ask: ask.ID, Option: "allow"}); err != nil {
			t.Fatal(err)
		}
	})
	if err := c.Send("queued"); err != nil {
		t.Fatal(err)
	}
	if err := c.SendDraft(chat.Draft{Text: "steer", Steer: true}); err != nil {
		t.Fatal(err)
	}
	play(t, c, told, lines[10:], nil)
	same(t, "before final reply", written(typed), []string{prompt(5, "first"), allowed, prompt(6, "steer")})
	if c.turn == nil || told.tools()[0].Status != chat.ToolOK || slices.Contains(told.states, "done") {
		t.Fatalf("turn ended early: %q", told.shown())
	}
	c.read([]byte(`{"id":6,"result":{"stopReason":"end_turn"}}`))
	same(t, "after final reply", written(typed), []string{prompt(5, "first"), allowed, prompt(6, "steer"), prompt(7, "queued")})
	same(t, "reports", told.kinds(), []events.Kind{events.PromptSubmitted, events.ToolStarted, events.ApprovalRequested, events.ToolFinished, events.TurnEnded, events.PromptSubmitted})
}
