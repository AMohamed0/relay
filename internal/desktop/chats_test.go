package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/AMohamed0/relay/internal/chat"
	"github.com/AMohamed0/relay/internal/events"
)

// provider stands in for a session's host and the provider behind it: it
// keeps what the person did, and says what a test tells it to.
type provider struct {
	host *chat.Host
	mu   sync.Mutex
	did  []chat.Command
	// queued is the message that waits, under the ID "q0".
	queued chat.Draft
}

func (p *provider) Run(context.Context, chat.Sink) error { return nil }
func (p *provider) note(c chat.Command) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.did = append(p.did, c)
	if c.Op == chat.OpAnswer && c.Ask == "gone" {
		return errors.New("The provider is no longer waiting for that answer")
	}
	if c.Op == chat.OpSlash && c.Text == "refused" {
		return errors.New("wait for the turn to finish")
	}
	return nil
}
func (p *provider) Send(text string) error { return p.note(chat.Command{Op: chat.OpSend, Text: text}) }
func (p *provider) GoalCommand(args string, change events.GoalChange) error {
	if err := p.Slash("goal", args); err != nil {
		return err
	}
	switch args {
	case "", "status", "pause", "resume", "edit":
		return nil
	case "clear":
	default:
		change.Edit = strings.HasPrefix(args, "edit ")
		change.Objective = strings.TrimPrefix(args, "edit ")
	}
	p.host.Report(events.Event{Kind: events.GoalChanged, Goal: change, Provider: "claude", Session: "c-1"})
	return nil
}
func (p *provider) Slash(name, args string) error {
	return p.note(chat.Command{Op: chat.OpSlash, Name: name, Text: args})
}
func (p *provider) Answer(c chat.Command) error { return p.note(c) }
func (p *provider) Interrupt() error            { return p.note(chat.Command{Op: chat.OpInterrupt}) }
func (p *provider) SendDraft(d chat.Draft) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.queued = d
	return nil
}
func (p *provider) Unqueue(id string) (chat.Draft, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if id != "q0" {
		return chat.Draft{}, errors.New("that message is no longer waiting")
	}
	return p.queued, nil
}
func (p *provider) seen() []chat.Command {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]chat.Command{}, p.did...)
}

// hosted gives a running session a host of the test's own, listening where
// the app looks for that session's conversation.
func (b *bench) hosted(t *testing.T, ctx context.Context, session string) *provider {
	t.Helper()
	// A socket's path is limited to about a hundred characters.
	dir, err := os.MkdirTemp("/tmp", "relay-chats-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	b.backend.Launcher.ChatsDir = dir
	on, err := net.Listen("unix", chat.Socket(dir, session))
	if err != nil {
		t.Fatal(err)
	}
	p := &provider{}
	p.host = &chat.Host{Driver: p, Allow: func(net.Conn) bool { return true }}
	serving, stop := context.WithCancel(ctx)
	t.Cleanup(stop)
	go func() { _ = p.host.Serve(serving, on) }()
	return p
}

// chatted waits for the next thing the window is told about a view.
func (b *bench) chatted(t *testing.T, what string, settles func(ChatEvent) bool) ChatEvent {
	t.Helper()
	timeout := time.After(10 * time.Second)
	for {
		select {
		case e := <-b.window:
			if told, ok := e.data.(ChatEvent); ok && e.event == ChatUpdated && settles(told) {
				return told
			}
		case <-timeout:
			t.Fatalf("the window was never told %s", what)
		}
	}
}

func TestTheWindowFollowsAConversationAndOnlyPassesOnWhatThePersonDid(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	b := newBench(t, ctx)
	// Claude Code keeps what was typed into its own terminal in this file.
	typed := filepath.Join(b.home, ".claude", "history.jsonl")
	earlier, _ := json.Marshal(map[string]any{"display": "typed in the terminal", "pastedContents": map[string]any{}, "timestamp": 1, "project": b.workspace.Path, "sessionId": "t"})
	if err := os.MkdirAll(filepath.Dir(typed), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(typed, append(earlier, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	started, err := b.sessions.Start(ctx, StartRequest{Workspace: b.workspace.ID, Provider: "claude", Title: "Fix the parser", Mode: "manual", Prompt: "Fix the parser"})
	if err != nil {
		t.Fatal(err)
	}
	p := b.hosted(t, ctx, started.ID)
	p.host.Put(chat.Item{ID: "u1", Kind: chat.KindUser, Text: "Fix the parser", Done: true})
	chats := &Chats{Backend: b.backend}
	defer chats.ServiceShutdown()

	// A session that is not running has no conversation to follow.
	if _, err := chats.Open(ctx, "no-such-session"); err == nil {
		t.Error("a view opened on a session that does not exist")
	}
	view, err := chats.Open(ctx, started.ID)
	if err != nil {
		t.Fatal(err)
	}
	// The first thing told is the whole conversation so far.
	first := b.chatted(t, "the conversation so far", func(e ChatEvent) bool { return e.View == view })
	if len(first.Updates) == 0 || first.Updates[0].Snapshot == nil || len(first.Updates[0].Snapshot.Items) != 1 || first.Updates[0].Snapshot.Items[0].Text != "Fix the parser" {
		t.Fatalf("the window was first told %+v", first)
	}

	// A reply written a piece at a time reaches the window whole and in order,
	// in fewer events than pieces.
	p.host.Put(chat.Item{ID: "r1", Kind: chat.KindText})
	for i := 0; i < 200; i++ {
		p.host.Append("r1", "word ")
	}
	p.host.Finish("r1")
	text, events := "", 0
	b.chatted(t, "the finished reply", func(e ChatEvent) bool {
		if e.View != view {
			return false
		}
		events++
		for _, u := range e.Updates {
			switch {
			case u.Append != nil && u.Append.ID == "r1":
				text += u.Append.Text
			case u.Item != nil && u.Item.ID == "r1" && u.Item.Done:
				text = u.Item.Text
				return true
			}
		}
		return false
	})
	if text != strings.Repeat("word ", 200) || events > 50 {
		t.Errorf("the reply reached the window as %d characters in %d events, want all %d in a few", len(text), events, 200*len("word "))
	}

	// What the person does is passed on as they did it, and nothing else is.
	if err := chats.Send(ctx, view, "   "); err == nil {
		t.Error("an empty message was sent")
	}
	if err := chats.Answer(view, "", "allow", nil, ""); err == nil {
		t.Error("an answer to nothing was sent")
	}
	if err := chats.Send(ctx, view, "and add a test"); err != nil {
		t.Fatal(err)
	}
	// The conversations Claude Code keeps for the folder are listed from
	// its own records, for the person to carry one on.
	kept := filepath.Join(b.home, ".claude", "projects", strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			return r
		}
		return '-'
	}, b.workspace.Path), "10000000-0000-4000-8000-000000000042.jsonl")
	if err := os.MkdirAll(filepath.Dir(kept), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(kept, []byte(`{"type":"user","message":{"role":"user","content":"Port the tests"}}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	before, err := (&Providers{Backend: b.backend}).Conversations(ctx, b.workspace.ID, "claude")
	if err != nil || len(before) != 1 || before[0].ID != "10000000-0000-4000-8000-000000000042" || before[0].Title != "Port the tests" {
		t.Errorf("earlier conversations: %+v, %v", before, err)
	}

	// What the person sent is recalled with what they typed in Claude
	// Code's own terminal, newest first, from Claude Code's own history.
	recalled, err := (&Providers{Backend: b.backend}).History(ctx, "", started.ID, "")
	if want := []string{"and add a test", "Fix the parser", "typed in the terminal"}; err != nil || !slices.Equal(recalled, want) {
		t.Errorf("recalled %q, %v, want %q", recalled, err, want)
	}
	if err := chats.Answer(view, "ask:1", "allow", map[string][]string{"0": {"Yes"}}, "go on"); err != nil {
		t.Fatal(err)
	}
	if err := chats.Stop(view); err != nil {
		t.Fatal(err)
	}
	if err := chats.Slash(ctx, view, "model", "haiku"); err != nil {
		t.Fatal(err)
	}
	// An answer the provider turns down is told to the window, as its reason.
	if err := chats.Answer(view, "gone", "allow", nil, ""); err != nil {
		t.Fatal(err)
	}
	refused := b.chatted(t, "why the answer was turned down", func(e ChatEvent) bool { return e.View == view && e.Problem != "" })
	if !strings.Contains(refused.Problem, "no longer waiting") {
		t.Errorf("the window was told %q", refused.Problem)
	}
	did := p.seen()
	if len(did) != 5 || did[0].Op != chat.OpSend || did[0].Text != "and add a test" ||
		did[1].Op != chat.OpAnswer || did[1].Ask != "ask:1" || did[1].Option != "allow" || did[1].Answers["0"][0] != "Yes" || did[1].Text != "go on" ||
		did[2].Op != chat.OpInterrupt || did[3].Op != chat.OpSlash || did[3].Name != "model" || did[3].Text != "haiku" || did[4].Ask != "gone" {
		t.Errorf("the provider was given %+v", did)
	}

	// Closing a view stops nothing, and a closed view carries nothing.
	chats.Close(view)
	if err := chats.Send(ctx, view, "after closing"); err == nil {
		t.Error("a closed view carried a message")
	}
	if now, err := b.sessions.current(ctx, started.ID); err != nil || !now.Live {
		t.Errorf("closing the view left the session %+v, %v; want it still running", now, err)
	}
}

// A queued message that is taken back comes to the window whole, in the form
// the message box had it, so that it can be changed and sent again.
func TestAQueuedMessageComesBackAsThePersonWroteIt(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	b := newBench(t, ctx)
	if err := os.WriteFile(filepath.Join(b.workspace.Path, "notes.md"), []byte("notes"), 0o600); err != nil {
		t.Fatal(err)
	}
	started, err := b.sessions.Start(ctx, StartRequest{Workspace: b.workspace.ID, Provider: "codex", Title: "Fix the parser", Mode: "read-only"})
	if err != nil {
		t.Fatal(err)
	}
	p := b.hosted(t, ctx, started.ID)
	chats := &Chats{Backend: b.backend}
	defer chats.ServiceShutdown()
	view, err := chats.Open(ctx, started.ID)
	if err != nil {
		t.Fatal(err)
	}
	draft := chat.Draft{Text: strings.Repeat("Rename the store. ", 20) + "\n\nThen run the tests.", Attachments: []chat.Attachment{
		{Kind: "mention", Name: "notes.md", Path: "notes.md"},
		{Kind: "image", Name: "shot.png", MediaType: "image/png", Data: "iVBORw0KGgo="},
	}}
	want := slices.Clone(draft.Attachments)
	if err := chats.SendDraft(ctx, view, draft); err != nil {
		t.Fatal(err)
	}
	if p.mu.Lock(); !filepath.IsAbs(p.queued.Attachments[0].Path) {
		t.Errorf("the provider was given the workspace file as %q", p.queued.Attachments[0].Path)
	}
	p.mu.Unlock()
	if back, err := chats.Unqueue(ctx, view, "q0"); err != nil || back == nil || back.Text != draft.Text || !slices.Equal(back.Attachments, want) {
		t.Errorf("came back as %+v, %v", back, err)
	}
	if back, err := chats.Unqueue(ctx, view, "q9"); err == nil || back != nil || !strings.Contains(err.Error(), "no longer waiting") {
		t.Errorf("a message that is not waiting came back as %+v, %v", back, err)
	}
}

func TestRejectedHostDoesNotOpenAnEmptyView(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	b := newBench(t, ctx)
	started, err := b.sessions.Start(ctx, StartRequest{Workspace: b.workspace.ID, Provider: "claude", Title: "Reconnect", Mode: "manual"})
	if err != nil {
		t.Fatal(err)
	}
	dir, err := os.MkdirTemp("/tmp", "relay-reject-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	b.backend.Launcher.ChatsDir = dir
	listener, err := net.Listen("unix", chat.Socket(dir, started.ID))
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	go func() {
		if conn, err := listener.Accept(); err == nil {
			conn.Close()
		}
	}()
	chats := &Chats{Backend: b.backend}
	defer chats.ServiceShutdown()
	if id, err := chats.Open(ctx, started.ID); id != "" || err == nil || !strings.Contains(err.Error(), "Reopen Relay") {
		t.Fatalf("rejected view = %q, %v", id, err)
	}
}
