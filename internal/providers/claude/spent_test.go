package claude

import (
	"bytes"
	"math"
	"testing"
	"time"

	"github.com/AMohamed0/relay/internal/chat"
	"github.com/AMohamed0/relay/internal/events"
)

// Two turns as Claude Code 2.1.353 ended them, trimmed: its usage is the
// turn's own, and total_cost_usd counts every turn since the program started.
var twoTurns = []string{
	`{"type":"result","subtype":"success","is_error":false,"result":"one","session_id":"s1","uuid":"r1","total_cost_usd":0.0009375900000000001,"usage":{"input_tokens":2,"cache_creation_input_tokens":4647,"cache_read_input_tokens":649,"output_tokens":3}}`,
	`{"type":"result","subtype":"success","is_error":false,"result":"two","session_id":"s1","uuid":"r2","total_cost_usd":0.00100004,"usage":{"input_tokens":2,"cache_creation_input_tokens":39,"cache_read_input_tokens":5295,"output_tokens":3}}`,
}

func TestEachTurnReportsWhatItAloneUsed(t *testing.T) {
	told := &record{}
	c := &Chat{Dir: "/Users/sam/Developer/relay", to: told, stdin: &bytes.Buffer{}, Now: func() time.Time { return time.UnixMilli(1_797_165_000_000) }}
	c.asks, c.streamed, c.block = map[string]request{}, map[string]bool{}, map[int]string{}
	c.shown, c.steps = map[string]chat.Item{}, map[string]chat.Item{}
	for _, line := range twoTurns {
		c.read("conversation-1", []byte(line))
	}
	var turns []events.Event
	for _, e := range told.reports {
		if e.Kind == events.TurnEnded {
			turns = append(turns, e)
		}
	}
	if len(turns) != 2 {
		t.Fatalf("reported %+v, want two ended turns", told.reports)
	}
	if turns[0].InputTokens != 5298 || turns[0].OutputTokens != 3 || math.Abs(turns[0].CostUSD-0.00093759) > 1e-9 {
		t.Errorf("the first turn used %+v", turns[0])
	}
	if turns[1].InputTokens != 5336 || turns[1].OutputTokens != 3 || math.Abs(turns[1].CostUSD-0.00006245) > 1e-9 {
		t.Errorf("the second turn used %d in, %d out, $%.8f; want 5336, 3 and only what it added", turns[1].InputTokens, turns[1].OutputTokens, turns[1].CostUSD)
	}
}
