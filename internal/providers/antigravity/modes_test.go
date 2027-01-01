package antigravity

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/AMohamed0/relay/internal/chat"
	"github.com/AMohamed0/relay/internal/models"
)

type modeRecord struct {
	record
	modes  []chat.Modes
	around chat.Around
}

func (r *modeRecord) Modes(m chat.Modes)   { r.modes = append(r.modes, m) }
func (r *modeRecord) Around(a chat.Around) { r.around = a }

const options = `{"configOptions":[{"id":"mode","currentValue":"%s","options":[` +
	`{"value":"default","name":"Default","description":"Ask before edits and commands, per your permission settings."},` +
	`{"value":"accept-edits","name":"Accept edits","description":"Approve file edits in the workspace without asking."},` +
	`{"value":"plan","name":"Plan","description":"Plan carefully before executing a task."}]}]}`

// agy lists its own modes for a session. The window shows that list, in
// agy's words, and Shift+Tab steps through it in the order agy's terminal
// does, leaving out a mode agy does not offer here.
func TestTheModeFollowsWhatThePersonPicksAndAgyReports(t *testing.T) {
	c, _, typed := resting(t, 0)
	told := &modeRecord{}
	c.to = told
	c.took([]byte(strings.Replace(options, "%s", "accept-edits", 1)))
	if len(told.modes) != 1 || told.modes[0].Current != "accept-edits" || !slices.Equal(told.modes[0].Cycle, []string{"default", "accept-edits", "plan"}) || told.modes[0].Flag != "" {
		t.Fatalf("the window was told %+v", told.modes)
	}
	if hint := told.modes[0].Options[1].Hint; hint != "Accept-edits mode: file edits auto-approved (shift+tab to cycle)" {
		t.Errorf("the hint is %q, want the line agy's terminal shows", hint)
	}
	// The mode's own line is what agy's terminal shows in the empty box, and
	// the context in use is told as it is on the terminal's divider.
	c.menu.model, c.menu.effort = "gemini-4-neon", "high"
	c.read([]byte(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + conversation + `","update":{"sessionUpdate":"usage_update","used":42000,"size":100000}}}`))
	if told.around.Placeholder != "Accept-edits mode: file edits auto-approved (shift+tab to cycle)" || told.around.Meter != "ctx 42%" || !reflect.DeepEqual(told.around.Context, &chat.Context{Left: 58, Used: 42000, Size: 100000}) || !slices.Equal(told.around.Items, []string{"gemini-4-neon (high)"}) {
		t.Errorf("around the box: %+v", told.around)
	}
	if err := c.SetMode("auto"); err == nil || typed.Len() != 0 {
		t.Fatalf("a mode agy does not offer here was asked for: %v, wrote %q", err, typed.String())
	}
	if err := c.SetMode("plan"); err != nil {
		t.Fatal(err)
	}
	if line := typed.String(); !strings.Contains(line, `"method":"session/set_config_option"`) || !strings.Contains(line, `"configId":"mode","value":"plan"`) {
		t.Fatalf("wrote %q, want agy's own request to change the mode", line)
	}
	if err := c.SetMode("default"); err != errChanging {
		t.Errorf("a second change before agy answered the first: %v", err)
	}
	c.read([]byte(`{"jsonrpc":"2.0","id":1,"result":` + strings.Replace(options, "%s", "plan", 1) + `}`))
	if len(told.modes) != 2 || told.modes[1].Current != "plan" {
		t.Errorf("after agy's answer the window was told %+v, want plan", told.modes)
	}
}

// Skip chosen at launch must also be reversible without replacing agy.
func TestASessionThatSkipsPermissionsSaysSo(t *testing.T) {
	if err := (Launch{Executable: "/opt/homebrew/bin/agy", Mode: proceeding}).Check(); err != nil {
		t.Fatal(err)
	}
	told := &modeRecord{}
	c, _, out := began(t, Launch{Mode: proceeding})
	c.to, c.ready = told, true
	out.Reset()
	c.took([]byte(strings.Replace(options, "%s", "default", 1)))
	if len(told.modes) != 1 || told.modes[0].Current != proceeding || c.Launch.Mode != "default" {
		t.Errorf("the window was told %+v", told.modes)
	}
	if err := c.SetMode("default"); err != nil || c.skipping || out.Len() != 0 || told.modes[len(told.modes)-1].Current != "default" {
		t.Fatalf("leaving Skip: %v, wrote %s, modes %+v", err, out, told.modes)
	}
	last := LaunchModes()[len(LaunchModes())-1]
	if last.ID != proceeding || !last.Open || last.Confirm == nil {
		t.Errorf("the launch list ends with %+v, want the switch with its warning", last)
	}
}

// A running Antigravity session offers Skip permissions in its mode list (out
// of the Shift+Tab cycle). Picking it auto-approves any waiting and subsequent
// tool permission requests, and switching back restores prompts.
func TestSkipPermissionsCanBeToggledInARunningSession(t *testing.T) {
	c, _, typed := resting(t, 0)
	told := &modeRecord{}
	c.to = told
	c.took([]byte(strings.Replace(options, "%s", "accept-edits", 1)))
	offered := told.modes[len(told.modes)-1]
	if slices.Contains(offered.Cycle, proceeding) {
		t.Fatalf("Shift+Tab cycle should not include Skip permissions: %q", offered.Cycle)
	}
	if !slices.ContainsFunc(offered.Options, func(m chat.Mode) bool { return m.ID == proceeding && m.Open && m.Confirm != nil }) {
		t.Fatalf("running session options missing Skip permissions: %+v", offered.Options)
	}
	// A pending tool permission ask is waiting.
	c.read([]byte(`{"jsonrpc":"2.0","method":"session/request_permission","params":{"sessionId":"` + conversation + `","toolCall":{"toolCallId":"call_1","name":"run_command","kind":"execute","title":"rm -rf tmp","rawInput":{"CommandLine":"rm -rf tmp"}},"options":[{"optionId":"allow","name":"Allow","kind":"allow_once"},{"optionId":"deny","name":"Deny","kind":"reject_once"}]},"id":10}`))
	if len(c.asks) != 1 {
		t.Fatalf("expected 1 pending ask, got %d", len(c.asks))
	}
	typed.Reset()
	if err := c.SetMode(proceeding); err != nil {
		t.Fatal(err)
	}
	if len(c.asks) != 0 || !strings.Contains(typed.String(), `"optionId":"allow"`) {
		t.Fatalf("pending ask was not auto-approved: asks=%d wrote=%q", len(c.asks), typed.String())
	}
	if got := told.modes[len(told.modes)-1].Current; got != proceeding {
		t.Fatalf("current mode = %q, want %q", got, proceeding)
	}
	// Subsequent tool permission requests are auto-approved without blocking.
	typed.Reset()
	c.read([]byte(`{"jsonrpc":"2.0","method":"session/request_permission","params":{"sessionId":"` + conversation + `","toolCall":{"toolCallId":"call_2","name":"run_command","kind":"execute","title":"git status","rawInput":{"CommandLine":"git status"}},"options":[{"optionId":"allow","name":"Allow","kind":"allow_once"},{"optionId":"deny","name":"Deny","kind":"reject_once"}]},"id":11}`))
	if len(c.asks) != 0 || !strings.Contains(typed.String(), `"id":11`) || !strings.Contains(typed.String(), `"optionId":"allow"`) {
		t.Fatalf("subsequent permission request was not auto-approved: asks=%d wrote=%q", len(c.asks), typed.String())
	}
	// Switching back to the current agy mode disables skipping without blocking.
	typed.Reset()
	if err := c.SetMode("accept-edits"); err != nil {
		t.Fatal(err)
	}
	if got := told.modes[len(told.modes)-1].Current; got != "accept-edits" {
		t.Fatalf("after leaving Skip permissions, current mode = %q, want accept-edits", got)
	}
	c.read([]byte(`{"jsonrpc":"2.0","method":"session/request_permission","params":{"sessionId":"` + conversation + `","toolCall":{"toolCallId":"call_3","name":"run_command","kind":"execute","title":"echo hi","rawInput":{"CommandLine":"echo hi"}},"options":[{"optionId":"allow","name":"Allow","kind":"allow_once"},{"optionId":"deny","name":"Deny","kind":"reject_once"}]},"id":12}`))
	if len(c.asks) != 1 {
		t.Fatalf("expected permission prompt again after leaving Skip permissions, got asks=%d", len(c.asks))
	}
}

// agy answers with the conversations of every folder. Only those of the
// folder asked about are listed, newest first.
func TestAgysOwnConversationsForAFolderAreListed(t *testing.T) {
	got, err := parseSessions([]byte(`{"sessions":[
	{"sessionId":"10000000-0000-4000-8000-000000000001","cwd":"/Users/sam/project","title":"Map the columns","updatedAt":"2026-12-14T10:00:00Z"},
	{"sessionId":"10000000-0000-4000-8000-000000000002","cwd":"/Users/sam/other","title":"Elsewhere","updatedAt":"2026-12-16T10:00:00Z"},
	{"sessionId":"10000000-0000-4000-8000-000000000003","cwd":"/Users/sam/project","title":"Port the tests","updatedAt":"2026-12-15T10:00:00Z"},
	{"sessionId":"--help","cwd":"/Users/sam/project","title":"Not a name agy would take","updatedAt":"2026-12-16T11:00:00Z"}]}`), "/Users/sam/project", 5)
	if err != nil || len(got) != 2 || got[0].Title != "Port the tests" || got[1].ID != "10000000-0000-4000-8000-000000000001" {
		t.Errorf("listed %+v, %v", got, err)
	}
}

// A message sent while agy works waits for the turn to end. It is shown as
// waiting, and can be taken back before it goes.
func TestAMessageThatWaitsIsShownAndCanBeTakenBack(t *testing.T) {
	c, _, typed := resting(t, 0)
	told := &modeRecord{}
	c.to = told
	c.inputs.Image = true
	if err := c.Send("first"); err != nil {
		t.Fatal(err)
	}
	typed.Reset()
	// It is shown cut to one line, and comes back whole.
	long := chat.Draft{Text: strings.Repeat("second ", 20) + "\n\nand its last line", Attachments: []chat.Attachment{{Kind: "image", Name: "shot.png", MediaType: "image/png", Data: "iVBORw0KGgo="}}}
	for _, d := range []chat.Draft{long, {Text: "third"}} {
		if err := c.SendDraft(d); err != nil {
			t.Fatal(err)
		}
	}
	if typed.Len() != 0 || !slices.Equal(told.around.Queue, []chat.Queued{{ID: "q0", Text: chat.Brief(long.Text)}, {ID: "q1", Text: "third"}}) {
		t.Fatalf("the queue shown: %+v, wrote %q", told.around.Queue, typed.String())
	}
	if _, err := c.Unqueue("q5"); err == nil {
		t.Error("a message that is not waiting was taken back")
	}
	back, err := c.Unqueue("q0")
	if err != nil || back.Text != long.Text || !slices.Equal(back.Attachments, long.Attachments) || !slices.Equal(told.around.Queue, []chat.Queued{{ID: "q0", Text: "third"}}) {
		t.Errorf("took back %+v, %v, and left %+v", back, err, told.around.Queue)
	}
}

// agy's protocol offers only a plain yes and no. Its terminal also offers to
// always allow or always deny a command, saved to its settings, and to go
// on in Auto mode. Relay offers the same, saves the rule where agy's
// terminal does, and then gives agy its own yes or no.
func TestAlwaysAnswersAreSavedToAgysSettingsAndAgyIsAnsweredInItsOwnWords(t *testing.T) {
	c, told, typed := resting(t, 0)
	c.Home = t.TempDir()
	settings := settingsPath(c.Home)
	if err := os.MkdirAll(filepath.Dir(settings), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(settings, []byte(`{"model":"gemini-4-neon","permissions":{"allow":["command(git)"],"ask":["command(*)"]}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	c.menu.mode, c.menu.modes = "default", []chat.Mode{{ID: "default"}, {ID: "auto"}}
	ask := func(id string) chat.Item {
		c.read([]byte(`{"jsonrpc":"2.0","method":"session/request_permission","params":{"sessionId":"` + conversation + `","toolCall":{"toolCallId":"call_` + id + `","name":"run_command","kind":"execute","title":"npm test","rawInput":{"CommandLine":"npm test"}},"options":[{"optionId":"allow","name":"Allow","kind":"allow_once"},{"optionId":"deny","name":"Deny","kind":"reject_once"}]},"id":"` + id + `"}`))
		return told.items["ask:"+id]
	}
	item := ask("1")
	var labels []string
	for _, o := range item.Ask.Options {
		labels = append(labels, o.Label)
	}
	same(t, "the answers offered", labels, []string{"Yes", "Yes, and always allow for commands that start with 'npm test' (Persist to settings.json)", "Yes, and use Auto mode until you exit",
		"No", "No, and always deny for commands that start with 'npm test' (Persist to settings.json)"})
	if item.Ask.Prompt != "Run this command?" || item.Ask.Reason == "" {
		t.Errorf("the prompt reads %+v", item.Ask)
	}
	typed.Reset()
	if err := c.Answer(chat.Command{Ask: "ask:1", Option: "relay:allow"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(typed.String(), `"optionId":"allow"`) {
		t.Errorf("agy was answered %s", typed.String())
	}
	var saved struct {
		Model       string
		Permissions struct{ Allow, Ask, Deny []string }
	}
	raw, _ := os.ReadFile(settings)
	if json.Unmarshal(raw, &saved) != nil || saved.Model != "gemini-4-neon" || !slices.Equal(saved.Permissions.Allow, []string{"command(git)", "command(npm test)"}) || !slices.Equal(saved.Permissions.Ask, []string{"command(*)"}) {
		t.Errorf("agy's settings are now %s", raw)
	}
	if info, err := os.Stat(settings); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("agy's settings are kept as %v, %v", info.Mode(), err)
	}
	// The same rule is not saved twice.
	ask("2")
	if err := c.Answer(chat.Command{Ask: "ask:2", Option: "relay:allow"}); err != nil {
		t.Fatal(err)
	}
	if raw, _ = os.ReadFile(settings); strings.Count(string(raw), "command(npm test)") != 1 {
		t.Errorf("the rule was saved twice: %s", raw)
	}
	// A no with a reason tells agy what to do differently.
	c.turn = &turn{}
	ask("3")
	typed.Reset()
	if err := c.Answer(chat.Command{Ask: "ask:3", Option: "relay:deny", Text: "run the unit tests only"}); err != nil {
		t.Fatal(err)
	}
	if sent := typed.String(); !strings.Contains(sent, `"optionId":"deny"`) || !strings.Contains(sent, "run the unit tests only") {
		t.Errorf("a no with a reason sent %s", sent)
	}
	raw, _ = os.ReadFile(settings)
	if json.Unmarshal(raw, &saved) != nil || !slices.Equal(saved.Permissions.Deny, []string{"command(npm test)"}) {
		t.Errorf("the deny rule was not saved: %s", raw)
	}
	// Go on in Auto mode: agy is answered yes, then asked for Auto mode.
	ask("4")
	typed.Reset()
	if err := c.Answer(chat.Command{Ask: "ask:4", Option: "relay:auto"}); err != nil {
		t.Fatal(err)
	}
	if sent := typed.String(); !strings.Contains(sent, `"optionId":"allow"`) || !strings.Contains(sent, `"configId":"mode","value":"auto"`) {
		t.Errorf("going on in Auto mode sent %s", sent)
	}
}

type keptRecord struct {
	modeRecord
	kept []chat.Settings
}

func (r *keptRecord) Settings(s chat.Settings) { r.kept = append(r.kept, s) }

// A session is started again in the mode and on the model agy last confirmed.
func TestASessionIsKeptAsAgyConfirmsIt(t *testing.T) {
	last := func(told *keptRecord) chat.Settings {
		if len(told.kept) == 0 {
			return chat.Settings{}
		}
		return told.kept[len(told.kept)-1]
	}
	c, _, _ := resting(t, 0)
	told := &keptRecord{}
	c.to = told
	// Until the session is ready agy is in a mode of its own choosing.
	c.ready = false
	c.took([]byte(strings.Replace(options, "%s", "accept-edits", 1)))
	if len(told.kept) != 0 {
		t.Fatalf("a mode the session was not asked to be in is kept: %+v", told.kept)
	}
	c.ready = true
	c.took([]byte(strings.Replace(options, "%s", "plan", 1)))
	if got := last(told).Mode; got != "plan" {
		t.Errorf("in plan mode it is kept in %q", got)
	}
	c.menu.models = Offered([]models.Model{{ID: "gemini-4-neon-high"}, {ID: "gemini-4-neon-low"}, {ID: "gemini-4-argon"}})
	c.menu.model, c.menu.effort = "gemini-4-neon", "low"
	c.publish()
	if got := last(told); got != (chat.Settings{Mode: "plan", Model: "gemini-4-neon", Effort: "low"}) {
		t.Errorf("on a model with levels it is kept as %+v", got)
	}
	c.menu.model, c.menu.effort = "gemini-4-argon", "high"
	c.publish()
	if got := last(told); got != (chat.Settings{Mode: "plan", Model: "gemini-4-argon", Effort: "high"}) {
		t.Errorf("on a model listed without levels it is kept as %+v", got)
	}

	// Skip lasts only while this session is running.
	if err := c.SetMode(proceeding); err != nil {
		t.Fatal(err)
	}
	c.publish()
	if got := last(told).Mode; got != "plan" {
		t.Errorf("switched to Skip permissions it is kept in %q, want agy's own mode", got)
	}

	if err := c.SetMode("plan"); err != nil {
		t.Fatal(err)
	}
	c.took([]byte(strings.Replace(options, "%s", "default", 1)))
	if got := last(told).Mode; got != "default" {
		t.Errorf("after leaving Skip it is kept in %q", got)
	}
}

func TestLiveModeTransitions(t *testing.T) {
	c, _, out := resting(t, 0)
	rec := &modeRecord{}
	c.to = rec
	c.took([]byte(strings.Replace(options, "%s", "default", 1)))
	if err := c.SetMode(proceeding); err != nil {
		t.Fatal(err)
	}
	if err := c.SetMode("plan"); err != nil {
		t.Fatal(err)
	}
	c.read([]byte(`{"jsonrpc":"2.0","id":1,"error":{"code":-1,"message":"failed"}}`))
	if c.skipping || rec.modes[len(rec.modes)-1].Current != "default" {
		t.Error("failed switch silently restored skip permissions")
	}
	if err := c.SetMode(proceeding); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	c.read([]byte(`{"jsonrpc":"2.0","method":"session/request_permission","params":{"sessionId":"` + conversation + `","toolCall":{"toolCallId":"x","kind":"execute"},"options":[{"optionId":"remember","kind":"allow_always"}]},"id":20}`))
	if out.Len() != 0 || len(c.asks) != 1 {
		t.Error("saved a permanent permission", out.String())
	}
}

func TestLiveModeCycleAndRewind(t *testing.T) {
	c, _, out := resting(t, 0)
	all := strings.Replace(options, `{"value":"plan"`, `{"value":"auto","name":"Auto"},{"value":"plan"`, 1)
	c.took([]byte(strings.Replace(all, "%s", "default", 1)))
	for _, mode := range []string{"plan", "accept-edits", "auto", "default"} {
		out.Reset()
		if err := c.SetMode(mode); err != nil {
			t.Fatal(err)
		}
		var sent struct{ ID json.RawMessage }
		if json.Unmarshal(out.Bytes(), &sent) != nil || len(sent.ID) == 0 {
			t.Fatal(out.String())
		}
		c.read([]byte(`{"jsonrpc":"2.0","id":` + string(sent.ID) + `,"result":` + strings.Replace(all, "%s", mode, 1) + `}`))
		if c.menu.mode != mode || c.menu.changing {
			t.Fatalf("wanted %s, got %s", mode, c.menu.mode)
		}
	}
	if err := c.SetMode(proceeding); err != nil {
		t.Fatal(err)
	}
	c.userMessages = []userMessage{{itemID: "item"}}
	if err := c.Rewind("item", chat.RewindConversation); err != nil {
		t.Fatal(err)
	}
	c.read([]byte(`{"jsonrpc":"2.0","id":5,"result":{"sessionId":"replacement"}}`))
	if c.session != "replacement" || c.skipping {
		t.Fatal("skip persisted into a new session")
	}
}

func TestSkipLeavesUnrelatedRequestsForThePerson(t *testing.T) {
	c, _, out := resting(t, 0)
	if err := c.SetMode(proceeding); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	c.read([]byte(`{"jsonrpc":"2.0","id":25,"method":"session/request_permission","params":{"sessionId":"unrelated","toolCall":{"toolCallId":"call","kind":"execute"},"options":[{"optionId":"yes","kind":"allow_once"}]}}`))
	if len(c.asks) != 1 || out.Len() != 0 {
		t.Fatalf("answered a different session: %s", out)
	}
}
