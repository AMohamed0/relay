package antigravity

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/AMohamed0/relay/internal/usage"
)

// usageFixture is what "agy usage --json" printed on Antigravity CLI 1.5.30.
// It names no account, so nothing was removed from it.
const usageFixture = "../../../tests/fixtures/antigravity-1.5.30-usage.json"

var read = time.Date(2026, 12, 13, 15, 56, 0, 0, time.UTC)

func TestParseUsageReadsTheCapturedQuota(t *testing.T) {
	output, err := os.ReadFile(usageFixture)
	if err != nil {
		t.Fatal(err)
	}
	got, err := ParseUsage(output, read)
	if err != nil {
		t.Fatal(err)
	}
	want := []usage.Reading{
		{Group: "Gemini Models", Key: usage.Week, Label: "Weekly Limit Remaining", Left: 25.120750069618225,
			Reset: time.Date(2026, 12, 17, 8, 22, 34, 0, time.UTC)},
		{Group: "Gemini Models", Key: usage.FiveHour, Label: "Five Hour Limit Remaining", Left: 95.89970707893372,
			Reset: time.Date(2026, 12, 13, 19, 56, 1, 0, time.UTC)},
		// Nobody has drawn on these yet, so they have no reset time.
		{Group: "Claude and GPT models", Key: usage.Week, Label: "Weekly Limit Remaining", Left: 100},
		{Group: "Claude and GPT models", Key: usage.FiveHour, Label: "Five Hour Limit Remaining", Left: 100},
	}
	if len(got) != len(want) {
		t.Fatalf("%d readings, want %d: %+v", len(got), len(want), got)
	}
	for i, w := range want {
		w.Provider, w.Account, w.Verified, w.Read = Provider, usage.LocalAccount, true, read
		if g := got[i]; g.Provider != w.Provider || g.Account != w.Account || g.Group != w.Group || g.Key != w.Key ||
			g.Label != w.Label || g.Left != w.Left || !g.Verified || !g.Read.Equal(w.Read) || !g.Reset.Equal(w.Reset) {
			t.Errorf("reading %d = %+v, want %+v", i, g, w)
		}
		if err := got[i].Check(read); err != nil {
			t.Errorf("reading %d: %v", i, err)
		}
	}
	// The command also reports the tokens of its own run, all zero. They are
	// not an allowance and become no reading.
	if !strings.Contains(string(output), `"total_tokens":0`) {
		t.Error("the fixture no longer carries the token counts this test is about")
	}
}

func bucket(fields string) string {
	return `{"status":"SUCCESS","command":{"name":"usage","data":{"groups":[{"name":"Gemini Models","buckets":[{` + fields + `}]}]}}}`
}

func TestParseUsageRefusesWhatItCannotTrust(t *testing.T) {
	for name, output := range map[string]string{
		"not JSON":                 "Gemini Models\tWeekly Limit Remaining\t25%\t",
		"a failed command":         `{"status":"ERROR","command":{"name":"usage","data":{"groups":[]}}}`,
		"another command":          strings.Replace(bucket(`"window":"5h","remaining_fraction":0.5`), `"name":"usage"`, `"name":"models"`, 1),
		"no limits":                `{"status":"SUCCESS","command":{"name":"usage","data":{"groups":[]}}}`,
		"no amount":                bucket(`"name":"Weekly Limit Remaining","window":"weekly"`),
		"more than all of it left": bucket(`"window":"weekly","remaining_fraction":1.5`),
		"less than nothing left":   bucket(`"window":"weekly","remaining_fraction":-0.1`),
		"no window":                bucket(`"name":"Weekly Limit Remaining","remaining_fraction":0.5`),
		"an unreadable reset time": bucket(`"window":"weekly","remaining_fraction":0.5,"reset_time":"in 3 days"`),
		"an amount as text":        bucket(`"window":"weekly","remaining_fraction":"25%"`),
	} {
		if got, err := ParseUsage([]byte(output), read); err == nil {
			t.Errorf("%s: read as %+v", name, got)
		}
	}
}

func TestParseUsageKeepsALimitRelayHasNoNameFor(t *testing.T) {
	got, err := ParseUsage([]byte(bucket(`"window":"monthly","remaining_fraction":0`)), read)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Key != "monthly" || got[0].Label != "monthly" || got[0].Left != 0 || !got[0].Verified {
		t.Errorf("got %+v, want the limit under Antigravity's own name, used up", got)
	}
	if err := got[0].Check(read); err != nil {
		t.Error(err)
	}
}

func TestUsageNeedsAnAbsoluteExecutable(t *testing.T) {
	if _, err := Usage(context.Background(), "agy"); err == nil {
		t.Error("a bare program name was accepted")
	}
}

// TestUsageReadsTheInstalledAntigravity compares a live reading with the
// captured one. Reading the quota is free, but it does go to the network.
func TestUsageReadsTheInstalledAntigravity(t *testing.T) {
	if os.Getenv("RELAY_PROOF_USAGE") == "" {
		t.Skip("set RELAY_PROOF_USAGE to read the quota of the account signed in here")
	}
	executable, err := exec.LookPath("agy")
	if err != nil {
		t.Skip("the Antigravity CLI is not installed")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	live, err := Usage(ctx, executable)
	if err != nil {
		t.Fatal(err)
	}
	output, err := os.ReadFile(usageFixture)
	if err != nil {
		t.Fatal(err)
	}
	captured, err := ParseUsage(output, read)
	if err != nil {
		t.Fatal(err)
	}
	limits := func(readings []usage.Reading) map[string]bool {
		out := map[string]bool{}
		for _, r := range readings {
			out[r.Group+" / "+r.Key] = true
		}
		return out
	}
	want := limits(captured)
	for _, r := range live {
		if err := r.Check(time.Now()); err != nil {
			t.Errorf("%s / %s: %v", r.Group, r.Key, err)
		}
		if !want[r.Group+" / "+r.Key] {
			t.Errorf("the live reading has a limit the fixture does not: %s / %s", r.Group, r.Key)
		}
		t.Logf("%s / %s: %.0f%% left, state %s", r.Group, r.Key, r.Left, usage.StateOf(r, time.Now()))
	}
	if len(live) != len(want) {
		t.Errorf("%d limits live, %d in the fixture", len(live), len(want))
	}
}
