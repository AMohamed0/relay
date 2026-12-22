package autopilot

import (
	"context"
	"fmt"
	"github.com/AMohamed0/relay/internal/events"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/AMohamed0/relay/internal/session"
	"github.com/AMohamed0/relay/internal/storage"
	"github.com/AMohamed0/relay/internal/terminal"
	"github.com/AMohamed0/relay/internal/usage"
)

// clocked gives the bench a clock the test can move, and returns the engine
// that reads it.
func (b *bench) clocked(clock *time.Time) *Engine {
	b.router.Now = func() time.Time { return *clock }
	return b.engine()
}

// read records one limit of a provider as it was read at a time.
func (b *bench) read(t *testing.T, ctx context.Context, r usage.Reading, at time.Time) {
	t.Helper()
	r.Account, r.Read = usage.LocalAccount, at
	if r.Label == "" {
		r.Label = "Weekly limit"
	}
	if err := b.store.RecordUsage(ctx, []usage.Reading{r}, at); err != nil {
		t.Fatal(err)
	}
}

// says types a word into a session's stand-in and waits until it reports the
// state that word stands for.
func (b *bench) says(t *testing.T, ctx context.Context, id, word, state string) {
	t.Helper()
	live, err := b.client.List(ctx, map[string]string{terminal.LabelSession: id})
	if err != nil || len(live) != 1 {
		t.Fatalf("session %s runs %d programs, %v; want 1", id, len(live), err)
	}
	if err := b.client.Send(ctx, live[0].Address, word); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		now, err := b.client.Get(ctx, live[0].Address)
		if err != nil {
			t.Fatal(err)
		}
		if now.Status != nil && now.Status.State == state {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("session %s never reported itself %s: %+v", id, state, now.Status)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// screen returns what a session's program shows.
func (b *bench) screen(t *testing.T, ctx context.Context, id string) string {
	t.Helper()
	live, err := b.client.List(ctx, map[string]string{terminal.LabelSession: id})
	if err != nil || len(live) != 1 {
		t.Fatalf("session %s runs %d programs, %v; want 1", id, len(live), err)
	}
	read, err := b.client.Read(ctx, live[0].Address)
	if err != nil {
		t.Fatal(err)
	}
	return read.Text
}

// shows waits until a session's screen holds some text, which is typed to it
// a moment after the core accepts it.
func (b *bench) shows(t *testing.T, ctx context.Context, id, text string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !strings.Contains(b.screen(t, ctx, id), text) {
		if time.Now().After(deadline) {
			t.Fatalf("session %s never showed %q. Its screen:\n%s", id, text, b.screen(t, ctx, id))
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// handedOn starts a Claude Code session, lets its weekly limit run down to
// 4% and has Autopilot hand its work to Codex. It returns the session that
// ran out and the one that took over.
func (b *bench) handedOn(t *testing.T, ctx context.Context, engine *Engine, at time.Time) (storage.Session, storage.Session) {
	t.Helper()
	if err := b.store.SetAutopilot(ctx, "w-1", true); err != nil {
		t.Fatal(err)
	}
	parked, err := b.router.Tasks.Launcher.Start(ctx, session.Request{Workspace: "w-1", Provider: "claude", Title: "Session recovery", Model: "opus", Mode: "acceptEdits"})
	if err != nil {
		t.Fatal(err)
	}
	b.atRest(t, ctx, parked.ID)
	b.read(t, ctx, usage.Reading{Provider: "claude", Key: usage.Week, Left: 4, Verified: true, Reset: at.Add(time.Hour)}, at)
	b.read(t, ctx, usage.Reading{Provider: "antigravity", Group: "Gemini Models", Key: usage.Week, Left: 0, Verified: true, Reset: at.Add(48 * time.Hour)}, at)
	b.read(t, ctx, usage.Reading{Provider: "codex", Key: usage.Week, Left: 70, Verified: true, Reset: at.Add(48 * time.Hour)}, at)
	if err := engine.Settle(ctx); err != nil {
		t.Fatal(err)
	}
	sessions, err := b.store.Sessions(ctx)
	if err != nil || len(sessions) != 3 || sessions[2].Provider != "codex" {
		t.Fatalf("after the handoff the sessions are %+v, %v; want the work with a Codex session", sessions, err)
	}
	b.atRest(t, ctx, sessions[2].ID)
	return parked, sessions[2]
}

// holder returns the session that holds a session's work now.
func (b *bench) holder(t *testing.T, ctx context.Context, id string) string {
	t.Helper()
	work, err := b.store.Work(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	return work.Holder
}

func TestWorkComesBackOnlyAfterAVerifiedReset(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	b := newBench(t, ctx)
	clock := now
	engine := b.clocked(&clock)
	parked, receiver := b.handedOn(t, ctx, engine, clock)
	if watches, err := b.store.Returns(ctx); err != nil || len(watches) != 1 || watches[0].Parked != parked.ID || watches[0].Holder != receiver.ID || !watches[0].Reset.Equal(now.Add(time.Hour)) {
		t.Fatalf("the watch = %+v, %v; want one on the weekly limit that ran out", watches, err)
	}

	// settled runs a pass and says who holds the work after it.
	settled := func(why string, want string) {
		t.Helper()
		if err := engine.Settle(ctx); err != nil {
			t.Fatalf("%s: %v", why, err)
		}
		if got := b.holder(t, ctx, parked.ID); got != want {
			t.Fatalf("%s: the work is with %s, want %s", why, got, want)
		}
	}
	claude := func(left float64, verified bool, at time.Time) {
		t.Helper()
		b.read(t, ctx, usage.Reading{Provider: "claude", Key: usage.Week, Left: left, Verified: verified, Reset: clock.Add(7 * 24 * time.Hour)}, at)
	}
	settled("before the reset", receiver.ID)

	// The reset time passes. The clock alone brings nothing back.
	clock = now.Add(2 * time.Hour)
	settled("past the reset with no new reading", receiver.ID)
	// Neither does a reading that is too old to act on,
	claude(90, true, clock.Add(-11*time.Minute))
	settled("with a stale reading", receiver.ID)
	// one that leaves the provider in its warning range,
	claude(8, true, clock)
	settled("with 8% left", receiver.ID)
	// one that is a bare count,
	clock = clock.Add(time.Second)
	claude(90, false, clock)
	settled("with a count for a reading", receiver.ID)
	// or one of a limit that is back while another of the provider's is used up.
	clock = clock.Add(time.Second)
	claude(90, true, clock)
	b.read(t, ctx, usage.Reading{Provider: "claude", Key: usage.FiveHour, Label: "5 hours", Left: 0, Verified: true, Reset: clock.Add(3 * time.Hour)}, clock)
	settled("with the 5-hour window used up", receiver.ID)
	clock = clock.Add(time.Second)
	b.read(t, ctx, usage.Reading{Provider: "claude", Key: usage.FiveHour, Label: "5 hours", Left: 60, Verified: true, Reset: clock.Add(3 * time.Hour)}, clock)

	// Nor does room on another account of the provider's, signed in since:
	// the limit that refilled and the room that is left are then not the same allowance.
	clock = clock.Add(time.Second)
	other := usage.Reading{Provider: "claude", Account: "another-account", Key: usage.Week, Label: "Weekly limit", Left: 95, Verified: true, Reset: clock.Add(7 * 24 * time.Hour), Read: clock}
	if err := b.store.RecordUsage(ctx, []usage.Reading{other}, clock); err != nil {
		t.Fatal(err)
	}
	settled("with another account signed in", receiver.ID)
	clock = clock.Add(time.Second)
	claude(90, true, clock)
	b.read(t, ctx, usage.Reading{Provider: "claude", Key: usage.FiveHour, Label: "5 hours", Left: 60, Verified: true, Reset: clock.Add(3 * time.Hour)}, clock)

	// Everything is in place now. The session that holds the work is in a turn, so it stays.
	b.says(t, ctx, receiver.ID, "stand-in-works", "working")
	settled("while the holder works", receiver.ID)
	b.says(t, ctx, receiver.ID, "stand-in-rests", "done")
	// A workspace that asks first is not surprised either.
	if err := b.store.SetAutopilot(ctx, "w-1", false); err != nil {
		t.Fatal(err)
	}
	settled("with Autopilot off", receiver.ID)
	if err := b.store.SetAutopilot(ctx, "w-1", true); err != nil {
		t.Fatal(err)
	}
	if previews, err := b.store.Handoffs(ctx, parked.ID); err != nil || previews != 1 {
		t.Fatalf("handoffs carried out so far = %d, %v; want only the one that parked the session", previews, err)
	}

	settled("after a verified reset", parked.ID)
	// It is told what happened meanwhile, at once: its program was at rest.
	b.shows(t, ctx, parked.ID, "Relay is bringing back work you held before.")
	if told, err := b.store.Session(ctx, parked.ID); err != nil || told.Prompt != "" {
		t.Errorf("the session that got its work back still has %q waiting, %v", told.Prompt, err)
	}
	// The session that carried the work on is parked, not stopped.
	if live, err := b.client.List(ctx, map[string]string{terminal.LabelSession: receiver.ID}); err != nil || len(live) != 1 {
		t.Errorf("the session that gave the work back runs %d programs, %v; want it left running", len(live), err)
	}
	want := []string{
		`handoff: Opus was down to its last allowance on "Session recovery". Sol continued from checkpoint 1`,
		`return: "Session recovery" came back to Opus after its weekly limit reset`,
	}
	if log := b.steps(t, ctx); !slices.Equal(log, want) {
		t.Errorf("the log:\n%s\nwant:\n%s", strings.Join(log, "\n"), strings.Join(want, "\n"))
	}
	// It happens once.
	settled("on a second pass", parked.ID)
	if moves, err := b.store.Handoffs(ctx, parked.ID); err != nil || moves != 2 || len(b.steps(t, ctx)) != 2 {
		t.Errorf("after a second pass: %d moves, %v, log %q; want nothing more", moves, err, b.steps(t, ctx))
	}
	if watches, _ := b.store.Returns(ctx); len(watches) != 0 {
		t.Errorf("the watch still waits after the work came back: %+v", watches)
	}
}

func TestWorkThatWasHandedOnThreeTimesStaysWhereItIs(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	b := newBench(t, ctx)
	clock := now
	engine := b.clocked(&clock)
	parked, first := b.handedOn(t, ctx, engine, clock)
	pass := func() {
		t.Helper()
		if err := engine.Settle(ctx); err != nil {
			t.Fatal(err)
		}
	}

	// It comes back after the reset: the second move.
	clock = now.Add(2 * time.Hour)
	b.read(t, ctx, usage.Reading{Provider: "claude", Key: usage.Week, Left: 90, Verified: true, Reset: clock.Add(time.Hour)}, clock)
	pass()
	if got := b.holder(t, ctx, parked.ID); got != parked.ID {
		t.Fatalf("after the reset the work is with %s, want it back", got)
	}
	// The limit runs out again, and the work is handed on a third time.
	clock = clock.Add(time.Minute)
	b.read(t, ctx, usage.Reading{Provider: "claude", Key: usage.Week, Left: 3, Verified: true, Reset: clock.Add(time.Hour)}, clock)
	b.read(t, ctx, usage.Reading{Provider: "codex", Key: usage.Week, Left: 70, Verified: true, Reset: clock.Add(48 * time.Hour)}, clock)
	b.read(t, ctx, usage.Reading{Provider: "antigravity", Group: "Gemini Models", Key: usage.Week, Left: 0, Verified: true, Reset: clock.Add(48 * time.Hour)}, clock)
	pass()
	second := b.holder(t, ctx, parked.ID)
	if second == parked.ID || second == first.ID {
		t.Fatalf("after running out again the work is with %s, want a new session", second)
	}
	b.atRest(t, ctx, second)

	// The limit refills once more. Three moves are the most one piece of work gets.
	clock = clock.Add(2 * time.Hour)
	b.read(t, ctx, usage.Reading{Provider: "claude", Key: usage.Week, Left: 90, Verified: true, Reset: clock.Add(time.Hour)}, clock)
	pass()
	pass()
	if got := b.holder(t, ctx, parked.ID); got != second {
		t.Errorf("after three moves the work went to %s, want it left with %s", got, second)
	}
	stops := 0
	for _, line := range b.steps(t, ctx) {
		if line == `stop: "Session recovery" has been handed on 3 times. Relay stopped and left it with codex` {
			stops++
		}
	}
	if stops != 1 {
		t.Errorf("the log has %d stops, want it said once:\n%s", stops, strings.Join(b.steps(t, ctx), "\n"))
	}
}

func TestWorkLeftOverALimitRelayCannotWatchIsNotBroughtBack(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	b := newBench(t, ctx)
	engine := b.engine()
	if err := b.store.SetAutopilot(ctx, "w-1", true); err != nil {
		t.Fatal(err)
	}
	working, err := b.router.Tasks.Launcher.Start(ctx, session.Request{Workspace: "w-1", Provider: "antigravity", Title: "Usage adapters", Model: "gemini-4-neon-high", Mode: "accept-edits"})
	if err != nil {
		t.Fatal(err)
	}
	b.atRest(t, ctx, working.ID)
	// The limit that runs out covers one group of models.
	b.left(t, ctx, "antigravity", "Gemini Models", 3)
	b.left(t, ctx, "claude", "", 60)
	if err := engine.Settle(ctx); err != nil {
		t.Fatal(err)
	}
	if got := b.holder(t, ctx, working.ID); got == working.ID {
		t.Fatal("the work was not handed on")
	}
	// Bringing it back is left to the person.
	if watches, err := b.store.Returns(ctx); err != nil || len(watches) != 0 {
		t.Errorf("watches = %+v, %v; want none for a limit of one model group", watches, err)
	}
}

// usageOf is a verified weekly limit of a provider with that much left.
func usageOf(provider string, left float64, at time.Time) usage.Reading {
	return usage.Reading{Provider: provider, Key: usage.Week, Left: left, Verified: true, Reset: at.Add(48 * time.Hour)}
}

func TestLiveQuotaRejectionOverridesCachedAllowanceOnce(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	b := newBench(t, ctx)
	clock := now
	e := b.clocked(&clock)
	if err := b.store.SetAutopilot(ctx, "w-1", true); err != nil {
		t.Fatal(err)
	}
	s, err := b.router.Tasks.Launcher.Start(ctx, session.Request{Workspace: "w-1", Provider: "antigravity", Title: "Quota", Mode: "accept-edits"})
	if err != nil {
		t.Fatal(err)
	}
	b.atRest(t, ctx, s.ID)
	b.read(t, ctx, usage.Reading{Provider: s.Provider, Group: "Gemini Models", Key: usage.Week, Left: 5.67, Verified: true, Reset: now.Add(time.Hour)}, now)
	for i, k := range []events.Kind{events.TurnEnded, events.TurnFailed} {
		ev := events.Event{Provider: s.Provider, Session: "conversation", Kind: k, Turn: fmt.Sprint(i), Detail: "Individual quota reached", Digest: fmt.Sprint(i)}
		if _, err := b.store.Record(ctx, s.ID, ev, clock); err != nil {
			t.Fatal(err)
		}
		if err := e.Settle(ctx); err != nil {
			t.Fatal(err)
		}
		if i == 0 && b.holder(t, ctx, s.ID) != s.ID {
			t.Fatal("quoted text triggered handoff")
		}
	}
	if err := e.Settle(ctx); err != nil {
		t.Fatal(err)
	}
	holder, err := b.store.Session(ctx, b.holder(t, ctx, s.ID))
	if err != nil || holder.Provider == "antigravity" {
		t.Fatalf("quota rejection left work with %s: %v", holder.Provider, err)
	}
	if sessions, err := b.store.Sessions(ctx); err != nil || len(sessions) != 3 {
		t.Fatalf("sessions=%d err=%v", len(sessions), err)
	}
}

// What a session delegated, and the check before its push, go with its work:
// the session that took over is told, and the parked one stays parked.
func TestReportsReachTheSessionThatTookTheWorkOver(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	b, _ := reviewing(t, ctx)
	clock := now
	engine := b.clocked(&clock)
	main := b.pushing(t, ctx)
	feature, _, err := b.router.Delegate(ctx, main.ID, Feature, "Add sign-in", "", "")
	if err != nil {
		t.Fatal(err)
	}
	b.writes(t, ctx, "table.go", 240)
	review := b.asks(t, ctx, engine, main.ID, waits, 2)[1]
	clock = clock.Add(time.Minute)
	b.read(t, ctx, usageOf("claude", 4, clock), clock)
	if err := engine.Settle(ctx); err != nil {
		t.Fatal(err)
	}
	holder := b.holder(t, ctx, main.ID)
	if holder == main.ID {
		t.Fatalf("the work was not handed on: %q", b.steps(t, ctx))
	}
	b.atRest(t, ctx, holder)
	// The stand-in never reports a turn, so the handoff's text is taken here.
	if _, err := b.store.TakePrompt(ctx, holder); err != nil {
		t.Fatal(err)
	}

	// The review still runs, so asking again starts no second one.
	b.asks(t, ctx, engine, holder, "already running", 2)
	b.reports(t, ctx, engine, feature.ID, storage.Result, "Sign-in is added.")
	b.shows(t, ctx, holder, "Sign-in is added.")
	b.reports(t, ctx, engine, review.ID, storage.Result, "Looks solid.")
	b.shows(t, ctx, holder, "go on with the push")
	b.asks(t, ctx, engine, holder, "done already", 2)
	if screen := b.screen(t, ctx, main.ID); strings.Contains(screen, "Sign-in is added.") || strings.Contains(screen, "Relay check before push") {
		t.Errorf("the parked session was told as well:\n%s", screen)
	}
	if reports, err := b.store.Inbox(ctx, holder); err != nil || len(reports) != 2 {
		t.Errorf("the session that took over finds %d reports, %v; want both", len(reports), err)
	}
}
