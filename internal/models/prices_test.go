package models

import "testing"

func TestAPIPriceUsesTheExactModelAndCountsCacheReadsOnce(t *testing.T) {
	for model, want := range map[string]float64{
		"gpt-6.3-astra": 48.4, "gpt-6-luna": .61, "gemini-4-neon-xhigh": 18.15, "claude-sonnet-5-5-high": 12.1,
		"gemini-4-neon-unlisted": 0, "gpt-6.3-astra-preview": 0, "": 0,
	} {
		if got := APIPrice(model, 2_000_000, 1_000_000, 1_000_000); got != want {
			t.Errorf("%s: got %v, want %v", model, got, want)
		}
	}
}
