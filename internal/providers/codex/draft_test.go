package codex

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"io"
	"strings"
	"testing"

	"github.com/AMohamed0/relay/internal/chat"
)

// Run one request through the same line protocol as a real app server.
func submitDraft(t *testing.T, c *Chat, draft chat.Draft, result string) (string, error) {
	t.Helper()
	reader, writer := io.Pipe()
	defer reader.Close()
	defer writer.Close()
	c.stdin = writer
	done := make(chan error, 1)
	go func() { done <- c.SendDraft(draft) }()
	var raw json.RawMessage
	if err := json.NewDecoder(reader).Decode(&raw); err != nil {
		t.Fatal(err)
	}
	c.read([]byte(`{"id":1,` + result + `}`))
	return string(raw), <-done
}

func TestCodexDraftUsesNativeInputAndKeepsSkillSelectionOnTheServer(t *testing.T) {
	c, rec, _ := midway(threadEdit)
	c.commands.skills = []skill{{Name: "lint", Path: "/verified/lint/SKILL.md", Enabled: true}}
	draft := chat.Draft{Text: "Review 日本語", Attachments: []chat.Attachment{
		{Kind: "image", Name: "screen.png", MediaType: "image/png", Data: "iVBORw0KGgo="},
		{Kind: "audio", Name: "voice.wav", MediaType: "audio/wav", Data: "UklGRg=="},
		{Kind: "mention", Name: "guide.md", Path: c.root + "/docs/a guide.md"},
		{Kind: "skill", Name: "lint"},
		{Kind: "file", Name: "notes.txt", MediaType: "text/plain", Data: "dGVzdA=="},
	}}
	wire, err := submitDraft(t, c, draft, `"result":{"turn":{"id":"t"}}`)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"turn/start", "Review 日本語", "data:image/png;base64,iVBORw0KGgo=", "data:audio/wav;base64,UklGRg==", "docs/a guide.md", `"type":"mention"`, `"type":"skill"`, "/verified/lint/SKILL.md", "test", "text_elements"} {
		if !strings.Contains(wire, want) {
			t.Errorf("missing %q in %s", want, wire)
		}
	}
	var m struct {
		Params struct{ ClientUserMessageID string }
	}
	if json.Unmarshal([]byte(wire), &m) != nil || m.Params.ClientUserMessageID == "" {
		t.Fatal("no message identifier")
	}
	c.item(json.RawMessage(`{"type":"userMessage","id":"m1","clientId":"`+m.Params.ClientUserMessageID+`","content":[{"type":"text","text":"raw contents"}]}`), threadEdit, "t", finished, nil)
	if item := rec.item("user:m1"); item.Text != draft.Display() {
		t.Errorf("transcript shows %q", item.Text)
	}
}

func TestCodexDraftRejectsUnusableInputsBeforeWriting(t *testing.T) {
	c, _, wrote := midway(threadEdit)
	for _, a := range []chat.Attachment{
		{Kind: "file", Name: "bad.txt", MediaType: "text/plain", Data: "/w=="},
		{Kind: "file", Name: "bad.pdf", MediaType: "application/pdf", Data: "JVBERg=="},
		{Kind: "skill", Name: "unknown"},
		{Kind: "skill", Name: "lint", Path: "/untrusted/SKILL.md"},
		{Kind: "mention", Name: "outside", Path: "../outside"},
	} {
		if err := c.SendDraft(chat.Draft{Attachments: []chat.Attachment{a}}); err == nil || wrote.Len() != 0 {
			t.Fatalf("accepted %+v", a)
		}
	}
	if err := c.SendDraft(chat.Draft{Text: "no turn", Steer: true}); err == nil || wrote.Len() != 0 {
		t.Fatal("steering started a new turn")
	}
}

func TestCodexDraftSteersOnlyTheCurrentTurn(t *testing.T) {
	c, _, _ := midway(threadEdit)
	c.enter("turn42")
	wire, err := submitDraft(t, c, chat.Draft{Steer: true, Text: "Also read the notes"}, `"error":{"message":"turn changed"}`)
	if err == nil || !strings.Contains(err.Error(), "turn changed") || !strings.Contains(wire, `"method":"turn/steer"`) || !strings.Contains(wire, `"expectedTurnId":"turn42"`) {
		t.Errorf("sent %s, got %v", wire, err)
	}
}

// Codex drops a message steered into a turn when the turn is stopped before
// it was read. The person is told, and shown what they wrote.
func TestAMessageCodexDidNotReadBeforeItStoppedIsNotLostInSilence(t *testing.T) {
	c, rec, _ := midway(threadEdit)
	c.enter("turn42")
	steered := func(text string) string {
		t.Helper()
		c.last = 0
		wire, err := submitDraft(t, c, chat.Draft{Steer: true, Text: text}, `"result":{"turnId":"turn42"}`)
		if err != nil {
			t.Fatal(err)
		}
		var m struct {
			Params struct{ ClientUserMessageID string }
		}
		if err := json.Unmarshal([]byte(wire), &m); err != nil {
			t.Fatal(err)
		}
		return m.Params.ClientUserMessageID
	}
	read := steered("Also read the notes")
	say(c, "item/completed", `{"threadId":"`+threadEdit+`","turnId":"turn42","item":{"type":"userMessage","id":"u1","clientId":"`+read+`","content":[{"type":"text","text":"Also read the notes"}]}}`)
	steered("Leave the migrations alone")
	say(c, "turn/completed", `{"threadId":"`+threadEdit+`","turn":{"id":"turn42","status":"interrupted"}}`)
	same(t, "the conversation", rec.outline(), []string{
		"user: Also read the notes",
		"notice: Stopped.",
		"notice: Codex stopped before it read this message. Press Up in the message box to bring it back.\n\nLeave the migrations alone",
	})
}

func TestCodexBusyDraftQueuesWithoutSteering(t *testing.T) {
	c, _, _ := midway(threadEdit)
	c.enter("turn42")
	wire, err := submitDraft(t, c, chat.Draft{Text: "Then read the notes"}, `"result":{"queuedSubmission":{"id":"q"}}`)
	if err != nil || !strings.Contains(wire, `"method":"thread/queue/add"`) {
		t.Errorf("sent %s, got %v", wire, err)
	}
}

func TestCodexImageOnlyCaptionedUnsupportedAndSizeErrors(t *testing.T) {
	pngBytes := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01")
	encoded := base64.StdEncoding.EncodeToString(pngBytes)

	// Image-only send delivers data URL with exact PNG bytes.
	c, rec, _ := midway(threadEdit)
	wire, err := submitDraft(t, c, chat.Draft{Attachments: []chat.Attachment{{Kind: "image", Name: "shot.png", MediaType: "image/png", Data: encoded}}}, `"result":{"turn":{"id":"t1"}}`)
	if err != nil {
		t.Fatalf("image-only send: %v", err)
	}
	var req struct {
		Params struct {
			Input []struct {
				Type string `json:"type"`
				Text string `json:"text"`
				URL  string `json:"url"`
			} `json:"input"`
		} `json:"params"`
	}
	if err := json.Unmarshal([]byte(wire), &req); err != nil {
		t.Fatal(err)
	}
	if len(req.Params.Input) != 1 || req.Params.Input[0].Type != "image" {
		t.Fatalf("unexpected image-only input: %s", wire)
	}
	b64, ok := strings.CutPrefix(req.Params.Input[0].URL, "data:image/png;base64,")
	if !ok {
		t.Fatalf("unexpected image url: %s", req.Params.Input[0].URL)
	}
	gotBytes, err := base64.StdEncoding.DecodeString(b64)
	if err != nil || !bytes.Equal(gotBytes, pngBytes) {
		t.Fatalf("decoded image bytes mismatch")
	}
	// Replaying an image-only userMessage without a cached draft still shows [Image],
	// and multiple images are numbered [Image #1], [Image #2].
	c.item(json.RawMessage(`{"type":"userMessage","id":"img1","content":[{"type":"image","url":"data:image/png;base64,`+encoded+`"}]}`), threadEdit, "t1", finished, nil)
	if item := rec.item("user:img1"); item.Text != "[Image]" {
		t.Fatalf("image-only replay = %q, want [Image]", item.Text)
	}
	c.item(json.RawMessage(`{"type":"userMessage","id":"img2","content":[{"type":"image","url":"data:image/png;base64,`+encoded+`"},{"type":"image","url":"data:image/png;base64,`+encoded+`"}]}`), threadEdit, "t1", finished, nil)
	if item := rec.item("user:img2"); item.Text != "[Image #1]\n[Image #2]" {
		t.Fatalf("multi-image replay = %q, want [Image #1]\\n[Image #2]", item.Text)
	}

	// Captioned image send delivers text + image bytes.
	c2, _, _ := midway(threadEdit)
	wire2, err := submitDraft(t, c2, chat.Draft{Text: "Look here", Attachments: []chat.Attachment{{Kind: "image", Name: "shot.png", MediaType: "image/png", Data: encoded}}}, `"result":{"turn":{"id":"t2"}}`)
	if err != nil || !strings.Contains(wire2, "Look here") || !strings.Contains(wire2, "data:image/png;base64,"+encoded) {
		t.Fatalf("captioned send failed: %s (%v)", wire2, err)
	}

	// Unsupported TIFF image & oversized image rejected before writing.
	c3, _, wrote := midway(threadEdit)
	if err := c3.SendDraft(chat.Draft{Attachments: []chat.Attachment{{Kind: "image", Name: "shot.tiff", MediaType: "image/tiff", Data: encoded}}}); err == nil || wrote.Len() != 0 {
		t.Fatalf("expected TIFF rejection, got %v", err)
	}
	big := base64.StdEncoding.EncodeToString(make([]byte, chat.MaxDraftBytes+1))
	if err := c3.SendDraft(chat.Draft{Attachments: []chat.Attachment{{Kind: "image", Name: "huge.png", MediaType: "image/png", Data: big}}}); err == nil || wrote.Len() != 0 {
		t.Fatalf("expected size rejection, got %v", err)
	}
}

func TestCodexIsToldWhereACopyIs(t *testing.T) {
	input, err := draftInput(chat.Draft{Text: "Summarise", Attachments: []chat.Attachment{{Kind: "copy", Name: "brief.docx", Path: "/support/attachments/s1/brief.docx"}}}, "/workspace", nil)
	if err != nil || len(input) != 1 || input[0]["text"] != "Summarise\n\nAttached file: /support/attachments/s1/brief.docx" {
		t.Errorf("draftInput = %v, %v", input, err)
	}
}
