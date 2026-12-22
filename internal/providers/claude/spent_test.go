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

// carriedOn is a chat that has just picked an earlier conversation up.
func carriedOn() (*Chat, *record) {
	told := &record{}
	c := &Chat{Dir: "/Users/sam/Developer/relay", to: told, stdin: &bytes.Buffer{}, unsure: true, Now: func() time.Time { return time.UnixMilli(1_797_165_000_000) }}
	c.asks, c.streamed, c.block = map[string]request{}, map[string]bool{}, map[int]string{}
	c.shown, c.steps = map[string]chat.Item{}, map[string]chat.Item{}
	return c, told
}

func lastTurn(t *testing.T, told *record) events.Event {
	t.Helper()
	for i := len(told.reports) - 1; i >= 0; i-- {
		if told.reports[i].Kind == events.TurnEnded {
			return told.reports[i]
		}
	}
	t.Fatalf("no turn ended in %+v", told.reports)
	return events.Event{}
}

// Claude Code goes on counting where a carried-on conversation left off.
const carriedOnTurn = `{"type":"result","subtype":"success","is_error":false,"result":"on","session_id":"s1","uuid":"r9","total_cost_usd":55.5,"usage":{"input_tokens":10,"cache_creation_input_tokens":0,"cache_read_input_tokens":90,"output_tokens":5},"modelUsage":{"claude-opus-5-5":{"inputTokens":1000,"outputTokens":300,"cacheReadInputTokens":9000,"cacheCreationInputTokens":500,"costUSD":55},"claude-haiku-5-5":{"inputTokens":200,"outputTokens":20,"cacheReadInputTokens":0,"cacheCreationInputTokens":0,"costUSD":0.5}}}`

func TestACarriedOnConversationsEarlierCostIsNotTheNextTurns(t *testing.T) {
	c, told := carriedOn()
	c.read("s1", []byte(`{"type":"control_response","response":{"subtype":"success","request_id":"relay-usage","response":{"session":{"total_cost_usd":53.5,"model_usage":{"claude-opus-5-5":{"inputTokens":900,"outputTokens":250,"cacheReadInputTokens":8000,"cacheCreationInputTokens":500,"costUSD":53.5}}}}}}`))
	c.read("s1", []byte(carriedOnTurn))
	got := lastTurn(t, told)
	if math.Abs(got.CostUSD-2) > 1e-9 || got.InputTokens != 1300 || got.OutputTokens != 70 {
		t.Errorf("the turn used %d in, %d out, $%.2f; want 1300, 70 and $2.00, its helper's too", got.InputTokens, got.OutputTokens, got.CostUSD)
	}
	if want := (events.Tally{InputTokens: 9400, OutputTokens: 250, CostUSD: 53.5}); got.Before != want {
		t.Errorf("before it: %+v, want %+v", got.Before, want)
	}
}

func TestATurnWhoseEarlierCostIsUnknownClaimsNoneOfIt(t *testing.T) {
	c, told := carriedOn()
	c.read("s1", []byte(carriedOnTurn))
	got := lastTurn(t, told)
	if got.CostUSD != 0 || got.InputTokens != 100 || got.OutputTokens != 5 {
		t.Errorf("the turn used %d in, %d out, $%.2f; want 100, 5 and no cost", got.InputTokens, got.OutputTokens, got.CostUSD)
	}
	if want := (events.Tally{InputTokens: 10_600, OutputTokens: 315, CostUSD: 55.5}); got.Before != want {
		t.Errorf("before it: %+v, want %+v", got.Before, want)
	}
}
