package autopilot

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/AMohamed0/relay/internal/usage"
)

var now = time.Unix(1_797_165_000, 0)

// standing is one provider's limit in charge with that much left.
func standing(provider, group string, left float64) usage.Standing {
	reading := usage.Reading{Provider: provider, Account: usage.LocalAccount, Group: group, Key: usage.FiveHour, Label: "5-hour window", Left: left, Verified: true, Read: now}
	s := usage.Standing{Provider: provider, Account: usage.LocalAccount, Group: group}
	s.Limit = &reading
	if left <= 0 {
		s.Blocked, s.BackAt = true, now.Add(2*time.Hour)
	}
	return s
}

func names(list []Model) []string {
	out := make([]string, len(list))
	for i, m := range list {
		out[i] = m.Name
	}
	return out
}

func TestTheRoutesAreTheOnesThePlanLists(t *testing.T) {
	want := map[Role][]string{
		Plan:     {"Fable", "Astra"},
		Hard:     {"Fable", "Astra"},
		Feature:  {"Neon", "Opus", "Sol"},
		Quick:    {"Haiku", "Luna", "Terra", "Hydrogen"},
		Review:   {"Astra", "Fable"},
		Security: {"Fable", "Astra", "Neon"},
	}
	if len(Roles()) != len(want) {
		t.Fatalf("roles = %v", Roles())
	}
	for role, list := range want {
		got := names(Route(role))
		if len(got) != len(list) {
			t.Errorf("%s = %v, want %v", role, got, list)
			continue
		}
		for i := range list {
			if got[i] != list[i] {
				t.Errorf("%s = %v, want %v", role, got, list)
				break
			}
		}
		for _, model := range Route(role) {
			if model.Provider == "" || model.ID == "" {
				t.Errorf("%s lists %q without a provider or a model ID", role, model.Name)
			}
		}
	}
}

func TestPickTakesTheFirstModelWithRoom(t *testing.T) {
	// Nothing is known yet: unknown is not used up, so the first on the list takes the work.
	if got, err := Pick(Feature, nil, ""); err != nil || got.Name != "Neon" {
		t.Errorf("with no readings: %v, %v; want Neon", got.Name, err)
	}
	for name, c := range map[string]struct {
		role      Role
		standings []usage.Standing
		skip      string
		want      string
	}{
		"plenty left everywhere":            {Feature, []usage.Standing{standing("antigravity", "Gemini Models", 60), standing("claude", "", 80)}, "", "Neon"},
		"exactly 5% is not room":            {Feature, []usage.Standing{standing("antigravity", "Gemini Models", 5), standing("claude", "", 80)}, "", "Opus"},
		"just over 5% is room":              {Feature, []usage.Standing{standing("antigravity", "Gemini Models", 6)}, "", "Neon"},
		"two providers out":                 {Feature, []usage.Standing{standing("antigravity", "Gemini Models", 0), standing("claude", "", 3), standing("codex", "", 40)}, "", "Sol"},
		"another group's limit is not ours": {Feature, []usage.Standing{standing("antigravity", "Claude and GPT models", 0)}, "", "Neon"},
		"a limit for every model counts":    {Feature, []usage.Standing{standing("antigravity", "", 2), standing("antigravity", "Gemini Models", 90)}, "", "Opus"},
		"a review never goes to the author": {Review, []usage.Standing{standing("codex", "", 90), standing("claude", "", 90)}, "Astra", "Fable"},
		"quick work starts with Haiku":      {Quick, []usage.Standing{standing("claude", "", 50)}, "", "Haiku"},
		"quick work moves down its list":    {Quick, []usage.Standing{standing("claude", "", 1), standing("codex", "", 4)}, "", "Hydrogen"},
	} {
		got, err := Pick(c.role, c.standings, c.skip)
		if err != nil || got.Name != c.want {
			t.Errorf("%s: %v, %v; want %s", name, got.Name, err, c.want)
		}
	}
}

// A provider that is not installed has no reading, and no reading counts as
// room. Its models are passed over all the same, so the work goes to the
// next one on the list and not to a program that is not there.
func TestPickPassesOverAProviderThatIsNotInstalled(t *testing.T) {
	without := func(missing ...string) func(string) bool {
		return func(provider string) bool { return !slices.Contains(missing, provider) }
	}
	if got, err := PickAmong(Feature, nil, "", without("antigravity")); err != nil || got.Name != "Opus" {
		t.Errorf("Feature work without Antigravity went to %q, %v; want Opus", got.Name, err)
	}
	if got, err := PickAmong(Feature, nil, "", without("antigravity", "claude")); err != nil || got.Name != "Sol" {
		t.Errorf("Feature work with only Codex went to %q, %v; want Sol", got.Name, err)
	}
	// With everything installed nothing changes.
	if got, err := PickAmong(Feature, nil, "", without()); err != nil || got.Name != "Neon" {
		t.Errorf("Feature work went to %q, %v; want Neon", got.Name, err)
	}
	// Nothing on the list installed is not the same as everything used up.
	var blocked *ErrBlocked
	if _, err := PickAmong(Plan, nil, "", without("claude", "codex")); !errors.Is(err, ErrUnlisted) || errors.As(err, &blocked) {
		t.Errorf("Plan work with neither of its providers gave %v, want it refused as not on the lists", err)
	}
}

func TestPickStopsWhenEveryModelIsBlocked(t *testing.T) {
	_, err := Pick(Plan, []usage.Standing{standing("claude", "", 0), standing("codex", "", 4)}, "")
	var blocked *ErrBlocked
	if !errors.As(err, &blocked) || blocked.Role != Plan {
		t.Fatalf("err = %v, want every Plan model blocked", err)
	}
	// Only Claude said when it is back, so that is the time known.
	if !blocked.Back.Equal(now.Add(2 * time.Hour)) {
		t.Errorf("back at %v, want the reset the provider reported", blocked.Back)
	}
	// The only reviewer left is the author.
	if _, err := Pick(Review, []usage.Standing{standing("claude", "", 0)}, "Astra"); !errors.As(err, &blocked) {
		t.Errorf("a review with only its author free: %v, want blocked", err)
	}
	if _, err := Pick("merge", nil, ""); !errors.Is(err, ErrUnlisted) {
		t.Errorf("work that is not on the lists: %v, want ErrUnlisted", err)
	}
}

func TestWorkMovesBetweenListsOnPlainSignalsOnly(t *testing.T) {
	// A feature whose implementer says it cannot finish moves up, once.
	work, moved, err := After(Work{Role: Feature}, CannotFinish)
	if err != nil || !moved || work.Role != Hard || !work.MovedUp {
		t.Fatalf("after cannot-finish: %+v, %v, %v", work, moved, err)
	}
	if _, _, err := After(work, CannotFinish); !errors.Is(err, ErrStillFails) {
		t.Errorf("failing again on the Hard list: %v, want a stop", err)
	}
	// One failed review sends the findings back. The second moves the feature up.
	work, moved, err = After(Work{Role: Feature}, FailedReview)
	if err != nil || moved || work.Role != Feature || work.FailedReviews != 1 {
		t.Fatalf("after one failed review: %+v, %v, %v", work, moved, err)
	}
	work, moved, err = After(work, FailedReview)
	if err != nil || !moved || work.Role != Hard || work.FailedReviews != 0 {
		t.Fatalf("after two failed reviews: %+v, %v, %v", work, moved, err)
	}
	// On the Hard list the count starts again, and two more failures stop the work.
	work, moved, err = After(work, FailedReview)
	if err != nil || moved {
		t.Fatalf("a first failed review on the Hard list: %+v, %v, %v", work, moved, err)
	}
	if _, _, err := After(work, FailedReview); !errors.Is(err, ErrStillFails) {
		t.Errorf("a second failed review on the Hard list: %v, want a stop", err)
	}
	// Quick work that is not easy becomes an ordinary feature, which can still move up.
	work, moved, err = After(Work{Role: Quick}, CannotFinish)
	if err != nil || !moved || work.Role != Feature || work.MovedUp {
		t.Fatalf("quick work that was not easy: %+v, %v, %v", work, moved, err)
	}
	if _, _, err := After(Work{Role: Review}, FailedReview); !errors.Is(err, ErrUnlisted) {
		t.Errorf("a review does not move between lists: %v", err)
	}
}

func TestQuickWorkNeverRunsAtLowThinking(t *testing.T) {
	for set, want := range map[string]string{"": "medium", "low": "medium", "medium": "medium", "high": "high", "max": "medium"} {
		if got := Effort(Quick, set); got != want {
			t.Errorf("quick work with %q set runs at %q, want %q", set, got, want)
		}
	}
	if got := Effort(Feature, "high"); got != "" {
		t.Errorf("feature work runs at %q, want the provider's own default", got)
	}
}
