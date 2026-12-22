package codex

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/AMohamed0/relay/internal/chat"
	"github.com/AMohamed0/relay/internal/events"
)

func TestCodexPublishesModelsAndEnabledSkillsFromItsServer(t *testing.T) {
	c, rec, wrote := driver(Launch{})
	c.begin()
	for _, line := range recording(t, "start.ndjson") {
		c.read(line)
	}
	sent(wrote)
	c.read([]byte(`{"id":4,"result":{"data":[{"model":"gpt-6-luna","displayName":"Luna","supportedReasoningEfforts":[{"reasoningEffort":"high"},{"reasoningEffort":"max"}],"serviceTiers":[{"id":"priority","name":"Fast"}]},{"model":"other","displayName":"Other"},{"model":"hidden","hidden":true}]}}`))
	c.read([]byte(`{"id":5,"result":{"data":[{"skills":[{"name":"lint","description":"Check my code","path":"/skills/lint/SKILL.md","enabled":true},{"name":"disabled","path":"/other/SKILL.md","enabled":false}]}]}}`))
	commands := map[string]chat.SlashCommand{}
	for _, command := range rec.Snapshot().Commands {
		commands[command.Name] = command
	}
	model := commands["model"]
	if model.Current != "gpt-6-luna" || len(model.Choices) != 2 || model.Choices[0].ID != model.Current || model.Choices[0].Label != "Luna" {
		t.Fatalf("model = %+v", model)
	}
	if len(commands["effort"].Choices) != 2 || commands["effort"].Choices[1].ID != "max" || len(commands["fast"].Choices) != 2 {
		t.Errorf("effort = %+v, fast = %+v", commands["effort"], commands["fast"])
	}
	if commands["lint"].Description != "Check my code" || commands["disabled"].Name != "" {
		t.Errorf("skills = %v", commands)
	}
	if err := c.Slash("lint", "this file"); err != nil {
		t.Fatal(err)
	}
	same(t, "Codex gets a skill reference from its own list", sent(wrote), []string{
		`{"id":6,"method":"turn/start","params":{"input":[{"text":"$lint this file","type":"text"},{"name":"lint","path":"/skills/lint/SKILL.md","type":"skill"}],"summary":"auto","threadId":"` + threadEdit + `"}}`,
	})
	c.read([]byte(`{"method":"skills/changed","params":{}}`))
	if got := sent(wrote); len(got) != 1 || !strings.Contains(got[0], "skills/list") {
		t.Fatalf("skill refresh = %q", got)
	}
	c.read([]byte(`{"id":7,"result":{"data":[]}}`))
	if err := c.Slash("lint", "stale"); err == nil || wrote.Len() > 0 {
		t.Error("removed skill was still executable")
	}
}

func TestCodexCommandsUseTheirOwnMethodsAndKeepTheSandbox(t *testing.T) {
	for _, tc := range []struct{ name, args, method, want string }{
		{"model", "gpt-6-luna", "thread/settings/update", `"model":"gpt-6-luna"`},
		{"effort", "medium", "thread/settings/update", `"effort":"medium"`},
		{"fast", "off", "thread/settings/update", `"serviceTier":null`},
		{"plan", "", "thread/settings/update", `"mode":"plan"`},
		{"default", "", "thread/settings/update", `"mode":"default"`},
		{"compact", "", "thread/compact/start", `"threadId":"` + threadEdit + `"`},
		{"review", "", "review/start", `"type":"uncommittedChanges"`},
		{"review", "find regressions", "review/start", `"instructions":"find regressions"`},
		{"goal", "pause", "thread/goal/set", `"status":"paused"`},
		{"goal", "", "thread/goal/get", `"threadId":"` + threadEdit + `"`},
		{"mcp", "", "mcpServerStatus/list", `"threadId":"` + threadEdit + `"`},
		{"apps", "", "app/installed", `"threadId":"` + threadEdit + `"`},
		{"plugins", "", "plugin/installed", `"cwds"`},
		{"hooks", "", "hooks/list", `"threadId":"` + threadEdit + `"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, _, wrote := midway(threadEdit)
			c.read([]byte(`{"method":"thread/settings/updated","params":{"threadId":"` + threadEdit + `","threadSettings":{"model":"gpt-6.3-astra","effort":"low"}}}`))
			if err := c.Slash(tc.name, tc.args); err != nil {
				t.Fatal(err)
			}
			got := sent(wrote)
			var wire struct{ Method string }
			if len(got) != 1 || json.Unmarshal([]byte(got[0]), &wire) != nil || wire.Method != tc.method || !strings.Contains(got[0], tc.want) || strings.Contains(got[0], "approvalPolicy") || strings.Contains(got[0], "sandbox") {
				t.Errorf("sent %q", got)
			}
		})
	}
}

func TestCodexRejectsUnknownCommandsAndNeverPromptsOnARefusal(t *testing.T) {
	c, rec, wrote := midway(threadEdit)
	for _, cmd := range [][2]string{{"model", ""}, {"effort", "bogus"}, {"fast", "maybe"}, {"compact", "ignored"}, {"unknown", ""}, {"disabled", "task"}} {
		if err := c.Slash(cmd[0], cmd[1]); err == nil || wrote.Len() > 0 {
			t.Errorf("accepted %q", cmd)
		}
	}
	c.read([]byte(`{"method":"thread/settings/updated","params":{"threadId":"` + threadEdit + `","threadSettings":{"model":"luna","effort":"high"}}}`))
	if err := c.Slash("plan", "test this"); err != nil {
		t.Fatal(err)
	}
	if got := sent(wrote); len(got) != 1 || !strings.Contains(got[0], "thread/settings/update") {
		t.Fatalf("the task started before the plan mode change: %q", got)
	}
	c.read([]byte(`{"id":1,"error":{"message":"request refused"}}`))
	if got := rec.Snapshot().Items; len(got) != 1 || !got[0].Warn || !strings.Contains(got[0].Text, "request refused") || wrote.Len() > 0 {
		t.Fatalf("refusal = %v, sent %q", got, wrote)
	}
}

func TestCodexThreadCommandsUseOnlyTheCurrentThread(t *testing.T) {
	for _, tc := range []struct{ name, args, method string }{
		{"hooks", "", "hooks/list"},
		{"ps", "", "thread/backgroundTerminals/list"},
		{"stop", "", "thread/backgroundTerminals/clean"},
		{"clean", "", "thread/backgroundTerminals/clean"},
		{"goal", "edit", "thread/goal/get"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, _, wrote := midway(threadEdit)
			c.enter("active")
			if err := c.Slash(tc.name, tc.args); err != nil {
				t.Fatal(err)
			}
			same(t, "a thread operation, not an interruption or a message", sent(wrote), []string{
				`{"id":1,"method":"` + tc.method + `","params":{"threadId":"` + threadEdit + `"}}`,
			})
		})
	}
}

func TestCodexGoalEditsAreExplicit(t *testing.T) {
	c, rec, wrote := midway(threadEdit)
	if err := c.Slash("goal", "edit"); err != nil {
		t.Fatal(err)
	}
	c.read([]byte(`{"id":1,"result":{"goal":{"objective":"Fix the parser","status":"active"}}}`))
	if items := rec.Snapshot().Items; len(items) != 1 || items[0].Card == nil || items[0].Card.Sections[0].Rows[0].Value != "Fix the parser" || !strings.Contains(items[0].Card.Lead, "/goal edit ") {
		t.Fatalf("goal editor instructions: %v", items)
	}
	sent(wrote)
	if err := c.Slash("goal", "edit Fix numeric parsing"); err != nil {
		t.Fatal(err)
	}
	same(t, "only the new objective", sent(wrote), []string{
		`{"id":2,"method":"thread/goal/set","params":{"objective":"Fix numeric parsing","origin":"user","threadId":"` + threadEdit + `"}}`,
	})
	if err := c.Slash("goal", "unexpected replacement"); err != nil {
		t.Fatal(err)
	}
	c.read([]byte(`{"id":3,"result":{"goal":{"objective":"Fix numeric parsing","status":"active"}}}`))
	if got := sent(wrote); len(got) != 1 || !strings.Contains(got[0], "thread/goal/get") {
		t.Errorf("overwrote an existing goal without edit: %s", got)
	}
}

func TestCodexShowsCurrentContextAndBackgroundTerminals(t *testing.T) {
	c, rec, wrote := midway(threadEdit)
	say(c, "thread/tokenUsage/updated", `{"threadId":"`+threadEdit+`","tokenUsage":{"total":{"totalTokens":12000},"last":{"totalTokens":2100},"modelContextWindow":8100}}`)
	say(c, "thread/tokenUsage/updated", `{"threadId":"other","tokenUsage":{"total":{"totalTokens":44}}}`)
	// /status is laid out as the card Codex's terminal titles "Session
	// status", with the account Codex names when asked.
	c.Home, c.root, c.permission = "/Users/sam", "/Users/sam/project", "read-only"
	c.commands.model, c.commands.effort, c.commands.provider, c.commands.sources = "gpt-6-luna", "low", "openai", []string{"/Users/sam/project/AGENTS.md"}
	say(c, "thread/tokenUsage/updated", `{"threadId":"`+threadEdit+`","tokenUsage":{"total":{"totalTokens":90000},"last":{"totalTokens":77000},"modelContextWindow":272000}}`)
	if err := c.Slash("status", ""); err != nil {
		t.Fatal(err)
	}
	if got := sent(wrote); len(got) != 1 || !strings.Contains(got[0], `"id":1048577,"method":"account/read"`) {
		t.Fatalf("status asked %v", got)
	}
	c.read([]byte(`{"id":1048577,"result":{"account":{"type":"chatgpt","email":"sam@example.com","planType":"pro","workspaceName":null},"requiresOpenaiAuth":true}}`))
	items := rec.Snapshot().Items
	if len(items) != 1 || items[0].Card == nil || items[0].Card.Title != "Session status" {
		t.Fatalf("status = %+v", items)
	}
	var rows []string
	for _, row := range items[0].Card.Sections[0].Rows {
		rows = append(rows, row.Label+" "+row.Value)
	}
	same(t, "the status card", rows, []string{
		"Model: gpt-6-luna (reasoning low, summaries auto)", "Model provider: openai", "Directory: ~/project", "Permissions: Read Only (Ask for approval)",
		"Agents.md: ~/project/AGENTS.md", "Account: sam@example.com (Pro)", "Collaboration mode: Default", "Session: " + threadEdit, "Context window: 75% left (77K used / 272K)",
	})
	c.calls, c.last, c.looked = map[int]func(json.RawMessage, *refusal){}, 0, 0
	if err := c.Slash("ps", ""); err != nil {
		t.Fatal(err)
	}
	c.read([]byte(`{"id":1,"result":{"data":[{"processId":"proc","command":"npm test"}],"nextCursor":"next"}}`))
	if got := sent(wrote); len(got) != 2 || !strings.Contains(got[1], `"cursor":"next"`) {
		t.Fatalf("page requests = %v", got)
	}
	c.read([]byte(`{"id":2,"result":{"data":[{"processId":"job","command":"go test ./..."}],"nextCursor":null}}`))
	if items := rec.Snapshot().Items; len(items) != 2 || items[1].Card == nil || len(items[1].Card.Sections[0].Rows) != 2 || items[1].Card.Sections[0].Rows[0].Value != "proc" || items[1].Card.Sections[0].Rows[1].Label != "go test ./..." {
		t.Errorf("terminals = %+v", items)
	}
}

func TestAGoalIsOverOnlyOnceCodexCallsItComplete(t *testing.T) {
	c, rec, _ := midway(threadEdit)
	says := func(thread, status string) {
		c.read([]byte(`{"method":"thread/goal/updated","params":{"threadId":"` + thread + `","turnId":null,"goal":{"threadId":"` + thread + `","objective":"Ship parity","status":"` + status + `","tokensUsed":10,"timeUsedSeconds":3}}}`))
	}
	ended := func() int {
		count := 0
		for _, e := range rec.reports {
			if e.Kind == events.GoalEnded {
				count++
			}
		}
		return count
	}
	for _, status := range []string{"active", "blocked", "usageLimited", "paused"} {
		says(threadEdit, status)
	}
	says("a-helper", "complete")
	if ended() != 0 {
		t.Fatal("a goal that is not met was taken for one that is")
	}
	says(threadEdit, "active")
	if around := rec.Snapshot().Around; around == nil || around.Goal != "Ship parity" {
		t.Fatalf("the window was told %+v", around)
	}
	says(threadEdit, "complete")
	if around := rec.Snapshot().Around; ended() != 1 || around.Goal != "" {
		t.Errorf("%d goals ended, the window shows %q; want one, and nothing", ended(), around.Goal)
	}
}

func TestGoalWatchWaitsForConfirmedMutation(t *testing.T) {
	c, rec, _ := midway(threadEdit)
	ask := func(args string, check bool) {
		t.Helper()
		if err := c.GoalCommand(args, events.GoalChange{Check: check, Since: "abc"}); err != nil {
			t.Fatal(err)
		}
	}
	ask("B", true)
	c.read([]byte(`{"id":1,"result":{"goal":{"objective":"A","status":"active"}}}`))
	ask("edit B", false)
	c.read([]byte(`{"id":2,"error":{"message":"refused"}}`))
	ask("clear", false)
	c.read([]byte(`{"id":3,"error":{"message":"refused"}}`))
	ask("B", true)
	c.read([]byte(`{"id":4,"result":{"goal":null}}`))
	if len(rec.reports) != 0 {
		t.Fatalf("unconfirmed change: %+v", rec.reports)
	}
	c.read([]byte(`{"id":5,"result":{"goal":{"objective":"B","status":"active"}}}`))
	if len(rec.reports) != 1 || rec.reports[0].Kind != events.GoalChanged || rec.reports[0].Goal != (events.GoalChange{Check: true, Since: "abc", Objective: "B"}) {
		t.Fatalf("confirmed creation: %+v", rec.reports)
	}
	ask("edit C", false)
	c.read([]byte(`{"id":6,"result":{"goal":{"objective":"C","status":"active"}}}`))
	c.read([]byte(`{"method":"thread/goal/updated","params":{"threadId":"` + threadEdit + `","goal":{"objective":"B","status":"complete"}}}`))
	if len(rec.reports) != 2 || !rec.reports[1].Goal.Edit || rec.reports[1].Goal.Objective != "C" {
		t.Fatal(rec.reports)
	}
	ask("clear", false)
	c.read([]byte(`{"id":7,"result":{"cleared":true}}`))
	if len(rec.reports) != 3 || rec.reports[2].Kind != events.GoalChanged || rec.reports[2].Goal.Objective != "" {
		t.Fatal(rec.reports)
	}
}

// A goal that replaces another can be checked too, and one that was not set
// because another is in place says that nothing will be checked.
func TestAGoalInPlaceOfAnotherCanBeChecked(t *testing.T) {
	c, rec, _ := midway(threadEdit)
	if err := c.GoalCommand("B", events.GoalChange{Check: true}); err != nil {
		t.Fatal(err)
	}
	c.read([]byte(`{"id":1,"result":{"goal":{"objective":"A","status":"complete"}}}`))
	said := false
	for _, item := range rec.Snapshot().Items {
		said = said || item.Card != nil && strings.Contains(item.Card.Lead, "nothing will be checked")
	}
	if !said || len(rec.reports) != 0 {
		t.Fatalf("said %t, reported %+v", said, rec.reports)
	}
	if err := c.GoalCommand("edit B", events.GoalChange{Check: true}); err != nil {
		t.Fatal(err)
	}
	c.read([]byte(`{"id":2,"result":{"goal":{"objective":"B","status":"active"}}}`))
	if len(rec.reports) != 1 || !rec.reports[0].Goal.Check || rec.reports[0].Goal.Objective != "B" {
		t.Fatalf("replaced: %+v", rec.reports)
	}
}
