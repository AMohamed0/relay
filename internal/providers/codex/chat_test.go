package codex

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/AMohamed0/relay/internal/chat"
	"github.com/AMohamed0/relay/internal/events"
	"github.com/AMohamed0/relay/internal/usage"
)

// The recordings in testdata are what Codex CLI 0.177.4 wrote to Relay's
// probe over "codex app-server", cut down to the lines that matter and with
// every path and ID replaced by a stand-in. Where a recording holds answers
// to requests, their IDs are the ones the driver gives its own requests in
// the test. What no recording covers is written here the way that version's
// schema gives it, and the test says so.

var clock = time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)

// recorder is the sink a test gives the driver: a real host, which keeps the
// conversation the way the window is shown it, with every state, report and
// reading kept beside it.
type recorder struct {
	*chat.Host
	mu      sync.Mutex
	states  []chat.State
	reports []events.Event
	limits  [][]usage.Reading
}

func (r *recorder) State(s chat.State) {
	r.mu.Lock()
	r.states = append(r.states, s)
	r.mu.Unlock()
	r.Host.State(s)
}

func (r *recorder) kinds() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var kinds []string
	for _, e := range r.reports {
		kinds = append(kinds, string(e.Kind))
	}
	return kinds
}

func names(kinds ...events.Kind) []string {
	var all []string
	for _, kind := range kinds {
		all = append(all, string(kind))
	}
	return all
}

func (r *recorder) report(kind events.Kind) events.Event {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, e := range r.reports {
		if e.Kind == kind {
			return e
		}
	}
	return events.Event{}
}

func (r *recorder) status() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var all []string
	for _, s := range r.states {
		word := s.Status
		if s.Kind != "" {
			word += ":" + s.Kind
		}
		// The host tells a state once, however often the driver says it.
		if len(all) == 0 || all[len(all)-1] != word {
			all = append(all, word)
		}
	}
	return all
}

// outline says each item of the conversation in a line.
func (r *recorder) outline() []string {
	var all []string
	for _, item := range r.Snapshot().Items {
		line := item.Kind + ": " + item.Text
		switch {
		case item.Tool != nil:
			line = fmt.Sprintf("%s %s [%s]", item.Tool.Verb, item.Tool.Title, item.Tool.Status)
		case item.Ask != nil:
			line = fmt.Sprintf("%s: %s = %q", item.Ask.Title, item.Ask.Detail, item.Ask.Answer)
		}
		if item.Parent != "" {
			line = "  " + line
		}
		if !item.Done {
			line += " ..."
		}
		all = append(all, line)
	}
	return all
}

func (r *recorder) item(id string) chat.Item {
	for _, item := range r.Snapshot().Items {
		if item.ID == id {
			return item
		}
	}
	return chat.Item{}
}

// driver returns a Chat that reports to a recorder and writes to a buffer,
// as Run sets one up, with no Codex behind it.
func driver(launch Launch) (*Chat, *recorder, *bytes.Buffer) {
	rec := &recorder{Host: &chat.Host{Now: func() time.Time { return clock }}}
	rec.Record = func(e events.Event) {
		rec.mu.Lock()
		rec.reports = append(rec.reports, e)
		rec.mu.Unlock()
	}
	rec.Limits = func(readings []usage.Reading) {
		rec.mu.Lock()
		rec.limits = append(rec.limits, readings)
		rec.mu.Unlock()
	}
	if launch.Executable == "" {
		launch.Executable = "/opt/homebrew/bin/codex"
	}
	if launch.Sandbox == "" {
		launch.Sandbox = "workspace-write"
	}
	c := &Chat{Launch: launch, Dir: "/Users/sam/project", Now: func() time.Time { return clock }}
	c.attach(rec)
	wrote := &bytes.Buffer{}
	c.stdin = wrote
	return c, rec, wrote
}

// midway returns a driver whose thread is open, as it is after the start.
func midway(thread string) (*Chat, *recorder, *bytes.Buffer) {
	c, rec, wrote := driver(Launch{})
	c.thread, c.root, c.ready = thread, c.Dir, true
	return c, rec, wrote
}

// recording reads the lines Codex wrote in one recording.
func recording(t *testing.T, name string) [][]byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return bytes.SplitAfter(bytes.TrimRight(data, "\n"), []byte("\n"))
}

// head reads which line of Codex's this is: the method it names, and the
// request of Relay's it answers, if it is an answer.
func head(line []byte) (method string, answers int) {
	var m struct {
		ID     *int   `json:"id"`
		Method string `json:"method"`
	}
	_ = json.Unmarshal(line, &m)
	if m.Method == "" && m.ID != nil {
		answers = *m.ID
	}
	return m.Method, answers
}

// sent returns the lines the driver wrote since it was last asked.
func sent(wrote *bytes.Buffer) []string {
	defer wrote.Reset()
	if wrote.Len() == 0 {
		return nil
	}
	return strings.Split(strings.TrimRight(wrote.String(), "\n"), "\n")
}

func same(t *testing.T, what string, got, want []string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("%s:\n got  %s\n want %s", what, strings.Join(got, "\n      "), strings.Join(want, "\n      "))
	}
}

const (
	threadEdit      = "01900000-0000-7000-8000-000000000001"
	threadInterrupt = "01900000-0000-7000-8000-000000000008"
	threadApprovals = "01900000-0000-7000-8000-000000000011"
	threadHelper    = "01900000-0000-7000-8000-000000000016"
	threadSignedOut = "01900000-0000-7000-8000-000000000021"
)

func TestANewConversationOpensAThreadThatAlwaysAsks(t *testing.T) {
	c, rec, wrote := driver(Launch{Sandbox: "read-only", Model: "gpt-6-luna"})
	lines := recording(t, "start.ndjson")
	c.begin()
	same(t, "the greeting", sent(wrote), []string{
		`{"id":1,"method":"initialize","params":{"capabilities":{"experimentalApi":true,"requestAttestation":false},"clientInfo":{"name":"relay","title":"Relay","version":"1"}}}`,
	})
	if got := rec.status(); len(got) != 0 {
		t.Errorf("states before the thread is open = %q, want none", got)
	}
	c.read(lines[0])
	same(t, "after the greeting", sent(wrote), []string{
		`{"method":"initialized"}`,
		`{"id":2,"method":"account/rateLimits/read","params":{"excludeResetCreditDetails":true}}`,
		`{"id":3,"method":"thread/start","params":{"approvalPolicy":"on-request","cwd":"/Users/sam/project","model":"gpt-6-luna","sandbox":"read-only"}}`,
	})
	for _, line := range lines[1:] {
		c.read(line)
	}
	started := rec.report(events.SessionStarted)
	if started.Session != threadEdit || !events.SafeID(started.Session) || started.Detail != "startup" || started.Provider != Provider || started.Digest == "" {
		t.Errorf("the session started as %+v, want the thread's ID, safe to hand back", started)
	}
	same(t, "states", rec.status(), []string{chat.StatusIdle})
	// The limits are read the way Usage reads them.
	if len(rec.limits) != 1 || len(rec.limits[0]) != 2 {
		t.Fatalf("limits = %+v, want the one answer's two windows", rec.limits)
	}
	week := rec.limits[0][1]
	if week.Key != usage.Week || week.Left != 65 || !week.Verified || !week.Read.Equal(clock) || len(week.Account) != 12 || week.Provider != Provider {
		t.Errorf("the week = %+v, want 65%% left, under the account's fingerprint", week)
	}
	same(t, "only looks up models, skills and what the account can do", sent(wrote), []string{
		`{"id":4,"method":"model/list","params":{}}`,
		`{"id":5,"method":"skills/list","params":{"cwds":["/Users/sam/project"]}}`,
		`{"id":1048577,"method":"experimentalFeature/list","params":{}}`,
	})
	if len(rec.Snapshot().Items) != 0 {
		t.Error("a new conversation showed something nobody asked for")
	}
}

func TestAMessageSentWhileCodexStartsIsKeptAndSentOnce(t *testing.T) {
	c, rec, wrote := driver(Launch{Effort: "low"})
	lines := recording(t, "start.ndjson")
	c.begin()
	if err := c.Send("hello"); err != nil {
		t.Fatal(err)
	}
	for _, line := range lines {
		c.read(line)
	}
	all := sent(wrote)
	want := `{"id":6,"method":"turn/start","params":{"effort":"low","input":[{"text":"hello","type":"text"}],"summary":"auto","threadId":"` + threadEdit + `"}}`
	if len(all) != 8 || all[7] != want {
		t.Errorf("wrote %q, want the held message last, as %s", all, want)
	}
	same(t, "states", rec.status(), []string{chat.StatusIdle, chat.StatusWorking})
	if err := c.Send("  "); err == nil {
		t.Error("an empty message was sent")
	}
}

func TestCarryingOnShowsTheEarlierConversationFromCodex(t *testing.T) {
	c, rec, wrote := driver(Launch{Resume: threadEdit})
	lines := recording(t, "resume.ndjson")
	c.begin()
	sent(wrote)
	c.read(lines[0])
	all := sent(wrote)
	want := `{"id":3,"method":"thread/resume","params":{"approvalPolicy":"on-request","cwd":"/Users/sam/project","excludeTurns":true,"sandbox":"workspace-write","threadId":"` + threadEdit + `"}}`
	if len(all) != 3 || all[2] != want {
		t.Errorf("wrote %q, want the thread taken up with %s", all, want)
	}
	// The thread is open, and the first page of its turns is asked for.
	c.read(lines[1])
	c.read(lines[2])
	same(t, "the first page", sent(wrote), []string{
		`{"id":4,"method":"thread/turns/list","params":{"itemsView":"full","sortDirection":"asc","threadId":"` + threadEdit + `"}}`,
	})
	if got := rec.status(); len(got) != 0 {
		t.Errorf("states before the history is shown = %q, want none", got)
	}
	// Codex gave one turn and said where the next page starts.
	c.read(lines[3])
	var next struct {
		ID     int `json:"id"`
		Params struct {
			Cursor string `json:"cursor"`
		} `json:"params"`
	}
	all = sent(wrote)
	if len(all) != 1 || json.Unmarshal([]byte(all[0]), &next) != nil || next.ID != 5 || !strings.Contains(next.Params.Cursor, `"rolloutOrdinal":1`) {
		t.Fatalf("wrote %q, want the next page asked for from where the first ended", all)
	}
	c.read(lines[4])
	same(t, "the earlier conversation", rec.outline(), []string{
		"user: Use apply_patch to create note.txt containing the single line hello. Then run the shell command `cat note.txt`. Then use apply_patch to change hello to world in note.txt. Then say done. Do not do anything else.",
		"Wrote note.txt [ok]",
		"Ran cat note.txt [ok]",
		"Edited note.txt [ok]",
		"text: done",
		"user: Run the shell command `sleep 6` and then say done. Do not do anything else.",
		"user: Also say the word banana at the very end.",
		"Ran sleep 6 [ok]",
		"text: done banana",
	})
	first := rec.Snapshot().Items[0]
	if first.AtMs != 1797296995930 {
		t.Errorf("the first message is shown at %d, want when it was sent", first.AtMs)
	}
	same(t, "reports", rec.kinds(), names(events.SessionStarted))
	if rec.report(events.SessionStarted).Detail != "resume" {
		t.Errorf("the session started as %+v, want a resume", rec.report(events.SessionStarted))
	}
	same(t, "states", rec.status(), []string{chat.StatusIdle})
	same(t, "only looks up models, skills and what the account can do after the last page", sent(wrote), []string{
		`{"id":6,"method":"model/list","params":{}}`,
		`{"id":7,"method":"skills/list","params":{"cwds":["/Users/sam/project"]}}`,
		`{"id":1048577,"method":"experimentalFeature/list","params":{}}`,
	})
}

func TestATurnShowsItsStepsAndReportsThem(t *testing.T) {
	c, rec, wrote := driver(Launch{})
	c.begin()
	for _, line := range recording(t, "start.ndjson") {
		c.read(line)
	}
	sent(wrote)
	if err := c.Send("Make the note."); err != nil {
		t.Fatal(err)
	}
	same(t, "the message", sent(wrote), []string{
		`{"id":6,"method":"turn/start","params":{"input":[{"text":"Make the note.","type":"text"}],"summary":"auto","threadId":"` + threadEdit + `"}}`,
	})
	for _, line := range recording(t, "edit.ndjson") {
		c.read(line)
	}
	same(t, "the conversation", rec.outline(), []string{
		"user: Use apply_patch to create note.txt containing the single line hello. Then run the shell command `cat note.txt`. Then use apply_patch to change hello to world in note.txt. Then say done. Do not do anything else.",
		"Wrote note.txt [ok]",
		"Ran cat note.txt [ok]",
		"Edited note.txt [ok]",
		"text: done",
	})
	items := rec.Snapshot().Items
	if wrote := items[1].Tool; wrote.Diff != "+hello" || wrote.Added != 1 || wrote.Removed != 0 {
		t.Errorf("the new file = %+v, want its one line added", wrote)
	}
	if ran := items[2].Tool; ran.Output != "hello" {
		t.Errorf("the command printed %q, want hello", ran.Output)
	}
	if edited := items[3].Tool; edited.Diff != "-hello\n+world" || edited.Added != 1 || edited.Removed != 1 {
		t.Errorf("the edit = %+v, want one line out and one in", edited)
	}
	same(t, "reports", rec.kinds()[1:], names(
		events.PromptSubmitted,
		events.ToolStarted, events.ToolFinished, events.ToolStarted, events.ToolFinished, events.ToolStarted, events.ToolFinished,
		events.TurnEnded,
	))
	turn := "01900000-0000-7000-8000-000000000002"
	if ended := rec.report(events.TurnEnded); ended.Result != "done" || ended.Turn != turn || ended.Session != threadEdit {
		t.Errorf("the turn ended as %+v, want Codex's last words", ended)
	}
	if tool := rec.report(events.ToolStarted); tool.Tool != "apply_patch" || tool.ToolUse != items[1].ID || tool.Turn != turn {
		t.Errorf("the first step was reported as %+v", tool)
	}
	same(t, "states", rec.status(), []string{chat.StatusIdle, chat.StatusWorking, chat.StatusDone})
	// A change Codex sends to one limit is filed under the account that the
	// whole answer was for.
	if len(rec.limits) != 3 {
		t.Fatalf("%d readings of the limits, want the one asked for and the two Codex sent", len(rec.limits))
	}
	if whole, change := rec.limits[0], rec.limits[2]; len(change) != 2 || change[1].Account != whole[1].Account || change[1].Key != usage.Week || change[1].Left != 65 || change[1].Group != "" {
		t.Errorf("a changed limit read as %+v, want it filed like %+v", change, whole)
	}
}

func TestAMessageDuringATurnJoinsItAndStoppingEndsIt(t *testing.T) {
	c, rec, wrote := midway(threadInterrupt)
	turn := "01900000-0000-7000-8000-000000000007"
	for _, line := range recording(t, "interrupt.ndjson") {
		// The answers in the recording are to these three requests.
		switch _, answers := head(line); answers {
		case 1:
			if err := c.Send("Count."); err != nil {
				t.Fatal(err)
			}
		case 2:
			if err := c.Send("Say the word kiwi."); err != nil {
				t.Fatal(err)
			}
			if all := sent(wrote); len(all) != 2 || !strings.Contains(all[1], `"id":2,"method":"turn/start"`) {
				t.Errorf("wrote %q, want the second message sent the way the first was", all)
			}
		case 3:
			if err := c.Interrupt(); err != nil {
				t.Fatal(err)
			}
			same(t, "the stop", sent(wrote), []string{
				`{"id":3,"method":"turn/interrupt","params":{"threadId":"` + threadInterrupt + `","turnId":"` + turn + `"}}`,
			})
		}
		c.read(line)
	}
	same(t, "the conversation", rec.outline(), []string{
		"user: Run the shell command `for i in 1 2 3 4 5 6 7 8; do echo tick $i; sleep 5; done` as one command and then say done. Do not do anything else.",
		// Codex says nothing more of a command the turn left behind.
		"Ran for i in 1 2 3 4 5 6 7 8; do echo tick $i; sleep 5; done [failed]",
		"user: Say the word kiwi.",
		"notice: Stopped.",
	})
	// What the command printed after the turn ended is not added.
	if ran := rec.Snapshot().Items[1].Tool; ran.Output != "tick 2\n" {
		t.Errorf("the command printed %q, want only what came during the turn", ran.Output)
	}
	same(t, "reports", rec.kinds(), names(
		events.PromptSubmitted, events.ToolStarted, events.PromptSubmitted, events.Interrupted,
	))
	if stopped := rec.report(events.Interrupted); stopped.Detail != "stopped by the person" || stopped.Turn != turn {
		t.Errorf("the stop was reported as %+v", stopped)
	}
	same(t, "states", rec.status(), []string{chat.StatusWorking, chat.StatusDone})
	// With no turn there is nothing to stop.
	if err := c.Interrupt(); err != nil || len(sent(wrote)) != 0 {
		t.Errorf("stopping at rest wrote something or failed: %v", err)
	}
}

// A push is named when it starts, asked about or not, so that a crash during
// it is not taken for a safe one. The rest of the command may hold a secret.
func TestAPushIsNamedWhenItStarts(t *testing.T) {
	c, rec, _ := midway(threadApprovals)
	for _, line := range recording(t, "approvals.ndjson") {
		c.read(bytes.ReplaceAll(line, []byte("touch probe.txt"), []byte("git push https://sam:token@example.com/x")))
	}
	var began []string
	for _, e := range rec.reports {
		if e.Kind == events.ToolStarted {
			began = append(began, e.Tool+": "+e.Detail)
		}
	}
	same(t, "the steps", began, []string{"apply_patch: ", "Bash: git push"})
}

func TestApprovalsWaitForThePersonAndCarryTheirAnswer(t *testing.T) {
	c, rec, wrote := midway(threadApprovals)
	for _, line := range recording(t, "approvals.ndjson") {
		c.read(line)
		switch method, _ := head(line); method {
		case "item/fileChange/requestApproval":
			if all := sent(wrote); len(all) != 0 {
				t.Fatalf("Relay answered by itself: %q", all)
			}
			ask := rec.item("ask:0")
			// The prompt reads as in Codex's terminal, with the change itself.
			want := chat.Ask{Kind: chat.AskPermission, Title: "Asks before changing", Detail: "note.txt", Diff: "+hello",
				Prompt: "Would you like to make the following edits?", Reason: "Tell Codex what to do differently", Options: []chat.Option{
					{ID: "allow", Label: "Yes, proceed", Style: chat.StyleAllow, Default: true, Key: "y"},
					{ID: "always", Label: "Yes, and don't ask again for these files", Style: chat.StyleAlways, Key: "a"},
					{ID: "cancel", Label: "No, and tell Codex what to do differently", Style: chat.StyleDeny, Key: "n"},
				}}
			if ask.Kind != chat.KindAsk || ask.Done || fmt.Sprint(*ask.Ask) != fmt.Sprint(want) {
				t.Errorf("the ask = %+v, want %+v", ask.Ask, want)
			}
			if state := rec.Snapshot().State; state.Status != chat.StatusBlocked || state.Kind != "permission" {
				t.Errorf("state = %+v, want blocked on a permission", state)
			}
			asked := rec.report(events.ApprovalRequested)
			if asked.Detail != "note.txt" || asked.Tool != "apply_patch" || asked.ToolUse != "exec-10000000-0000-4000-8000-000000000006" {
				t.Errorf("the approval was reported as %+v", asked)
			}
			if err := c.Answer(chat.Command{Ask: "ask:1", Option: "allow"}); err == nil {
				t.Error("an answer to an ask nobody made was taken")
			}
			if err := c.Answer(chat.Command{Ask: "ask:0", Option: "maybe"}); err == nil || len(sent(wrote)) != 0 {
				t.Errorf("an answer Codex does not offer was passed on: %v", err)
			}
			if err := c.Answer(chat.Command{Ask: "ask:0", Option: "always"}); err != nil {
				t.Fatal(err)
			}
			same(t, "the answer", sent(wrote), []string{`{"id":0,"result":{"decision":"acceptForSession"}}`})
			if ask := rec.item("ask:0"); !ask.Done || ask.Ask.Answer != "Yes, and don't ask again for these files" {
				t.Errorf("the answered ask = %+v", ask.Ask)
			}
			if state := rec.Snapshot().State; state.Status != chat.StatusWorking {
				t.Errorf("state = %+v, want working again", state)
			}
			if err := c.Answer(chat.Command{Ask: "ask:0", Option: "allow"}); err == nil || err.Error() != "Codex is no longer waiting for that answer" {
				t.Errorf("a second answer: %v", err)
			}
		case "item/commandExecution/requestApproval":
			ask := rec.item("ask:1")
			if ask.Ask.Title != "Asks before running" || ask.Ask.Detail != "touch probe.txt" || ask.Ask.Prompt != "Would you like to run the following command?" ||
				ask.Ask.Note != "Reason: Do you want to allow creating probe.txt with touch outside the sandbox?" {
				t.Errorf("the ask = %+v, want the command and Codex's reason", ask.Ask)
			}
			// The answers are the decisions Codex listed for this command, in
			// its order and its terminal's words. It listed no "for this
			// session" and no plain no, so neither is offered.
			var offered []string
			for _, o := range ask.Ask.Options {
				offered = append(offered, o.Label)
			}
			same(t, "the answers offered", offered, []string{"Yes, proceed", "Yes, and don't ask again for commands that start with `touch probe.txt`", "No, and tell Codex what to do differently"})
			for _, missing := range []string{"always", "deny"} {
				if err := c.Answer(chat.Command{Ask: "ask:1", Option: missing}); err == nil || len(sent(wrote)) != 0 {
					t.Errorf("an answer Codex does not offer was passed on: %v", err)
				}
			}
			if err := c.Answer(chat.Command{Ask: "ask:1", Option: "cancel"}); err != nil {
				t.Fatal(err)
			}
			same(t, "the answer", sent(wrote), []string{`{"id":1,"result":{"decision":"cancel"}}`})
		}
	}
	same(t, "the conversation", rec.outline(), []string{
		"user: Use apply_patch to create note.txt containing the single line hello, asking for approval if the sandbox requires it. Then say done. Do not do anything else.",
		"Wrote note.txt [ok]",
		`Asks before changing: note.txt = "Yes, and don't ask again for these files"`,
		"text: done",
		"user: Run the shell command `touch probe.txt` outside the sandbox by requesting escalated permissions for it. If it is declined, just say declined. Do not do anything else.",
		// Before the command Codex began a message and left it empty. It is not shown.
		"Ran touch probe.txt [denied]",
		`Asks before running: touch probe.txt = "No, and tell Codex what to do differently"`,
		"text: declined",
	})
	same(t, "reports", rec.kinds(), names(
		events.PromptSubmitted, events.ToolStarted, events.ApprovalRequested, events.ToolFinished, events.TurnEnded,
		events.PromptSubmitted, events.ToolStarted, events.ApprovalRequested, events.ToolFailed, events.TurnEnded,
	))
	same(t, "states", rec.status(), []string{
		chat.StatusWorking, "blocked:permission", chat.StatusWorking, chat.StatusDone,
		chat.StatusWorking, "blocked:permission", chat.StatusWorking, chat.StatusDone,
	})
	if len(sent(wrote)) != 0 {
		t.Error("something else was written")
	}
}

func TestAnAskCodexNoLongerWaitsOnIsSettled(t *testing.T) {
	c, rec, wrote := midway(threadApprovals)
	for _, line := range recording(t, "approvals.ndjson") {
		c.read(line)
		// Nobody answers, and Codex says the request is over.
		if method, _ := head(line); method == "serverRequest/resolved" {
			break
		}
	}
	if ask := rec.item("ask:0"); !ask.Done || ask.Ask.Answer != "No longer needed" {
		t.Errorf("the ask = %+v, want it settled", ask.Ask)
	}
	if state := rec.Snapshot().State; state.Status != chat.StatusWorking {
		t.Errorf("state = %+v, want working", state)
	}
	if err := c.Answer(chat.Command{Ask: "ask:0", Option: "allow"}); err == nil || len(sent(wrote)) != 0 {
		t.Errorf("a settled ask was answered: %v", err)
	}
}

func TestAHelperIsOneStepWithItsWorkUnderIt(t *testing.T) {
	c, rec, _ := midway(threadHelper)
	helper := "01900000-0000-7000-8000-000000000019"
	for _, line := range recording(t, "helper.ndjson") {
		c.read(line)
		// The helper's own turn ending is not the end of the person's.
		if got := rec.Snapshot().State.Status; got == chat.StatusDone && !bytes.Contains(line, []byte(`"turn":{"id":"01900000-0000-7000-8000-000000000017"`)) {
			t.Fatalf("the turn was called done after %s", line)
		}
	}
	same(t, "the conversation", rec.outline(), []string{
		"user: Spawn one sub-agent and have it reply with just the word pong. Wait for it, then tell me what it said. Do not do anything else.",
		"Delegated pong [ok]",
		"  text: pong",
		"text: pong",
	})
	if under := rec.Snapshot().Items[2]; under.Parent != "agent:"+helper {
		t.Errorf("the helper's reply is under %q, want its own step", under.Parent)
	}
	same(t, "reports", rec.kinds(), names(
		events.PromptSubmitted, events.HelperStarted, events.HelperEnded, events.TurnEnded,
	))
	if started := rec.report(events.HelperStarted); started.Helper != helper || started.Session != threadHelper {
		t.Errorf("the helper was reported as %+v", started)
	}
	if ended := rec.report(events.TurnEnded); ended.Result != "pong" {
		t.Errorf("the turn ended as %+v", ended)
	}
	same(t, "states", rec.status(), []string{chat.StatusWorking, chat.StatusDone})
}

func TestATurnWithNobodySignedInSaysHowToSignIn(t *testing.T) {
	c, rec, _ := midway(threadSignedOut)
	for _, line := range recording(t, "signedout.ndjson") {
		c.read(line)
	}
	same(t, "the conversation", rec.outline(), []string{"user: hi", "notice: " + signedOut})
	want := chat.State{Status: chat.StatusError, Kind: "auth", Message: "Codex is signed out. Run codex in Terminal, sign in, then send your message again."}
	if state := rec.Snapshot().State; state != want {
		t.Errorf("state = %+v, want %+v", state, want)
	}
	same(t, "reports", rec.kinds(), names(events.PromptSubmitted, events.TurnFailed))
}

// say feeds the driver a notice the way the schema gives it.
func say(c *Chat, method, params string) {
	c.read([]byte(`{"method":"` + method + `","params":` + params + `}` + "\n"))
}

const here = `"threadId":"` + threadEdit + `","turnId":"01900000-0000-7000-8000-000000000002"`

// No turn at the effort the recordings were allowed made Codex reason, so
// this is the schema's word for it, not a recording.
func TestThinkingIsTheSummaryAndNeverTheReasoningItself(t *testing.T) {
	c, rec, _ := midway(threadEdit)
	say(c, "turn/started", `{`+here+`,"turn":{"id":"01900000-0000-7000-8000-000000000002","status":"inProgress"}}`)
	say(c, "item/started", `{`+here+`,"item":{"type":"reasoning","id":"rs_1","summary":[],"content":[]}}`)
	if len(rec.Snapshot().Items) != 0 {
		t.Error("a thought was shown before there was any of it")
	}
	say(c, "item/reasoning/summaryPartAdded", `{`+here+`,"itemId":"rs_1","summaryIndex":0}`)
	say(c, "item/reasoning/summaryTextDelta", `{`+here+`,"itemId":"rs_1","summaryIndex":0,"delta":"Reading "}`)
	say(c, "item/reasoning/textDelta", `{`+here+`,"itemId":"rs_1","contentIndex":0,"delta":"SECRET"}`)
	say(c, "item/reasoning/summaryTextDelta", `{`+here+`,"itemId":"rs_1","summaryIndex":0,"delta":"the file"}`)
	say(c, "item/reasoning/summaryPartAdded", `{`+here+`,"itemId":"rs_1","summaryIndex":1}`)
	say(c, "item/reasoning/summaryTextDelta", `{`+here+`,"itemId":"rs_1","summaryIndex":1,"delta":"Planning"}`)
	same(t, "while thinking", rec.outline(), []string{"thinking: Reading the file\n\nPlanning ..."})
	say(c, "item/completed", `{`+here+`,"item":{"type":"reasoning","id":"rs_1","summary":["Reading the file","Planning"],"content":["SECRET"]}}`)
	thought := rec.item("rs_1")
	if !thought.Done || thought.TookMs == 0 || strings.Contains(thought.Text, "SECRET") {
		t.Errorf("the thought = %+v, want it finished, timed and without the reasoning itself", thought)
	}
	// A thought that was not streamed is shown whole, by its summary.
	say(c, "item/completed", `{`+here+`,"item":{"type":"reasoning","id":"rs_2","summary":["Checking"],"content":["SECRET"],"startedAtMs":1000,"completedAtMs":3500}}`)
	if whole := rec.item("rs_2"); whole.Text != "Checking" || !whole.Done || whole.TookMs != 2500 {
		t.Errorf("the whole thought = %+v", whole)
	}
	// One with no summary is nothing to show.
	say(c, "item/completed", `{`+here+`,"item":{"type":"reasoning","id":"rs_3","summary":[],"content":["SECRET"]}}`)
	if len(rec.Snapshot().Items) != 2 {
		t.Errorf("items = %q, want the two thoughts", rec.outline())
	}
}

// Codex only asks questions in its plan mode, which Relay does not start,
// so this is the schema's word for it, not a recording.
func TestAQuestionIsPutToThePersonAndAnsweredInCodexsForm(t *testing.T) {
	c, rec, wrote := midway(threadEdit)
	c.read([]byte(`{"method":"item/tool/requestUserInput","id":7,"params":{` + here + `,"itemId":"call_1","isBlocking":true,"questions":[` +
		`{"id":"colour","header":"Colour","question":"Which colour?","isOther":false,"options":[{"label":"Blue","description":"Calm"},{"label":"Red","description":"Loud"}]},` +
		`{"id":"name","header":"Name","question":"What is it called?","isOther":true,"options":null}]}}`))
	ask := rec.item("ask:7")
	want := []chat.Question{
		{ID: "colour", Header: "Colour", Text: "Which colour?", Options: []chat.Option{{ID: "Blue", Label: "Blue", Hint: "Calm"}, {ID: "Red", Label: "Red", Hint: "Loud"}}},
		{ID: "name", Header: "Name", Text: "What is it called?"},
	}
	if ask.Ask == nil || ask.Ask.Kind != chat.AskQuestion || ask.Ask.Title != "Has a question" || fmt.Sprint(ask.Ask.Questions) != fmt.Sprint(want) || len(ask.Ask.Options) != 0 {
		t.Fatalf("the ask = %+v, want the two questions", ask.Ask)
	}
	if state := rec.Snapshot().State; state.Status != chat.StatusBlocked || state.Kind != "question" {
		t.Errorf("state = %+v, want blocked on a question", state)
	}
	if err := c.Answer(chat.Command{Ask: "ask:7"}); err == nil || len(sent(wrote)) != 0 {
		t.Errorf("an answer that says nothing was passed on: %v", err)
	}
	if err := c.Answer(chat.Command{Ask: "ask:7", Answers: map[string][]string{"colour": {"Blue"}}, Text: " Relay "}); err != nil {
		t.Fatal(err)
	}
	same(t, "the answer", sent(wrote), []string{`{"id":7,"result":{"answers":{"colour":{"answers":["Blue"]},"name":{"answers":["Relay"]}}}}`})
	if ask := rec.item("ask:7"); !ask.Done || ask.Ask.Answer != "Blue · Relay" {
		t.Errorf("the answered ask = %+v", ask.Ask)
	}
}

// Requests for more access and the two older requests were not seen live.
// These are the schema's forms of them.
func TestTheOtherApprovalsAreAnsweredInTheirOwnWords(t *testing.T) {
	c, rec, wrote := midway(threadEdit)
	access := `{"fileSystem":{"read":null,"write":["/Users/sam/project/out","/Users/sam/other"],"entries":null},"network":{"enabled":true}}`
	more := func(id string) {
		c.read([]byte(`{"method":"item/permissions/requestApproval","id":` + id + `,"params":{` + here + `,"itemId":"call_1","cwd":"/Users/sam/project","startedAtMs":1,"reason":"To publish the build.","permissions":` + access + `}}`))
	}
	more("10")
	if ask := rec.item("ask:10").Ask; ask.Title != "Asks before using more access" || ask.Detail != "Write out\nWrite /Users/sam/other\nUse the network" || ask.Note != "Reason: To publish the build." || len(ask.Options) != 4 || ask.Options[1].Label != "Yes, grant for this turn with strict auto review" {
		t.Errorf("the ask = %+v", ask)
	}
	more(`"eleven"`)
	c.read([]byte(`{"method":"execCommandApproval","id":12,"params":{"conversationId":"` + threadEdit + `","callId":"call_2","command":["/bin/zsh","-lc","rm -r build"],"cwd":"/Users/sam/project","parsedCmd":[],"reason":null}}`))
	if ask := rec.item("ask:12").Ask; ask.Title != "Asks before running" || ask.Detail != "rm -r build" {
		t.Errorf("the ask = %+v", ask)
	}
	c.read([]byte(`{"method":"applyPatchApproval","id":13,"params":{"conversationId":"` + threadEdit + `","callId":"call_3","fileChanges":{"/Users/sam/project/b.txt":{"type":"add","content":"b"},"/Users/sam/project/a.txt":{"type":"delete","content":"a"}},"reason":null,"grantRoot":null}}`))
	if ask := rec.item("ask:13").Ask; ask.Title != "Asks before changing" || ask.Detail != "a.txt\nb.txt" {
		t.Errorf("the ask = %+v", ask)
	}
	c.read([]byte(`{"method":"item/commandExecution/requestApproval","id":14,"params":{` + here + `,"itemId":"call_4","startedAtMs":1,"command":null,"networkApprovalContext":{"host":"example.com","protocol":"https"}}}`))
	if ask := rec.item("ask:14").Ask; ask.Title != "Asks before using the network" || ask.Detail != "https://example.com" || ask.Prompt != `Do you want to approve network access to "example.com"?` || len(ask.Options) != 4 || ask.Options[1].Label != "Yes, and allow this host for this conversation" {
		t.Errorf("the ask = %+v", ask)
	}
	if len(sent(wrote)) != 0 {
		t.Fatal("Relay answered by itself")
	}
	for _, answer := range []struct{ ask, option, text, want string }{
		{"ask:10", "always", "", `{"id":10,"result":{"permissions":` + access + `,"scope":"session"}}`},
		{"ask:eleven", "deny", "", `{"id":"eleven","result":{"permissions":{},"scope":"turn"}}`},
		{"ask:12", "always", "", `{"id":12,"result":{"decision":"approved_for_session"}}`},
		{"ask:13", "deny", "not that one", `{"id":13,"result":{"decision":{"denied":{"rejection":"not that one"}}}}`},
		{"ask:14", "allow", "", `{"id":14,"result":{"decision":"accept"}}`},
	} {
		if err := c.Answer(chat.Command{Ask: answer.ask, Option: answer.option, Text: answer.text}); err != nil {
			t.Fatal(err)
		}
		same(t, "the answer to "+answer.ask, sent(wrote), []string{answer.want})
	}
	if state := rec.Snapshot().State; state.Status != chat.StatusWorking {
		t.Errorf("state = %+v, want working once every ask is answered", state)
	}
	same(t, "states", rec.status(), []string{"blocked:permission", chat.StatusWorking})
}

func TestWhatRelayCannotAnswerIsRefusedAtOnce(t *testing.T) {
	c, rec, wrote := midway(threadEdit)
	c.read([]byte(`{"method":"item/tool/call","id":20,"params":{` + here + `,"callId":"call_1","tool":"lookup","arguments":{}}}`))
	c.read([]byte(`{"method":"account/chatgptAuthTokens/refresh","id":21,"params":{"reason":"unauthorized","previousAccountId":null}}`))
	c.read([]byte(`{"method":"attestation/generate","id":22,"params":null}`))
	same(t, "the refusals", sent(wrote), []string{
		`{"id":20,"error":{"code":-32601,"message":"Relay does not answer item/tool/call"}}`,
		`{"id":21,"error":{"code":-32601,"message":"Relay does not answer account/chatgptAuthTokens/refresh"}}`,
		`{"id":22,"error":{"code":-32601,"message":"Relay does not answer attestation/generate"}}`,
	})
	if len(rec.Snapshot().Items) != 0 || len(rec.status()) != 0 {
		t.Errorf("a refusal showed %q and states %q, want nothing", rec.outline(), rec.status())
	}
	// A tool that fails for no reason the person can see gets a notice.
	c.read([]byte(`{"method":"mcpServer/elicitation/request","id":23,"params":{"threadId":"` + threadEdit + `","turnId":null,"serverName":"docs","mode":"form"}}`))
	same(t, "the refusal", sent(wrote), []string{`{"id":23,"error":{"code":-32601,"message":"Relay does not answer mcpServer/elicitation/request"}}`})
	same(t, "the conversation", rec.outline(), []string{"notice: The MCP server docs asked for something Relay cannot show yet, so it was turned down."})
	// Codex may ask more in a later version. That it did is told.
	c.read([]byte(`{"method":"something/new","id":"x-1","params":{}}`))
	same(t, "the refusal", sent(wrote), []string{`{"id":"x-1","error":{"code":-32601,"message":"Relay does not answer something/new"}}`})
	if all := rec.outline(); all[len(all)-1] != "notice: Codex asked for something this version of Relay cannot show, and was told no: Something new." {
		t.Errorf("an unknown request was told as %q", all[len(all)-1])
	}
}

// The steps below were not in a recording. They are the schema's forms.
func TestTheOtherStepsAreShownAndWhatIsUnknownIsPassedOver(t *testing.T) {
	c, rec, _ := midway(threadEdit)
	begin := func(item string) { say(c, "item/started", `{`+here+`,"item":`+item+`}`) }
	end := func(item string) { say(c, "item/completed", `{`+here+`,"item":`+item+`}`) }
	begin(`{"type":"mcpToolCall","id":"m1","server":"docs","tool":"search","status":"inProgress","arguments":{"q":"x"}}`)
	say(c, "item/mcpToolCall/progress", `{`+here+`,"itemId":"m1","message":"looking"}`)
	end(`{"type":"mcpToolCall","id":"m1","server":"docs","tool":"search","status":"completed","arguments":{"q":"x"},"result":{"content":[{"type":"text","text":"found it"},{"type":"image","data":"…"}]},"error":null}`)
	end(`{"type":"mcpToolCall","id":"m2","server":"docs","tool":"fetch","status":"failed","arguments":{},"result":null,"error":{"message":"no such page"}}`)
	end(`{"type":"dynamicToolCall","id":"d1","namespace":"app","tool":"lookup","status":"completed","success":false,"arguments":{},"contentItems":[{"type":"inputText","text":"nothing"}]}`)
	end(`{"type":"webSearch","id":"w1","query":"relay app","action":{"type":"search","query":"relay app"}}`)
	end(`{"type":"webSearch","id":"w2","query":"","action":{"type":"openPage","url":"https://example.com/page"}}`)
	end(`{"type":"commandExecution","id":"c1","command":"/bin/bash -lc \"grep -n 'a b' \\\"$HOME/x\\\"\"","cwd":"/Users/sam/project","commandActions":[],"status":"completed","exitCode":2,"aggregatedOutput":"nope\n"}`)
	end(`{"type":"collabAgentToolCall","id":"a1","tool":"spawnAgent","status":"completed","senderThreadId":"` + threadEdit + `","receiverThreadIds":["01900000-0000-7000-8000-000000000030"],"prompt":"Check the tests","agentsStates":{}}`)
	say(c, "item/completed", `{"threadId":"01900000-0000-7000-8000-000000000030","turnId":"t","item":{"type":"agentMessage","id":"msg_1","text":"They pass."}}`)
	say(c, "turn/plan/updated", `{`+here+`,"explanation":null,"plan":[{"step":"Read","status":"completed"},{"step":"Fix","status":"inProgress"},{"step":"Test","status":"pending"}]}`)
	say(c, "item/plan/delta", `{`+here+`,"itemId":"p1","delta":"1. Read"}`)
	end(`{"type":"plan","id":"p1","text":"1. Read\n2. Fix"}`)
	end(`{"type":"contextCompaction","id":"x1"}`)
	end(`{"type":"exitedReviewMode","id":"r1","review":"No regressions found."}`)
	// Kinds of item and notice Relay does not know, and what is not Codex's
	// protocol at all.
	begin(`{"type":"hologram","id":"h1","status":{"odd":true},"text":7}`)
	say(c, "thread/somethingNew", `{"threadId":7,"turn":"soon","item":[1,2]}`)
	say(c, "item/completed", `{"threadId":"01900000-0000-7000-8000-000000000099","turnId":"t","item":{"type":"agentMessage","id":"msg_2","text":"From a thread nobody knows."}}`)
	c.read([]byte("not json\n"))
	c.read([]byte(`{"id":99,"result":{}}`))
	same(t, "the conversation", rec.outline(), []string{
		"Used docs: search [ok]",
		"Used docs: fetch [failed]",
		"Used app: lookup [failed]",
		"Searched relay app [ok]",
		"Fetched https://example.com/page [ok]",
		`Ran grep -n 'a b' "$HOME/x" [failed]`,
		"Delegated Check the tests [ok]",
		"  text: They pass.",
		"Updated Plan  [ok]",
		"text: 1. Read\n2. Fix",
		"notice: Codex compacted the conversation.",
		"text: No regressions found.",
	})
	if used := rec.item("m1").Tool; used.Output != "found it" {
		t.Errorf("the tool returned %q", used.Output)
	}
	if failed := rec.item("m2").Tool; failed.Output != "no such page" {
		t.Errorf("the failed tool said %q", failed.Output)
	}
	// The plan is the checklist Codex's terminal titles "Updated Plan".
	if plan := rec.item("plan:01900000-0000-7000-8000-000000000002").Tasks; !slices.Equal(plan, []chat.Task{{Text: "Read", State: chat.TaskDone}, {Text: "Fix", State: chat.TaskActive}, {Text: "Test", State: chat.TaskPending}}) {
		t.Errorf("the plan = %+v", plan)
	}
	if tool := rec.report(events.ToolStarted); tool.Tool != "mcp__docs__search" || tool.ToolUse != "m1" {
		t.Errorf("the tool was reported as %+v", tool)
	}
}

// A turn Codex gives up on for another reason than the account. The form
// is the schema's, with the recorded failure's shape.
func TestAFailedTurnSaysWhyInCodexsWords(t *testing.T) {
	c, rec, _ := midway(threadEdit)
	say(c, "turn/started", `{`+here+`,"turn":{"id":"01900000-0000-7000-8000-000000000002","status":"inProgress"}}`)
	say(c, "item/started", `{`+here+`,"item":{"type":"commandExecution","id":"c1","command":"make","cwd":"/Users/sam/project","commandActions":[],"status":"inProgress"}}`)
	say(c, "item/agentMessage/delta", `{`+here+`,"itemId":"msg_1","delta":"Buil"}`)
	say(c, "turn/completed", `{`+here+`,"turn":{"id":"01900000-0000-7000-8000-000000000002","status":"failed","error":{"message":"You've hit your usage limit.","codexErrorInfo":"usageLimitExceeded","additionalDetails":null}}}`)
	same(t, "the conversation", rec.outline(), []string{
		// What was running or being written when the turn ended is over.
		"Ran make [failed]",
		"text: Buil",
		"notice: You've hit your usage limit.",
	})
	if failed := rec.report(events.TurnFailed); failed.Detail != "You've hit your usage limit." || failed.Turn != "01900000-0000-7000-8000-000000000002" {
		t.Errorf("the failure was reported as %+v", failed)
	}
	same(t, "states", rec.status(), []string{chat.StatusWorking, chat.StatusDone})
	for info, want := range map[string]bool{
		`"unauthorized"`:       true,
		`"usageLimitExceeded"`: false,
		`{"responseStreamDisconnected":{"httpStatusCode":401}}`: true,
		`{"httpConnectionFailed":{"httpStatusCode":503}}`:       false,
		`null`: false,
	} {
		if got := (&failure{Info: json.RawMessage(info)}).unsigned(); got != want {
			t.Errorf("%s read as signed out = %v, want %v", info, got, want)
		}
	}
}

func TestAMessageCodexRefusesIsNotLostInSilence(t *testing.T) {
	c, rec, _ := midway(threadEdit)
	if err := c.Send("hello"); err != nil {
		t.Fatal(err)
	}
	// The refusal is one Codex 0.177.4 gave the probe.
	c.read([]byte(`{"error":{"code":-32600,"message":"Invalid request: unknown variant ` + "`nope`" + `"},"id":1}`))
	same(t, "the conversation", rec.outline(), []string{"notice: Codex did not take the message: Invalid request: unknown variant `nope`"})
	same(t, "states", rec.status(), []string{chat.StatusWorking, chat.StatusDone})
}

func TestALimitForOneModelIsKeptApartFromTheGeneralAllowance(t *testing.T) {
	c, rec, _ := driver(Launch{})
	c.begin()
	for _, line := range recording(t, "start.ndjson") {
		c.read(line)
	}
	// The schema's form of a change to a limit that is metered apart.
	say(c, "account/rateLimits/updated", `{"rateLimits":{"limitId":"codex_other","limitName":"Other model","primary":{"usedPercent":40,"windowDurationMins":300,"resetsAt":1797313848},"secondary":null}}`)
	say(c, "account/rateLimits/updated", `{"rateLimits":{"limitId":"codex","primary":{"usedPercent":140,"windowDurationMins":300}}}`)
	if len(rec.limits) != 2 || len(rec.limits[1]) != 1 {
		t.Fatalf("limits = %+v, want the whole answer and the one change that can be trusted", rec.limits)
	}
	if other := rec.limits[1][0]; other.Group != "Other model" || other.Key != usage.FiveHour || other.Left != 60 || other.Account != rec.limits[0][0].Account {
		t.Errorf("the other limit = %+v, want it in its own group under the same account", other)
	}
}

func TestACommandIsShownAsThePersonWouldReadIt(t *testing.T) {
	for command, want := range map[string]string{
		`/bin/zsh -lc 'cat note.txt'`:           "cat note.txt",
		`/bin/zsh -lc 'echo '\''hi'\'''`:        "echo 'hi'",
		`bash -lc "echo \"$HOME\" \$x"`:         `echo "$HOME" $x`,
		`/bin/sh -c ls`:                         "ls",
		`/bin/zsh -lc 'a b' c`:                  `/bin/zsh -lc 'a b' c`,
		`/usr/bin/python3 -c 'print(1)'`:        `/usr/bin/python3 -c 'print(1)'`,
		`/bin/zsh -lc 'unfinished`:              `/bin/zsh -lc 'unfinished`,
		`git commit -m "use zsh -lc 'x' there"`: `git commit -m "use zsh -lc 'x' there"`,
		`make test`:                             "make test",
	} {
		if got := spoken(command); got != want {
			t.Errorf("%s is shown as %s, want %s", command, got, want)
		}
	}
}

func TestAChangeToFilesIsShownAsLinesInAndOut(t *testing.T) {
	// The schema's forms of a change to more than one file.
	var changes []change
	err := json.Unmarshal([]byte(`[
		{"path":"/Users/sam/project/a.go","kind":{"type":"update","move_path":"/Users/sam/project/b.go"},"diff":"--- a/a.go\n+++ b/b.go\n@@ -1,3 +1,3 @@\n one\n-two\n+2\n three\n@@ -9 +9 @@\n---x\n+++y\n\\ No newline at end of file\n"},
		{"path":"/Users/sam/project/old.txt","kind":{"type":"delete"},"diff":"gone\nfor good\n"},
		{"path":"/Users/sam/elsewhere/new.txt","kind":{"type":"add"},"diff":"hello\n"}]`), &changes)
	if err != nil {
		t.Fatal(err)
	}
	got := changed(changes, "/Users/sam/project")
	want := chat.Tool{Verb: "Edited", Title: "a.go → b.go, old.txt, /Users/sam/elsewhere/new.txt", Status: chat.ToolRunning, Added: 3, Removed: 4,
		Diff: " ⋯ a.go → b.go\n one\n-two\n+2\n three\n ⋯\n---x\n+++y\n ⋯ old.txt\n-gone\n-for good\n ⋯ /Users/sam/elsewhere/new.txt\n+hello"}
	if !got.Equal(want) {
		t.Errorf("the change =\n%+v\nwant\n%+v", got, want)
	}
	long := changed([]change{{Path: "/Users/sam/project/big.txt", Kind: changes[2].Kind, Diff: strings.Repeat("line\n", 250)}}, "/Users/sam/project")
	if lines := strings.Split(long.Diff, "\n"); long.Verb != "Wrote" || long.Added != 250 || len(lines) != 201 || lines[200] != " ⋯ 50 more lines" {
		t.Errorf("a long new file = %s %d lines added, shown in %d", long.Verb, long.Added, len(strings.Split(long.Diff, "\n")))
	}
}

func TestTheChatRefusesALaunchRelayDoesNotOffer(t *testing.T) {
	good := Launch{Executable: "/opt/homebrew/bin/codex", Sandbox: "read-only", Effort: "high", Resume: threadEdit}
	if err := good.Check(); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*Launch){
		"full access":           func(l *Launch) { l.Sandbox = "danger-full-access" },
		"no sandbox":            func(l *Launch) { l.Sandbox = "" },
		"an effort of its own":  func(l *Launch) { l.Effort = "extreme" },
		"an ID like an option":  func(l *Launch) { l.Resume = "--last" },
		"a bare program name":   func(l *Launch) { l.Executable = "codex" },
		"a path with no anchor": func(l *Launch) { l.Executable = "./codex" },
	} {
		bad := good
		change(&bad)
		rec := &recorder{Host: &chat.Host{}}
		if err := (&Chat{Launch: bad}).Run(context.Background(), rec); err == nil {
			t.Errorf("%s was started", name)
		}
	}
}

func TestRunStartsTheAppServerAndStopsTheTurnBeforeItLeaves(t *testing.T) {
	seen := filepath.Join(t.TempDir(), "seen")
	turn := "01900000-0000-7000-8000-000000000002"
	executable := script(t, `[ "$1" = app-server ] && [ $# = 1 ] || exit 64
while IFS= read -r line; do
	printf '%s\n' "$line" >> '`+seen+`'
	case "$line" in
	*'"method":"initialized"'*) ;;
	*'"method":"initialize"'*) echo '{"id":1,"result":{}}' ;;
	*thread/start*) echo '{"id":3,"result":{"thread":{"id":"`+threadEdit+`"},"cwd":"/Users/sam/project"}}' ;;
	*turn/start*) echo '{"id":6,"result":{"turn":{"id":"`+turn+`","status":"inProgress"}}}' ;;
	*turn/interrupt*) echo '{"method":"turn/completed","params":{"threadId":"`+threadEdit+`","turn":{"id":"`+turn+`","status":"interrupted"}}}' ;;
	esac
done
echo left >> '`+seen+`'
`)
	c, rec, _ := driver(Launch{Executable: executable, Sandbox: "read-only"})
	c.stdin, c.Dir = nil, t.TempDir()
	if err := c.Send("too early"); err == nil || err.Error() != "Codex is not running" {
		t.Errorf("a message before Codex runs: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	left := make(chan error, 1)
	go func() { left <- c.Run(ctx, rec) }()
	wait := func(what string, met func() bool) {
		t.Helper()
		for deadline := time.Now().Add(10 * time.Second); !met(); time.Sleep(5 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("%s did not happen", what)
			}
		}
	}
	wait("the thread opening", func() bool { return rec.Snapshot().State.Status == chat.StatusIdle })
	if err := c.Send("hello"); err != nil {
		t.Fatal(err)
	}
	wait("the turn starting", func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		return c.turn == turn
	})
	cancel()
	select {
	case err := <-left:
		if err != nil {
			t.Errorf("Run returned %v after it was asked to stop, want nil", err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("Run did not return")
	}
	told, err := os.ReadFile(seen)
	if err != nil {
		t.Fatal(err)
	}
	// Codex was told to end its turn, and then left by itself.
	stop := `{"id":7,"method":"turn/interrupt","params":{"threadId":"` + threadEdit + `","turnId":"` + turn + `"}}` + "\nleft\n"
	if !strings.HasSuffix(string(told), stop) {
		t.Errorf("Codex was told\n%s\nwant it to end with\n%s", told, stop)
	}
	if strings.Contains(string(told), "hooks") || strings.Contains(string(told), `"never"`) {
		t.Errorf("Codex was told of hooks or not to ask:\n%s", told)
	}
	same(t, "reports", rec.kinds(), names(events.SessionStarted, events.Interrupted, events.SessionEnded))
	if ended := rec.report(events.SessionEnded); ended.Session != threadEdit {
		t.Errorf("the session ended as %+v", ended)
	}
	same(t, "the conversation", rec.outline(), []string{"notice: Stopped."})
}

func TestRunSaysWhyAConversationCouldNotBeOpened(t *testing.T) {
	// The refusal is the one Codex 0.177.4 gave the probe for a thread it
	// does not have.
	executable := script(t, `while IFS= read -r line; do
	case "$line" in
	*'"method":"initialized"'*) ;;
	*'"method":"initialize"'*) echo '{"id":1,"result":{}}' ;;
	*thread/resume*) echo '{"error":{"code":-32600,"message":"no rollout found for thread id `+threadEdit+`"},"id":3}' ;;
	esac
done
`)
	c, rec, _ := driver(Launch{Executable: executable, Resume: threadEdit})
	c.stdin, c.Dir = nil, t.TempDir()
	err := c.Run(context.Background(), rec)
	if err == nil || !strings.Contains(err.Error(), "no rollout found") {
		t.Errorf("Run returned %v, want Codex's refusal", err)
	}
	if len(rec.kinds()) != 0 || len(rec.status()) != 0 {
		t.Errorf("a conversation that never opened reported %v and states %q", rec.kinds(), rec.status())
	}
}

// TestChatCarriesOnWithTheInstalledCodex opens a conversation the installed
// Codex already has and shows its history. It sends no prompt.
func TestChatCarriesOnWithTheInstalledCodex(t *testing.T) {
	thread := os.Getenv("RELAY_PROOF_CHAT")
	if thread == "" {
		t.Skip("set RELAY_PROOF_CHAT to the ID of a Codex thread to carry on, and RELAY_PROOF_CHAT_DIR to its folder")
	}
	executable, err := exec.LookPath("codex")
	if err != nil {
		t.Skip("codex is not installed")
	}
	c, rec, _ := driver(Launch{Executable: executable, Sandbox: "read-only", Resume: thread})
	c.stdin, c.Now, c.Dir = nil, nil, os.Getenv("RELAY_PROOF_CHAT_DIR")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	left := make(chan error, 1)
	go func() { left <- c.Run(ctx, rec) }()
	for deadline := time.Now().Add(30 * time.Second); rec.Snapshot().State.Status != chat.StatusIdle; time.Sleep(20 * time.Millisecond) {
		select {
		case err := <-left:
			t.Fatalf("Codex left before the thread was open: %v", err)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("the thread did not open")
		}
	}
	t.Logf("the earlier conversation:\n%s", strings.Join(rec.outline(), "\n"))
	if len(rec.Snapshot().Items) == 0 {
		t.Error("no history was shown")
	}
	cancel()
	if err := <-left; err != nil {
		t.Errorf("Run returned %v", err)
	}
	same(t, "reports", rec.kinds(), names(events.SessionStarted, events.SessionEnded))
	if started := rec.report(events.SessionStarted); started.Session != thread {
		t.Errorf("the session started as %+v, want the thread carried on", started)
	}
}

func TestAnUnattendedThreadIsReviewedByCodexAndStaysReadOnly(t *testing.T) {
	for _, unattended := range []bool{false, true} {
		c, _, wrote := driver(Launch{Sandbox: "read-only", MCPCommand: "/relay", MCPArgs: []string{"mcp"}, Unattended: unattended})
		c.open()
		var opened struct {
			Params struct {
				Policy   string `json:"approvalPolicy"`
				Reviewer string `json:"approvalsReviewer"`
				Sandbox  string `json:"sandbox"`
				Config   struct {
					Servers map[string]struct {
						Tools map[string]struct {
							Mode string `json:"approval_mode"`
						} `json:"tools"`
					} `json:"mcp_servers"`
				} `json:"config"`
			} `json:"params"`
		}
		if err := json.Unmarshal([]byte(sent(wrote)[0]), &opened); err != nil {
			t.Fatal(err)
		}
		p, tools := opened.Params, opened.Params.Config.Servers["relay"].Tools
		if p.Sandbox != "read-only" || p.Policy != "on-request" || (p.Reviewer == "auto_review") != unattended {
			t.Errorf("unattended %v: the thread opens with %+v", unattended, p)
		}
		if (tools["relay_report"].Mode == "approve") != unattended || len(tools) > 1 {
			t.Errorf("unattended %v: tools allowed without asking = %+v", unattended, tools)
		}
	}
}
