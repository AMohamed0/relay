package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// buildReporter builds the relay command into dir and returns its path.
func buildReporter(t *testing.T, ctx context.Context, dir string) string {
	t.Helper()
	reporter := filepath.Join(dir, "relay")
	if out, err := exec.CommandContext(ctx, "go", "build", "-o", reporter, ".").CombinedOutput(); err != nil {
		t.Fatalf("build relay: %v\n%s", err, out)
	}
	return reporter
}

// An earlier Relay left an entry in the person's Antigravity hooks file that
// runs "relay hook antigravity" for every Antigravity session, and gave
// Claude Code and Codex hooks of the same kind. The command still answers
// each of them the way that changes nothing, and does nothing else: not even
// in a session Relay started.
func TestAnEarlierHookIsAnsweredAndDoesNothing(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	dir := t.TempDir()
	reporter := buildReporter(t, ctx, dir)
	db := filepath.Join(dir, "relay.db")
	payloads := map[string]string{
		"a turn's end":                    `{"hookEventName":"Stop","conversationId":"ag-1","terminationReason":"NO_TOOL_CALL","executionNum":0}`,
		"nothing":                         "",
		"something that is not a payload": "not JSON",
		"more than Relay reads":           strings.Repeat("x", 2*maxPayload),
	}
	for name, payload := range payloads {
		for provider, want := range map[string]string{"antigravity": "{}\n", "claude": "", "codex": "", "another": ""} {
			cmd := exec.CommandContext(ctx, reporter, "hook", provider)
			cmd.Env = append(os.Environ(), "RELAY_DB="+db, "RELAY_SESSION=relay-7")
			cmd.Stdin = strings.NewReader(payload)
			var said strings.Builder
			cmd.Stderr = &said
			// Anything but a clean exit could hold up the provider's turn.
			out, err := cmd.Output()
			if err != nil || string(out) != want || said.Len() != 0 {
				t.Errorf("%s given %s: printed %q and %q, %v; want %q, nothing else and a clean exit", provider, name, out, said.String(), err, want)
			}
		}
	}
	if _, err := os.Stat(db); !os.IsNotExist(err) {
		t.Errorf("a hook left a database behind (stat: %v)", err)
	}
}
