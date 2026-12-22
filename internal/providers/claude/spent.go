package claude

import (
	"encoding/json"

	"github.com/AMohamed0/relay/internal/events"
)

// modelUsage is what each model used, as Claude Code counts it for the whole
// conversation, its helpers' turns too.
type modelUsage map[string]struct {
	Input      int64 `json:"inputTokens"`
	CacheWrite int64 `json:"cacheCreationInputTokens"`
	CacheRead  int64 `json:"cacheReadInputTokens"`
	Output     int64 `json:"outputTokens"`
}

func (u modelUsage) tally(cost float64) events.Tally {
	all := events.Tally{CostUSD: cost}
	for _, one := range u {
		all.InputTokens += one.Input + one.CacheWrite + one.CacheRead
		all.OutputTokens += one.Output
	}
	return all
}

// usedBefore takes in what a carried-on conversation had used when Claude
// Code picked it up, from its answer to get_usage. Later answers change
// nothing: each turn's result keeps the count from then on.
func (c *Chat) usedBefore(raw json.RawMessage) {
	var r struct {
		Session *struct {
			Cost   float64    `json:"total_cost_usd"`
			Models modelUsage `json:"model_usage"`
		} `json:"session"`
	}
	if json.Unmarshal(raw, &r) != nil || r.Session == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.unsure {
		c.soFar, c.unsure = r.Session.Models.tally(r.Session.Cost), false
	}
}

// turnSpent reads what a turn used from Claude Code's result for it, and what
// the conversation had used before. The result counts the whole conversation,
// so a turn's share is what it added. Input counts what was written to and
// read from the cache.
func (c *Chat) turnSpent(line []byte) (used, before events.Tally) {
	var r struct {
		Cost   *float64   `json:"total_cost_usd"`
		Models modelUsage `json:"modelUsage"`
		Usage  struct {
			Input      int64 `json:"input_tokens"`
			CacheWrite int64 `json:"cache_creation_input_tokens"`
			CacheRead  int64 `json:"cache_read_input_tokens"`
			Output     int64 `json:"output_tokens"`
		} `json:"usage"`
	}
	if json.Unmarshal(line, &r) != nil {
		return used, before
	}
	own := events.Tally{InputTokens: r.Usage.Input + r.Usage.CacheWrite + r.Usage.CacheRead, OutputTokens: r.Usage.Output}
	if r.Cost == nil {
		return own, before
	}
	total := r.Models.tally(*r.Cost)
	c.mu.Lock()
	defer c.mu.Unlock()
	before = c.soFar
	if r.Models == nil {
		// Only the cost is counted for the whole conversation.
		total.InputTokens, total.OutputTokens = before.InputTokens+own.InputTokens, before.OutputTokens+own.OutputTokens
	}
	switch {
	case c.unsure:
		// What came before was never told, so the turn's own cost is not
		// known. The conversation's is.
		used = own
		before = less(total, own)
	case total.CostUSD < before.CostUSD:
		// Claude Code started its count again.
		used, before = total, events.Tally{}
	default:
		used = less(total, before)
	}
	c.soFar, c.unsure = total, false
	return used, before
}

func less(a, b events.Tally) events.Tally {
	return events.Tally{
		InputTokens:  max(0, a.InputTokens-b.InputTokens),
		OutputTokens: max(0, a.OutputTokens-b.OutputTokens),
		CostUSD:      max(0, a.CostUSD-b.CostUSD),
	}
}
