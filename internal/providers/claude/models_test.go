package claude

import (
	"encoding/json"
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/AMohamed0/relay/internal/chat"
)

// initializeModels is the shape of the models in Claude Code 2.1.353's
// answer to initialize, cut down to what Relay reads.
const initializeModels = `[
	{"value":"default","resolvedModel":"claude-opus-5-5","displayName":"Default (recommended)","description":"Opus 5.5 · For complex work"},
	{"value":"opus","resolvedModel":"claude-opus-5-5","displayName":"Opus 5.5","description":"For complex work","supportsThinkingOff":false},
	{"value":"fable","resolvedModel":"claude-fable-5-2","displayName":"Fable 5.2","description":"For your toughest challenges","supportsThinkingOff":false},
	{"value":"claude-fable-5-1","resolvedModel":"claude-fable-5-1","displayName":"Fable 5.1","overflow":true},
	{"value":"claude-haiku-4-5-20251001","resolvedModel":"claude-haiku-4-5-20251001","displayName":"Haiku 4.5","overflow":true,"supportsThinkingOff":true}
]`

func TestModelListStartsEachModelByItsExactID(t *testing.T) {
	var listed []commandModel
	if err := json.Unmarshal([]byte(initializeModels), &listed); err != nil {
		t.Fatal(err)
	}
	list := modelList(listed, "2.1.353", time.Unix(0, 0))
	if list.Provider != Provider || list.Version != "2.1.353" || list.Default != "claude-opus-5-5" {
		t.Errorf("list = %+v, want Claude Code 2.1.353 with Opus 5.5 as its default", list)
	}
	var got []string
	for _, m := range list.Models {
		got = append(got, m.ID+"="+m.Label)
		if m.ID != m.Exact {
			t.Errorf("%s is started as %q, want its exact ID", m.Label, m.ID)
		}
	}
	want := "claude-opus-5-5=Opus 5.5 claude-fable-5-2=Fable 5.2 claude-fable-5-1=Fable 5.1 claude-haiku-4-5-20251001=Haiku 4.5"
	if strings.Join(got, " ") != want {
		t.Errorf("models = %q, want %q", strings.Join(got, " "), want)
	}
	if !list.Models[2].Older || list.Models[1].Older {
		t.Errorf("only the versions Claude Code lists apart are older: %+v", list.Models)
	}
	if th := list.Models[3].ThinkingOff; th == nil || !*th {
		t.Errorf("Haiku 4.5 can run without thinking, as Claude Code said: %v", th)
	}
}

func TestAskModelsReadsTheAnswerToInitialize(t *testing.T) {
	answer := `{"type":"system","subtype":"hook_started"}
{"type":"control_response","response":{"request_id":"other","subtype":"success","response":{}}}
{"type":"control_response","response":{"request_id":"relay-models","subtype":"success","response":{"claude_code_version":"2.1.353","models":` + strings.ReplaceAll(initializeModels, "\n", "") + `}}}
`
	input := &sent{}
	list, err := askModels(input, strings.NewReader(answer))
	if err != nil {
		t.Fatal(err)
	}
	if list.Version != "2.1.353" || len(list.Models) != 4 {
		t.Errorf("list = %+v", list)
	}
	if !strings.Contains(input.String(), `"subtype":"initialize"`) || strings.Contains(input.String(), `"type":"user"`) || !input.closed {
		t.Errorf("sent %q (closed %v); want only initialize, and the input closed after", input.String(), input.closed)
	}
	if _, err := askModels(&sent{}, strings.NewReader(`{"type":"control_response","response":{"request_id":"relay-models","subtype":"error","error":"no"}}`+"\n")); err == nil {
		t.Error("a refused initialize gave no error")
	}
	if _, err := askModels(&sent{}, strings.NewReader("")); err == nil {
		t.Error("no answer gave no error")
	}
}

type sent struct {
	strings.Builder
	closed bool
}

func (s *sent) Close() error { s.closed = true; return nil }

var _ io.WriteCloser = (*sent)(nil)

func TestAReplyFromAnotherModelIsNoted(t *testing.T) {
	r := &record{}
	c := &Chat{to: r}
	var listed []commandModel
	_ = json.Unmarshal([]byte(initializeModels), &listed)
	c.settings.models = modelList(listed, "", time.Unix(0, 0))
	reply := func(uuid, model string) message {
		return message{Type: "assistant", UUID: uuid, Message: json.RawMessage(`{"model":"` + model + `"}`)}
	}
	c.answeredBy(reply("a", "claude-fable-5-2"))
	c.answeredBy(reply("b", "claude-fable-5-2"))
	if len(r.items) != 0 {
		t.Fatalf("the first model and the same one again were noted: %+v", r.items)
	}
	c.answeredBy(reply("c", "claude-fable-5-1"))
	note, ok := r.items["model:c"]
	if !ok || note.Kind != chat.KindNotice || note.Text != "Answered by Fable 5.1" {
		t.Errorf("after a change of model: %+v", r.items)
	}
	sub := reply("d", "claude-haiku-4-5-20251001")
	sub.Parent = "tool-1"
	c.answeredBy(sub)
	if _, ok := r.items["model:d"]; ok {
		t.Error("a subagent's model was noted as the session's")
	}
}

func TestThinkingIsAlwaysOnOnlyWhereClaudeCodeSaysSo(t *testing.T) {
	var listed []commandModel
	_ = json.Unmarshal([]byte(initializeModels), &listed)
	s := settings{models: modelList(listed, "", time.Unix(0, 0)), resolved: map[string]string{"fable": "claude-fable-5-2"}}
	for model, want := range map[string]bool{"fable": true, "claude-opus-5-5": true, "claude-haiku-4-5-20251001": false, "claude-sonnet-4": false} {
		s.model = model
		if got := alwaysThinks(s); got != want {
			t.Errorf("alwaysThinks(%q) = %v, want %v", model, got, want)
		}
	}
	if got := s.label("fable"); got != "Fable 5.2" {
		t.Errorf("label(fable) = %q, want Fable 5.2", got)
	}
}

// A level that comes with a later version is offered without a change here.
func TestLevelsAreTheOnesClaudeCodeListsForEachModel(t *testing.T) {
	list := modelList([]commandModel{
		{Value: "default", ResolvedModel: "claude-new-6", SupportedEffortLevels: []string{"low", "hyper"}},
		{Value: "new", ResolvedModel: "claude-new-6", SupportedEffortLevels: []string{"low", "hyper", "--help"}},
		{Value: "plain", ResolvedModel: "claude-plain-6"},
	}, "9.0.0", time.Now())
	s := settings{models: list, resolved: map[string]string{"default": "claude-new-6", "plain": "claude-plain-6"}}
	for model, want := range map[string][]chat.Choice{
		"default": choices("low", "hyper", "auto", "ultracode on", "ultracode off"),
		"plain":   choices("auto"),
	} {
		if got := s.levels(model); !slices.Equal(got, want) {
			t.Errorf("levels(%s) = %+v", model, got)
		}
	}
	if got := modelList([]commandModel{{Value: "old", ResolvedModel: "claude-old-5"}}, "2.0.0", time.Now()).Models[0].Levels; got != nil {
		t.Errorf("a version that lists no levels gave %q, want what is offered until it does", got)
	}
}
