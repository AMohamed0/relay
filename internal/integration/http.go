package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"strconv"
	"time"
)

// HTTPStatusError reports a non-200 HTTP status with an optional numeric retry
// delay parsed from standard rate-limit headers. No error body or raw header
// text is ever exposed.
type HTTPStatusError struct {
	Status     int
	RetryAfter time.Duration
}

func (e *HTTPStatusError) Error() string {
	return "request declined"
}

func parseRetryAfter(h http.Header) time.Duration {
	if raw := h.Get("Retry-After"); raw != "" {
		if secs, err := strconv.Atoi(raw); err == nil && secs > 0 {
			return time.Duration(secs) * time.Second
		}
	}
	if h.Get("X-RateLimit-Remaining") == "0" {
		if raw := h.Get("X-RateLimit-Reset"); raw != "" {
			if epoch, err := strconv.ParseInt(raw, 10, 64); err == nil {
				if wait := time.Until(time.Unix(epoch, 0)); wait > 0 {
					return wait
				}
			}
		}
	}
	return 0
}

const (
	GitHubURL    = "https://api.github.com/graphql"
	anthropicURL = "https://api.anthropic.com/v1/messages"
	openAIURL    = "https://api.openai.com/v1/chat/completions"
	geminiURL    = "https://generativelanguage.googleapis.com/v1beta/models/gemini-3.5-flash-lite:generateContent"
	// ReleaseURL is the latest published release of Relay on GitHub.
	ReleaseURL = "https://api.github.com/repos/AMohamed0/relay/releases/latest"
)

// Post sends one bounded request to a fixed service. No redirects (including
// same-host redirects), error bodies, or header values reach the caller.
func Post(ctx context.Context, endpoint string, headers map[string]string, body, result any) error {
	switch endpoint {
	case GitHubURL, anthropicURL, openAIURL, geminiURL:
	default:
		return errors.New("unknown service")
	}
	payload, err := json.Marshal(body)
	if err != nil {
		return errors.New("invalid request")
	}
	return send(ctx, http.MethodPost, endpoint, headers, payload, result)
}

// Get reads one bounded response from a fixed service, with the same limits as Post.
func Get(ctx context.Context, endpoint string, headers map[string]string, result any) error {
	if endpoint != ReleaseURL {
		return errors.New("unknown service")
	}
	return send(ctx, http.MethodGet, endpoint, headers, nil, result)
}

func send(ctx context.Context, method, endpoint string, headers map[string]string, payload []byte, result any) error {
	var body io.Reader
	if payload != nil {
		body = bytes.NewReader(payload)
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, body)
	if err != nil {
		return errors.New("invalid request")
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for name, value := range headers {
		req.Header.Set(name, value)
	}
	client := http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	response, err := client.Do(req)
	if err != nil {
		return errors.New("service unavailable")
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return &HTTPStatusError{Status: response.StatusCode, RetryAfter: parseRetryAfter(response.Header)}
	}
	const limit = 1 << 20
	data, err := io.ReadAll(io.LimitReader(response.Body, limit+1))
	if err != nil || len(data) > limit || json.Unmarshal(data, result) != nil {
		return errors.New("invalid response")
	}
	return nil
}

// names are the helpers as people see them, for messages.
var names = map[string]string{
	"anthropic": "Anthropic", "openai": "OpenAI", "gemini": "Gemini",
	"claude": "Claude Code", "codex": "Codex",
}

// api asks a provider's API for one reply. Every failure says why in plain words.
func api(ctx context.Context, c Config, prompt string) (string, error) {
	env := envKeys[c.Provider]
	if env == "" {
		return "", errors.New("This helper is not set up")
	}
	var key string
	if c.UseEnv {
		key = os.Getenv(env)
		if key == "" {
			return "", errors.New("No " + names[c.Provider] + " key is set in this environment. Set " + env + " or use Keychain in Settings")
		}
	} else {
		key = readKey(c.Provider)
		if key == "" {
			return "", errors.New("No " + names[c.Provider] + " key is saved in Keychain. Save one in Settings first")
		}
	}
	messages := []map[string]string{{"role": "user", "content": prompt}}
	unusable := errors.New("The helper replied, but its reply could not be used")
	declined := errors.New(names[c.Provider] + " declined the request or timed out. Try again")
	switch c.Provider {
	case "anthropic":
		// Haiku 5.5 thinks by default, so a reply can open with thinking
		// blocks. Low effort keeps that short, and the answer is read by type.
		var reply struct {
			StopReason string `json:"stop_reason"`
			Content    []struct{ Type, Text string }
		}
		body := map[string]any{"model": "claude-haiku-5-5", "messages": messages, "max_tokens": 1024, "output_config": map[string]string{"effort": "low"}}
		if Post(ctx, anthropicURL, map[string]string{"x-api-key": key, "anthropic-version": "2023-06-01"}, body, &reply) != nil {
			return "", declined
		}
		if reply.StopReason == "end_turn" {
			for _, block := range reply.Content {
				if block.Type == "text" {
					return block.Text, nil
				}
			}
		}
		return "", unusable
	case "openai":
		var reply struct {
			Choices []struct{ Message struct{ Content string } }
		}
		body := map[string]any{"model": "gpt-6-luna", "messages": messages, "max_completion_tokens": 512, "reasoning_effort": "none", "store": false}
		if Post(ctx, openAIURL, map[string]string{"Authorization": "Bearer " + key}, body, &reply) != nil {
			return "", declined
		}
		if len(reply.Choices) > 0 {
			return reply.Choices[0].Message.Content, nil
		}
		return "", unusable
	case "gemini":
		var reply struct {
			Candidates []struct {
				Content struct {
					Parts []struct {
						Text    string
						Thought bool
					}
				}
			}
		}
		body := map[string]any{"contents": []any{map[string]any{"parts": []any{map[string]string{"text": prompt}}}}, "generationConfig": map[string]int{"maxOutputTokens": 1024}}
		if Post(ctx, geminiURL, map[string]string{"x-goog-api-key": key}, body, &reply) != nil {
			return "", declined
		}
		if len(reply.Candidates) > 0 {
			for _, part := range reply.Candidates[0].Content.Parts {
				if !part.Thought && part.Text != "" {
					return part.Text, nil
				}
			}
		}
		return "", unusable
	}
	return "", unusable
}
