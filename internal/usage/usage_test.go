package usage

import (
	"math"
	"strings"
	"testing"
	"time"
)

// These tests follow frontend/usage/usage.test.mjs. Two of its tests have no
// counterpart here: the one for Clearance's file format, which only the
// window reads, and the one for late snapshots, which the store answers and
// internal/storage tests.

var now = time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)

// weekly is the reading the JavaScript tests start from: 9% of the week left,
// read just now, resetting in ten minutes.
func weekly(patch func(*Reading)) Reading {
	r := Reading{Provider: "claude", Account: LocalAccount, Key: Week, Label: "Weekly",
		Left: 9, Verified: true, Read: now, Reset: now.Add(600 * time.Second)}
	if patch != nil {
		patch(&r)
	}
	return r
}

func TestExpiredAndStaleReadingsNeverTriggerActions(t *testing.T) {
	for _, c := range []struct {
		name  string
		patch func(*Reading)
		want  State
	}{
		{"the reset has arrived", func(r *Reading) { r.Reset = now }, Expired},
		{"read a second more than ten minutes ago", func(r *Reading) { r.Read = now.Add(-601 * time.Second) }, Stale},
		{"read exactly ten minutes ago", func(r *Reading) { r.Read = now.Add(-600 * time.Second) }, Low},
		// The JavaScript rejects this one when it reads the file. Here the
		// state rule itself must not act on it either.
		{"read more than a minute ahead", func(r *Reading) { r.Read = now.Add(61 * time.Second) }, Stale},
	} {
		if got := StateOf(weekly(c.patch), now); got != c.want {
			t.Errorf("%s: state = %q, want %q", c.name, got, c.want)
		}
	}
}

func TestBoundaryValuesAndHardExhaustion(t *testing.T) {
	for left, want := range map[float64]State{11: Available, 10: Low, 5: Prepare, 0: Exhausted} {
		if got := StateOf(weekly(func(r *Reading) { r.Left = left }), now); got != want {
			t.Errorf("%v%% left: state = %q, want %q", left, got, want)
		}
	}
}

func TestACountIsNeverTreatedAsAPercentage(t *testing.T) {
	count := func(left float64) Reading {
		return weekly(func(r *Reading) { r.Left, r.Verified = left, false })
	}
	if got := StateOf(count(3), now); got != Count {
		t.Errorf("three left of an unknown total: state = %q, want %q", got, Count)
	}
	if got := StateOf(count(0), now); got != Exhausted {
		t.Errorf("none left: state = %q, want %q", got, Exhausted)
	}
}

func TestMalformedOrFutureReadingsAreRejected(t *testing.T) {
	// The JavaScript also rejects a row with both a percentage and a count,
	// one with neither, and amounts or times of the wrong type. A Reading
	// cannot hold any of those. A limit named twice is the store's to reject.
	for name, patch := range map[string]func(*Reading){
		"less than nothing left":      func(r *Reading) { r.Left = -1 },
		"more than all of it left":    func(r *Reading) { r.Left = 101 },
		"an amount that is no number": func(r *Reading) { r.Left = math.NaN() },
		"an endless amount":           func(r *Reading) { r.Left, r.Verified = math.Inf(1), false },
		"no name":                     func(r *Reading) { r.Label = "" },
		"a blank name":                func(r *Reading) { r.Label = "  " },
		"a name too long to show":     func(r *Reading) { r.Group = strings.Repeat("g", 129) },
		"read a minute ahead":         func(r *Reading) { r.Read = now.Add(61 * time.Second) },
		"no time of reading":          func(r *Reading) { r.Read = time.Time{} },
		"no provider":                 func(r *Reading) { r.Provider = "" },
		"no account":                  func(r *Reading) { r.Account = "" },
		"no limit":                    func(r *Reading) { r.Key = "" },
	} {
		if err := weekly(patch).Check(now); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	for name, patch := range map[string]func(*Reading){
		"as reported":                  nil,
		"read a minute ahead at most":  func(r *Reading) { r.Read = now.Add(60 * time.Second) },
		"no reset time":                func(r *Reading) { r.Reset = time.Time{} },
		"a count above a hundred":      func(r *Reading) { r.Left, r.Verified = 250, false },
		"a limit for one model group":  func(r *Reading) { r.Group = "Gemini Models" },
		"nothing left":                 func(r *Reading) { r.Left = 0 },
		"all of it left":               func(r *Reading) { r.Left = 100 },
		"a reset that has gone by":     func(r *Reading) { r.Reset = now.Add(-time.Hour) },
		"a reading from an hour ago":   func(r *Reading) { r.Read = now.Add(-time.Hour) },
		"a name as long as is allowed": func(r *Reading) { r.Label = strings.Repeat("n", 128) },
	} {
		if err := weekly(patch).Check(now); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestCompareMatchingPeriodsAndUnitsOnly(t *testing.T) {
	old := weekly(nil)
	newer := func(patch func(*Reading)) Reading {
		return weekly(func(r *Reading) {
			r.Left, r.Read = 5, now.Add(time.Second)
			if patch != nil {
				patch(r)
			}
		})
	}
	if moved, ok := Change(newer(nil), old); !ok || moved != -4 {
		t.Errorf("change = %v, %v; want four points less", moved, ok)
	}
	for name, patch := range map[string]func(*Reading){
		"another model group":   func(r *Reading) { r.Group = "other" },
		"another limit":         func(r *Reading) { r.Key = "month" },
		"another reset period":  func(r *Reading) { r.Reset = now.Add(700 * time.Second) },
		"a count":               func(r *Reading) { r.Verified = false },
		"read at the same time": func(r *Reading) { r.Read = now },
		"no reset time":         func(r *Reading) { r.Reset = time.Time{} },
		"another provider":      func(r *Reading) { r.Provider = "codex" },
		"another account":       func(r *Reading) { r.Account = "someone-else" },
	} {
		if moved, ok := Change(newer(patch), old); ok {
			t.Errorf("%s: compared, change = %v", name, moved)
		}
	}
}
