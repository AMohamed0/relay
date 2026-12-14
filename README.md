# Relay

One workspace. Multiple agents.

Relay is a Mac app that runs Claude Code, Codex and Antigravity sessions side by side in the folders you work in. Sessions keep running when you close the window, and you come back to the same ones. Relay uses the tools you already have installed and signed in to. It never answers their permission prompts for you.

![The Relay workspace: sessions in the sidebar, a provider's own screen in the middle, and the inspector with changes, checkpoint, delegations and allowance on the right](docs/images/workspace.png)

## What it does

- **Workspaces.** Open an existing folder in place or create a new one. Each holds its own sessions. Removing one from Relay never touches its folder.
- **Sessions.** Start a session with a provider and a first message. The provider's own screen is shown live, and you type into it or send a message from the box below.
- **Status at a glance.** Every session shows whether it is working, done, waiting for an approval, parked or stopped. The state comes from the provider's own report, never from reading its screen.
- **Leave and come back.** Quit the app and the programs keep running. Open it again and they are where you left them. A program that ended can be resumed in the same conversation.
- **Changes.** The inspector lists the files that differ from the last commit and shows each diff. A worker that writes does so in a worktree of its own, and its changes are not in that list.
- **Delegation and the Inbox.** A session hands a task to a worker session, from the Delegate button or with `relay task delegate`. The worker reports back once, into the Inbox. A session that asks to delegate by itself waits there for your yes. A Claude Code worker that writes reports without stopping to ask: the settings Relay passes to the Claude Code sessions it starts allow one command, Relay's own `relay task`, which also covers `relay task delegate`. A Claude Code worker that only reads runs in plan mode and may still stop at Claude Code's own plan prompt, and Codex and Antigravity workers ask as they always do. A delegation that only reads is never started in a mode that edits.
- **Usage limits.** Relay reads each provider's own limits, works out which one is in charge, and shows them in the inspector and on the Usage page.
- **Checkpoints and handoff.** When a provider runs low, hand the work to another one. You read the exact text that will be sent, tick the box that releases the first session, and the new session takes over in the same folder. The same steps bring the work back.
- **Autopilot.** Off until you switch it on for a workspace. Then Relay starts a session's delegations without asking, picks the model from fixed lists by kind of work and by what each provider has left, hands work on at the last 5% and brings it back once a fresh reading shows the limit has reset, has each finished feature that it routed reviewed by another model and sends the findings back, and writes down every step. A delegation that names its provider goes there as asked and is not reviewed. A limit kept for one group of models, or one with no reset time, is not watched: that return is yours to make. A model whose provider is not installed is passed over.

## Requirements

- macOS 13 or later on Apple Silicon
- [Herdr Core](https://github.com/herdrdev/herdr-core) 0.1.23 or later (`hc`), which keeps the sessions' terminals alive
- At least one of Claude Code, Codex or the Antigravity CLI, installed and signed in
- To build: Go 1.27, Node 26 and the Wails 3.1 command line tool (`go install github.com/wailsapp/wails/v3/cmd/wails3@v3.1.0`)

## Build and run

```sh
make app     # builds bin/Relay.app
make run     # builds it and opens it
```

`make` on its own lists every target.

Relay is published as source. There is no download: you build the app on your own Mac, and the build signs it for that Mac.

## Check your changes

```sh
make check   # formatting, vet and type checks
make test    # Go tests and the usage rule tests
make window  # drives the real window, hidden, from first launch to a finished session
```

The window tests use stand-in providers, so they cost nothing. A few proofs run the real tools with one small prompt each. They are skipped unless you name a folder the tool already trusts:

```sh
RELAY_PROOF_DIR=/path/claude/trusts go test ./cmd/relay/ -run ClaudeCode
RELAY_PROOF_AGY_DIR=/path/antigravity/trusts go test ./cmd/relay/ -run Antigravity
RELAY_PROOF_WAILS=1 RELAY_PROOF_DIR=/path/claude/trusts go test ./tests/appsmoke/ -run RealSession
```

To look at the window in a browser with demo data, run `make preview` and serve `frontend/dist-preview`.

## How it is put together

```mermaid
flowchart LR
    Window[React window] <-->|typed events and calls| App[Go app]
    App <--> Core[Relay's own Herdr Core]
    Core <--> Tools[Claude Code, Codex, Antigravity]
    Tools -->|hooks| Reporter[relay command]
    Reporter --> DB[(SQLite)]
    App <--> DB
    Reporter -.->|tells the app| App
```

| Folder | What is in it |
|---|---|
| `cmd/relay-desktop` | The app |
| `cmd/relay` | The small command the providers' hooks run, also used for `relay task`, `relay inbox` and `relay checkpoint` |
| `internal/app` | Puts the app together |
| `internal/desktop` | What the window may call, and the events it follows |
| `internal/session` | Starts, resumes and ends provider sessions |
| `internal/terminal` | The client for Herdr Core |
| `internal/providers` | One adapter per provider: how to launch it and how to read its reports |
| `internal/storage` | The SQLite database |
| `internal/task`, `internal/handoff` | Delegation, checkpoints and handoff |
| `internal/usage`, `internal/autopilot` | Usage limit rules, routing rules and what Autopilot does |
| `frontend` | The window |
| `tests` | End-to-end tests and the payloads captured from the real tools |

Relay keeps its data in `~/Library/Application Support/Relay`. Its Herdr Core is its own, apart from any you run yourself.

## What Relay will not do

- Answer, bypass or auto-approve a provider's own permission prompt. One command is allowed ahead of time, and only in Claude Code sessions Relay starts: Relay's own `relay task`, with which a worker reports
- Start a provider in a mode that removes its own checks
- Type an answer into a provider's prompt. What Relay types is a session's first message, a handoff or return, and a review's findings, and only while the provider reports that it is at rest. A prompt the provider does not report, as with Codex's folder trust, is one Relay cannot see
- Merge, push or delete. Relay runs Git to look, and to make a worktree and branch for a worker that writes
- Change your provider settings without asking. Antigravity's hooks file is touched only when you click the button that says so

## What Relay is not

Relay is not a sandbox. Read this before pointing it at work you do not trust.

- **Sessions run as you.** Every program Relay starts runs under your account with what its provider's mode allows. A worker in an editing mode can delete files in its worktree, and can run Git, if its provider lets it. Relay's rules are about what Relay itself does.
- **Sessions can reach Relay.** A session is given where Relay's database and sockets are, so that it can report. Relay checks that a report comes from the worker it is about, but nothing stops a program running as you from going around that. Do not treat one session as isolated from another.
- **Opening a folder looks at it with Git.** Relay switches off the file system monitor, hooks, external diff tools and text converters that a folder's own Git settings name. A clean filter the folder names for some of its files can still run, and making a worktree for a worker runs the folder's checkout hook. Open folders you trust, as you would with any Git tool.
- **One session's words reach another.** A review's findings are typed to the session that wrote the change, and a handoff carries a checkpoint's text. Treat them as you would any text a model reads.

## Status

Relay is in development. `HANDOFF.md` records what has been verified and what is still to build, and `Relay_Project_Plan.md` is the plan. The approved design walkthrough is in `docs/review`.

## Licence

MIT. See `LICENSE`.
