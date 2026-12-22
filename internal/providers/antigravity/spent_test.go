package antigravity

import (
	"testing"

	"github.com/AMohamed0/relay/internal/chat"
	"github.com/AMohamed0/relay/internal/events"
)

// The answer to a prompt says what the turn used: agy's own count under
// _meta, and the protocol's usage, which is read when agy's is missing.
func TestATurnReportsTheTokensItUsed(t *testing.T) {
	for name, answer := range map[string]string{
		"agy's own":  `{"jsonrpc":"2.0","result":{"stopReason":"end_turn","usage":{"inputTokens":1,"outputTokens":1,"totalTokens":2},"_meta":{"antigravity":{"turnUsage":{"inputTokens":11000,"cachedReadTokens":30000,"outputTokens":900,"totalTokens":41900}}}},"id":5}`,
		"protocol's": `{"jsonrpc":"2.0","result":{"stopReason":"end_turn","usage":{"inputTokens":11000,"cachedReadTokens":30000,"outputTokens":900,"totalTokens":41900}},"id":5}`,
	} {
		c, told, _ := resting(t, 4)
		c.menu.model = "gemini-4-neon-high"
		if err := c.Send("Check this code."); err != nil {
			t.Fatal(err)
		}
		c.read([]byte(answer))
		ended := told.reports[len(told.reports)-1]
		if ended.CostUSD != .051 || ended.Kind != events.TurnEnded || ended.InputTokens != 41000 || ended.OutputTokens != 900 {
			t.Errorf("with %s count the turn's end is reported as %+v", name, ended)
		}
	}
}

// What agy read from a cache is input too, and it counts that apart. Its
// recordings give the whole beside the parts.
func TestATurnsInputCountsWhatWasReadFromACache(t *testing.T) {
	for file, one := range map[string]struct {
		made int
		want int64
	}{
		"edit.ndjson":         {4, 21847 + 30413},
		"command.ndjson":      {2, 18878 + 14327},
		"stop-running.ndjson": {6, 2339 + 17727},
	} {
		c, told, _ := resting(t, one.made)
		if err := c.Send("go"); err != nil {
			t.Fatal(err)
		}
		play(t, c, told, recording(t, file), func(ask chat.Item) {
			if err := c.Answer(chat.Command{Ask: ask.ID, Option: "allow"}); err != nil {
				t.Fatal(err)
			}
		})
		if ended := told.reports[len(told.reports)-1]; ended.InputTokens != one.want {
			t.Errorf("%s: the turn's end is reported with %d input tokens, want %d", file, ended.InputTokens, one.want)
		}
	}
}
