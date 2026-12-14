# Relay handoff for Claude

The sections are in the order they were written, and each is dated. Where a later one says otherwise, the later one is right: what an early section calls missing, proposed or unverified may since have been built.

## Latest direction · 13 December 2026

The user approved a redesign through an interactive plan page and asked for it to be implemented in the review pages. Scope was design only. The choices are in [docs/design/approved-2026-12-13.json](docs/design/approved-2026-12-13.json).

- **Look.** The BetFlux reference supplies the navy and silver palette and the soft top-lit cards. T3 Code was the bar for finish. The layout stays Relay's own: sessions left, transcript centre, inspector right. Paper stays as the light theme.
- **Type.** Headings and numerals are Schibsted Grotesk, embedded under the SIL Open Font License. Code and the transcript use the system monospace. The user asked that nothing read as generated, so avoid large monospace headings and the usual default fonts.
- **Icon.** The Loop mark, a gradient ribbon on a navy tile, after the user's colourful app-icon reference. Earlier R-shaped marks were rejected as too plain.
- **Limits.** The inspector shows the 5-hour window and the week together. The limit with the least left is in charge, and a limit at 0% blocks its provider. The rule is `frontend/usage/limits.mjs`.
- **Autopilot.** Delegation and handoff have two modes per workspace. Ask me is the default. Autopilot follows a routing set once: Plan by Fable then Astra, Hard by Fable then Astra (only for work that is very difficult and time consuming), Feature by Neon then Opus then Sol, Quick by Haiku, Luna, Terra or Hydrogen (the smallest Gemini model `agy models` listed on 13 December), Review by Astra then Fable. The Quick list is used only when the goal is defined and the task is easy and simple, at medium or high thinking, never low. One feature goes to one model. A feature that proves very hard moves up to the Hard list once (the user confirmed this on 13 December). A delegation may use its provider's own helpers but cannot delegate further.
- **Words.** A delegation is Relay's own session. A helper is a provider's subagent inside a session. Keep the two apart in the interface.
- The Studio experiment was a misunderstanding. Do not bring back its music tracks, replay or private notes, and do not turn the session view into an analytics dashboard. Stat cards and the chart belong in Usage.

What changed in this round:

- `docs/review/Relay_Desktop.html` was rebuilt with the new design. Every earlier flow is kept. New: session rows with branch and status word, an approval card, helpers under their session with a read-only transcript, a delegated session with helpers, both limits in the inspector, a limit notice, the Autopilot screen and a first-session view for an empty workspace. New links: `#approval`, `#helpers`, `#weekhit`, `#weeklow`, `#clear`, `#autopilot`, `#autopilot-on`, `#autohandoff`.
- `docs/review/Relay_Usage.html` and `frontend/usage/inspector.mjs` mark each limit as in charge, blocking or on hold, and have a "Week used up" scenario.
- `docs/review/Relay_Build_Plan.html` has fresh screenshots of fifteen views and the new icon.
- `frontend/assets/relay.svg` is the new icon, with a macOS icon set and `Relay.icns` in `frontend/assets/icon/`.
- The user accepted the new design on 13 December and said to disregard every earlier design. Do not revive the old look, the R-shaped icons or the earlier mock variants.
- The pages from before this round were deleted on 13 December at the user's request, so that old designs cannot be mistaken for current ones. The project folder holds only the current design.

Not done, by the user's choice of scope: Autopilot, helpers and limits are simulated in the walkthrough only. Running them needs the native build. Open points: verify whether Codex and Antigravity report their helpers, and before any public release check the name against Relay.app and run the icon through an image search.

## Where to start

Run `docs/review/review.command desktop` from the Relay folder to open the workspace in Chrome. Run `docs/review/review.command` for the [build plan](docs/review/Relay_Build_Plan.html). The files work offline. The temporary browser preview is separate from the project.

Read [the project plan](Relay_Project_Plan.md) for the roadmap. Keep [the saved review](docs/review/Relay-review.json) intact. It predates the user's decision to integrate Clearance functionality into Relay while leaving the original Swift project unchanged.

## Product decisions · as first taken, 13 December 2026

Kept for the record. Since then the native app was built, and Autopilot makes transfers without asking in a workspace where it is switched on.

- Desktop GUI, macOS first. Use Rex separately for shell work. Opening a folder does not attach to a running agent. No embedded Terminal Focus mode.
- Proposed stack is Go, Wails, React, TypeScript and local SQLite. Try Herdr Core before considering a custom runtime. No AWS, Docker, Kafka or polling by a parent model.
- Delegated work reports questions and results through Inbox. Start read-only. Allow one writer per worktree. Low quota prompts a reviewed handoff. A verified reset can offer a return if requested. Both transfers require approval.
- The workspace is an HTML walkthrough. The usage and return logic lives in `frontend/usage/`. Native sessions, provider events, filesystem operations, notifications and access enforcement are still unverified.

## Session proof · started 13 December 2026

The build has begun with milestone 1 in section 14 of the project plan. The workspace pages are untouched.

- `internal/terminal` is the Go client for Herdr Core, written against the pinned v0.1.23 schema. It starts a program from an absolute executable path and folder with no parent and no notes, finds a session again by its `relay.session` label, and reads events with duplicate, stale and missed handling. Unit tests run against a scripted stand-in.
- `TestCoreRecovery` in `internal/terminal/core_test.go` is the runtime evidence. **It passed on 13 December against Herdr Core 0.1.23** in a throwaway session: ten close and reopen cycles and a core restart kept the same process, a `kill -9` was reported as an exit by signal 9, and an explicit kill as `killed`. Run it with `RELAY_HC=/path/to/herdr-core go test -race ./...`. It skips when `hc` is absent.
- Herdr Core is not installed on this Mac. The proof used the official signed 0.1.23 build unpacked in a temporary folder, which may be gone. Homebrew's `herdr` 0.9.5 is the terminal app, a different program, and its running server is 0.8.0. Leave that server alone. Installing `hc` permanently is the user's call.
- **Claude Code 2.1.346 is verified under Core.** It reports its own status natively through OSC 7501: `blocked` with kind `permission` for the folder trust dialog and for a tool approval (`approve Bash: touch proof.txt`), then `working`, `done` and `idle`. Core refuses a send while it is blocked. Ten reopen cycles and a core restart kept the same process and fired no hook and no model call.
- Hooks passed with `--settings` fired as documented: SessionStart, UserPromptSubmit, PreToolUse, PostToolUse, PermissionRequest, Notification (`permission_prompt`, `idle_prompt`), Interrupt (`permission_denied`), Stop with `last_assistant_message`, SubagentStop and SessionEnd. The real payloads are in `tests/fixtures/claude-code-2.1.346-hooks.jsonl` with personal paths removed and, since 14 December, every session, prompt and tool-call identifier in the three hook fixtures replaced by a stand-in of the same shape. After `kill -9` no hook fired, so Core's `finished` event is the only evidence of an unexpected exit.
- Read-only commands such as `date` run without a prompt in Claude Code's manual mode. The user's default mode for new sessions is auto, so Relay should pass `--permission-mode` explicitly.
- **Build progress on 13 December, late.** Git history started. Herdr Core 0.1.23 is installed in `~/.local/bin` (not on PATH; `terminal.FindCore` looks there). `internal/events`, `internal/providers/claude`, `internal/storage` (SQLite through `modernc.org/sqlite`) and `cmd/relay` exist. `relay hook claude` stores each report once. `TestClaudeCodeReportsThroughRelay` passes end to end when `RELAY_PROOF_DIR` names a folder Claude Code trusts.
- **Codex 0.177.4 under Core, verified on 14 December.** It reports its own status (idle, working, done) and turns, kept the same process over ten reopen cycles and a core restart, exits with code 0 on `/quit` and is reported as exited on signal 9 after `kill -9`. An approval prompt is reported as `blocked` with kind `permission`, the core refuses a send meanwhile, and declining leaves no file. Hooks passed with `-c hooks.<Event>=[...]` work. Codex asks the person to review and trust new hooks once, and that startup prompt is not reported as blocked. Trust is kept in `~/.codex/config.toml` under `[hooks.state."/<session-flags>/config.toml:<event>:0:0"]` with a hash of the hook, so the same hooks are not asked about again. Never use `--dangerously-bypass-hook-trust`. With the user's permission, ten capture hooks were trusted on 14 December, which added ten such entries. Reports seen: SessionStart (only with the first prompt), UserPromptSubmit, PreToolUse, PostToolUse, PermissionRequest (with the command and Codex's reason), Stop (with the final message), Interrupt (for an interrupted turn and for a declined prompt) and SessionEnd. In a read-only sandbox Codex only asks when the model requests escalation. The payloads are in `tests/fixtures/codex-0.177.4-hooks.jsonl`.
- **Antigravity 1.5.30 under Core, verified on 13 December.** It reports its own status: `blocked` with kind `permission` for the folder trust prompt and for a command approval (`Approve Bash: chmod 600 nothing-here.txt`), then `working`, `done` and `idle`. At `done` the status message carries the final reply. Core refuses a send while it is blocked. Ten reopen cycles kept the same process, and `/quit` exits with code 0. Hooks in `<workspace>/.agents/hooks.json` ran with no separate trust step once the folder was trusted. They cannot go in `--settings`. Relay subscribes to SessionStart, PreInvocation, PostToolUse and Stop, never to PreToolUse, which would have to print a permission decision. Stop has no final message and no turn ID, and nothing fires when the user declines a prompt. The default mode is auto, which approves edits and safe commands without asking, so Relay always passes `--mode`. The payloads are in `tests/fixtures/antigravity-1.5.30-hooks.jsonl`. `agy usage` prints quota as plain columns, which the usage adapter can read.
- **Adapters.** `internal/providers/claude`, `codex` and `antigravity` each build the launch arguments and read hook payloads into `internal/events`. `relay hook <provider>` does nothing unless `RELAY_SESSION` is set, so a hook installed for every session of a provider stays out of sessions Relay did not start. Codex parsing follows its documentation and is not yet checked against live payloads.
- **What only the core reports.** An interrupted turn fires no hook in Antigravity: the core's turn event ends on `idle` where a finished turn ends on `done`. Declining a prompt fires no hook either. After `kill -9` no provider runs a hook, and the core reports `exited` with signal 9 for Claude Code, Codex and Antigravity alike. So Relay takes turn ends and exits from the core, and details from hooks.
- **Antigravity flickers at startup.** For about a second it reports `blocked` with kind `auth` ("Sign in required") while it loads its sign-in, then `idle`. Relay must wait before treating that one as needing attention.
- **Stalled viewer, verified.** `TestStalledViewerCannotHoldUpASession` attaches a viewer that stops reading and a subscriber that never reads. The session still printed 12 MB in 2.5 seconds and other clients were served.
- **Provider proofs.** `TestClaudeCodeReportsThroughRelay` and `TestAntigravityReportsThroughRelay` run the real tools through `relay hook` and both pass: one result stored once, ten reopen cycles on the same process with no new events, and an unexpected exit noticed. They need `RELAY_PROOF_DIR` and `RELAY_PROOF_AGY_DIR`, each naming a folder that tool already trusts. `storage.SessionEvents` returns everything filed under one Relay session.
- **Wails typed events, verified.** Wails 3.1.0 is in `go.mod` and its `wails3` tool is in `~/go/bin`. `internal/desktop` registers `relay:session-changed`, whose data is a `Session`, and `desktop.Watch` turns core changes into it. `tests/wailsproof` is a hidden app: its page reads the event through the generated types, the compiler rejects a misread field, and each session comes back to Go as the same typed value. Run it with `RELAY_PROOF_WAILS=1 go test ./tests/wailsproof/`. It needs npm and takes about 20 seconds. The Wails docs site refuses automated reads, so the API was checked against the module source and the `wails3 init -t react` template.
- **For the app build.** Wails expects the app's `main` package at the repository root with `//go:embed all:frontend/dist`, a `build/` folder and a Taskfile. Build with `-tags production` and macOS 13.0 as the deployment target, which is what Go 1.27 uses. Keep `cmd/relay` as the small hook reporter and ship it inside the app, so a hook never starts the window code.
- **Decisions.** Relay's own Codex hooks will need the user's trust once, at Codex's review prompt inside the session. Antigravity's hooks go in the global `~/.gemini/config/hooks.json` (recommended to the user on 14 December, not objected to), installed only after the user agrees in the app.
- `terminal.run` treats a bare first argument as a template name, so Relay must resolve the provider executable itself.

Milestone 1 is done for all three providers. Milestone 2, the native workspace, is under way: see the section below. Preserve the active session and deliver each result once. Never infer approval from terminal output.

## Native workspace · started 14 December 2026

Milestone 2 of the project plan is built and passes its tests. The user asked for everything to be finished without stopping, and approved the use of parallel agents.

- **Layout of the code.** `cmd/relay-desktop` is the app and `cmd/relay` the small hook reporter that ships inside it. `internal/app` puts the app together. `internal/desktop` holds the services the window calls (Sessions, Workspaces, Screens, Providers, Repositories) and the typed events. `internal/session` starts, resumes, restarts and ends provider sessions. `internal/workspace`, `internal/repo` (read-only Git) and `internal/storage` sit under them. `frontend/src` is the React window, and `frontend/src/design.css` is the approved design's stylesheet carried over as it was.
- **How a session runs.** Relay starts its own Herdr Core in `~/Library/Application Support/Relay/core`, apart from the user's. A session is a row in SQLite plus a terminal that carries the session ID as a label. The window shows the provider's own screen through xterm.js over the core's framed attach stream. Closing a view or the app never stops a program. The first message is stored with the session and typed once, when the provider first reports idle.
- **Build and check.** `make app` builds `bin/Relay.app`. `make check` formats, vets and type-checks. `make test` runs the Go and usage tests. `make window` runs the hidden window tests. `make preview` builds the window with demo data into `frontend/dist-preview` for a browser.
- **Hidden window tests.** `tests/appsmoke` runs the real app with its window hidden and drives the page with JavaScript. One test covers first launch, a new and an existing workspace, a session with a provider prompt, messages, rename, split, search, theme, ending, a killed program, Git changes with a diff, and quitting and reopening onto the same running programs. Another, `TestARealSessionFromABareEnvironment`, starts the app with the environment Finder gives, lets it start its own core and find Claude Code through the login shell, and checks one real result arrives in the database once. It needs `RELAY_PROOF_WAILS=1` and `RELAY_PROOF_DIR`.
- **Where the project lives.** Until 14 December it was in a folder a sync service manages, where the sync made numbered copies of build output and later put moved files back. It was moved out on 14 December and the workarounds in the Makefile were removed. Keep it out of synced folders.
- **Not done yet in the window.** Inbox, Usage, Autopilot, delegation, checkpoints and handoff are later milestones and are not in the sidebar until they work. Antigravity's hooks are not installed by the app yet. The position of the native window buttons over the sidebar has not been looked at on a real screen.

## State on 14 December 2026, end of day

Everything below is on `main`, and `make check`, `make test` and `make window` pass. `make app` builds and signs `bin/Relay.app`.

- **Usage.** `internal/usage` holds the limit rules in Go, mirrored from `frontend/usage/*.mjs`. Codex and Antigravity are read live every five minutes while the app is open (`codex app-server`, `agy usage --json`). Claude Code reports through `relay statusline claude`, verified in a real Relay session. That command also runs the user's own status line, so Clearance keeps working inside Relay sessions. The window has the Allowance card and the Usage page. A session whose provider is at 5% or less shows a notice with Review handoff.
- **Delegation and the Inbox.** `internal/task`, `relay task delegate|complete|block|fail`, `relay inbox`. In the window: a Delegate button, workers nested under their parent, a Delegations card and the Inbox page. One report makes one inbox item, and a late report from an old attempt is refused.
- **Ask me is the default.** With Autopilot off, a session's own `relay task delegate` starts nothing: it stores a request that waits in the Inbox for Approve or Decline. Delegating from the window's Delegate button is the person's yes already.
- **Checkpoints and handoff.** `internal/handoff`, `relay checkpoint save|list|show|ack`, and in the window a Checkpoint card with history, a Hand off dialog that shows the exact text and needs the release box ticked, and Review return on a parked session. A preview goes stale if Git or the checkpoints change before approval. When the latest checkpoint does not describe the folder as it is, Relay assembles one from Git before the preview. A return to a session whose program is still running and at rest is typed at once.
- **Autopilot.** `internal/autopilot`: the routing lists, "first model with room" (more than 5% of the limit in charge, and an unknown allowance counts as room), `relay task delegate --role feature|quick|hard|review`, handoff at the last 5% for sessions whose program is running, moving failed quick work to the Feature list and a failed feature up to the Hard list once, the stops, and a log. Quick work starts at medium thinking. The app runs it when limits are read, when a delegation reports and nothing else: no polling. The Autopilot page switches it per workspace and shows the routes with live allowances and today's log.
- **Autopilot brings work back.** A handoff Autopilot made because a provider was down to 5% leaves a watch on the limit that ran out. The work returns to the parked session when a verified reading of that very limit, taken after its reset and no more than ten minutes old, shows more than 10% left, no other limit of the provider is in the way, and the session that holds the work is running and at rest. The clock alone never does it, and a limit for one group of models is not watched: the person uses Review return. A return counts toward the three moves one piece of work gets.
- **Autopilot reviews features.** When a feature or hard task that Autopilot routed reports a result, a review is delegated from the Review list, never to the model that wrote the change. The reviewer answers with `relay task complete` or `relay task findings`: Relay acts on which command it was and never reads the text for a verdict. Findings are typed to the implementer once it is at rest, or start a new attempt when its program has gone, and its next result is reviewed again. Two failed rounds move the feature up to the Hard list once. Failing there stops with the findings left unread. Quick work and reviews are not reviewed. A review that fails stops the loop, and one that asks a question waits for the person.
- **One report per feature.** The implementer's result is in the Inbox as soon as it is given. When its review finds something, that result is withdrawn and the next one takes its place. A review's own report is filed as read once Autopilot has acted on it. The page lists only what Relay does.
- **A waiting message is typed at the end of a turn too.** Herdr Core types conditionally only into an idle or a working program, not into one that is done. Relay now asks what the program reports and types if it is still done. Before this, a return to a session that had finished a turn stayed untyped until the session was next idle.
- **A receiver is told who decided.** A handoff or return that Autopilot makes says so in the text the receiving session gets. Only one a person approved says "The person approved". A person cannot approve a preview Autopilot prepared: it is refused as stale.
- **Removing a workspace.** The x on a workspace's line in the sidebar takes it out of Relay after a confirmation, and only once its sessions are ended. The folder is never touched and the rows stay stored, so opening the folder again brings the same workspace back with Autopilot off.
- **Moving a failed feature up starts a new delegation** on a new branch and worktree. The failed attempt's partial work stays on its own branch for reference.
- **Antigravity hooks.** The New session form offers to add Relay's entry to `~/.gemini/config/hooks.json`. It is written only on that click and other entries are kept.
- **If Relay cannot start**, for example with Herdr Core missing, a dialog says why.
- **Repository layout.** The review pages moved to `docs/review` and the approved design choices to `docs/design`.
- On 14 December three status line tests briefly ran the user's real Clearance status line with test data, before they were given a home folder of their own. Real sessions overwrite those readings.

### Seen on a real screen, 14 December
The built app was opened and driven through macOS, not only in hidden tests: first launch, the New workspace dialog, a real Claude Code session that answered, quit and reopen onto the same running session, the live limits of all three providers on the Usage page, the Autopilot and Inbox pages, and both themes. Claude Code's own "trust this folder" prompt showed as Needs approval, and declining it showed as Stopped. What was off and is fixed:
- The window buttons sat 11 points above the name. The window now uses the taller title bar (`MacTitleBarHiddenInsetUnified`), which centres the buttons 26 points from the top, and the name sits on that line.
- A `select` drew the system's glossy button in WKWebView. Choosers are now drawn the same in every web view.
- Claude Code paints a bar behind a sent message in bright black, and dims text by half. The bar is now quiet, the terminal keeps a contrast floor, and dimmed plain text uses the design's quiet colour, which was unreadable on Paper before.
- The New session form did not take the cursor after another workspace was opened.

### The rest seen on a real screen, 14 December, later
The screens that had only been checked in the browser preview were driven in the built app with a scratch Git folder and two real Claude Code sessions, both left at Claude Code's own "trust this folder" prompt: the x that removes a workspace and its dialog, the Delegate dialog, the Hand off dialog with its preview, split view, the hidden sidebar and a narrow window. The remove and Delegate dialogs were right as they were. What was off and is fixed, each with a check in `tests/appsmoke`:
- In a window 980 points wide or less the design hides its drawn window buttons, and the app lost the room it keeps for the real ones, so the name slid under them. The room now stays at every width and the sidebar keeps the width its top line needs.
- With the sidebar hidden the window buttons sat 10 points above the toolbar's line. The page now fills the window in that state, which puts the toolbar's middle on the buttons' line.
- In a split the pane with the Focus button had a taller heading, so the two screens started at different heights, and a provider's name wrapped in a narrow pane. A divider was left in the toolbar with no Delegate button beside it.
- Switching the theme with a session open left its screen in the old theme's page and text colours. The page's theme class was set after the screen had read its colours.
- The Hand off form opened with the focus on its close button. It now opens on Preview handoff.
- The release box in the handoff preview was the system's grey block with no edge. Tick boxes are now drawn by the page in both themes.
- A long line in the message field of a narrow pane was cut mid-letter. It now ends in dots.

The hidden window tests can now size the window: the test app answers `/__smoke/size`.

### Real workers stop at their provider's own prompt, 14 December
`TestARealWorkerReportsWithoutThePerson` in `tests/delegation` delegates one small task to a real worker and answers none of its prompts. What it showed:
- **Claude Code, reading only (plan mode):** reported by itself. On this Mac plan mode follows auto mode, which let the report command run. Elsewhere it may ask.
- **Claude Code, writing (acceptEdits, own worktree):** made its change, then stopped at Claude Code's prompt for `relay task complete`. It did not ask to trust the worktree folder.
- **Codex, reading only:** stopped at Codex's "Trust this folder?" prompt in a folder Codex did not know. The core reports no status for that prompt, so the window does not say Needs approval. Each worktree is a new folder.
- **Antigravity, reading only (plan):** did the task, then stopped at its "Run this command?" prompt for the report command. That prompt offers to always allow commands that start with the reporter's path.

So delegation with the real tools works with the person answering one prompt per worker in the session, and Autopilot is not hands-free with them. Relay never answers these prompts. Nothing is known yet that would spare Codex's folder trust prompt or Antigravity's prompt for the report command.

**Claude Code's report command is allowed ahead of time.** On 14 December the person decided that Relay adds one allow rule to the settings file it passes to every Claude Code session it starts, in Ask me and Autopilot alike: `Bash('<reporter>' task *)`. It is in `claude.Settings`. What was tried with Claude Code 2.1.346 and `claude -p` in manual mode:
- Without the rule the command is refused. With it the command runs, in manual and in acceptEdits mode.
- The rule has to carry the reporter quoted as a task's brief writes it. An unquoted rule misses a path with a space in it. A path with an apostrophe in it works too.
- The rule lets nothing else through: the same command followed by `&&`, `;` or a pipe to another command is refused, and so is one with a command substitution in its text.
- `TestARealWorkerReportsWithoutThePerson` with a real worker that writes now passes: it made its change and reported with no prompt answered.
- A real worker that only reads runs in plan mode, and there it stopped once at Claude Code's own "Would you like to proceed?" after writing a plan, and did not report. The rule does not change that. Earlier the same day such a worker reported by itself. So a read-only Claude Code worker may still wait for the person.
- The rule also covers `relay task delegate`. With Autopilot off that only files a request in the Inbox. With Autopilot on it starts the delegation, which is what Autopilot is for.

### Final review by Codex Astra, 14 December
Astra (gpt-6.3-astra, high thinking, read-only sandbox) reviewed the repository before publication, security included. It found no key, password or token in the tree or the history. Each finding was checked against the code. What held up and was fixed, each with a test:
- **A delegation that only reads could be given a mode that edits**, in the workspace folder itself, while the Inbox called it read only. `task.Request.mode` now refuses that for Delegate and Propose alike, and the Inbox shows a mode a request names. An Autopilot handoff from a session that could only read now starts the receiver in its own mode for reading (`autopilot.receiverMode`).
- **A conversation ID from a report went back to the provider's program unchecked** when a session was resumed, last on Codex's command line, where an ID that reads as an option would be one. `events.SafeID` is applied when a report is taken and again in each provider's `Argv`, and `storage.Conversation` counts only reports from the session's own provider.
- **Looking at a folder could run programs its Git settings name.** Relay's read-only Git commands now switch off the file system monitor, hooks, external diffs and text converters. A new file that is a link is not followed, and a pipe is not opened: reading one never ended.
- **Routing took a provider that is not installed to have room.** `autopilot.PickAmong` passes it over.
- **A parked session's terminal still took typing.** `Screens.Type` refuses it and the window makes that screen read-only.
- **Claude Code's limits were stored for any session name.** They are taken only from a Claude Code session Relay started that has not ended.
- **A return could weigh a refilled limit of one account against the room left on another.** With another account signed in, the return is the person's.
- **A review that was being started when the app stopped was never started.** The claim is freed when the app starts.
- **Files.** The settings file and the Antigravity hooks file are written through a new, exclusively created file each time. The hooks file keeps its permissions and stays a link if it is one, a file that holds `null` no longer crashes the install, and an entry named `relay` that Relay did not write is refused. Only a socket is cleared out of the notify socket's way. The database is its owner's alone, and a negative schema version is refused and not a crash.
- **Wording.** The Autopilot page says that Relay itself never merges, pushes or deletes and that a worker's provider mode decides the rest, and that a delegation that names its provider is not routed or reviewed. README has a section on what Relay is not.

What was checked and left as it is, and why:
- **Sessions can reach Relay's database and sockets.** True, and by design: every session runs as the person, and a reporter has to reach the store. Isolating sessions would take a broker process that alone holds them. README now says Relay is not a sandbox.
- **The allow rule covers `relay task delegate`.** The person chose `task *` knowing that. See above.
- **A worker's second report is accepted after its result was sent back.** That is the review loop: the same worker is told to fix and report again with the same command.
- **A review's findings are typed to the worker as instructions.** That is what the loop is for. README names it as text a model reads.
- **Three schemas from development builds cannot be opened.** They were never published and no one else ran them.
- **A clean filter in a folder's Git settings, and its checkout hook on a new worktree, still run.** Git gives no general switch for the first, and the second happens only when the person or Autopilot starts a worker that writes. README says so.

Known limits the review named, not fixed:
- In the review loop a step is claimed or settled before what follows it succeeds. A storage error or a stop between the two leaves the feature with its result or the findings in the Inbox for the person, and nothing tries again.
- A waiting message is typed after asking the program's state, as two steps. A program that changes state between them is typed to anyway. A prompt a provider does not report, as with Codex's folder trust, is one Relay cannot see.
- A handoff Autopilot makes from a session in Ask before edits starts the receiver in a mode that accepts edits: Codex and Antigravity have no mode that asks before each edit.

Personal details: the hook fixtures' identifiers were replaced in the tree. On 14 December, at the person's choice, the whole history was then replaced by a single commit and every earlier object was pruned from the repository, so no earlier commit, with its identifiers or its former author address, is left to publish. `docs/review/Relay-review.json` holds the person's own review notes word for word, and whether to publish that file is their call.

### Not verified
- On a real screen the Delegate and Hand off dialogs were opened and read, not carried out: no real delegation or handoff was started from them. A handoff's text names the sender by its provider's short name ("the claude session"), which is what the receiving model is told and was left as it is.
- Handoff and Autopilot were tested with stand-in providers only. Real Claude Code and Antigravity sessions were proven for start, first message, report and limits. Whether a real read-only reviewer may read a worktree outside its own folder without its provider asking is unknown.
- Claude Code's limits are read only while a Claude session runs a turn. A parked Claude session may give no fresh reading after its reset, and then Autopilot does not bring the work back by itself: Review return still does.
- Limits kept for one group of models, as Antigravity has, are not watched for a return. Those returns are made by hand.
- Relay's own Codex hooks need the user's trust once at Codex's review prompt inside the session.
- Safari, Firefox and a real screen reader were not tried. Windows and Linux are untouched.

### Still to do
- Try handoff and Autopilot with the real tools, now that a Claude Code worker that writes reports by itself. Decide what a read-only Claude Code worker should run in, since plan mode can stop at its own plan prompt.
- While a session that should hand off is still in a turn, each pass stores another preview that is never approved. They are harmless and never shown, and could be reused.
- Nothing for signing: on 14 December the user decided to publish the source only, with no built app. People build it with `make app`, which signs the bundle ad hoc for their own Mac, so a Developer ID and notarising are not needed. A fresh clone was checked to pass `make check`, build the app and pass `make test` and `make window`.
- The source is under the MIT licence (`LICENSE`). On 14 December, at the user's choice, every commit's author address was rewritten to their GitHub no-reply address, and the repository's own Git setting uses it for new commits. Later that day the history became a single commit. Nothing had been pushed before that.
- Name and icon clearance before any public release.

## Verification at handoff

On 13 December the redesigned pages were checked in headless Chrome: 48 flow checks on the workspace at desktop width and nine at phone width, six on the usage page and seven on the build plan, with no console errors. They cover themes, workspace creation, the first session, delegation, Inbox, handoff, return, approvals, helpers, limits, Autopilot, split view, search, the status key and narrow windows. All seventeen tests passed with `node --test frontend/usage/*.test.mjs`. Module syntax checks and `sh -n review.command` passed. The copies of the usage, limit and return rules embedded in the pages match their source files.

For the Go code run `gofmt -l .`, `go vet ./...` and `go test -race ./...` from the Relay folder. On 13 December all three were clean with Go 1.27.5, and `TestCoreRecovery` passed three times in a row under the race detector. The module path `github.com/AMohamed0/relay` is assumed from the Clearance repository's owner.
