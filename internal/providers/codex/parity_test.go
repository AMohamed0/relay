package codex

import (
	"encoding/json"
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
	say(c, "item/autoApprovalReview/completed", `{"threadId":"`+threadEdit+`","turnId":"t","startedAtMs":1,"completedAtMs":2,"reviewId":"rev-1","targetItemId":"c1","decisionSource":"agent",
	"review":{"status":"denied","riskLevel":"high","userAuthorization":"low","rationale":"Deletes files"},"action":{"type":"command","source":"unifiedExec","command":"rm -rf build","cwd":"/Users/sam/project"}}`)
	if err := c.Slash("approve", ""); err != nil {
		t.Fatal(err)
	}
	items = rec.Snapshot().Items
	if card := items[len(items)-1].Card; len(card.Sections) != 1 || card.Sections[0].Rows[0].Label != "rm -rf build" || card.Sections[0].Rows[0].Value != "Deletes files" {
		t.Fatalf("denials = %+v", card)
	}
	if err := c.Slash("approve", "rev-2"); err == nil || wrote.Len() != 0 {
		t.Fatalf("approved a denial Codex never gave: %v", err)
	}
	if err := c.Slash("approve", "rev-1"); err != nil {
		t.Fatal(err)
	}
	if got := sent(wrote); len(got) != 1 || !strings.Contains(got[0], `"method":"thread/approveGuardianDeniedAction","params":{"event":{"action":{"command":"rm -rf build","cwd":"/Users/sam/project","source":"unified_exec","type":"command"},"completed_at_ms":2,"decision_source":"agent","id":"rev-1","rationale":"Deletes files","risk_level":"high","started_at_ms":1,"status":"denied","turn_id":"t","user_authorization":"low"},"threadId":"`+threadEdit+`"}`) {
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

	// /mcp login & reload, /plugins browse, /login & /logout.
	for _, tc := range []struct {
		cmd, args, want string
	}{
		{"mcp", "login docs", `"method":"mcpServer/oauth/login"`},
		{"mcp", "reload", `"method":"config/mcpServer/reload"`},
		{"plugins", "browse", `"method":"plugin/list"`},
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

// Codex takes a denied action back in the form it keeps it in, whatever the
// action was.
func TestADeniedActionGoesBackInCodexsOwnForm(t *testing.T) {
	for _, one := range []struct{ action, words, want string }{
		{`{"type":"execve","source":"shell","program":"/bin/rm","argv":["rm","-r","build"],"cwd":"/p"}`, "rm -r build",
			`{"argv":["rm","-r","build"],"cwd":"/p","program":"/bin/rm","source":"shell","type":"execve"}`},
		{`{"type":"writeStdin","approvalId":"a","processId":"7","stdin":"y\n","cwd":"/my app"}`, `send input to terminal 7: "y\n"`,
			`{"approval_id":"a","cwd":"file:///my%20app","process_id":"7","stdin":"y\n","type":"write_stdin"}`},
		{`{"type":"applyPatch","cwd":"/p","files":["/p/a.go"]}`, "apply_patch touching /p/a.go",
			`{"cwd":"/p","files":["/p/a.go"],"type":"apply_patch"}`},
		{`{"type":"networkAccess","target":"example.com:1080","host":"example.com","protocol":"socks5Tcp","port":1080}`, "network access to example.com:1080",
			`{"host":"example.com","port":1080,"protocol":"socks5_tcp","target":"example.com:1080","type":"network_access"}`},
		{`{"type":"mcpToolCall","server":"tickets","toolName":"close","connectorId":null}`, "MCP close on tickets",
			`{"connector_id":null,"server":"tickets","tool_name":"close","type":"mcp_tool_call"}`},
		{`{"type":"requestPermissions","reason":"tests","permissions":{"network":{"enabled":true},"fileSystem":{"read":["/p"],"write":null,"entries":[{"path":{"type":"path","path":"/p"},"access":"read"}]}}}`, "permission request: tests",
			`{"permissions":{"file_system":{"entries":[{"path":{"type":"path","path":"/p"},"access":"read"}],"glob_scan_max_depth":null},"network":{"enabled":true}},"reason":"tests","type":"request_permissions"}`},
	} {
		got, denied := denial([]byte(`{"reviewId":"r","turnId":"t","review":{"status":"denied"},"action":` + one.action + `}`))
		if !denied || got.Action != one.words {
			t.Errorf("%s reads %q, want %q", one.action, got.Action, one.words)
		}
		if back, err := json.Marshal(got.event["action"]); err != nil || string(back) != one.want {
			t.Errorf("sent back %s, want %s", back, one.want)
		}
	}
	if _, denied := denial([]byte(`{"reviewId":"r","review":{"status":"approved"},"action":{"type":"command"}}`)); denied {
		t.Error("an approved action was kept as a denial")
	}
}

// A plugin is installed by the marketplace it is from and uninstalled by its
// ID, both as Codex lists them.
func TestAPluginIsChangedAsCodexListsIt(t *testing.T) {
	const list = `{"marketplaces":[
	{"name":"team","path":"/market/marketplace.json","plugins":[{"id":"tickets@team","name":"tickets","installed":true,"enabled":true,"source":{"type":"local","path":"/market/tickets"},"interface":{"shortDescription":"Read tickets"}},{"id":"notes@team","name":"notes","source":{"type":"local","path":"/market/notes"}}]},
	{"name":"catalog","path":null,"plugins":[{"id":"mail@catalog","name":"mail","remotePluginId":"plugins~mail","installed":true,"source":{"type":"remote"},"interface":null},{"id":"notes@catalog","name":"notes","remotePluginId":"plugins~notes","source":{"type":"remote"}}]}]}`
	for _, one := range []struct{ args, asked, want string }{
		{"install tickets", "plugin/list", `"method":"plugin/install","params":{"marketplacePath":"/market/marketplace.json","pluginName":"tickets"}`},
		{"install notes@catalog", "plugin/list", `"method":"plugin/install","params":{"pluginName":"plugins~notes","remoteMarketplaceName":"catalog"}`},
		{"uninstall tickets@team", "plugin/installed", `"method":"plugin/uninstall","params":{"pluginId":"tickets@team"}`},
		{"uninstall mail", "plugin/installed", `"method":"plugin/uninstall","params":{"pluginId":"plugins~mail"}`},
		{"install notes", "plugin/list", ""},
		{"install unknown", "plugin/list", ""},
	} {
		c, rec, wrote := midway(threadEdit)
		if err := c.Slash("plugins", one.args); err != nil {
			t.Fatal(err)
		}
		if got := sent(wrote); len(got) != 1 || !strings.Contains(got[0], `"method":"`+one.asked+`"`) {
			t.Fatalf("/plugins %s asked %q first", one.args, got)
		}
		c.read([]byte(`{"id":1,"result":` + strings.ReplaceAll(list, "\n", "") + `}`))
		got := sent(wrote)
		if one.want == "" {
			if items := rec.Snapshot().Items; len(got) != 0 || len(items) != 1 || !items[0].Warn {
				t.Errorf("/plugins %s sent %q and showed %q", one.args, got, rec.outline())
			}
			continue
		}
		if len(got) != 1 || !strings.Contains(got[0], one.want) {
			t.Errorf("/plugins %s sent %q, want %s", one.args, got, one.want)
		}
	}
	c, rec, _ := midway(threadEdit)
	if err := c.Slash("plugins", ""); err != nil {
		t.Fatal(err)
	}
	c.read([]byte(`{"id":1,"result":` + strings.ReplaceAll(list, "\n", "") + `}`))
	row := rec.Snapshot().Items[0].Card.Sections[0].Rows[0]
	if row.Note != "Read tickets" || row.Actions[0].Args != "uninstall tickets@team" {
		t.Errorf("listed as %+v", row)
	}
}

func TestSigningInWithADeviceShowsTheLinkAndTheCode(t *testing.T) {
	c, rec, _ := midway(threadEdit)
	if err := c.Slash("login", "device"); err != nil {
		t.Fatal(err)
	}
	c.read([]byte(`{"id":1,"result":{"type":"chatgptDeviceCode","loginId":"l","verificationUrl":"https://auth.openai.com/codex/device","userCode":"ABCD-1234"}}`))
	card := rec.Snapshot().Items[0].Card
	if !strings.Contains(card.Body, "https://auth.openai.com/codex/device") || !strings.Contains(card.Body, "ABCD-1234") {
		t.Errorf("sign-in card = %+v", card)
	}
}
