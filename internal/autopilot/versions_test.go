package autopilot

import (
	"testing"

	"github.com/AMohamed0/relay/internal/models"
	"github.com/AMohamed0/relay/internal/storage"
)

func TestRoutesTakeTheNewestVersionTheToolLists(t *testing.T) {
	offered := []models.Model{
		{ID: "gpt-6.4-astra", Label: "GPT-6.4-Astra", Exact: "gpt-6.4-astra"},
		{ID: "gpt-6.3-astra", Label: "GPT-6.3-Astra", Exact: "gpt-6.3-astra", Older: true},
	}
	got := WithVersion(routed["astra"], offered)
	if got.ID != "gpt-6.4-astra" || got.Label != "GPT-6.4-Astra" || got.Name != "Astra" {
		t.Errorf("astra = %+v, want the newest Astra the tool lists", got)
	}
	if got := WithVersion(routed["sol"], offered); got.ID != "gpt-6.2-sol" || got.Label != "" {
		t.Errorf("a family the tool does not list keeps its own ID: %+v", got)
	}
	claude := []models.Model{{ID: "claude-fable-5-3", Label: "Fable 5.3", Exact: "claude-fable-5-3"}}
	if got := WithVersion(routed["fable"], claude); got.ID != "claude-fable-5-3" {
		t.Errorf("fable = %+v", got)
	}
}

func TestASessionOnAnyVersionCountsAsItsFamily(t *testing.T) {
	for model, want := range map[string]string{"fable": "Fable", "claude-fable-5-2": "Fable", "claude-fable-5-3": "Fable", "gpt-6.4-astra": "Astra", "gemini-4-neon-high": "Neon"} {
		provider := map[string]string{"Fable": "claude", "Astra": "codex", "Neon": "antigravity"}[want]
		if got := ModelName(storage.Session{Provider: provider, Model: model}); got != want {
			t.Errorf("ModelName(%s %q) = %q, want %q", provider, model, got, want)
		}
	}
	if got := ModelName(storage.Session{Provider: "codex", Model: "gpt-6.4-astra"}); got != "Astra" {
		t.Error(got)
	}
	if got := ModelName(storage.Session{Provider: "claude", Model: "gpt-6.4-astra"}); got == "Astra" {
		t.Error("a model counted for another provider's family")
	}
}
