package chat

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/AMohamed0/relay/internal/events"
	"github.com/AMohamed0/relay/internal/usage"
)

// driver records what the person did, in place of a provider.
type driver struct {
	mu   sync.Mutex
	did  []Command
	fail error
}

func (d *driver) Run(context.Context, Sink) error { return nil }
func (d *driver) note(c Command) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.did = append(d.did, c)
	return d.fail
}
func (d *driver) Send(text string) error { return d.note(Command{Op: OpSend, Text: text}) }
func (d *driver) Answer(c Command) error { return d.note(c) }
func (d *driver) Interrupt() error       { return d.note(Command{Op: OpInterrupt}) }
func (d *driver) seen() []Command {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]Command{}, d.did...)
}

// serve starts a host on a socket in a short folder: a socket's path is
// limited to about a hundred characters.
func serve(t *testing.T, h *Host) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "relay-chat-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	path := Socket(dir, "s1")
	on, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go func() { _ = h.Serve(ctx, on) }()
	return path
}

// follower is one listener's end of the socket.
type follower struct {
	conn  net.Conn
	lines *bufio.Scanner
}

func follow(t *testing.T, path string) *follower {
	t.Helper()
	conn, err := net.Dial("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	lines := bufio.NewScanner(conn)
	lines.Buffer(make([]byte, 64<<10), 16<<20)
	return &follower{conn, lines}
}

// next reads the listener's next line as an update, or as a reply.
func (f *follower) next(t *testing.T) (Update, *Reply) {
	t.Helper()
	_ = f.conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	if !f.lines.Scan() {
		t.Fatalf("the host said nothing more: %v", f.lines.Err())
	}
	var line struct {
		Update
		Reply *Reply `json:"reply"`
	}
	if err := json.Unmarshal(f.lines.Bytes(), &line); err != nil {
		t.Fatalf("the host said %q: %v", f.lines.Text(), err)
	}
	return line.Update, line.Reply
}

func (f *follower) do(t *testing.T, c Command) {
	t.Helper()
	line, _ := json.Marshal(c)
	if _, err := f.conn.Write(append(line, '\n')); err != nil {
		t.Fatal(err)
	}
}

func TestAListenerIsToldTheConversationAndEveryChange(t *testing.T) {
	t.Parallel()
	now := time.UnixMilli(1_797_165_000_000)
	var terminal bytes.Buffer
	var reports []events.Event
	var limits []usage.Reading
	h := &Host{Driver: &driver{}, Terminal: &terminal, Allow: func(net.Conn) bool { return true },
		Record: func(e events.Event) { reports = append(reports, e) },
		Limits: func(r []usage.Reading) { limits = append(limits, r...) },
		Now:    func() time.Time { return now },
	}
	// What happened before anyone listened is told as one whole conversation.
	h.Put(Item{ID: "u1", Kind: KindUser, Text: "Make reattach safe.", Done: true})
	h.State(State{Status: StatusWorking})
	path := serve(t, h)
	f := follow(t, path)
	first, _ := f.next(t)
	if first.Snapshot == nil || len(first.Snapshot.Items) != 1 || first.Snapshot.Items[0].Text != "Make reattach safe." ||
		first.Snapshot.State.Status != StatusWorking || first.Snapshot.State.SinceMs != now.UnixMilli() || first.Snapshot.Items[0].AtMs != now.UnixMilli() {
		t.Fatalf("the first thing told = %+v, want the conversation so far", first.Snapshot)
	}

	// A reply is written a piece at a time, then marked as complete.
	h.Put(Item{ID: "t1", Kind: KindThinking})
	h.Append("t1", "Two windows can attach at once.")
	now = now.Add(6 * time.Second)
	h.Finish("t1")
	h.Append("nobody", "dropped")
	if u, _ := f.next(t); u.Item == nil || u.Item.ID != "t1" || u.Item.Done {
		t.Errorf("a new item was told as %+v", u)
	}
	if u, _ := f.next(t); u.Append == nil || u.Append.ID != "t1" || u.Append.Text != "Two windows can attach at once." {
		t.Errorf("text added to it was told as %+v", u)
	}
	if u, _ := f.next(t); u.Item == nil || !u.Item.Done || u.Item.TookMs != 6000 || u.Item.Text != "Two windows can attach at once." {
		t.Errorf("the finished thought was told as %+v, want it whole with how long it took", u.Item)
	}

	// A tool's output is added to as it prints, and its start is cut once it is too long.
	h.Put(Item{ID: "x1", Kind: KindTool, Tool: &Tool{Verb: "Ran", Title: "go test ./...", Status: ToolRunning}})
	h.Output("x1", "ok  relay/internal/session\n")
	f.next(t)
	if u, _ := f.next(t); u.Append == nil || u.Append.Output != "ok  relay/internal/session\n" {
		t.Errorf("output was told as %+v", u)
	}
	h.Output("x1", strings.Repeat("é", outputLimit))
	if u, _ := f.next(t); u.Item == nil || u.Item.Tool == nil || len(u.Item.Tool.Output) > outputLimit+8 || !strings.HasPrefix(u.Item.Tool.Output, "…é") {
		t.Errorf("long output was not cut to its end, whole characters only")
	}

	// The core is told the provider's status in the words it knows, once for each change.
	h.State(State{Status: StatusBlocked, Kind: "permission"})
	h.State(State{Status: StatusBlocked, Kind: "permission"})
	h.State(State{Status: StatusDone})
	if got, want := terminal.String(), "\x1b]7501;state=working\x1b\\\x1b]7501;state=blocked:kind=permission\x1b\\\x1b]7501;state=done\x1b\\"; got != want {
		t.Errorf("the core was told %q, want %q", got, want)
	}
	if u, _ := f.next(t); u.State == nil || u.State.Status != StatusBlocked || u.State.Kind != "permission" {
		t.Errorf("the listener was told %+v, want blocked on a permission", u)
	}
	if u, _ := f.next(t); u.State == nil || u.State.Status != StatusDone {
		t.Errorf("a repeated state was told twice: %+v", u)
	}

	// Reports and limits go to Relay's own record.
	h.Report(events.Event{Kind: events.TurnEnded, Session: "c1"})
	h.Usage(nil)
	h.Usage([]usage.Reading{{Provider: "claude", Key: usage.FiveHour}})
	if len(reports) != 1 || len(limits) != 1 {
		t.Errorf("recorded %d reports and %d limits, want 1 and 1", len(reports), len(limits))
	}
}

func TestWhatThePersonDoesReachesTheProviderAndAFailureIsToldToThemAlone(t *testing.T) {
	t.Parallel()
	d := &driver{}
	h := &Host{Driver: d, Allow: func(net.Conn) bool { return true }}
	path := serve(t, h)
	f, other := follow(t, path), follow(t, path)
	f.next(t)
	other.next(t)

	f.do(t, Command{Op: OpSend, Text: "hello"})
	f.do(t, Command{Op: OpAnswer, Ask: "ask:1", Option: "allow"})
	f.do(t, Command{Op: OpInterrupt})
	deadline := time.Now().Add(5 * time.Second)
	for len(d.seen()) < 3 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	did := d.seen()
	if len(did) != 3 || did[0].Text != "hello" || did[1].Ask != "ask:1" || did[1].Option != "allow" || did[2].Op != OpInterrupt {
		t.Fatalf("the provider was given %+v", did)
	}

	// A command the provider refuses is told to whoever sent it, and nobody else.
	d.mu.Lock()
	d.fail = errors.New("the provider is no longer waiting for that answer")
	d.mu.Unlock()
	f.do(t, Command{Op: OpAnswer, Ask: "ask:1", Option: "allow"})
	f.do(t, Command{Op: "format-disk"})
	if _, reply := f.next(t); reply == nil || reply.Op != OpAnswer || !strings.Contains(reply.Problem, "no longer waiting") {
		t.Errorf("the failure was told as %+v", reply)
	}
	if _, reply := f.next(t); reply == nil || !strings.Contains(reply.Problem, "unknown command") {
		t.Errorf("an unknown command was answered with %+v", reply)
	}
	h.Put(Item{ID: "n1", Kind: KindNotice, Text: "Stopped."})
	if u, reply := other.next(t); reply != nil || u.Item == nil || u.Item.ID != "n1" {
		t.Errorf("another listener was told %+v, %+v; want only the notice", u, reply)
	}
}

func TestOnlyWhoeverIsAllowedMayFollowOrAnswer(t *testing.T) {
	t.Parallel()
	d := &driver{}
	for name, allow := range map[string]func(net.Conn) bool{"nobody is named": nil, "the caller is refused": func(net.Conn) bool { return false }} {
		t.Run(name, func(t *testing.T) {
			h := &Host{Driver: d, Allow: allow}
			h.Put(Item{ID: "u1", Kind: KindUser, Text: "a private conversation"})
			conn, err := net.Dial("unix", serve(t, h))
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			// An answer sent anyway must never reach the provider.
			_, _ = conn.Write([]byte(`{"op":"answer","ask":"ask:1","option":"allow"}` + "\n"))
			_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
			if told, err := bufio.NewReader(conn).ReadString('\n'); err == nil {
				t.Errorf("a caller that is not allowed was told %q", told)
			}
			if did := d.seen(); len(did) != 0 {
				t.Errorf("its command reached the provider: %+v", did)
			}
		})
	}
}

func TestASlowListenerIsToldTheWholeConversationInPlaceOfWhatItMissed(t *testing.T) {
	t.Parallel()
	h := &Host{Driver: &driver{}, Allow: func(net.Conn) bool { return true }}
	f := follow(t, serve(t, h))
	f.next(t)
	h.Put(Item{ID: "a", Kind: KindText})
	// Far more than waits for one listener, and more than the socket holds.
	piece := strings.Repeat("x", 512)
	for i := 0; i < backlog*8; i++ {
		h.Append("a", piece)
	}
	h.Put(Item{ID: "last", Kind: KindNotice, Text: "the end", Done: true})
	text, caught := "", false
	for !caught {
		u, _ := f.next(t)
		switch {
		case u.Snapshot != nil:
			text = u.Snapshot.Items[0].Text
			caught = len(u.Snapshot.Items) == 2
		case u.Item != nil && u.Item.ID == "a":
			text = u.Item.Text
		case u.Append != nil:
			text += u.Append.Text
		case u.Item != nil && u.Item.ID == "last":
			caught = true
		}
	}
	if want := backlog * 8 * len(piece); len(text) != want {
		t.Errorf("the listener ended with %d characters of the reply, want all %d", len(text), want)
	}
}

func TestPeerProgramOnLocalSocket(t *testing.T) {
	t.Parallel()
	dir, err := os.MkdirTemp("/tmp", "relay-peer-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	on, err := net.Listen("unix", filepath.Join(dir, "p.sock"))
	if err != nil {
		t.Fatal(err)
	}
	defer on.Close()
	client, err := net.Dial("unix", on.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	conn, err := on.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	from, err := PeerProgram(conn)
	if runtime.GOOS != "darwin" {
		// Without macOS peer credentials the host must reject the connection.
		if err == nil || from != "" {
			t.Fatalf("unsupported system returned peer %q with error %v", from, err)
		}
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	want, err := filepath.EvalSymlinks(self)
	if err != nil {
		t.Fatal(err)
	}
	got, err := filepath.EvalSymlinks(from)
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Errorf("the other end is %q, want this test's own program %q", got, want)
	}
}

func (d *driver) Shell(command string) error {
	return d.note(Command{Op: OpShell, Text: command})
}

func (d *driver) SetMode(id string) error {
	return d.note(Command{Op: OpMode, Name: id})
}

func (d *driver) Slash(name, args string) error {
	return d.note(Command{Op: OpSlash, Name: name, Text: args})
}

// The provider's mode is told to whoever follows, and again to whoever
// follows later. The person's pick of another reaches the provider as it is.
func TestTheModeFollowsTheSessionAndAPickReachesTheProvider(t *testing.T) {
	t.Parallel()
	d := &driver{}
	h := &Host{Driver: d, Allow: func(net.Conn) bool { return true }}
	path := serve(t, h)
	PublishModes(h, Modes{Current: "plan", Options: []Mode{{ID: "plan", Label: "Plan"}, {ID: "auto", Label: "Auto"}}, Cycle: []string{"plan", "auto"}})
	first := follow(t, path)
	if start, _ := first.next(t); start.Snapshot.Modes == nil || start.Snapshot.Modes.Current != "plan" || len(start.Snapshot.Modes.Options) != 2 {
		t.Fatalf("snapshot modes: %+v", start.Snapshot.Modes)
	}
	PublishModes(h, Modes{Current: "auto"})
	if change, _ := first.next(t); change.Modes == nil || change.Modes.Current != "auto" {
		t.Fatalf("update: %+v", change)
	}
	first.do(t, Command{Op: OpMode, Name: "plan"})
	// A shell command the person typed reaches the provider's driver as typed.
	first.do(t, Command{Op: OpShell, Text: "git status"})
	// The connection's commands are handled in order but not at once.
	for deadline := time.Now().Add(5 * time.Second); len(d.seen()) < 2 && time.Now().Before(deadline); {
		time.Sleep(5 * time.Millisecond)
	}
	if got := d.seen(); len(got) != 2 || got[0].Op != OpMode || got[0].Name != "plan" || got[1].Op != OpShell || got[1].Text != "git status" {
		t.Fatalf("driver received %v", got)
	}
}

func TestSlashCommandsFollowTheSession(t *testing.T) {
	t.Parallel()
	d := &driver{}
	h := &Host{Driver: d, Allow: func(net.Conn) bool { return true }}
	path := serve(t, h)
	commands := []SlashCommand{{Name: "model", Choices: []Choice{{ID: "m", Label: "Model"}}}}
	Publish(h, commands)
	first := follow(t, path)
	start, _ := first.next(t)
	if got := start.Snapshot.Commands; len(got) != 1 || got[0].Choices[0].ID != "m" {
		t.Fatalf("snapshot commands: %v", got)
	}
	Publish(h, []SlashCommand{{Name: "review"}})
	change, _ := first.next(t)
	if len(change.Commands) != 1 || change.Commands[0].Name != "review" {
		t.Fatalf("update: %+v", change)
	}
	next, _ := follow(t, path).next(t)
	if got := next.Snapshot.Commands; len(got) != 1 || got[0].Name != "review" {
		t.Fatalf("reconnected: %v", got)
	}

	first.do(t, Command{Op: OpSlash, Name: "review", Text: "my changes"})
	first.do(t, Command{Op: OpSlash, Name: "bad name"})
	if _, reply := first.next(t); reply == nil || reply.Op != OpSlash {
		t.Fatal("expected rejection of invalid command name")
	}
	if got := d.seen(); len(got) != 1 || got[0].Op != OpSlash || got[0].Name != "review" || got[0].Text != "my changes" {
		t.Fatalf("driver received %v", got)
	}
}

func TestOpeningNoticesFollowTheEarlierConversation(t *testing.T) {
	h := &Host{Driver: &driver{}}
	h.Open(Item{ID: "version", Kind: KindNotice, Text: "Now on Claude Code 2.1.360, was 2.1.353", Done: true})
	// A carried-on conversation is told first, while the provider starts.
	h.Put(Item{ID: "u1", Kind: KindUser, Text: "Make reattach safe.", Done: true})
	h.State(State{Status: StatusWorking})
	if got := h.Snapshot().Items; len(got) != 1 {
		t.Fatalf("before the provider is at rest the conversation is %+v, want the earlier message alone", got)
	}
	h.State(State{Status: StatusIdle})
	h.State(State{Status: StatusDone})
	got := h.Snapshot().Items
	if len(got) != 2 || got[1].ID != "version" || got[1].Kind != KindNotice {
		t.Fatalf("once at rest the conversation is %+v, want the notice once, after the earlier message", got)
	}
	// One that comes after the provider was at rest is added at once.
	h.State(State{Status: StatusWorking})
	h.Open(Item{ID: "later", Kind: KindNotice, Text: "Later", Done: true})
	if got := h.Snapshot().Items; len(got) != 3 || got[2].ID != "later" {
		t.Fatalf("a notice after rest left the conversation %+v, want it added at once", got)
	}
}

// A turn that is done while something it started still runs has not finished
// the work. The host says so before the core hears of the turn's end, and
// says the session is finished only once nothing has happened for a moment.
func TestASessionIsFinishedOnlyOnceNothingItStartedRuns(t *testing.T) {
	var mu sync.Mutex
	var told []string
	note := func(what string) {
		mu.Lock()
		defer mu.Unlock()
		told = append(told, what)
	}
	all := func() string {
		mu.Lock()
		defer mu.Unlock()
		return strings.Join(told, ", ")
	}
	h := &Host{
		Terminal: writes(func(p []byte) {
			_, word, _ := strings.Cut(strings.TrimSuffix(string(p), "\x1b\\"), "state=")
			note(word)
		}),
		Background: func(running bool) { note(fmt.Sprintf("background %v", running)) },
		Settle:     50 * time.Millisecond,
	}
	done, running := State{Status: StatusDone}, State{Status: StatusDone, Background: true}

	// Two subagents: the first to report back begins a turn, and the second still runs after it.
	h.State(State{Status: StatusWorking})
	h.State(running)
	h.State(State{Status: StatusWorking})
	h.State(running)
	// The last one is over, and the turn that uses its outcome begins before the wait is up.
	h.State(done)
	h.State(State{Status: StatusWorking})
	time.Sleep(150 * time.Millisecond)
	before := "working, background true, done, working, background true, done, working"
	if got := all(); got != before {
		t.Fatalf("told %q, want %q", got, before)
	}
	h.State(done)
	if got, want := all(), before+", background false, done"; got != want {
		t.Fatalf("told %q, want %q", got, want)
	}

	// A task that ends and begins no turn leaves the session finished after the wait.
	h.State(running)
	h.State(done)
	if got, want := all(), before+", background false, done, background true"; got != want {
		t.Fatalf("called finished at once: told %q, want %q", got, want)
	}
	deadline := time.Now().Add(5 * time.Second)
	for want := before + ", background false, done, background true, background false"; all() != want; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("told %q, want %q", all(), want)
		}
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.state != done {
		t.Errorf("the state is %+v, want finished", h.state)
	}
}

type writes func([]byte)

func (w writes) Write(p []byte) (int, error) { w(p); return len(p), nil }
