package claude

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/AMohamed0/relay/internal/chat"
	"github.com/AMohamed0/relay/internal/events"
)

func TestClaudeDraftUsesNativeBlocksAndOnlyExpandsSelectedFiles(t *testing.T) {
	told, typed := &record{}, &bytes.Buffer{}
	c := &Chat{Dir: "/workspace", to: told, stdin: typed}
	d := chat.Draft{Text: "/model haiku @unchecked", Attachments: []chat.Attachment{
		{Kind: "image", Name: "snap.png", MediaType: "image/png", Data: "YWJj"},
		{Kind: "mention", Name: "my file", Path: "/workspace/my file"},
		{Kind: "file", Name: "more", Path: "/workspace/more"},
		{Kind: "file", Name: "manual.pdf", MediaType: "application/pdf", Data: "JVBERg=="},
		{Kind: "file", Name: "notes.txt", MediaType: "text/plain", Data: "U2VjcmV0"},
	}}
	if err := c.SendDraft(d); err != nil {
		t.Fatal(err)
	}
	var out struct {
		Type    string
		Plain   bool `json:"client_composed"`
		Message struct {
			Content []struct {
				Type, Text, Title string
				Source            struct {
					Type, Data string
					MediaType  string `json:"media_type"`
				}
			}
		}
	}
	if err := json.Unmarshal(typed.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	b := out.Message.Content
	if out.Type != "user" || out.Plain || len(b) != 5 ||
		b[0].Type != "image" || b[0].Source.Type != "base64" || b[0].Source.MediaType != "image/png" || b[0].Source.Data != "YWJj" ||
		b[1].Type != "document" || b[1].Source.MediaType != "application/pdf" || b[1].Title != "manual.pdf" ||
		b[2].Type != "document" || b[2].Source.Type != "text" || b[2].Source.Data != "Secret" ||
		b[3].Text != d.Text || b[4].Text != "@\"/workspace/my file\"\n@\"/workspace/more\"" {
		t.Fatalf("sent %s", typed.String())
	}
	// Claude replays these blocks together as a single user message.
	c.read("session", typed.Bytes())
	if got := told.shown(); len(got) != 1 || !strings.Contains(got[0], d.Text) || !strings.Contains(got[0], "my file") || strings.Contains(got[0], "Secret") || strings.Contains(got[0], "/workspace") || strings.Contains(got[0], "YWJj") {
		t.Fatalf("unexpected draft replay %q", got)
	}
	if !slices.Equal(told.kinds(), []events.Kind{events.PromptSubmitted}) {
		t.Fatalf("reported %v", told.kinds())
	}
}

func TestClaudeDraftRejectsUnsupportedContentAndKeepsPlainTextLiteral(t *testing.T) {
	typed := &bytes.Buffer{}
	c := &Chat{Dir: "/workspace", to: &record{}, stdin: typed}
	for _, a := range []chat.Attachment{
		{Kind: "audio", Name: "recording", MediaType: "audio/wav", Data: "YWJj"},
		{Kind: "skill", Name: "other"},
		{Kind: "mention", Name: "relative", Path: "../outside"},
		{Kind: "mention", Name: "outside", Path: "/other/file"},
		{Kind: "file", Name: "broken", Path: "/workspace/file\" @outside"},
		{Kind: "file", Name: "broken", MediaType: "text/plain", Data: "/w=="},
	} {
		if err := c.SendDraft(chat.Draft{Text: "write", Attachments: []chat.Attachment{a}}); err == nil || typed.Len() != 0 {
			t.Fatalf("sent invalid %s", a.Name)
		}
	}
	for _, text := range []string{"@file", "check @myfile", " /config permissionMode=auto"} {
		if err := c.Send(text); err != nil || !strings.Contains(typed.String(), `"client_composed":true`) {
			t.Fatalf("unmarked text: %s (%v)", typed.String(), err)
		}
		typed.Reset()
	}
	if err := c.SendDraft(chat.Draft{Text: "/model haiku", Attachments: []chat.Attachment{{Kind: "image", Name: "snap", MediaType: "image/png", Data: "YWJj"}}}); err != nil || !strings.Contains(typed.String(), `"client_composed":true`) {
		t.Fatalf("unmarked draft: %s (%v)", typed.String(), err)
	}
}
