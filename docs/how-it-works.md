# How Relay works

The detail behind the [README](../README.md): how a session moves between states, what a worker may do, how work moves between providers, and how Autopilot picks a model.

## Session states

How a session moves from one state to the next. The state comes from the provider's own reports, never from guessing at what it printed. A worker shows **Delegated** where another session shows **Working**.

```mermaid
---
config:
  look: handDrawn
---
stateDiagram-v2
    state "Needs approval" as Approval
    state "Needs input" as Input

    [*] --> Starting
    Starting --> Ready
    Ready --> Working: message
    Working --> Approval: permission prompt
    Working --> Input: question
    Approval --> Working: you answer
    Input --> Working: you answer
    Working --> Complete: turn ends
    Working --> Error: provider error
    Complete --> Working: next message
    Complete --> Parked: hand off
    Ready --> Parked: hand off
    Parked --> Ready: return
    Complete --> Exited: clean exit
    Working --> Stopped: crash or signal
    Exited --> Starting: resume
    Stopped --> Starting: resume or restart
```

## Worker permissions by provider

| Provider | Read-only worker | Writing worker | Extra allow rules |
|---|---|---|---|
| **Claude Code** | `plan` mode (may stop at Claude Code's plan prompt) | `acceptEdits` in worktree | Allows `relay task` only (also covers `relay task delegate`), so writing workers report without asking |
| **Codex** | `read-only` | `workspace-write` in worktree | None; asks as usual |
| **Antigravity** | `plan` | `accept-edits` in worktree | None; asks as usual |

## Checkpoints, handoff and return

Under Autopilot, one piece of work moves at most 3 times, handoffs and returns together, before Relay stops and asks.

```mermaid
---
config:
  look: handDrawn
---
sequenceDiagram
    participant A as Session A
    participant R as Relay
    participant B as Session B

    R->>R: Preview checkpoint and Git fingerprint
    Note over A,B: By hand, you read the exact text and tick release. Autopilot acts at 5% left or less.
    R->>A: Check at rest (idle, done or exited) and park
    R->>B: Start in same folder with checkpoint text
    Note over A,B: After reset (manual, or Autopilot with verified reading over 10% left)
    R->>B: Check at rest and park
    R->>A: Return with unseen checkpoints and Git state
```

## Autopilot routing

Fixed lists of model families by kind of work. Each family takes the newest version its provider's tool lists, so Fable means Fable 5.2 today and the next Fable once Claude Code offers it. `--role` accepts `feature`, `quick`, `hard`, `review` or `security`.

| Kind | `--role` | Models (in order) | Notes |
|---|---|---|---|
| **Plan** | Main session only | Fable (Claude), Astra (Codex) | Splits goals into features; not delegable |
| **Hard** | `hard` | Fable (Claude), Astra (Codex) | Writes in worktree; auto-reviewed; stops in Inbox if it fails |
| **Feature** | `feature` | Neon (Antigravity), Opus (Claude), Sol (Codex) | Writes in worktree; reviewed by another model against any `--criteria` rubric |
| **Quick** | `quick` | Haiku (Claude), Luna (Codex), Terra (Codex), Hydrogen (Antigravity) | Writes in worktree; medium thinking, never low; not reviewed |
| **Review** | `review` | Astra (Codex), Fable (Claude) | Read-only; never the model that wrote the change |
| **Security** | `security` | Fable (Claude), Astra (Codex), Neon (Antigravity) | Read-only OWASP audit; never the model that wrote the change |

### Autopilot selection, escalation and return rules

| Rule | Behaviour |
|---|---|
| **Selection** | Picks the first installed model with over 5% left on its governing limit. Unknown allowance is treated as having room; uninstalled providers are skipped. |
| **Session MCP tools** | Every session gets Relay's built-in session-scoped `relay mcp` server (`relay_delegate`, `relay_inbox`, and `relay_report` for workers) without touching user provider config files. |
| **Named `--provider`** | Runs on that provider as asked and is not automatically reviewed. |
| **Automatic gates** | Delegated `feature`/`hard` work is auto-reviewed (plus auto-security audited on sensitive diffs). Main-session edits trigger cross-model review (2+ code files or 25+ lines) and security audits (auth, SQL, shell/exec, crypto, permissions, network) when enabled in Autopilot. |
| **Auto-return** | Completed worker reports and review/security findings deliver back to the parent session automatically once it is at rest (capped at 2 fix rounds before stopping in Inbox). |
| **Escalation** | Failed `quick` moves to `feature`. Failed `feature` or 2 failed reviews moves to `hard` (once). Failure on `hard` stops in the Inbox. |
| **Auto-handoff & return** | Hands off at 5% left or less (at most 3 moves total, handoffs and returns together). Returns automatically only after a verified reading of the exhausted limit taken after reset, within 10 minutes, with over 10% left. Limits scoped to a model group (`Gemini Models`) or without a reset time return manually. |

## Where things are

| Path | Role |
|---|---|
| `cmd/relay-desktop`, `cmd/relay` | Desktop app entry point, and the command that hosts a session's provider and gives sessions `task`, `inbox` and `checkpoint` |
| `internal/app`, `internal/desktop` | Wiring, Wails services and typed window events |
| `internal/session`, `internal/terminal` | Session lifecycle, message delivery and Herdr Core JSON-RPC client |
| `internal/chat` | The conversation as the window draws it, and the host that runs a provider without its screen |
| `internal/providers` | Claude Code, Codex and Antigravity: how each is run without its screen, and its usage adapter |
| `internal/storage` | Local SQLite store and migrations |
| `internal/workspace`, `internal/repo` | Workspace folders and read-only Git status/diff reader |
| `internal/task`, `internal/handoff` | Delegation, worktrees, checkpoints and handoffs |
| `internal/usage`, `internal/autopilot` | Allowance rules, fixed routing lists and Autopilot engine |
| `frontend`, `tests` | React + TypeScript UI, the chat view, browser preview and end-to-end tests |
