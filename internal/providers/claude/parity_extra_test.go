package claude

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/AMohamed0/relay/internal/chat"
	"github.com/AMohamed0/relay/internal/events"
)

type parityRecord struct {
	record
	around chat.Around
}

func (r *parityRecord) Around(a chat.Around) { r.around = a }

func goalsEnded(told *parityRecord) int {
	ended := 0
	for _, e := range told.reports {
		if e.Kind == events.GoalEnded {
			ended++
		}
	}
	return ended
}

func TestClaudeParityControlsDirsMCPAndSubagents(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "extra")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	var typed bytes.Buffer
	told := &parityRecord{}
	c := &Chat{Dir: dir, Home: dir, to: told, stdin: &typed, steps: map[string]chat.Item{}, userText: map[string]string{}}

	c.updateCommands(json.RawMessage(`{
		"commands":[{"name":"mcp","description":"Manage MCP"}],
		"agents":[{"name":"reviewer","description":"Reviews code","model":"sonnet"}],
		"models":[{"value":"sonnet","displayName":"Sonnet","resolvedModel":"claude-sonnet-5-5","supportsFastMode":true}],
		"sandbox_enabled":false,
		"remote_control_available":true
	}`))

	// Manual @agent- mention resolves without client_composed.
	if err := c.Send("@agent-reviewer check this"); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(typed.String(), `"client_composed":true`) {
		t.Fatalf("expected manual @agent- mention to keep parsing enabled, got %s", typed.String())
	}
	typed.Reset()

	// /sandbox sends apply_flag_settings and updates Around items.
	if err := c.Slash("sandbox", "on"); err != nil {
		t.Fatal(err)
	}
	var req struct {
		ID      string `json:"request_id"`
		Request struct {
			Subtype  string         `json:"subtype"`
			Settings map[string]any `json:"settings"`
		} `json:"request"`
	}
	if err := json.Unmarshal(typed.Bytes(), &req); err != nil || req.Request.Subtype != "apply_flag_settings" {
		t.Fatalf("sandbox req = %s, %v", typed.String(), err)
	}
	c.read("s", []byte(`{"type":"control_response","response":{"request_id":"`+req.ID+`","subtype":"success","response":{}}}`))
	if !slices.Contains(told.around.Items, "Sandbox") {
		t.Fatalf("expected Sandbox in around items: %+v", told.around.Items)
	}
	typed.Reset()

	// /add-dir validates and sends register_repo_root + apply_flag_settings.
	if err := c.Slash("add-dir", "extra"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(typed.String(), `"register_repo_root"`) || !strings.Contains(typed.String(), `"additionalDirectories"`) {
		t.Fatalf("add-dir wrote %s", typed.String())
	}
	typed.Reset()

	// /cd sends set_cwd and respects needs_trust.
	if err := c.Slash("cd", "extra"); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(typed.Bytes(), &req); err != nil || req.Request.Subtype != "set_cwd" {
		t.Fatalf("cd req = %s", typed.String())
	}
	c.read("s", []byte(`{"type":"control_response","response":{"request_id":"`+req.ID+`","subtype":"success","response":{"status":"needs_trust","directory":"`+sub+`"}}}`))
	if c.Dir != dir {
		t.Fatalf("dir changed despite needs_trust: %s", c.Dir)
	}
	typed.Reset()

	// /mcp reconnect sends mcp_reconnect.
	if err := c.Slash("mcp", "reconnect docs"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(typed.String(), `"mcp_reconnect"`) || !strings.Contains(typed.String(), `"docs"`) {
		t.Fatalf("mcp reconnect wrote %s", typed.String())
	}
	typed.Reset()

	// /remote-control on sends remote_control and updates Around items.
	if err := c.Slash("remote-control", "on"); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(typed.Bytes(), &req); err != nil || req.Request.Subtype != "remote_control" {
		t.Fatalf("remote-control req = %s", typed.String())
	}
	c.read("s", []byte(`{"type":"control_response","response":{"request_id":"`+req.ID+`","subtype":"success","response":{"session_url":"https://claude.example.com/code/s1","bridge_session_id":"cse_1"}}}`))
	if !slices.Contains(told.around.Items, "Remote control") {
		t.Fatalf("expected Remote control in around items: %+v", told.around.Items)
	}
	typed.Reset()

	// /statusline toggles footer items cleanly.
	if err := c.Slash("statusline", "sandbox off"); err != nil {
		t.Fatal(err)
	}
	if slices.Contains(told.around.Items, "Sandbox") {
		t.Fatalf("expected Sandbox hidden after /statusline sandbox off: %+v", told.around.Items)
	}

	// active_goal sets Around.Goal and clears when cleared.
	c.read("s", []byte(`{"type":"system","subtype":"active_goal","goal":"ship parity"}`))
	if told.around.Goal != "ship parity" {
		t.Fatalf("goal = %q", told.around.Goal)
	}
	c.read("s", []byte(`{"type":"system","subtype":"active_goal","cleared":true}`))
	if told.around.Goal != "" {
		t.Fatalf("goal not cleared: %q", told.around.Goal)
	}
	if ended := goalsEnded(told); ended != 0 {
		t.Fatalf("%d goals ended before one was judged", ended)
	}
	// What Claude Code says each time it has judged the goal.
	c.read("s", []byte(`{"type":"active_goal","value":{"condition":"ship parity","iterations":1,"set_at":1,"tokens_at_start":2,"last_reason":"No tests yet"},"uuid":"g-1","session_id":"s"}`))
	if told.around.Goal != "ship parity" || goalsEnded(told) != 0 {
		t.Fatalf("goal = %q, %d ended; want it still open", told.around.Goal, goalsEnded(told))
	}
	c.read("s", []byte(`{"type":"active_goal","value":null,"uuid":"g-2","session_id":"s"}`))
	if told.around.Goal != "" || goalsEnded(told) != 1 {
		t.Fatalf("goal = %q, %d ended; want it over", told.around.Goal, goalsEnded(told))
	}
	// Said between turns, it only means there is no goal.
	c.resting = true
	c.read("s", []byte(`{"type":"active_goal","value":null,"uuid":"g-3","session_id":"s"}`))
	if goalsEnded(told) != 1 {
		t.Fatal("having no goal between turns was taken for meeting one")
	}
	c.resting = false

	// background_tasks_changed updates Around.Tasks and /tasks stop-all stops them.
	c.read("s", []byte(`{"type":"system","subtype":"background_tasks_changed","tasks":[{"task_id":"t1","task_type":"local_bash","description":"go test"}]}`))
	if len(told.around.Tasks) != 1 || told.around.Tasks[0].ID != "t1" || told.around.Tasks[0].ViewCommand != "tasks" {
		t.Fatalf("around tasks = %+v", told.around.Tasks)
	}
	if err := c.Slash("tasks", "stop-all"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(typed.String(), `"stop_task"`) || !strings.Contains(typed.String(), `"t1"`) {
		t.Fatalf("stop-all wrote %s", typed.String())
	}
	typed.Reset()

	// Subagent tool call + task_progress enriches AgentType, ToolsUsed, Tokens, Progress.
	c.read("s", []byte(`{"type":"assistant","uuid":"a1","message":{"id":"m1","content":[{"type":"tool_use","id":"tu1","name":"Agent","input":{"description":"Check tests","subagent_type":"Explore"}}]}}`))
	c.read("s", []byte(`{"type":"system","subtype":"task_progress","tool_use_id":"tu1","summary":"Reading tests","usage":{"total_tokens":4200,"tool_uses":3}}`))
	got := told.items["tu1"].Tool
	if got == nil || got.AgentType != "Explore" || got.Progress != "Reading tests" || got.ToolsUsed != 3 || got.Tokens != 4200 {
		t.Fatalf("subagent tool = %+v", got)
	}

	// /rewind summarize_from sends a scoped /compact message.
	c.userText["user:u1"] = "refactor the parser"
	if err := c.Rewind("user:u1", chat.RewindSummarizeFrom); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(typed.String(), `/compact Summarize the conversation starting from`) {
		t.Fatalf("summarize_from wrote %s", typed.String())
	}
	typed.Reset()

	// /agents, /chrome, /ide, /teleport each emit cards.
	for _, cmd := range []string{"agents", "chrome", "ide", "teleport"} {
		if err := c.Slash(cmd, ""); err != nil {
			t.Fatalf("/%s failed: %v", cmd, err)
		}
	}

	// pluginsCard renders Installed and Built-in sections with interactive buttons.
	pCard := pluginsCard([]byte(`[
		{"id":"gopls@official","version":"1.0.0","scope":"user","enabled":true},
		{"id":"builtin@builtin","version":"unknown","scope":"user","enabled":false,"displayName":"BuiltIn"}
	]`))
	if pCard.Lead != "2 installed" || len(pCard.Sections) != 2 || len(pCard.Sections[0].Rows[0].Actions) != 2 || len(pCard.Sections[1].Rows[0].Actions) != 1 {
		t.Fatalf("pluginsCard = %+v", pCard)
	}
}

func TestGoalWatchWaitsForActiveCondition(t *testing.T) {
	told := &parityRecord{}
	c := &Chat{to: told, stdin: &bytes.Buffer{}, commands: []chat.SlashCommand{{Name: "goal"}}}
	if err := c.GoalCommand("B", events.GoalChange{Check: true}); err != nil {
		t.Fatal(err)
	}
	c.goalEvent("s", []byte(`{"value":{"condition":"A"}}`))
	if len(told.reports) != 0 {
		t.Fatal(told.reports)
	}
	c.goalEvent("s", []byte(`{"value":{"condition":"B"}}`))
	c.goalEvent("s", []byte(`{"value":null}`))
	if len(told.reports) != 2 || !told.reports[0].Goal.Check || told.reports[1].Goal.Objective != "B" {
		t.Fatal(told.reports)
	}
}

// A goal met at the first look is never named: the notice only says that no
// goal is left. It is still the person's goal, and still to be checked.
func TestAGoalMetAtTheFirstLookIsChecked(t *testing.T) {
	const met = `{"value":null}`
	start := func(resting bool, goal string) (*Chat, *parityRecord) {
		told := &parityRecord{}
		c := &Chat{to: told, stdin: &bytes.Buffer{}, commands: []chat.SlashCommand{{Name: "goal"}}, resting: resting, goal: goal}
		if err := c.GoalCommand("B", events.GoalChange{Check: true}); err != nil {
			t.Fatal(err)
		}
		c.resting = false
		return c, told
	}
	confirmed := func(when string, reports []events.Event) {
		t.Helper()
		if len(reports) != 2 || reports[0].Kind != events.GoalChanged || !reports[0].Goal.Check || reports[0].Goal.Objective != "B" ||
			reports[1].Kind != events.GoalEnded || reports[1].Goal.Objective != "B" {
			t.Errorf("%s: %+v", when, reports)
		}
	}
	c, told := start(true, "")
	c.goalEvent("s", []byte(met))
	confirmed("a first goal", told.reports)

	c, told = start(true, "A")
	c.goalEvent("s", []byte(met))
	confirmed("in place of another goal", told.reports)

	// Typed while A was still worked on, the end of A is A's own.
	c, told = start(false, "A")
	c.goalEvent("s", []byte(met))
	if len(told.reports) != 1 || told.reports[0].Kind != events.GoalEnded || told.reports[0].Goal.Objective != "A" {
		t.Fatalf("A's end: %+v", told.reports)
	}
	c.ended("s", message{UUID: "one", Result: "A is done."}, []byte("{}"))
	told.reports = nil
	c.resting = false
	c.goalEvent("s", []byte(met))
	confirmed("in the turn after", told.reports)
}
