package main

import (
	"context"
	"crypto/rand"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/AMohamed0/relay/internal/events"
	"github.com/AMohamed0/relay/internal/providers/antigravity"
	"github.com/AMohamed0/relay/internal/providers/claude"
	"github.com/AMohamed0/relay/internal/storage"
	"github.com/AMohamed0/relay/internal/terminal"
	"github.com/AMohamed0/relay/internal/terminal/coretest"
)

// The provider proofs start a real provider under a throwaway core the way
// Relay will, send one prompt, and check that the result reaches Relay's
// store exactly once, that looking at the session afterwards costs nothing,
// and that an unexpected exit is noticed.
//
// Each sends one small prompt on the person's subscription, so each runs only
// when its environment variable names a folder that provider already trusts.

func TestClaudeCodeReportsThroughRelay(t *testing.T) {
	work := os.Getenv("RELAY_PROOF_DIR")
	if work == "" {
		t.Skip("set RELAY_PROOF_DIR to a folder Claude Code trusts to run this proof")
	}
	executable, err := exec.LookPath("claude")
	if err != nil {
		t.Skip("Claude Code is not installed")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	dir := t.TempDir()
	settings, err := claude.Settings(buildReporter(t, ctx, dir))
	if err != nil {
		t.Fatal(err)
	}
	settingsPath := filepath.Join(dir, "claude.json")
	if err := os.WriteFile(settingsPath, settings, 0o600); err != nil {
		t.Fatal(err)
	}
	conversation := newUUID(t)
	argv, err := claude.Launch{Executable: executable, Settings: settingsPath, Mode: "manual", Model: "haiku", SessionID: conversation}.Argv()
	if err != nil {
		t.Fatal(err)
	}

	p := startProof(t, ctx, "Claude Code", argv, work, filepath.Join(dir, "relay.db"))
	p.ready()
	p.prompt("Reply with the single word ok and nothing else.")
	reported := p.reported(events.TurnEnded)
	var results []string
	for _, e := range reported {
		if e.Provider != claude.Provider || e.Session != conversation {
			t.Errorf("%s is filed under %s %q, want the conversation Relay named", e.Kind, e.Provider, e.Session)
		}
		if e.Kind == events.TurnEnded {
			results = append(results, e.Result)
		}
	}
	if !hasKind(reported, events.SessionStarted) || !hasKind(reported, events.PromptSubmitted) {
		t.Errorf("events = %v, want the session start and the prompt", kindsOf(reported))
	}
	if len(results) != 1 || !strings.Contains(strings.ToLower(results[0]), "ok") {
		t.Fatalf("results = %q, want one result saying ok (events: %v)", results, kindsOf(reported))
	}
	// Claude Code may add its own idle notice later. Nothing else may appear.
	p.reopenTenTimes(len(reported), events.Attention)
	p.dieUnexpectedly()
	t.Logf("Claude Code reported %v and one result %q", kindsOf(reported), results[0])
}

func TestAntigravityReportsThroughRelay(t *testing.T) {
	work := os.Getenv("RELAY_PROOF_AGY_DIR")
	if work == "" {
		t.Skip("set RELAY_PROOF_AGY_DIR to a folder Antigravity trusts to run this proof")
	}
	executable, err := exec.LookPath("agy")
	if err != nil {
		t.Skip("the Antigravity CLI is not installed")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	dir := t.TempDir()
	hooks, err := antigravity.Hooks(buildReporter(t, ctx, dir))
	if err != nil {
		t.Fatal(err)
	}
	// Antigravity reads hooks from the workspace, so the proof puts its file
	// there for the length of the test. It never replaces one already there.
	hooksPath := filepath.Join(work, ".agents", "hooks.json")
	if _, err := os.Stat(hooksPath); err == nil {
		t.Fatalf("%s exists: point RELAY_PROOF_AGY_DIR at a folder without hooks of its own", hooksPath)
	}
	if err := os.MkdirAll(filepath.Dir(hooksPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(hooksPath, hooks, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Remove(hooksPath) })
	argv, err := antigravity.Launch{Executable: executable, Mode: "accept-edits", Model: "gemini-4-hydrogen-medium"}.Argv()
	if err != nil {
		t.Fatal(err)
	}

	p := startProof(t, ctx, "Antigravity", argv, work, filepath.Join(dir, "relay.db"))
	p.ready()
	p.prompt("Reply with the single word ok and nothing else.")
	reported := p.reported(events.TurnEnded)
	want := []events.Kind{events.SessionStarted, events.PromptSubmitted, events.TurnEnded}
	if !slices.Equal(kindsOf(reported), want) {
		t.Fatalf("events = %v, want %v", kindsOf(reported), want)
	}
	// Antigravity names the conversation itself. Relay learns it from the first report.
	conversation := reported[0].Session
	for _, e := range reported {
		if e.Provider != antigravity.Provider || e.Session != conversation || conversation == "" {
			t.Errorf("%s is filed under %s %q, want one Antigravity conversation", e.Kind, e.Provider, e.Session)
		}
	}
	// The reply is not in the hook. Antigravity hands it to the core as its status message.
	if !strings.Contains(strings.ToLower(p.said), "ok") {
		t.Errorf("the status at the end of the turn said %q, want the reply ok", p.said)
	}
	p.reopenTenTimes(len(reported))
	p.dieUnexpectedly()
	t.Logf("Antigravity reported %v for conversation %s and said %q", kindsOf(reported), conversation, p.said)
}

// proofSession is the Relay session the provider's reports must be filed under.
const proofSession = "proof-session"

// proof is one provider running under a throwaway core.
type proof struct {
	t       *testing.T
	ctx     context.Context
	name    string
	core    *coretest.Core
	client  *terminal.Client
	watch   *terminal.Subscription
	session terminal.Terminal
	store   *storage.Store
	// said is the message of the provider's latest status report.
	said string
}

// startProof starts the provider with Relay's environment and watches it.
func startProof(t *testing.T, ctx context.Context, name string, argv []string, work, db string) *proof {
	t.Helper()
	p := &proof{t: t, ctx: ctx, name: name, core: coretest.Start(t)}
	p.client = p.core.Dial(ctx, t)
	t.Cleanup(func() { p.client.Close() })
	var err error
	p.session, err = p.client.Run(ctx, terminal.RunParams{
		Argv: argv, Cwd: work,
		Labels: map[string]string{terminal.LabelSession: proofSession},
		Env:    map[string]string{"RELAY_DB": db, "RELAY_SESSION": proofSession},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		stop, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if c, err := terminal.Dial(stop, p.core.Socket); err == nil {
			c.Kill(stop, p.session.Address)
			c.Close()
		}
	})
	if p.watch, err = terminal.Subscribe(ctx, p.core.Socket, terminal.Filter{Terminal: p.session.Address}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.watch.Close() })
	if p.store, err = storage.Open(ctx, db); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.store.Close() })
	return p
}

// screen is what the person would see, for a failure message.
func (p *proof) screen() string {
	read, _ := p.client.Read(p.ctx, p.session.Address)
	return read.Text
}

// until waits for an event that settles the question. A prompt of the
// provider's own or an exit would leave the test waiting, so both fail it.
func (p *proof) until(what string, done func(terminal.Event) bool) {
	p.t.Helper()
	for {
		event, err := p.watch.Next(p.ctx)
		if err != nil {
			p.t.Fatalf("waiting for %s: %v\n%s", what, err, p.screen())
		}
		if event.Type == terminal.EventFinished {
			p.t.Fatalf("%s exited while the test waited for %s\n%s", p.name, what, p.screen())
		}
		if event.Type == terminal.EventStatus {
			if status, _ := event.Status(); status != nil {
				if status.State == "blocked" {
					p.t.Fatalf("%s is waiting on a prompt of its own (%s: %s) while the test waits for %s", p.name, status.Kind, status.Msg, what)
				}
				p.said = status.Msg
			}
		}
		if done(event) {
			return
		}
	}
}

// ready waits for the provider to report to the core that it is idle.
func (p *proof) ready() {
	p.t.Helper()
	for _, snapshot := range p.watch.Snapshot() {
		if snapshot.Status != nil && snapshot.Status.State == "idle" {
			return
		}
	}
	ctx, cancel := context.WithTimeout(p.ctx, 45*time.Second)
	defer cancel()
	last := "nothing"
	for {
		event, err := p.watch.Next(ctx)
		if err != nil {
			p.t.Fatalf("%s was not ready in time (it last reported %s): %v\n%s", p.name, last, err, p.screen())
		}
		if event.Type == terminal.EventFinished {
			p.t.Fatalf("%s exited while starting\n%s", p.name, p.screen())
		}
		if event.Type != terminal.EventStatus {
			continue
		}
		status, _ := event.Status()
		switch {
		case status == nil:
		case status.State == "idle":
			return
		case status.State == "blocked" && status.Kind == "auth":
			// Antigravity reports this for a moment while it loads its sign-in.
			last = "that it needs a sign-in"
		case status.State == "blocked":
			p.t.Fatalf("%s is waiting on a prompt of its own (%s: %s) before it is ready", p.name, status.Kind, status.Msg)
		}
	}
}

// prompt sends one prompt and waits for the turn to end as done.
func (p *proof) prompt(text string) {
	p.t.Helper()
	if err := p.client.Send(p.ctx, p.session.Address, text); err != nil {
		p.t.Fatal(err)
	}
	p.until("the turn to end", func(e terminal.Event) bool {
		if e.Type != terminal.EventTurn {
			return false
		}
		state, _ := e.TurnEnd()
		return state == "done"
	})
}

// reported returns what the provider's hooks filed under the Relay session.
// The last hook of a turn runs as the turn ends, so it allows that write a
// moment to land.
func (p *proof) reported(last events.Kind) []storage.Stored {
	p.t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for {
		list, err := p.store.SessionEvents(p.ctx, proofSession, 0)
		if err != nil {
			p.t.Fatal(err)
		}
		if hasKind(list, last) || time.Now().After(deadline) {
			return list
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// reopenTenTimes closes and reopens a view of the session ten times. It must
// find the same process each time and not one new event beyond those allowed,
// because viewing a session never runs a command or calls a model.
func (p *proof) reopenTenTimes(before int, allowed ...events.Kind) {
	p.t.Helper()
	label := map[string]string{terminal.LabelSession: proofSession}
	for cycle := 1; cycle <= 10; cycle++ {
		viewer := p.core.Dial(p.ctx, p.t)
		found, err := viewer.List(p.ctx, label)
		if err != nil {
			p.t.Fatal(err)
		}
		if len(found) != 1 || found[0].PID != p.session.PID || found[0].Address != p.session.Address || !found[0].Live() {
			p.t.Fatalf("reopen %d: found %+v, want the one live session with pid %d", cycle, found, p.session.PID)
		}
		if _, err := viewer.Read(p.ctx, p.session.Address); err != nil {
			p.t.Fatal(err)
		}
		viewer.Close()
	}
	after, err := p.store.SessionEvents(p.ctx, proofSession, 0)
	if err != nil {
		p.t.Fatal(err)
	}
	for _, e := range after[before:] {
		if !slices.Contains(allowed, e.Kind) {
			p.t.Errorf("viewing the session produced a %s event", e.Kind)
		}
	}
}

// dieUnexpectedly kills the provider outright. No provider runs a hook then,
// so the core's own report is the only way Relay learns of it.
func (p *proof) dieUnexpectedly() {
	p.t.Helper()
	before, err := p.store.SessionEvents(p.ctx, proofSession, 0)
	if err != nil {
		p.t.Fatal(err)
	}
	if err := syscall.Kill(p.session.PID, syscall.SIGKILL); err != nil {
		p.t.Fatal(err)
	}
	for {
		event, err := p.watch.Next(p.ctx)
		if err != nil {
			p.t.Fatalf("waiting for the core to report the exit: %v", err)
		}
		if event.Type != terminal.EventFinished {
			continue
		}
		end, err := event.End()
		if err != nil {
			p.t.Fatal(err)
		}
		if end.Reason != "exited" || end.Signal == nil || *end.Signal != int(syscall.SIGKILL) {
			p.t.Errorf("the core reported %+v, want an exit on signal 9", end)
		}
		break
	}
	time.Sleep(time.Second)
	after, err := p.store.SessionEvents(p.ctx, proofSession, 0)
	if err != nil {
		p.t.Fatal(err)
	}
	for _, e := range after[len(before):] {
		if e.Kind == events.SessionEnded {
			p.t.Errorf("%s reported its own end after being killed, which no version did before", p.name)
		}
	}
}

// buildReporter builds the relay command into dir and returns its path.
func buildReporter(t *testing.T, ctx context.Context, dir string) string {
	t.Helper()
	reporter := filepath.Join(dir, "relay")
	if out, err := exec.CommandContext(ctx, "go", "build", "-o", reporter, ".").CombinedOutput(); err != nil {
		t.Fatalf("build relay: %v\n%s", err, out)
	}
	return reporter
}

func hasKind(list []storage.Stored, kind events.Kind) bool {
	return slices.Contains(kindsOf(list), kind)
}

func kindsOf(list []storage.Stored) []events.Kind {
	out := make([]events.Kind, len(list))
	for i, e := range list {
		out[i] = e.Kind
	}
	return out
}

// newUUID returns a random version 4 UUID for a provider conversation.
func newUUID(t *testing.T) string {
	t.Helper()
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		t.Fatal(err)
	}
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}
