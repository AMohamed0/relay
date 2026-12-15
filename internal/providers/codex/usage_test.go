package codex

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/AMohamed0/relay/internal/usage"
)

// usageFixture is what Codex CLI 0.177.4 answered to account/rateLimits/read,
// with the account ID replaced by a made-up one.
const usageFixture = "../../../tests/fixtures/codex-0.177.4-rate-limits.json"

var read = time.Date(2026, 12, 13, 15, 57, 0, 0, time.UTC)

func TestParseRateLimitsReadsTheCapturedAnswer(t *testing.T) {
	answer, err := os.ReadFile(usageFixture)
	if err != nil {
		t.Fatal(err)
	}
	got, err := ParseRateLimits(answer, read)
	if err != nil {
		t.Fatal(err)
	}
	// The answer gives the one limit twice, alone and by its ID. It is read once.
	want := []usage.Reading{
		{Key: usage.FiveHour, Label: "5 hours", Left: 100, Reset: time.Unix(1797194991, 0)},
		{Key: usage.Week, Label: "Week", Left: 85, Reset: time.Unix(1797763661, 0)},
	}
	if len(got) != len(want) {
		t.Fatalf("%d readings, want %d: %+v", len(got), len(want), got)
	}
	for i, w := range want {
		g := got[i]
		if g.Provider != Provider || g.Group != "" || g.Key != w.Key || g.Label != w.Label || g.Left != w.Left ||
			!g.Verified || !g.Read.Equal(read) || !g.Reset.Equal(w.Reset) {
			t.Errorf("reading %d = %+v, want %+v", i, g, w)
		}
		if err := g.Check(read); err != nil {
			t.Errorf("reading %d: %v", i, err)
		}
	}
	// The account is kept as a fingerprint: enough to tell two accounts
	// apart, and not the ID Codex gave.
	if got[0].Account != got[1].Account || len(got[0].Account) != 12 || strings.Contains(string(answer), got[0].Account) {
		t.Errorf("accounts = %q and %q, want one fingerprint that is not in the answer", got[0].Account, got[1].Account)
	}
	other, err := ParseRateLimits([]byte(strings.Replace(string(answer), "00000000-", "11111111-", 1)), read)
	if err != nil || other[0].Account == got[0].Account {
		t.Errorf("another account read as %+v, %v; want a different fingerprint", other, err)
	}
}

func TestParseRateLimitsKeepsALimitForOneModelApart(t *testing.T) {
	// This shape is from Codex's published protocol. No such limit was seen live.
	got, err := ParseRateLimits([]byte(`{
		"rateLimits": {"limitId": "codex", "primary": {"usedPercent": 40, "windowDurationMins": 300, "resetsAt": 1797194991}},
		"rateLimitsByLimitId": {
			"codex_other": {"limitId": "codex_other", "limitName": "Spark", "primary": {"usedPercent": 100, "windowDurationMins": 10080}},
			"codex": {"limitId": "codex", "primary": {"usedPercent": 40, "windowDurationMins": 300, "resetsAt": 1797194991}},
			"unnamed": {"secondary": {"usedPercent": 7, "windowDurationMins": 1440}, "primary": {"usedPercent": 1}}
		}}`), read)
	if err != nil {
		t.Fatal(err)
	}
	var seen []string
	for _, r := range got {
		seen = append(seen, fmt.Sprintf("%s|%s|%s|%v|%v", r.Group, r.Key, r.Label, r.Left, r.Reset.IsZero()))
		if r.Account != usage.LocalAccount {
			t.Errorf("account = %q with none named, want %q", r.Account, usage.LocalAccount)
		}
		if err := r.Check(read); err != nil {
			t.Errorf("%s / %s: %v", r.Group, r.Key, err)
		}
	}
	want := []string{
		"|5h|5 hours|60|false",
		"Spark|week|Week|0|true",
		"unnamed|primary|primary|99|true",
		"unnamed|1440m|1440 minutes|93|true",
	}
	if strings.Join(seen, "\n") != strings.Join(want, "\n") {
		t.Errorf("readings:\n%s\nwant:\n%s", strings.Join(seen, "\n"), strings.Join(want, "\n"))
	}
	// The used-up limit blocks its own model group and nothing else.
	for group, blocked := range map[string]bool{"": false, "Spark": true} {
		if charge := usage.InCharge(got, read, Provider, usage.LocalAccount, group); charge.Blocked != blocked {
			t.Errorf("group %q: blocked = %v, want %v", group, charge.Blocked, blocked)
		}
	}
}

func TestParseRateLimitsRefusesWhatItCannotTrust(t *testing.T) {
	for name, answer := range map[string]string{
		"not JSON":                 "5h limit: only 4% left",
		"no rate limits":           `{"accountId": "a"}`,
		"no amount":                `{"rateLimits": {"primary": {"windowDurationMins": 300}}}`,
		"more than all of it used": `{"rateLimits": {"primary": {"usedPercent": 101}}}`,
		"less than nothing used":   `{"rateLimits": {"secondary": {"usedPercent": -1}}}`,
		"an amount as text":        `{"rateLimits": {"primary": {"usedPercent": "4%"}}}`,
	} {
		if got, err := ParseRateLimits([]byte(answer), read); err == nil {
			t.Errorf("%s: read as %+v", name, got)
		}
	}
	// An account with no windows, such as one that pays per use, has no readings.
	if got, err := ParseRateLimits([]byte(`{"rateLimits": {"limitId": "codex", "credits": {"balance": "12"}}}`), read); err != nil || len(got) != 0 {
		t.Errorf("no windows: %+v, %v; want no readings and no failure", got, err)
	}
}

// standIn plays the app server's side of the conversation, sending what a
// real one sends in between, and returns the methods it was sent.
func standIn(t *testing.T, answer string) (io.Writer, io.Reader, func() []string) {
	t.Helper()
	requests, input := io.Pipe()
	output, replies := io.Pipe()
	methods := make(chan []string, 1)
	go func() {
		defer replies.Close()
		var seen []string
		defer func() { methods <- seen }()
		lines := bufio.NewScanner(requests)
		for lines.Scan() {
			var request struct {
				ID     int
				Method string
			}
			if err := json.Unmarshal(lines.Bytes(), &request); err != nil {
				t.Errorf("the server was sent %q", lines.Text())
				return
			}
			seen = append(seen, request.Method)
			switch request.Method {
			case "initialize":
				fmt.Fprintln(replies, `{"id":1,"result":{"userAgent":"stand-in"}}`)
			case "account/rateLimits/read":
				// A notice, a request of the server's own under the same ID,
				// a line that is no JSON and an answer to something else.
				fmt.Fprintln(replies, `{"method":"account/updated","params":{"planType":"plus"}}`)
				fmt.Fprintln(replies, `{"id":2,"method":"account/chatgptAuthTokens/refresh","params":{}}`)
				fmt.Fprintln(replies, `warming up`)
				fmt.Fprintln(replies, `{"id":"2","result":{"rateLimits":null}}`)
				fmt.Fprintln(replies, answer)
				return
			}
		}
		if err := lines.Err(); err != nil {
			t.Errorf("read the requests: %v", err)
		}
	}()
	// Closing both ends lets the stand-in finish even when a test stopped
	// reading early, so a failure shows as a failure and not as a hang.
	hangUp := func() { input.Close(); output.Close() }
	t.Cleanup(hangUp)
	return input, output, func() []string { hangUp(); return <-methods }
}

func TestRateLimitsAreAskedForAfterTheHandshake(t *testing.T) {
	input, output, sent := standIn(t, `{"id":2,"result":{"rateLimits":{"primary":{"usedPercent":96}}}}`)
	result, err := rateLimits(input, output)
	if err != nil {
		t.Fatal(err)
	}
	got, err := ParseRateLimits(result, read)
	if err != nil || len(got) != 1 || got[0].Left != 4 {
		t.Errorf("readings = %+v, %v; want the one window with 4%% left", got, err)
	}
	if methods := strings.Join(sent(), " "); methods != "initialize initialized account/rateLimits/read" {
		t.Errorf("the server was sent %q", methods)
	}
}

func TestARefusalIsReportedWithoutTheServersWording(t *testing.T) {
	input, output, _ := standIn(t, `{"id":2,"error":{"code":-32600,"message":"no usage for someone@example.com","data":{"type":"account","reason":"usageUnavailable"}}}`)
	_, err := rateLimits(input, output)
	if err == nil || !strings.Contains(err.Error(), "-32600") || !strings.Contains(err.Error(), "usageUnavailable") {
		t.Errorf("err = %v, want the code and the reason", err)
	}
	if err != nil && strings.Contains(err.Error(), "example.com") {
		t.Errorf("err = %v, want none of the server's own wording", err)
	}
	// A server that goes away mid-question is a failure, not an empty answer.
	input, output, _ = standIn(t, `{"id":3,"result":{}}`)
	if result, err := rateLimits(input, output); err == nil {
		t.Errorf("no answer was read as %s", result)
	}
}

// script writes a program that stands in for codex.
func script(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "codex")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body), 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestUsageStartsTheAppServerAndLetsItLeave(t *testing.T) {
	fixture, err := filepath.Abs(usageFixture)
	if err != nil {
		t.Fatal(err)
	}
	left := filepath.Join(t.TempDir(), "left")
	executable := script(t, `[ "$1" = app-server ] || exit 64
while IFS= read -r line; do
	case "$line" in
	*'"method":"initialized"'*) ;;
	*'"method":"initialize"'*) echo '{"id":1,"result":{}}' ;;
	*account/rateLimits/read*) printf '{"id":2,"result":%s}\n' "$(cat '`+fixture+`')" ;;
	esac
done
echo left > '`+left+`'
`)
	before := time.Now()
	got, err := Usage(context.Background(), executable)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[1].Key != usage.Week || got[1].Left != 85 || got[1].Read.Before(before) {
		t.Errorf("readings = %+v, want the captured two, read just now", got)
	}
	// The server saw its input close and ended by itself.
	if _, err := os.Stat(left); err != nil {
		t.Errorf("the server was not left to end by itself: %v", err)
	}
	if _, err := Usage(context.Background(), "codex"); err == nil {
		t.Error("a bare program name was accepted")
	}
}

func TestUsageGivesUpWhenTheCallerDoes(t *testing.T) {
	// This server answers nothing and ignores its input closing.
	executable := script(t, "exec sleep 30\n")
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	started := time.Now()
	_, err := Usage(ctx, executable)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("err = %v, want the caller's deadline", err)
	}
	if waited := time.Since(started); waited > 10*time.Second {
		t.Errorf("gave up after %v, want it soon after the deadline", waited)
	}
}

// TestUsageReadsTheInstalledCodex compares a live reading with the captured
// one. It asks Codex's own app server and sends no prompt.
func TestUsageReadsTheInstalledCodex(t *testing.T) {
	if os.Getenv("RELAY_PROOF_USAGE") == "" {
		t.Skip("set RELAY_PROOF_USAGE to read the rate limits of the account signed in here")
	}
	executable, err := exec.LookPath("codex")
	if err != nil {
		t.Skip("the Codex CLI is not installed")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	live, err := Usage(ctx, executable)
	if err != nil {
		t.Fatal(err)
	}
	if len(live) == 0 {
		t.Fatal("the account signed in here has no rate limit windows")
	}
	for _, r := range live {
		if err := r.Check(time.Now()); err != nil {
			t.Errorf("%s: %v", r.Key, err)
		}
		if r.Account == usage.LocalAccount || len(r.Account) != 12 {
			t.Errorf("%s: account is not a fingerprint", r.Key)
		}
		t.Logf("%q / %s: %.0f%% left, state %s", r.Group, r.Key, r.Left, usage.StateOf(r, time.Now()))
	}
}
