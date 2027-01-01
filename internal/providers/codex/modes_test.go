package codex

import (
	"bytes"
	"encoding/json"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/AMohamed0/relay/internal/chat"
)

func rows(m *chat.Modes) []string {
	var out []string
	for _, one := range m.Options {
		out = append(out, one.Label)
	}
	return out
}

// Codex's /permissions list has four rows. The person's pick is sent as the
// permission profile, the approval policy and the reviewer Codex's own
// terminal sends for that row, and the window shows what Codex reports.
func TestPermissionsFollowWhatThePersonPicksAndCodexReports(t *testing.T) {
	c, rec, wrote := midway(threadEdit)
	c.read([]byte(`{"method":"thread/settings/updated","params":{"threadId":"` + threadEdit + `","threadSettings":{"model":"gpt-6-luna","sandboxPolicy":{"type":"workspaceWrite"},"approvalPolicy":"on-request","approvalsReviewer":"user","collaborationMode":{"mode":"default"}}}}`))
	told := rec.Snapshot().Modes
	if told == nil || told.Current != "workspace-write" || told.Title != "Update Model Permissions" || !slices.Equal(rows(told), []string{"Ask for approval", "Full Access", "Read Only"}) {
		t.Fatalf("the window was told %+v", told)
	}
	sent(wrote)

	for _, pick := range []struct{ id, want string }{
		{"read-only", `"approvalPolicy":"on-request","approvalsReviewer":"user","permissions":":read-only"`},
		{"danger-full-access", `"approvalPolicy":"never","approvalsReviewer":"user","permissions":":danger-full-access"`},
	} {
		if err := c.SetMode(pick.id); err != nil {
			t.Fatal(err)
		}
		lines := sent(wrote)
		if len(lines) != 1 || !strings.Contains(lines[0], `"method":"thread/settings/update"`) || !strings.Contains(lines[0], pick.want) {
			t.Errorf("%s wrote %q, want %s", pick.id, lines, pick.want)
		}
	}
	// What Codex says it runs with is what is shown.
	c.read([]byte(`{"method":"thread/settings/updated","params":{"threadId":"` + threadEdit + `","threadSettings":{"model":"gpt-6-luna","sandboxPolicy":{"type":"dangerFullAccess"},"approvalPolicy":"never","approvalsReviewer":"user","collaborationMode":{"mode":"plan"}}}}`))
	told = rec.Snapshot().Modes
	if told.Current != "danger-full-access" || told.At != "plan" || told.AtLabel != "Plan mode" {
		t.Errorf("after Codex's report the window was told %+v, want full access in plan mode", told)
	}
	full := told.Options[slices.Index(rows(told), "Full Access")]
	if !full.Open || full.Confirm == nil || full.Confirm.Title != "Enable full access?" || full.Confirm.Accept != "Yes, continue anyway" {
		t.Errorf("full access is offered as %+v, want Codex's own warning", full)
	}
	if err := c.SetMode("host"); err == nil || wrote.Len() != 0 {
		t.Errorf("an unknown row was asked for: %v, wrote %q", err, wrote.String())
	}
}

// "Approve for me" needs Codex to review approvals itself. It is offered
// only when Codex says it can.
func TestApproveForMeIsOfferedOnlyWhenCodexCanReview(t *testing.T) {
	c, rec, wrote := midway(threadEdit)
	c.permission = "workspace-write"
	if err := c.SetMode("auto-review"); err == nil || wrote.Len() != 0 {
		t.Fatalf("the row was taken before Codex said it can review: %v", err)
	}
	c.reviewing()
	lines := sent(wrote)
	if len(lines) != 1 || !strings.Contains(lines[0], `"id":1048577,"method":"experimentalFeature/list"`) {
		t.Fatalf("looked up %q", lines)
	}
	c.read([]byte(`{"id":1048577,"result":{"data":[{"name":"guardian_approval","enabled":true}]}}`))
	if told := rec.Snapshot().Modes; told == nil || !slices.Contains(rows(told), "Approve for me") {
		t.Fatalf("the window was told %+v, want the row", told)
	}
	if err := c.SetMode("auto-review"); err != nil || !strings.Contains(wrote.String(), `"approvalsReviewer":"auto_review","permissions":":workspace"`) {
		t.Errorf("picking it: %v, wrote %q", err, wrote.String())
	}
}

// Shift+Tab in Codex's terminal steps between its default mode and plan
// mode. It changes no permission.
func TestSteppingToPlanModeChangesNoPermission(t *testing.T) {
	c, _, wrote := midway(threadEdit)
	c.commands.model = "gpt-6-luna"
	if err := c.SetMode("plan"); err != nil {
		t.Fatal(err)
	}
	line := wrote.String()
	if !strings.Contains(line, `"collaborationMode":{"mode":"plan"`) || strings.Contains(line, "permissions") || strings.Contains(line, "approvalPolicy") {
		t.Errorf("wrote %q, want only the collaboration mode", line)
	}
}

// A thread in full access is opened with the approval policy that goes with
// it in Codex's own list. Every other sandbox asks on request.
func TestAThreadIsOpenedWithItsSandboxesOwnApprovalPolicy(t *testing.T) {
	for sandbox, want := range map[string]string{"read-only": "on-request", "workspace-write": "on-request", "danger-full-access": "never"} {
		c, _, wrote := driver(Launch{Sandbox: sandbox})
		c.open()
		if line := wrote.String(); !strings.Contains(line, `"approvalPolicy":"`+want+`"`) || !strings.Contains(line, `"sandbox":"`+sandbox+`"`) {
			t.Errorf("%s: wrote %q, want approval %s", sandbox, line, want)
		}
	}
}

// A command the person typed after "!" goes to Codex's own request for it.
func TestAShellCommandGoesToCodexsOwnRequest(t *testing.T) {
	c, _, wrote := midway(threadEdit)
	if err := c.Shell("  "); err == nil || wrote.Len() != 0 {
		t.Fatalf("an empty command was sent: %v", err)
	}
	if err := c.Shell("git status | head -3"); err != nil {
		t.Fatal(err)
	}
	if line := wrote.String(); !strings.Contains(line, `"method":"thread/shellCommand","params":{"command":"git status | head -3","threadId":"`+threadEdit+`"}`) {
		t.Errorf("wrote %q", line)
	}
}

// The context meter reads as in Codex's terminal: the share left of what
// the conversation can use, which leaves out what Codex counts as used
// before the conversation starts, or the tokens used when the window's
// size is not known.
func TestTheContextMeterReadsAsInCodexsTerminal(t *testing.T) {
	for _, one := range []struct {
		used, window int64
		want         string
	}{
		{0, 272000, "100% context left"},
		{12000, 272000, "100% context left"},
		{142000, 272000, "50% context left"},
		{272000, 272000, "0% context left"},
		{400000, 272000, "0% context left"},
		{0, 0, "100% context left"},
		{1234, 0, "1.2K used"},
		{172400, 0, "172K used"},
	} {
		var u tokenUsage
		u.Last.TotalTokens, u.ModelContextWindow = one.used, one.window
		if got := u.meter(); got != one.want {
			t.Errorf("%d of %d reads %q, want %q", one.used, one.window, got, one.want)
		}
	}
}

// Around its box Codex's terminal shows its placeholder, the model with its
// reasoning level, the folder with the home folder as ~, and its key hints.
func TestWhatCodexShowsAroundItsBox(t *testing.T) {
	c, rec, _ := midway(threadEdit)
	c.Home, c.root = "/Users/sam", "/Users/sam/project"
	c.commands.model, c.commands.effort = "gpt-6-luna", "low"
	c.read([]byte(`{"method":"thread/tokenUsage/updated","params":{"threadId":"` + threadEdit + `","turnId":"t","tokenUsage":{"total":{"totalTokens":90000},"last":{"totalTokens":77000},"modelContextWindow":272000}}}`))
	around := rec.Snapshot().Around
	if around == nil || around.Placeholder != "Ask Codex to do anything" || !slices.Equal(around.Items, []string{"gpt-6-luna low", "~/project"}) ||
		around.Meter != "75% context left" || around.Context == nil || around.Context.Left != 75 || around.Context.Size != 272000 || around.Empty != "? for shortcuts" || around.Drafting != "tab to queue message" || around.Working != "esc to interrupt" {
		t.Errorf("around the box: %+v", around)
	}
}

// What fills the context is Codex's count of its last request. After a
// compaction Codex tells the whole alone, and no parts are made up for it.
func TestWhatFillsCodexsContext(t *testing.T) {
	last := tokenCount{TotalTokens: 77000, InputTokens: 75100, CachedInputTokens: 68200, OutputTokens: 1900, ReasoningOutputTokens: 1100}
	parts := []chat.ContextPart{{Name: "Reused from cache", Tokens: 68200}, {Name: "New in last request", Tokens: 6900}, {Name: "Thinking", Tokens: 1100}, {Name: "Reply", Tokens: 800}}
	const note = "Codex leaves its first 12K out of the percentage."
	for name, one := range map[string]struct {
		usage tokenUsage
		want  *chat.Context
	}{
		"nothing counted yet": {tokenUsage{ModelContextWindow: 272000}, nil},
		"a request":           {tokenUsage{Last: last, ModelContextWindow: 272000}, &chat.Context{Left: 75, Used: 77000, Size: 272000, Parts: parts, Note: note}},
		"no window size":      {tokenUsage{Last: last}, &chat.Context{Used: 77000, Parts: parts}},
		"after a compaction":  {tokenUsage{Last: tokenCount{TotalTokens: 20000}, ModelContextWindow: 272000}, &chat.Context{Left: 97, Used: 20000, Size: 272000, Note: note}},
	} {
		if got := one.usage.context(); !reflect.DeepEqual(got, one.want) {
			t.Errorf("%s: %+v, want %+v", name, got, one.want)
		}
	}
}

// Codex's own threads for a folder are listed by the name they were given,
// or else by how they began.
func TestCodexsOwnThreadsForAFolderAreListed(t *testing.T) {
	got, err := parseThreads([]byte(`{"data":[
	{"id":"01900000-0000-7000-8000-000000000001","name":"Implement the brief","preview":"Read the brief and","cwd":"/Users/sam/project","updatedAt":1797334388},
	{"id":"01900000-0000-7000-8000-000000000002","name":null,"preview":"Check whether the reconnect\ntest covers two windows","cwd":"/Users/sam/project","updatedAt":1797255554},
	{"id":"01900000-0000-7000-8000-000000000003","name":"Elsewhere","preview":"x","cwd":"/Users/sam/other","updatedAt":1797334999}],"nextCursor":null}`), "/Users/sam/project")
	if err != nil || len(got) != 2 || got[0] != (chat.Earlier{ID: "01900000-0000-7000-8000-000000000001", Title: "Implement the brief", UpdatedMs: 1797334388000}) || got[1].Title != "Check whether the reconnect test covers two windows" {
		t.Errorf("listed %+v, %v", got, err)
	}
}

// What waits in Codex's queue is read from Codex whenever it says the queue
// changed, and shown under the heading its terminal gives it. A message
// taken back is deleted from Codex's own queue.
func TestTheQueueIsShownAndAMessageCanBeTakenBack(t *testing.T) {
	c, rec, wrote := midway(threadEdit)
	say(c, "thread/queue/changed", `{"threadId":"`+threadEdit+`"}`)
	if got := sent(wrote); len(got) != 1 || !strings.Contains(got[0], `"id":1048577,"method":"thread/queue/list","params":{"threadId":"`+threadEdit+`"}`) {
		t.Fatalf("asked %v", got)
	}
	c.read([]byte(`{"id":1048577,"result":{"data":[
	{"id":"q-1","clientUserMessageId":"m1","input":[{"type":"text","text":"Then show the day\nfor far limits","text_elements":[]},{"type":"mention","name":"README.md","path":"/Users/sam/project/README.md"}]},
	{"id":"q-2","clientUserMessageId":"m2","input":[{"type":"image","url":"data:image/png;base64,AAAA"}]}],"nextCursor":null}}`))
	around := rec.Snapshot().Around
	if around == nil || around.QueueTitle != "Queued follow-up inputs" || !slices.Equal(around.Queue, []chat.Queued{{ID: "q-1", Text: "Then show the day for far limits [README.md]"}, {ID: "q-2", Text: "[image]"}}) {
		t.Fatalf("the queue shown: %+v", around)
	}
	if _, err := c.Unqueue("q-9"); err == nil || wrote.Len() != 0 {
		t.Errorf("a message that is not waiting was taken back: %v", err)
	}
	// Another program queued it, so its text is what Codex holds of it.
	back, err := c.Unqueue("q-1")
	if err != nil || back.Text != "Then show the day\nfor far limits\n[README.md]" || !strings.Contains(wrote.String(), `"method":"thread/queue/delete","params":{"queuedSubmissionId":"q-1","threadId":"`+threadEdit+`"}`) {
		t.Errorf("taking back: %+v, %v, wrote %q", back, err, wrote.String())
	}
}

// A message is shown in the queue cut to one line. Taken back, it is all
// there: every line of its text and what was attached to it.
func TestAMessageTakenBackIsWholeWithItsAttachments(t *testing.T) {
	c, rec, _ := midway(threadEdit)
	c.enter("turn42")
	draft := chat.Draft{
		Text:        strings.Repeat("Rename the store and update every caller. ", 8) + "\n\nThen run the tests.",
		Attachments: []chat.Attachment{{Kind: "image", Name: "shot.png", MediaType: "image/png", Data: "iVBORw0KGgo="}},
	}
	wire, err := submitDraft(t, c, draft, `"result":{"queuedSubmission":{"id":"q-1"}}`)
	var m struct {
		Params struct {
			Client string `json:"clientUserMessageId"`
			Input  json.RawMessage
		}
	}
	if err != nil || json.Unmarshal([]byte(wire), &m) != nil || m.Params.Client == "" {
		t.Fatalf("queued %s, %v", wire, err)
	}
	c.stdin = &bytes.Buffer{}
	// Codex lists its queue each time it changes.
	for i := 1; i <= 2; i++ {
		say(c, "thread/queue/changed", `{"threadId":"`+threadEdit+`"}`)
		c.read([]byte(`{"id":` + strconv.Itoa(asides+i) + `,"result":{"data":[{"id":"q-1","clientUserMessageId":"` + m.Params.Client + `","input":` + string(m.Params.Input) + `}],"nextCursor":null}}`))
	}
	if around := rec.Snapshot().Around; around == nil || len(around.Queue) != 1 || !strings.HasSuffix(around.Queue[0].Text, "…") {
		t.Fatalf("the queue shown: %+v", around)
	}
	if back, err := c.Unqueue("q-1"); err != nil || back.Text != draft.Text || !slices.Equal(back.Attachments, draft.Attachments) {
		t.Errorf("taken back: %+v, %v", back, err)
	}
}

// A fork asks Codex for a copy of the thread, which Codex answers with.
func TestAForkAsksCodexForACopyOfTheThread(t *testing.T) {
	c, _, wrote := driver(Launch{Sandbox: "read-only", Resume: threadEdit, Fork: true})
	c.open()
	if line := wrote.String(); !strings.Contains(line, `"method":"thread/fork"`) || !strings.Contains(line, `"threadId":"`+threadEdit+`"`) {
		t.Errorf("wrote %q", line)
	}
}

// Going back takes the thread back to before the turn the message began,
// with Codex's own request, and cuts the conversation once Codex has.
func TestGoingBackRevertsTheThreadToBeforeTheMessagesTurn(t *testing.T) {
	c, rec, wrote := midway(threadEdit)
	say(c, "item/completed", `{"threadId":"`+threadEdit+`","turnId":"turn-7","item":{"type":"userMessage","id":"u7","content":[{"type":"text","text":"Fix the parser"}]}}`)
	sent(wrote)
	if err := c.Rewind("user:u7", chat.RewindCode); err == nil || wrote.Len() != 0 {
		t.Errorf("Codex was asked to restore files: %v", err)
	}
	if err := c.Rewind("user:u7", chat.RewindConversation); err != nil {
		t.Fatal(err)
	}
	if got := sent(wrote); len(got) != 1 || !strings.Contains(got[0], `"method":"thread/revert","params":{"beforeTurnId":"turn-7","threadId":"`+threadEdit+`"}`) {
		t.Fatalf("asked %v", got)
	}
	if len(rec.Snapshot().Items) != 1 {
		t.Fatal("the conversation was cut before Codex went back")
	}
	c.read([]byte(`{"id":1,"result":{"thread":{"id":"` + threadEdit + `"}}}`))
	if items := rec.Snapshot().Items; len(items) != 0 {
		t.Errorf("after going back the conversation is %+v", items)
	}
}

// Codex goes back by whole turns. A message steered into one is refused, so
// that Codex never forgets more than the conversation stops showing.
func TestGoingBackToASteeredMessageIsRefused(t *testing.T) {
	c, rec, wrote := midway(threadEdit)
	said := func(id, turn, text string) {
		say(c, "item/completed", `{"threadId":"`+threadEdit+`","turnId":"`+turn+`","item":{"type":"userMessage","id":"`+id+`","content":[{"type":"text","text":"`+text+`"}]}}`)
	}
	said("u7", "turn-7", "Fix the parser")
	said("u8", "turn-7", "Also add a test")
	said("u9", "turn-9", "Now the docs")
	if err := c.Rewind("user:u8", chat.RewindConversation); err == nil || wrote.Len() != 0 || len(rec.Snapshot().Items) != 3 {
		t.Errorf("went back to the middle of a turn: %v, wrote %q", err, wrote.String())
	}
	for item, turn := range map[string]string{"user:u7": "turn-7", "user:u9": "turn-9"} {
		if err := c.Rewind(item, chat.RewindConversation); err != nil {
			t.Fatal(err)
		}
		if got := sent(wrote); len(got) != 1 || !strings.Contains(got[0], `"beforeTurnId":"`+turn+`"`) {
			t.Errorf("going back to %s asked %v", item, got)
		}
	}
}

// Codex's warnings are kept and shown by /warnings, as its terminal keeps them.
func TestWarningsAreKeptForTheWarningsCommand(t *testing.T) {
	c, rec, _ := midway(threadEdit)
	c.commands.skillsReady = true
	say(c, "configWarning", `{"summary":"Unknown key tui.foo","details":"in ~/.codex/config.toml"}`)
	say(c, "warning", `{"threadId":"other","message":"not this thread"}`)
	say(c, "warning", `{"threadId":"`+threadEdit+`","message":"Model fell back to gpt-6-luna"}`)
	if err := c.Slash("warnings", ""); err != nil {
		t.Fatal(err)
	}
	items := rec.Snapshot().Items
	card := items[len(items)-1].Card
	if card == nil || card.Lead != "2 warnings" || !reflect.DeepEqual(card.Sections[0].Rows[0], chat.Row{Label: "Config", Value: "Unknown key tui.foo", Note: "in ~/.codex/config.toml", Warn: true}) || card.Sections[0].Rows[1].Value != "Model fell back to gpt-6-luna" {
		t.Errorf("warnings: %+v", card)
	}
}

// A form an MCP server asks for through Codex is asked as questions and
// answered in the form the server takes. A link is shown with its message.
func TestAnMCPServersFormIsAskedThroughCodex(t *testing.T) {
	c, rec, wrote := midway(threadEdit)
	c.read([]byte(`{"method":"mcpServer/elicitation/request","id":20,"params":{"threadId":"` + threadEdit + `","turnId":"t","serverName":"tickets","mode":"form","_meta":null,"message":"Which queue?",
	"requestedSchema":{"type":"object","properties":{"queue":{"type":"string","enum":["triage","backlog"]}},"required":["queue"]}}}`))
	if ask := rec.item("ask:20").Ask; ask == nil || ask.Title != "Has a question from tickets" || len(ask.Questions) != 1 {
		t.Fatalf("the form is asked as %+v", ask)
	}
	if err := c.Answer(chat.Command{Ask: "ask:20", Answers: map[string][]string{"queue": {"backlog"}}}); err != nil {
		t.Fatal(err)
	}
	same(t, "the answer", sent(wrote), []string{`{"id":20,"result":{"_meta":null,"action":"accept","content":{"queue":"backlog"}}}`})
	c.read([]byte(`{"method":"mcpServer/elicitation/request","id":21,"params":{"threadId":"` + threadEdit + `","turnId":"t","serverName":"tickets","mode":"url","_meta":null,"message":"Sign in","url":"https://example.com/auth","elicitationId":"e"}}`))
	if err := c.Answer(chat.Command{Ask: "ask:21", Option: "decline"}); err != nil {
		t.Fatal(err)
	}
	same(t, "the answer to the link", sent(wrote), []string{`{"id":21,"result":{"_meta":null,"action":"decline","content":null}}`})
	c.read([]byte(`{"method":"mcpServer/elicitation/request","id":22,"params":{"threadId":"` + threadEdit + `","turnId":"t","serverName":"tickets","mode":"openai/userVerification","_meta":null,"title":"x","description":"y","challenge":"z"}}`))
	if got := sent(wrote); len(got) != 1 || !strings.Contains(got[0], `"id":22,"error"`) {
		t.Errorf("a request Relay cannot show was answered %v", got)
	}
}

// Codex asks before it runs a tool of an MCP server with a form that has no
// fields. It is shown with what the tool would be given and the answers
// Codex offers for it, and nothing is answered until the person picks one.
func TestAnMCPToolIsAskedForWithTheAnswersCodexOffers(t *testing.T) {
	request := func(persist string) string {
		return `{"method":"mcpServer/elicitation/request","id":40,"params":{"threadId":"` + threadEdit + `","turnId":"t","serverName":"tickets","mode":"form",
		"_meta":{"codex_approval_kind":"mcp_tool_call",` + persist + `"tool_name":"close_ticket","tool_params":{"note":"Fixed","id":7}},
		"message":"Allow the tickets MCP server to run tool \"close_ticket\"?","requestedSchema":{"type":"object","properties":{}}}}`
	}
	for _, one := range []struct {
		persist, option, want string
		labels                []string
	}{
		{`"persist":["session","always"],`, "allow", `{"action":"accept","content":null,"_meta":null}`, []string{"Allow", "Allow for this session", "Always allow", "Cancel"}},
		{`"persist":["session","always"],`, "always", `{"action":"accept","content":null,"_meta":{"persist":"session"}}`, []string{"Allow", "Allow for this session", "Always allow", "Cancel"}},
		{`"persist":"always",`, "saved", `{"action":"accept","content":null,"_meta":{"persist":"always"}}`, []string{"Allow", "Always allow", "Cancel"}},
		{``, "cancel", `{"action":"cancel","content":null,"_meta":{"codex_approval_cancellation_reason":"user"}}`, []string{"Allow", "Cancel"}},
	} {
		c, rec, wrote := midway(threadEdit)
		c.read([]byte(request(one.persist)))
		if got := sent(wrote); len(got) != 0 {
			t.Fatalf("answered %v before the person did", got)
		}
		ask := rec.item("ask:40").Ask
		if ask == nil || ask.Kind != chat.AskPermission || ask.Title != "Asks before using tickets" || ask.Detail != "tickets: close_ticket" ||
			ask.Note != "id: 7\nnote: Fixed" || ask.Prompt != `Allow the tickets MCP server to run tool "close_ticket"?` {
			t.Fatalf("asked as %+v", ask)
		}
		var labels []string
		for _, o := range ask.Options {
			labels = append(labels, o.Label)
		}
		same(t, "the answers", labels, one.labels)
		c.approvePending()
		if err := c.Answer(chat.Command{Ask: "ask:40", Option: "accept"}); err == nil || wrote.Len() != 0 {
			t.Errorf("an answer nobody gave was sent: %q", wrote.String())
		}
		if err := c.Answer(chat.Command{Ask: "ask:40", Option: one.option}); err != nil {
			t.Fatal(err)
		}
		same(t, "the reply", sent(wrote), []string{`{"id":40,"result":` + one.want + `}`})
	}
}

// /init sends the prompt Codex's own terminal sends, word for word.
func TestInitSendsCodexsOwnPrompt(t *testing.T) {
	c, _, wrote := midway(threadEdit)
	if err := c.Slash("init", ""); err != nil {
		t.Fatal(err)
	}
	var sent struct {
		Method string
		Params struct{ Input []struct{ Text string } }
	}
	if json.Unmarshal(wrote.Bytes(), &sent) != nil || sent.Method != "turn/start" || len(sent.Params.Input) != 1 ||
		!strings.HasPrefix(sent.Params.Input[0].Text, "Generate a file named AGENTS.md that serves as a contributor guide for this repository.") {
		t.Errorf("wrote %.300s", wrote.String())
	}
}

// Codex 0.180 changes the thread settings for subsequent turns. The turn
// already running can ask again after the person chose Full Access.
func TestFullAccessDuringATurn(t *testing.T) {
	c, rec, wrote := midway(threadEdit)
	rec.Driver = c
	c.read([]byte(`{"method":"turn/started","params":{"threadId":"` + threadEdit + `","turn":{"id":"t"}}}`))
	c.read([]byte(`{"method":"item/commandExecution/requestApproval","id":30,"params":{"threadId":"` + threadEdit + `","turnId":"t","itemId":"c1","command":"curl https://example.org"}}`))
	if rec.item("ask:30").Ask == nil {
		t.Fatal("missing initial prompt")
	}
	if err := rec.Do(chat.Command{Op: chat.OpMode, Name: fullAccess}); err != nil {
		t.Fatal(err)
	}
	var call struct{ ID int }
	if err := json.Unmarshal(wrote.Bytes(), &call); err != nil {
		t.Fatal(err)
	}
	wrote.Reset()
	c.read([]byte(`{"id":` + strconv.Itoa(call.ID) + `,"result":{}}`))
	same(t, "pending command", sent(wrote), []string{`{"id":30,"result":{"decision":"accept"}}`})
	if !rec.item("ask:30").Done {
		t.Fatal("pending prompt still open")
	}
	before := len(rec.reports)
	c.read([]byte(`{"method":"item/commandExecution/requestApproval","id":31,"params":{"threadId":"` + threadEdit + `","turnId":"t","itemId":"c2","command":"cp clip.mp4 ~/Downloads/","availableDecisions":["accept","acceptForSession","cancel"]}}`))
	same(t, "later command", sent(wrote), []string{`{"id":31,"result":{"decision":"accept"}}`})
	if rec.item("ask:31").Ask != nil || len(rec.reports) != before || len(c.asks) != 0 {
		t.Errorf("the second command prompted again: %v", rec.outline())
	}
	c.read([]byte(`{"method":"item/fileChange/requestApproval","id":32,"params":{"threadId":"` + threadEdit + `","turnId":"t","itemId":"edit"}}`))
	c.read([]byte(`{"method":"item/permissions/requestApproval","id":33,"params":{"threadId":"` + threadEdit + `","turnId":"t","itemId":"net","permissions":{"network":{"enabled":true}}}}`))
	same(t, "one edit and the requested turn permissions", sent(wrote), []string{
		`{"id":32,"result":{"decision":"accept"}}`,
		`{"id":33,"result":{"permissions":{"network":{"enabled":true}},"scope":"turn"}}`,
	})
}

// A thread setting on its own cannot answer a request. Only a confirmed
// choice for this turn, still in effect, can do so.
func TestFullAccessLeavesOtherRequestsForThePerson(t *testing.T) {
	const ok = `{"id":1,"result":{}}`
	const command = "item/commandExecution/requestApproval"
	for _, tc := range []struct {
		name, method, extra string
	}{
		{"no one-off decision", command, `,"availableDecisions":["acceptForSession","cancel"]`},
		{"terminal input", command, `,"kind":"writeStdin"`},
		{"session grant", "item/fileChange/requestApproval", `,"grantRoot":"/tmp"`},
		{"unknown permission", "item/permissions/requestApproval", `,"permissions":{"other":true}`},
		{"question", "item/tool/requestUserInput", `,"questions":[{"id":"q","question":"Which file?"}]`},
		{"MCP", "mcpServer/elicitation/request", `,"serverName":"tickets","mode":"url","message":"Sign in","url":"https://example.org","elicitationId":"e"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, rec, wrote := midway(threadEdit)
			c.enter("t")
			if err := c.SetMode(fullAccess); err != nil {
				t.Fatal(err)
			}
			wrote.Reset()
			c.read([]byte(ok))
			c.read([]byte(`{"id":40,"method":"` + tc.method + `","params":{"threadId":"` + threadEdit + `","turnId":"t","itemId":"step"` + tc.extra + `}}`))
			if wrote.Len() != 0 || rec.item("ask:40").Ask == nil || len(c.asks) != 1 {
				t.Fatalf("expected a prompt, wrote %q, shown %v", wrote.String(), rec.outline())
			}
		})
	}
}

func TestFullAccessRequiresTheCurrentConfirmedTurn(t *testing.T) {
	const ok = `{"id":1,"result":{}}`
	for _, name := range []string{"before confirmation", "refused", "reported only", "superseded", "switched back", "next turn", "helper", "write failed"} {
		t.Run(name, func(t *testing.T) {
			c, rec, wrote := midway(threadEdit)
			thread, turn := threadEdit, "t"
			c.enter(turn)
			switchMode := func(mode string) {
				t.Helper()
				if err := c.SetMode(mode); err != nil {
					t.Fatal(err)
				}
				wrote.Reset()
			}
			switchMode(fullAccess)
			switch name {
			case "before confirmation":
			case "refused":
				c.read([]byte(`{"id":1,"error":{"code":-1,"message":"refused"}}`))
			case "reported only":
				c.allowed(json.RawMessage(`{"sandboxPolicy":{"type":"dangerFullAccess"}}`))
			case "superseded":
				switchMode("read-only")
				c.read([]byte(ok))
			case "switched back":
				c.read([]byte(ok))
				switchMode("workspace-write")
			case "next turn":
				c.read([]byte(ok))
				c.read([]byte(`{"method":"turn/completed","params":{"threadId":"` + thread + `","turn":{"id":"t","status":"completed"}}}`))
				turn = "next"
				c.enter(turn)
			case "helper":
				c.read([]byte(ok))
				thread = threadHelper
			case "write failed":
				c.read([]byte(ok))
				c.stdin = nil
			}
			c.read([]byte(`{"id":40,"method":"item/commandExecution/requestApproval","params":{"threadId":"` + thread + `","turnId":"` + turn + `","itemId":"step","command":"pwd"}}`))
			if wrote.Len() != 0 || rec.item("ask:40").Ask == nil || len(c.asks) != 1 {
				t.Fatalf("expected a prompt, wrote %q, shown %v", wrote.String(), rec.outline())
			}
		})
	}
}

// A session is started again with what Codex last confirmed, under the names
// its launch takes, whatever it was started with.
func TestASessionIsKeptAsCodexConfirmsIt(t *testing.T) {
	says := func(c *Chat, model, effort, sandbox, reviewer string) {
		c.read([]byte(`{"method":"thread/settings/updated","params":{"threadId":"` + threadEdit + `","threadSettings":{"model":"` + model + `","effort":"` + effort + `","sandboxPolicy":{"type":"` + sandbox + `"},"approvalsReviewer":"` + reviewer + `","collaborationMode":{"mode":"default"}}}}`))
	}
	started := func(l Launch) (*Chat, *chat.Settings) {
		c, rec, _ := driver(l)
		kept := &chat.Settings{}
		rec.Keep = func(s chat.Settings) { *kept = s }
		c.thread, c.root, c.ready = threadEdit, c.Dir, true
		c.commands.model, c.commands.effort = "gpt-6-luna", "medium"
		return c, kept
	}
	c, kept := started(Launch{Sandbox: fullAccess})
	for _, one := range []struct {
		model, effort, sandbox, reviewer string
		want                             chat.Settings
	}{
		// A model and an effort the person left alone stay their own default.
		{"gpt-6-luna", "medium", "dangerFullAccess", "user", chat.Settings{Mode: fullAccess}},
		{"gpt-6-luna", "medium", "readOnly", "user", chat.Settings{Mode: "read-only"}},
		{"gpt-6-luna", "medium", "workspaceWrite", "auto_review", chat.Settings{Mode: "workspace-write"}},
		{"gpt-6.2-sol", "ultra", "workspaceWrite", "user", chat.Settings{Mode: "workspace-write", Model: "gpt-6.2-sol", Effort: "ultra"}},
		{"gpt-6.2-sol", "one of its own", "workspaceWrite", "user", chat.Settings{Mode: "workspace-write", Model: "gpt-6.2-sol"}},
	} {
		says(c, one.model, one.effort, one.sandbox, one.reviewer)
		if *kept != one.want {
			t.Errorf("in %s on %s at %s it is kept as %+v, want %+v", one.sandbox, one.model, one.effort, *kept, one.want)
		}
		if err := (Launch{Executable: "/bin/codex", Sandbox: kept.Mode, Model: kept.Model, Effort: kept.Effort}).Check(); err != nil {
			t.Errorf("%+v cannot be started again: %v", *kept, err)
		}
	}

	// Full access is kept only once the person picked it.
	c, kept = started(Launch{Sandbox: "read-only"})
	says(c, "gpt-6-luna", "medium", "dangerFullAccess", "user")
	if kept.Mode != "read-only" {
		t.Errorf("full access picked by nobody is kept as %q", kept.Mode)
	}
	if err := c.SetMode(fullAccess); err != nil {
		t.Fatal(err)
	}
	says(c, "gpt-6-luna", "medium", "dangerFullAccess", "user")
	if kept.Mode != fullAccess {
		t.Errorf("the full access the person picked is kept as %q", kept.Mode)
	}
}

// The thread setting alone only affects future turns. Exercise every
// direction through the same host operation as the permission menu.
func TestLiveModeTransitions(t *testing.T) {
	for _, from := range presets {
		for _, to := range presets {
			t.Run(from.ID+" to "+to.ID, func(t *testing.T) {
				c, rec, out := midway(threadEdit)
				rec.Driver = c
				c.permission, c.reviews = from.ID, true
				c.publishModes()
				c.enter("current")
				stop := !Open(to.ID) && from.sandbox != to.sandbox
				for _, m := range rec.Snapshot().Modes.Options {
					if m.ID == to.ID && (m.Confirm != nil) != (stop || Open(to.ID)) {
						t.Errorf("wrong confirmation for live switch: %+v", m)
					}
				}
				if err := rec.Do(chat.Command{Op: chat.OpMode, Name: to.ID}); err != nil {
					t.Fatal(err)
				}
				if !strings.Contains(out.String(), `"method":"thread/settings/update"`) {
					t.Fatal(out.String())
				}
				out.Reset()
				c.read([]byte(`{"id":1,"result":{}}`))
				switch {
				case stop:
					if !c.stopping || !strings.Contains(out.String(), `"method":"turn/interrupt"`) || !strings.Contains(out.String(), `"turnId":"current"`) {
						t.Errorf("old sandbox left running: %s", out)
					}
					c.read([]byte(`{"method":"turn/completed","params":{"threadId":"` + threadEdit + `","turn":{"id":"current","status":"interrupted"}}}`))
				case from.reviewer != to.reviewer:
					if !strings.Contains(out.String(), `"method":"turn/settings/update"`) || !strings.Contains(out.String(), `"approvalsReviewer":"`+to.reviewer+`"`) {
						t.Fatalf("reviewer unchanged: %s", out)
					}
					c.read([]byte(`{"id":2,"result":{"status":"applied"}}`))
				default:
					if out.Len() != 0 {
						t.Error(out.String())
					}
				}
				if rec.Snapshot().Modes.Current != to.ID {
					t.Errorf("mode did not change to %s", to.ID)
				}
			})
		}
	}
}

func TestLiveModeSwitchFailure(t *testing.T) {
	for _, target := range []string{"auto-review", "read-only"} {
		t.Run(target, func(t *testing.T) {
			c, rec, _ := midway(threadEdit)
			c.permission, c.reviews = "workspace-write", true
			c.enter("t")
			if err := c.SetMode(target); err != nil {
				t.Fatal(err)
			}
			c.read([]byte(`{"id":1,"result":{}}`))
			if target == "auto-review" {
				c.read([]byte(`{"id":2,"result":{"status":"targetUnavailable"}}`))
			} else {
				c.read([]byte(`{"id":2,"error":{"code":-1,"message":"refused"}}`))
			}
			if m := rec.Snapshot().Modes; c.stopping || m.Current != "workspace-write" || !strings.HasPrefix(m.AtLabel, "Next turn") {
				t.Fatalf("misreported active permissions: %+v", m)
			}
			c.read([]byte(`{"method":"turn/completed","params":{"threadId":"` + threadEdit + `","turn":{"id":"t","status":"completed"}}}`))
			if rec.Snapshot().Modes.Current != target {
				t.Error("wrong permissions after completion")
			}
		})
	}
}

func TestLiveModeDoesNotStopAnotherTurn(t *testing.T) {
	c, _, out := midway(threadEdit)
	c.permission = fullAccess
	c.enter("first")
	if err := c.SetMode("read-only"); err != nil {
		t.Fatal(err)
	}
	c.read([]byte(`{"method":"turn/completed","params":{"threadId":"` + threadEdit + `","turn":{"id":"first","status":"completed"}}}`))
	c.enter("second")
	out.Reset()
	c.read([]byte(`{"id":1,"result":{}}`))
	if c.stopping || out.Len() != 0 || c.turnPermission != fullAccess {
		t.Fatalf("late switch targeted another turn: %s", out)
	}
}

func TestLiveReviewerSwitchBack(t *testing.T) {
	c, rec, out := midway(threadEdit)
	c.permission, c.reviews = "workspace-write", true
	c.enter("t")
	if err := c.SetMode("auto-review"); err != nil {
		t.Fatal(err)
	}
	c.read([]byte(`{"id":1,"result":{}}`))
	if err := c.SetMode("workspace-write"); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	c.read([]byte(`{"id":3,"result":{}}`))
	c.read([]byte(`{"id":4,"result":{"status":"applied"}}`))
	c.read([]byte(`{"id":2,"result":{"status":"applied"}}`))
	if !strings.Contains(out.String(), `"approvalsReviewer":"user"`) || rec.Snapshot().Modes.Current != "workspace-write" {
		t.Fatalf("late reviewer change won: %s", out)
	}
}
