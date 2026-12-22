package codex

import (
	"encoding/json"
	"slices"
	"testing"
	"time"
)

func TestModelListKeepsCodexsOwnNamesAndOrder(t *testing.T) {
	var listed []modelOption
	_ = json.Unmarshal([]byte(`[
		{"model":"gpt-6.3-astra","displayName":"GPT-6.3-Astra","isDefault":true,"supportedReasoningEfforts":[{"reasoningEffort":"minimal"},{"reasoningEffort":"low"},{"reasoningEffort":"high"}]},
		{"model":"gpt-6.2-astra","displayName":"GPT-6.2-Astra"},
		{"model":"gpt-6.2-sol","displayName":"GPT-6.2-Sol"},
		{"model":"secret","displayName":"Hidden","hidden":true}
	]`), &listed)
	list := modelList(listed, "0.179.0", time.Unix(0, 0))
	if list.Default != "gpt-6.3-astra" || list.Version != "0.179.0" || len(list.Models) != 3 {
		t.Fatalf("list = %+v", list)
	}
	if m := list.Models[0]; m.ID != "gpt-6.3-astra" || m.Label != "GPT-6.3-Astra" || m.Older {
		t.Errorf("first = %+v", m)
	}
	if a, b := list.Models[0].Levels, list.Models[1].Levels; !slices.Equal(a, []string{"low", "high"}) || b != nil {
		t.Errorf("levels = %q and %q; want the ones Relay starts Codex at, and none said", a, b)
	}
	if !list.Models[1].Older || list.Models[2].Older {
		t.Errorf("only an earlier Astra is older: %+v", list.Models)
	}
}

func TestUserAgentVersion(t *testing.T) {
	for agent, want := range map[string]string{
		"relay/0.179.0 (Mac OS 15.6.0; arm64) ghostty/1.3.2-dev": "0.179.0",
		"relay/0.180.1": "0.180.1",
		"no version":    "",
	} {
		if got := userAgentVersion(agent); got != want {
			t.Errorf("userAgentVersion(%q) = %q, want %q", agent, got, want)
		}
	}
}
