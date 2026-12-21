package models

import "testing"

func TestFamilyLeavesOutTheMakerAndTheVersion(t *testing.T) {
	for id, want := range map[string]string{
		"claude-fable-5-2":          "fable",
		"claude-fable-5-1":          "fable",
		"claude-haiku-4-5-20251001": "haiku",
		"gpt-6.3-astra":             "astra",
		"gpt-5.6-luna":              "luna",
		"gemini-4-neon-high":        "neon-high",
		"gemini-helium-high":        "helium-high",
		"fable":                     "fable",
		"Opus":                      "opus",
	} {
		if got := Family(id); got != want {
			t.Errorf("Family(%q) = %q, want %q", id, got, want)
		}
	}
}

func TestNewestTakesTheFirstCurrentVersionTheToolLists(t *testing.T) {
	list := []Model{
		{ID: "fable", Label: "Fable 5.2", Exact: "claude-fable-5-2"},
		{ID: "opus", Label: "Opus 5.5", Exact: "claude-opus-5-5"},
		{ID: "claude-fable-5-1", Label: "Fable 5.1", Exact: "claude-fable-5-1", Older: true},
		{ID: "gpt-6.2-astra", Label: "GPT-6.2-Astra", Exact: "gpt-6.2-astra", Older: true},
		{ID: "gpt-6.3-astra", Label: "GPT-6.3-Astra", Exact: "gpt-6.3-astra"},
	}
	for family, want := range map[string]string{"fable": "fable", "astra": "gpt-6.3-astra", "opus": "opus"} {
		got, ok := Newest(list, family)
		if !ok || got.ID != want {
			t.Errorf("Newest(%q) = %q, %v; want %q", family, got.ID, ok, want)
		}
	}
	if got, ok := Newest(list[2:3], "fable"); !ok || got.ID != "claude-fable-5-1" {
		t.Errorf("an older version stands in when the tool lists no current one, got %q, %v", got.ID, ok)
	}
	if _, ok := Newest(list, "sonnet"); ok {
		t.Error("a family the tool does not list was found")
	}
}

func TestFindByLaunchIDOrExactID(t *testing.T) {
	list := []Model{{ID: "fable", Label: "Fable 5.2", Exact: "claude-fable-5-2"}}
	for _, id := range []string{"fable", "claude-fable-5-2"} {
		if m, ok := Find(list, id); !ok || m.Label != "Fable 5.2" {
			t.Errorf("Find(%q) = %+v, %v", id, m, ok)
		}
	}
	if _, ok := Find(list, "opus"); ok {
		t.Error("found a model that is not listed")
	}
}
