package autopilot

import (
	"testing"
	"time"

	"github.com/AMohamed0/relay/internal/models"
	"github.com/AMohamed0/relay/internal/storage"
	"github.com/AMohamed0/relay/internal/usage"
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
	for model, want := range map[string]string{"fable": "Fable", "claude-fable-5-2": "Fable", "claude-fable-5-3": "Fable", "gpt-6.4-astra": "Astra", "gemini-4-neon-high": "Neon", "gemini-4-neon": "Neon"} {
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

func TestAModelOutOfItsOwnLimitIsPassedOver(t *testing.T) {
	now := time.Unix(1_797_000_000, 0)
	reading := func(group string, left float64) usage.Reading {
		return usage.Reading{Provider: "claude", Account: usage.LocalAccount, Group: group, Key: usage.Week, Label: "Week",
			Left: left, Verified: true, Read: now, Reset: now.Add(3 * time.Hour)}
	}
	standings := usage.Standings([]usage.Reading{reading("", 41), reading("Fable", 0)}, now)
	next, err := Pick(Plan, standings, "")
	if err != nil || next.Name != "Astra" {
		t.Errorf("Plan work went to %q, %v; want Astra while Fable is out of its own weekly limit", next.Name, err)
	}
	if a := AllowanceOf(routed["opus"], standings); !a.Known || a.Blocked || a.Left != 41 {
		t.Errorf("Opus has %+v, want the 41%% every model shares", a)
	}
}
