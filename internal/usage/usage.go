// Package usage holds what Relay knows about a provider's subscription
// allowance and the rules that decide what a reading means.
//
// The rules are the ones the window already uses, in frontend/usage. Each
// function names the JavaScript it mirrors, and the tests follow the
// JavaScript tests case for case, so a change to one side that is not made on
// the other fails a test.
//
// Subscription allowance is the only thing kept here. How full a
// conversation's context window is belongs to the session, never to a limit.
package usage

import (
	"errors"
	"math"
	"strings"
	"time"
)

// Keys for the two windows every provider has, so the window can show them
// side by side whichever provider they came from.
const (
	FiveHour = "5h"
	Week     = "week"
)

// LocalAccount files a reading under whichever account the provider's tool is
// signed in to on this machine. Claude Code and Antigravity do not name the
// account in what they report, so Relay cannot tell two of their accounts apart.
const LocalAccount = "local"

const (
	// fresh is how long a reading may be acted on after it was taken.
	fresh = 10 * time.Minute
	// skew is how far ahead of Relay's clock a reading may claim to be.
	skew = time.Minute
	// longest bounds the names in a reading.
	longest = 128
)

// Reading is one limit as a provider reported it.
type Reading struct {
	Provider string
	// Account is the account the limit belongs to, or LocalAccount.
	Account string
	// Group is the model group the limit covers. Empty means every model of
	// the provider.
	Group string
	// Key names the limit within its group: FiveHour, Week or the provider's
	// own name for another window.
	Key string
	// Label is the limit's name for display.
	Label string
	// Left is the percentage left, from 0 to 100, when Verified. Otherwise it
	// is a bare count, which no percentage rule may act on.
	Left float64
	// Verified means Left is a real percentage from the provider.
	Verified bool
	// Reset is when the limit refills. Zero means the provider did not say.
	Reset time.Time
	// Read is when the provider reported this.
	Read time.Time
}

// Check reports what is wrong with a reading, or nil. It mirrors the checks
// in readSnapshot in frontend/usage/usage.mjs. That function also reads
// Clearance's file format, which stays in the window.
func (r Reading) Check(now time.Time) error {
	switch {
	case r.Provider == "" || r.Account == "" || r.Key == "":
		return errors.New("usage: a reading needs a provider, an account and a limit")
	case len(r.Group) > longest || len(r.Key) > longest || len(r.Label) > longest || strings.TrimSpace(r.Label) == "":
		return errors.New("usage: a reading needs a short name")
	case r.Read.IsZero() || r.Read.After(now.Add(skew)):
		return errors.New("usage: a reading cannot come from the future")
	case math.IsNaN(r.Left) || math.IsInf(r.Left, 0) || r.Left < 0 || (r.Verified && r.Left > 100):
		return errors.New("usage: a reading needs an amount between nothing and all of it")
	}
	return nil
}

// State is what a reading means right now. The values are the words
// frontend/usage/usage.mjs uses.
type State string

const (
	// Expired means the reset time has passed, so the reading describes a
	// window that is over. It is never taken as the limit having refilled.
	Expired State = "Expired"
	// Stale means the reading is too old, or too far ahead, to act on.
	Stale     State = "Stale"
	Exhausted State = "Exhausted"
	// Count means the reading is not a percentage.
	Count State = "Count"
	// Prepare means 5% or less is left and a handoff should be made ready.
	Prepare State = "Prepare handoff"
	// Low means 10% or less is left.
	Low       State = "Low"
	Available State = "Available"
	// Unknown means no reading can be acted on.
	Unknown State = "Unknown"
)

// StateOf says what a reading means at the given time. It mirrors stateFor in
// frontend/usage/usage.mjs.
func StateOf(r Reading, now time.Time) State {
	switch {
	case !r.Reset.IsZero() && !r.Reset.After(now):
		return Expired
	case now.Sub(r.Read) > fresh || r.Read.After(now.Add(skew)):
		return Stale
	case r.Left == 0:
		return Exhausted
	case !r.Verified:
		return Count
	case r.Left <= 5:
		return Prepare
	case r.Left <= 10:
		return Low
	}
	return Available
}

// Change is how much a limit moved between two readings of the same reset
// period, and whether the two can be compared at all. It mirrors change in
// frontend/usage/usage.mjs.
func Change(current, previous Reading) (float64, bool) {
	same := current.Provider == previous.Provider && current.Account == previous.Account &&
		current.Group == previous.Group && current.Key == previous.Key && current.Verified == previous.Verified
	if !same || current.Reset.IsZero() || !current.Reset.Equal(previous.Reset) || !current.Read.After(previous.Read) {
		return 0, false
	}
	return current.Left - previous.Left, true
}
