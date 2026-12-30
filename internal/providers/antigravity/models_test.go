package antigravity

import (
	"slices"
	"testing"
	"time"
)

func TestParseModelsReadsOneModelALine(t *testing.T) {
	output := "gemini-4-neon-high\tGemini Neon (High)\ngemini-4-neon-low\tGemini Neon (Low)\nnot a model line\n\nclaude-opus-5-5-medium\tClaude Opus 5.5 (Medium)\n"
	list := ParseModels([]byte(output), time.Unix(0, 0))
	if list.Provider != Provider || len(list.Models) != 3 {
		t.Fatalf("list = %+v", list)
	}
	if m := list.Models[0]; m.ID != "gemini-4-neon-high" || m.Label != "Gemini Neon (High)" || m.Exact != m.ID || m.Older {
		t.Errorf("first = %+v", m)
	}
	for _, m := range list.Models {
		if m.Older {
			t.Errorf("each thinking level is a model of its own, not an older version: %+v", m)
		}
	}
}

func TestOfferedListsEachModelOnceWithItsLevels(t *testing.T) {
	output := "gemini-4-neon-hyper\tGemini Neon (Hyper)\ngemini-4-neon-high\tGemini Neon (High)\ngemini-4-neon-xhigh\tGemini Neon (XHigh)\ngemini-4-neon-low\tGemini Neon (Low)\ngemini-pro-orchestrator-neon\tOrchestrator (Neon)\ngemini-pro-orchestrator\tOrchestrator (Carbon)\nclaude-opus-5-5-low\tClaude Opus 5.5 (Low)\nclaude-opus-5-5-high\tClaude Opus 5.5 (High)\ngemini-3-neon-high\tGemini 3 Neon (High)\n"
	want := []struct {
		id, label string
		levels    []string
		older     bool
	}{
		{"gemini-4-neon", "Gemini Neon", []string{"low", "high", "xhigh", "hyper"}, false},
		{"gemini-pro-orchestrator-neon", "Orchestrator (Neon)", []string{}, false},
		{"gemini-pro-orchestrator", "Orchestrator (Carbon)", []string{}, false},
		{"claude-opus-5-5", "Claude Opus 5.5", []string{"low", "high"}, false},
		{"gemini-3-neon", "Gemini 3 Neon", []string{"high"}, true},
	}
	got := Offered(ParseModels([]byte(output), time.Unix(0, 0)).Models)
	if len(got) != len(want) {
		t.Fatalf("offered %+v", got)
	}
	for i, w := range want {
		if m := got[i]; m.ID != w.id || m.Exact != w.id || m.Label != w.label || m.Levels == nil || !slices.Equal(m.Levels, w.levels) || m.Older != w.older {
			t.Errorf("offered %+v, want %+v", m, w)
		}
	}
}
