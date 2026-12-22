package claude

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	"github.com/AMohamed0/relay/internal/chat"
)

// steps records each state a driver tells, with whether something still runs.
type steps struct {
	record
	told []string
}

func (s *steps) State(state chat.State) {
	word := state.Status
	if state.Background {
		word += "+"
	}
	s.told = append(s.told, word)
}

func TestATurnIsNotTheEndWhileASubagentRuns(t *testing.T) {
	seen := &steps{}
	c := &Chat{to: seen, stdin: &bytes.Buffer{}, resting: true}
	c.asks, c.streamed, c.block = map[string]request{}, map[string]bool{}, map[int]string{}
	c.shown, c.steps = map[string]chat.Item{}, map[string]chat.Item{}
	tasks := func(ids ...string) string {
		list := []string{}
		for _, id := range ids {
			list = append(list, fmt.Sprintf(`{"task_id":%q,"task_type":"local_agent","description":"Audit"}`, id))
		}
		return `{"type":"system","subtype":"background_tasks_changed","tasks":[` + strings.Join(list, ",") + `]}`
	}
	const begin = `{"type":"system","subtype":"init"}`
	const reply = `{"type":"assistant","uuid":"a","message":{"id":"m","content":[{"type":"text","text":"Noted."}]}}`
	const end = `{"type":"result","subtype":"success","uuid":"r","result":"Noted."}`
	for _, step := range []struct {
		what, line, want string
	}{
		{"nothing runs as Claude Code starts", tasks(), ""},
		{"the turn begins", begin, ""},
		{"it replies", reply, "working"},
		{"it starts two subagents", tasks("one", "two"), ""},
		{"the turn ends with both running", end, "done+"},
		{"the first reports back", tasks("two"), "done+"},
		{"which begins a turn", begin, "working"},
		{"it replies", reply, ""},
		{"that turn ends with one running", end, "done+"},
		{"the last is over, and its turn is on its way", tasks(), "done+ done"},
		{"the turn begins before it replies", begin, "working"},
		{"a shell starts and ends within the turn", tasks("three"), ""},
		{"", tasks(), ""},
		{"the turn ends, and the shell may begin another", end, "done+ done"},
		{"it does", begin, "working"},
		{"and nothing is left", end, "done"},
	} {
		seen.told = nil
		c.read("conv", []byte(step.line))
		if got := strings.Join(seen.told, " "); got != step.want {
			t.Errorf("%s: told %q, want %q", step.what, got, step.want)
		}
	}
}
