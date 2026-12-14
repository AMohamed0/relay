package usage

import (
	"testing"
	"time"
)

// The first eight tests follow frontend/usage/limits.test.mjs one for one.

// limit is a fresh, verified reading. Like the JavaScript fixture, the week
// resets in 50 hours and everything else in two.
func limit(key string, left float64, patch func(*Reading)) Reading {
	reset := 2 * time.Hour
	if key == Week {
		reset = 50 * time.Hour
	}
	r := Reading{Provider: "claude", Account: LocalAccount, Key: key, Label: key,
		Left: left, Verified: true, Read: now, Reset: now.Add(reset)}
	if patch != nil {
		patch(&r)
	}
	return r
}

func inCharge(readings []Reading, group string) Charge {
	return InCharge(readings, now, "claude", LocalAccount, group)
}

func key(c Charge) string {
	if c.Limit == nil {
		return ""
	}
	return c.Limit.Key
}

func TestAUsedUpWeekBlocksEvenWhenTheFiveHourWindowHasRoom(t *testing.T) {
	got := inCharge([]Reading{limit(FiveHour, 62, nil), limit(Week, 0, nil)}, "")
	if key(got) != Week || !got.Blocked || got.State != Exhausted || !got.BackAt.Equal(now.Add(50*time.Hour)) {
		t.Errorf("got %+v, want the week in charge and the provider blocked until the weekly reset", got)
	}
}

func TestAUsedUpFiveHourWindowBlocksUntilItsOwnEarlierReset(t *testing.T) {
	got := inCharge([]Reading{limit(FiveHour, 0, nil), limit(Week, 71, nil)}, "")
	if key(got) != FiveHour || !got.Blocked || !got.BackAt.Equal(now.Add(2*time.Hour)) {
		t.Errorf("got %+v, want the 5-hour window in charge and the provider back in two hours", got)
	}
}

func TestWithBothUsedUpTheProviderIsBackAtTheLaterReset(t *testing.T) {
	got := inCharge([]Reading{limit(FiveHour, 0, nil), limit(Week, 0, nil)}, "")
	if key(got) != Week || !got.BackAt.Equal(now.Add(50*time.Hour)) {
		t.Errorf("got %+v, want the week in charge and the provider back at the weekly reset", got)
	}
}

func TestWarningsFollowTheLimitWithTheLeastLeft(t *testing.T) {
	for week, want := range map[float64]State{11: Available, 10: Low, 5: Prepare} {
		got := inCharge([]Reading{limit(FiveHour, 62, nil), limit(Week, week, nil)}, "")
		if key(got) != Week || got.State != want || got.Blocked || !got.BackAt.IsZero() {
			t.Errorf("week at %v%%: got %+v, want the week in charge and %q", week, got, want)
		}
	}
}

func TestALimitForOneModelGroupOnlyBlocksSessionsInThatGroup(t *testing.T) {
	readings := []Reading{limit(FiveHour, 62, nil), limit(Week, 40, nil),
		limit("week-large", 0, func(r *Reading) { r.Group = "large" })}
	if inCharge(readings, "small").Blocked {
		t.Error("a session in another group was blocked")
	}
	if got := inCharge(readings, ""); key(got) != Week {
		t.Errorf("no group: %q in charge, want the week", key(got))
	}
	if got := inCharge(readings, "large"); !got.Blocked || key(got) != "week-large" {
		t.Errorf("the large group: got %+v, want its own limit in charge and blocking", got)
	}
}

func TestStaleExpiredAndCountOnlyReadingsAreNeitherClearNorBlocked(t *testing.T) {
	ignored := []Reading{
		limit(Week, 0, func(r *Reading) { r.Read = now.Add(-601 * time.Second) }),
		limit(FiveHour, 0, func(r *Reading) { r.Reset = now }),
		limit("requests", 0, func(r *Reading) { r.Verified = false }),
	}
	for name, readings := range map[string][]Reading{"readings nothing can act on": ignored, "no readings": nil} {
		if got := inCharge(readings, ""); got.Limit != nil || got.State != Unknown || got.Blocked || !got.BackAt.IsZero() {
			t.Errorf("%s: got %+v, want nothing known", name, got)
		}
	}
	got := inCharge(append(ignored, limit(FiveHour, 62, nil)), "")
	if got.Limit == nil || got.Limit.Left != 62 || got.Blocked {
		t.Errorf("got %+v, want the one fresh reading in charge and nothing blocked", got)
	}
}

func TestAMissingWeeklyReadingLeavesTheFiveHourWindowInCharge(t *testing.T) {
	if got := inCharge([]Reading{limit(FiveHour, 30, nil)}, ""); key(got) != FiveHour {
		t.Errorf("%q in charge, want the 5-hour window", key(got))
	}
}

func TestATieGoesToTheLimitThatHoldsLongerAndAnUnknownResetIsNeverGuessed(t *testing.T) {
	if got := inCharge([]Reading{limit(FiveHour, 8, nil), limit(Week, 8, nil)}, ""); key(got) != Week {
		t.Errorf("%q in charge of a tie, want the week", key(got))
	}
	open := inCharge([]Reading{limit(FiveHour, 0, nil), limit(Week, 0, func(r *Reading) { r.Reset = time.Time{} })}, "")
	if key(open) != Week || !open.Blocked || !open.BackAt.IsZero() {
		t.Errorf("got %+v, want the week in charge, the provider blocked and no time to be back", open)
	}
}

// The rest has no JavaScript counterpart: the window is handed one account's
// rows, while Relay's store holds every provider and account together.

func TestAnotherAccountsReadingsAreNeitherClearNorBlocked(t *testing.T) {
	other := func(r *Reading) { r.Account = "someone-else" }
	if got := inCharge([]Reading{limit(Week, 0, other), limit(FiveHour, 3, other)}, ""); got.Limit != nil || got.State != Unknown || got.Blocked {
		t.Errorf("got %+v, want nothing known about this account", got)
	}
	got := inCharge([]Reading{limit(Week, 0, other), limit(FiveHour, 62, nil)}, "")
	if key(got) != FiveHour || got.State != Available || got.Blocked {
		t.Errorf("got %+v, want this account's own reading in charge", got)
	}
	elsewhere := func(r *Reading) { r.Provider = "codex" }
	if got := inCharge([]Reading{limit(Week, 0, elsewhere)}, ""); got.Limit != nil || got.Blocked {
		t.Errorf("got %+v, want another provider's limit left out", got)
	}
}

func TestStandingsAnswerForEachProviderAndModelGroup(t *testing.T) {
	gemini := func(r *Reading) { r.Provider, r.Group = "antigravity", "Gemini Models" }
	others := func(r *Reading) { r.Provider, r.Group = "antigravity", "Claude and GPT models" }
	codex := func(r *Reading) { r.Provider, r.Account = "codex", "a1b2" }
	got := Standings([]Reading{
		limit(FiveHour, 62, nil), limit(Week, 9, nil),
		limit(FiveHour, 96, gemini), limit(Week, 0, gemini),
		limit(FiveHour, 100, others), limit(Week, 100, others),
		limit(FiveHour, 4, codex), limit(Week, 85, codex),
	}, now)
	want := []struct {
		provider, group, key string
		state                State
		blocked              bool
		back                 time.Time
	}{
		{"antigravity", "Claude and GPT models", Week, Available, false, time.Time{}},
		{"antigravity", "Gemini Models", Week, Exhausted, true, now.Add(50 * time.Hour)},
		{"claude", "", Week, Low, false, time.Time{}},
		{"codex", "", FiveHour, Prepare, false, time.Time{}},
	}
	if len(got) != len(want) {
		t.Fatalf("%d answers, want %d: %+v", len(got), len(want), got)
	}
	for i, w := range want {
		g := got[i]
		if g.Provider != w.provider || g.Group != w.group || key(g.Charge) != w.key || g.State != w.state ||
			g.Blocked != w.blocked || !g.BackAt.Equal(w.back) {
			t.Errorf("answer %d = %+v, want %+v", i, g, w)
		}
	}
	if got[3].Account != "a1b2" {
		t.Errorf("codex account = %q, want the one its readings name", got[3].Account)
	}
}

func TestStandingsAddLimitsForEveryModelToEachGroup(t *testing.T) {
	spark := func(r *Reading) { r.Group = "Spark" }
	got := Standings([]Reading{limit(Week, 0, nil), limit(FiveHour, 80, spark)}, now)
	if len(got) != 2 || got[0].Group != "" || got[1].Group != "Spark" {
		t.Fatalf("got %+v, want an answer for every model and one for the group", got)
	}
	if !got[1].Blocked || key(got[1].Charge) != Week {
		t.Errorf("the group: got %+v, want it blocked by the limit that covers every model", got[1])
	}
}

func TestReadingsThatCannotBeTrustedNeverTriggerAPercentageAction(t *testing.T) {
	stale := func(r *Reading) { r.Read = now.Add(-11 * time.Minute) }
	for name, readings := range map[string][]Reading{
		"stale":      {limit(Week, 0, stale), limit(FiveHour, 4, stale)},
		"expired":    {limit(Week, 0, func(r *Reading) { r.Reset = now.Add(-time.Second) })},
		"count-only": {limit("requests", 0, func(r *Reading) { r.Verified = false }), limit("messages", 3, func(r *Reading) { r.Verified = false })},
	} {
		got := Standings(readings, now)
		if len(got) != 1 || got[0].State != Unknown || got[0].Blocked || got[0].Limit != nil || !got[0].BackAt.IsZero() {
			t.Errorf("%s: got %+v, want the provider listed with nothing known", name, got)
		}
	}
	if got := Standings(nil, now); len(got) != 0 {
		t.Errorf("missing: got %+v, want no answer at all", got)
	}

	// The account signed in before ran out, also on a limit for one model
	// group. The one in use now has not, and has no such limit.
	before := func(r *Reading) { r.Account, r.Read = "before", now.Add(-5*time.Minute) }
	got := Standings([]Reading{limit(Week, 0, before), limit(FiveHour, 2, before),
		limit("week-large", 0, func(r *Reading) { before(r); r.Group = "large" }),
		limit(Week, 64, func(r *Reading) { r.Account = "current" })}, now)
	if len(got) != 1 || got[0].Account != "current" || got[0].Group != "" || got[0].State != Available || got[0].Blocked {
		t.Errorf("mismatched account: got %+v, want only the current account, clear", got)
	}
}
