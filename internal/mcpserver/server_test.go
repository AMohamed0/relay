package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

type stubBackend struct {
	delegated DelegateArgs
	inbox     InboxArgs
	reported  ReportArgs
	pushes    int
	err       error
}

func (b *stubBackend) BeforePush(context.Context) (string, error) {
	b.pushes++
	return "Go ahead.", b.err
}

func (b *stubBackend) Delegate(_ context.Context, args DelegateArgs) (string, error) {
	b.delegated = args
	if b.err != nil {
		return "", b.err
	}
	return "Delegated task t-1 to Astra.", nil
}

func (b *stubBackend) Inbox(_ context.Context, args InboxArgs) (string, error) {
	b.inbox = args
	if b.err != nil {
		return "", b.err
	}
	return "No reports in the inbox.", nil
}

func (b *stubBackend) Report(_ context.Context, args ReportArgs) (string, error) {
	b.reported = args
	if b.err != nil {
		return "", b.err
	}
	return "Recorded findings.", nil
}

func roundTrip(t *testing.T, s *Server, requests ...string) []map[string]any {
	t.Helper()
	var out bytes.Buffer
	in := strings.NewReader(strings.Join(requests, "\n") + "\n")
	if err := s.Serve(context.Background(), in, &out); err != nil {
		t.Fatalf("Serve: %v", err)
	}
	var got []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		if line == "" {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatalf("invalid json %q: %v", line, err)
		}
		got = append(got, m)
	}
	return got
}

func TestMainSessionToolsAndInstructions(t *testing.T) {
	b := &stubBackend{}
	s := &Server{IsWorker: false, Installed: []string{"claude", "codex", "antigravity"}, Backend: b}
	resps := roundTrip(t, s,
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26"}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"relay_delegate","arguments":{"role":"security","task":"Audit auth middleware","criteria":"No bypasses"}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"relay_report","arguments":{"kind":"complete","text":"nope"}}}`,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"relay_before_push","arguments":{}}}`,
	)
	if len(resps) != 5 {
		t.Fatalf("responses = %d, want 5 (notifications ignored)", len(resps))
	}
	initResult := resps[0]["result"].(map[string]any)
	if said := initResult["instructions"].(string); !strings.Contains(said, "relay_delegate") || !strings.Contains(said, "call relay_before_push") {
		t.Fatalf("missing policy instructions: %v", initResult["instructions"])
	}
	tools := resps[1]["result"].(map[string]any)["tools"].([]any)
	if len(tools) != 3 {
		t.Fatalf("main tools = %d, want 3", len(tools))
	}
	if b.delegated.Role != "security" || b.delegated.Criteria != "No bypasses" {
		t.Fatalf("delegated = %+v", b.delegated)
	}
	reportRes := resps[3]["result"].(map[string]any)
	if reportRes["isError"] != true {
		t.Fatalf("main session should not be allowed to call relay_report: %v", reportRes)
	}
	if push := resps[4]["result"].(map[string]any); push["isError"] == true || b.pushes != 1 {
		t.Fatalf("asking before a push = %v, asked %d times", push, b.pushes)
	}
}

func TestWorkerSessionRestrictsDelegation(t *testing.T) {
	b := &stubBackend{}
	s := &Server{IsWorker: true, Backend: b}
	resps := roundTrip(t, s,
		`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"relay_delegate","arguments":{"role":"feature","task":"recurse"}}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"relay_report","arguments":{"kind":"findings","text":"SQL injection in login.go"}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"relay_before_push","arguments":{}}}`,
	)
	if resps[3]["result"].(map[string]any)["isError"] != true || b.pushes != 0 {
		t.Fatalf("a worker may not ask to push: %v", resps[3])
	}
	tools := resps[0]["result"].(map[string]any)["tools"].([]any)
	if len(tools) != 1 || tools[0].(map[string]any)["name"] != "relay_report" {
		t.Fatalf("worker tools = %+v, want only relay_report", tools)
	}
	if resps[1]["result"].(map[string]any)["isError"] != true {
		t.Fatalf("worker delegation should fail: %v", resps[1])
	}
	if b.reported.Kind != "findings" || !strings.Contains(b.reported.Text, "SQL injection") {
		t.Fatalf("reported = %+v", b.reported)
	}
}

func TestToolErrorsSurfaceAsIsError(t *testing.T) {
	b := &stubBackend{err: errors.New("Autopilot is off")}
	s := &Server{IsWorker: false, Backend: b}
	resps := roundTrip(t, s, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"relay_delegate","arguments":{"role":"review","task":"check diff"}}}`)
	res := resps[0]["result"].(map[string]any)
	if res["isError"] != true {
		t.Fatalf("expected isError=true, got %v", res)
	}
}
