# Relay

**One workspace. Multiple agents.**

Relay is a macOS app that runs Claude Code, Codex and Antigravity sessions side by side in your folders. Sessions keep running when you close the window, using the tools you already have installed and signed in to. Relay never answers their permission prompts for you.

![The Relay workspace: sessions in the sidebar, a provider's own screen in the middle, and the inspector with changes, checkpoint, delegations and allowance on the right](docs/images/workspace.png)

## Requirements

| Need | Requirement |
|---|---|
| Operating system | macOS 13 or later on Apple Silicon |
| Session runtime | [Herdr Core](https://github.com/herdrdev/herdr-core) 0.1.23 or later (`herdr-core` or `hc`) |
| Providers | At least one of Claude Code (`claude`), Codex (`codex`) or the Antigravity CLI (`agy`), installed and signed in |
| Build tools | Go 1.27, Node 26 and the Wails 3.1 CLI (`go install github.com/wailsapp/wails/v3/cmd/wails3@v3.1.0`) |

## Quick start

Relay is published as source only. `make app` builds and ad-hoc signs `bin/Relay.app` for your Mac.

```sh
make app   # build bin/Relay.app
make run   # build and open it
```

Run `make` on its own to list every target.

## What Relay does

| Area | Behaviour |
|---|---|
| **Workspaces** | Open an existing folder in place or create a new one. Removing it from Relay never touches disk. |
| **Live sessions** | Type in the provider's screen or the box below. Providers stay alive in Herdr Core after you quit; exited sessions resume the same conversation. |
| **Git changes** | Inspector lists files changed since the last commit with diffs. Writing workers stay in their own worktree, separate from this list. |
| **Usage limits** | Reads each provider's subscription limits, finds the limit in charge, and shows it in the inspector and Usage page. |
| **Autopilot** | Off by default per workspace. Routes delegations, hands off on low allowance, reviews features and logs every step. |

### Session states

Status comes from each provider's hooks and runtime status, never from scraping screen text. Active worker sessions show as **Delegated** instead of **Working**.

```mermaid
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

### Delegation and Inbox

Only one level of delegation is allowed: a worker cannot delegate further.

```mermaid
flowchart LR
    Trigger["Delegate button or relay task delegate"] --> Gate{"From the Delegate button, or Autopilot on?"}
    Gate -->|No| Prop["Inbox proposal (waits for yes)"]
    Prop -->|Approve| Mode{"Writes files?"}
    Gate -->|Yes| Mode
    Mode -->|No| Read["Workspace folder (read/plan mode)"]
    Mode -->|"Yes (Git repo)"| Tree["Own worktree (relay/task branch)"]
    Read --> Rep["relay task complete / findings / block / fail"]
    Tree --> Rep
    Rep --> Inbox["Inbox (once per task)"]
```

<details>
<summary>Worker permissions by provider</summary>

| Provider | Read-only worker | Writing worker | Extra allow rules |
|---|---|---|---|
| **Claude Code** | `plan` mode (may stop at Claude Code's plan prompt) | `acceptEdits` in worktree | Allows `relay task` only (also covers `relay task delegate`), so writing workers report without asking |
| **Codex** | `read-only` | `workspace-write` in worktree | None; asks as usual |
| **Antigravity** | `plan` | `accept-edits` in worktree | None; asks as usual |

</details>

### Checkpoints, handoff and return

Under Autopilot, one piece of work moves at most 3 times, handoffs and returns together, before Relay stops and asks.

```mermaid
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

### Autopilot routing

Fixed lists by kind of work. `--role` accepts `feature`, `quick`, `hard` or `review`.

| Kind | `--role` | Models (in order) | Notes |
|---|---|---|---|
| **Plan** | Main session only | Fable (Claude), Astra (Codex) | Splits goals into features; not delegable |
| **Hard** | `hard` | Fable (Claude), Astra (Codex) | Writes in worktree; stops in Inbox if it fails |
| **Feature** | `feature` | Neon (Antigravity), Opus (Claude), Sol (Codex) | Writes in worktree; reviewed by another model |
| **Quick** | `quick` | Haiku (Claude), Luna (Codex), Terra (Codex), Hydrogen (Antigravity) | Writes in worktree; medium thinking, never low; not reviewed |
| **Review** | `review` | Astra (Codex), Fable (Claude) | Read-only; never the model that wrote the change |

<details>
<summary>Autopilot selection, escalation and return rules</summary>

| Rule | Behaviour |
|---|---|
| **Selection** | Picks the first installed model with over 5% left on its governing limit. Unknown allowance is treated as having room; uninstalled providers are skipped. |
| **Named `--provider`** | Runs on that provider as asked and is not automatically reviewed. |
| **Escalation** | Failed `quick` moves to `feature`. Failed `feature` or 2 failed reviews moves to `hard` (once). Failure on `hard` stops in the Inbox. |
| **Auto-handoff & return** | Hands off at 5% left or less (at most 3 moves total, handoffs and returns together). Returns automatically only after a verified reading of the exhausted limit taken after reset, within 10 minutes, with over 10% left. Limits scoped to a model group (`Gemini Models`) or without a reset time return manually. |

</details>

## What Relay will not do

| Area | Relay does | Relay never does |
|---|---|---|
| **Permission prompts** | Allows one command ahead of time, and only in Claude Code sessions it starts: Relay's own `relay task` (which also covers `relay task delegate`), so a worker can report | Answer, bypass or auto-approve a provider's permission prompt |
| **Provider modes** | Launches with a bounded mode (`manual`, `acceptEdits`, `plan`, `auto` for Claude Code; `read-only` or `workspace-write` + `--ask-for-approval on-request` for Codex; `plan`, `accept-edits`, `auto` for Antigravity) | Start a provider in a mode that removes its own checks, or start a read-only delegation in an editing mode |
| **Typing to sessions** | Types only a session's first message, a handoff or return, and a review's findings, and only while the provider reports itself at rest | Type an answer into a provider's prompt (prompts a provider does not report, like Codex's folder trust, are ones Relay cannot see) |
| **Git** | Runs Git read-only to inspect changes, and `git worktree add` to make a worktree and branch for a writing worker | Merge, push or delete |
| **Provider settings** | Leaves your settings files alone; writes to Antigravity's `~/.gemini/config/hooks.json` only when you click the button that says so | Change your provider settings without asking |

## What Relay is not

> [!IMPORTANT]
> **Relay is not a sandbox.** Read this before pointing it at work you do not trust.

| Boundary | Reality |
|---|---|
| **Sessions run as you** | Every program Relay starts runs under your macOS account with whatever its provider's mode allows. A worker in an editing mode can delete files in its worktree and run Git if its provider lets it. Relay's rules govern Relay, not the provider. |
| **Sessions can reach Relay** | Sessions receive Relay's database and socket paths so they can report. Relay checks that a report comes from the worker it is about, but nothing stops a process running as you from going around that. Do not treat sessions as isolated from each other. |
| **Opening a folder runs Git** | Read-only checks switch off `core.fsmonitor`, hooks (`core.hooksPath=/dev/null`), external diff tools and text converters. A repository's clean filter can still run, and making a worktree for a writing worker runs the folder's checkout hook. Open only folders you trust. |
| **Cross-session text** | Review findings are typed into the implementing session, and handoffs carry checkpoint text. Treat cross-session text like any other text a model reads. |

## Check your changes

```sh
make check    # gofmt, go vet, TypeScript check and browser preview build
make test     # Go tests (-race) and frontend usage rule tests
make window   # drives the real window, hidden, using stand-in providers
```

Run `make preview` and serve `frontend/dist-preview` to view the UI in a browser. Run `make clean` to remove generated build files.

<details>
<summary>Real-provider proofs (opt-in, uses your subscription)</summary>

`make window` uses stand-in providers and costs nothing. These proofs send one small prompt each to a real provider and are skipped unless you name a folder the tool already trusts:

```sh
RELAY_PROOF_DIR=/path/claude/trusts go test ./cmd/relay/ -run ClaudeCode
RELAY_PROOF_AGY_DIR=/path/antigravity/trusts go test ./cmd/relay/ -run Antigravity
RELAY_PROOF_WAILS=1 RELAY_PROOF_DIR=/path/claude/trusts go test ./tests/appsmoke/ -run RealSession
```

`tests/delegation/` also has a real-worker proof (`go test ./tests/delegation/ -run RealWorker`), gated by `RELAY_PROOF_DIR`, `RELAY_PROOF_CODEX_DIR` and `RELAY_PROOF_AGY_DIR`.

</details>

## How it is put together

```mermaid
flowchart LR
    Window["React window"] <-->|"typed events and calls"| App["Go app"]
    App <--> Core["Relay's own Herdr Core"]
    Core <--> Tools["Claude Code, Codex, Antigravity"]
    Tools -->|hooks| Reporter["relay command"]
    Reporter --> DB[(SQLite)]
    App <--> DB
    Reporter -.->|notifies app| App
```

Data, settings, worker worktrees and Relay's isolated Herdr Core live under `~/Library/Application Support/Relay`.

| Path | Role |
|---|---|
| `cmd/relay-desktop`, `cmd/relay` | Desktop app entry point and hook/statusline/task/inbox/checkpoint CLI |
| `internal/app`, `internal/desktop` | Wiring, Wails services and typed window events |
| `internal/session`, `internal/terminal` | Session lifecycle, message delivery and Herdr Core JSON-RPC client |
| `internal/providers` | Claude Code, Codex and Antigravity launch, hooks and usage adapters |
| `internal/storage` | Local SQLite store and migrations |
| `internal/workspace`, `internal/repo` | Workspace folders and read-only Git status/diff reader |
| `internal/task`, `internal/handoff` | Delegation, worktrees, checkpoints and handoffs |
| `internal/usage`, `internal/autopilot` | Allowance rules, fixed routing lists and Autopilot engine |
| `frontend`, `tests` | React + TypeScript UI, xterm.js panes, browser preview and end-to-end tests |

## Status

Relay is in development.

## Licence

MIT. See [LICENSE](LICENSE).
