# Relay

**One workspace. Multiple agents.**

Relay is a macOS app that runs Claude Code, Codex and Antigravity sessions side by side in your folders. Sessions keep running when you close the window, using the tools you already have installed and signed in to. Relay never answers their permission prompts for you.

> Relay is in development. Install an Apple Silicon release or build it on your Mac.

![The Relay workspace: sessions in the sidebar, a provider's own screen in the middle, and the inspector with changes, checkpoint, delegations and allowance on the right](docs/images/workspace.png)

## Requirements

| Need | Requirement |
|---|---|
| Operating system | macOS 13 or later on Apple Silicon |
| Session runtime | [Herdr Core](https://github.com/herdrdev/herdr-core) 0.1.23 or later (`herdr-core` or `hc`) |
| Providers | At least one of Claude Code (`claude`), Codex (`codex`) or the Antigravity CLI (`agy`), installed and signed in |
| To build from source | Go 1.27.5 or later, Node 26 and the Wails 3.1 CLI (`go install github.com/wailsapp/wails/v3/cmd/wails3@v3.1.0`) |

## Quick start

### Install a release

Install Herdr Core and sign in to a provider first. The [installer](scripts/install.sh) downloads the latest [release](https://github.com/AMohamed0/relay/releases/latest), checks the ZIP against the release's SHA-256 checksum and installs `/Applications/Relay.app`.

```sh
curl -fsSL https://raw.githubusercontent.com/AMohamed0/relay/main/scripts/install.sh | sh
```

To pin a release or install just for your account, set the variables on `sh`. Both `0.2.0` and `v0.2.0` work as version pins. Running the installer again keeps a verified copy of the same version.

```sh
curl -fsSL https://raw.githubusercontent.com/AMohamed0/relay/main/scripts/install.sh | RELAY_VERSION=v0.2.0 RELAY_INSTALL_DIR="$HOME/Applications" sh
```

The app is signed ad hoc and has no Apple notarization. The checksum verifies the download against the file published alongside it. For source-only releases such as `v0.1.0`, build locally.

### Build from source

`make app` builds and ad-hoc signs `bin/Relay.app` for your Mac.

```sh
make app   # build bin/Relay.app
make run   # build and open it
```

Run `make` on its own to list every target.

### First run

1. Click **New workspace** and open an existing folder, or create one.
2. Pick a provider, type what it should work on and press Return.
3. Answer the provider's own prompts, such as folder trust, in its screen. Relay never does.

## What Relay does

| Area | Behaviour |
|---|---|
| **Workspaces** | Open an existing folder in place or create a new one. Removing it from Relay never touches disk. |
| **Live sessions** | Type in the provider's screen or the box below. Providers stay alive in Herdr Core after you quit; exited sessions resume the same conversation. |
| **Git changes** | Inspector lists files changed since the last commit with diffs. Writing workers stay in their own worktree, separate from this list. |
| **Pull requests** | The inspector shows the active branch's open GitHub PR, review decision and CI checks. Expand the counts for individual results or open the PR on GitHub. |
| **Session helpers** | In Settings, turn on **Auto-title sessions** or **Smart checkpoint summaries** separately. Both start off. Review auto-summarized decisions and next steps before handing off. |
| **Crash reports** | After a crash, inspect the local report on the next launch, dismiss it or open a pre-filled GitHub issue in your browser. |
| **Usage limits** | Reads each provider's subscription limits, finds the limit in charge, and shows it in the inspector and Usage page. |
| **Autopilot** | Off by default per workspace. Routes delegations, hands off on low allowance, reviews features and logs every step. |

### Session states

Every session shows one state. It comes from the provider's own reports, never from reading its screen.

| When | States | Meaning |
|---|---|---|
| **Running** | Starting, Ready, Working, Complete | The provider is starting up, waiting for a message, in a turn, or has finished one. A worker shows **Delegated** while it works. |
| **Waiting on you** | Needs approval, Needs input | The provider asked before running something, or asked you a question. Answer in its screen. |
| **Set aside** | Parked | Its work was handed to another session. It comes back with a return. |
| **Ended** | Exited, Stopped, Error | The program quit, ended unexpectedly, or reported an error. Resume or restart it. |

The diagram of how a session moves between them is in [docs/how-it-works.md](docs/how-it-works.md#session-states).

### Delegation and Inbox

Only one level of delegation is allowed: a worker cannot delegate further.

```mermaid
---
config:
  look: handDrawn
---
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

Worker permissions, handoff and return, and Autopilot's routing lists are in [docs/how-it-works.md](docs/how-it-works.md).

## What Relay will not do

| Area | Relay does | Relay never does |
|---|---|---|
| **Permission prompts** | Allows one command ahead of time, and only in Claude Code sessions it starts: Relay's own `relay task` (which also covers `relay task delegate`), so a worker can report | Answer, bypass or auto-approve a provider's permission prompt |
| **Provider modes** | Launches with a bounded mode (`manual`, `acceptEdits`, `plan`, `auto` for Claude Code; `read-only` or `workspace-write` + `--ask-for-approval on-request` for Codex; `plan`, `accept-edits`, `auto` for Antigravity) | Start a provider in a mode that removes its own checks, or start a read-only delegation in an editing mode |
| **Typing to sessions** | Types only a session's first message, a handoff or return, and a review's findings, and only while the provider reports itself at rest | Type an answer into a provider's prompt (prompts a provider does not report, like Codex's folder trust, are ones Relay cannot see) |
| **Git** | Runs Git read-only to inspect changes, and `git worktree add` to make a worktree and branch for a writing worker | Merge, push or delete |
| **GitHub** | Looks up the repository and branch on GitHub.com using a signed-in `gh` by default. Settings lets you turn this off or use the GitHub API with a token from Keychain or, by explicit choice, `GH_TOKEN` or `GITHUB_TOKEN`. | Push changes or modify PRs, reviews or checks |
| **Helper calls** | With your opt-in, sends the opening message for a title or the objective and up to 16 KB of tracked changes for a checkpoint summary to your chosen provider. Calls can use subscription quota or API credit. | Enable helpers just because a key exists, or pass keys from Settings to agent sessions |
| **Crash privacy** | Keeps crash time, type, build and Relay source locations under `crashes/`. Opening an issue sends the scrubbed report to GitHub in the link. You decide whether to submit it. | Upload reports automatically or include prompts, code, tokens, environment values or home paths in a report |
| **Provider settings** | Leaves your settings files alone; writes to Antigravity's `~/.gemini/config/hooks.json` only when you click the button that says so | Change your provider settings without asking |

Helpers can use a signed-in Claude Code or Codex CLI, or call Anthropic, OpenAI or Gemini directly. Only the handoff preview requests summaries. Autopilot leaves generated summaries out. Keys you enter go to macOS Keychain. For direct calls you can explicitly choose `ANTHROPIC_API_KEY`, `OPENAI_API_KEY` or `GEMINI_API_KEY` from Relay's environment instead. If a call fails, Relay keeps the original title or assembles the usual Git-based checkpoint.

## What Relay is not

> [!IMPORTANT]
> **Relay is not a sandbox.** Read this before pointing it at work you do not trust.

| Boundary | Reality |
|---|---|
| **Sessions run as you** | Every program Relay starts runs under your macOS account with whatever its provider's mode allows. A worker in an editing mode can delete files in its worktree and run Git if its provider lets it. Relay's rules govern Relay, not the provider. |
| **Sessions can reach Relay** | Sessions receive Relay's database and socket paths so they can report. Relay checks that a report comes from the worker it is about, but nothing stops a process running as you from going around that. Do not treat sessions as isolated from each other. |
| **Opening a folder runs Git** | Read-only checks switch off `core.fsmonitor`, hooks (`core.hooksPath=/dev/null`), external diff tools and text converters. A repository's clean filter can still run, and making a worktree for a writing worker runs the folder's checkout hook. Open only folders you trust. |
| **Cross-session text** | Review findings are typed into the implementing session, and handoffs carry checkpoint text. Treat cross-session text like any other text a model reads. |

## Development

```sh
make check    # gofmt, go vet, TypeScript check and browser preview build
make test     # Go tests under the race detector
make window   # drives the real window, hidden, using stand-in providers
```

[CONTRIBUTING.md](CONTRIBUTING.md) has the rest, including the opt-in proofs that run the real providers.

## How it is put together

```mermaid
---
config:
  look: handDrawn
---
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

The folder map is in [docs/how-it-works.md](docs/how-it-works.md#where-things-are).

## Help and contributing

- **Bugs and questions:** open an [issue](https://github.com/AMohamed0/relay/issues).
- **Security:** report privately, as [SECURITY.md](SECURITY.md) says.
- **Changes:** see [CONTRIBUTING.md](CONTRIBUTING.md).

## Licence

MIT. See [LICENSE](LICENSE).
