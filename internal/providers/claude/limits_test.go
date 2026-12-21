package claude

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/AMohamed0/relay/internal/usage"
)

// planAnswer is the shape of Claude Code 2.1.353's answer to get_usage, cut
// down to the limits.
const planAnswer = `{"session":{"total_cost_usd":0},"subscription_type":"max","rate_limits":{
	"five_hour":{"utilization":4,"resets_at":"2026-12-21T21:10:00+00:00"},
	"seven_day":{"utilization":59,"resets_at":"2026-12-21T20:00:00+00:00"},
	"seven_day_opus":null,"seven_day_sonnet":null,
	"limits":[
		{"kind":"session","percent":4,"percent_precise":3.1,"resets_at":"2026-12-21T21:10:00+00:00","scope":null},
		{"kind":"weekly_all","percent":59,"percent_precise":58.7,"resets_at":"2026-12-21T20:00:00+00:00","scope":null},
		{"kind":"weekly_scoped","percent":100,"percent_precise":100,"resets_at":"2026-12-21T20:00:00+00:00","scope":{"model":{"id":null,"display_name":"Fable"},"surface":null},"scope_key":"fable"},
		{"kind":"something_new","percent":10}
	]}}`

func TestEveryLimitOfThePlanIsRead(t *testing.T) {
	read := time.Unix(1_797_000_000, 0)
	got := planReadings(json.RawMessage(planAnswer), read)
	if len(got) != 3 {
		t.Fatalf("readings = %+v, want the session, the week and Fable's week", got)
	}
	want := []struct {
		key, group string
		left       float64
	}{{usage.FiveHour, "", 96.9}, {usage.Week, "", 41.3}, {usage.Week, "Fable", 0}}
	for i, w := range want {
		r := got[i]
		if r.Key != w.key || r.Group != w.group || r.Left < w.left-0.001 || r.Left > w.left+0.001 || !r.Verified || r.Provider != Provider || r.Reset.IsZero() {
			t.Errorf("reading %d = %+v, want %s %q with %.1f left", i, r, w.key, w.group, w.left)
		}
		if err := r.Check(read); err != nil {
			t.Errorf("reading %d would not be stored: %v", i, err)
		}
	}
	if group := usage.ModelGroup(Provider, "claude-fable-5-2"); group != "Fable" {
		t.Errorf("a Fable session draws on %q, want the group its limit is kept under", group)
	}
}

func TestOlderClaudeCodeLimitsAreReadFromTheFixedFields(t *testing.T) {
	answer := `{"rate_limits":{"five_hour":{"utilization":10,"resets_at":"2026-12-21T21:10:00Z"},"seven_day":{"utilization":20},"seven_day_opus":{"utilization":90}}}`
	got := planReadings(json.RawMessage(answer), time.Unix(0, 0))
	if len(got) != 3 || got[2].Group != "Opus" || got[2].Left != 10 {
		t.Errorf("readings = %+v", got)
	}
}

func TestTheUsageCardShowsAModelsOwnLimit(t *testing.T) {
	card := usageCard(json.RawMessage(planAnswer), time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC))
	var labels []string
	for _, section := range card.Sections {
		for _, row := range section.Rows {
			labels = append(labels, row.Label+"="+row.Value)
		}
	}
	all := strings.Join(labels, ", ")
	for _, want := range []string{"Current session=4% used", "Current week (all models)=59% used", "Current week (Fable)=100% used"} {
		if !strings.Contains(all, want) {
			t.Errorf("card rows %q, want %q", all, want)
		}
	}
}

func TestASessionAsksForEveryLimitAfterATurnAtMostOnceAMinute(t *testing.T) {
	r := &record{}
	now := time.Unix(1_797_000_000, 0)
	c := &Chat{to: r, Now: func() time.Time { return now }}
	var sent strings.Builder
	c.stdin = &sent
	c.askUsage()
	c.askUsage()
	if n := strings.Count(sent.String(), `"get_usage"`); n != 1 {
		t.Errorf("asked %d times within a minute, want once", n)
	}
	now = now.Add(time.Minute)
	c.askUsage()
	if n := strings.Count(sent.String(), `"get_usage"`); n != 2 {
		t.Errorf("asked %d times after a minute, want twice", n)
	}
	c.controlResponse(json.RawMessage(`{"request_id":"relay-usage","subtype":"success","response":` + planAnswer + `}`))
	if len(r.limits) != 3 {
		t.Errorf("stored %+v, want every limit", r.limits)
	}
}
