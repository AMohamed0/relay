// Package autopilot holds the fixed routing rules a workspace in Autopilot
// follows: which model takes which kind of work, when work moves to another
// list, and when Relay stops and asks. They are plain rules. No model manages
// the others and nothing here polls.
package autopilot

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/AMohamed0/relay/internal/models"
	"github.com/AMohamed0/relay/internal/storage"
	"github.com/AMohamed0/relay/internal/usage"
)

// Role is a kind of work.
type Role string

const (
	// Plan splits a goal into features and marks the easy and the very hard ones.
	Plan Role = "plan"
	// Hard is for work that is very difficult and time consuming to implement.
	Hard Role = "hard"
	// Feature is one feature for one model, never two.
	Feature Role = "feature"
	// Quick is for a defined goal and an easy, simple task.
	Quick Role = "quick"
	// Review checks a change, and is never done by the model that wrote it.
	Review Role = "review"
	// Security audits a change for vulnerabilities, never by the model that wrote it.
	Security Role = "security"
)

// Model is one model a provider offers, as Relay starts it.
type Model struct {
	// Name is what the routing lists call it.
	Name string
	// Provider is Relay's name for the tool that runs it.
	Provider string
	// Family is the model's name without its version, as models.Family
	// reads it from a model ID. The routing names families, so that a new
	// version takes the work as soon as the provider's tool lists it.
	Family string
	// ID is the provider's own name for the model. On the lists it is the
	// ID to fall back on while the tool has not said what it offers;
	// WithVersion puts the newest version's ID in its place.
	ID string
	// Label is the tool's own name for the version, such as "Fable 5.2",
	// once WithVersion found it.
	Label string
	// Group is the provider's allowance group the model draws on, when the
	// provider keeps separate limits for groups of models.
	Group string
}

// routed are the model families the routing may name.
var routed = map[string]Model{
	"fable":    {Name: "Fable", Provider: "claude", Family: "fable", ID: "fable", Group: "Fable"},
	"opus":     {Name: "Opus", Provider: "claude", Family: "opus", ID: "opus", Group: "Opus"},
	"haiku":    {Name: "Haiku", Provider: "claude", Family: "haiku", ID: "haiku", Group: "Haiku"},
	"astra":    {Name: "Astra", Provider: "codex", Family: "astra", ID: "gpt-6.3-astra"},
	"sol":      {Name: "Sol", Provider: "codex", Family: "sol", ID: "gpt-6.2-sol"},
	"luna":     {Name: "Luna", Provider: "codex", Family: "luna", ID: "gpt-6-luna"},
	"terra":    {Name: "Terra", Provider: "codex", Family: "terra", ID: "gpt-6.1-terra"},
	"neon":     {Name: "Neon", Provider: "antigravity", Family: "neon-high", ID: "gemini-4-neon-high", Group: "Gemini Models"},
	"hydrogen": {Name: "Hydrogen", Provider: "antigravity", Family: "hydrogen-medium", ID: "gemini-4-hydrogen-medium", Group: "Gemini Models"},
}

// WithVersion returns the model as the newest version of its family that
// the provider's tool lists, with that version's ID and the tool's name for
// it. A family the tool does not list stays as it is.
func WithVersion(model Model, offered []models.Model) Model {
	if newest, ok := models.Newest(offered, model.Family); ok {
		model.ID, model.Label = newest.ID, newest.Label
	}
	return model
}

// versioned is WithVersion with what the provider's tool last told the store.
// A store that cannot be read leaves the model as it is: the tool then
// starts the family's own name, which it resolves itself.
func versioned(ctx context.Context, store *storage.Store, model Model) Model {
	list, found, err := store.Models(ctx, model.Provider)
	if err != nil || !found {
		return model
	}
	return WithVersion(model, list.Models)
}

// routes lists, for each kind of work, the models that may take it, in order.
var routes = map[Role][]string{
	Plan:     {"fable", "astra"},
	Hard:     {"fable", "astra"},
	Feature:  {"neon", "opus", "sol"},
	Quick:    {"haiku", "luna", "terra", "hydrogen"},
	Review:   {"astra", "fable"},
	Security: {"fable", "astra", "neon"},
}

// Route returns the models that may take a kind of work, in order.
func Route(role Role) []Model {
	list := make([]Model, 0, len(routes[role]))
	for _, key := range routes[role] {
		list = append(list, routed[key])
	}
	return list
}

// Roles lists every kind of work in the order the window shows them.
func Roles() []Role { return []Role{Plan, Hard, Feature, Quick, Review, Security} }

// room is how much of the limit in charge must be left for a model to take
// new work: more than the 5% at which a handoff is prepared.
const room = 5.0

// ErrBlocked means every model listed for a kind of work is out of
// allowance. Relay stops and asks.
type ErrBlocked struct {
	Role Role
	// Back is the earliest time one of the models is known to be back, or
	// zero when no provider said.
	Back time.Time
}

func (e *ErrBlocked) Error() string {
	return fmt.Sprintf("autopilot: every model for %s work is out of allowance", e.Role)
}

// ErrUnlisted means the work named a kind of work or a model that is not on
// the lists. Relay stops and asks.
var ErrUnlisted = errors.New("autopilot: not on the routing lists")

// Pick returns the first model listed for a kind of work that has room. A
// model named in skip is passed over: the author of a change under review.
//
// A provider with no verified reading is taken to have room. Its allowance is
// unknown, and unknown is not the same as used up: if it is used up, the
// provider says so itself when the work starts.
func Pick(role Role, standings []usage.Standing, skip string) (Model, error) {
	return PickAmong(role, standings, skip, nil)
}

// PickAmong is Pick on a Mac where not every provider is installed. A model
// whose provider installed reports as missing is passed over, so that the
// next one on the list takes the work: a provider that is not there has no
// reading, and would otherwise be taken to have room. Nil means all are.
func PickAmong(role Role, standings []usage.Standing, skip string, installed func(provider string) bool) (Model, error) {
	return PickApart(role, standings, func(model Model) bool { return model.Name == skip }, installed)
}

// PickApart is PickAmong for work that more than one model must stay out
// of, such as the review of a comparison, which neither model compared may
// give. skip says which models those are.
func PickApart(role Role, standings []usage.Standing, skip func(Model) bool, installed func(provider string) bool) (Model, error) {
	list := Route(role)
	if len(list) == 0 {
		return Model{}, fmt.Errorf("%w: %q work", ErrUnlisted, role)
	}
	blocked := &ErrBlocked{Role: role}
	present := false
	for _, model := range list {
		if installed != nil && !installed(model.Provider) {
			continue
		}
		present = true
		if skip(model) {
			continue
		}
		free, back := hasRoom(model, standings)
		if free {
			return model, nil
		}
		if !back.IsZero() && (blocked.Back.IsZero() || back.Before(blocked.Back)) {
			blocked.Back = back
		}
	}
	if !present {
		return Model{}, fmt.Errorf("%w: no provider listed for %q work is installed", ErrUnlisted, role)
	}
	return Model{}, blocked
}

// hasRoom reports whether a model's provider has room for new work, and when
// it is back if it does not.
func hasRoom(model Model, standings []usage.Standing) (bool, time.Time) {
	allowance := AllowanceOf(model, standings)
	return !allowance.Known || (!allowance.Blocked && allowance.Left > room), allowance.Back
}

// Allowance is what is left for a model to work with.
type Allowance struct {
	// Known is false when its provider has no verified reading. Left and
	// Blocked then say nothing.
	Known bool
	// Left is the percentage left of the tightest limit that covers the model.
	Left    float64
	Blocked bool
	// Back is when a blocked model is back, or zero when its provider did not say.
	Back time.Time
}

// AllowanceOf returns what is left for a model. Limits for the model's own
// group and limits for every model of its provider all count, and the
// tightest decides.
func AllowanceOf(model Model, standings []usage.Standing) Allowance {
	var out Allowance
	for _, standing := range standings {
		if standing.Provider != model.Provider || (standing.Group != "" && standing.Group != model.Group) || standing.Limit == nil {
			continue
		}
		if !out.Known || standing.Limit.Left < out.Left {
			out.Left = standing.Limit.Left
		}
		out.Known = true
		if standing.Blocked {
			out.Blocked = true
			if standing.BackAt.After(out.Back) {
				out.Back = standing.BackAt
			}
		}
	}
	return out
}

// Hint says in a sentence what a kind of work is for.
func Hint(role Role) string {
	return map[Role]string{
		Plan:     "Splits a goal into features and marks the easy ones and the very hard ones.",
		Hard:     "Only when the work is very difficult and time consuming.",
		Feature:  "One feature goes to one model. The next feature is delegated again, on its own.",
		Quick:    "Only when the goal is defined and the task is easy and simple. Medium thinking, never low.",
		Review:   "Never the model that wrote the change.",
		Security: "Security audit of a change, never by the model that wrote it.",
	}[role]
}

// Signal is a plain fact about a piece of work that can move it to another
// list. No model judges difficulty after the plan.
type Signal string

const (
	// CannotFinish is the implementer's own report that it cannot finish.
	CannotFinish Signal = "cannot-finish"
	// FailedReview is a review that found the work wanting.
	FailedReview Signal = "failed-review"
)

// reviewRounds is how many failed reviews move a feature up to the Hard list.
const reviewRounds = 2

// MaxHandoffs is how many handoffs one task may have before Relay stops and asks.
const MaxHandoffs = 3

// ErrStillFails means work on the Hard list failed again. Nothing is above
// that list, so Relay stops and asks.
var ErrStillFails = errors.New("autopilot: the work still fails after moving up to the Hard list")

// Work is where one piece of work stands in the routing.
type Work struct {
	Role Role
	// FailedReviews counts reviews that found the work wanting.
	FailedReviews int
	// MovedUp is true once a feature has moved to the Hard list. It moves once.
	MovedUp bool
}

// After returns where a piece of work stands after a signal. It reports true
// when the work moved to another list and so needs a model from that list.
func After(work Work, signal Signal) (Work, bool, error) {
	if signal == FailedReview {
		work.FailedReviews++
	}
	switch work.Role {
	case Quick:
		// Work that turned out not to be easy becomes an ordinary feature.
		work.Role, work.FailedReviews = Feature, 0
		return work, true, nil
	case Feature:
		if signal == CannotFinish || work.FailedReviews >= reviewRounds {
			if work.MovedUp {
				return work, false, ErrStillFails
			}
			work.Role, work.MovedUp, work.FailedReviews = Hard, true, 0
			return work, true, nil
		}
		// Review findings go back to the implementer.
		return work, false, nil
	case Hard:
		if signal == CannotFinish || work.FailedReviews >= reviewRounds {
			return work, false, ErrStillFails
		}
		return work, false, nil
	default:
		return work, false, fmt.Errorf("%w: %q work does not move between lists", ErrUnlisted, work.Role)
	}
}

// Effort is the thinking level a kind of work runs at, given the level the
// person set. Quick work runs at medium, or high if set, and never low.
// Other work is left at the provider's own default.
func Effort(role Role, set string) string {
	if role != Quick {
		return ""
	}
	if set == "high" {
		return "high"
	}
	return "medium"
}
