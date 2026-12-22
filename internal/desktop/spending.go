package desktop

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/AMohamed0/relay/internal/models"
	"github.com/AMohamed0/relay/internal/storage"
)

// Spending is what a session's turns used, as its provider counted them.
type Spending struct {
	// InputTokens counts what was read from a cache too.
	InputTokens  int64 `json:"inputTokens"`
	OutputTokens int64 `json:"outputTokens"`
	// CostUSD is what that would cost at API prices, for priced turns. A range is displayed separately for older records.
	CostUSD float64 `json:"costUsd"`
	Turns   int     `json:"turns"`
	// Tokens and Cost are the window's words for them: "92K in · 2K out"
	// and "$0.43". Either is empty when there is nothing to say.
	Tokens string `json:"tokens"`
	Cost   string `json:"cost"`
}

func spending(s storage.Spent) Spending {
	out := Spending{InputTokens: s.InputTokens, OutputTokens: s.OutputTokens, CostUSD: s.CostUSD, Turns: s.Turns}
	if s.InputTokens > 0 || s.OutputTokens > 0 {
		out.Tokens = compact(s.InputTokens) + " in · " + compact(s.OutputTokens) + " out"
	}
	out.Cost = dollars(s.CostUSD)
	return out
}

func dollars(usd float64) string {
	switch {
	case usd >= .005:
		return fmt.Sprintf("$%.2f", usd)
	case usd > 0:
		return "under $0.01"
	default:
		return ""
	}
}

// Older turns did not retain cache hits. Show both ends of the standard
// price range at the session's selected model, keeping priced turns intact.
func sessionSpending(s storage.Spent, provider, model string) Spending {
	out := spending(s)
	if provider != "codex" && provider != "antigravity" {
		return out
	}
	if s.UnpricedInput > 0 || s.UnpricedOutput > 0 {
		low := models.APIPrice(model, s.UnpricedInput, s.UnpricedInput, s.UnpricedOutput)
		high := models.APIPrice(model, s.UnpricedInput, 0, s.UnpricedOutput)
		if high == 0 {
			out.Cost = ""
			return out
		}
		out.Cost = dollars(s.CostUSD + low)
		if upper := dollars(s.CostUSD + high); upper != out.Cost {
			out.Cost += "–" + upper
		}
	}
	if out.Cost != "" {
		if strings.HasPrefix(out.Cost, "under $") {
			out.Cost = strings.Replace(out.Cost, "under $", "<$", 1)
		} else {
			out.Cost = "≈" + out.Cost
		}
	}
	return out
}

// compact writes a count of tokens the short way: 950, 1.2K, 172K, 1.5M.
func compact(n int64) string {
	short := func(v float64, unit string) string {
		if v < 10 {
			return strconv.FormatFloat(float64(int64(v*10))/10, 'f', -1, 64) + unit
		}
		return strconv.FormatInt(int64(v), 10) + unit
	}
	switch {
	case n < 1000:
		return strconv.FormatInt(n, 10)
	case n < 1_000_000:
		return short(float64(n)/1000, "K")
	default:
		return short(float64(n)/1_000_000, "M")
	}
}

// SessionSpending is one session's line in the week's spending.
type SessionSpending struct {
	Session   string   `json:"session"`
	Title     string   `json:"title"`
	Provider  string   `json:"provider"`
	Workspace string   `json:"workspace"`
	Spent     Spending `json:"spent"`
}

// spendingWeek is how far back the Usage page's list of sessions goes.
const spendingWeek = 7 * 24 * time.Hour

// Spending lists what each session's turns used over the last seven days,
// the sessions that cost most first, then those that used most tokens.
func (u *Usage) Spending(ctx context.Context) ([]SessionSpending, error) {
	spent, err := u.Backend.Store.SpentSince(ctx, time.Now().Add(-spendingWeek))
	if err != nil {
		return nil, err
	}
	out := make([]SessionSpending, 0, len(spent))
	for _, one := range spent {
		n, err := u.Backend.Store.Session(ctx, one.Session)
		if errors.Is(err, storage.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		out = append(out, SessionSpending{Session: n.ID, Title: n.Title, Provider: n.Provider, Workspace: n.Workspace, Spent: sessionSpending(one, n.Provider, n.Model)})
	}
	return out, nil
}
