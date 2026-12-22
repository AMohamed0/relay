package codex

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestCodexParityCommandsAndSurfaces(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "sub")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	c, rec, wrote := midway(threadEdit)
	c.root, c.Home, c.Dir = dir, dir, dir
	c.version = "0.177.4"
	c.commands.model, c.commands.effort, c.commands.provider = "gpt-6-luna", "high", "openai"

	// /side forks an ephemeral thread and streams the answer into a card.
	if err := c.Slash("side", "what does main do?"); err != nil {
		t.Fatal(err)
	}
	got := sent(wrote)
	if len(got) != 1 || !strings.Contains(got[0], `"method":"thread/fork","params":{"ephemeral":true,"excludeTurns":true,"threadId":"`+threadEdit+`"}`) {
		t.Fatalf("side fork = %q", got)
	}
	c.read([]byte(`{"id":1,"result":{"thread":{"id":"side-1"}}}`))
	got = sent(wrote)
	if len(got) != 1 || !strings.Contains(got[0], `"method":"turn/start"`) || !strings.Contains(got[0], `"threadId":"side-1"`) {
		t.Fatalf("side turn = %q", got)
	}
	say(c, "item/agentMessage/delta", `{"threadId":"side-1","itemId":"s1","delta":"It starts Relay."}`)
	say(c, "turn/completed", `{"threadId":"side-1","turn":{"id":"t1","status":"completed"}}`)
	items := rec.Snapshot().Items
	if last := items[len(items)-1]; last.Card == nil || !last.Done || last.Card.Body != "It starts Relay." {
		t.Fatalf("side card = %+v", last)
	}

	// /cd changes directory via thread/settings/update.
	if err := c.Slash("cd", "sub"); err != nil {
		t.Fatal(err)
	}
	got = sent(wrote)
	if len(got) != 1 || !strings.Contains(got[0], `"method":"thread/settings/update"`) || !strings.Contains(got[0], `"cwd"`) {
		t.Fatalf("cd = %q", got)
	}
	c.read([]byte(`{"id":3,"result":{}}`))
	if c.root != sub {
		t.Fatalf("root = %q, want %q", c.root, sub)
	}

	// /archive and /delete ask for confirmation before calling the RPC.
	if err := c.Slash("archive", ""); err != nil {
		t.Fatal(err)
	}
	if len(sent(wrote)) != 0 {
		t.Fatal("archive ran without confirmation")
	}
	if err := c.Slash("archive", "confirm"); err != nil {
		t.Fatal(err)
	}
	if got := sent(wrote); len(got) != 1 || !strings.Contains(got[0], `"method":"thread/archive"`) {
		t.Fatalf("archive confirm = %q", got)
	}
	if err := c.Slash("delete", "confirm"); err != nil {
		t.Fatal(err)
	}
	if got := sent(wrote); len(got) != 1 || !strings.Contains(got[0], `"method":"thread/delete"`) {
		t.Fatalf("delete confirm = %q", got)
	}

	// /export writes markdown from thread/turns/list without overwriting.
	if err := c.Slash("export", "out.md"); err != nil {
		t.Fatal(err)
	}
	got = sent(wrote)
	if len(got) != 1 || !strings.Contains(got[0], `"method":"thread/turns/list"`) {
		t.Fatalf("export = %q", got)
	}
	c.read([]byte(`{"id":6,"result":{"data":[{"items":[{"type":"userMessage","content":[{"type":"text","text":"hi"}]},{"type":"agentMessage","text":"hello"}]}]}}`))
	exported, err := os.ReadFile(filepath.Join(sub, "out.md"))
	if err != nil || !strings.Contains(string(exported), "## User\n\nhi") || !strings.Contains(string(exported), "## Codex\n\nhello") {
		t.Fatalf("exported = %q, %v", string(exported), err)
	}

	// /memories status, mode and reset.
	if err := c.Slash("memories", ""); err != nil {
		t.Fatal(err)
	}
	if got := sent(wrote); len(got) != 1 || !strings.Contains(got[0], `"method":"memory/status"`) {
		t.Fatalf("memories = %q", got)
	}
	if err := c.Slash("memories", "off"); err != nil {
		t.Fatal(err)
	}
	if got := sent(wrote); len(got) != 1 || !strings.Contains(got[0], `"method":"thread/memoryMode/set"`) {
		t.Fatalf("memories off = %q", got)
	}
	if err := c.Slash("memories", "reset"); err != nil {
		t.Fatal(err)
	}
	if got := sent(wrote); len(got) != 1 || !strings.Contains(got[0], `"method":"memory/reset"`) {
		t.Fatalf("memories reset = %q", got)
	}

	// /approve surfaces auto-review denials and approves retry.
	say(c, "item/autoApprovalReview/completed", `{"threadId":"`+threadEdit+`","reviewId":"rev-1","decision":"denied","action":"rm temp","summary":"Blocked by policy"}`)
	if err := c.Slash("approve", ""); err != nil {
		t.Fatal(err)
	}
	if err := c.Slash("approve", "rev-1"); err != nil {
		t.Fatal(err)
	}
	if got := sent(wrote); len(got) != 1 || !strings.Contains(got[0], `"method":"thread/approveGuardianDeniedAction"`) {
		t.Fatalf("approve = %q", got)
	}

	// /statusline and /title update Around.Items and Around.Title.
	if err := c.Slash("statusline", "codex-version on"); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(rec.Snapshot().Around.Items, "0.177.4") {
		t.Fatalf("statusline items = %+v", rec.Snapshot().Around.Items)
	}
	if err := c.Slash("title", "codex-version on"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(rec.Snapshot().Around.Title, "0.177.4") {
		t.Fatalf("title = %q", rec.Snapshot().Around.Title)
	}

	// /mcp login & reload, /plugins browse/install, /login & /logout.
	for _, tc := range []struct {
		cmd, args, want string
	}{
		{"mcp", "login docs", `"method":"mcpServer/oauth/login"`},
		{"mcp", "reload", `"method":"config/mcpServer/reload"`},
		{"plugins", "browse", `"method":"plugin/list"`},
		{"plugins", "install alpha", `"method":"plugin/install"`},
		{"ps", "stop p1", `"method":"thread/backgroundTerminals/terminate"`},
		{"login", "", `"method":"account/login/start"`},
		{"logout", "", `"method":"account/logout"`},
		{"agents", "", `"method":"thread/loaded/list"`},
		{"subagents", "sub-1", `"method":"thread/read"`},
	} {
		if err := c.Slash(tc.cmd, tc.args); err != nil {
			t.Fatalf("/%s %s failed: %v", tc.cmd, tc.args, err)
		}
		if got := sent(wrote); len(got) != 1 || !strings.Contains(got[0], tc.want) {
			t.Fatalf("/%s %s wrote %q, want %s", tc.cmd, tc.args, got, tc.want)
		}
	}

	// Background terminal interaction is rendered as a tool item.
	say(c, "item/commandExecution/terminalInteraction", `{"threadId":"`+threadEdit+`","processId":"p1","command":"python3","stdin":"print(1)\n"}`)
	items = rec.Snapshot().Items
	last := items[len(items)-1]
	if last.Tool == nil || last.Tool.Verb != "Interacted with background terminal" || !strings.Contains(last.Tool.Output, "print(1)") {
		t.Fatalf("terminalInteraction = %+v", last)
	}
}
