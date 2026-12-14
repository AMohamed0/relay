package usage

import (
	"math"
	"testing"
	"time"
)

// These tests follow frontend/usage/return.test.mjs one for one.

var (
	active = Assignment{Task: "42", Attempt: "b"}
	// The window ran out and was due back a second ago.
	watch = Watch{Assignment: active, Provider: "claude", Account: LocalAccount, Key: FiveHour,
		Reset: now.Add(-time.Second), Status: Waiting}
	// A reading of the new window, taken just now.
	refilled = Reading{Provider: "claude", Account: LocalAccount, Key: FiveHour, Label: "5 hours",
		Left: 94, Verified: true, Read: now, Reset: now.Add(5 * time.Hour)}
)

func TestOfferAReturnOnlyForAFreshReplenishedWindowAndAPendingRequest(t *testing.T) {
	if !ShouldPromptReturn(watch, active, &refilled, now) {
		t.Fatal("a refilled window with the request pending was not offered")
	}
	for _, status := range []string{"off", "ready", "dismissed", "complete", ""} {
		w := watch
		w.Status = status
		if ShouldPromptReturn(w, active, &refilled, now) {
			t.Errorf("offered with the request %q", status)
		}
	}
	// Each part of the identity must match, and must be there to match.
	sides := func(w *Watch, a *Assignment, r *Reading) map[string][2]*string {
		return map[string][2]*string{
			"task": {&w.Task, &a.Task}, "attempt": {&w.Attempt, &a.Attempt},
			"provider": {&w.Provider, &r.Provider}, "account": {&w.Account, &r.Account}, "limit": {&w.Key, &r.Key},
		}
	}
	for name := range sides(&Watch{}, &Assignment{}, &Reading{}) {
		w, a, r := watch, active, refilled
		*sides(&w, &a, &r)[name][1] = "different"
		if ShouldPromptReturn(w, a, &r, now) {
			t.Errorf("offered for a different %s", name)
		}
		w, a, r = watch, active, refilled
		for _, side := range sides(&w, &a, &r)[name] {
			*side = ""
		}
		if ShouldPromptReturn(w, a, &r, now) {
			t.Errorf("offered with no %s on either side", name)
		}
	}
	// In the JavaScript the group is part of the key. Here it is its own field.
	grouped := refilled
	grouped.Group = "Gemini Models"
	if ShouldPromptReturn(watch, active, &grouped, now) {
		t.Error("offered for the same window of another model group")
	}
}

func TestATimerStaleUnverifiableLowOrCountOnlyReadingCannotTriggerAReturn(t *testing.T) {
	// The JavaScript also tries an amount of the wrong type, which a Reading
	// cannot hold.
	for name, patch := range map[string]func(*Reading){
		"no reset time":               func(r *Reading) { r.Reset = time.Time{} },
		"a reset that is now":         func(r *Reading) { r.Reset = now },
		"read before the old reset":   func(r *Reading) { r.Read = now.Add(-2 * time.Second) },
		"read ahead of the clock":     func(r *Reading) { r.Read = now.Add(time.Millisecond) },
		"a count":                     func(r *Reading) { r.Verified = false },
		"still in the warning range":  func(r *Reading) { r.Left = 10 },
		"more than all of it left":    func(r *Reading) { r.Left = 101 },
		"an amount that is no number": func(r *Reading) { r.Left = math.NaN() },
		"no time of reading":          func(r *Reading) { r.Read = time.Time{} },
	} {
		r := refilled
		patch(&r)
		if ShouldPromptReturn(watch, active, &r, now) {
			t.Errorf("%s: offered", name)
		}
	}
	if ShouldPromptReturn(watch, active, nil, now) {
		t.Error("offered with no reading, on the clock alone")
	}
	unknown := watch
	unknown.Reset = time.Time{}
	if ShouldPromptReturn(unknown, active, &refilled, now) {
		t.Error("offered without knowing when the limit was due back")
	}
	if ShouldPromptReturn(watch, active, &refilled, now.Add(10*time.Minute+time.Millisecond)) {
		t.Error("offered on a reading more than ten minutes old")
	}
	if !ShouldPromptReturn(watch, active, &refilled, now.Add(10*time.Minute)) {
		t.Error("a reading exactly ten minutes old was not offered")
	}
}
