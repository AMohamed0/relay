package claude

import (
	"os"
	"testing"
	"time"

	"github.com/AMohamed0/relay/internal/usage"
)

// statusFixture is the example payload from Claude Code's status line
// documentation. It was not captured from a session.
const statusFixture = "../../../tests/fixtures/claude-code-statusline-documented.json"

var read = time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)

func TestParseStatusLineReadsTheDocumentedPayload(t *testing.T) {
	payload, err := os.ReadFile(statusFixture)
	if err != nil {
		t.Fatal(err)
	}
	got, err := ParseStatusLine(payload, read)
	if err != nil {
		t.Fatal(err)
	}
	if got.Model != "Opus" {
		t.Errorf("model = %q, want its display name", got.Model)
	}
	// The payload also says the context window is 8% full and that 62.8% of a
	// spending cap is used. Neither is a subscription limit.
	want := []usage.Reading{
		{Key: usage.FiveHour, Label: "5 hours", Left: 100 - 23.5, Reset: time.Unix(1738425600, 0)},
		{Key: usage.Week, Label: "Week", Left: 100 - 41.2, Reset: time.Unix(1738857600, 0)},
	}
	if len(got.Readings) != len(want) {
		t.Fatalf("%d readings, want %d: %+v", len(got.Readings), len(want), got.Readings)
	}
	for i, w := range want {
		g := got.Readings[i]
		if g.Provider != Provider || g.Account != usage.LocalAccount || g.Group != "" || g.Key != w.Key || g.Label != w.Label ||
			g.Left != w.Left || !g.Verified || !g.Read.Equal(read) || !g.Reset.Equal(w.Reset) {
			t.Errorf("reading %d = %+v, want %+v", i, g, w)
		}
		if err := g.Check(read); err != nil {
			t.Errorf("reading %d: %v", i, err)
		}
	}
}

func TestParseStatusLineTakesWhatIsThere(t *testing.T) {
	for name, c := range map[string]struct {
		payload string
		keys    []string
	}{
		"before the first answer":   {`{"model":{"display_name":"Opus"},"context_window":{"used_percentage":null}}`, nil},
		"not a subscription":        {`{"model":{"display_name":"Opus"},"context_window":{"used_percentage":97},"cost":{"total_cost_usd":4.2}}`, nil},
		"only a spending cap":       {`{"model":{"display_name":"Opus"},"rate_limits":{"spend_limit":{"used_percentage":100,"resets_at":1740787200}}}`, nil},
		"only the 5-hour window":    {`{"model":{"display_name":"Opus"},"rate_limits":{"five_hour":{"used_percentage":100,"resets_at":1738425600}}}`, []string{usage.FiveHour}},
		"only the week":             {`{"model":{"display_name":"Opus"},"rate_limits":{"seven_day":{"used_percentage":0,"resets_at":1738857600}}}`, []string{usage.Week}},
		"a window with no reset":    {`{"model":{"display_name":"Opus"},"rate_limits":{"seven_day":{"used_percentage":12}}}`, []string{usage.Week}},
		"a limit Relay cannot name": {`{"model":{"display_name":"Opus"},"rate_limits":{"seven_day_large":{"used_percentage":100}}}`, nil},
	} {
		got, err := ParseStatusLine([]byte(c.payload), read)
		if err != nil || got.Model != "Opus" || len(got.Readings) != len(c.keys) {
			t.Errorf("%s: got %+v, %v; want limits %v", name, got, err, c.keys)
			continue
		}
		for i, key := range c.keys {
			if got.Readings[i].Key != key {
				t.Errorf("%s: reading %d is %q, want %q", name, i, got.Readings[i].Key, key)
			}
		}
	}
	used, _ := ParseStatusLine([]byte(`{"rate_limits":{"five_hour":{"used_percentage":100,"resets_at":1738425600}}}`), read)
	if len(used.Readings) != 1 || used.Readings[0].Left != 0 {
		t.Errorf("a used-up window read as %+v, want nothing left", used.Readings)
	}
	open, _ := ParseStatusLine([]byte(`{"rate_limits":{"seven_day":{"used_percentage":12}}}`), read)
	if len(open.Readings) != 1 || !open.Readings[0].Reset.IsZero() {
		t.Errorf("a window with no reset read as %+v, want its reset unknown", open.Readings)
	}
}

func TestParseStatusLineRefusesWhatItCannotTrust(t *testing.T) {
	for name, payload := range map[string]string{
		"not JSON":                 "Opus",
		"no amount":                `{"model":{"display_name":"Opus"},"rate_limits":{"five_hour":{"resets_at":1738425600}}}`,
		"more than all of it used": `{"model":{"display_name":"Opus"},"rate_limits":{"five_hour":{"used_percentage":23},"seven_day":{"used_percentage":200}}}`,
		"less than nothing used":   `{"model":{"display_name":"Opus"},"rate_limits":{"seven_day":{"used_percentage":-1}}}`,
		"an amount as text":        `{"model":{"display_name":"Opus"},"rate_limits":{"seven_day":{"used_percentage":"41%"}}}`,
	} {
		got, err := ParseStatusLine([]byte(payload), read)
		if err == nil || len(got.Readings) != 0 {
			t.Errorf("%s: read as %+v, %v; want no readings at all", name, got, err)
		}
	}
}
