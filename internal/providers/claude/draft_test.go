package claude

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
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
	for _, text := range []string{"@file", "check @myfile", " /config permissionMode=auto", "@agent-Explore"} {
		if err := c.Send(text); err != nil || !strings.Contains(typed.String(), `"client_composed":true`) {
			t.Fatalf("unmarked text: %s (%v)", typed.String(), err)
		}
		typed.Reset()
	}
	if err := c.SendDraft(chat.Draft{Text: "/model haiku", Attachments: []chat.Attachment{{Kind: "image", Name: "snap", MediaType: "image/png", Data: "YWJj"}}}); err != nil || !strings.Contains(typed.String(), `"client_composed":true`) {
		t.Fatalf("unmarked draft: %s (%v)", typed.String(), err)
	}
}

func TestClaudeAgentMentionsFollowTheLiveSession(t *testing.T) {
	h, typed := &chat.Host{}, &bytes.Buffer{}
	c := &Chat{Dir: t.TempDir(), to: h, stdin: typed}
	c.read("s", []byte(`{"type":"control_response","response":{"request_id":"relay-commands","subtype":"success","response":{
		"commands":[],"agents":[{"name":"Explore"},{"name":"local-test:helper"},{"name":"Explore"},{"name":"a @other"},{"name":"../other"},{"name":"Explore-"}]
	}}}`))
	c.read("s", []byte(`{"type":"system","subtype":"commands_changed","commands":[]}`))
	c.read("s", []byte(`{"type":"system","subtype":"init","parent_tool_use_id":"child","agents":["other"]}`))
	if got := h.Snapshot().Around; got == nil || !slices.Equal(got.Agents, []string{"Explore", "local-test:helper"}) {
		t.Fatalf("agent list: %+v", got)
	}
	path := filepath.Join(c.Dir, "read me")
	d := chat.Draft{Text: "/model haiku @agent-Plan", Attachments: []chat.Attachment{
		{Kind: "agent", Name: "Explore"},
		{Kind: "mention", Name: "read me", Path: path},
		{Kind: "agent", Name: "local-test:helper"},
	}}
	if err := c.SendDraft(d); err != nil {
		t.Fatal(err)
	}
	var out struct {
		Plain   bool `json:"client_composed"`
		Message struct{ Content []content }
	}
	if err := json.Unmarshal(typed.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	b := out.Message.Content
	if out.Plain || len(b) != 2 || b[0].Text != d.Text || b[1].Text != "@agent-Explore\n@\""+path+"\"\n@agent-local-test:helper" {
		t.Fatalf("incorrect reference block: %s", typed)
	}
	c.read("s", typed.Bytes())
	if got := h.Snapshot().Items; len(got) != 1 || !strings.Contains(got[0].Text, "@agent-Explore\n[read me]\n@agent-local-test:helper") || strings.Contains(got[0].Text, path) {
		t.Fatalf("replayed references: %+v", got)
	}
	typed.Reset()
	c.read("s", []byte(`{"type":"system","subtype":"init","agents":["Plan"]}`))
	if got := h.Snapshot().Around; !slices.Equal(got.Agents, []string{"Plan"}) {
		t.Fatalf("agents after reload: %v", got.Agents)
	}
	for _, a := range []chat.Attachment{
		{Kind: "agent", Name: "Explore"},
		{Kind: "agent", Name: "plan"},
		{Kind: "agent", Name: "Plan", Path: path},
	} {
		if err := c.SendDraft(chat.Draft{Attachments: []chat.Attachment{a}}); err == nil || typed.Len() != 0 {
			t.Fatalf("sent invalid agent reference %+v", a)
		}
	}
	if err := os.WriteFile(filepath.Join(c.Dir, "agent-Plan"), []byte("private"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := c.SendDraft(chat.Draft{Attachments: []chat.Attachment{{Kind: "agent", Name: "Plan"}}}); err == nil || typed.Len() != 0 {
		t.Fatal("agent mention could also expand a workspace file")
	}
	c.read("s", []byte(`{"type":"system","subtype":"init","agents":[]}`))
	if got := h.Snapshot().Around; len(got.Agents) != 0 {
		t.Fatalf("agents after removal: %v", got.Agents)
	}
}

func TestClaudeImageOnlyCaptionedUnsupportedAndSizeErrors(t *testing.T) {
	pngBytes := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01")
	encoded := base64.StdEncoding.EncodeToString(pngBytes)
	typed := &bytes.Buffer{}
	c := &Chat{Dir: "/workspace", to: &record{}, stdin: typed}

	// Image-only send delivers exact decoded bytes.
	if err := c.SendDraft(chat.Draft{Attachments: []chat.Attachment{{Kind: "image", Name: "shot.png", MediaType: "image/png", Data: encoded}}}); err != nil {
		t.Fatalf("image-only send: %v", err)
	}
	var out struct {
		Message struct {
			Content []struct {
				Type   string
				Text   string
				Source struct {
					Type      string
					MediaType string `json:"media_type"`
					Data      string
				}
			}
		}
	}
	if err := json.Unmarshal(typed.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Message.Content) != 1 || out.Message.Content[0].Type != "image" || out.Message.Content[0].Source.MediaType != "image/png" {
		t.Fatalf("unexpected image-only payload: %s", typed.String())
	}
	gotBytes, err := base64.StdEncoding.DecodeString(out.Message.Content[0].Source.Data)
	if err != nil || !bytes.Equal(gotBytes, pngBytes) {
		t.Fatalf("image bytes mismatch")
	}

	// Captioned image send delivers image + caption text.
	typed.Reset()
	if err := c.SendDraft(chat.Draft{Text: "Check this screenshot", Attachments: []chat.Attachment{{Kind: "image", Name: "shot.png", MediaType: "image/png", Data: encoded}}}); err != nil {
		t.Fatalf("captioned send: %v", err)
	}
	out.Message.Content = nil
	if err := json.Unmarshal(typed.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Message.Content) != 2 || out.Message.Content[0].Source.Data != encoded || out.Message.Content[1].Text != "Check this screenshot" {
		t.Fatalf("unexpected captioned payload: %s", typed.String())
	}

	// Unsupported TIFF image rejected.
	typed.Reset()
	if err := c.SendDraft(chat.Draft{Attachments: []chat.Attachment{{Kind: "image", Name: "shot.tiff", MediaType: "image/tiff", Data: encoded}}}); err == nil || typed.Len() != 0 {
		t.Fatalf("expected unsupported image type error, got %v", err)
	}

	// Oversized image (> 6 MiB) rejected.
	big := base64.StdEncoding.EncodeToString(make([]byte, chat.MaxDraftBytes+1))
	if err := c.SendDraft(chat.Draft{Attachments: []chat.Attachment{{Kind: "image", Name: "huge.png", MediaType: "image/png", Data: big}}}); err == nil || typed.Len() != 0 {
		t.Fatalf("expected size error, got %v", err)
	}

	// Multiple image blocks in a user message are numbered [Image #1], [Image #2].
	told := &record{}
	c2 := &Chat{to: told, stdin: &bytes.Buffer{}, asks: map[string]request{}, shown: map[string]chat.Item{}, userText: map[string]string{}}
	c2.read("conv-1", []byte(`{"type":"user","uuid":"u-multi","message":{"role":"user","content":[{"type":"image","source":{"type":"base64","media_type":"image/png","data":"`+encoded+`"}},{"type":"image","source":{"type":"base64","media_type":"image/png","data":"`+encoded+`"}},{"type":"text","text":"Compare these"}]}}`))
	if got := c2.userText["user:u-multi"]; got != "[Image #1]\n[Image #2]\nCompare these" {
		t.Fatalf("multi-image user message = %q, want numbered images", got)
	}
}

func TestACopyIsNamedByItsPathAndMayBeRead(t *testing.T) {
	told, typed := &record{}, &bytes.Buffer{}
	c := &Chat{Dir: "/workspace", to: told, stdin: typed}
	d := chat.Draft{Text: "Summarise", Attachments: []chat.Attachment{
		{Kind: "copy", Name: "brief.docx", Path: "/support/attachments/s1/brief.docx"},
		{Kind: "copy", Name: "clip.mov", Path: "/support/attachments/s1/clip.mov"},
	}}
	if err := c.SendDraft(d); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(typed.String()), "\n")
	if len(lines) != 2 || !strings.Contains(lines[0], `"additionalDirectories":["/support/attachments/s1"]`) ||
		!strings.Contains(lines[1], `"client_composed":true`) || !strings.Contains(lines[1], `Attached file: /support/attachments/s1/brief.docx\nAttached file: /support/attachments/s1/clip.mov`) {
		t.Fatalf("sent %s", typed.String())
	}
	c.read("session", []byte(lines[1]))
	if got := told.shown(); len(got) != 1 || !strings.Contains(got[0], "Summarise\n[brief.docx]\n[clip.mov]") {
		t.Fatalf("the conversation shows %q", got)
	}
}
