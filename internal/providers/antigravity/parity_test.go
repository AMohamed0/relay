package antigravity

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/AMohamed0/relay/internal/chat"
)

func TestAntigravityParityCommandsArtifactsAndMedia(t *testing.T) {
	dir := t.TempDir()
	extra := filepath.Join(dir, "extra")
	if err := os.Mkdir(extra, 0o755); err != nil {
		t.Fatal(err)
	}
	c, told, typed := commandSession(t)
	c.Dir, c.Home = dir, dir
	c.inputs = promptCapabilities{Image: true, Audio: true, Embedded: true}

	// Video attachment encodes as an embedded ACP resource.
	videoData := base64.StdEncoding.EncodeToString([]byte("fake-mp4-bytes"))
	if err := c.SendDraft(chat.Draft{
		Text:        "review this clip",
		Attachments: []chat.Attachment{{Kind: "video", Name: "demo.mp4", MediaType: "video/mp4", Data: videoData}},
	}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(typed.String(), `"mimeType":"video/mp4"`) {
		t.Fatalf("video draft wrote %s", typed.String())
	}
	c.read([]byte(`{"jsonrpc":"2.0","result":{"stopReason":"end_turn"},"id":6}`))
	typed.Reset()

	// Going back to before the first message begins a new conversation and closes the one it replaces.
	userItem := c.userMessages[0].itemID
	if err := c.Rewind(userItem, chat.RewindConversation); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(typed.String(), `"method":"session/new"`) {
		t.Fatalf("rewind wrote %s", typed.String())
	}
	c.read([]byte(`{"jsonrpc":"2.0","result":{"sessionId":"fork-1"},"id":7}`))
	c.read([]byte(`{"jsonrpc":"2.0","result":{},"id":9}`))
	c.read([]byte(`{"jsonrpc":"2.0","result":{},"id":10}`))
	c.read([]byte(`{"jsonrpc":"2.0","result":{"configOptions":[{"id":"mode","currentValue":"accept-edits"}]},"id":11}`))
	if c.session != "fork-1" || !strings.Contains(typed.String(), `"method":"session/close"`) {
		t.Fatalf("session=%q, wrote=%s", c.session, typed.String())
	}
	typed.Reset()

	// /btw forks, sets plan mode, prompts, streams into card, and closes the fork.
	if err := c.Slash("btw", "what files changed?"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(typed.String(), `"method":"session/fork"`) {
		t.Fatalf("btw wrote %s", typed.String())
	}
	c.read([]byte(`{"jsonrpc":"2.0","result":{"sessionId":"btw-1"},"id":12}`))
	c.read([]byte(`{"jsonrpc":"2.0","result":{},"id":13}`))
	c.read([]byte(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"btw-1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"Only main.go."}}}}`))
	c.read([]byte(`{"jsonrpc":"2.0","result":{"stopReason":"end_turn"},"id":14}`))
	foundBTW := false
	for _, it := range told.items {
		if it.Card != nil && it.Card.Title == "/btw what files changed?" && it.Card.Body == "Only main.go." && it.Done {
			foundBTW = true
		}
	}
	if !foundBTW {
		t.Fatalf("btw card not found in %+v", told.items)
	}
	typed.Reset()

	// Subagent, browser screenshot image, and artifact review card.
	c.read([]byte(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"fork-1","update":{"sessionUpdate":"tool_call","toolCallId":"sub-1","name":"invoke_subagent","kind":"other","status":"completed","rawInput":{"Role":"Code Reviewer","Prompt":"Inspect diff"},"content":[{"type":"content","content":{"type":"image","mimeType":"image/png","data":"iVBORw0KGgo="}}]}}}`))
	if sub := told.items["sub-1"].Tool; sub == nil || sub.Verb != "Delegated" || sub.AgentType != "Code Reviewer" || len(sub.Images) != 1 {
		t.Fatalf("subagent/screenshot tool = %+v", sub)
	}
	if err := c.Slash("swarm", "board"); err != nil {
		t.Fatal(err)
	}
	if err := c.Slash("tasks", ""); err != nil {
		t.Fatal(err)
	}
	if err := c.Slash("hooks", ""); err != nil {
		t.Fatal(err)
	}

	// /permissions edits ~/.gemini/antigravity-cli/settings.json cleanly.
	if err := c.Slash("permissions", "allow Bash(go test *)"); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, ".gemini", "antigravity-cli", "settings.json"))
	if err != nil || !strings.Contains(string(raw), "Bash(go test *)") {
		t.Fatalf("permissions settings = %q, %v", string(raw), err)
	}

	// /sandbox toggles enableTerminalSandbox in settings.json.
	if err := c.Slash("sandbox", "on"); err != nil {
		t.Fatal(err)
	}
	raw, err = os.ReadFile(filepath.Join(dir, ".gemini", "antigravity-cli", "settings.json"))
	if err != nil || !strings.Contains(string(raw), `"enableTerminalSandbox": true`) {
		t.Fatalf("sandbox settings = %q, %v", string(raw), err)
	}

	// /add-dir validates and tracks workspace directories.
	if err := c.Slash("add-dir", "extra"); err != nil {
		t.Fatal(err)
	}
	if len(c.extraDirs) != 1 || c.extraDirs[0] != extra {
		t.Fatalf("extraDirs = %q", c.extraDirs)
	}

	// /login and /logout use ACP authenticate and logout.
	typed.Reset()
	if err := c.Slash("login", "google"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(typed.String(), `"method":"authenticate"`) {
		t.Fatalf("login wrote %s", typed.String())
	}
	typed.Reset()
	if err := c.Slash("logout", ""); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(typed.String(), `"method":"logout"`) {
		t.Fatalf("logout wrote %s", typed.String())
	}

	// Auto-review escalation and sandbox elevation metadata surface in ask.Note.
	c.read([]byte(`{"jsonrpc":"2.0","id":50,"method":"session/request_permission","params":{"toolCall":{"toolCallId":"run-1","kind":"execute","name":"run_command","rawInput":{"CommandLine":"rm -rf tmp"}},"options":[{"optionId":"a","name":"Yes, elevate","kind":"allow_once"},{"optionId":"d","name":"No","kind":"reject_once"}],"_meta":{"antigravity":{"autoReview":{"decision":"escalated","trigger":{"type":"destructive","reason":"Deletes files"}},"sandboxElevation":true}}}}`))
	ask := told.items["ask:50"].Ask
	if ask == nil || !strings.Contains(ask.Note, "Deletes files") || !strings.Contains(ask.Note, "sandbox") || ask.Options[0].Label != "Yes, elevate" {
		t.Fatalf("escalated ask = %+v", ask)
	}

	// agyPluginsCard parses JSON plugin list cleanly.
	pCard := agyPluginsCard([]byte(`[{"name":"demo","version":"1.0","enabled":true,"description":"Demo plugin"}]`))
	if pCard.Lead != "1 installed" || len(pCard.Sections[0].Rows[0].Actions) != 2 {
		t.Fatalf("agyPluginsCard = %+v", pCard)
	}

	// /artifact approve sends approval prompt.
	c.artifacts = append(c.artifacts, artifactRecord{Name: "implementation_plan.md", Path: "/tmp/implementation_plan.md"})
	typed.Reset()
	if err := c.Slash("artifact", "approve implementation_plan.md"); err != nil {
		t.Fatal(err)
	}
	var req struct {
		Method string `json:"method"`
	}
	if err := json.Unmarshal(typed.Bytes(), &req); err != nil || req.Method != "session/prompt" {
		t.Fatalf("artifact approve wrote %s", typed.String())
	}
}
