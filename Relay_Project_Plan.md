# Relay - Project Plan and Architecture Review

**Repository:** `relay`  
**Application:** Relay  
**CLI:** `relay`  
**Background runtime candidate** · Herdr Core (`hc`)
**Tagline:** One workspace. Multiple agents.  
**Status** · [Interactive desktop mockups](docs/review/Relay_Desktop.html) · [Build sequence, evidence and acceptance tests](docs/review/Relay_Build_Plan.html)

The browser walkthrough and offline usage inspector are ready. The native app, runtime integration and live provider connections remain to be built.

```mermaid
flowchart LR
    Desktop[React workspace] <-->|Wails events| Backend[Go desktop backend]
    Backend <-->|Session lifecycle| Host[Herdr Core]
    Host <--> CLIs[Installed agent CLIs]
    Backend <--> State
    CLIs --> Go[Relay provider adapters]
    Go --> Usage[Built-in usage inspector]
    Cache[Optional Clearance import] --> Usage
    Usage --> Preview[Handoff preview]
    Preview --> Approval[User approval]
    Approval --> Worker[Next interactive session]
    Worker --> State[(SQLite task history)]
    State --> Preview
```

### Decisions after review

- [Compare the workspace designs](docs/review/Relay_Build_Plan.html#overview) and [try adding a workspace](docs/review/Relay_Desktop.html#create). The walkthrough holds new workspace entries in memory. It does not create, inspect or move project files.
- Use [Midnight](docs/review/Relay_Desktop.html) by default and keep Paper as the light theme. The sidebar lists sessions. Show the 5-hour window and the week together in the inspector, with the one in charge on top, and keep the full breakdown in Usage. Use the [Loop mark](frontend/assets/relay.svg) on both surfaces.
- Design approved on 13 December 2026: the reference's navy and silver with top-lit cards, on Relay's own layout. Headings and numerals use Schibsted Grotesk. Code uses the system monospace. The choices are saved in [design/approved-2026-12-13.json](docs/design/approved-2026-12-13.json).
- Delegation and handoff have two modes, switched per workspace. **Ask me** is the default and keeps approval for every transfer. **[Autopilot](docs/review/Relay_Desktop.html#autopilot-on)** follows the routing you set once. See section 8.


- Ship a desktop app for macOS first. Keep Linux and Windows in the test matrix. Skip mobile access, Docker, Kafka, cloud queues and a separate Relay daemon. Use a SQLite transaction for task changes and idempotent inbox entries. Workers can report while the GUI is closed. On reopening, reconcile Core sessions and read queued results.
- Keep Herdr Core as the first background runtime to validate. Reuse its documented APIs and work with upstream before building a replacement. Keep Relay-specific workflows in Go and the desktop UI. Recheck required capabilities for each milestone and test upgrades against the previous working version.
- The standalone desktop app uses Core directly. Herdr Desktop is a reference client for comparing behavior. No second runtime, custom PTY host or mandatory Herdr Desktop install is planned.

- Start independent Herdr workers with `no_parent`, `no_notify` and `wait: false`. Keep parent links in Relay and require worktree ownership before the first writing delegation. The inbox is the default destination. No automated typing into a parent prompt.
- Track a monotonically increasing task checkpoint and the last checkpoint seen by each assignment. When Claude returns after Codex has continued, refresh Git state, present everything since Claude's last checkpoint and require acknowledgement of the current revision before transferring ownership. Reject stale attempt results and recheck ownership at transfer. Account quota reset and conversation context are independent.
- Use a release PR to accumulate changes and choose publication time. Build signed packages from the reviewed tag. Keep provider tools installed separately.
- [Open the usage inspector](docs/review/Relay_Usage.html) to compare local quota readings.

## 1. Review in Chrome

Use [the build plan](docs/review/Relay_Build_Plan.html) as the starting point for the fifteen workspace views, two workspace themes, acceptance tests and runtime decisions. It links to the [interactive desktop](docs/review/Relay_Desktop.html) and [usage inspector](docs/review/Relay_Usage.html).

On macOS, double-click `docs/review/review.command` in Finder or run it from Terminal. With no argument it opens the plan.

```sh
~/Developer/Relay/docs/review/review.command all
```

Replace `all` with `plan`, `desktop` or `usage` for one page. The launcher resolves the pages relative to itself and uses Google Chrome without changing default applications.

## 2. Problem and product vision

I currently use Claude Code, OpenAI Codex CLI, and Google Antigravity CLI on my MacBook Pro, usually inside the Rex terminal. Each agent has a separate interactive interface. Switching between them, delegating tasks, and transferring context is cumbersome.

The biggest problems are:

1. There is no single convenient desktop workspace for viewing, organizing, and switching between all my active agent sessions across repositories.
2. When one agent delegates work to another, the delegating agent repeatedly checks progress, wasting model calls, tokens, and subscription usage.
3. When a provider's usage allowance or context capacity is exhausted, I want to continue work with a fresh, fully interactive agent session from the same or a different provider without manually reconstructing the task.
4. My existing usage tracker, Clearance, is a separate macOS Swift application. I want usage information to be available directly in Relay and the new application to be platform-agnostic.
5. I want a polished, user-friendly GUI, not another terminal multiplexer or a headless-only orchestration tool.

Relay should be a local-first AI engineering workspace that runs the user's existing coding-agent CLIs, manages sessions and tasks, handles event-driven coordination, and makes cross-provider handoffs easy. It should not replace the agents, the user's code editor, or their general-purpose terminal.

## 3. Product principles

- **Desktop GUI first.** Build one excellent interface, not a TUI and GUI in parallel. A simple automation CLI may also be useful.
- **Native agents.** Use installed CLIs with their existing authentication and permissions. Expose only actions validated for each provider. Keep terminal-only interactions in the originating client.
- **Deterministic coordination.** Regular software handles monitoring, scheduling, state, routing, and notifications. Model calls are for actual agent work, not heartbeat or polling loops.
- **Local-first.** No cloud Relay service, VPS, mandatory account, paid Relay API, or extra model subscription. Existing provider clients continue to make their normal provider requests.
- **Cross-platform by design.** macOS first for development and personal use; Linux and Windows are intended supported platforms. Validate platform constraints early, including Apple Silicon, Windows native CLIs/ConPTY, and platform-specific paths. Do not claim cross-platform support until tested.
- **Reuse infrastructure.** Prefer Herdr Core and mature libraries when they provide the required functionality. Herdr Core is open source (Apache-2.0), so commercial vendor lock-in is not the principal concern. Keep a small integration boundary for maintenance and testing, not an elaborate generic abstraction.
- **User control.** No bypassing provider quotas, permissions, sandboxing, authentication, or approval prompts. Do not silently launch another account or send sensitive project data to a different provider without user-configured authorization.
- **Reliable recovery.** Keep task state and checkpoints durable; distinguish active process survival from resuming a saved provider conversation after a restart.

## 4. Initial scope and non-goals

### Core use cases

| Use case | Desired outcome |
|---|---|
| Add a workspace | Preview a new directory or open a project in place, then start the first session |
| Launch a session | Choose a project and provider, then open the session in the GUI |
| Switch between sessions | Select a task and see its latest activity without restarting the agent |
| View parallel agents | Open two activity feeds side by side |
| Delegate | Assign another agent a task, then continue other work without polling |
| Receive a result | Get one structured completion event, result, or request for input |
| Handoff | Open a new interactive session with a compact, relevant checkpoint |
| Recover | Reopen Relay and reconnect to still-running sessions; recover saved tasks after interruption |
| Inspect usage | See provider quota remaining and reset times where reliable data exists |
| Review work | Know which branch/worktree, files, tests, and deliverables belong to a task |

### Non-goals for the initial release

- Building another AI model, agent framework, IDE, code editor, terminal emulator, or terminal multiplexer from scratch.
- Recreating or modifying provider transcript formats as the default transfer method.
- Auto-approving commands, merges, destructive Git operations, or sending a user's sensitive code to a provider the user has not listed. A provider switch without a question happens only in Autopilot, inside the routing the user set.
- Model-based manager agents, open-ended swarms, sophisticated scheduling algorithms, hosted execution, mobile apps, SSH remote orchestration, or account switching. Autopilot routes by fixed rules, not by a model.
- A separate TUI, web server exposed to the network, multi-user support, or extensive plugin marketplace.

## 5. Proposed technology stack

| Layer | Proposed technology | Rationale |
|---|---|---|
| Desktop shell | Wails | Cross-platform desktop app with native OS webview and Go/TypeScript bindings |
| Backend | Go | Familiar, concurrency, process/event management, simple binaries |
| GUI | React + TypeScript | Rich, testable, keyboard-first desktop interface |
| Styling | Tailwind CSS + shadcn/ui, subject to fit | Consistent, accessible interface components |
| Terminal runtime | Herdr Core (`hc`) | Persistent terminals, attach/detach, lifecycle and event infrastructure; no separate Herdr Desktop required |
| Activity view | React and TypeScript | Agent transcript, inline diffs, tests and approval controls |
| Storage | SQLite | Durable local task, session metadata, and event state; migrations and transactional writes |
| CLI and agent tools | Go CLI (Cobra if justified); optional MCP later | Small deterministic entry points usable by all agents |
| IPC | Local Unix sockets on macOS/Linux; named pipes or equivalent authenticated local IPC on Windows | Local process boundaries only; platform-specific implementation as needed |
| Version control | Git CLI | Existing user setup, worktree support, no reimplementation of Git |
| Usage | Port Clearance's provider logic to Go with platform adapters | One application with shared usage data, preserved original Swift project |
| Tests | Go tests, frontend tests, Playwright for web UI where suitable, native desktop smoke tests | Separate deterministic unit/integration tests from limited real-provider smoke tests |

Wails hosts the desktop window. Go maps supported provider events into session history. Test Herdr Core separately for process lifetime and recovery.

## 6. Architecture

```mermaid
flowchart TD
    UI[Relay Desktop GUI] --> API[Wails bindings]
    API --> R[Relay service]
    CLI[Relay CLI and hooks] --> DB
    R --> T[Task and event engine]
    H[Herdr Core]
    R --> U[Built-in usage adapters]
    R --> DB[SQLite]
    H <-->|Session lifecycle| R
    T -->|Activity and requests| UI
    H --> A[Claude Code]
    H --> B[Codex CLI]
    H --> C[Antigravity CLI]
    T --> G[Git workspace management]
```

One clear owner should manage each class of state:

- Herdr Core owns terminal process lifetime, terminal ID, attach stream, and low-level terminal input/output.
- Relay owns project/session/task relationships, task history, handoffs, policy, user-visible events, checkpoints, and worktree assignments.
- Provider clients own their native conversation history, credentials, model calls, and permissions.
- The GUI owns view layout, focus, and presentation; closing it is not the same as terminating a session.

Use Wails' Go backend and Herdr Core in v1. The CLI can persist results while the GUI is closed. Dispatch and desktop notifications resume when it reopens. Revisit a dedicated coordinator only if unattended dispatch becomes a requirement.

### Where things are

```text
Relay/
  HANDOFF.md             # What is verified, what is built and what is next
  Relay_Project_Plan.md  # Architecture and acceptance criteria
  README.md
  Makefile               # make app, check, test, window, preview
  cmd/
    relay-desktop/       # The app
    relay/               # The command the providers' hooks run, relay task, relay inbox, relay checkpoint
  internal/              # app, desktop, session, terminal, providers, storage, task, handoff, usage, autopilot, repo, workspace, notify, events
  frontend/              # The React window, its browser preview and the usage rules in JavaScript
  build/                 # Info.plist for the app bundle
  tests/                 # Hidden window tests, end-to-end tests and payloads captured from the real tools
  docs/
    review/              # The approved walkthrough pages, the saved review and review.command
    design/              # The approved design choices
    images/
```

The layout the plan first proposed, kept for reference:

```text
relay/
  cmd/relay/          # Local Go CLI
  internal/
    terminal/         # Herdr Core client and stream adapter
    providers/        # Claude Code, Codex, Antigravity adapters
    sessions/         # session identity, discovery, resume, ownership
    tasks/            # task state and dependency scheduling
    events/           # event ingestion, durable delivery, subscriptions
    handoff/          # checkpoint extraction and prompt construction
    usage/            # Clearance port and provider quota adapters
    workspace/        # project and Git worktree operations
    storage/          # SQLite and migrations
    localipc/         # platform-specific local IPC, if required
  frontend/           # React session views, themes and usage inspector
  docs/               # ADRs, architecture, user documentation
  tests/              # integration fixtures and end-to-end scenarios
```

Do not create all of these folders up front if the corresponding features are not implemented yet. Adapt this structure to Wails conventions.

## 7. Background runtime and session management

### 7.1 Runtime proof of concept (highest technical priority)

Launch one installed provider with an explicit working directory and argument array. Test Herdr Core for process lifetime and Wails for typed events. Verify the provider can deliver task updates, questions and results through its documented integration or explicit reports.

Validate:

- Correct working directory, shell environment, executable discovery, and normal user's existing authentication. GUI-launched apps may not inherit a login shell's PATH on macOS.
- Document which prompts, replies, approvals and cancellation actions each provider exposes. Never infer success from a quiet process or screen text. Preserve native permissions.
- Deliver ordered events to the right session. Handle duplicates, missing hooks, slow clients and unsupported actions. Show unknown state when evidence is missing.
- Switching panes or reviewing history must leave live sessions and ownership unchanged.
- Closing and reopening the GUI while Herdr Core and the agent are still running. Verify reattachment; do not confuse this with recovering a process after system reboot or sleep-related network interruption.
- Live updates, crash/disconnect handling, process exit codes, and clear session termination versus detach behavior.
- Native macOS, Linux, and Windows smoke tests as the implementation matures, including Windows keyboard and ConPTY behavior. Verify availability of each provider CLI on the target platform; report unsupported combinations honestly.
- Herdr Core distribution/versioning, official API preview status, compatibility checks, and license/third-party notices for bundling. Prefer a supported local integration; pin/test a proven release before distribution.

If a provider requires native interaction, verify a path back to that exact session before offering control. Otherwise limit the integration to supported actions and flag missing capabilities.

### 7.2 Session lifecycle

Each Relay session gets a stable Relay ID plus the runtime terminal ID and, when discoverable, the provider's native conversation ID. Record project, worktree, provider, model (if available), timestamps, and lifecycle state.

Basic actions: new, focus, split, rename, detach, reconnect, resume provider conversation, terminate (explicit), and handoff. For MVP, start and manage Relay-owned sessions. Import/discovery of existing sessions or attaching to sessions from other applications is an enhancement subject to runtime support, not an assumed capability.

A terminal closing is not automatically task completion. Provider state can be unknown when hooks are missing or a CLI behaves unexpectedly; show that uncertainty instead of guessing.

## 8. Event-driven delegation - key differentiator

The parent agent should never be required to repeatedly call a subagent to check its progress. Relay should manage waiting and delivery outside the model's execution loop.

```mermaid
sequenceDiagram
    participant P as Parent agent
    participant R as Relay service
    participant W as Interactive worker
    P->>R: Delegate a task with acceptance criteria
    R-->>P: Task ID and acknowledgement
    R->>W: Assign task to a new or selected session
    Note over P: Parent can end its turn or do other work
    W->>R: Progress or blocked event
    W->>R: Structured completion result
    R->>R: Persist result and update task
    R-->>P: Deliver once when safe and authorized
```

### Subagent walkthrough

[Delegate a task](docs/review/Relay_Desktop.html#delegate) or [open a working delegation](docs/review/Relay_Desktop.html#subagents). A delegation is a separately tracked Relay session with a parent assignment. The user can choose another provider and define the expected result.

Two things are easy to confuse, so the interface names them differently. A **delegation** is Relay's own session: it has a sidebar row, checkpoints, limits and, when it writes, its own worktree. A **helper** is a subagent that a provider starts inside one of its sessions. Helpers share that session's worktree, permissions and allowance, report only to it, and end with it. Relay lists helpers under their session and shows their transcripts read-only, but only when the provider reports them. Claude Code does (verified on 13 December 2026). Codex and Antigravity are not verified, and until they are the inspector says their helpers cannot be listed.

- A read-only review leaves the original session in control. The worker receives the task and access to the workspace. Do not forward a full transcript by default. In the native app, verify the provider can enforce read-only access before launch. Use an isolated worktree for an approved second writer.
- The browser lets the reviewer play the worker and submit a question or a result. Returning to the parent leaves the worker available. Live process launch, provider permissions, lifecycle events and durable delivery remain native work.
- Use the [status key](docs/review/Relay_Desktop.html#status) to pause motion. Working sessions pulse green every two seconds and working delegations pulse blue. A new question pulses amber twice, then holds. A provider waiting for approval shows an amber diamond and a session blocked by a limit a red square. Draw a check once on a reported result. A check means a result was delivered, independent of test success. A disconnected session has a red warning. Idle and parked sessions remain still. Every state has its own shape, so colour is never the only cue.
- Screen readers receive the status in text. Respect Reduce Motion. Avoid replaying transitions on navigation. Hovering reveals the activity and time since the state changed.

### Ask me and Autopilot

Both modes ship and are switched per workspace. New workspaces start in Ask me. Any single task can be taken over, which returns it to Ask me.

- **Ask me.** Relay prepares each delegation and handoff, shows the preview and waits for approval. This is the rule the rest of this plan describes.
- **Autopilot.** The user sets the routing once and Relay follows it without asking, then records each step in a log. The approval is the routing itself.

| Work | Models, in order | Rule |
|---|---|---|
| Plan | Fable, then Astra | Splits a goal into features and marks the easy ones and the very hard ones |
| Hard | Fable, then Astra | Only when the work is very difficult and time consuming to implement |
| Feature | Neon, then Opus, then Sol | One feature goes to one model, never two. Another feature is delegated again, on its own. A feature that proves very hard moves up to the Hard list, once |
| Quick | Haiku, Luna, Terra, Hydrogen | Only when the goal is defined and the task is easy and simple. Runs at medium thinking by default, high if set, never low. If it turns out not to be easy it moves to the Feature list |
| Review | Astra, then Fable | Never the model that wrote the change |

The first model on a list with room takes the work. Room means more than the 5% at which a handoff is prepared. The routing is fixed rules: no model manages the others and nothing polls. The names match the models the installed tools offered on 13 December 2026. Hydrogen is the smallest Gemini model in the Antigravity list, below Neon and Carbon.

In Autopilot Relay may give one feature to one model, let that model use its own helpers inside the feature, delegate again for another feature, send easy, clearly defined work to the Quick list, send very difficult and time-consuming work to the Hard list, hand off at 5% of the limit in charge from the last checkpoint, bring work back after a verified reset and send review findings back to the implementer.

Relay still stops for a provider's own permission prompt, for every listed model of a role being blocked, for more than three handoffs on one task, for a task that still fails after moving up to the Hard list, for anything that merges, pushes or deletes, for a model or provider that is not on the lists, for a second model on a feature that already has one, and for a delegation that wants to delegate further. Only two levels exist: the main session and its delegations.

A feature moves up to the Hard list when its implementer reports that it cannot finish, or when it still fails review after two rounds. Both are plain signals, so no model judges difficulty after the plan. It moves up once.

Autopilot removes Relay's questions, not a provider's. Unattended runs also need each provider's own permission mode set accordingly. Running Autopilot for real needs the native build: the routing engine, worktree ownership and the checkpoint round trip.

### Task contract

A delegation should specify at least:

- Task ID, parent task ID (optional), project, description, scope, and acceptance criteria.
- Assigned provider/session, branch/worktree, dependencies, and relevant context/artifacts.
- Expected output, validation commands/tests where applicable, and allowed actions.

A worker reports a concise result via Relay's CLI or another explicit integration: success/failure/blocked, summary, artifacts or changed files, checks performed and outcomes, unresolved issues, and next action.

Candidate CLI commands (names illustrative, refine after prototype):

```text
relay task create ...
relay task delegate ...
relay task complete <task-id> --result <file>
relay task block <task-id> --reason <text>
relay task get <task-id>
relay inbox
relay handoff <session-id> --to codex
```

### State model and delivery semantics

- Task states: queued, ready, running, awaiting_input, completed, failed, cancelled, interrupted. Provider quota exhaustion or unavailable session is separate from task completion; record the specific reason.
- Session states: starting, idle, working, blocked, exited, disconnected, unknown. Keep task and session states independent.
- Use provider lifecycle hooks/native notifications where supported (Claude Code, Codex, Antigravity) and Herdr Core status/events where available. Verify each adapter's exact event names and payloads against installed versions. Herdr Core understands OSC 7501 program status, but not every agent reports it natively; a small hook adapter may be necessary.
- A turn ending is not proof that a task passed acceptance criteria. Prefer an explicit task completion result and optional deterministic validation.
- Persist task updates and completion events transactionally, deduplicate repeated hooks/event delivery, and reconcile state after restarts. Use durable local delivery records or a small SQLite outbox where useful; do not introduce Kafka, Redis, or a separate queue service for local use.
- Deliver a result to an idle parent only if authorized/configured. Otherwise queue it in the parent's inbox. Never inject text into a working agent, overwrite its prompt, or automatically respond to a permission dialog. Notify the human when needed.
- Limit retries and agent-to-agent feedback loops. A completion notification may trigger a model call when consumed; no model invocation should be needed merely to wait or route an event.
- Support human takeover of every delegated worker. Parent cancellation and worker termination must be explicit and predictable; an idle/ended parent must not automatically destroy independent work that should remain accessible.

## 9. Cross-provider handoffs and fresh interactive sessions

### User workflow

1. Select a session and click **Handoff** (or **Continue with another agent**).
2. Choose an available provider and whether to continue on the current worktree or create a new one.
3. Review the compact checkpoint, destination, and estimated context size. Confirm the transfer before sending project context to a different provider.
4. Start the selected provider with the approved context. Use verified conversation controls in Relay or continue in the originating client for provider-specific interactions.
5. The previous session remains preserved or detached; it is not silently terminated or rewritten. Ownership of a writing worktree must be transferred safely.

### Checkpoint strategy

Store handoff data independently from provider sessions. At a minimum capture task objective/acceptance criteria, project path (portable where possible), branch/worktree, baseline commit, changed file list/diff references, architecture decisions, completed actions, test results, failures, unresolved work, and next recommended step. Reference native transcripts and artifacts without blindly copying them. Store when/how each checkpoint was produced, and flag stale or incomplete data.

Use deterministic collection (task records, Git metadata/diffs, test artifacts, explicit progress events, relevant local transcript excerpts where permitted) whenever it suffices. If an agent is available, optionally ask it for a concise semantic checkpoint at meaningful milestones or upon requested transfer, not on every poll. Support recovery from hard quota exhaustion even when the outgoing agent cannot generate a summary by using its last checkpoint and deterministic current workspace data. Clearly mark uncertainty.

Handoff options:

- **Compact (default):** relevant decisions, progress and next steps; bounded context budget, minimal duplicated tokens.
- **Custom:** user chooses specific messages, files, or artifacts to include; preview before transfer.
- **Full conversation:** optional future feature only for technically supported import/export formats, with privacy and context implications made clear. Avoid altering provider-native session stores in the MVP.

Distinguish context-window limits, subscription quota exhaustion, transient rate limits, authentication failure, and process/network interruption. Resuming a same-provider native session can preserve its history but does not reset account quota, and creating a new session is not a quota bypass. Use another authorized provider only when appropriate; wait or pause when none are available.

## 10. Built-in usage tracking

Relay owns this feature. Clearance remains an independent Swift menu bar app and an optional import source. Relay must work without Clearance installed.

**Implemented first slice** · `frontend/usage/inspector.mjs` registers `<relay-usage>`. The panel accepts complete normalized snapshots through `update(provider, snapshot)` or the local file picker. The normalized format matches Clearance's cached windows, with dates in seconds from 2001-01-01 UTC. Keep only the latest two snapshots per provider in memory. Call `clear()` when changing identities. No hooks, account access or network calls are required for import.

**Next desktop integration** · Mount the panel in the React inspector. Backend Go adapters should collect Claude status-line fields, Codex app-server rate limits and Antigravity usage directly. Preserve partial readings and original timestamps when merging. Send only normalized fields to the inspector. Never install a second global status-line wrapper over Clearance. Keep usage optional and show unknown values without blocking launch.

- Show model groups, window amounts and units, time to reset, reading age and changes over the same reset period. Separate context capacity from subscription allowance. Add a usage history view and per-provider alert settings after live collection.
- A provider can have several limits at once: a 5-hour window, a week, and limits for one model group. The verified limit with the least left is **in charge**, and warnings follow it. Any verified limit at 0% blocks the provider until it resets, whatever the others say. With the week used up and the 5-hour window open, the provider is blocked until the weekly reset, the 5-hour reading is shown as on hold, and the return prompt waits for a verified reading taken after the weekly reset. With both used up the provider is back at the later reset. A limit for one model group blocks only sessions in that group. A missing, stale, expired or count-only reading is never read as clear and never as blocked. The rule is `frontend/usage/limits.mjs`.
- At 10% remaining on a fresh, matched percentage window, warn once. At 5% or less, prepare a checkpoint, even if the 10% warning was skipped. Tie alerts to provider, account, limit group, window and reset period. Stale, expired, unmatched or count-only data cannot trigger percentage-based actions. Never infer replenishment from the clock.
- Ask at handoff whether to prompt for a return. In the walkthrough the reminder starts checked and can be disabled per transfer. The [reset prompt](docs/review/Relay_Desktop.html#reminder) advances two hours to illustrate the next window. Live collection and notifications are planned.
- In the native app, save the watch with the outgoing task, successor attempt, original provider, account, limit group, window and previous reset. Match the current assignment and a verified reading captured at or after that reset, no more than ten minutes old. Offer a return when the new window has more than 10% left and no other known blocking limit. This keeps the prompt out of the warning range. A timer or an imported file alone cannot activate it.
- Save the notification and mark the watch delivered in one SQLite transaction. On reopen, refresh before offering a pending return. Deduplicate by transfer and window. Expire it on reassignment or completion. “Stay with Codex” dismisses this prompt and keeps manual return available. “Review return” refreshes the changes since the parked session’s last checkpoint and requires fresh approval before switching.
- Show exact balances and timestamps on hover or keyboard navigation. Leave gaps across resets and keep the prior comparable value in a tooltip.
- Deliver checkpoint requests only through verified safe provider controls. If unavailable, notify the user and assemble a deterministic checkpoint from the latest progress plus Git state. Preserve the original session when possible. No automatic termination, credential changes or cross-provider transfers.
- Verify a round trip from Claude to Codex and back with a hard limit, stale snapshots, live dirty files and delayed results. Returning Claude must see the latest Codex work. Confirm no raw payloads are retained.

### Provider migration notes

[Clearance](https://github.com/AMohamed0/clearance) is an independent repository. Reuse the parsing and expiry rules and fixture tests. Replace macOS-specific subprocess handling, file discovery and distributed notifications with platform-aware Go adapters. Preserve existing CLI integrations.

Proposed `usage` module responsibilities:

- Common quota/usage data model with provider, model/window where available, consumed/remaining values, reset time, fetched-at time, and source/confidence.
- Provider-specific retrieval, rate-limited refresh, caching, error states, and platform-specific settings/credential discovery.
- Usage thresholds and availability indicators, with manual refresh and stale/unknown states.
- Routing suggestions based on known remaining quota, provider capability, project preference, and the user's selection. Do not conflate API-equivalent estimated token cost with subscription allowance.
- No duplicating credential stores unnecessarily. Prefer documented provider mechanisms and OS-appropriate credential handling. Never expose credentials, raw auth files or tokens to the renderer/logs. Do not spoof quota data or send unnecessary prompts merely to measure usage.

Display usage for Claude Code, Codex and Antigravity using reliable data where available. Quota metrics should remain optional; missing data must not prevent normal interactive agent launch.

## 11. GUI design - keyboard-first desktop workspace

The GUI should feel like a developer-focused tool, not a generic dashboard and not a redraw of an existing proprietary application. It should be useful with both mouse and keyboard.

### Workspace creation

```mermaid
flowchart LR
    Add[New workspace] --> Choice{Folder}
    Choice -->|New| Parent[Choose parent and name]
    Choice -->|Existing| Folder[Select folder in place]
    Parent --> Confirm[Preview full path]
    Folder --> Confirm
    Confirm --> Save[Confirm and save workspace]
    Save --> Session[Start first session]
```

A workspace is a saved directory and the sessions associated with it. It can be empty, a Git checkout, or an ordinary project folder. It does not imply a clone, new branch, worktree or agent launch.

- Default new folders to `~/Developer/<name>`. Offer Desktop or a custom parent. Show the resolved path, including any missing parent, before creating directories. Open existing folders through the macOS picker and keep them in place.
- The native Go service checks the actual path, permissions and filesystem identity before writing. Never reuse an existing folder silently. Offer to open it. Cancel safely and report conflicts without overwriting files. Keep stable IDs independent of display names and ask for a distinct label if needed.
- Save the confirmed workspace path and last session in local SQLite. Start the first session in that folder. On reopen, prompt to locate a moved folder instead of silently creating a replacement. Removing a workspace entry must preserve project files.

### Main session view

- Group sessions by workspace. Show unread results in Inbox and use the sidebar to switch sessions. Open the creation dialog with Shift-Command-N.
- Keep one toolbar above the active session. Delegate, split and toggle the inspector there. Omit a second row of session tabs.
- Show the writer, changed files, helpers, checkpoint history, delegations and the allowance in the inspector. The allowance card shows both limits with the one in charge as the large numeral, and stays in view while the cards above it scroll. When the inspector is collapsed, move the review action to the toolbar. Keep other-provider readings and history in Usage.
- Session rows carry the branch, the time since the last change and a status word when the session needs attention. A provider's permission prompt appears as an approval card in the transcript: Allow once, Always allow here or Decline. Relay never answers it.
- Show the provider and branch in the session header. Distinguish conversation context from subscription limits.
- Use [Linear’s alignment study](https://linear.app/now/how-we-redesigned-the-linear-ui), [Panic Nova](https://nova.app/) and [Zed’s panel controls](https://zed.dev/docs/visual-customization) as design references.

### Workspace themes and motion

[Compare themes](docs/review/Relay_Build_Plan.html#focus) · [Midnight](docs/review/Relay_Desktop.html) · [Paper](docs/review/Relay_Desktop.html#light)

- The reference supplies the palette and the surfaces: ink navy, silver text and soft top-lit cards. The layout is Relay's own. Keep the session transcript, inline code diffs, test results, prompt, sidebar, inspector and handoff controls.
- Midnight uses navy surfaces, silver text and slate blue controls. Keep semantic colors for diffs and agent states. Switch to Paper in the sidebar. Paper has its own focus colour so the keyboard ring stays visible.
- Headings and numerals use Schibsted Grotesk, bundled under the SIL Open Font License. Everything else is the system typeface, and code is the system monospace. No large monospace headings.
- The icon is the Loop mark: one ribbon that runs in, loops over itself and runs on. It carries more colours than the app, which stays navy and silver. Before a public release, check the name against Relay.app and run the icon through an image search.
- Preserve the existing status animations and their pause control. Respect system Reduce Motion.
- Use Rex separately for shell work. Keep WezTerm for the existing Herdr shortcuts. A fresh shell in the repo cannot assume control of a running agent. Verify any external attach workflow against the exact active session before offering it. No embedded terminal is planned.

### Feature priorities after session proof

1. Restore the selected session, split layout and inspector state per workspace. Reattach using verified terminal identity. Ask before replacing an exited process.
2. Show a file-level diff and test outcomes since the receiving agent’s last checkpoint. Recheck the revision before transfer and invalidate the preview on edits.
3. Offer an isolated worktree for a second writer. Show path and branch before creation. Preserve dirty work on cleanup.

### Other views

| View | Function |
|---|---|
| Tasks | Queue/list or Kanban view, task details, assigned session, completion criteria and dependencies |
| Inbox | One place for completed results, blockers, approval-needed notices, and human decisions |
| Handoff history | What was transferred, when, destination, and checkpoint reference |
| History | Search Relay-owned past sessions/tasks and open native resume where supported |
| Usage | Integrated Clearance metrics and reset information |
| Projects/worktrees | Repositories, branches, worktree ownership, status and review links |
| Settings | Agent paths, environment, appearance, keybindings, routing preferences, security/storage, and platform diagnostics |

Do not build every view in the MVP. Begin with the session dashboard, lightweight task list/inbox, a handoff dialog and a usage summary. Add keyboard shortcuts and a command palette progressively. Verify session recovery and permission handling before expanding the interface.

## 12. Git worktrees and shared project context

- Each assigned writing task should have one clear worktree owner. When agents work independently in parallel, offer separate branches/worktrees; when handing one task to another agent, transfer access to the same worktree only after the prior writer has stopped or ownership is explicitly released.
- Read-only review tasks can inspect the relevant stable change set. Show dirty worktree status and baseline commit so the receiving agent does not assume the wrong state.
- Provide explicit create/list/open/cleanup operations. Never auto-delete a dirty worktree, reset uncommitted changes, switch branches with a live writer, or merge without user intent. Use Git CLI and surface conflicts.
- Maintain minimal shared project memory: existing `AGENTS.md`/provider instructions and project documentation; durable task-specific plan, decision and progress records or files as needed. Do not require redundant `PLAN.md`, `DECISIONS.md`, etc. for every project. Avoid unrequested changes to user repositories or committing local Relay metadata. Leverage persistent checkpoints and selective context references.
- For future dependency graphs, start with a simple DAG and reject cycles. Dispatch only ready tasks, observe capacity and configured provider/session preferences, allow pause/cancel, and keep review/integration separate from task completion.

## 13. Persistence, security and reliability

SQLite should store Relay metadata (projects, sessions, tasks, task dependencies, checkpoints, events, deliveries, usage snapshots, preferences) with schema migrations, transactions, and a small backup/export strategy. Save generated artifacts in controlled local paths with explicit retention, permissions, and clear links to origin.

Important constraints:

- Do not persist credentials or unnecessary terminal content. Retain only what is needed for recovery/handoff with user-visible retention controls. Provider logs and task data may contain proprietary code, prompts and secrets; redact sensitive material before transfer or diagnostics. Do not sync by default.
- Treat agent output, transcripts, and project files as data; never execute arbitrary commands extracted from them. Validate agent tool payloads, session IDs, task ownership and requested working directory. Use explicit argument arrays rather than concatenated shell strings.
- Bind control IPC locally with appropriate same-user access controls. Restrict the desktop renderer to specific typed backend operations; never expose arbitrary shell execution or secrets to untrusted web content. Keep provider permission/sandbox mechanisms intact. A user needs a clear way to stop a runaway session and disable automatic dispatch.
- Differentiate unknown, stale, disconnected, interrupted and failed states. Reconcile runtime after GUI/backend restarts. After machine reboot, processes don't magically keep running; restore metadata and offer native session resume or a new continuation.
- Use bounded buffers, flow control, backpressure and cancellation for terminal/event streams. Do not allow a slow UI to block agents. Keep model calls out of monitoring paths.
- Keep durable task outcomes and idempotent delivery records in SQLite. For troubleshooting use Go’s built-in `log/slog` with a bounded in-memory buffer of 200 warning and error records. Allow only operation names, time, opaque IDs, durations and safe reason codes. No prompt, terminal output, raw error, argument, credential, path, persistent Relay log file or telemetry by default. Only export diagnostics locally after review. Volatile diagnostics are lost on process exit. Herdr’s own state and log retention are separate.

### Local storage policy

Use SQLite for task state, checkpoints, deliveries and compact aggregates. Keep write transactions short and use the default WAL checkpoint behavior with monitoring for long readers. Reconcile a durable inbox after crashes and deduplicate by task, attempt and event. No separate local event broker.

- Retain detailed usage for 30 days and daily totals for 12 months. Roll up before deleting detail. Never copy full terminal streams into SQLite.
- Show disk use by database, WAL, artifacts and worktrees. At 1 GiB of Relay-managed history, offer a cleanup preview. Keep active tasks, latest recovery checkpoints, pending results and pinned data. Never automatically remove user worktrees, provider history or Clearance files.
- Prune in small batches when idle. Allow SQLite to reuse free pages. Offer compaction after substantial deletion with an explicit free-space check. Never manually remove WAL or shared-memory files. On a full disk stop dispatch, surface the failed write and retry safely before marking any event delivered.

## 14. Delivery roadmap

```mermaid
flowchart LR
    A[1. Session proof] --> B[2. Workspace]
    B --> C[3. Delegation]
    C --> D[4. Round trip]
    B --> E[5. Usage]
    D --> F[6. Mac release]
    E --> F
    D -->|Enables handoff alerts| E
```

[Explore the desktop screens and build plan](docs/review/Relay_Build_Plan.html). The following are the acceptance criteria. Milestone 1 was verified on 14 December 2026 for Claude Code, Codex and Antigravity. Milestones 2 to 5 are built and pass their tests with stand-in providers, with the gaps listed in `HANDOFF.md`. Milestone 6 has a local build (`make app`) and no notarised release.

### 1. Prove session recovery and provider events

**Start here · Apple Silicon macOS**

Launch one installed provider with an explicit working directory and argument array. Test Herdr Core for process lifetime and Wails for typed events. Verify the provider can deliver task updates, questions and results through its documented integration or explicit reports.

**Acceptance** · Repeat ten close and reopen cycles for Claude Code, Codex and Antigravity. Recover the same live session where supported, deliver one result, surface prompts and preserve ownership. Test missing hooks, cancellation, a stalled viewer and unexpected exit. Viewing history must never run a command or call a model.

If a provider requires native interaction, verify a path back to that exact session before offering control. Otherwise limit the integration to supported actions and flag missing capabilities.

### 2. Build the session workspace

**Requires session proof**

Add the React and TypeScript shell, workspace creation, a grouped session list, keyboard search, split view and a collapsible inspector. Include the transcript, inline diffs, themes and reduced motion. Keep one writer per worktree. Add SQLite migrations and independent Relay, runtime and provider IDs. Separate detach and terminate.

**Acceptance** · Confirm new and existing folder paths, cancel safely and reopen the same workspace. Switch and resize without restarting agents. Reopen the GUI, reconcile from a fresh snapshot and reattach surviving processes. After reboot offer native resume by confirmed ID or a new continuation. Verify permissions and authentication when launched from Finder.

Check Windows x64 ConPTY and Linux keyboard handling early. Release on macOS first.

### 3. Delegate once and collect one result

**Requires session identity, SQLite and Git**

Add relay task delegate, complete, block and fail plus relay inbox. Persist before acknowledgement. Reserve a canonical worktree for each writer. Launch independent workers with no_parent and no_notify enabled and wait disabled. Keep task and session status separate.

**Acceptance** · End the parent turn and close the GUI. Have a worker report through the CLI. Reopen to one inbox item, even after duplicate reports and a crash between commit and display. No model polling, unsolicited input or concurrent writers.

Use one SQLite transaction for each result and inbox entry. Reject stale attempts. Reconcile uncertain launches before retrying.

### 4. Prove a round trip

**Requires durable tasks and worktree ownership**

Save checkpoints at milestones with the objective, branch, baseline, changed files, decisions, tests and next action. Track the latest checkpoint seen by each assignment. Refresh Git and preview the exact transfer. Recheck revision and ownership when approved.

**Acceptance** · Interrupt Claude before it can summarize checkpoint 7. Codex advances the task to 9. When quota is available, return to Claude with changes since 7 and any newer edits. Require acknowledgement of 9. Reject a late report from the old attempt.

If content changes, require a fresh preview. If writer release cannot be verified, pause. Never rewrite native transcripts.

### 5. Connect built-in usage

**Start after the workspace · Handoff alerts require the round trip**

Mount the existing inspector. Use Go adapters for Claude status-line data, Codex app-server limits and Antigravity usage. Keep Clearance independent. Match the active account and allowance. Preserve timestamps on partial updates. Save compact usage history.

**Acceptance** · Compare fixtures and live CLI readings. Warn once at 10% and prepare at 5% or below, including a jump across both thresholds. Stale, missing, mismatched and count-only readings cannot trigger percentage actions. Always confirm provider changes. Test opt-out, stale data, duplicate events and dismissal. After a verified reset, prompt once. Declining leaves Codex in control. Returning requires a fresh preview and approval.

Use a verified safe hook or notify the human. Keep context usage separate from subscription allowance. Never infer availability from a countdown.

### 6. Package and verify the Mac release

**Requires the first five milestones**

Build a native Wails app with embedded frontend assets, the Go CLI and a compatible Herdr helper. Preserve license notices. Use a release PR to accumulate changes. Build the reviewed tag, sign, notarize and publish checksums. Leave provider CLIs user-installed.

**Acceptance** · Test clean install, Finder launch, upgrades, migrations, backup restore, disk-full failure, runtime reconnect and the complete handoff. Run Go race tests, frontend checks, browser flows and native smoke tests. Check diagnostics for sensitive fields.

Publish only tested combinations. Linux and Windows require their own packaging, input, IPC, discovery and recovery checks.

### Herdr compatibility across the roadmap

For every new terminal feature, identify the required public capability and verify it against the pinned [Core protocol](https://github.com/herdrdev/herdr-core/blob/v0.1.23/schema/README.md). Prefer Relay-side changes for usage, handoffs and task history. Retest launch, reporting, session recovery, cancellation, ownership and exit handling after any runtime upgrade.

If a required host feature is missing, reproduce the gap with a reference client, check supported releases and pursue an upstream improvement first. Disable optional unsupported features. Consider another host only for an unresolved requirement that prevents shipping. Future compatibility remains an acceptance test.

## 15. Test scenarios and acceptance criteria

1. Open Claude Code, Codex and Antigravity in three separate session views in one window. Switch rapidly without restarting processes or losing updates.
2. Receive a provider permission request. Verify the supported approval flow or direct the user to the original client. Never auto-approve.
3. Delegate one well-defined task and end the parent's turn. Worker continues, result is persisted, and parent receives one notification or queued result. Demonstrate zero periodic LLM check-ins from the parent.
4. A provider emits repeat completion hooks or the service restarts during result delivery. Task result remains durable with idempotent delivery behavior.
5. One worker asks a question or fails. Relay marks the task blocked/failed, preserves context, and notifies the user instead of endlessly retrying.
6. Original provider hits a hard quota/interruption before it can summarize. Compact handoff from saved task/workspace data starts a different authorized, fully interactive provider session without losing current changes or falsely claiming completeness.
7. Two agents edit independent worktrees. User can see ownership; no silent overwrites or destructive cleanup.
8. Close and reopen GUI while agents run, then deliberately restart the runtime/service. Validate reattachment only when process is alive and native resume/checkpoint recovery otherwise.
9. Usage lookup is stale, unavailable or changes shape; GUI shows uncertainty and session launch still works.
10. Run controlled cross-platform smoke tests for install, session events, keyboard navigation, paths, usage adapter and IPC on each supported OS. Record known limitations rather than claiming universal feature parity prematurely.

## 16. References

- Herdr Core source: https://github.com/herdrdev/herdr-core
- Herdr Core API schema/stream protocol: https://github.com/herdrdev/herdr-core/tree/v0.1.23/schema
- Herdr Core overview: https://herdr.dev/core/
- Herdr Desktop: https://github.com/herdrdev/herdr-app
- Wails: https://wails.io/
- Claude Code hooks: https://code.claude.com/docs/en/hooks
- Codex hooks: https://learn.chatgpt.com/docs/hooks
- Antigravity hooks: https://antigravity.google/docs/hooks/
- Antigravity CLI conversation management: https://antigravity.google/docs/cli/conversations/
- Showagent (reference for session discovery and handoffs, not necessarily a dependency): https://github.com/aytzey/showagent
- Clearance: https://github.com/AMohamed0/clearance
