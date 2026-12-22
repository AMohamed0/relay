// Package events defines what a provider can tell Relay about a session.
// Each provider adapter turns what its provider says into these events, so
// the rest of Relay never depends on one provider's wording.
package events

import (
	"errors"
	"strings"
)

// ErrUnsafeID means a report named its conversation with an ID Relay will not
// keep, because it could be read as something else on a command line.
var ErrUnsafeID = errors.New("events: the conversation ID is not one Relay accepts")

// SafeID reports whether a provider's conversation ID may be stored and later
// handed back to that provider's program as an argument when a session is
// resumed. The ID arrives in a report, which anything running in a session
// can send. It must start with a letter or a digit, so it can never be read
// as an option, and hold only letters, digits, dots, dashes and underscores.
// Every provider's own IDs do.
func SafeID(id string) bool {
	if id == "" || len(id) > 128 {
		return false
	}
	for i, c := range []byte(id) {
		letter := c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
		if !letter && (i == 0 || (c != '-' && c != '_' && c != '.')) {
			return false
		}
	}
	return true
}

// Kind says what happened.
type Kind string

const (
	SessionStarted    Kind = "session_started"
	SessionEnded      Kind = "session_ended"
	PromptSubmitted   Kind = "prompt_submitted"
	ToolStarted       Kind = "tool_started"
	ToolFinished      Kind = "tool_finished"
	ToolFailed        Kind = "tool_failed"
	ApprovalRequested Kind = "approval_requested"
	// Attention is the provider saying it is waiting on the person.
	Attention   Kind = "attention"
	Interrupted Kind = "interrupted"
	// TurnEnded carries the result of a turn. It does not mean the task passed.
	TurnEnded     Kind = "turn_ended"
	TurnFailed    Kind = "turn_failed"
	HelperStarted Kind = "helper_started"
	HelperEnded   Kind = "helper_ended"
	// GoalChanged confirms a change requested through the goal command.
	GoalChanged Kind = "goal_changed"
	// GoalEnded says the provider no longer works towards the goal it was
	// given, because it judged it met. It comes before the end of the turn.
	GoalEnded Kind = "goal_ended"
)

// GoalChange travels with the command and comes back only after acceptance.
// Objective is empty on a confirmed clear. Since is the starting commit.
type GoalChange struct {
	Objective, Since string
	// Key distinguishes successive goals with the same wording when the provider identifies them.
	Key         string
	Check, Edit bool
}

// Event is one report from a provider. Fields a provider does not supply stay empty.
type Event struct {
	// Goal carries the accepted change or the objective that completed. It is
	// used in the goal table only, never copied into the event log.
	Goal     GoalChange
	Kind     Kind
	Provider string
	// Session is the provider's own conversation ID.
	Session string
	// Turn is the provider's ID for the prompt this belongs to.
	Turn string
	Tool string
	// ToolUse is the provider's ID for one tool call.
	ToolUse string
	// Detail is what an approval is for, why a session ended or was
	// interrupted, or which kind of attention is wanted. For a tool that
	// started, it is what External finds in its command and nothing else,
	// since a command may hold a secret.
	Detail string
	// Result is the provider's final message for a turn.
	Result string
	// Helper is the provider's ID for one of its own subagents.
	Helper string
	// Digest identifies the exact payload this event came from.
	Digest string
	// InputTokens and OutputTokens are what a turn used, as its provider
	// counted them, on the report that ends the turn. Input counts what was
	// read from a cache too. CostUSD is what the turn would cost at API
	// prices, reported by Claude Code or estimated from known rates.
	InputTokens, OutputTokens int64
	CostUSD                   float64
	// Before is what the provider had counted for the whole conversation
	// when the turn began, zero when it does not say. It takes in turns
	// Relay never saw: made in a terminal, or before Relay kept count.
	Before Tally
}

// Tally is an amount used, as a provider counts it.
type Tally struct {
	InputTokens, OutputTokens int64
	CostUSD                   float64
}

// Key is the identity a provider gives an event, or empty when it gives none.
// A second report with the same key is the same event. Without a key the
// store can only recognise an immediate repeat, by its digest.
func (e Event) Key() string {
	switch e.Kind {
	case ToolStarted, ToolFinished, ToolFailed:
		if e.ToolUse != "" {
			return string(e.Kind) + ":" + e.ToolUse
		}
	case HelperStarted, HelperEnded:
		if e.Helper != "" {
			return string(e.Kind) + ":" + e.Helper
		}
	case PromptSubmitted, TurnEnded, TurnFailed:
		if e.Turn != "" {
			return string(e.Kind) + ":" + e.Turn
		}
	}
	return ""
}

// QuotaRejected accepts provider failures only. Never scan chat or tool output.
func (e Event) QuotaRejected() bool {
	if e.Kind != TurnFailed {
		return false
	}
	message := strings.ToLower(strings.TrimSpace(e.Detail))
	for _, prefix := range []string{"individual quota reached", "quota exceeded", "you've hit your limit", "you’ve hit your limit", "you've hit your usage limit", "you’ve hit your usage limit", "usage limit reached", "rate limit exceeded", "you have exhausted your capacity", "api error: 429"} {
		if strings.HasPrefix(message, prefix) {
			return true
		}
	}
	return false
}

// external are the commands whose effect reaches beyond this Mac and may not
// be undone (push, publish, deploy, merge), so Relay must not repeat them by
// itself after an interrupted session.
var external = []string{
	"git push",
	"gh pr merge",
	"gh pr create",
	"gh release",
	"npm publish",
	"pnpm publish",
	"cargo publish",
	"docker push",
	"kubectl apply",
	"kubectl delete",
	"terraform apply",
	"terraform destroy",
	"helm upgrade",
	"fly deploy",
	"vercel --prod",
	"wrangler deploy",
}

// External names the first command in text whose effect reaches beyond this
// Mac, such as "git push", or is empty when there is none.
func External(text string) string {
	text = strings.ToLower(text)
	for _, command := range external {
		if strings.Contains(text, command) {
			return command
		}
	}
	return ""
}
