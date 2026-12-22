package codex

import (
	"testing"

	"github.com/AMohamed0/relay/internal/events"
)

// The counts are the schema's ThreadTokenUsage, sent after each request to
// the model: total is the thread's, last the request's own.
func TestEachTurnReportsTheTokensItAloneUsed(t *testing.T) {
	c, rec, _ := midway(threadEdit)
	c.commands.model = "gpt-6.3-astra"
	const first, second = "01900000-0000-7000-8000-000000000002", "01900000-0000-7000-8000-000000000003"
	usage := func(turn, total, last string) {
		say(c, "thread/tokenUsage/updated", `{"threadId":"`+threadEdit+`","turnId":"`+turn+`","tokenUsage":{"total":`+total+`,"last":`+last+`,"modelContextWindow":272000}}`)
	}
	// A carried-on thread already counts its earlier turns: the first count only adds the request's own.
	say(c, "turn/started", `{"threadId":"`+threadEdit+`","turn":{"id":"`+first+`","status":"inProgress"}}`)
	usage(first, `{"totalTokens":61000,"cachedInputTokens":50000,"inputTokens":60000,"outputTokens":1000}`, `{"totalTokens":9000,"cachedInputTokens":8000,"inputTokens":8800,"outputTokens":200}`)
	usage(first, `{"totalTokens":70500,"cachedInputTokens":56000,"inputTokens":69200,"outputTokens":1300}`, `{"totalTokens":9500,"inputTokens":9200,"outputTokens":300}`)
	say(c, "turn/completed", `{"threadId":"`+threadEdit+`","turn":{"id":"`+first+`","status":"completed"}}`)
	say(c, "turn/started", `{"threadId":"`+threadEdit+`","turn":{"id":"`+second+`","status":"inProgress"}}`)
	usage(second, `{"totalTokens":80600,"inputTokens":79200,"outputTokens":1400}`, `{"totalTokens":10100,"inputTokens":10000,"outputTokens":100}`)
	say(c, "turn/completed", `{"threadId":"`+threadEdit+`","turn":{"id":"`+second+`","status":"interrupted"}}`)

	var turns []events.Event
	for _, e := range rec.reports {
		if e.Kind == events.TurnEnded || e.Kind == events.Interrupted {
			turns = append(turns, e)
		}
	}
	if len(turns) != 2 {
		t.Fatalf("reported %+v, want two turns", rec.reports)
	}
	// 14K cache hits, 4K new input and 500 output. Earlier hits belong to prior turns.
	if turns[0].CostUSD != 0.0576 {
		t.Errorf("first turn cost %v, want 0.0576", turns[0].CostUSD)
	}
	if turns[0].InputTokens != 8800+9200 || turns[0].OutputTokens != 200+300 {
		t.Errorf("the first turn used %d in and %d out, want 18000 and 500", turns[0].InputTokens, turns[0].OutputTokens)
	}
	if turns[0].Before.InputTokens != 60000-8800 || turns[0].Before.OutputTokens != 1000-200 || turns[1].Before.InputTokens != 69200 {
		t.Errorf("before the turns the thread had used %+v and %+v", turns[0].Before, turns[1].Before)
	}
	if turns[1].InputTokens != 10000 || turns[1].OutputTokens != 100 {
		t.Errorf("the stopped turn used %d in and %d out, want 10000 and 100", turns[1].InputTokens, turns[1].OutputTokens)
	}
}
