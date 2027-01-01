package claude

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/AMohamed0/relay/internal/chat"
)

type modeRecord struct {
	record
	modes []chat.Modes
}

func (r *modeRecord) Modes(m chat.Modes) { r.modes = append(r.modes, m) }

func ids(modes []chat.Mode) []string {
	var out []string
	for _, m := range modes {
		out = append(out, m.ID)
	}
	return out
}

// Shift+Tab in Claude Code's terminal steps through Manual, accept edits,
// plan and auto. The person's pick is sent as Claude Code's own request to
// change the mode, and the window shows the mode Claude Code then reports.
func TestThePermissionModeFollowsWhatThePersonPicksAndClaudeCodeReports(t *testing.T) {
	told, typed := &modeRecord{}, &bytes.Buffer{}
	c := &Chat{to: told, stdin: typed, Launch: Launch{Mode: "manual"}}
	c.moded(named(c.Launch.Mode))
	if len(told.modes) != 1 || told.modes[0].Current != "default" || !slices.Equal(told.modes[0].Cycle, []string{"default", "acceptEdits", "plan", "auto"}) {
		t.Fatalf("at the start the window was told %+v, want Manual and the terminal's cycle", told.modes)
	}
	if err := c.SetMode("plan"); err != nil {
		t.Fatal(err)
	}
	var sent struct {
		Type    string
		ID      string `json:"request_id"`
		Request struct{ Subtype, Mode string }
	}
	if json.Unmarshal(typed.Bytes(), &sent) != nil || sent.Type != "control_request" || sent.Request.Subtype != "set_permission_mode" || sent.Request.Mode != "plan" {
		t.Fatalf("wrote %s, want Claude Code's own request to change the mode", typed.String())
	}
	if len(told.modes) != 1 {
		t.Fatal("the window was told of a mode before Claude Code confirmed it")
	}
	c.read("s", []byte(`{"type":"system","subtype":"status","status":null,"permissionMode":"plan"}`))
	if len(told.modes) != 2 || told.modes[1].Current != "plan" {
		t.Fatalf("after Claude Code's report the window was told %+v, want plan", told.modes)
	}
	// A refusal is told in Claude Code's words, and the mode shown stays.
	c.read("s", []byte(`{"type":"control_response","response":{"request_id":"`+sent.ID+`","subtype":"error","error":"auto mode is not available"}}`))
	notices := told.shown()
	if len(told.modes) != 2 || len(notices) != 1 || !strings.Contains(notices[0], "auto mode is not available") {
		t.Errorf("after a refusal: modes %+v, shown %q", told.modes, notices)
	}
}

// Bypass permissions is offered in the mode list of any running session
// (with Claude Code's warning), while Shift+Tab only cycles through it when
// the session was started in or is currently in bypass permissions.
func TestBypassPermissionsCanBeEnteredInARunningSession(t *testing.T) {
	told, typed := &modeRecord{}, &bytes.Buffer{}
	c := &Chat{to: told, stdin: typed, Launch: Launch{Mode: "acceptEdits"}, asks: map[string]request{}, shown: map[string]chat.Item{}}
	c.moded("acceptEdits")
	offered := told.modes[0]
	at := slices.Index(ids(offered.Options), skipping)
	if at < 0 || !offered.Options[at].Open || offered.Options[at].Confirm == nil {
		t.Fatalf("a running session started in accept edits should offer bypass permissions with its warning: %+v", offered)
	}
	if slices.Contains(offered.Cycle, skipping) {
		t.Errorf("Shift+Tab cycle should not include bypass permissions until entered: %q", offered.Cycle)
	}
	if err := c.SetMode(skipping); err != nil || !strings.Contains(typed.String(), `"mode":"bypassPermissions"`) {
		t.Fatalf("entering bypass permissions in a running session: %v, wrote %q", err, typed.String())
	}
	// Switching to bypass permissions auto-approves any waiting tool permission ask.
	typed.Reset()
	c.asks["ask:req-1"] = request{id: "req-1", tool: "Bash", input: json.RawMessage(`{"command":"ls"}`)}
	c.shown["ask:req-1"] = chat.Item{ID: "ask:req-1", Kind: chat.KindAsk, Ask: &chat.Ask{Kind: chat.AskPermission}}
	c.moded(skipping)
	if !strings.Contains(typed.String(), `"request_id":"req-1"`) || !strings.Contains(typed.String(), `"behavior":"allow"`) {
		t.Errorf("pending permission ask was not auto-approved on bypassPermissions: %q", typed.String())
	}
	if len(c.asks) != 0 {
		t.Errorf("pending asks left behind: %+v", c.asks)
	}

	told, typed = &modeRecord{}, &bytes.Buffer{}
	c = &Chat{to: told, stdin: typed, Launch: Launch{Mode: skipping}}
	c.moded(skipping)
	offered = told.modes[0]
	at = slices.Index(ids(offered.Options), skipping)
	if at < 0 || !offered.Options[at].Open || offered.Options[at].Confirm == nil || !slices.Equal(offered.Cycle, []string{"default", "acceptEdits", "plan", skipping, "auto"}) {
		t.Fatalf("a session started with bypass permissions offers %+v", offered)
	}
	if warning := offered.Options[at].Confirm; warning.Accept != "Yes, I accept" || !strings.Contains(warning.Body, "you accept all responsibility") {
		t.Errorf("the warning is %+v, want Claude Code's own", warning)
	}
	if err := c.SetMode("default"); err != nil || !strings.Contains(typed.String(), `"mode":"default"`) {
		t.Errorf("leaving bypass permissions: %v, wrote %q", err, typed.String())
	}
}

func TestALaunchAcceptsTheModesClaudeCodesCommandLineTakes(t *testing.T) {
	for _, m := range LaunchModes() {
		argv, err := Launch{Executable: "/opt/homebrew/bin/claude", Settings: "/tmp/relay/claude.json", Mode: m.ID}.ChatArgv()
		if err != nil || !slices.Contains(argv, m.ID) {
			t.Errorf("%s: %v, %q", m.ID, err, argv)
		}
		if Open(m.ID) != m.Open {
			t.Errorf("%s: listed open = %v, and Open says %v", m.ID, m.Open, Open(m.ID))
		}
	}
}

type locked struct {
	mu   sync.Mutex
	kept bytes.Buffer
}

func (l *locked) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.kept.Write(p)
}

func (l *locked) text() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.kept.String()
}

// Without its screen Claude Code has no shell mode, so Relay runs what the
// person typed after "!" and hands Claude Code the command and its output
// under the tags its own terminal files them under.
func TestAShellCommandIsRunAndHandedOverInTheTerminalsForm(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	told, typed := &chat.Host{}, &locked{}
	c := &Chat{to: told, stdin: typed, Dir: t.TempDir(), running: t.Context()}
	if err := c.Shell("echo '<done>'"); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(10 * time.Second); typed.text() == "" && time.Now().Before(deadline); {
		time.Sleep(10 * time.Millisecond)
	}
	var sent struct {
		Type    string
		Message struct{ Content string }
	}
	want := "<bash-input>echo &#39;&lt;done&gt;&#39;</bash-input>\n<bash-stdout>&lt;done&gt;</bash-stdout><bash-stderr></bash-stderr>"
	if json.Unmarshal([]byte(typed.text()), &sent) != nil || sent.Type != "user" || sent.Message.Content != want {
		t.Errorf("handed over %q\nwant %q", typed.text(), want)
	}
	if items := told.Snapshot().Items; len(items) != 1 || items[0].Tool.Title != "echo '<done>'" || items[0].Tool.Output != "<done>" {
		t.Errorf("shown as %+v", items)
	}
	// What Claude Code echoes of it is its own note, and is not shown as the person's message.
	if said(want) {
		t.Error("the handed-over output would be shown as a message the person wrote")
	}
}

// Claude Code's list of what it means to do is shown as a checklist, from
// the tool call that sets it.
func TestClaudeCodesTodosAreAChecklist(t *testing.T) {
	list := todos("TodoWrite", json.RawMessage(`{"todos":[{"content":"Read the parser","status":"completed","activeForm":"Reading the parser"},{"content":"Fix the dates","status":"in_progress","activeForm":"Fixing the dates"},{"content":"Run the tests","status":"pending","activeForm":"Running the tests"}]}`))
	want := []chat.Task{{Text: "Read the parser", State: chat.TaskDone}, {Text: "Fix the dates", State: chat.TaskActive}, {Text: "Run the tests", State: chat.TaskPending}}
	if !slices.Equal(list, want) || step("TodoWrite", nil, "").Verb != "Update Todos" || todos("Bash", json.RawMessage(`{"todos":[{"content":"x"}]}`)) != nil {
		t.Errorf("todos = %+v", list)
	}
}

// A fork resumes the conversation as a copy under a name of its own, so
// that the one it was copied from stays as it is.
func TestAForkIsACopyUnderANameOfItsOwn(t *testing.T) {
	base := Launch{Executable: "/opt/homebrew/bin/claude", Settings: "/tmp/relay/claude.json", Mode: "manual", Resume: "10000000-0000-4000-8000-000000000001"}
	fork := base
	fork.Fork, fork.SessionID = true, "10000000-0000-4000-8000-000000000002"
	argv, err := fork.ChatArgv()
	if want := []string{"--resume", base.Resume, "--fork-session", "--session-id", fork.SessionID}; err != nil || !slices.Equal(argv[len(argv)-5:], want) {
		t.Errorf("a fork is started with %q, %v, want %q last", argv, err, want)
	}
	for name, bad := range map[string]Launch{"no copy name": {Executable: base.Executable, Settings: base.Settings, Mode: "manual", Resume: base.Resume, Fork: true},
		"nothing to copy": {Executable: base.Executable, Settings: base.Settings, Mode: "manual", SessionID: fork.SessionID, Fork: true}} {
		if _, err := bad.ChatArgv(); err == nil {
			t.Errorf("%s: the fork was accepted", name)
		}
	}
}

// Going back asks Claude Code for each thing to restore. The conversation is
// cut only once Claude Code says it went back, and a refusal is told.
func TestGoingBackAsksClaudeCodeAndCutsOnlyWhenItWentBack(t *testing.T) {
	told, typed := &chat.Host{}, &bytes.Buffer{}
	c := &Chat{to: told, stdin: typed}
	message := "10000000-0000-4000-8000-000000000007"
	told.Put(chat.Item{ID: "user:" + message, Kind: chat.KindUser, Text: "Fix the parser", Done: true})
	told.Put(chat.Item{ID: "reply", Kind: chat.KindText, Text: "Done.", Done: true})
	if err := c.Rewind("reply", chat.RewindBoth); err == nil || typed.Len() != 0 {
		t.Fatalf("went back to a reply: %v", err)
	}
	if err := c.Rewind("user:"+message, chat.RewindBoth); err != nil {
		t.Fatal(err)
	}
	sent := typed.String()
	if !strings.Contains(sent, `"subtype":"rewind_files","user_message_id":"`+message+`"`) || !strings.Contains(sent, `"subtype":"rewind_conversation","target_message_uuid":"`+message+`"`) {
		t.Fatalf("asked %s", sent)
	}
	if len(told.Snapshot().Items) != 2 {
		t.Fatal("the conversation was cut before Claude Code went back")
	}
	c.read("s", []byte(`{"type":"control_response","response":{"request_id":"relay-rewind-talk:user:`+message+`","subtype":"success","response":{"rewound":true,"prefillText":"Fix the parser"}}}`))
	c.read("s", []byte(`{"type":"control_response","response":{"request_id":"relay-rewind-code:user:`+message+`","subtype":"success","response":{"canRewind":true,"filesChanged":["a.go","b.go"],"insertions":3,"deletions":1}}}`))
	items := told.Snapshot().Items
	if len(items) != 1 || items[0].Text != "Restored 2 files (+3 -1)." {
		t.Errorf("after going back the conversation is %+v", items)
	}
	typed.Reset()
	if err := c.Rewind("user:"+message, chat.RewindCode); err != nil || strings.Contains(typed.String(), "rewind_conversation") {
		t.Errorf("restoring the code alone asked %s, %v", typed.String(), err)
	}
	c.read("s", []byte(`{"type":"control_response","response":{"request_id":"relay-rewind-code:user:`+message+`","subtype":"success","response":{"canRewind":false,"error":"No file checkpoint found for this message."}}}`))
	if shown := told.Snapshot().Items; !strings.Contains(shown[len(shown)-1].Text, "No file checkpoint found") || !shown[len(shown)-1].Warn {
		t.Errorf("a refusal is shown as %+v", shown[len(shown)-1])
	}
}

// The commands print mode does not run as a message are carried out from
// what Claude Code hands out for them: a side question, an export, the
// memory files and the background tasks.
func TestTheDrawnCommandsAreCarriedOutFromClaudeCodesOwnAnswers(t *testing.T) {
	told, typed := &chat.Host{}, &bytes.Buffer{}
	c := &Chat{to: told, stdin: typed, Dir: t.TempDir(), Home: "/Users/sam"}
	request := func() (id string, subtype string, body map[string]any) {
		var sent struct {
			ID      string         `json:"request_id"`
			Request map[string]any `json:"request"`
		}
		lines := strings.Split(strings.TrimSpace(typed.String()), "\n")
		_ = json.Unmarshal([]byte(lines[len(lines)-1]), &sent)
		typed.Reset()
		subtype, _ = sent.Request["subtype"].(string)
		return sent.ID, subtype, sent.Request
	}
	answer := func(id, response string) {
		c.read("s", []byte(`{"type":"control_response","response":{"request_id":"`+id+`","subtype":"success","response":`+response+`}}`))
	}

	if err := c.Slash("btw", "what is the port?"); err != nil {
		t.Fatal(err)
	}
	id, subtype, body := request()
	if subtype != "side_question" || body["question"] != "what is the port?" {
		t.Fatalf("asked %s %v", subtype, body)
	}
	answer(id, `{"response":"It listens on **8080**.","synthetic":false}`)
	if err := c.Slash("btw", "and the host?"); err != nil {
		t.Fatal(err)
	}
	_, _, body = request()
	if history, _ := body["history"].([]any); len(history) != 1 {
		t.Errorf("the second side question was asked with %v, want the first and its answer", body["history"])
	}
	var shown []string
	for _, item := range told.Snapshot().Items {
		shown = append(shown, item.Card.Title+" = "+item.Card.Body)
	}
	if len(shown) != 2 || shown[0] != "/btw what is the port? = It listens on **8080**." || shown[1] != "/btw and the host? = Answering…" {
		t.Errorf("the side questions are shown as %q", shown)
	}

	if err := c.Slash("export", "../outside.txt"); err == nil {
		t.Error("an export outside the folder was asked for")
	}
	if err := c.Slash("export", ""); err != nil {
		t.Fatal(err)
	}
	id, subtype, _ = request()
	answer(id, `{"text":"> hello\nhi","default_filename":"conversation-2026-12-16"}`)
	if subtype != "export_conversation" {
		t.Fatalf("asked %s", subtype)
	}
	if got, err := os.ReadFile(filepath.Join(c.Dir, "conversation-2026-12-16.txt")); err != nil || string(got) != "> hello\nhi" {
		t.Errorf("exported %q, %v", got, err)
	}
	// A file already there is never written over.
	if err := c.Slash("export", "conversation-2026-12-16.txt"); err != nil {
		t.Fatal(err)
	}
	id, _, _ = request()
	answer(id, `{"text":"other","default_filename":"x"}`)
	if got, _ := os.ReadFile(filepath.Join(c.Dir, "conversation-2026-12-16.txt")); string(got) != "> hello\nhi" {
		t.Errorf("an export wrote over a file: %q", got)
	}

	if err := c.Slash("memory", ""); err != nil {
		t.Fatal(err)
	}
	id, _, _ = request()
	answer(id, `{"memoryFiles":[{"path":"/Users/sam/.claude/CLAUDE.md","type":"User","tokens":1255}]}`)
	items := told.Snapshot().Items
	memory := items[len(items)-1].Card
	if memory == nil || memory.Title != "Memory" || !reflect.DeepEqual(memory.Sections[0].Rows[0], chat.Row{Label: "User", Value: "~/.claude/CLAUDE.md", Note: "1.3k tokens"}) {
		t.Errorf("memory: %+v", memory)
	}

	c.read("s", []byte(`{"type":"system","subtype":"background_tasks_changed","tasks":[{"task_id":"b1","task_type":"local_bash","description":"npm run dev"}]}`))
	if err := c.Slash("tasks", ""); err != nil {
		t.Fatal(err)
	}
	items = told.Snapshot().Items
	if tasks := items[len(items)-1].Card; tasks == nil || tasks.Lead != "1 running" || tasks.Sections[0].Rows[0].Label != "npm run dev" {
		t.Errorf("tasks: %+v", tasks)
	}

	if row := items[len(items)-1].Card.Sections[0].Rows[0]; row.TaskID != "b1" || !row.TaskOutput {
		t.Fatalf("missing task controls: %+v", row)
	}
	if err := c.Slash("tasks", "stop other"); err == nil {
		t.Fatal("stopped a task outside the session's list")
	}
	if err := c.Slash("tasks", "output b1"); err != nil {
		t.Fatal(err)
	}
	id, op, _ := request()
	if op != "get_task_output" {
		t.Fatalf("request = %q", op)
	}
	answer(id, `{"output":"<b>literal</b>\nsecond line","truncated":true}`)
	items = told.Snapshot().Items
	if card := items[len(items)-1].Card; card == nil || card.Body != "    <b>literal</b>\n    second line" || card.Lead != "Last 8 KiB" {
		t.Fatalf("task output: %+v", card)
	}
	if err := c.Slash("tasks", "stop b1"); err != nil {
		t.Fatal(err)
	}
	id, op, _ = request()
	if op != "stop_task" {
		t.Fatalf("request = %q", op)
	}
	answer(id, `{}`)
	items = told.Snapshot().Items
	if got := items[len(items)-1].Text; got != "Claude Code stopped the task." {
		t.Fatalf("stop notice = %q", got)
	}
}

// /plan enters plan mode first, then sends the task, as the terminal does.
func TestPlanEntersPlanModeThenSendsTheTask(t *testing.T) {
	told, typed := &modeRecord{}, &bytes.Buffer{}
	c := &Chat{to: told, stdin: typed, Launch: Launch{Mode: "manual"}}
	if err := c.Slash("plan", "split the parser"); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(typed.String()), "\n")
	if len(lines) != 2 || !strings.Contains(lines[0], `"subtype":"set_permission_mode"`) || !strings.Contains(lines[0], `"mode":"plan"`) || !strings.Contains(lines[1], `"content":"split the parser"`) {
		t.Errorf("wrote %q", lines)
	}
}

// A form an MCP server asks for through Claude Code is asked as questions,
// and answered in the form the server takes. A form Relay cannot show is
// declined at once, so that nothing waits on it.
func TestAnMCPServersFormIsAskedAndAnswered(t *testing.T) {
	told, typed := &chat.Host{}, &bytes.Buffer{}
	c := &Chat{to: told, stdin: typed, asks: map[string]request{}, shown: map[string]chat.Item{}}
	c.read("s", []byte(`{"type":"control_request","request_id":"e1","request":{"subtype":"elicitation","mcp_server_name":"tickets","message":"Which queue?","mode":"form",
	"requested_schema":{"type":"object","properties":{"queue":{"type":"string","enum":["triage","backlog"]},"urgent":{"type":"boolean","title":"Urgent"}},"required":["queue"]}}}`))
	ask := told.Snapshot().Items[0].Ask
	if ask == nil || ask.Title != "Has a question from tickets" || len(ask.Questions) != 2 {
		t.Fatalf("the form is asked as %+v", ask)
	}
	if err := c.Answer(chat.Command{Ask: "ask:e1", Answers: map[string][]string{"urgent": {"Yes"}}}); err == nil {
		t.Error("a form without its required answer was sent")
	}
	if err := c.Answer(chat.Command{Ask: "ask:e1", Answers: map[string][]string{"queue": {"backlog"}, "urgent": {"Yes"}}}); err != nil {
		t.Fatal(err)
	}
	if sent := typed.String(); !strings.Contains(sent, `"request_id":"e1"`) || !strings.Contains(sent, `"action":"accept"`) || !strings.Contains(sent, `"queue":"backlog"`) || !strings.Contains(sent, `"urgent":true`) {
		t.Errorf("answered %s", sent)
	}
	typed.Reset()
	c.read("s", []byte(`{"type":"control_request","request_id":"e2","request":{"subtype":"elicitation","mcp_server_name":"tickets","message":"Nested","mode":"form","requested_schema":{"type":"object","properties":{"a":{"type":"object"}}}}}`))
	if sent := typed.String(); !strings.Contains(sent, `"request_id":"e2"`) || !strings.Contains(sent, `"action":"decline"`) {
		t.Errorf("a form Relay cannot show was answered %s", sent)
	}
	typed.Reset()
	c.read("s", []byte(`{"type":"control_request","request_id":"e3","request":{"subtype":"elicitation","mcp_server_name":"tickets","message":"Sign in to continue","mode":"url","url":"https://example.com/auth"}}`))
	if err := c.Answer(chat.Command{Ask: "ask:e3", Option: "accept"}); err != nil || !strings.Contains(typed.String(), `"action":"accept"`) {
		t.Errorf("a link was answered %s, %v", typed.String(), err)
	}
}

// What Claude Code's terminal shows while it works is shown too: compacting
// and its end, a retry of the API, what a hook printed, the warning that
// little context is left, and the prompt it suggests next.
func TestClaudeCodesWorkingNoticesAreShown(t *testing.T) {
	told, typed := &chat.Host{}, &bytes.Buffer{}
	c := &Chat{to: told, stdin: typed, asks: map[string]request{}, shown: map[string]chat.Item{}, steps: map[string]chat.Item{}}
	c.read("s", []byte(`{"type":"system","subtype":"status","status":"compacting"}`))
	c.read("s", []byte(`{"type":"system","subtype":"compact_boundary","compact_metadata":{"trigger":"auto","pre_tokens":180000,"post_tokens":12000}}`))
	c.read("s", []byte(`{"type":"system","subtype":"api_retry","attempt":1,"max_retries":10,"retry_delay_ms":2000,"error_status":529,"error":"overloaded"}`))
	c.read("s", []byte(`{"type":"system","subtype":"api_retry","attempt":2,"max_retries":10,"retry_delay_ms":4000,"error_status":529,"error":"overloaded"}`))
	c.read("s", []byte(`{"type":"system","subtype":"hook_response","hook_id":"h1","hook_name":"SessionStart:startup","hook_event":"SessionStart","output":"","stdout":"","stderr":"","outcome":"success"}`))
	c.read("s", []byte(`{"type":"system","subtype":"hook_response","hook_id":"h2","hook_name":"PreToolUse:Bash","hook_event":"PreToolUse","output":"","stdout":"","stderr":"lint failed","exit_code":2,"outcome":"error"}`))
	var shown []string
	for _, item := range told.Snapshot().Items {
		shown = append(shown, item.Text)
	}
	want := []string{"Conversation compacted automatically (180k → 12k tokens)", "API error (529), retrying in 4s (attempt 2/10)", "PreToolUse:Bash hook failed (exit code 2): lint failed"}
	if !slices.Equal(shown, want) {
		t.Errorf("shown %q\nwant %q", shown, want)
	}
	c.leftAfter(json.RawMessage(`{"percentage":86,"maxTokens":200000}`), true)
	c.read("s", []byte(`{"type":"prompt_suggestion","suggestion":"Run the tests"}`))
	if around := told.Snapshot().Around; around == nil || around.Meter != "Context left until auto-compact: 14%" || around.Suggestion != "Run the tests" {
		t.Errorf("around the box: %+v", around)
	}
	c.leftAfter(json.RawMessage(`{"percentage":40,"totalTokens":80000,"maxTokens":200000,"categories":[{"name":"System prompt","kind":"used","tokens":3000},{"name":"System tools (deferred)","kind":"deferred","tokens":17000},{"name":"Memory files","kind":"used","tokens":0},{"name":"Messages","kind":"used","tokens":77000},{"name":"Autocompact buffer","kind":"buffer","tokens":33000},{"name":"Free space","kind":"free","tokens":87000}]}`), true)
	if err := c.Send("go on"); err != nil {
		t.Fatal(err)
	}
	if around := told.Snapshot().Around; around.Meter != "60% context left" || !reflect.DeepEqual(around.Context, &chat.Context{Left: 60, Used: 80000, Size: 200000, Held: 33000, Parts: []chat.ContextPart{{Name: "System prompt", Tokens: 3000}, {Name: "Messages", Tokens: 77000}}}) || around.Suggestion != "" {
		t.Errorf("with room left and a message sent, around the box: %+v", around)
	}
}

type keptRecord struct {
	menuRecord
	kept []chat.Settings
}

func (r *keptRecord) Settings(s chat.Settings) { r.kept = append(r.kept, s) }

// A session is started again as Claude Code last confirmed it, in the words
// its command line takes, whatever it was started with.
func TestASessionIsKeptAsClaudeCodeConfirmsIt(t *testing.T) {
	started := func(l Launch) (*Chat, *keptRecord) {
		told := &keptRecord{}
		return &Chat{to: told, stdin: &bytes.Buffer{}, Launch: l, asks: map[string]request{}, shown: map[string]chat.Item{},
			kept: chat.Settings{Mode: l.Mode, Model: l.Model, Effort: l.Effort}, skips: Open(l.Mode)}, told
	}
	says := func(c *Chat, mode string) {
		c.read("s", []byte(`{"type":"system","subtype":"status","status":null,"permissionMode":"`+mode+`"}`))
	}
	last := func(told *keptRecord) chat.Settings {
		if len(told.kept) == 0 {
			return chat.Settings{}
		}
		return told.kept[len(told.kept)-1]
	}

	c, told := started(Launch{Mode: skipping, Model: "claude-haiku-5-5", Effort: "low"})
	says(c, skipping)
	if err := c.SetMode("default"); err != nil {
		t.Fatal(err)
	}
	if got := last(told).Mode; got != skipping {
		t.Errorf("before Claude Code confirmed the change the session was kept in %q", got)
	}
	says(c, "default")
	if got := last(told); got != (chat.Settings{Mode: "manual", Model: "claude-haiku-5-5", Effort: "low"}) {
		t.Errorf("after the change to Manual it is kept as %+v", got)
	}
	// Every mode kept is one a session can be started in.
	for _, mode := range []string{"plan", "acceptEdits", "auto", "dontAsk", "a mode of tomorrow"} {
		says(c, mode)
		if _, err := (Launch{Executable: "/bin/claude", Settings: "/s.json", Mode: last(told).Mode}).ChatArgv(); err != nil {
			t.Errorf("%s is kept as %q: %v", mode, last(told).Mode, err)
		}
	}
	if got := last(told).Mode; got != "manual" {
		t.Errorf("a mode Relay does not know is kept as %q, want the one that asks", got)
	}

	// The model is kept by its exact ID, and the person's own default as none.
	c.settings.resolved = map[string]string{"default": "claude-opus-5-5", "opus": "claude-opus-5-5[1m]"}
	c.pickers = map[string][]chat.Choice{"model": choices("opus"), "effort": choices("max")}
	for _, one := range []struct{ command, args, model, effort string }{
		{"model", "opus", "claude-opus-5-5[1m]", "low"},
		{"effort", "max", "claude-opus-5-5[1m]", "max"},
		{"model", "claude-fable-5-2", "claude-fable-5-2", "max"},
		{"model", "default", "", "max"},
		{"effort", "auto", "", ""},
	} {
		c.localCommand("l", localCommand{Command: one.command, Args: one.args, Form: "note"})
		if got := last(told); got.Model != one.model || got.Effort != one.effort {
			t.Errorf("after /%s %s it is kept as %+v", one.command, one.args, got)
		}
	}

	// A mode that skips checks is kept only once the person picked it.
	c, told = started(Launch{Mode: "plan"})
	says(c, skipping)
	if got := last(told).Mode; got != "plan" {
		t.Errorf("a mode that skips checks, picked by nobody, is kept as %q", got)
	}
	says(c, "plan")
	if err := c.SetMode(skipping); err != nil {
		t.Fatal(err)
	}
	says(c, skipping)
	if got := last(told).Mode; got != skipping {
		t.Errorf("the mode the person picked is kept as %q", got)
	}
	// Saying yes to a plan in that mode's words is a pick too.
	c, told = started(Launch{Mode: "plan"})
	says(c, "plan")
	c.asks["ask"] = request{id: "r", tool: "ExitPlanMode", input: json.RawMessage(`{}`), rules: []json.RawMessage{json.RawMessage(`{"type":"setMode","mode":"bypassPermissions","destination":"session"}`)}}
	if err := c.Answer(chat.Command{Ask: "ask", Option: optionAlways + ":0"}); err != nil {
		t.Fatal(err)
	}
	says(c, skipping)
	if got := last(told).Mode; got != skipping {
		t.Errorf("the mode picked with the plan is kept as %q", got)
	}

	// An unattended session runs in auto mode and stays kept as it was started.
	c, told = started(Launch{Mode: "plan", Unattended: true})
	says(c, "auto")
	if got := last(told).Mode; got != "plan" {
		t.Errorf("an unattended session is kept in %q", got)
	}
}

func TestLiveModeTransitions(t *testing.T) {
	c := &Chat{Dir: t.TempDir(), to: &modeRecord{}, Launch: Launch{Mode: "manual"}, asks: map[string]request{}, shown: map[string]chat.Item{}}
	out := &bytes.Buffer{}
	c.stdin = out
	c.moded("default")
	change := func(mode string) string {
		t.Helper()
		if err := c.SetMode(mode); err != nil {
			t.Fatal(err)
		}
		var req struct {
			ID string `json:"request_id"`
		}
		if err := json.Unmarshal(out.Bytes(), &req); err != nil {
			t.Fatal(err)
		}
		out.Reset()
		return req.ID
	}
	reply := func(id, mode string) {
		c.read("s", []byte(`{"type":"control_response","response":{"request_id":"`+id+`","subtype":"success","response":{"mode":"`+mode+`"}}}`))
	}
	c.read("s", []byte(`{"type":"control_request","request_id":"edit","request":{"subtype":"can_use_tool","tool_name":"Edit","input":{"file_path":"a"},"permission_suggestions":[{"type":"setMode","mode":"acceptEdits","destination":"session"}]}}`))
	c.read("s", []byte(`{"type":"control_request","request_id":"cmd","request":{"subtype":"can_use_tool","tool_name":"Bash","input":{"command":"ls"}}}`))
	reply(change("acceptEdits"), "acceptEdits")
	if len(c.asks) != 1 || c.asks["ask:cmd"].id != "cmd" || !strings.Contains(out.String(), `"request_id":"edit"`) {
		t.Error("approved the wrong requests", out.String())
	}
	out.Reset()
	old, latest := change(skipping), change("plan")
	reply(latest, "plan")
	reply(old, skipping)
	if c.mode != "plan" || out.Len() != 0 {
		t.Error("late reply replaced the latest mode", c.mode)
	}
	c.read("s", []byte(`{"type":"control_request","request_id":"protected","request":{"subtype":"can_use_tool","tool_name":"Bash","decision_reason_type":"rule","input":{"command":"ls"}}}`))
	reply(change("dontAsk"), "dontAsk")
	if !strings.Contains(out.String(), `"behavior":"deny"`) || len(c.asks) != 1 || c.asks["ask:protected"].id != "protected" {
		t.Error("Don't ask did not deny just the ordinary command", out.String())
	}
	out.Reset()
	for _, mode := range []string{"default", "auto", "plan", "acceptEdits", skipping, "default"} {
		reply(change(mode), mode)
		if c.mode != mode || out.Len() != 0 || len(c.asks) != 1 {
			t.Errorf("wanted %s with the protected request intact, got %s, %s", mode, c.mode, out)
		}
	}
}

func TestOnlyWorkspaceEditsAreCovered(t *testing.T) {
	dir, other := t.TempDir(), t.TempDir()
	if err := os.Symlink(other, filepath.Join(dir, "outside")); err != nil {
		t.Fatal(err)
	}
	if !workspaceEdit(dir, filepath.Join(dir, "file")) {
		t.Fatal("expected a new workspace file")
	}
	for _, name := range []string{"", "../outside", filepath.Join(other, "file"), "outside", "outside/file"} {
		if workspaceEdit(dir, name) {
			t.Errorf("unexpectedly covered %q", name)
		}
	}
}
