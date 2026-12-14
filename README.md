# Relay

**One workspace. Multiple agents.**

Relay is a macOS app that runs Claude Code, Codex and Antigravity sessions side by side in the folders you work in. Sessions keep running when you close the window, using the tools you already have installed and signed in to. Relay never answers their permission prompts for you.

![The Relay workspace: sessions in the sidebar, a provider's own screen in the middle, and the inspector with changes, checkpoint, delegations and allowance on the right](docs/images/workspace.png)

## Requirements

| Need | Requirement |
|---|---|
| Operating system | macOS 13 or later on Apple Silicon |
| Session runtime | [Herdr Core](https://github.com/herdrdev/herdr-core) 0.1.23 or later (`herdr-core` or `hc`), which keeps session terminals alive. Its own documentation says how to install it |
| Providers | At least one of Claude Code (`claude`), Codex (`codex`) or the Antigravity CLI (`agy`), installed and signed in |
| Build tools | Go 1.27, Node 26 and the Wails 3.1 CLI (`go install github.com/wailsapp/wails/v3/cmd/wails3@v3.1.0`) |

## Quick start

Relay is published as source only. There are no prebuilt downloads: you build the app on your own Mac, and the build ad-hoc signs `bin/Relay.app` for that machine.

```sh
make app   # builds bin/Relay.app
make run   # builds and opens it
```

Run `make` on its own to list every target.

## What Relay does

- **Workspaces.** Open an existing folder in place or create a new one. Each workspace holds its own sessions. Removing one from Relay never touches the folder on disk.
- **Persistent sessions.** Start a session with a provider and an opening message, then type directly into its live screen or send messages from the box below. Quit the app and the providers keep running; reopen it to pick up where you left off, or resume an exited session in the same conversation.
- **Provider-reported status.** Every session shows whether it is working, done, waiting for approval, parked or stopped. State comes from each provider's own hooks and runtime status, never from scraping screen text.
- **Git changes.** The inspector lists files that differ from the last commit and shows each diff. Workers that write run in their own Git worktree, kept separate from the workspace change list.
- **Delegation and Inbox.** Delegate tasks from the **Delegate** button or with `relay task delegate`. Each worker reports back once into the Inbox; a session that asks to delegate on its own waits there for your approval. A read-only delegation is never started in an editing mode.
- **Usage limits.** Reads each provider's own subscription limits, determines which limit is in charge, and shows them in the inspector and on the Usage page.
- **Checkpoints and handoff.** When a provider runs low, hand the work to another one in the same folder. You read the exact handoff text and check the box that releases the first session before anything moves. The same flow brings the work back.
- **Autopilot (off by default).** Opt-in per workspace. Approves delegations automatically, routes work by role and remaining allowance, hands off at the last 5% and returns after a verified reset, has finished routed features reviewed by another model, and logs every step.

<details>
<summary>Delegation and worker permission details</summary>

- **Claude Code workers:** Relay passes a per-launch settings file that allows one command, Relay's own `relay task` (which also covers `relay task delegate`). A Claude Code worker that writes can therefore report its result without stopping to ask. A Claude Code worker that only reads runs in `plan` mode and may still stop at Claude Code's own plan prompt.
- **Codex and Antigravity workers:** Relay grants no extra allow rules; workers ask for permission as they normally do.
- **Write isolation:** A writing delegation requires a Git repository and runs in its own worktree and `relay/<task-id>` branch under Relay's support folder. Only one level of delegation is allowed (a worker cannot delegate further).

</details>

<details>
<summary>Autopilot routing, handoff and review details</summary>

- **Model routing:** Tasks delegated with `--role` (`feature`, `quick`, `hard` or `review`) pick the first model on a fixed list whose provider is installed and has more than 5% left on its governing limit. Models whose provider is not installed are skipped.
- **Named providers:** A delegation that explicitly names `--provider` goes to that provider as requested and is not automatically reviewed.
- **Automatic handoff and return:** Active sessions hand off at 5% or less remaining. One piece of work moves at most 3 times, handoffs and returns together. Work returns automatically only after a fresh verified reading shows the exhausted limit has reset and has more than 10% left. Limits scoped to a model group, or without a reset time, are not watched for automatic return - those returns stay manual.
- **Cross-model review and escalation:** Finished routed features are reviewed by a different model, and findings are sent back to the implementer. Work that cannot finish or fails review twice moves up one list (`quick` to `feature`, `feature` to `hard`, once), then stops in the Inbox for you.

</details>

## What Relay will not do

- **Answer, bypass or auto-approve a provider's permission prompt.** One command is allowed ahead of time, and only in Claude Code sessions Relay starts: Relay's own `relay task` command (which also covers `relay task delegate`), so a worker can report.
- **Start a provider in a mode that removes its own checks.** Every launch specifies a bounded mode (`manual`, `acceptEdits`, `plan` or `auto` for Claude Code; `read-only` or `workspace-write` with `--ask-for-approval on-request` for Codex; `plan`, `accept-edits` or `auto` for Antigravity).
- **Type an answer into a provider's prompt.** Relay only types a session's first message, a handoff or return, and a review's findings, and only while the provider reports that it is at rest. Prompts a provider does not report, such as Codex's folder trust prompt, are ones Relay cannot see.
- **Merge, push or delete.** Relay runs Git read-only to inspect changes, and runs `git worktree add` to create a worktree and branch for a worker that writes.
- **Change your provider settings without asking.** Antigravity's hooks file (`~/.gemini/config/hooks.json`) is touched only when you click the button that says so.

## What Relay is not

> [!IMPORTANT]
> **Relay is not a sandbox.** Read this before pointing it at work you do not trust.

- **Sessions run as you.** Every program Relay starts runs under your macOS account with whatever its provider's mode allows. A worker in an editing mode can delete files in its worktree and can run Git if its provider lets it. Relay's rules govern what Relay itself does, not what the provider can do.
- **Sessions can reach Relay.** A session is given the paths to Relay's database and sockets so it can report. Relay checks that a report comes from the worker it is about, but nothing stops a process running as you from going around that. Do not treat one session as isolated from another.
- **Opening a folder inspects it with Git.** Relay disables `core.fsmonitor`, hooks (`core.hooksPath=/dev/null`), external diff tools and text converters while reading status and diffs. A clean filter named by the repository can still run, and creating a worktree for a writing worker runs the folder's checkout hook. Open folders you trust, as you would with any Git tool.
- **One session's words reach another.** Review findings are typed into the session that wrote the change, and a handoff carries checkpoint text. Treat cross-session text like any other text a model reads.

## Check your changes

```sh
make check    # gofmt, go vet, TypeScript check and browser preview build
make test     # Go tests (-race) and frontend usage rule tests
make window   # drives the real window, hidden, using stand-in providers
```

To inspect the window in a browser with built-in preview fixtures, run `make preview` and serve `frontend/dist-preview`. Run `make clean` to remove generated build files.

<details>
<summary>Real-provider proofs (opt-in, uses your subscription)</summary>

`make window` uses stand-in providers and costs nothing. A few opt-in proofs send one small prompt each to a real provider and are skipped unless you point them at a folder the tool already trusts:

```sh
RELAY_PROOF_DIR=/path/claude/trusts go test ./cmd/relay/ -run ClaudeCode
RELAY_PROOF_AGY_DIR=/path/antigravity/trusts go test ./cmd/relay/ -run Antigravity
RELAY_PROOF_WAILS=1 RELAY_PROOF_DIR=/path/claude/trusts go test ./tests/appsmoke/ -run RealSession
```

There is also a real-worker delegation proof in `tests/delegation/` (`go test ./tests/delegation/ -run RealWorker`), gated by `RELAY_PROOF_DIR`, `RELAY_PROOF_CODEX_DIR` and `RELAY_PROOF_AGY_DIR`.

</details>

## How it is put together

```mermaid
flowchart LR
    Window[React window] <-->|typed events and calls| App[Go app]
    App <--> Core["Relay's own Herdr Core"]
    Core <--> Tools["Claude Code, Codex, Antigravity"]
    Tools -->|hooks| Reporter[relay command]
    Reporter --> DB[(SQLite)]
    App <--> DB
    Reporter -.->|notifies app| App
```

Relay keeps its SQLite database, settings files, worker worktrees and its own Herdr Core instance under `~/Library/Application Support/Relay`, separate from any Herdr Core you run yourself.

| Path | Role |
|---|---|
| `cmd/relay-desktop` | Desktop app entry point |
| `cmd/relay` | CLI invoked by provider hooks, Claude Code's status line, and `relay task` / `relay inbox` / `relay checkpoint` |
| `internal/app` | Wires the database, Herdr Core, services, Autopilot engine and Wails window |
| `internal/desktop` | Wails services exposed to the window and typed events emitted to it |
| `internal/session` | Starts, resumes, delivers messages to and ends provider sessions |
| `internal/terminal` | JSON-RPC client and runtime manager for Herdr Core |
| `internal/providers` | Adapters for Claude Code, Codex and Antigravity (launch args, hooks and usage readers) |
| `internal/storage` | Local SQLite store and migrations |
| `internal/workspace`, `internal/repo` | Workspace folder management and read-only Git status/diff reader |
| `internal/task`, `internal/handoff` | Delegation, worktrees, checkpoints and handoffs |
| `internal/usage`, `internal/autopilot` | Allowance rules, fixed routing lists and Autopilot engine |
| `frontend` | React + TypeScript UI, xterm.js terminal panes and browser preview |
| `tests` | End-to-end window tests, delegation proofs and captured provider fixtures |

## Status

Relay is in development.

## Licence

MIT. See [LICENSE](LICENSE).
