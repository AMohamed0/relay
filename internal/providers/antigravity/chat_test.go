package antigravity

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/AMohamed0/relay/internal/chat"
	"github.com/AMohamed0/relay/internal/events"
	"github.com/AMohamed0/relay/internal/models"
	"github.com/AMohamed0/relay/internal/usage"
)

// record is a conversation as a driver tells it, kept the way a host keeps one.
type record struct {
	order    []string
	items    map[string]chat.Item
	states   []string
	message  string
	reports  []events.Event
	commands []chat.SlashCommand
}

func (r *record) Commands(commands []chat.SlashCommand) { r.commands = commands }

func (r *record) Put(item chat.Item) {
	if r.items == nil {
		r.items = map[string]chat.Item{}
	}
	if _, known := r.items[item.ID]; !known {
		r.order = append(r.order, item.ID)
	}
	r.items[item.ID] = item
}
func (r *record) Append(id, text string) {
	item := r.items[id]
	item.Text += text
	r.items[id] = item
}
func (r *record) Output(id, text string) {
	item := r.items[id]
	tool := *item.Tool
	tool.Output += text
	item.Tool = &tool
	r.items[id] = item
}
func (r *record) Finish(id string) {
	item := r.items[id]
	item.Done = true
	r.items[id] = item
}
func (r *record) State(s chat.State) {
	word := s.Status
	if s.Kind != "" {
		word += ":" + s.Kind
	}
	r.message = s.Message
	if len(r.states) == 0 || r.states[len(r.states)-1] != word {
		r.states = append(r.states, word)
	}
}
func (r *record) Report(e events.Event) { r.reports = append(r.reports, e) }
func (r *record) Usage([]usage.Reading) {}
func (r *record) Models(models.List)    {}

// shown lists the conversation one line an item, in order.
func (r *record) shown() []string {
	var lines []string
	for _, id := range r.order {
		item := r.items[id]
		line := item.Kind + ": " + item.Text
		if item.Tool != nil {
			line = fmt.Sprintf("tool: %s %s [%s] %s", item.Tool.Verb, item.Tool.Title, item.Tool.Status, item.Tool.Output)
		}
		if item.Ask != nil {
			line = fmt.Sprintf("ask: %s %s -> %q", item.Ask.Title, item.Ask.Detail, item.Ask.Answer)
		}
		if !item.Done {
			line += " (unfinished)"
		}
		lines = append(lines, strings.TrimSpace(line))
	}
	return lines
}

func (r *record) kinds() []events.Kind {
	var kinds []events.Kind
	for _, e := range r.reports {
		kinds = append(kinds, e.Kind)
	}
	return kinds
}

// tools lists the steps of the conversation, in order.
func (r *record) tools() []chat.Tool {
	var tools []chat.Tool
	for _, id := range r.order {
		if tool := r.items[id].Tool; tool != nil {
			tools = append(tools, *tool)
		}
	}
	return tools
}

// conversation is the ID the recordings were given in place of their own.
const conversation = "5e5510a0-0000-4000-8000-000000000001"

// recording reads the lines agy wrote in one of the recordings.
func recording(t *testing.T, name string) [][]byte {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return bytes.SplitAfter(bytes.TrimSpace(raw), []byte("\n"))
}

// began is a driver that was just started with the given launch, and what
// it tells and writes.
func began(t *testing.T, launch Launch) (*Chat, *record, *bytes.Buffer) {
	t.Helper()
	told, typed := &record{}, &bytes.Buffer{}
	c := &Chat{Launch: launch, Dir: "/Users/sam/project", Now: func() time.Time { return time.UnixMilli(1_797_165_000_000) }}
	if err := c.start(told, typed); err != nil {
		t.Fatal(err)
	}
	return c, told, typed
}

// resting is a driver whose session is open and at rest. made is how many
// requests it made to get there, so its next one has the ID the recording
// answers.
func resting(t *testing.T, made int) (*Chat, *record, *bytes.Buffer) {
	t.Helper()
	c, told, typed := began(t, Launch{Mode: "accept-edits"})
	clear(c.calls)
	c.greeted, c.ready, c.session, c.last = true, true, conversation, made
	c.rest = chat.State{Status: chat.StatusIdle}
	typed.Reset()
	return c, told, typed
}

// play feeds lines of a recording to a driver. answer is called with each
// ask as it appears, as the person's click would be.
func play(t *testing.T, c *Chat, told *record, lines [][]byte, answer func(ask chat.Item)) {
	t.Helper()
	answered := map[string]bool{}
	for _, id := range told.order {
		answered[id] = true
	}
	for _, line := range lines {
		c.read(line)
		for _, id := range told.order {
			if item := told.items[id]; item.Ask != nil && !answered[id] && answer != nil {
				answered[id] = true
				answer(item)
			}
		}
	}
}

// written lists the lines a driver wrote to agy.
func written(typed *bytes.Buffer) []string {
	text := strings.TrimSpace(typed.String())
	if text == "" {
		return nil
	}
	return strings.Split(text, "\n")
}

func same[T comparable](t *testing.T, what string, got, want []T) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("%s:\n got %+q\nwant %+q", what, any(got), any(want))
	}
}

const (
	greeting = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":1,"clientCapabilities":{"fs":{"readTextFile":false,"writeTextFile":false},"terminal":false,"elicitation":{"form":{}}},"clientInfo":{"name":"relay","title":"Relay","version":"1"}}}`
	allowed  = `{"jsonrpc":"2.0","id":"1","result":{"outcome":{"outcome":"selected","optionId":"allow"}}}`
	refused  = `{"jsonrpc":"2.0","id":"1","result":{"outcome":{"outcome":"selected","optionId":"deny"}}}`
	stop     = `{"jsonrpc":"2.0","method":"session/cancel","params":{"sessionId":"` + conversation + `"}}`
)

// prompt is the request that sends agy a message.
func prompt(id int, text string) string {
	return fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"session/prompt","params":{"sessionId":"%s","prompt":[{"type":"text","text":"%s"}]}}`, id, conversation, text)
}

func TestASessionOpensWithTheModelThinkingLevelAndModeItWasLaunchedWith(t *testing.T) {
	c, told, typed := began(t, Launch{Mode: "accept-edits", Model: "gemini-4-hydrogen-low", Effort: "low"})
	play(t, c, told, recording(t, "start.ndjson"), nil)
	same(t, "what agy was asked", written(typed), []string{
		greeting,
		`{"jsonrpc":"2.0","id":2,"method":"session/new","params":{"cwd":"/Users/sam/project","mcpServers":[]}}`,
		`{"jsonrpc":"2.0","id":3,"method":"session/set_model","params":{"sessionId":"` + conversation + `","modelId":"gemini-4-hydrogen-low"}}`,
		`{"jsonrpc":"2.0","id":4,"method":"session/set_config_option","params":{"sessionId":"` + conversation + `","configId":"thought_level","value":"low"}}`,
		`{"jsonrpc":"2.0","id":5,"method":"session/set_config_option","params":{"sessionId":"` + conversation + `","configId":"mode","value":"accept-edits"}}`,
	})
	if c.broken != nil {
		t.Fatal(c.broken)
	}
	same(t, "states", told.states, []string{"idle"})
	same(t, "reports", told.kinds(), []events.Kind{events.SessionStarted})
	if started := told.reports[0]; started.Session != conversation || !events.SafeID(started.Session) || started.Detail != "startup" {
		t.Errorf("the session is reported as %+v", started)
	}
	if len(told.order) != 0 {
		t.Errorf("opening a session shows %q", told.shown())
	}
}

func TestOnlyTheModeIsSetWhenNothingElseWasChosen(t *testing.T) {
	c, told, typed := began(t, Launch{Mode: "accept-edits"})
	lines := recording(t, "start.ndjson")
	play(t, c, told, lines[:2], nil)
	asked := written(typed)
	if len(asked) != 3 || !strings.Contains(asked[2], `"id":3,"method":"session/set_config_option"`) || !strings.Contains(asked[2], `"configId":"mode","value":"accept-edits"`) {
		t.Errorf("agy was asked %q", asked)
	}
}

func TestAThinkingLevelTheModelDoesNotOfferIsToldAndLeavesTheSessionUsable(t *testing.T) {
	c, told, typed := began(t, Launch{Mode: "plan", Model: "gemini-4-carbon-medium", Effort: "max"})
	play(t, c, told, recording(t, "effort-refused.ndjson"), nil)
	if c.broken != nil {
		t.Fatal(c.broken)
	}
	same(t, "conversation", told.shown(), []string{`notice: Thinking level "max" is not offered for model "Gemini 4 Carbon". Antigravity uses the model's own level.`})
	same(t, "states", told.states, []string{"idle"})
	if asked := written(typed); len(asked) != 5 || !strings.Contains(asked[4], `"configId":"mode","value":"plan"`) {
		t.Errorf("agy was asked %q", asked)
	}
}

// The mode decides what agy does without asking. The recording is of a
// session put in accept-edits, so to a launch in plan mode it is an agy that
// did not do as it was asked.
func TestASessionThatDidNotTakeItsModeIsNotUsed(t *testing.T) {
	c, told, _ := began(t, Launch{Mode: "plan", Model: "gemini-4-hydrogen-low", Effort: "low"})
	play(t, c, told, recording(t, "start.ndjson"), nil)
	if c.broken == nil || c.ready {
		t.Errorf("the session went on in another mode: broken %v, ready %v", c.broken, c.ready)
	}
	if len(told.states) != 0 {
		t.Errorf("states %q, want none", told.states)
	}
	if err := c.Send("hello"); err != nil {
		t.Fatal(err)
	}
	if c.turn != nil {
		t.Error("a message was sent to a session in the wrong mode")
	}
}

func TestALaunchRelayDoesNotSupportIsRefusedBeforeAgyIsStarted(t *testing.T) {
	for _, launch := range []Launch{
		{Executable: "/opt/homebrew/bin/agy", Mode: "turbo"},
		{Executable: "/opt/homebrew/bin/agy", Mode: ""},
		{Executable: "/opt/homebrew/bin/agy", Mode: "auto", Effort: "--help"},
		{Executable: "/opt/homebrew/bin/agy", Mode: "auto", Conversation: "--help"},
		{Executable: "agy", Mode: "auto"},
	} {
		c := &Chat{Launch: launch}
		if err := c.Run(t.Context(), &record{}); err == nil {
			t.Errorf("%+v was run", launch)
		}
	}
}

func TestASignedOutAgyIsAskedAgainWhenThePersonSends(t *testing.T) {
	c, told, typed := began(t, Launch{Mode: "auto"})
	lines := recording(t, "signed-out.ndjson")
	play(t, c, told, lines[:2], nil)
	same(t, "states", told.states, []string{"error:auth"})
	if want := "Antigravity is signed out. Run agy in Terminal, sign in, then send your message again."; told.message != want {
		t.Errorf("the person is told %q, want %q", told.message, want)
	}
	if c.broken != nil {
		t.Errorf("a signed-out agy ended the session: %v", c.broken)
	}
	if err := c.Send("hello"); err != nil {
		t.Fatal(err)
	}
	same(t, "what agy was asked", written(typed)[1:], []string{
		`{"jsonrpc":"2.0","id":2,"method":"session/new","params":{"cwd":"/Users/sam/project","mcpServers":[]}}`,
		`{"jsonrpc":"2.0","id":3,"method":"session/new","params":{"cwd":"/Users/sam/project","mcpServers":[]}}`,
	})
	play(t, c, told, lines[2:], nil)
	same(t, "conversation", told.shown(), []string{"user: hello", "notice: Antigravity is signed out, so your message was not sent."})
	if len(c.queue) != 0 {
		t.Errorf("%d messages still wait to be sent", len(c.queue))
	}
	if len(told.reports) != 0 {
		t.Errorf("reports %q for a session that did not open", told.kinds())
	}
}

// The message a session was started with is taken from Relay as agy turns out
// to be signed out, and shown, since the person is told to send it again.
func TestASignedOutAgyShowsTheFirstMessageAsNotSent(t *testing.T) {
	c, told, typed := began(t, Launch{Mode: "auto"})
	kept := "Add a changelog entry"
	c.First = func() string { defer func() { kept = "" }(); return kept }
	lines := recording(t, "signed-out.ndjson")
	play(t, c, told, lines[:2], nil)
	unsent := []string{"user: Add a changelog entry", "notice: Antigravity is signed out, so your message was not sent."}
	same(t, "conversation", told.shown(), unsent)
	if err := c.Send("Add a changelog entry"); err != nil {
		t.Fatal(err)
	}
	play(t, c, told, lines[2:], nil)
	same(t, "conversation after another try", told.shown(), append(unsent, unsent...))
	if kept != "" || len(c.queue) != 0 || strings.Contains(typed.String(), "session/prompt") {
		t.Errorf("a message is still to be sent: %q kept, %d waiting, agy was asked %q", kept, len(c.queue), written(typed))
	}
}

func TestAnEarlierConversationIsShownAgainBeforeTheSessionIsReady(t *testing.T) {
	c, told, typed := began(t, Launch{Mode: "plan", Model: "gemini-4-hydrogen-low", Conversation: conversation})
	play(t, c, told, recording(t, "resume.ndjson"), nil)
	if c.broken != nil {
		t.Fatal(c.broken)
	}
	same(t, "what agy was asked", written(typed), []string{
		greeting,
		`{"jsonrpc":"2.0","id":2,"method":"session/load","params":{"sessionId":"` + conversation + `","cwd":"/Users/sam/project","mcpServers":[]}}`,
		`{"jsonrpc":"2.0","id":3,"method":"session/set_model","params":{"sessionId":"` + conversation + `","modelId":"gemini-4-hydrogen-low"}}`,
		`{"jsonrpc":"2.0","id":4,"method":"session/set_config_option","params":{"sessionId":"` + conversation + `","configId":"mode","value":"plan"}}`,
	})
	same(t, "conversation", told.shown(), []string{
		"user: Create a file named hello.txt containing the single line hi. Then edit it so the line reads hello. Then say done. Do not do anything else.",
		"tool: Wrote hello.txt [ok]",
		"tool: Edited hello.txt [ok]",
		"text: done",
		"user: Run the shell command `sleep 20` and then say done. Do not do anything else.",
		"tool: Ran sleep 20 [denied]",
		"user: Run the shell command `sleep 20` and then say done. Do not do anything else.",
		"tool: Ran sleep 20 [failed] Command was terminated by signal or canceled.\n\nNo output from the command.",
	})
	// What happened before is not reported a second time.
	same(t, "reports", told.kinds(), []events.Kind{events.SessionStarted})
	if started := told.reports[0]; started.Session != conversation || started.Detail != "resume" {
		t.Errorf("the session is reported as %+v", started)
	}
	same(t, "states", told.states, []string{"idle"})
}

func TestAnEditIsShownAsWhatChanged(t *testing.T) {
	c, told, typed := resting(t, 4)
	text := "Create a file named hello.txt containing the single line hi."
	if err := c.Send(text); err != nil {
		t.Fatal(err)
	}
	same(t, "what agy was asked", written(typed), []string{prompt(5, text)})
	play(t, c, told, recording(t, "edit.ndjson"), nil)
	same(t, "conversation", told.shown(), []string{
		"user: " + text,
		"tool: Wrote hello.txt [ok]",
		"tool: Edited hello.txt [ok]",
		"text: done",
	})
	wantTools := []chat.Tool{
		{Verb: "Wrote", Title: "hello.txt", Diff: "+hi", Added: 1, Status: chat.ToolOK},
		{Verb: "Edited", Title: "hello.txt", Diff: "-hi\n+hello", Added: 1, Removed: 1, Status: chat.ToolOK},
	}
	if !slices.EqualFunc(told.tools(), wantTools, chat.Tool.Equal) {
		t.Errorf("steps =\n%#v\nwant\n%#v", told.tools(), wantTools)
	}
	same(t, "reports", told.kinds(), []events.Kind{
		events.PromptSubmitted, events.ToolStarted, events.ToolFinished, events.ToolStarted, events.ToolFinished, events.TurnEnded,
	})
	sent, ended := told.reports[0], told.reports[5]
	if ended.Result != "done" || ended.Turn == "" || ended.Turn != sent.Turn || ended.Session != conversation {
		t.Errorf("the turn is reported from %+v to %+v", sent, ended)
	}
	if started := told.reports[1]; started.Tool != "write_file" || started.ToolUse != "call_12601468139274165493" {
		t.Errorf("the step is reported as %+v", started)
	}
	same(t, "states", told.states, []string{"working", "done"})
}

// A push is named when it starts, asked about or not, so that a crash during
// it is not taken for a safe one. The rest of the command may hold a secret.
func TestAPushIsNamedWhenItStarts(t *testing.T) {
	c, told, _ := resting(t, 4)
	for _, line := range recording(t, "command.ndjson") {
		c.read(bytes.ReplaceAll(line, []byte("touch probe.txt"), []byte("git push https://sam:token@example.com/x")))
	}
	if began := told.reports[0]; began.Kind != events.ToolStarted || began.Detail != "git push" {
		t.Errorf("the push was reported as %+v", began)
	}
}

func TestAnApprovedCommandIsShownFromRequestToResult(t *testing.T) {
	c, told, typed := resting(t, 2)
	if err := c.Send("Run the shell command `touch probe.txt` and then say done."); err != nil {
		t.Fatal(err)
	}
	typed.Reset()
	play(t, c, told, recording(t, "command.ndjson"), func(ask chat.Item) {
		// The answers are agy's own, in its order.
		same(t, "the answers offered", ask.Ask.Options, []chat.Option{
			{ID: "allow", Label: "Yes", Style: chat.StyleAllow, Default: true},
			{ID: "deny", Label: "No", Style: chat.StyleDeny},
		})
		if ask.Ask.Kind != chat.AskPermission || ask.Ask.Title != "Asks before running" || ask.Ask.Detail != "touch probe.txt" {
			t.Errorf("the ask is %+v", *ask.Ask)
		}
		same(t, "states while agy waits", told.states, []string{"working", "blocked:permission"})
		if len(written(typed)) != 0 {
			t.Errorf("agy was answered before the person chose: %q", written(typed))
		}
		if err := c.Answer(chat.Command{Ask: ask.ID, Option: "always"}); err == nil {
			t.Error("an answer agy did not offer was taken")
		}
		if err := c.Answer(chat.Command{Ask: ask.ID, Option: "allow"}); err != nil {
			t.Fatal(err)
		}
		if err := c.Answer(chat.Command{Ask: ask.ID, Option: "allow"}); err == nil {
			t.Error("an ask was answered twice")
		}
	})
	same(t, "what agy was told", written(typed), []string{allowed})
	same(t, "conversation", told.shown(), []string{
		"user: Run the shell command `touch probe.txt` and then say done.",
		"tool: Ran touch probe.txt [ok]",
		`ask: Asks before running touch probe.txt -> "Yes"`,
		"text: done",
	})
	same(t, "reports", told.kinds(), []events.Kind{
		events.PromptSubmitted, events.ToolStarted, events.ApprovalRequested, events.ToolFinished, events.TurnEnded,
	})
	if asked := told.reports[2]; asked.Detail != "touch probe.txt" || asked.Tool != "run_command" || asked.ToolUse != "call_14077337181534169166" {
		t.Errorf("the approval is reported as %+v", asked)
	}
	same(t, "states", told.states, []string{"working", "blocked:permission", "working", "done"})
}

func TestADeniedCommandIsShownAsDeniedAndNotAsItsError(t *testing.T) {
	c, told, typed := resting(t, 4)
	if err := c.Send("Plan how to add a README.md to this folder."); err != nil {
		t.Fatal(err)
	}
	typed.Reset()
	play(t, c, told, recording(t, "denied.ndjson"), func(ask chat.Item) {
		if err := c.Answer(chat.Command{Ask: ask.ID, Option: "deny"}); err != nil {
			t.Fatal(err)
		}
	})
	same(t, "what agy was told", written(typed), []string{refused})
	same(t, "conversation", told.shown(), []string{
		"user: Plan how to add a README.md to this folder.",
		"tool: Ran ls -la [denied]",
		`ask: Asks before running ls -la -> "No"`,
	})
	same(t, "reports", told.kinds(), []events.Kind{
		events.PromptSubmitted, events.ToolStarted, events.ApprovalRequested, events.ToolFailed, events.TurnEnded,
	})
	same(t, "states", told.states, []string{"working", "blocked:permission", "working", "done"})
}

func TestStoppingWhileAnApprovalWaitsAnswersItAsCancelled(t *testing.T) {
	c, told, typed := resting(t, 5)
	if err := c.Send("Run the shell command `sleep 20` and then say done."); err != nil {
		t.Fatal(err)
	}
	typed.Reset()
	play(t, c, told, recording(t, "stop-asked.ndjson"), func(chat.Item) {
		if err := c.Interrupt(); err != nil {
			t.Fatal(err)
		}
		same(t, "what agy was told", written(typed), []string{stop, `{"jsonrpc":"2.0","id":"1","result":{"outcome":{"outcome":"cancelled"}}}`})
	})
	same(t, "conversation", told.shown(), []string{
		"user: Run the shell command `sleep 20` and then say done.",
		"tool: Ran sleep 20 [denied]",
		`ask: Asks before running sleep 20 -> "No longer needed"`,
		"notice: Stopped.",
	})
	same(t, "reports", told.kinds(), []events.Kind{
		events.PromptSubmitted, events.ToolStarted, events.ApprovalRequested, events.ToolFailed, events.Interrupted,
	})
	same(t, "states", told.states, []string{"working", "blocked:permission", "working", "done"})
	if len(written(typed)) != 2 {
		t.Errorf("agy was told more after the turn ended: %q", written(typed))
	}
}

func TestStoppingARunningCommandEndsTheTurnAsStopped(t *testing.T) {
	c, told, typed := resting(t, 6)
	if err := c.Send("Run the shell command `sleep 20` and then say done."); err != nil {
		t.Fatal(err)
	}
	lines := recording(t, "stop-running.ndjson")
	// The last two lines are what agy said once it was told to stop.
	play(t, c, told, lines[:len(lines)-2], func(ask chat.Item) {
		if err := c.Answer(chat.Command{Ask: ask.ID, Option: "allow"}); err != nil {
			t.Fatal(err)
		}
	})
	typed.Reset()
	if err := c.Interrupt(); err != nil {
		t.Fatal(err)
	}
	same(t, "what agy was told", written(typed), []string{stop})
	play(t, c, told, lines[len(lines)-2:], nil)
	same(t, "conversation", told.shown(), []string{
		"user: Run the shell command `sleep 20` and then say done.",
		"tool: Ran sleep 20 [failed] Command was terminated by signal or canceled.\n\nNo output from the command.",
		`ask: Asks before running sleep 20 -> "Yes"`,
		"notice: Stopped.",
	})
	if last := told.reports[len(told.reports)-1]; last.Kind != events.Interrupted || last.Detail != "stopped by the person" {
		t.Errorf("the turn's end is reported as %+v", last)
	}
	same(t, "states", told.states, []string{"working", "blocked:permission", "working", "done"})
}

func TestStoppingAtRestTellsAgyNothing(t *testing.T) {
	c, told, typed := resting(t, 4)
	if err := c.Interrupt(); err != nil {
		t.Fatal(err)
	}
	if len(written(typed)) != 0 || len(told.states) != 0 {
		t.Errorf("stopping at rest wrote %q and said %q", written(typed), told.states)
	}
}

// agy takes one prompt at a time: a second one ends the turn it is in. So a
// message sent during a turn is kept until agy answers the first.
func TestAMessageSentDuringATurnIsSentWhenTheTurnEnds(t *testing.T) {
	c, told, typed := resting(t, 2)
	if err := c.Send("first"); err != nil {
		t.Fatal(err)
	}
	lines := recording(t, "command.ndjson")
	answer := func(ask chat.Item) {
		if err := c.Answer(chat.Command{Ask: ask.ID, Option: "allow"}); err != nil {
			t.Fatal(err)
		}
	}
	play(t, c, told, lines[:len(lines)-1], answer)
	if err := c.Send("second"); err != nil {
		t.Fatal(err)
	}
	same(t, "what agy was told during the turn", written(typed), []string{prompt(3, "first"), allowed})
	typed.Reset()
	play(t, c, told, lines[len(lines)-1:], answer)
	same(t, "what agy was told once it ended", written(typed), []string{prompt(4, "second")})
	same(t, "conversation", told.shown(), []string{
		"user: first",
		"tool: Ran touch probe.txt [ok]",
		`ask: Asks before running touch probe.txt -> "Yes"`,
		"text: done",
		"user: second",
	})
	same(t, "states", told.states, []string{"working", "blocked:permission", "working", "done", "working"})
	if kinds := told.kinds(); kinds[len(kinds)-2] != events.TurnEnded || kinds[len(kinds)-1] != events.PromptSubmitted {
		t.Errorf("reports %q", kinds)
	}
}

func TestAMessageSentWhileTheSessionOpensIsSentOnceItIsReady(t *testing.T) {
	c, told, typed := began(t, Launch{Mode: "accept-edits", Model: "gemini-4-hydrogen-low", Effort: "low"})
	if err := c.Send("hello"); err != nil {
		t.Fatal(err)
	}
	play(t, c, told, recording(t, "start.ndjson"), nil)
	asked := written(typed)
	if len(asked) != 6 || asked[5] != prompt(6, "hello") {
		t.Errorf("agy was asked %q", asked)
	}
	same(t, "states", told.states, []string{"idle", "working"})
}

func TestAnEmptyMessageIsNotSent(t *testing.T) {
	c, _, typed := resting(t, 4)
	if err := c.Send(" \n"); err == nil || len(written(typed)) != 0 {
		t.Errorf("an empty message was sent: %v, %q", err, written(typed))
	}
}

// The recording is of a turn that agy ended while its command still ran,
// which it does when it is given a second prompt.
func TestAStepThatFinishesAfterItsTurnIsShownAsItEnded(t *testing.T) {
	c, told, _ := resting(t, 4)
	if err := c.Send("Run the shell command `echo one; sleep 8; echo two` and then say done."); err != nil {
		t.Fatal(err)
	}
	play(t, c, told, recording(t, "late-output.ndjson"), func(ask chat.Item) {
		if err := c.Answer(chat.Command{Ask: ask.ID, Option: "allow"}); err != nil {
			t.Fatal(err)
		}
	})
	wantTools := []chat.Tool{
		{Verb: "Ran", Title: "echo one; sleep 8; echo two", Output: "one\ntwo", Status: chat.ToolOK},
	}
	if !slices.EqualFunc(told.tools(), wantTools, chat.Tool.Equal) {
		t.Errorf("steps =\n%#v\nwant\n%#v", told.tools(), wantTools)
	}
	if step := told.items[told.order[1]]; !step.Done {
		t.Error("the step is still shown as running")
	}
}

func TestThinkingAStreamedMessageAndAPlanFileAreShown(t *testing.T) {
	c, told, _ := resting(t, 4)
	if err := c.Send("Plan, in two short steps, how to add a README.md here."); err != nil {
		t.Fatal(err)
	}
	play(t, c, told, recording(t, "plan-mode.ndjson"), nil)
	plan := "/Users/sam/.gemini/antigravity-cli/brain/" + conversation + "/implementation_plan.md"
	message := "Created [implementation_plan.md](file://" + plan + "). Reply to approve or review it with `/artifact`."
	same(t, "conversation", told.shown(), []string{
		"user: Plan, in two short steps, how to add a README.md here.",
		"thinking: Target artifact path identified for the two-step README creation plan. Structuring the implementation blueprint now to request user feedback before proceeding with documentation updates.",
		"tool: Wrote " + plan + " [ok]",
		"card:",
		"text: " + message,
	})
	wantTools := []chat.Tool{{
		Verb: "Wrote", Title: plan, Added: 4, Status: chat.ToolOK,
		Diff: "+# Add README.md\n+\n+1. Create `README.md` in `/Users/sam/project/README.md` mentioning `hello.txt`.\n+2. Verify `README.md` exists and references `hello.txt`.",
	}}
	if !slices.EqualFunc(told.tools(), wantTools, chat.Tool.Equal) {
		t.Errorf("steps =\n%#v\nwant\n%#v", told.tools(), wantTools)
	}
	if ended := told.reports[len(told.reports)-1]; ended.Kind != events.TurnEnded || ended.Result != message {
		t.Errorf("the turn's end is reported as %+v", ended)
	}
}

// agy 1.5.30 keeps its plan in a file and sends no plan updates. The lines
// here are the protocol's own example, and the same plan one step on.
func TestAPlanIsOneItemThatIsReplacedAsItChanges(t *testing.T) {
	c, told, _ := resting(t, 4)
	if err := c.Send("Check this code."); err != nil {
		t.Fatal(err)
	}
	lines := recording(t, "plan.ndjson")
	play(t, c, told, lines[:1], nil)
	// The plan is one checklist, which each new form of it takes the place of.
	listed := func() []string {
		var lines []string
		for _, id := range told.order {
			for _, task := range told.items[id].Tasks {
				lines = append(lines, task.State+": "+task.Text)
			}
		}
		return lines
	}
	same(t, "conversation", told.shown(), []string{"user: Check this code.", "tool: Tasks  [ok]"})
	same(t, "the list", listed(), []string{"pending: Check for syntax errors", "pending: Identify potential type issues", "pending: Review error handling patterns", "pending: Suggest improvements"})
	play(t, c, told, lines[1:], nil)
	same(t, "conversation", told.shown(), []string{"user: Check this code.", "tool: Tasks  [ok]"})
	same(t, "the list one step on", listed(), []string{"done: Check for syntax errors", "active: Identify potential type issues", "pending: Review error handling patterns", "pending: Suggest improvements"})
	c.read([]byte(`{"jsonrpc":"2.0","result":{"stopReason":"end_turn"},"id":5}`))
	if ended := told.reports[len(told.reports)-1]; ended.Kind != events.TurnEnded || ended.Result != "" {
		t.Errorf("the plan was taken for what agy said: %+v", ended)
	}
}

func TestWhatAgyAsksForThatRelayDoesNotOfferIsRefused(t *testing.T) {
	c, told, typed := resting(t, 4)
	c.read([]byte(`{"jsonrpc":"2.0","id":7,"method":"fs/read_text_file","params":{"sessionId":"` + conversation + `","path":"/Users/sam/project/main.go"}}`))
	c.read([]byte(`{"jsonrpc":"2.0","id":"t-1","method":"terminal/create","params":{"sessionId":"` + conversation + `","command":"ls"}}`))
	same(t, "what agy was told", written(typed), []string{
		`{"jsonrpc":"2.0","id":7,"error":{"code":-32601,"message":"Method not found"}}`,
		`{"jsonrpc":"2.0","id":"t-1","error":{"code":-32601,"message":"Method not found"}}`,
	})
	if len(told.order) != 0 || len(told.states) != 0 {
		t.Errorf("a request Relay refused was shown: %q %q", told.shown(), told.states)
	}
}

func TestWhatRelayDoesNotKnowIsLeftAlone(t *testing.T) {
	c, told, typed := resting(t, 4)
	for _, line := range []string{
		`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + conversation + `","update":{"sessionUpdate":"something_new","content":{"type":"text","text":"hello"}}}}`,
		`{"jsonrpc":"2.0","method":"session/something_new","params":{}}`,
		`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + conversation + `","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"image","data":"AAAA","mimeType":"image/png"}}}}`,
		`{"jsonrpc":"2.0","result":{},"id":99}`,
		`not JSON at all`,
	} {
		c.read([]byte(line))
	}
	if len(told.order) != 0 || len(told.states) != 0 || len(told.reports) != 0 || len(written(typed)) != 0 || c.broken != nil {
		t.Errorf("shown %q, states %q, reports %q, written %q, broken %v", told.shown(), told.states, told.kinds(), written(typed), c.broken)
	}
}

func TestATurnAgyCouldNotFinishIsANoticeAndAFailedTurn(t *testing.T) {
	for _, turn := range []struct {
		answer, notice string
		states         []string
	}{
		{`{"jsonrpc":"2.0","result":{"stopReason":"refusal"},"id":5}`, "Antigravity refused to go on with this turn.", []string{"working", "done"}},
		{`{"jsonrpc":"2.0","result":{"stopReason":"max_tokens"},"id":5}`, "Antigravity reached the most it can write in one turn.", []string{"working", "done"}},
		{`{"jsonrpc":"2.0","error":{"code":-32603,"message":"Internal error"},"id":5}`, "Internal error", []string{"working", "done"}},
		{`{"jsonrpc":"2.0","error":{"code":-32000,"message":"Authentication required"},"id":5}`, "Authentication required", []string{"working", "error:auth"}},
	} {
		c, told, _ := resting(t, 4)
		if err := c.Send("hello"); err != nil {
			t.Fatal(err)
		}
		c.read([]byte(turn.answer))
		same(t, "conversation", told.shown(), []string{"user: hello", "notice: " + turn.notice})
		same(t, "reports", told.kinds(), []events.Kind{events.PromptSubmitted, events.TurnFailed})
		if failed := told.reports[1]; failed.Detail != turn.notice || failed.Turn != told.reports[0].Turn {
			t.Errorf("the failure is reported as %+v", failed)
		}
		same(t, "states", told.states, turn.states)
	}
}

func TestAnswersOfAKindAgyOffersTwiceKeepItsOwnWords(t *testing.T) {
	c, told, typed := resting(t, 4)
	if err := c.Send("hello"); err != nil {
		t.Fatal(err)
	}
	typed.Reset()
	// The options are the protocol's own example of leaving a planning mode.
	c.read([]byte(`{"jsonrpc":"2.0","id":4,"method":"session/request_permission","params":{"sessionId":"` + conversation + `","toolCall":{"toolCallId":"call_1","kind":"switch_mode","title":"Ready for implementation"},"options":[{"optionId":"code","name":"Yes, and auto-accept all actions","kind":"allow_always"},{"optionId":"ask","name":"Yes, and manually accept actions","kind":"allow_once"},{"optionId":"reject","name":"No, stay in architect","kind":"reject_once"}]}}`))
	ask := told.items["ask:4"]
	if ask.Ask == nil || ask.Ask.Title != "Asks before using Ready for implementation" {
		t.Fatalf("the ask is %+v", ask)
	}
	same(t, "the answers offered", ask.Ask.Options, []chat.Option{
		{ID: "code", Label: "Yes, and auto-accept all actions", Style: chat.StyleAlways, Default: true},
		{ID: "ask", Label: "Yes, and manually accept actions", Style: chat.StyleAllow},
		{ID: "reject", Label: "No, stay in architect", Style: chat.StyleDeny},
	})
	if err := c.Answer(chat.Command{Ask: "ask:4", Option: "ask"}); err != nil {
		t.Fatal(err)
	}
	same(t, "what agy was told", written(typed), []string{`{"jsonrpc":"2.0","id":4,"result":{"outcome":{"outcome":"selected","optionId":"ask"}}}`})
}

func TestAChangeIsShownWithTheLinesBesideIt(t *testing.T) {
	numbered := func(n int, swap map[int]string) string {
		var lines []string
		for i := 1; i <= n; i++ {
			line := fmt.Sprintf("line %d", i)
			if other, swapped := swap[i]; swapped {
				line = other
			}
			if line != "" {
				lines = append(lines, line)
			}
		}
		return strings.Join(lines, "\n") + "\n"
	}
	for _, c := range []struct {
		name           string
		old            *string
		text           string
		lines          []string
		added, removed int
	}{
		{"a new file", nil, "one\ntwo\n", []string{"+one", "+two"}, 2, 0},
		{"nothing changed", new("one\n"), "one\n", nil, 0, 0},
		{"a file emptied", new("one\n"), "", []string{"-one"}, 0, 1},
		{"one line of many", new(numbered(20, nil)), numbered(20, map[int]string{10: "ten"}), []string{
			" line 7", " line 8", " line 9", "-line 10", "+ten", " line 11", " line 12", " line 13",
		}, 1, 1},
		{"two changes close together", new(numbered(9, nil)), numbered(9, map[int]string{3: "three", 5: ""}), []string{
			" line 1", " line 2", "-line 3", "+three", " line 4", "-line 5", " line 6", " line 7", " line 8",
		}, 1, 2},
		{"a line added at the end", new("one\n"), "one\ntwo\n", []string{" one", "+two"}, 1, 0},
	} {
		lines, added, removed := change(c.old, c.text)
		if !slices.Equal(lines, c.lines) || added != c.added || removed != c.removed {
			t.Errorf("%s:\n got %q +%d -%d\nwant %q +%d -%d", c.name, lines, added, removed, c.lines, c.added, c.removed)
		}
	}

	// Lines that stayed between two changes far apart are not all shown.
	lines, added, removed := change(new(numbered(30, nil)), numbered(30, map[int]string{5: "five", 25: "twenty-five"}))
	if added != 2 || removed != 2 || len(lines) != 3+2+6+2+3 {
		t.Errorf("two changes far apart are shown as %q +%d -%d", lines, added, removed)
	}

	// A new file is shown up to a length, and counted whole.
	lines, added, _ = change(nil, numbered(writeShown+50, nil))
	if added != writeShown+50 || len(lines) != writeShown+1 || lines[writeShown] != "+⋯ 50 more lines" {
		t.Errorf("a long new file is shown as %d lines ending %q, counted %d", len(lines), lines[len(lines)-1], added)
	}
}

func TestWhatACommandPrintedIsShownWithoutTheSentencesAroundIt(t *testing.T) {
	for text, want := range map[string]string{
		"Command exited with code 0.\n\nNo output from the command.":                   "",
		"Command exited with code 0.\n\nCommand output:\none\r\ntwo\r\n":               "one\ntwo",
		"Command was terminated by signal or canceled.\n\nNo output from the command.": "Command was terminated by signal or canceled.\n\nNo output from the command.",
		"something else": "something else",
	} {
		if got := printed(text); got != want {
			t.Errorf("printed(%q) = %q, want %q", text, got, want)
		}
	}
}

func TestQuotaRejectionPreservesQueuedDraft(t *testing.T) {
	c, told, typed := resting(t, 2)
	for _, text := range []string{"first", "pending"} {
		if err := c.Send(text); err != nil {
			t.Fatal(err)
		}
	}
	typed.Reset()
	c.read([]byte(`{"jsonrpc":"2.0","id":3,"error":{"code":-32000,"message":"Individual quota reached"}}`))
	if len(c.queue) != 1 || c.queue[0].Text != "pending" || typed.Len() != 0 || !told.reports[len(told.reports)-1].QuotaRejected() {
		t.Fatal("draft was lost or sent after rejection")
	}
}

func TestQuotaReportedAsSuccessfulMessageNeedsFreshTransportError(t *testing.T) {
	const msg = "Individual quota reached. Please upgrade your subscription to increase your limits. Resets in 2h3m55s."
	for _, fresh := range []bool{false, true} {
		c, told, _ := resting(t, 2)
		c.Home = t.TempDir()
		c.serverPID = 42
		dir := filepath.Join(c.Home, ".gemini", "antigravity-cli", "log")
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		file := filepath.Join(dir, "acp-server-20261219_020856-42.log")
		lines := "I server.go:2274] Sending user message to conversation " + conversation + " (items=1)\nE errorreport.go:271] transport error (ResourceExhausted, HTTP 429): " + msg + "\n"
		if err := os.WriteFile(file, []byte(lines), 0600); err != nil {
			t.Fatal(err)
		}
		if err := c.Send("first"); err != nil {
			t.Fatal(err)
		}
		if fresh {
			if err := os.WriteFile(file, []byte(lines+lines), 0600); err != nil {
				t.Fatal(err)
			}
		}
		c.read([]byte(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + conversation + `","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"⚠ ` + msg + `"}}}}`))
		c.read([]byte(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}`))
		last := told.reports[len(told.reports)-1]
		if last.QuotaRejected() != fresh {
			t.Fatalf("fresh=%t, got %v", fresh, last.Kind)
		}
	}
}
