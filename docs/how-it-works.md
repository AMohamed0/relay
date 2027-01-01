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

A review or security audit runs by itself in Claude Code and Codex, without asking you: the provider itself decides what it would otherwise ask.

| Provider | Review or security audit | May do without asking |
|---|---|---|
| **Claude Code** | `auto` mode, without its file editing tools, permission prompts, your other MCP servers, or `git commit` and `git push` | What auto mode clears, and reporting to Relay |
| **Codex** | `read-only`, with Codex's own reviewer deciding what it would ask | What that reviewer clears, and reporting to Relay |
| **Antigravity** | `plan`; asks as usual | None |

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

## A provider's own commands

A provider's structured connection carries the conversation, its approvals and its usage. Many commands are not on it: the provider keeps them in its terminal program. For those Relay runs that program with no window, against a terminal held in memory, and reads its screen as a list, switches, a field, tabs or text.

```mermaid
---
config:
  look: handDrawn
---
flowchart LR
    You["You pick /command"] --> Has{"On the structured<br/>connection?"}
    Has -- yes --> Direct["Relay asks the provider"]
    Has -- no --> Hidden["The provider's own program,<br/>out of sight"]
    Hidden --> Read["Its screen, read"]
    Read --> Panel["A panel over the message box"]
    Panel -- "your click" --> Hidden
    Hidden --> Line["What it said,<br/>in the conversation"]
```

Nothing in this knows a command by what it does. A screen that cannot be laid out is shown as text with its keys as buttons.

| Provider | How its hidden program joins | While it replies |
|---|---|---|
| **Codex** | On the same thread, through a private socket that lets in that one program. It cannot answer approvals, stop the turn or leave for another thread | Commands open at once |
| **Claude Code** | Settings and account commands run beside the conversation. The others take it over, and hand it back when they are done | Settings open at once, the others wait |
| **Antigravity** | Takes the conversation over, and hands it back in about two seconds. In a folder agy has not been told to trust it asks that first. It starts in the session's own mode, where agy's terminal by itself would go into Auto | Commands wait |

**When a provider's version changes**, the first session on it reads the command list again by typing `/` and moving down, never Enter. For Codex, Relay also compares what it asks of the app server with the protocol the new version publishes, and names what is gone. The result is kept for that version, so other starts do none of this. If the list cannot be read, the commands that need the hidden program are marked with the reason, and the conversation goes on as before.

A few names are still Relay's to know: the commands it has a form of its own for, such as `/resume` and `/model`, and which of Claude Code's are about settings and not the conversation. A new command that is not among them is taken to be about the conversation. A worker or a session under Autopilot has no hidden program, and keeps the commands of the structured connection.

## Review pages

A link in a conversation to an `.html` file, or to a page served on this Mac, opens beside the conversation when it is that session's own. Everything on such a page is treated as a stranger's.

**Which pages open.** A file must be in the session's folder or a temporary one and have changed since the session began, with links followed first. A served page must be plain HTTP on this Mac, and the program listening on its port, or one that started it, must have been started with the session's ID. Any other address opens in your browser, and so does a served page that loads its own scripts, styles or pictures, such as the app a session is building.

**What holds a page in.**

| Layer | What it stops | Where |
| --- | --- | --- |
| Sandboxed frame with an origin of its own | Reading Relay's window, its storage or its calls, opening windows, dialogs and downloads | `Review.tsx` |
| A policy placed before the page's own text | Loading or connecting to anything, including Relay's own address and files | `sealed.ts` |
| Relay's page allows its frames no address | The page going somewhere else, and taking what you typed along | `index.html` |
| Two WebKit features off for the window | Calls between browsers and early connections, which policies do not cover | `frames_darwin.go` |

The last layer needs macOS 13.3 or later.

**What a page can ask for.** Relay hears two things from it, and trusts neither. Relay ignores links from hidden pages. For a visible page, Relay shows the destination outside the page and waits for you to choose **Open link**. It opens in your browser unless it is another page of the session's. A served page can post only to its original scheme, host and port, including on redirects. Relay checks that the session still owns the server. For files and stopped servers, Relay shows the submission word for word below the page, and it goes to the session as a message when you click **Send answers**. That waits while the provider is asking something, and a message is never taken as the answer to an approval.

## Autopilot routing

Fixed lists of model families by kind of work. Each family takes the newest version its provider's tool lists, so Fable means Fable 5.2 today and the next Fable once Claude Code offers it. `--role` accepts `feature`, `quick`, `hard`, `review` or `security`.

| Kind | `--role` | Models (in order) | Notes |
|---|---|---|---|
| **Plan** | Main session only | Fable (Claude), Astra (Codex) | Splits goals into features; not delegable |
| **Hard** | `hard` | Fable (Claude), Astra (Codex) | Writes in worktree; stops in Inbox if it fails |
| **Feature** | `feature` | Neon (Antigravity), Opus (Claude), Sol (Codex) | Writes in worktree, against any `--criteria` rubric |
| **Quick** | `quick` | Haiku (Claude), Luna (Codex), Terra (Codex), Hydrogen (Antigravity) | Writes in worktree; medium thinking, never low |
| **Review** | `review` | Astra (Codex), Fable (Claude) | Read-only; never the model that wrote the change |
| **Security** | `security` | Fable (Claude), Astra (Codex), Neon (Antigravity) | Read-only OWASP audit; never the model that wrote the change |

### Autopilot selection, escalation and return rules

| Rule | Behaviour |
|---|---|
| **Selection** | Picks the first installed model with over 5% left on its governing limit. Unknown allowance is treated as having room; uninstalled providers are skipped. |
| **Session MCP tools** | Every session gets Relay's built-in session-scoped `relay mcp` server (`relay_delegate`, `relay_inbox`, and `relay_report` for workers) without touching user provider config files. |
| **Named `--provider`** | Runs on that provider as asked. |
| **Reviews and audits** | Sessions are told to start one only when you ask for it. Nothing is reviewed or audited by itself before a push: that is left to the project's own CI. Workers leave pushing to the session that delegated. |
| **Auto-return** | Completed worker reports deliver back to the session automatically once it is at rest. Reports from before Autopilot was switched on stay in the Inbox. |
| **Escalation** | Failed `quick` moves to `feature`. Failed `feature` moves to `hard` (once). Failure on `hard` stops in the Inbox. |
| **Auto-handoff & return** | Hands off at 5% left or less (at most 3 moves total, handoffs and returns together). A review or security audit stays with the model that began it. A session that asks before each edit, or only reads, hands on to one that does the same. Returns automatically only after a verified reading of the exhausted limit taken after reset, within 10 minutes, with over 10% left. Limits scoped to a model group (`Gemini Models`) or without a reset time return manually. |

## Where things are

| Path | Role |
|---|---|
| `cmd/relay-desktop`, `cmd/relay` | Desktop app entry point, and the command that hosts a session's provider and gives sessions `task`, `inbox` and `checkpoint` |
| `internal/app`, `internal/desktop` | Wiring, Wails services and typed window events |
| `internal/session`, `internal/terminal` | Session lifecycle, message delivery and Herdr Core JSON-RPC client |
| `internal/chat` | The conversation as the window draws it, and the host that runs a provider without its screen |
| `internal/screen`, `internal/backstage` | A provider's own program in a terminal held in memory, its screen as a page the window can draw, and the life of one command in it |
| `internal/providers` | Claude Code, Codex and Antigravity: how each is run without its screen, and its usage adapter |
| `internal/document` | Word, Excel, PowerPoint and older documents as Markdown, for attaching |
| `internal/storage` | Local SQLite store and migrations |
| `internal/workspace`, `internal/repo` | Workspace folders and read-only Git status/diff reader |
| `internal/task`, `internal/handoff` | Delegation, worktrees, checkpoints and handoffs |
| `internal/usage`, `internal/autopilot` | Allowance rules, fixed routing lists and Autopilot engine |
| `frontend`, `tests` | React + TypeScript UI, the chat view, browser preview and end-to-end tests |
