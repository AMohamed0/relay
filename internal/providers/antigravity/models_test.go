package antigravity

import (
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
