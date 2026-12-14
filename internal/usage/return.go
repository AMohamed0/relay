package usage

import "time"

// Assignment says which attempt at a task is the one in progress.
type Assignment struct {
	Task    string
	Attempt string
}

// Waiting is the status of a watch whose return has not been offered yet.
const Waiting = "waiting"

// Watch is saved when work leaves a provider that ran out, so that Relay can
// offer to bring it back once the limit that ran out has refilled.
type Watch struct {
	// Assignment is the attempt that took the work over.
	Assignment
	// Provider, Account, Group and Key name the limit that ran out.
	Provider string
	Account  string
	Group    string
	Key      string
	// Reset is when that limit was due to refill.
	Reset time.Time
	// Status is Waiting until the return is offered, declined or overtaken.
	Status string
}

// ShouldPromptReturn reports whether to offer bringing the work back. It
// mirrors shouldPromptReturn in frontend/usage/return.mjs, where one key
// stands for the group and the limit together.
//
// The offer needs a verified reading of the very limit that ran out, taken
// after its reset and no more than ten minutes ago, with more than 10% left
// and a reset still ahead. The clock alone never brings a provider back. The
// offer is only a prompt: it gives nobody write access.
func ShouldPromptReturn(watch Watch, active Assignment, reading *Reading, now time.Time) bool {
	if watch.Status != Waiting || reading == nil {
		return false
	}
	if watch.Task == "" || watch.Attempt == "" || watch.Assignment != active {
		return false
	}
	if watch.Provider == "" || watch.Account == "" || watch.Key == "" ||
		reading.Provider != watch.Provider || reading.Account != watch.Account ||
		reading.Group != watch.Group || reading.Key != watch.Key {
		return false
	}
	return reading.Verified && reading.Left > 10 && reading.Left <= 100 &&
		!watch.Reset.IsZero() && !reading.Reset.IsZero() &&
		!reading.Read.IsZero() && !reading.Read.Before(watch.Reset) &&
		!reading.Read.After(now) && now.Sub(reading.Read) <= fresh && reading.Reset.After(now)
}
