package codex

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/AMohamed0/relay/internal/chat"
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
	for _, cmd := range [][2]string{{"model", ""}, {"effort", "bogus"}, {"fast", "maybe"}, {"compact", "ignored"}, {"approve", ""}, {"disabled", "task"}} {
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
