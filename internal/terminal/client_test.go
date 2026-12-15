package terminal

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

// fakeCore is a scripted stand-in for the core's socket. It checks how this
// client frames the documented protocol; the real core is exercised in
// core_test.go.
type fakeCore struct {
	t      *testing.T
	socket string
	done   chan struct{}
}

// peer is the fake core's end of one accepted connection.
type peer struct {
	t    *testing.T
	conn net.Conn
	r    *bufio.Reader
}

// newFakeCore answers the opening hello and then hands the connection to script.
func newFakeCore(t *testing.T, script func(p *peer)) *fakeCore {
	t.Helper()
	// Unix socket paths are short on macOS; t.TempDir() can exceed the limit.
	dir, err := os.MkdirTemp("", "rly")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	socket := filepath.Join(dir, "c.sock")
	ln, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeCore{t: t, socket: socket, done: make(chan struct{})}
	go func() {
		defer close(f.done)
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		p := &peer{t: t, conn: conn, r: bufio.NewReader(conn)}
		hello := p.read()
		if hello.Method != "hello" || string(hello.Params) != `{"generation":1}` {
			t.Errorf("first message = %s %s, want hello with generation 1", hello.Method, hello.Params)
		}
		p.reply(hello.ID, `{"version":"0.1.23","generation":1,"core":{"id":"core-1","name":"mac"},"features":[],"framed":false,"methods":[]}`)
		script(p)
	}()
	t.Cleanup(func() {
		ln.Close()
		select {
		case <-f.done:
		case <-time.After(5 * time.Second):
			t.Error("fake core script did not finish")
		}
	})
	return f
}

type received struct {
	ID     uint64          `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
}

func (p *peer) read() received {
	line, err := p.r.ReadBytes('\n')
	if err != nil {
		p.t.Errorf("fake core read: %v", err)
		return received{}
	}
	var msg received
	if err := json.Unmarshal(line, &msg); err != nil {
		p.t.Errorf("fake core got malformed request %q: %v", line, err)
	}
	return msg
}

func (p *peer) reply(id uint64, result string) {
	p.send(fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"result":%s}`, id, result))
}

func (p *peer) send(line string) {
	if _, err := p.conn.Write([]byte(line + "\n")); err != nil {
		p.t.Errorf("fake core write: %v", err)
	}
}

// waitClosed blocks until the client hangs up.
func (p *peer) waitClosed() {
	p.conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, err := p.r.ReadByte(); err == nil {
		p.t.Error("client sent more instead of closing")
	}
}

func testContext(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func dialFake(t *testing.T, f *fakeCore) *Client {
	t.Helper()
	c, err := Dial(testContext(t), f.socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

func TestDialReportsTheCore(t *testing.T) {
	f := newFakeCore(t, func(p *peer) {})
	c := dialFake(t, f)
	got := c.Hello()
	if got.Version != "0.1.23" || got.Core.ID != "core-1" {
		t.Errorf("hello = %+v, want version 0.1.23 from core-1", got)
	}
}

func TestDialRejectsAnotherGeneration(t *testing.T) {
	dir, err := os.MkdirTemp("", "rly")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	socket := filepath.Join(dir, "c.sock")
	ln, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		bufio.NewReader(conn).ReadBytes('\n')
		conn.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"version":"9.0.0","generation":2,"core":{"id":"x","name":"x"}}}` + "\n"))
	}()
	if _, err := Dial(testContext(t), socket); err == nil {
		t.Fatal("dial accepted a core speaking generation 2")
	}
}

func TestRunStartsAnIndependentProgram(t *testing.T) {
	f := newFakeCore(t, func(p *peer) {
		req := p.read()
		var got map[string]any
		json.Unmarshal(req.Params, &got)
		want := map[string]any{
			"argv":      []any{"/bin/echo", "hi there"},
			"cwd":       "/work",
			"labels":    map[string]any{LabelSession: "s1"},
			"no_parent": true,
			"no_notify": true,
			"wait":      false,
		}
		if req.Method != "terminal.run" || !reflect.DeepEqual(got, want) {
			t.Errorf("request = %s %s\nwant terminal.run %v", req.Method, req.Params, want)
		}
		p.reply(req.ID, `{"address":"t3","name":null,"argv":["/bin/echo","hi there"],"cwd":"/work","labels":{"relay.session":"s1"},"state":"live","pid":4242,"created_ms":1700000000000,"exit_code":null,"signal":null,"reason":null,"status":null,"cols":200,"rows":120,"screen":"exact"}`)
	})
	c := dialFake(t, f)
	got, err := c.Run(testContext(t), RunParams{
		Argv:   []string{"/bin/echo", "hi there"},
		Cwd:    "/work",
		Labels: map[string]string{LabelSession: "s1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.Address != "t3" || got.PID != 4242 || !got.Live() || got.Status != nil || got.ExitCode != nil {
		t.Errorf("terminal = %+v, want live t3 with pid 4242 and no status or exit code", got)
	}
}

func TestRunRefusesAmbiguousLaunches(t *testing.T) {
	f := newFakeCore(t, func(p *peer) { p.waitClosed() })
	c := dialFake(t, f)
	for name, params := range map[string]RunParams{
		"no program":        {Cwd: "/work"},
		"bare command name": {Argv: []string{"claude"}, Cwd: "/work"},
		"relative folder":   {Argv: []string{"/bin/echo"}, Cwd: "work"},
		"no folder":         {Argv: []string{"/bin/echo"}},
	} {
		if _, err := c.Run(testContext(t), params); err == nil {
			t.Errorf("%s: run was sent to the core", name)
		}
	}
	c.Close()
}

func TestCoreErrorsKeepTheirKind(t *testing.T) {
	f := newFakeCore(t, func(p *peer) {
		req := p.read()
		p.send(fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"error":{"code":-32000,"message":"no terminal t9","data":{"kind":"not_found","hint":"hc ls"}}}`, req.ID))
		req = p.read()
		p.reply(req.ID, `{"terminals":[],"hidden_finished":0,"machines":[]}`)
	})
	c := dialFake(t, f)
	_, err := c.Get(testContext(t), "t9")
	if !IsKind(err, KindNotFound) {
		t.Fatalf("error = %v, want kind not_found", err)
	}
	var coreErr *Error
	if !errors.As(err, &coreErr) || coreErr.Hint != "hc ls" || coreErr.Code != -32000 {
		t.Errorf("error = %+v, want code -32000 with the core's hint", coreErr)
	}
	// A core error is an answer, not a broken connection.
	if _, err := c.List(testContext(t), nil); err != nil {
		t.Errorf("call after a core error failed: %v", err)
	}
}

func TestCancelledCallClosesTheConnection(t *testing.T) {
	f := newFakeCore(t, func(p *peer) {
		p.read() // never answered
		p.waitClosed()
	})
	c := dialFake(t, f)
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := c.Get(ctx, "t1"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("error = %v, want the context deadline", err)
	}
	// The late reply could be mistaken for this call's, so the client must refuse.
	if _, err := c.List(testContext(t), nil); err == nil {
		t.Error("client reused a connection that may be mid-message")
	}
}

func subscribeFake(t *testing.T, f *fakeCore) *Subscription {
	t.Helper()
	s, err := Subscribe(testContext(t), f.socket, Filter{Labels: map[string]string{LabelSession: "s1"}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

// acceptSubscription answers events.subscribe at sequence 10 with terminal t1 live.
func acceptSubscription(p *peer) {
	req := p.read()
	if req.Method != "events.subscribe" || string(req.Params) != `{"labels":{"relay.session":"s1"}}` {
		p.t.Errorf("request = %s %s, want events.subscribe filtered by session", req.Method, req.Params)
	}
	p.reply(req.ID, `{"seq":10,"terminals":[{"address":"t1","state":"live","pid":7}]}`)
}

func TestSubscriptionDeliversEachEventOnce(t *testing.T) {
	f := newFakeCore(t, func(p *peer) {
		acceptSubscription(p)
		p.send(`{"jsonrpc":"2.0","method":"event","params":{"seq":9,"type":"title","terminal":"t1","data":{"title":"old"}}}`)
		p.send(`{"jsonrpc":"2.0","method":"heartbeat","params":{"seq":10}}`)
		p.send(`{"jsonrpc":"2.0","method":"event","params":{"seq":11,"type":"status","terminal":"t1","data":{"status":{"state":"working"}}}}`)
		p.send(`{"jsonrpc":"2.0","method":"event","params":{"seq":11,"type":"status","terminal":"t1","data":{"status":{"state":"working"}}}}`)
		p.send(`{"jsonrpc":"2.0","method":"event","params":{"seq":12,"type":"finished","terminal":"t1","data":{"reason":"exited","exit_code":null,"signal":9,"finished_ms":1700000000001}}}`)
		p.waitClosed()
	})
	s := subscribeFake(t, f)
	if snap := s.Snapshot(); len(snap) != 1 || snap[0].Address != "t1" || snap[0].PID != 7 {
		t.Fatalf("snapshot = %+v, want live t1", snap)
	}

	first, err := s.Next(testContext(t))
	if err != nil {
		t.Fatal(err)
	}
	if first.Seq != 11 || first.Type != EventStatus {
		t.Fatalf("first event = %+v, want status at 11 (9 predates the snapshot)", first)
	}
	second, err := s.Next(testContext(t))
	if err != nil {
		t.Fatal(err)
	}
	if second.Seq != 12 || second.Type != EventFinished || second.Terminal != "t1" {
		t.Fatalf("second event = %+v, want finished at 12 (the repeat of 11 dropped)", second)
	}
	end, err := second.End()
	if err != nil {
		t.Fatal(err)
	}
	if end.Reason != "exited" || end.ExitCode != nil || end.Signal == nil || *end.Signal != 9 {
		t.Errorf("end = %+v, want exited by signal 9 with no exit code", end)
	}
	s.Close()
}

func TestSubscriptionResyncsAfterMissedEvents(t *testing.T) {
	f := newFakeCore(t, func(p *peer) {
		acceptSubscription(p)
		p.send(`{"jsonrpc":"2.0","method":"missed","params":{"seq":57,"terminals":[]}}`)
		p.send(`{"jsonrpc":"2.0","method":"event","params":{"seq":57,"type":"title","terminal":"t1","data":{"title":"stale"}}}`)
		p.send(`{"jsonrpc":"2.0","method":"event","params":{"seq":58,"type":"created","terminal":"t2","data":{"address":"t2","state":"live"}}}`)
		p.waitClosed()
	})
	s := subscribeFake(t, f)
	missed, err := s.Next(testContext(t))
	if err != nil {
		t.Fatal(err)
	}
	if missed.Type != EventMissed || missed.Seq != 57 || missed.Snapshot == nil || len(missed.Snapshot) != 0 {
		t.Fatalf("event = %+v, want a resync at 57 with an empty snapshot", missed)
	}
	next, err := s.Next(testContext(t))
	if err != nil {
		t.Fatal(err)
	}
	if next.Seq != 58 || next.Type != EventCreated {
		t.Errorf("event = %+v, want created at 58 (57 is covered by the snapshot)", next)
	}
	s.Close()
}

func TestSubscriptionReportsSilenceAsUnknown(t *testing.T) {
	f := newFakeCore(t, func(p *peer) {
		acceptSubscription(p)
		p.waitClosed()
	})
	s := subscribeFake(t, f)
	s.silence = 30 * time.Millisecond
	if _, err := s.Next(testContext(t)); !errors.Is(err, ErrSilent) {
		t.Fatalf("error = %v, want ErrSilent", err)
	}
	s.Close()
}

func TestSubscriptionSurvivesACancelledWait(t *testing.T) {
	half := make(chan struct{})
	resume := make(chan struct{})
	f := newFakeCore(t, func(p *peer) {
		acceptSubscription(p)
		// Half an event, then a pause long enough for the reader to give up.
		p.conn.Write([]byte(`{"jsonrpc":"2.0","method":"event","params":{"seq":11,`))
		close(half)
		<-resume
		p.send(`"type":"removed","terminal":"t1","data":{}}}`)
		p.waitClosed()
	})
	s := subscribeFake(t, f)
	<-half
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := s.Next(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("error = %v, want the context deadline", err)
	}
	close(resume)
	event, err := s.Next(testContext(t))
	if err != nil {
		t.Fatal(err)
	}
	if event.Seq != 11 || event.Type != EventRemoved {
		t.Errorf("event = %+v, want the interrupted removed event at 11", event)
	}
	s.Close()
}

func TestSendTypesIntoAProgramAndReportsARefusal(t *testing.T) {
	f := newFakeCore(t, func(p *peer) {
		req := p.read()
		if req.Method != "terminal.send" || string(req.Params) != `{"terminal":"t1","text":"Run the tests."}` {
			t.Errorf("request = %s %s, want terminal.send with the text", req.Method, req.Params)
		}
		p.reply(req.ID, `{"turn":3,"status":"idle","started":true}`)
		req = p.read()
		p.send(fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"error":{"code":-32000,"message":"t1 is blocked (permission)","data":{"kind":"blocked","hint":"read its screen first"}}}`, req.ID))
	})
	c := dialFake(t, f)
	if err := c.Send(testContext(t), "t1", "Run the tests."); err != nil {
		t.Fatal(err)
	}
	// While the program waits on its own prompt, the core refuses to type.
	if err := c.Send(testContext(t), "t1", "yes"); !IsKind(err, KindBlocked) {
		t.Errorf("error = %v, want kind blocked", err)
	}
}

// The core pastes what it is sent, in a bracketed paste when the program asked
// for one. Paste marks of the client's own would land inside that paste.
func TestSendLeavesLinesForTheCoreToPaste(t *testing.T) {
	const lines = "First line.\nSecond line."
	f := newFakeCore(t, func(p *peer) {
		for turn := 1; turn <= 2; turn++ {
			req := p.read()
			var params struct {
				Text string `json:"text"`
			}
			if err := json.Unmarshal(req.Params, &params); err != nil || params.Text != lines {
				t.Errorf("params = %s, %v; want the lines as they were given", req.Params, err)
			}
			p.reply(req.ID, fmt.Sprintf(`{"turn":%d,"status":"idle","started":true}`, turn))
		}
	})
	c := dialFake(t, f)
	if err := c.Send(testContext(t), "t1", lines); err != nil {
		t.Fatal(err)
	}
	if err := c.SendIfIdle(testContext(t), "t1", lines); err != nil {
		t.Fatal(err)
	}
}

func TestStatusAndTurnEventsDecode(t *testing.T) {
	blocked := Event{Type: EventStatus, Data: []byte(`{"status":{"app":"claude-code","state":"blocked","kind":"permission","msg":"approve Bash: touch proof.txt"},"reported":true}`)}
	status, err := blocked.Status()
	if err != nil || status == nil || status.State != "blocked" || status.Kind != "permission" || status.Msg != "approve Bash: touch proof.txt" {
		t.Errorf("status = %+v, %v; want the blocked permission report", status, err)
	}
	cleared := Event{Type: EventStatus, Data: []byte(`{"status":null,"reported":true}`)}
	if status, err := cleared.Status(); err != nil || status != nil {
		t.Errorf("cleared status = %+v, %v; want none", status, err)
	}
	turn := Event{Type: EventTurn, Data: []byte(`{"turn":2,"state":"done"}`)}
	if state, err := turn.TurnEnd(); err != nil || state != "done" {
		t.Errorf("turn end = %q, %v; want done", state, err)
	}
	if _, err := turn.Status(); err == nil {
		t.Error("a turn event gave a status")
	}
	if _, err := blocked.TurnEnd(); err == nil {
		t.Error("a status event gave a turn end")
	}
}
