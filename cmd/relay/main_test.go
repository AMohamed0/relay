package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/AMohamed0/relay/internal/events"
	"github.com/AMohamed0/relay/internal/notify"
	"github.com/AMohamed0/relay/internal/storage"
	"github.com/AMohamed0/relay/internal/usage"
)

func TestHookStoresWhatClaudeCodeReported(t *testing.T) {
	db := filepath.Join(t.TempDir(), "relay.db")
	t.Setenv("RELAY_DB", db)
	t.Setenv("RELAY_SESSION", "relay-7")
	ctx := context.Background()

	file, err := os.Open("../../tests/fixtures/claude-code-2.1.346-hooks.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	lines := bufio.NewScanner(file)
	lines.Buffer(nil, 1<<20)
	reports := 0
	for lines.Scan() {
		// Every hook fires twice, as a provider that repeats itself would.
		for range 2 {
			if err := hook(ctx, "claude", strings.NewReader(lines.Text())); err != nil {
				t.Fatal(err)
			}
		}
		reports++
	}

	store, err := storage.Open(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	// The fixture holds two conversations.
	first, err := store.Events(ctx, "claude", "10000000-0000-4000-8000-000000000003", 0)
	if err != nil {
		t.Fatal(err)
	}
	second, err := store.Events(ctx, "claude", "10000000-0000-4000-8000-000000000005", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(first)+len(second) != reports {
		t.Fatalf("%d events stored from %d hooks fired twice, want each once", len(first)+len(second), reports)
	}
	results := 0
	for _, e := range first {
		if e.RelaySession != "relay-7" {
			t.Errorf("%s belongs to %q, want relay-7", e.Kind, e.RelaySession)
		}
		if e.Kind == events.TurnEnded {
			results++
			if e.Result != "ok" {
				t.Errorf("result = %q, want ok", e.Result)
			}
		}
	}
	if results != 1 {
		t.Errorf("%d results delivered for one turn, want 1", results)
	}
}

func TestHookNeverFailsOnWhatItDoesNotKnow(t *testing.T) {
	t.Setenv("RELAY_DB", filepath.Join(t.TempDir(), "relay.db"))
	t.Setenv("RELAY_SESSION", "relay-7")
	ctx := context.Background()
	if err := hook(ctx, "claude", strings.NewReader(`{"hook_event_name":"PreCompact","session_id":"s"}`)); err != nil {
		t.Errorf("a hook Relay does not listen to: %v", err)
	}
	if err := hook(ctx, "another", strings.NewReader(`{}`)); err == nil {
		t.Error("an unknown provider was accepted")
	}
	if err := hook(ctx, "claude", strings.NewReader(strings.Repeat("x", maxPayload+1))); err == nil {
		t.Error("an oversized payload was accepted")
	}
}

func TestHookStaysOutOfSessionsRelayDidNotStart(t *testing.T) {
	db := filepath.Join(t.TempDir(), "relay.db")
	t.Setenv("RELAY_DB", db)
	t.Setenv("RELAY_SESSION", "")
	payload := `{"hook_event_name":"Stop","session_id":"someone-elses","prompt_id":"p","last_assistant_message":"done"}`
	if err := hook(context.Background(), "claude", strings.NewReader(payload)); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(db); !os.IsNotExist(err) {
		t.Errorf("a session Relay did not start left a database behind (stat: %v)", err)
	}
}

// Anything running in a session can send a report. One that names its
// conversation with something a program would read as an option is refused,
// and nothing of it is stored to be handed back on a resume.
func TestHookRefusesAConversationIDThatReadsAsAnOption(t *testing.T) {
	db := filepath.Join(t.TempDir(), "relay.db")
	t.Setenv("RELAY_DB", db)
	t.Setenv("RELAY_SESSION", "relay-9")
	ctx := context.Background()
	for provider, payload := range map[string]string{
		"claude":      `{"hook_event_name":"Stop","session_id":"--dangerously-skip-permissions","last_assistant_message":"x"}`,
		"codex":       `{"hook_event_name":"Stop","session_id":"--dangerously-bypass-approvals-and-sandbox","turn_id":"t-1","last_assistant_message":"x"}`,
		"antigravity": `{"hookEventName":"Stop","conversationId":"--mode=auto","terminationReason":"NO_TOOL_CALL","executionNum":0}`,
	} {
		if err := hook(ctx, provider, strings.NewReader(payload)); !errors.Is(err, events.ErrUnsafeID) {
			t.Errorf("%s: the report gave %v, want it refused", provider, err)
		}
	}
	if _, err := os.Stat(db); !os.IsNotExist(err) {
		t.Errorf("a refused report left a database behind (stat: %v)", err)
	}
}

func TestHookReadsEveryProvider(t *testing.T) {
	db := filepath.Join(t.TempDir(), "relay.db")
	t.Setenv("RELAY_DB", db)
	t.Setenv("RELAY_SESSION", "relay-9")
	ctx := context.Background()
	reports := map[string]string{
		"codex":       `{"hook_event_name":"Stop","session_id":"cx-1","turn_id":"t-1","last_assistant_message":"Tests pass."}`,
		"antigravity": `{"hookEventName":"Stop","conversationId":"ag-1","terminationReason":"NO_TOOL_CALL","executionNum":0}`,
	}
	for provider, payload := range reports {
		if err := hook(ctx, provider, strings.NewReader(payload)); err != nil {
			t.Fatalf("%s: %v", provider, err)
		}
	}
	store, err := storage.Open(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	codexEvents, _ := store.Events(ctx, "codex", "cx-1", 0)
	if len(codexEvents) != 1 || codexEvents[0].Kind != events.TurnEnded || codexEvents[0].Result != "Tests pass." {
		t.Errorf("codex = %+v, want one result", codexEvents)
	}
	agEvents, _ := store.Events(ctx, "antigravity", "ag-1", 0)
	if len(agEvents) != 1 || agEvents[0].Kind != events.TurnEnded || agEvents[0].Detail != "NO_TOOL_CALL" {
		t.Errorf("antigravity = %+v, want one turn end", agEvents)
	}
	if adapters["antigravity"].reply != "{}\n" || adapters["claude"].reply != "" || adapters["codex"].reply != "" {
		t.Error("only Antigravity may be answered on stdout, and only with an empty object")
	}
}

func TestHookTellsTheAppOnceForEachNewReport(t *testing.T) {
	dir, err := os.MkdirTemp("", "rly")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	socket := filepath.Join(dir, "n.sock")
	t.Setenv("RELAY_DB", filepath.Join(dir, "relay.db"))
	t.Setenv("RELAY_SESSION", "relay-7")
	t.Setenv("RELAY_NOTIFY", socket)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	heard := make(chan string, 4)
	go notify.Listen(ctx, socket, func(topic string) { heard <- topic })
	for i := 0; ; i++ {
		if _, err := os.Stat(socket); err == nil {
			break
		}
		if i > 200 {
			t.Fatal("the listener never started")
		}
		time.Sleep(10 * time.Millisecond)
	}
	payload := `{"hook_event_name":"Stop","session_id":"cx-1","turn_id":"t-1","last_assistant_message":"Done."}`
	// The provider repeats the hook. Only the report that was stored is announced.
	for range 2 {
		if err := hook(ctx, "codex", strings.NewReader(payload)); err != nil {
			t.Fatal(err)
		}
	}
	select {
	case got := <-heard:
		if got != "relay-7" {
			t.Errorf("the app heard %q, want the Relay session", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the app was never told")
	}
	select {
	case again := <-heard:
		t.Errorf("a repeated report was announced again: %q", again)
	case <-time.After(300 * time.Millisecond):
	}
}

// status is a status line payload as Claude Code's documentation describes
// it, with the given limits.
func status(limits string) *strings.Reader {
	return strings.NewReader(`{"session_id":"c-1","model":{"id":"claude-opus-5-5","display_name":"Opus"},` +
		`"context_window":{"used_percentage":97,"remaining_percentage":3}` + limits + `}`)
}

// started stores a session of a provider's, as Relay does when it starts one.
func started(t *testing.T, db, id, provider string) {
	t.Helper()
	ctx := context.Background()
	store, err := storage.Open(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	at := time.Unix(1_797_160_000, 0)
	if err := store.CreateWorkspace(ctx, storage.Workspace{ID: "w-" + id, Name: "Work", Path: "/work/" + id, Created: at}); err != nil {
		t.Fatal(err)
	}
	if err := store.CreateSession(ctx, storage.Session{ID: id, Workspace: "w-" + id, Provider: provider, Title: "Work", Mode: "manual", Created: at}); err != nil {
		t.Fatal(err)
	}
}

// Claude Code's limits decide handoffs, so they are taken only from a Claude
// Code session Relay started. A session of another provider's, one that has
// ended, and a name that is no session store nothing.
func TestStatusLineTakesLimitsOnlyFromAClaudeCodeSession(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	db := filepath.Join(t.TempDir(), "relay.db")
	t.Setenv("RELAY_DB", db)
	ctx := context.Background()
	now := time.Unix(1_797_165_000, 0)
	started(t, db, "relay-codex", "codex")
	started(t, db, "relay-over", "claude")
	store, err := storage.Open(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.EndSession(ctx, "relay-over", now); err != nil {
		t.Fatal(err)
	}
	used := fmt.Sprintf(`,"rate_limits":{"five_hour":{"used_percentage":100,"resets_at":%d}}`, now.Add(2*time.Hour).Unix())
	for _, session := range []string{"relay-codex", "relay-over", "nobody"} {
		t.Setenv("RELAY_SESSION", session)
		if line, err := statusline(ctx, status(used), now); err != nil || line != "Opus" {
			t.Errorf("%s: line = %q, %v; want the model's name", session, line, err)
		}
		if stored, err := store.Usage(ctx); err != nil || len(stored) != 0 {
			t.Errorf("%s stored %+v, %v; want nothing", session, stored, err)
		}
	}
}

func TestStatusLineStoresTheLimitsClaudeCodeReported(t *testing.T) {
	// A home of its own, so the person's real status line is never run with test data.
	t.Setenv("HOME", t.TempDir())
	db := filepath.Join(t.TempDir(), "relay.db")
	t.Setenv("RELAY_DB", db)
	t.Setenv("RELAY_SESSION", "relay-7")
	started(t, db, "relay-7", "claude")
	ctx := context.Background()
	now := time.Unix(1_797_165_000, 0)
	fiveHour, week := now.Add(2*time.Hour).Unix(), now.Add(50*time.Hour).Unix()
	both := fmt.Sprintf(`,"rate_limits":{"five_hour":{"used_percentage":38,"resets_at":%d},"seven_day":{"used_percentage":91.5,"resets_at":%d}}`, fiveHour, week)

	// Claude Code asks for the line again after every message.
	for range 3 {
		line, err := statusline(ctx, status(both), now)
		if err != nil || line != "Opus" {
			t.Fatalf("line = %q, %v; want the model's name", line, err)
		}
	}
	// Three minutes on, only the 5-hour window comes with the request.
	later := now.Add(3 * time.Minute)
	only := fmt.Sprintf(`,"rate_limits":{"five_hour":{"used_percentage":40,"resets_at":%d}}`, fiveHour)
	if _, err := statusline(ctx, status(only), later); err != nil {
		t.Fatal(err)
	}

	store, err := storage.Open(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	stored, err := store.Usage(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(stored) != 2 || stored[0].Key != usage.FiveHour || stored[0].Left != 60 || !stored[0].Read.Equal(later) ||
		stored[1].Key != usage.Week || stored[1].Left != 8.5 || !stored[1].Read.Equal(now) {
		t.Fatalf("stored = %+v, want the newer 5-hour reading and the week as first read", stored)
	}
	// The week has the least left, so it is in charge and asks for a warning.
	// That the context window is 97% full has no say in it.
	standings := usage.Standings(stored, later)
	if len(standings) != 1 || standings[0].Provider != "claude" || standings[0].Limit == nil ||
		standings[0].Limit.Key != usage.Week || standings[0].State != usage.Low || standings[0].Blocked {
		t.Errorf("standing = %+v, want the week in charge and low", standings)
	}
	history, err := store.UsageHistory(ctx, "claude", time.Time{})
	if err != nil || len(history) != 3 {
		t.Errorf("history = %+v, %v; want each limit once and then the 5-hour window's move", history, err)
	}
}

func TestStatusLineTellsTheAppWhenItStoredLimits(t *testing.T) {
	// A home of its own, so the person's real status line is never run with test data.
	t.Setenv("HOME", t.TempDir())
	dir, err := os.MkdirTemp("", "rly")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	socket := filepath.Join(dir, "n.sock")
	t.Setenv("RELAY_DB", filepath.Join(dir, "relay.db"))
	t.Setenv("RELAY_SESSION", "relay-7")
	t.Setenv("RELAY_NOTIFY", socket)
	started(t, filepath.Join(dir, "relay.db"), "relay-7", "claude")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	heard := make(chan string, 4)
	go notify.Listen(ctx, socket, func(topic string) { heard <- topic })
	for i := 0; ; i++ {
		if _, err := os.Stat(socket); err == nil {
			break
		}
		if i > 200 {
			t.Fatal("the listener never started")
		}
		time.Sleep(10 * time.Millisecond)
	}
	now := time.Unix(1_797_165_000, 0)
	// A request without limits stores nothing, so there is nothing to tell.
	if _, err := statusline(ctx, status(""), now); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-heard:
		t.Errorf("the app heard %q about a status line that carried no limits", got)
	case <-time.After(300 * time.Millisecond):
	}
	limits := fmt.Sprintf(`,"rate_limits":{"five_hour":{"used_percentage":38,"resets_at":%d}}`, now.Add(2*time.Hour).Unix())
	if _, err := statusline(ctx, status(limits), now); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-heard:
		if got != notify.Usage {
			t.Errorf("the app heard %q, want the note about usage", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the app was never told that limits were stored")
	}
}

func TestStatusLineStaysOutOfSessionsRelayDidNotStart(t *testing.T) {
	// A home of its own, so the person's real status line is never run with test data.
	t.Setenv("HOME", t.TempDir())
	db := filepath.Join(t.TempDir(), "relay.db")
	t.Setenv("RELAY_DB", db)
	t.Setenv("RELAY_SESSION", "")
	limits := `,"rate_limits":{"five_hour":{"used_percentage":100,"resets_at":1797172200}}`
	line, err := statusline(context.Background(), status(limits), time.Unix(1_797_165_000, 0))
	if err != nil || line != "Opus" {
		t.Errorf("line = %q, %v; want the model's name and nothing else done", line, err)
	}
	if _, err := os.Stat(db); !os.IsNotExist(err) {
		t.Errorf("a session Relay did not start left a database behind (stat: %v)", err)
	}
}

func TestStatusLineNeverFailsOnWhatItDoesNotKnow(t *testing.T) {
	// A home of its own, so the person's real status line is never run with test data.
	t.Setenv("HOME", t.TempDir())
	db := filepath.Join(t.TempDir(), "relay.db")
	t.Setenv("RELAY_DB", db)
	t.Setenv("RELAY_SESSION", "relay-7")
	ctx := context.Background()
	now := time.Unix(1_797_165_000, 0)
	// Before the first answer, and for an account with no subscription,
	// there are no limits in the payload.
	if line, err := statusline(ctx, status(""), now); err != nil || line != "Opus" {
		t.Errorf("no limits: line = %q, %v; want the model's name", line, err)
	}
	if line, err := statusline(ctx, status(`,"rate_limits":{"seven_day":{"used_percentage":140}}`), now); err == nil || line != "Opus" {
		t.Errorf("an impossible amount: line = %q, %v; want the model's name and the fault reported", line, err)
	}
	if line, err := statusline(ctx, strings.NewReader("not JSON"), now); err == nil || line != "" {
		t.Errorf("not JSON: line = %q, %v; want an empty line and the fault reported", line, err)
	}
	if _, err := statusline(ctx, strings.NewReader(strings.Repeat("x", maxPayload+1)), now); err == nil {
		t.Error("an oversized payload was accepted")
	}
	if _, err := os.Stat(db); !os.IsNotExist(err) {
		t.Errorf("payloads with nothing to store left a database behind (stat: %v)", err)
	}
}

func TestStatusLineShowsThePersonsOwnLine(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("RELAY_DB", filepath.Join(t.TempDir(), "relay.db"))
	t.Setenv("RELAY_SESSION", "relay-7")
	ctx := context.Background()
	now := time.Unix(1_797_165_000, 0)
	settings := func(content string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Join(home, ".claude"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(home, ".claude", "settings.json"), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// With no status line of their own, the model's name is shown.
	if line, err := statusline(ctx, status(""), now); err != nil || line != "Opus" {
		t.Errorf("line = %q, %v; want the model's name", line, err)
	}
	// Their own command is given the same request and its line is shown.
	seen := filepath.Join(home, "seen.json")
	settings(`{"statusLine":{"type":"command","command":"cat > '` + seen + `'; echo 'my own line'"}}`)
	if line, err := statusline(ctx, status(""), now); err != nil || line != "my own line" {
		t.Errorf("line = %q, %v; want the person's own", line, err)
	}
	if given, err := os.ReadFile(seen); err != nil || !strings.Contains(string(given), `"display_name":"Opus"`) {
		t.Errorf("their command was given %q, %v; want the request Claude Code sent", given, err)
	}
	// A command of theirs that fails or says nothing leaves the model's name.
	for name, command := range map[string]string{"fails": "exit 3", "says nothing": "true", "is Relay's own": "'/Applications/Relay.app/Contents/Helpers/relay' statusline claude"} {
		settings(`{"statusLine":{"type":"command","command":"` + command + `"}}`)
		if line, err := statusline(ctx, status(""), now); err != nil || line != "Opus" {
			t.Errorf("a command that %s: line = %q, %v; want the model's name", name, line, err)
		}
	}
}
