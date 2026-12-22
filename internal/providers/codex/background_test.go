package codex

import (
	"testing"

	"github.com/AMohamed0/relay/internal/chat"
)

func TestATurnIsNotTheEndWhileAHelperWorks(t *testing.T) {
	c, rec, _ := midway(threadHelper)
	const helper = "01900000-0000-7000-8000-000000000019"
	state := func(what string, status string, background bool) {
		t.Helper()
		if got := rec.Snapshot().State; got.Status != status || got.Background != background {
			t.Errorf("%s: %+v, want %s with background %v", what, got, status, background)
		}
	}
	c.helpers[helper] = "agent:" + helper
	c.read([]byte(`{"method":"turn/started","params":{"threadId":"` + threadHelper + `","turn":{"id":"t1"}}}`))
	c.read([]byte(`{"method":"turn/started","params":{"threadId":"` + helper + `","turn":{"id":"h1"}}}`))
	state("the helper works within the turn", chat.StatusWorking, false)
	c.read([]byte(`{"method":"turn/completed","params":{"threadId":"` + threadHelper + `","turn":{"id":"t1","status":"completed"}}}`))
	state("the turn ended first", chat.StatusDone, true)
	c.read([]byte(`{"method":"turn/started","params":{"threadId":"` + threadHelper + `","turn":{"id":"t2"}}}`))
	c.read([]byte(`{"method":"turn/completed","params":{"threadId":"` + helper + `","turn":{"id":"h1","status":"completed"}}}`))
	state("the helper ended within another turn", chat.StatusWorking, false)
	c.read([]byte(`{"method":"turn/completed","params":{"threadId":"` + threadHelper + `","turn":{"id":"t2","status":"completed"}}}`))
	state("nothing is left", chat.StatusDone, false)
}
