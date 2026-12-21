package usage

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"github.com/AMohamed0/relay/internal/models"
)

// Charge is the answer for one allowance: which limit decides, and whether
// the provider can be used.
type Charge struct {
	// Limit is the verified limit with the least left. Nil means no reading
	// can be acted on, which is neither clear nor blocked.
	Limit *Reading
	// State is the state of Limit, or Unknown.
	State State
	// Blocked means a verified limit is at zero.
	Blocked bool
	// BackAt is when every exhausted limit has reset. Zero means the provider
	// is not blocked or did not give a reset time. It is never guessed.
	BackAt time.Time
}

// InCharge reads the limits of one provider account for sessions in one
// model group.
//
// A provider can have several limits at once. The verified limit with the
// least left is in charge, and any verified limit at zero blocks the
// provider. Stale, expired and count-only readings are ignored, and so are
// readings of another account: they are never read as clear and never as
// blocked. A limit for one model group applies only to that group.
func InCharge(readings []Reading, now time.Time, provider, account, group string) Charge {
	var charge *Reading
	var used []Reading
	for _, r := range readings {
		if r.Provider != provider || r.Account != account || (r.Group != "" && r.Group != group) || !r.Verified {
			continue
		}
		if state := StateOf(r, now); state == Expired || state == Stale {
			continue
		}
		if r.Left == 0 {
			used = append(used, r)
		}
		// On a tie the limit that holds longer decides. One with no reset
		// time holds longest, because nobody knows when it ends.
		if charge == nil || r.Left < charge.Left || (r.Left == charge.Left && holdsLonger(r, *charge)) {
			charge = &r
		}
	}
	if charge == nil {
		return Charge{State: Unknown}
	}
	result := Charge{Limit: charge, State: StateOf(*charge, now), Blocked: len(used) > 0}
	for _, r := range used {
		if r.Reset.IsZero() {
			return result
		}
	}
	for _, r := range used {
		if r.Reset.After(result.BackAt) {
			result.BackAt = r.Reset
		}
	}
	return result
}

func holdsLonger(a, b Reading) bool {
	if a.Reset.IsZero() || b.Reset.IsZero() {
		return a.Reset.IsZero() && !b.Reset.IsZero()
	}
	return a.Reset.After(b.Reset)
}

// Standing is where one provider's allowance stands for one model group.
type Standing struct {
	Provider string
	Account  string
	// Group is the model group this answer is for. Empty is the answer for
	// limits that cover every model of the provider.
	Group string
	Charge
}

// Standings answers, from the stored readings, what the window shows for each
// provider: the limit in charge, its state, whether the provider is blocked
// and when it is back. A provider whose limits are all per model group gets
// one answer per group, and one that also has limits for every model gets an
// answer for those as well.
//
// The account a provider reported most recently is taken as the one in use.
// Readings of its other accounts are left out.
func Standings(readings []Reading, now time.Time) []Standing {
	newest := map[string]Reading{}
	for _, r := range readings {
		if last, ok := newest[r.Provider]; !ok || r.Read.After(last.Read) {
			newest[r.Provider] = r
		}
	}
	var out []Standing
	seen := map[[2]string]bool{}
	for _, r := range readings {
		id := [2]string{r.Provider, r.Group}
		account := newest[r.Provider].Account
		if r.Account != account || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, Standing{Provider: r.Provider, Account: account, Group: r.Group,
			Charge: InCharge(readings, now, r.Provider, account, r.Group)})
	}
	slices.SortFunc(out, func(a, b Standing) int {
		return cmp.Or(cmp.Compare(a.Provider, b.Provider), cmp.Compare(a.Group, b.Group))
	})
	return out
}

// FamilyGroup is the name of the allowance group a provider keeps for one
// family of models, such as "Fable" for fable.
func FamilyGroup(family string) string {
	family = strings.ToLower(strings.TrimSpace(family))
	if family == "" {
		return ""
	}
	return strings.ToUpper(family[:1]) + family[1:]
}

// ModelGroup maps the resolved provider ID to its independent allowance.
// Claude Code keeps some limits for one family of models, such as Fable's
// own weekly limit, which counts only for that family's sessions.
func ModelGroup(provider, model string) string {
	if provider == "claude" {
		return FamilyGroup(models.Family(model))
	}
	if provider == "antigravity" {
		switch {
		case strings.HasPrefix(model, "gemini-"):
			return "Gemini Models"
		case strings.HasPrefix(model, "claude-"), strings.HasPrefix(model, "gpt-"):
			return "Claude and GPT models"
		}
	}
	return ""
}
