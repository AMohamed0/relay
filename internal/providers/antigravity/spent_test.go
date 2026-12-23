package antigravity

import (
	"encoding/json"
	"slices"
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

// What fills the context is the last request alone, though agy's count goes
// on through the turn. A count that does not explain it gives no parts.
func TestWhatFillsAgysContext(t *testing.T) {
	var m menu
	for _, one := range []struct {
		update string
		want   []chat.ContextPart
	}{
		{`{"used":16632,"size":1048576,"_meta":{"antigravity":{"turnUsage":{"inputTokens":16539,"outputTokens":93,"cachedReadTokens":0,"thoughtTokens":49}}}}`,
			[]chat.ContextPart{{Name: "New in last request", Tokens: 16539}, {Name: "Thinking", Tokens: 49}, {Name: "Reply", Tokens: 44}}},
		{`{"used":16674,"size":1048576,"_meta":{"antigravity":{"turnUsage":{"inputTokens":18878,"outputTokens":101,"cachedReadTokens":14327,"thoughtTokens":55}}}}`,
			[]chat.ContextPart{{Name: "Reused from cache", Tokens: 14327}, {Name: "New in last request", Tokens: 2339}, {Name: "Thinking", Tokens: 6}, {Name: "Reply", Tokens: 2}}},
		// The next turn counts from nothing again.
		{`{"used":20133,"size":1048576,"_meta":{"antigravity":{"turnUsage":{"inputTokens":2339,"outputTokens":67,"cachedReadTokens":17727,"thoughtTokens":14}}}}`,
			[]chat.ContextPart{{Name: "Reused from cache", Tokens: 17727}, {Name: "New in last request", Tokens: 2339}, {Name: "Thinking", Tokens: 14}, {Name: "Reply", Tokens: 53}}},
		{`{"used":5000,"size":1048576}`, nil},
	} {
		if m.filled(json.RawMessage(one.update)); !slices.Equal(m.parts, one.want) {
			t.Errorf("after %s: %+v, want %+v", one.update, m.parts, one.want)
		}
	}
}
