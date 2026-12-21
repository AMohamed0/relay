package codex

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"time"

	"github.com/AMohamed0/relay/internal/usage"
)

// Usage asks Codex what is left of the account's rate limits. It starts
// Codex's own app server, which speaks JSON-RPC over its standard input and
// output, asks the one question and stops the server again. No conversation
// is started and no prompt is sent. executable is the absolute path to codex.
//
// The method account/rateLimits/read and its answer were verified against
// Codex CLI 0.177.4, and against the protocol that version prints with
// "codex app-server generate-json-schema". The answer captured from that
// version is in tests/fixtures.
func Usage(ctx context.Context, executable string) ([]usage.Reading, error) {
	result, err := query(ctx, executable, rateLimits)
	if err != nil {
		return nil, fmt.Errorf("codex: usage: %w", err)
	}
	return ParseRateLimits(result, time.Now())
}

// query starts Codex's app server for one question and returns its answer.
// No thread is started and no prompt is sent.
func query(ctx context.Context, executable string, question func(input io.Writer, output io.Reader) (json.RawMessage, error)) (json.RawMessage, error) {
	if !filepath.IsAbs(executable) {
		return nil, errors.New("needs an absolute executable path")
	}
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	server := exec.CommandContext(ctx, executable, "app-server")
	input, err := server.StdinPipe()
	if err != nil {
		return nil, err
	}
	output, err := server.StdoutPipe()
	if err != nil {
		return nil, err
	}
	// The server leaves by itself once its input closes. It is only killed
	// when it has not done so two seconds later.
	server.Cancel = input.Close
	server.WaitDelay = 2 * time.Second
	if err := server.Start(); err != nil {
		return nil, err
	}
	result, err := question(input, output)
	// Set only when the caller stopped waiting, which is then the reason
	// worth reporting.
	ended := ctx.Err()
	stop()
	// It was told to stop, so how it ended says nothing.
	_ = server.Wait()
	if err != nil {
		return nil, errors.Join(ended, err)
	}
	return result, nil
}

// rateLimits asks the app server for the account's limits. Relay has no
// use for the reset credits, so it spares Codex that lookup.
func rateLimits(input io.Writer, output io.Reader) (json.RawMessage, error) {
	return asked(input, output, nil, "account/rateLimits/read", map[string]bool{"excludeResetCreditDetails": true})
}

// asked holds the conversation with the app server: the handshake every
// client owes it, with what the client says it can do, then the question.
func asked(input io.Writer, output io.Reader, capabilities map[string]bool, method string, params any) (json.RawMessage, error) {
	var answer json.RawMessage
	_, err := conversed(input, output, capabilities, func(ask func(method string, params any) (json.RawMessage, error)) error {
		var err error
		answer, err = ask(method, params)
		return err
	})
	return answer, err
}

// conversed holds the handshake every client owes the app server, then
// lets questions be asked one after the other. It returns the server's
// answer to the handshake.
func conversed(input io.Writer, output io.Reader, capabilities map[string]bool, questions func(ask func(method string, params any) (json.RawMessage, error)) error) (json.RawMessage, error) {
	type request struct {
		ID     int    `json:"id,omitempty"`
		Method string `json:"method"`
		Params any    `json:"params,omitempty"`
	}
	lines := bufio.NewScanner(output)
	lines.Buffer(nil, 1<<20)
	ask := func(r request) (json.RawMessage, error) {
		if err := json.NewEncoder(input).Encode(r); err != nil {
			return nil, err
		}
		for lines.Scan() {
			var message struct {
				ID     *int            `json:"id"`
				Method string          `json:"method"`
				Result json.RawMessage `json:"result"`
				Error  *struct {
					Code int             `json:"code"`
					Data json.RawMessage `json:"data"`
				} `json:"error"`
			}
			// The server also sends notices and requests of its own, which
			// carry a method. Only the answer to this request matters.
			if json.Unmarshal(lines.Bytes(), &message) != nil || message.Method != "" || message.ID == nil || *message.ID != r.ID {
				continue
			}
			if message.Error != nil {
				// The server's own wording may quote the account, so only
				// its code and stated reason are passed on. Not every
				// refusal states one.
				var data struct {
					Reason string `json:"reason"`
				}
				// The reason is a nicety. Without one the code still says what happened.
				_ = json.Unmarshal(message.Error.Data, &data)
				return nil, fmt.Errorf("%s refused with code %d %s", r.Method, message.Error.Code, data.Reason)
			}
			return message.Result, nil
		}
		return nil, errors.Join(fmt.Errorf("%s was not answered", r.Method), lines.Err())
	}
	// Codex asks every client for a name and version. They only label Relay
	// in Codex's own records.
	client := map[string]any{"clientInfo": map[string]string{"name": "relay", "title": "Relay", "version": "0.1.0"}}
	if capabilities != nil {
		client["capabilities"] = capabilities
	}
	hello, err := ask(request{ID: 1, Method: "initialize", Params: client})
	if err != nil {
		return nil, err
	}
	if err := json.NewEncoder(input).Encode(request{Method: "initialized"}); err != nil {
		return nil, err
	}
	next := 1
	return hello, questions(func(method string, params any) (json.RawMessage, error) {
		next++
		return ask(request{ID: next, Method: method, Params: params})
	})
}

// ParseRateLimits reads the answer to account/rateLimits/read, taken at the
// given time. Codex reports each limit as up to two windows with the
// percentage used, how long the window is and when it resets.
//
// The limit Codex gives as its one-limit view is the account's general
// allowance. Any other limit in the answer is metered apart, for one model,
// and becomes a model group of its own. Only the first kind was seen live.
//
// Credits and spend caps in the answer are money, not an allowance, and are
// left out.
func ParseRateLimits(result []byte, read time.Time) ([]usage.Reading, error) {
	type window struct {
		Used    *int   `json:"usedPercent"`
		Minutes *int64 `json:"windowDurationMins"`
		Resets  *int64 `json:"resetsAt"`
	}
	type limit struct {
		ID        string  `json:"limitId"`
		Name      string  `json:"limitName"`
		Primary   *window `json:"primary"`
		Secondary *window `json:"secondary"`
	}
	var answer struct {
		Account string           `json:"accountId"`
		General *limit           `json:"rateLimits"`
		ByID    map[string]limit `json:"rateLimitsByLimitId"`
	}
	if err := json.Unmarshal(result, &answer); err != nil {
		return nil, fmt.Errorf("codex: malformed rate limits: %w", err)
	}
	if answer.General == nil {
		return nil, errors.New("codex: the answer holds no rate limits")
	}
	account := usage.LocalAccount
	if answer.Account != "" {
		// Relay only ever compares accounts, so it keeps a fingerprint and
		// Codex's own identifier never reaches the database or the window.
		sum := sha256.Sum256([]byte(answer.Account))
		account = hex.EncodeToString(sum[:6])
	}
	limits := []limit{*answer.General}
	if len(answer.ByID) > 0 {
		limits = nil
		for _, id := range slices.Sorted(maps.Keys(answer.ByID)) {
			l := answer.ByID[id]
			l.ID = id
			limits = append(limits, l)
		}
	}
	var out []usage.Reading
	for _, l := range limits {
		group := ""
		if l.ID != answer.General.ID {
			if group = l.Name; group == "" {
				group = l.ID
			}
		}
		for i, w := range []*window{l.Primary, l.Secondary} {
			name := []string{"primary", "secondary"}[i]
			if w == nil {
				continue
			}
			if w.Used == nil || *w.Used < 0 || *w.Used > 100 {
				return nil, fmt.Errorf("codex: the %s window of %q has no usable amount", name, l.ID)
			}
			r := usage.Reading{Provider: Provider, Account: account, Group: group, Key: name, Label: name,
				Left: float64(100 - *w.Used), Verified: true, Read: read}
			switch {
			case w.Minutes == nil:
			case *w.Minutes == 300:
				r.Key, r.Label = usage.FiveHour, "5 hours"
			case *w.Minutes == 10080:
				r.Key, r.Label = usage.Week, "Week"
			default:
				r.Key = strconv.FormatInt(*w.Minutes, 10) + "m"
				r.Label = strconv.FormatInt(*w.Minutes, 10) + " minutes"
			}
			if w.Resets != nil {
				r.Reset = time.Unix(*w.Resets, 0)
			}
			out = append(out, r)
		}
	}
	return out, nil
}
