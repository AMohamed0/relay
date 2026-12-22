// Package mcpserver implements Relay's session-scoped stdio MCP server
// ("relay mcp"). Mounted into Claude Code, Codex, and Antigravity sessions
// without editing user config files, it gives main sessions typed tools to
// delegate work, request cross-harness reviews or security audits, and read
// inbox reports, while restricting worker sessions to reporting their verdict.
package mcpserver

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
)

const defaultProtocolVersion = "2025-03-26"

// DelegateArgs are the inputs to relay_delegate.
type DelegateArgs struct {
	Role     string `json:"role,omitempty"`
	Provider string `json:"provider,omitempty"`
	Task     string `json:"task"`
	Criteria string `json:"criteria,omitempty"`
	Title    string `json:"title,omitempty"`
	Write    bool   `json:"write,omitempty"`
	Model    string `json:"model,omitempty"`
}

// InboxArgs are the inputs to relay_inbox.
type InboxArgs struct {
	MarkRead bool `json:"mark_read,omitempty"`
}

// ReportArgs are the inputs to relay_report.
type ReportArgs struct {
	Kind string `json:"kind"`
	Text string `json:"text"`
}

// Backend executes Relay actions on behalf of the session hosting this MCP server.
type Backend interface {
	Delegate(ctx context.Context, args DelegateArgs) (string, error)
	Inbox(ctx context.Context, args InboxArgs) (string, error)
	Report(ctx context.Context, args ReportArgs) (string, error)
	// BeforePush says whether the session may push now, or has to wait for
	// a check of its change that it started.
	BeforePush(ctx context.Context) (string, error)
}

// Server serves MCP JSON-RPC 2.0 requests over newline-delimited stdio.
type Server struct {
	// IsWorker restricts the exposed tools to relay_report, enforcing Relay's
	// single-level delegation boundary.
	IsWorker bool
	// Installed lists which peer harnesses are available on this Mac (e.g.
	// "claude", "codex", "antigravity") for the server instructions.
	Installed []string
	// Backend carries out tool calls.
	Backend Backend
}

// PolicyInstructions returns the concise cross-harness coordination policy
// shared across MCP initialize instructions and provider system/developer prompts.
func PolicyInstructions(isWorker bool, installed []string) string {
	if isWorker {
		return "You are a delegated Relay worker session. Do not delegate tasks further. Do not push or open a pull request: the session that delegated the task does that. " +
			"When finished, report once using the relay_report MCP tool (or the relay task CLI) with kind=\"complete\", \"findings\" (for reviews/security audits with issues), \"block\" (if you need an answer), or \"fail\"."
	}
	harnesses := "Claude Code, Codex, and Antigravity"
	if len(installed) > 0 {
		harnesses = strings.Join(installed, ", ")
	}
	return "You are running inside Relay with multi-agent coordination across installed harnesses (" + harnesses + "). " +
		"Use the relay_delegate MCP tool when work benefits from another harness or parallel execution: " +
		"role=\"feature\" or \"hard\" for independent implementation slices (always include concrete acceptance criteria in `criteria`), " +
		"role=\"quick\" for small self-contained tasks, " +
		"role=\"review\" for an independent cross-model code review, and " +
		"role=\"security\" for a focused cross-model security audit (auth, SQL, shell/exec, crypto, permissions, network, secrets). " +
		"You may also pass `provider` (claude, codex, antigravity) instead of `role` to target a specific harness directly. " +
		"Before you push to a remote or open a pull request, call relay_before_push and do what it says: Relay has a large or sensitive change checked by another model at that point, and only then, so do not ask for a review or an audit of your own work unless the user wants one. To push work a delegated session did, bring its branch into your own folder first, so that the check covers it. " +
		"To show the user a plan or a review page, write one self-contained HTML file (styles, scripts and pictures inside it) in a temporary folder and link its full path in your reply. It opens beside the conversation, and what it sends with fetch or a form comes back as the user's message, so it needs no server. " +
		"Do not delegate trivial single-file edits. Do not poll or wait for workers: Relay automatically delivers completed results and findings back to this session when you are at rest, and you can inspect unread reports anytime via relay_inbox."
}

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type toolSpec struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
}

type toolResult struct {
	Content []textContent `json:"content"`
	IsError bool          `json:"isError,omitempty"`
}

type textContent struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// Serve reads newline-delimited JSON-RPC requests from in and writes responses
// to out until EOF or context cancellation.
func (s *Server) Serve(ctx context.Context, in io.Reader, out io.Writer) error {
	scanner := bufio.NewScanner(in)
	// Allow up to 8 MiB tool payloads (matching Relay's CLI maxPayload).
	scanner.Buffer(make([]byte, 64*1024), 8<<20)
	enc := json.NewEncoder(out)
	for scanner.Scan() {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var req rpcRequest
		if err := json.Unmarshal([]byte(line), &req); err != nil {
			if writeErr := enc.Encode(rpcResponse{
				JSONRPC: "2.0",
				ID:      json.RawMessage("null"),
				Error:   &rpcError{Code: -32700, Message: "parse error: " + err.Error()},
			}); writeErr != nil {
				return writeErr
			}
			continue
		}
		// Notifications have no ID and receive no response.
		if len(req.ID) == 0 || string(req.ID) == "null" {
			continue
		}
		resp := s.handle(ctx, req)
		if err := enc.Encode(resp); err != nil {
			return err
		}
	}
	if err := scanner.Err(); err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	return nil
}

func (s *Server) handle(ctx context.Context, req rpcRequest) rpcResponse {
	resp := rpcResponse{JSONRPC: "2.0", ID: req.ID}
	switch req.Method {
	case "initialize":
		var params struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(req.Params, &params)
		version := params.ProtocolVersion
		if version == "" {
			version = defaultProtocolVersion
		}
		resp.Result = map[string]any{
			"protocolVersion": version,
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo":      map[string]any{"name": "relay", "version": "1.0.0"},
			"instructions":    PolicyInstructions(s.IsWorker, s.Installed),
		}
	case "ping":
		resp.Result = map[string]any{}
	case "tools/list":
		resp.Result = map[string]any{"tools": s.tools()}
	case "tools/call":
		var params struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &params); err != nil {
			resp.Error = &rpcError{Code: -32602, Message: "invalid params: " + err.Error()}
			return resp
		}
		resp.Result = s.callTool(ctx, params.Name, params.Arguments)
	default:
		resp.Error = &rpcError{Code: -32601, Message: fmt.Sprintf("method not found: %s", req.Method)}
	}
	return resp
}

func (s *Server) tools() []toolSpec {
	if s.IsWorker {
		return []toolSpec{
			{
				Name:        "relay_report",
				Description: "Report the outcome of this delegated task back to Relay once finished, blocked, or failed. Reviews and security audits use kind=\"findings\" when issues must be fixed and kind=\"complete\" only when clean.",
				InputSchema: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"kind": map[string]any{
							"type":        "string",
							"enum":        []string{"complete", "findings", "block", "fail"},
							"description": "Outcome type: complete (done/clean), findings (review/security issues to fix), block (needs answer), fail (cannot complete).",
						},
						"text": map[string]any{
							"type":        "string",
							"description": "Concise summary of the result, concrete findings, question, or failure reason.",
						},
					},
					"required": []string{"kind", "text"},
				},
			},
		}
	}
	return []toolSpec{
		{
			Name:        "relay_delegate",
			Description: "Delegate a task, code review, or security audit to another harness (Claude Code, Codex, or Antigravity) managed by Relay. Provide either `role` (recommended for Autopilot cross-model routing) or `provider` (to target a specific harness). Writing workers get their own Git worktree; review and security workers are read-only on a different model.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"role": map[string]any{
						"type":        "string",
						"enum":        []string{"feature", "quick", "hard", "review", "security"},
						"description": "Autopilot routing role. Mutually exclusive with provider.",
					},
					"provider": map[string]any{
						"type":        "string",
						"enum":        []string{"claude", "codex", "antigravity"},
						"description": "Specific harness to run. Mutually exclusive with role.",
					},
					"task": map[string]any{
						"type":        "string",
						"description": "Clear, self-contained task description including relevant files and context.",
					},
					"criteria": map[string]any{
						"type":        "string",
						"description": "Optional acceptance criteria / rubric checklist the worker must satisfy.",
					},
					"title": map[string]any{
						"type":        "string",
						"description": "Optional short title for the worker session.",
					},
					"write": map[string]any{
						"type":        "boolean",
						"description": "Only used with `provider`: true gives the worker its own Git worktree to edit files; false runs read-only.",
					},
					"model": map[string]any{
						"type":        "string",
						"description": "Optional model override when targeting an explicit `provider`.",
					},
				},
				"required": []string{"task"},
			},
		},
		{
			Name:        "relay_before_push",
			Description: "Call this before every push to a remote and before opening a pull request, once the work is finished. It answers either to go ahead, or that another model is checking the change first: then end your turn without pushing, and Relay sends you the outcome.",
			InputSchema: map[string]any{"type": "object", "properties": map[string]any{}},
		},
		{
			Name:        "relay_inbox",
			Description: "Read reports returned by tasks this session delegated. Relay also delivers completed reports automatically when this session is at rest.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"mark_read": map[string]any{
						"type":        "boolean",
						"description": "When true, mark unread items as read after returning them.",
					},
				},
			},
		},
	}
}

func (s *Server) callTool(ctx context.Context, name string, raw json.RawMessage) toolResult {
	if s.Backend == nil {
		return errResult("relay mcp backend is not configured")
	}
	if len(raw) == 0 {
		raw = json.RawMessage("{}")
	}
	switch name {
	case "relay_delegate":
		if s.IsWorker {
			return errResult("delegated worker sessions cannot delegate further")
		}
		var args DelegateArgs
		if err := json.Unmarshal(raw, &args); err != nil {
			return errResult("invalid arguments: " + err.Error())
		}
		out, err := s.Backend.Delegate(ctx, args)
		if err != nil {
			return errResult(err.Error())
		}
		return okResult(out)
	case "relay_before_push":
		if s.IsWorker {
			return errResult("leave pushing to the session that delegated this task")
		}
		out, err := s.Backend.BeforePush(ctx)
		if err != nil {
			return errResult(err.Error())
		}
		return okResult(out)
	case "relay_inbox":
		if s.IsWorker {
			return errResult("worker sessions do not have a delegation inbox")
		}
		var args InboxArgs
		if err := json.Unmarshal(raw, &args); err != nil {
			return errResult("invalid arguments: " + err.Error())
		}
		out, err := s.Backend.Inbox(ctx, args)
		if err != nil {
			return errResult(err.Error())
		}
		return okResult(out)
	case "relay_report":
		if !s.IsWorker {
			return errResult("this session was not started for a delegated task")
		}
		var args ReportArgs
		if err := json.Unmarshal(raw, &args); err != nil {
			return errResult("invalid arguments: " + err.Error())
		}
		out, err := s.Backend.Report(ctx, args)
		if err != nil {
			return errResult(err.Error())
		}
		return okResult(out)
	default:
		return errResult("unknown tool: " + name)
	}
}

func okResult(text string) toolResult {
	return toolResult{Content: []textContent{{Type: "text", Text: text}}}
}

func errResult(msg string) toolResult {
	return toolResult{Content: []textContent{{Type: "text", Text: msg}}, IsError: true}
}
