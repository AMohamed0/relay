package integration

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPreferencesKeepCredentialsAndConsentSeparate(t *testing.T) {
	for _, name := range []string{"ANTHROPIC_API_KEY", "OPENAI_API_KEY", "GEMINI_API_KEY", "GH_TOKEN", "GITHUB_TOKEN"} {
		t.Setenv(name, "private-"+name)
	}
	dir := t.TempDir()
	p := Load(dir, func(string) (string, error) { t.Fatal("unexpected helper"); return "", nil })
	if p.Title(t.Context(), "opening message") != "" {
		t.Fatal("title enabled by default")
	}
	p.Summary(t.Context(), "goal", func() (string, error) { t.Fatal("diff read while disabled"); return "", nil })
	if mode, key := p.GitHub(); mode != "gh" || key != "" {
		t.Fatalf("default GitHub access %q, %q", mode, key)
	}
	c := Config{
		GitHubMode: "api", GitHubEnv: true, Provider: "openai", UseEnv: true,
		SoundMode: DefaultSoundMode, SoundInput: DefaultSoundInput, SoundDone: DefaultSoundDone, SoundVol: DefaultSoundVol,
		Dictation: DictationApple,
	}
	if err := p.Save(c); err != nil {
		t.Fatal(err)
	}
	p = Load(dir, nil)
	if mode, key := p.GitHub(); p.Current() != c || mode != "api" || key != "private-GH_TOKEN" {
		t.Fatal("explicit token source not restored")
	}
	t.Setenv("GH_TOKEN", "")
	if _, key := p.GitHub(); key != "private-GITHUB_TOKEN" {
		t.Fatal("second token source ignored")
	}
	data, err := os.ReadFile(p.path)
	if err != nil || strings.Contains(string(data), "private-") {
		t.Fatal("preferences should contain only choices", err)
	}
	c.Provider = "unknown"
	if p.Save(c) == nil {
		t.Fatal("invalid provider accepted")
	}
	if err := os.WriteFile(p.path, []byte(`{"autoTitle":true,`), 0600); err != nil {
		t.Fatal(err)
	}
	if got := Load(dir, nil).Current(); got.AutoTitle || got.SmartSummary || got.GitHubMode != "off" {
		t.Fatal("damaged preferences enabled network access")
	}
}

func TestSubscriptionHelpers(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", "private")
	t.Setenv("OPENAI_API_KEY", "private")
	t.Setenv("GEMINI_API_KEY", "private")
	t.Setenv("GH_TOKEN", "private")
	dir := t.TempDir()
	exe := filepath.Join(dir, "helper")
	script := `#!/bin/sh
set -eu
[ -z "${ANTHROPIC_API_KEY-}${OPENAI_API_KEY-}${GEMINI_API_KEY-}${GH_TOKEN-}" ]
[ "$PWD" -ef "$TMPDIR" ]
case "$*" in
  --print*--tools*--strict-mcp-config*--no-session-persistence|exec*--ephemeral*--sandbox\ read-only*--disable\ shell_tool*) ;;
  *) exit 1 ;;
esac
case "$*" in *private*) exit 1 ;; esac
case "$(cat)" in
  *private-opening*|*"Check the helper"*) echo "Improve Session Recovery" ;;
  *private-change*private-objective*) echo '{"decisions":"Keep sessions.","next":"Test restart."}' ;;
  *malformed*) echo "no" ;;
  *timeout*) exec sleep 60 ;;
  *huge*) head -c 18000 /dev/zero ;;
  *) exit 1 ;;
esac`
	if err := os.WriteFile(exe, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	for _, provider := range []string{"claude", "codex"} {
		p := Load(dir, func(name string) (string, error) {
			if name != provider {
				t.Fatal(name)
			}
			return exe, nil
		})
		c := Config{Provider: provider, GitHubMode: "off", AutoTitle: true}
		if err := p.Save(c); err != nil {
			t.Fatal(err)
		}
		if title := p.Title(t.Context(), "private-opening"); title != "Improve Session Recovery" {
			t.Fatalf("%s title %q", provider, title)
		}
		if title, err := p.CheckTitle(t.Context(), c); err != nil || title != "Improve Session Recovery" {
			t.Fatalf("check %s: %q, %v", provider, title, err)
		}
		p.Summary(t.Context(), "objective", func() (string, error) { t.Fatal("title enabled summaries"); return "", nil })
		c.AutoTitle, c.SmartSummary = false, true
		if err := p.Save(c); err != nil {
			t.Fatal(err)
		}
		decisions, next := p.Summary(t.Context(), "private-objective", func() (string, error) { return "private-change", nil })
		if decisions != "Keep sessions." || next != "Test restart." || p.Title(t.Context(), "private-opening") != "" {
			t.Fatalf("independent toggles failed for %s", provider)
		}
		if d, n := p.Summary(t.Context(), "malformed", func() (string, error) { return "edit", nil }); d != "" || n != "" {
			t.Fatal("invalid summary accepted")
		}
		if _, err := p.cli(t.Context(), provider, "huge"); err == nil {
			t.Fatal("unbounded output")
		}
		ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
		if out, err := p.cli(ctx, provider, "timeout"); err == nil || out != "" || ctx.Err() == nil {
			t.Error("missed timeout")
		}
		cancel()
	}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestDirectRequests(t *testing.T) {
	original := http.DefaultTransport
	defer func() { http.DefaultTransport = original }()
	for _, test := range []struct{ provider, url, header, value, response string }{
		{"anthropic", anthropicURL, "x-api-key", "private", `{"stop_reason":"end_turn","content":[{"type":"thinking","thinking":""},{"type":"text","text":"Keep Sessions Alive"}]}`},
		{"gemini", geminiURL, "x-goog-api-key", "private", `{"candidates":[{"content":{"parts":[{"text":"hidden","thought":true},{"text":"Keep Sessions Alive"}]}}]}`},
		{"openai", openAIURL, "Authorization", "Bearer private", `{"choices":[{"message":{"content":"Keep Sessions Alive"}}]}`},
	} {
		t.Setenv(envKeys[test.provider], "private")
		calls := 0
		http.DefaultTransport = roundTrip(func(r *http.Request) (*http.Response, error) {
			calls++
			data, err := io.ReadAll(r.Body)
			if err != nil || r.Method != "POST" || r.URL.String() != test.url || r.Header.Get(test.header) != test.value || !json.Valid(data) || !strings.Contains(string(data), "opening") || strings.Contains(string(data), "private") {
				t.Fatal("invalid request for", test.provider)
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(test.response))}, nil
		})
		p := Load(t.TempDir(), nil)
		c := Config{Provider: test.provider, UseEnv: true, GitHubMode: "off"}
		if err := p.Save(c); err != nil {
			t.Fatal(err)
		}
		if p.Title(t.Context(), "opening") != "" || calls != 0 {
			t.Fatal("used an available key before opt-in")
		}
		c.AutoTitle = true
		if err := p.Save(c); err != nil {
			t.Fatal(err)
		}
		if p.Title(t.Context(), "opening") != "Keep Sessions Alive" || calls != 1 {
			t.Fatal("missing direct request", test.provider)
		}
	}
	calls := 0
	http.DefaultTransport = roundTrip(func(r *http.Request) (*http.Response, error) {
		calls++
		return &http.Response{StatusCode: 307, Header: http.Header{"Location": {"https://example.invalid/"}}, Body: io.NopCloser(strings.NewReader("private"))}, nil
	})
	for _, endpoint := range []string{GitHubURL, "https://example.invalid/"} {
		if err := Post(t.Context(), endpoint, nil, struct{}{}, nil); err == nil || strings.Contains(err.Error(), "private") {
			t.Fatal("accepted redirect or leaked error body")
		}
	}
	if calls != 1 {
		t.Fatal("unexpected destination")
	}
}

func TestCheckTitleSaysWhenNoHelperIsOn(t *testing.T) {
	p := Load(t.TempDir(), func(string) (string, error) { t.Fatal("unexpected helper"); return "", nil })
	off := Config{Provider: "claude", GitHubMode: "gh"}
	if _, err := p.CheckTitle(t.Context(), off); err == nil || strings.Contains(err.Error(), "private") {
		t.Fatalf("no helper on: %v", err)
	}
	if _, err := p.CheckTitle(t.Context(), Config{AutoTitle: true, Provider: "unknown", GitHubMode: "gh"}); err == nil {
		t.Fatal("checked a helper Relay does not know")
	}
}

func TestGetOnlyReadsTheReleaseFeed(t *testing.T) {
	original := http.DefaultTransport
	defer func() { http.DefaultTransport = original }()
	calls := 0
	http.DefaultTransport = roundTrip(func(r *http.Request) (*http.Response, error) {
		calls++
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"tag_name":"v1.2.3"}`))}, nil
	})
	var release struct {
		TagName string `json:"tag_name"`
	}
	if err := Get(t.Context(), "https://example.invalid/", nil, &release); err == nil || calls != 0 {
		t.Fatal("reached an unlisted endpoint")
	}
	if err := Get(t.Context(), ReleaseURL, map[string]string{"Accept": "application/json"}, &release); err != nil || release.TagName != "v1.2.3" || calls != 1 {
		t.Fatalf("release feed: %+v, %v", release, err)
	}
}
