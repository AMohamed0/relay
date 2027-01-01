# Relay

**One workspace. Multiple agents.**

Relay is a macOS app that runs Claude Code, Codex and Antigravity sessions side by side in your folders. It draws each conversation itself, in one chat, and sessions keep running when you close the window, using the tools you already have installed and signed in to. You choose the permission mode for each session.

> Relay is in development.

![Relay’s chat shows a code edit, test output and an inline approval request, with sessions on the left and pull request checks on the right](docs/images/workspace.png)

## Requirements

| Need | Requirement |
|---|---|
| Operating system | macOS 13 or later on Apple Silicon |
| Session runtime | [Herdr Core](https://github.com/herdrdev/herdr-core) 0.1.23 or later (`herdr-core` or `hc`) |
| Providers | At least one of Claude Code (`claude`), Codex (`codex`) or the Antigravity CLI (`agy`), installed and signed in |

## Quick start

### Install

```sh
curl -fsSL https://raw.githubusercontent.com/AMohamed0/relay/main/scripts/install.sh | sh
```

This installs the latest [release](https://github.com/AMohamed0/relay/releases/latest) to `/Applications/Relay.app`. The installer checks the download against the SHA-256 published with that same release, so it catches a damaged download but not a tampered release. To pin a version or install somewhere else:

```sh
curl -fsSL https://raw.githubusercontent.com/AMohamed0/relay/main/scripts/install.sh | RELAY_VERSION=0.2.0 RELAY_INSTALL_DIR="$HOME/Applications" sh
```

### Build from source

Needs Go 1.27.5 or later, Node 26 and the Wails 3.1 CLI (`go install github.com/wailsapp/wails/v3/cmd/wails3@v3.1.0`).

```sh
make app   # build and ad-hoc sign bin/Relay.app
make run   # build and open it
```

Run `make` on its own to list every target.

Live conversations accept connections from the app path that started them. If a build opened elsewhere finds live sessions from `/Applications/Relay.app` or `~/Applications/Relay.app`, choose **Install This Build** to replace that copy or **Open Installed** to keep it. Only install a build you trust. For a custom install location, replace the app there before reopening it.

### First run

1. Click **New workspace** and open an existing folder, or create one.
2. Say that you trust the folder, pick a provider, type what it should work on and press Return.
3. When the provider asks before it runs something, answer with the buttons in the conversation. Relay passes on what you click, and answers by itself only in a mode you confirmed for that.

### Keyboard shortcuts

| Shortcut | Action |
|---|---|
| ⌘N / ⇧⌘N | New session / new workspace |
| ⌘K | Search sessions |
| ⌘, | Settings |
| ⌘I | Show or hide the inspector |
| ⇧⌘F | Focus view on or off |
| ⌘F | Find in the session |
| ⌘[ / ⌘] | Previous / next session |

In the message box, type `/` to pick a command: Relay's own, such as `/checkpoint` and `/handoff`, or the provider's, such as `/model`, `/review` and its skills. The list is the provider's own, read again whenever you install another version of it, so a command it adds is there without a new Relay. One that only its terminal has, such as `/config`, `/permissions` or Codex's `/persistent`, runs in the provider's real program out of sight, and Relay draws its screen as a panel over the message box. A provider's command runs only when you pick it there. A line that starts with `!` runs as a shell command of your own in the session's folder, as in the provider's terminal. Esc twice in an empty box, or `/rewind`, goes back to before one of your messages, with what to restore offered as the provider offers it. `/fork` carries the conversation on as a copy in a new session. `/resume` lists the conversations the provider itself keeps for the folder, including the ones you had in its terminal, and carries one on in a new session. Up and Down recall what you sent before, and Ctrl+R searches it: the history is the provider's own, so what you typed in its terminal is there, and what you send from Relay is there for its terminal. Type `@` to mention a file or folder of the workspace, and paste or drop files of any kind to send them along. Pictures, PDFs and text go inside the message, a file of the workspace by its path, and of any other file Relay keeps a copy for the agent to open. The box takes each provider's own keys: Esc or Ctrl+C stops the turn, and `?` in an empty box lists the rest. While Codex works, Return sends a message into the running turn and Tab queues it behind the turn. For Antigravity, Option+M sends into the running turn.

### Uninstall

If an earlier version of Relay connected Antigravity, select it on the New session screen and click Disconnect first, since its hook points into the app. Then delete `/Applications/Relay.app`. Relay's data stays in `~/Library/Application Support/Relay`, and any saved keys stay in your Keychain under `com.amohamed0.relay`. Remove the keys in Settings before you delete the app if you want them gone.

## What Relay does

| Area | Behaviour |
|---|---|
| **Workspaces** | Open an existing folder in place or create a new one. Removing it from Relay never touches disk. |
| **Live sessions** | Relay draws each conversation itself: messages, tool steps with their output, the provider's thinking, approvals and questions. The provider's own screen is never shown. Providers stay alive in Herdr Core after you quit; exited sessions resume the same conversation. |
| **Home** | Lists every session on one line, the ones waiting on you first, with what to do next: allow or deny a short command, read a longer one in full, answer a question, resume or open. Finished helpers fold under the session that started them. After five minutes away, what changed is marked new. |
| **Focus view** | Gives the window to one conversation. The sidebar becomes a strip of icons with each session's state, and the inspector becomes one line at the top: changed files, pull request and allowance. |
| **Review pages** | Opens a page a session made, such as a plan with choices, beside its conversation. Your answers go back to the page's own server, or to the session as a message you see first. The page is sealed off: no network, no files and no way to answer an approval. [How](docs/how-it-works.md#review-pages) |
| **Goal checks** | When you type `/goal`, you can ask another tool to check the result once. It uses that tool’s allowance. If it finds gaps, Relay sends its report back for one more turn. |
| **Git changes** | Inspector lists files changed since the last commit with diffs, in a list you can fold away, and opens a session's folder or one file in VS Code. A session in its own folder shows how far it is behind main, and Update from main asks its agent to merge main in. When two sessions change the same file, both say so, and you can ask either to compare its work with the other’s. Writing workers stay in their own worktree, separate from this list. |
| **Pull requests** | Inspector shows the branch's open GitHub PR with its review decision, mergeable state and CI checks. On by default; switch it off in Settings. |
| **Updates** | Settings and the Relay menu check GitHub for a newer release when you ask. Nothing is checked in the background. |
| **Session helpers** | Optional and off by default: auto-title sessions and draft checkpoint summaries, using a provider you pick in Settings. |
| **Crash reports** | After a crash, the next launch offers the local report to read, dismiss or open as a pre-filled GitHub issue. |
| **Models** | Each tool's own list of models and versions, read from the tool when Relay opens, whenever a session starts and when a new version of the tool is installed, so a new release shows up without an update to Relay. Picking a version starts that exact version. |
| **Tokens and cost** | Session shows total tokens and API cost. Claude Code reports cost directly. For supported Codex and Antigravity models, ≈ marks a standard text rate estimate with cache reads discounted. Older counts without cache details show a range at the selected model’s rates. Actual subscription usage, special tiers, cache writes and long contexts may differ. Hover the context meter in the message box to see how much of the context window is used and what fills it. The Usage page lists the week's sessions, costliest first. |
| **Search** | Finds sessions by title, workspace, provider or what was said in them. Claude Code's and Codex's conversations are read where those tools keep them, and Antigravity's closing messages from Relay's record. Nothing more is stored. |
| **Compare models** | Gives one task to two models side by side, in any project. In a Git project each works in a folder of its own from the same commit of main. In any other folder each works in a private copy, and the changes you keep are put into your project. Once both finish, Relay asks whether a model that wrote neither should compare the two. You pick it or skip the review. It gets both answers and both changes as A and B, without the models’ names, and says how they differ and which it would keep. You keep one: it carries on as a normal session, and the other ends and its folder is removed. |
| **Pin and archive** | Pins a session to the top of its workspace, or folds one that isn't running into Archived. Starting it again brings it back. |
| **Tool updates** | When a newer Claude Code, Codex or agy is installed, a session moves to it once it is at rest and you have left it, off screen and untouched for ten minutes, carries on its conversation in the mode and on the model you left it, and says so in it. Antigravity’s Skip permissions lasts only for the running session. A replacement session uses the underlying provider mode. Until then it shows that an update is ready. |
| **Themes and wallpaper** | Midnight, Graphite, Paper, Harbour and Clay, one made from your wallpaper, and your own from five colours. Imports Ghostty themes and iTerm2 colour presets, and exports yours as a file. Behind the window is Ridges, Relay's moving mountains, or a picture, GIF or video of yours, copied into Relay's own folder. It stops moving when the window is hidden, in Low Power Mode and with Reduce Motion. |
| **Usage limits** | Reads each provider's subscription limits, including ones kept for a single model such as Claude Code's weekly Fable limit, finds the limit in charge for the session's model, and shows it in the inspector and Usage page. |
| **Autopilot** | Off by default per workspace. Routes delegations, hands off on low allowance, and logs every step. |

### Session states

Every session shows one state. It comes from the provider's own reports, never from guessing at what it printed.

| When | States | Meaning |
|---|---|---|
| **Running** | Starting, Ready, Working, Complete | The provider is starting up, waiting for a message, working, or has finished. A session stays Working while a subagent or a background command it started still runs. A worker shows **Delegated** while it works. |
| **Waiting on you** | Needs approval, Needs input | The provider asked before running something, or asked you a question. Answer in the conversation. |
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
| **Permission prompts** | Passes your answer to the provider that asked. If you confirm Full Access during a Codex turn, that choice covers pending and later command, file and network requests in that turn. Relay stops applying it when you change permissions or the turn ends. An answer that has the provider stop asking about something is passed on as the provider offered it, and the provider keeps it in its own settings, after showing you where. Antigravity's always answers, which its protocol does not carry, are saved to its settings by Relay, as its terminal saves them. Allows only Relay's own scoped commands (`relay task` and session-scoped `relay mcp` tools) in Claude Code sessions it starts, so sessions can delegate and report, and in Codex a checker's report | Extend your confirmation to other threads, questions or connected tools, or let anything outside its own window answer a prompt |
| **Provider modes** | Offers each provider's own modes under the message box, in its own words, and changes a running session's mode when you pick one (Shift+Tab steps through the provider's cycle). Codex can switch reviewers for upcoming steps. When a different sandbox requires stopping a turn, Relay asks first. Send a message to continue in the same conversation. Claude Code applies confirmed mode changes live. Antigravity’s Skip permissions allows one-time tool requests and can be turned off even when selected at launch. Only you can select Bypass permissions, Full Access or Skip permissions after a warning | Put a session in a mode that skips its provider's checks by itself, remember such a mode for the next session, give one to a worker, a handoff or Autopilot, or start a read-only delegation in an editing mode. Claude Code's reviews and audits run in its auto mode without its editing tools, its permission prompts or your other MCP servers |
| **Provider's own screens** | Runs a command that only the provider's terminal has in the provider's real program, with no window, and shows what it asks and says. A key reaches it only because you clicked or pressed something in the panel, and only while its screen still offers that. For Claude Code and Antigravity a command about the conversation waits for the reply, and has the conversation to itself until it is done | Show or keep what that program prints as terminal output, answer what it asks at its start, let it answer an approval, or start it for a worker or Autopilot |
| **Messages to sessions** | Sends by itself only a session's first message, a handoff or return, completed worker reports, and the outcome of a requested goal check, and only while the provider reports itself at rest | Send a message as the answer to something a provider asked, or have a message run as a provider's command |
| **Review pages** | Opens an HTML page only when the session made or serves it on this Mac, and gives its answers to that server or, when you click Send answers, to the session | Let a page load anything, call Relay, send a message by itself or answer an approval |
| **Shell commands** | Runs a command you type after `!` in the message box, in the session's folder, as the provider's terminal does: through Codex's own request, and with your shell for Claude Code and Antigravity | Run a command anything else wrote: a message, a provider's reply, a handoff or Autopilot |
| **Folder trust** | Asks once for each workspace whether you trust its folder, before the first session there. A provider run without its screen never asks, and runs the folder's own hooks and tools | Start a session in a folder you have not said you trust |
| **Conversations** | Keeps a conversation in memory while its provider runs, and reads an earlier one back from the provider's own history. Stores only each turn's closing message, with the provider's report of the turn and the tokens and cost it says the turn used | Keep a transcript of its own |
| **Git** | Runs Git read-only to inspect changes, `git worktree add` to make a worktree and branch for a writing worker, and `git worktree remove` for a folder you remove or the side of a comparison you didn't keep. To compare models in a project without a Git commit, it makes a repository of its own under `~/Library/Application Support/Relay/copies`, readable only by your account, and deletes it with the last folder made from it. A session in its own folder starts from the latest main: Relay fetches only origin's main branch first, and uses the main it already has when origin can't be reached, saying so in the session. The same fetch runs when the window comes to the front, at most once a minute, to count how far each session is behind. If a linked PR may already include main, Relay can also fetch its exact commit to check whether the local folder can fast-forward | Merge, push or delete, or move your checkout or its branches |
| **GitHub** | Reads the branch's PR and checks through your signed-in `gh`, or a token you set in Settings. Can be switched off | Push, or change a PR, review or check |
| **Helper calls** | Only with a helper switched on: sends the opening message for a title, or the objective and tracked changes for a summary, to the provider you chose. Keys you enter are stored in macOS Keychain | Call a provider because a key exists, or pass your keys to sessions |
| **Voice dictation** | Only after you start it: your own Claude Code listens, which sends the sound to Anthropic, or Apple does if you choose it in Settings or Claude Code can't. It stops after a minute without new words | Keep the sound, send what it heard, or listen by itself |
| **Attached files** | Turns Word, Excel and PowerPoint files into Markdown, and keeps a copy of a file that doesn't fit inside a message, for the agent of that session to read, until 30 days after the session ends | Attach a file you didn't pick, paste or drop, or change the original |
| **Crash reports** | Keeps the time, build and Relay source locations of a crash on this Mac | Upload a report by itself, or record prompts, code, keys or paths |
| **Provider updates** | Runs each provider's program with `--version` when Relay opens, every ten minutes and when the window comes to the front. With a newer one installed, restarts a session at rest on it: no turn, question, queued message or background task, no running task for a worker, and off screen and unchanged for ten minutes | Install or update a provider's program, or stop a session that is busy or that you are using |
| **Updates** | Asks GitHub for the latest release's version and page, when you ask | Download or install an update by itself |
| **Provider settings** | Leaves your settings files alone. Removes its own entry from Antigravity's `~/.gemini/config/hooks.json`, if an earlier version put one there, when you click Disconnect | Change your provider settings |

## What Relay is not

> [!IMPORTANT]
> **Relay is not a sandbox.** Read this before pointing it at work you do not trust.

| Boundary | Reality |
|---|---|
| **Sessions run as you** | Every program Relay starts runs under your macOS account with whatever its provider's mode allows. It reads your own settings folders, so tools such as `gh` find your sign-in. A worker in an editing mode can delete files in its worktree and run Git if its provider lets it. Relay's rules govern Relay, not the provider. |
| **Sessions can reach Relay** | Sessions receive Relay's database and socket paths so they can report. Relay checks that a report comes from the worker it is about, and a session's conversation lets in only Relay's own window, but nothing stops a process running as you from going around either. Do not treat sessions as isolated from each other. |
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
    Core <-->|"starts, status"| Host["relay host, one for each session"]
    Host <-->|"each tool's own protocol"| Tools["Claude Code, Codex, Antigravity"]
    App <-->|"the conversation"| Host
    Host --> DB[(SQLite)]
    App <--> DB
    Host -.->|notifies app| App
```

Data, settings, worker worktrees and Relay's isolated Herdr Core live under `~/Library/Application Support/Relay`.

The folder map is in [docs/how-it-works.md](docs/how-it-works.md#where-things-are).

## Help and contributing

- **Bugs and questions:** open an [issue](https://github.com/AMohamed0/relay/issues).
- **Security:** report privately, as [SECURITY.md](SECURITY.md) says.
- **Changes:** see [CONTRIBUTING.md](CONTRIBUTING.md).

## Licence

MIT. See [LICENSE](LICENSE).
