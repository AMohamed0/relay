package claude

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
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
	order   []string
	items   map[string]chat.Item
	states  []string
	reports []events.Event
	limits  []usage.Reading
	models  []models.List
}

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
	if len(r.states) == 0 || r.states[len(r.states)-1] != word {
		r.states = append(r.states, word)
	}
}
func (r *record) Report(e events.Event)   { r.reports = append(r.reports, e) }
func (r *record) Usage(l []usage.Reading) { r.limits = append(r.limits, l...) }
func (r *record) Models(l models.List)    { r.models = append(r.models, l) }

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

// play feeds a recording of Claude Code's own lines to a driver. answer is
// called with each ask as it appears, as the person's click would be.
func play(t *testing.T, name string, answer func(c *Chat, ask chat.Item)) (*record, *bytes.Buffer) {
	t.Helper()
	file, err := os.Open(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	return playFrom(t, file, answer)
}

// playFrom is play for a recording that is not one of the files.
func playFrom(t *testing.T, recording io.Reader, answer func(c *Chat, ask chat.Item)) (*record, *bytes.Buffer) {
	t.Helper()
	told, typed := &record{}, &bytes.Buffer{}
	c := &Chat{Dir: "/Users/sam/Developer/relay", to: told, stdin: typed, Now: func() time.Time { return time.UnixMilli(1_797_165_000_000) }}
	c.asks, c.streamed, c.block = map[string]request{}, map[string]bool{}, map[int]string{}
	c.shown, c.steps = map[string]chat.Item{}, map[string]chat.Item{}
	lines := bufio.NewReader(recording)
	answered := map[string]bool{}
	for {
		line, err := lines.ReadBytes('\n')
		if len(line) > 1 {
			c.read("conversation-1", line)
		}
		for _, id := range told.order {
			if item := told.items[id]; item.Ask != nil && !answered[id] && answer != nil {
				answered[id] = true
				answer(c, item)
			}
		}
		if err != nil {
			break
		}
	}
	return told, typed
}

// A push is named when it starts, asked about or not, so that a crash during
// it is not taken for a safe one. The rest of the command may hold a secret.
func TestAPushIsNamedWhenItStarts(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("testdata", "approved.ndjson"))
	if err != nil {
		t.Fatal(err)
	}
	data = bytes.ReplaceAll(data, []byte("touch probe.txt"), []byte("git push https://sam:token@example.com/x"))
	told, _ := playFrom(t, bytes.NewReader(data), nil)
	if began := told.reports[1]; began.Kind != events.ToolStarted || began.Detail != "git push" {
		t.Errorf("the push was reported as %+v", began)
	}
	told, _ = play(t, "approved.ndjson", nil)
	if began := told.reports[1]; began.Kind != events.ToolStarted || began.Detail != "" {
		t.Errorf("another command was reported as %+v", began)
	}
}

func TestAnApprovedCommandIsShownFromRequestToResult(t *testing.T) {
	told, typed := play(t, "approved.ndjson", func(c *Chat, ask chat.Item) {
		// What the person is offered reads as in Claude Code's terminal:
		// yes, a yes for each thing Claude Code offers to remember, and no.
		var options []string
		for _, o := range ask.Ask.Options {
			options = append(options, o.Label)
		}
		want := []string{"Yes", "Yes, and don't ask again for: `touch probe.txt`", "Yes, and always allow access to /Users/sam/Developer/relay from this project", "Yes, allow all edits during this session", "No"}
		if !slices.Equal(options, want) {
			t.Errorf("the ask offers %q, want %q", options, want)
		}
		if ask.Ask.Prompt != "Do you want to proceed?" || ask.Ask.Note != "Create empty probe.txt in current directory" || !ask.Ask.Options[0].Default {
			t.Errorf("the ask reads %+v", ask.Ask)
		}
		// The person sees where a yes would be kept before they pick it.
		if hint := ask.Ask.Options[1].Hint; hint != "Saved for this project in .claude/settings.local.json" {
			t.Errorf("the rule's hint is %q", hint)
		}
		if err := c.Answer(chat.Command{Ask: ask.ID, Option: "allow"}); err != nil {
			t.Fatal(err)
		}
		if err := c.Answer(chat.Command{Ask: ask.ID, Option: "allow"}); err == nil {
			t.Error("the same ask was answered twice")
		}
	})
	want := []string{
		"user: Run the shell command `touch probe.txt` and then say done. Do not do anything else.",
		"tool: Ran touch probe.txt [ok]",
		`ask: Asks before running touch probe.txt -> "Yes"`,
		"text: Done.",
	}
	if got := told.shown(); !slices.Equal(got, want) {
		t.Errorf("the conversation is\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if want := []string{"working", "blocked:permission", "working", "done"}; !slices.Equal(told.states, want) {
		t.Errorf("the states were %q, want %q", told.states, want)
	}
	if want := []events.Kind{events.PromptSubmitted, events.ToolStarted, events.ApprovalRequested, events.ToolFinished, events.TurnEnded}; !slices.Equal(told.kinds(), want) {
		t.Errorf("reported %q, want %q", told.kinds(), want)
	}
	// What is being approved is named, and the turn's result is kept.
	if asked := told.reports[2]; asked.Detail != "touch probe.txt" || asked.Session != "conversation-1" || asked.Tool != "Bash" {
		t.Errorf("the approval was reported as %+v", asked)
	}
	if ended := told.reports[4]; ended.Result != "Done." {
		t.Errorf("the turn ended with %q", ended.Result)
	}

	// The answer goes back as it was given: allow, once, with the command as asked.
	var reply struct {
		Type     string `json:"type"`
		Response struct {
			Subtype  string `json:"subtype"`
			Request  string `json:"request_id"`
			Response struct {
				Behavior string            `json:"behavior"`
				Input    map[string]string `json:"updatedInput"`
				Rules    []json.RawMessage `json:"updatedPermissions"`
			} `json:"response"`
		} `json:"response"`
	}
	// The answer is the first line written. After the turn Relay also asks how full the context is.
	first, _, _ := bytes.Cut(typed.Bytes(), []byte("\n"))
	if err := json.Unmarshal(first, &reply); err != nil {
		t.Fatalf("the answer sent was %q: %v", typed.String(), err)
	}
	if reply.Type != "control_response" || reply.Response.Subtype != "success" || reply.Response.Request == "" ||
		reply.Response.Response.Behavior != "allow" || reply.Response.Response.Input["command"] != "touch probe.txt" || len(reply.Response.Response.Rules) != 0 {
		t.Errorf("the answer sent was %s", typed.String())
	}

	// The limits that came with the reply are read as what is left.
	if len(told.limits) == 0 {
		t.Fatal("no limits were read")
	}
	for _, r := range told.limits {
		if r.Provider != Provider || !r.Verified || r.Left < 0 || r.Left > 100 || r.Reset.IsZero() || (r.Key != usage.FiveHour && r.Key != usage.Week) {
			t.Errorf("a limit was read as %+v", r)
		}
	}
	if first := told.limits[0]; first.Key != usage.FiveHour || first.Left != 67 {
		t.Errorf("the 5-hour window was read as %+v, want 67%% left of 33%% used", first)
	}
}

// A yes that has Claude Code remember something passes on the one thing the
// person picked, as Claude Code offered it: Claude Code keeps it where it
// said it would, as it does for an answer in its own terminal.
func TestAYesThatRemembersPassesOnTheOneOfferThePersonPicked(t *testing.T) {
	_, typed := play(t, "approved.ndjson", func(c *Chat, ask chat.Item) {
		if err := c.Answer(chat.Command{Ask: ask.ID, Option: "always:9"}); err == nil {
			t.Error("an offer Claude Code never made was accepted")
		}
		if err := c.Answer(chat.Command{Ask: ask.ID, Option: "always:0"}); err != nil {
			t.Fatal(err)
		}
	})
	var reply struct {
		Response struct {
			Response struct {
				Rules []map[string]any `json:"updatedPermissions"`
			} `json:"response"`
		} `json:"response"`
	}
	first, _, _ := bytes.Cut(typed.Bytes(), []byte("\n"))
	if err := json.Unmarshal(first, &reply); err != nil {
		t.Fatal(err)
	}
	// Claude Code also offered to add the folder and to change its mode.
	// Neither was picked, so neither is passed on.
	rules := reply.Response.Response.Rules
	if len(rules) != 1 || rules[0]["type"] != "addRules" || rules[0]["destination"] != "localSettings" || rules[0]["behavior"] != "allow" {
		t.Errorf("the yes that remembers the rule sent %s", typed.String())
	}
}

func TestADeniedCommandSaysSoAndTheTurnGoesOn(t *testing.T) {
	_, typed := play(t, "approved.ndjson", func(c *Chat, ask chat.Item) {
		if err := c.Answer(chat.Command{Ask: ask.ID, Option: "nonsense"}); err == nil {
			t.Error("an answer that is not one of the options was accepted")
		}
		if err := c.Answer(chat.Command{Ask: ask.ID, Option: "deny"}); err != nil {
			t.Fatal(err)
		}
	})
	// A bare no in the main conversation stops the turn, as in the terminal.
	if sent := typed.String(); !strings.Contains(sent, `"behavior":"deny"`) || !strings.Contains(sent, `"interrupt":true`) || strings.Contains(sent, "allow") {
		t.Errorf("denying sent %s", sent)
	}
	// A no with a reason gives Claude Code the reason, and the turn goes on.
	_, typed = play(t, "approved.ndjson", func(c *Chat, ask chat.Item) {
		if err := c.Answer(chat.Command{Ask: ask.ID, Option: "deny", Text: " use mkdir instead "}); err != nil {
			t.Fatal(err)
		}
	})
	if sent := typed.String(); !strings.Contains(sent, `"message":"use mkdir instead"`) || strings.Contains(sent, "interrupt") {
		t.Errorf("a no with a reason sent %s", sent)
	}
}

// A plan is answered as in Claude Code's terminal: go on with edits
// accepted, go on asking before each edit, or keep planning.
func TestAPlanIsAnsweredInTheTerminalsWords(t *testing.T) {
	told, typed := &record{}, &bytes.Buffer{}
	c := &Chat{to: told, stdin: typed, asks: map[string]request{}, shown: map[string]chat.Item{}}
	c.read("s", []byte(`{"type":"control_request","request_id":"r1","request":{"subtype":"can_use_tool","tool_name":"ExitPlanMode","input":{"plan":"1. Do it"},"tool_use_id":"toolu_01Example1"}}`))
	ask := told.items["ask:r1"].Ask
	var labels []string
	for _, o := range ask.Options {
		labels = append(labels, o.Label)
	}
	if want := []string{"Yes, auto-accept edits", "Yes, manually approve edits", "No, keep planning"}; !slices.Equal(labels, want) || ask.Reason == "" {
		t.Fatalf("the plan offers %q with %q, want %q", labels, ask.Reason, want)
	}
	if err := c.Answer(chat.Command{Ask: "ask:r1", Option: "manual"}); err != nil {
		t.Fatal(err)
	}
	if sent := typed.String(); !strings.Contains(sent, `"behavior":"allow"`) || !strings.Contains(sent, `"mode":"default"`) {
		t.Errorf("approving with manual edits sent %s", sent)
	}
}

func TestAReplyIsShownAsItIsWrittenAndOnlyOnce(t *testing.T) {
	// In this recording Claude Code was not given a way to ask, so the
	// command was refused by Claude Code itself and it said so.
	told, _ := play(t, "denied.ndjson", nil)
	// Claude Code thought twice without saying what: each is a line of its
	// own, which the window shows as time spent thinking.
	shown := told.shown()
	if len(shown) != 7 || shown[0] != "user: Reply with exactly: hello" || shown[1] != "text: hello" ||
		!strings.HasPrefix(shown[2], "user: Run the shell command") || shown[3] != "thinking:" ||
		!strings.HasPrefix(shown[4], "tool: Ran touch probe.txt [failed] touch in") || shown[5] != "thinking:" ||
		!strings.HasPrefix(shown[6], "text: I couldn't run it.") {
		t.Errorf("the conversation is\n%s", strings.Join(shown, "\n"))
	}
	if want := []string{"working", "done", "working", "done"}; !slices.Equal(told.states, want) {
		t.Errorf("the states were %q, want %q", told.states, want)
	}
}

func TestAMessageAndAStopAreSentInClaudeCodesOwnForm(t *testing.T) {
	told, typed := &record{}, &bytes.Buffer{}
	c := &Chat{to: told, stdin: typed}
	if err := c.Send("  "); err == nil {
		t.Error("an empty message was sent")
	}
	if err := c.Send("Fix the parser"); err != nil {
		t.Fatal(err)
	}
	if err := c.Interrupt(); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(typed.String()), "\n")
	if len(lines) != 2 || lines[0] != `{"message":{"content":"Fix the parser","role":"user"},"parent_tool_use_id":null,"type":"user"}` ||
		!strings.Contains(lines[1], `"request":{"subtype":"interrupt"}`) || !strings.Contains(lines[1], `"type":"control_request"`) {
		t.Errorf("sent %q", lines)
	}
	if !slices.Equal(told.states, []string{"working"}) {
		t.Errorf("after sending, the states were %q", told.states)
	}
}

func TestAnEarlierConversationIsShownFromClaudeCodesOwnHistory(t *testing.T) {
	home := t.TempDir()
	folder := filepath.Join(home, ".claude", "projects", "-Users-sam-Developer-relay")
	if err := os.MkdirAll(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	history := strings.Join([]string{
		`{"type":"session-owner","sessionId":"c1"}`,
		`{"parentUuid":null,"type":"user","uuid":"u1","message":{"role":"user","content":"Make reattach safe."}}`,
		`{"type":"user","uuid":"u2","message":{"role":"user","content":"<local-command-stdout>ignored</local-command-stdout>"}}`,
		`{"type":"user","uuid":"um","message":{"role":"user","content":"<command-name>/model</command-name>\n    <command-message>model</command-message>\n    <command-args>haiku</command-args>"}}`,
		`{"type":"system","uuid":"sm","subtype":"local_command","content":"<local-command-stdout>Set model to Haiku</local-command-stdout>"}`,
		`{"type":"user","uuid":"u3","isMeta":true,"message":{"role":"user","content":"a note to itself"}}`,
		`{"type":"user","uuid":"u5","isCompactSummary":true,"isVisibleInTranscriptOnly":true,"message":{"role":"user","content":"This session is being continued from a previous conversation."}}`,
		`{"type":"assistant","uuid":"a1","message":{"id":"m1","content":[{"type":"thinking","thinking":"","signature":"s"},{"type":"text","text":"I'll guard Attach."}]}}`,
		`{"type":"assistant","uuid":"a2","message":{"id":"m1","content":[{"type":"tool_use","id":"t1","name":"Edit","input":{"file_path":"/Users/sam/Developer/relay/internal/session/session.go","old_string":"a","new_string":"b\nc"}}]}}`,
		`{"type":"user","uuid":"u4","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"t1","content":"ok"}]},"toolUseResult":{"structuredPatch":[{"lines":[" x","-a","+b","+c"]}]}}`,
		`{"type":"assistant","uuid":"a3","message":{"id":"m2","content":[{"type":"tool_use","id":"t2","name":"Bash","input":{"command":"go test ./..."}}]}}`,
		`not json at all`,
		`{"type":"api-request","params":{}}`,
	}, "\n")
	if err := os.WriteFile(filepath.Join(folder, "c1.jsonl"), []byte(history), 0o600); err != nil {
		t.Fatal(err)
	}
	told := &record{}
	c := &Chat{Dir: "/Users/sam/Developer/relay", Home: home, to: told}
	c.asks, c.streamed, c.block = map[string]request{}, map[string]bool{}, map[int]string{}
	c.shown, c.steps = map[string]chat.Item{}, map[string]chat.Item{}
	c.history("c1")
	want := []string{
		"user: Make reattach safe.",
		"user: /model haiku",
		"text: Set model to Haiku",
		"text: I'll guard Attach.",
		"tool: Edited internal/session/session.go [ok]",
		// It was cut short, so how it ended is not claimed.
		"tool: Ran go test ./... []",
	}
	if got := told.shown(); !slices.Equal(got, want) {
		t.Errorf("the history is\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	// A search of the same file finds what the person wrote under their name.
	var you []string
	if err := Said(home, c.Dir, "c1", func(who, text string) bool {
		if who == "you" {
			you = append(you, text)
		}
		return true
	}); err != nil || !slices.Equal(you, []string{"Make reattach safe.", "/model haiku"}) {
		t.Errorf("the person is searched as saying %q, %v", you, err)
	}
	if edit := told.items["t1"].Tool; edit.Diff != " x\n-a\n+b\n+c" || edit.Added != 2 || edit.Removed != 1 {
		t.Errorf("the edit is shown as %+v", edit)
	}
	// History is shown, not reported: nothing in it happened just now.
	if len(told.reports) != 0 || len(told.states) != 0 {
		t.Errorf("history reported %v and states %q", told.kinds(), told.states)
	}
	// A conversation ID that could be read as a path names no file.
	c.history("../../etc/passwd")
}

func TestClaudeCodeIsStartedWithoutItsScreenAndAsksThroughRelay(t *testing.T) {
	argv, err := Launch{Executable: "/opt/homebrew/bin/claude", Settings: "/tmp/s.json", Mode: "manual", Model: "haiku", Resume: "c1"}.ChatArgv()
	want := []string{"/opt/homebrew/bin/claude", "--print", "--verbose", "--input-format", "stream-json", "--output-format", "stream-json",
		"--include-partial-messages", "--replay-user-messages", "--include-hook-events", "--prompt-suggestions", "--forward-subagent-text", "--permission-prompt-tool", "stdio", allowSkippingFlag,
		"--settings", "/tmp/s.json", "--permission-mode", "manual", "--model", "haiku", "--resume", "c1"}
	if err != nil || !slices.Equal(argv, want) {
		t.Errorf("started with %q, %v\nwant %q", argv, err, want)
	}
	if _, err := (Launch{Executable: "/opt/homebrew/bin/claude", Settings: "/tmp/s.json", Mode: "everything"}).ChatArgv(); err == nil {
		t.Error("a mode Relay does not offer was accepted")
	}
	// The settings for this hold the one allow rule and nothing that runs.
	settings, err := ChatSettings("/Applications/Relay.app/Contents/Helpers/relay")
	if err != nil || strings.Contains(string(settings), "hooks") || strings.Contains(string(settings), "statusLine") ||
		!strings.Contains(string(settings), `Bash('/Applications/Relay.app/Contents/Helpers/relay' task *)`) || !strings.Contains(string(settings), `"showThinkingSummaries": true`) {
		t.Errorf("settings = %s, %v", settings, err)
	}
}

// A background task that finishes after a turn wakes Claude Code, which
// starts a turn of its own with no message from the person. Recorded from
// Claude Code 2.1: the session works through that turn, not done.
func TestATurnClaudeCodeStartsItselfIsWorking(t *testing.T) {
	told, _ := play(t, "woken.ndjson", nil)
	if got, want := strings.Join(told.states, " "), "done working done"; got != want {
		t.Errorf("states %q, want %q", got, want)
	}
	ended := 0
	for _, kind := range told.kinds() {
		if kind == events.TurnEnded {
			ended++
		}
	}
	if ended != 2 {
		t.Errorf("turns ended %d times, want 2: %v", ended, told.kinds())
	}
}
