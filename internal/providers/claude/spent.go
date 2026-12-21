package claude

import "encoding/json"

// turnSpent reads what a turn used from Claude Code's result for it: the
// tokens of the turn's own usage, input counting what was written to and
// read from the cache, and the cost added since the program's last result,
// as total_cost_usd counts every turn since the program started.
func (c *Chat) turnSpent(line []byte) (in, out int64, cost float64) {
	var r struct {
		Cost  *float64 `json:"total_cost_usd"`
		Usage struct {
			Input      int64 `json:"input_tokens"`
			CacheWrite int64 `json:"cache_creation_input_tokens"`
			CacheRead  int64 `json:"cache_read_input_tokens"`
			Output     int64 `json:"output_tokens"`
		} `json:"usage"`
	}
	if json.Unmarshal(line, &r) != nil {
		return 0, 0, 0
	}
	in, out = r.Usage.Input+r.Usage.CacheWrite+r.Usage.CacheRead, r.Usage.Output
	if r.Cost != nil {
		c.mu.Lock()
		cost = *r.Cost - c.costSoFar
		if cost < 0 {
			// The program started again: its count did too.
			cost = *r.Cost
		}
		c.costSoFar = *r.Cost
		c.mu.Unlock()
	}
	return in, out, cost
}
