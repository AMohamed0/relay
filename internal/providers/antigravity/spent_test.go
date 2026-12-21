package antigravity

import (
	"testing"

	"github.com/AMohamed0/relay/internal/events"
)

// The answer to a prompt says what the turn used: agy's own count under
// _meta, and the protocol's usage, which is read when agy's is missing.
func TestATurnReportsTheTokensItUsed(t *testing.T) {
	for name, answer := range map[string]string{
		"agy's own":  `{"jsonrpc":"2.0","result":{"stopReason":"end_turn","usage":{"inputTokens":1,"outputTokens":1,"totalTokens":2},"_meta":{"antigravity":{"turnUsage":{"inputTokens":41000,"outputTokens":900,"totalTokens":41900}}}},"id":5}`,
		"protocol's": `{"jsonrpc":"2.0","result":{"stopReason":"end_turn","usage":{"inputTokens":41000,"outputTokens":900,"totalTokens":41900}},"id":5}`,
	} {
		c, told, _ := resting(t, 4)
		if err := c.Send("Check this code."); err != nil {
			t.Fatal(err)
		}
		c.read([]byte(answer))
		ended := told.reports[len(told.reports)-1]
		if ended.Kind != events.TurnEnded || ended.InputTokens != 41000 || ended.OutputTokens != 900 {
			t.Errorf("with %s count the turn's end is reported as %+v", name, ended)
		}
	}
}
