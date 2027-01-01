# Codex parity ledger

Taken from codex-cli 0.177.4 (source tag rust-v0.177.4) on 2026-12-16. Statuses were checked against Relay's code on the feat/provider-commands branch.

## Commands

| ID | Item | What the CLI does | How Relay does it | Status | Note |
|---|---|---|---|---|---|
| CX-CMD-001 | Command popup rules | Popup opens when the first token starts with `/`; case-insensitive exact-or-prefix match on names and aliases (`clean`, `pet`, `remote`, `cwd`); built-ins in fixed order; `debug-*` and `/apps` typed only; tier commands follow `/model`; `/goooal` resolves to `/goal`; commands not allowed during a turn are queued. | Relay does this itself: one menu of Codex and Relay commands, prefix match on the full name. | partial | Relay and skill commands are mixed in; no CLI order, no queueing of busy commands, unknown names are refused instead of left in the draft. |
| CX-CMD-002 | `/model` | "choose what model and reasoning effort to use": model list, then an effort list for the chosen model. | `model/list`, then `thread/settings/update {model, effort}`. Relay has a `/model` picker and a separate `/effort` picker. | partial | No two-step popup, no descriptions, no default-effort mark; launch effort limited to low to xhigh. |
| CX-CMD-003 | Service tier commands (`/fast`) | One bare command per tier of the current model, toggles the tier with an info message. | `thread/settings/update {serviceTier}`. Relay offers `/fast` with an on, off picker. | partial | CLI form is a bare toggle, not an on, off choice. |
| CX-CMD-004 | `/presets` | "run or save reusable prompts and slash commands": quick-dial menu of numbered saved inputs with save, edit, delete and a leader key. | Config `quick_dials` via `config/value/write`; recall submits the text. | done | Runs in Codex's own program, out of sight, and its screen is drawn as a panel. |
| CX-CMD-005 | `/daybreak` | "turn Daybreak on or off", errors when the account is not eligible. | Preference saved locally; eligibility from `model/list`; program sent on `turn/start`. | partial | Offered, and runs the same way as Codex's other screens, but not tried here: it changes the account's setting. |
| CX-CMD-006 | `/ide` | "include current selection, open files, and other context from your IDE". | No app-server route: local IPC to the editor extension. Relay could add its own context with `turn/start`. | partial | Offered, and runs the same way as Codex's other screens, but not tried here: it needs an editor with the extension. |
| CX-CMD-007 | `/permissions` | "choose what Codex is allowed to do": popup "Update Model Permissions" with Ask for approval, Approve for me, Full Access, Read Only and custom profiles. | `permissionProfile/list`, then `thread/settings/update {permissions, approvalPolicy, approvalsReviewer}`. | partial | The four presets work, with the "Enable full access?" confirmation; custom profiles from config are not listed. |
| CX-CMD-008 | `/keymap` | "remap TUI shortcuts", with a debug view. | Relay does this itself: saved key settings. | done | Runs in Codex's own program, out of sight, and its screen is drawn as a panel. |
| CX-CMD-009 | `/vim` | "toggle Vim mode for the composer". | Relay does this itself in the message box. | declined | Relay does not need Vim keys, decided on 31 December 2026. |
| CX-CMD-010 | `/setup-default-sandbox` | "set up elevated agent sandbox" (Windows only). | `windowsSandbox/*`. | done | Not offered on a macOS release build; nothing to match. |
| CX-CMD-011 | `/experimental` | "toggle experimental features": checkbox list of beta features. | `experimentalFeature/list`, `experimentalFeature/enablement/set`. | done | Runs in Codex's own program, out of sight, and its screen is drawn as a panel. |
| CX-CMD-012 | `/approve` | "approve one retry of a recent auto-review denial": popup of recent denials. | `thread/approveGuardianDeniedAction`; denials from `item/autoApprovalReview/completed`. | done | Tracks auto-review denials from item/autoApprovalReview/completed and approves retry via thread/approveGuardianDeniedAction. |
| CX-CMD-013 | `/memories` | "configure memory use and generation": memories settings view. | `memory/status`, `memory/reset`, `thread/memoryMode/set`. | done | Interactive /memories card via memory/status with Enable, Disable (thread/memoryMode/set) and Reset (memory/reset). |
| CX-CMD-014 | `/skills` | "use skills to improve how Codex performs specific tasks": list and enable or disable skills. | `skills/list`, `skills/config/write`. Relay `/skills` lists names and runs one. | done | Runs in Codex's own program, out of sight, and its screen is drawn as a panel. |
| CX-CMD-015 | `/import` | "import setup, this project, and recent chats from Claude Code": migration wizard. | `externalAgentConfig/detect`, `externalAgentConfig/import`. | done | Runs in Codex's own program, out of sight, and its screen is drawn as a panel. |
| CX-CMD-016 | `/hooks` | "view and manage lifecycle hooks": hooks browser with enable and disable. | `hooks/list`, changes with `config/batchWrite`. Relay prints a text list. | done | Runs in Codex's own program, out of sight, and its screen is drawn as a panel. |
| CX-CMD-017 | `/review` | "review my current changes and find issues": "Select a review preset" with base branch (searchable), uncommitted changes, a commit (last 100), custom instructions. | `review/start {threadId, target}`; branch and commit lists from local git. Relay takes `--base` and `--commit` text flags. | done | Runs in Codex's own program, out of sight, and its screen is drawn as a panel. With instructions, `--base` or `--commit` Relay starts the review itself. |
| CX-CMD-018 | `/rename` | "rename the current thread". | `thread/name/set`. Relay `/rename` renames the Relay session. | done | Runs in Codex's own program, out of sight, and its screen is drawn as a panel. Offered as `/provider:rename`, since Relay's `/rename` names the Relay session. |
| CX-CMD-019 | `/new` | "start a new chat during a conversation". | `thread/start` in the same app-server. Relay starts a new Relay session and process. | partial | New process instead of a new thread; no name argument. |
| CX-CMD-020 | `/archive` | "archive this session" with a confirmation. | `thread/archive`, `thread/unarchive`. | done | Confirmation card before thread/archive, plus /archive unarchive via thread/unarchive. |
| CX-CMD-021 | `/delete` | "permanently delete this session" with a confirmation. | `thread/delete`. | done | Confirmation card before thread/delete. |
| CX-CMD-022 | `/resume` | "resume a saved chat": full-screen picker with search, preview and pages. | `thread/list`, `thread/read`, `thread/resume`. Relay `/resume` opens its own session search. | partial | Lists the threads Codex keeps for the folder, with search, and carries one on in a new session; no preview or paging, and a thread open in another program is refused by Codex. |
| CX-CMD-023 | `/fork` | "fork the current chat". | `thread/fork {threadId}`. | partial | `/fork` starts a new session on the copy `thread/fork` makes; no name argument. |
| CX-CMD-024 | `/worktree` | "start or continue a conversation in a new worktree" (gated). | Local git, then `thread/start {cwd}`. Relay has its own worktree feature. | missing | |
| CX-CMD-025 | `/app` | "continue this session in the Desktop app". | No app-server route: opens a `codex://` link. | partial | Offered, and runs the same way as Codex's other screens, but not tried here: it opens the desktop app. |
| CX-CMD-026 | `/init` | "create an AGENTS.md file with instructions for Codex": submits a canned prompt. | `turn/start` with the CLI's init prompt text. | done | |
| CX-CMD-027 | `/config` | "configure Codex preferences": config panel, works while disconnected. | `config/read`, `config/value/write`, `config/batchWrite`. Relay `/settings` opens Relay settings. | done | Runs in Codex's own program, out of sight, and its screen is drawn as a panel. |
| CX-CMD-028 | `/compact` | "summarize conversation to prevent hitting the context limit", with a "Compacting" indicator. | `thread/compact/start`; Relay shows a note when it finishes. | partial | No "Compacting" indicator while it runs. |
| CX-CMD-029 | `/recap` | "summarize the current conversation now": loading row, then a recap cell. | Ephemeral `thread/start` plus `turn/start` with the recap prompt. | done | Runs an ephemeral forked recap turn and renders the Recap card. |
| CX-CMD-030 | `/plan` | "switch to Plan mode"; with text sends the task in plan mode. | `thread/settings/update {collaborationMode}`. Relay offers `/plan`, `/plan task` and `/default`. | done | |
| CX-CMD-031 | `/voice` | "start or stop voice; use /voice settings to choose a voice". | `thread/realtime/*`, `account/voiceSettings/*`. | partial | /voice and F8 dictate into the message box through Claude Code, or Apple; Codex realtime voice calls and /voice settings remain open. |
| CX-CMD-032 | `/goal` | "set or view the goal for a long-running task": goal menu and editor. | `thread/goal/get`, `set`, `clear`. Relay `/goal` prints notes. | done | Interactive /goal card with Pause/Resume/Clear buttons and live Goal indicator around the box. |
| CX-CMD-033 | `/agents` | "open the agent command center". | `thread/loaded/list`, `thread/list`, `threadSection/*`. | done | Agent command center card via thread/loaded/list with Inspect actions. |
| CX-CMD-034 | `/dot` | "open your Dot conversation" (feature off). | Separate Dot transport. | done | Not offered on a macOS release build; nothing to match. |
| CX-CMD-035 | `/side` (`/btw`) | "start a side conversation" in a side pane. | `thread/fork` with side presentation. | done | Ephemeral forked side conversation via thread/fork streamed into a /side card. |
| CX-CMD-036 | `/copy` | "copy the last response or part of it": picker for whole reply or code blocks. | Relay does this itself; `/copy` copies the last reply. | partial | No picker for code blocks. |
| CX-CMD-037 | `/export` | "export the conversation as markdown" to a path. | Relay does this itself from `thread/turns/list`. | done | Exports turns from thread/turns/list as Markdown inside the session folder without overwriting. |
| CX-CMD-038 | `/raw` | "toggle raw scrollback mode for copy-friendly terminal selection". | No route: terminal-only. | impossible | Terminal scrollback feature with no window meaning (research 7); Relay text is always selectable. |
| CX-CMD-039 | `/tui` | "choose the TUI mode for the next launch". | No route: terminal-only. | impossible | Picks the terminal renderer only (research 7); Relay has no terminal screen to choose. |
| CX-CMD-040 | `/diff` | "show git diff (including untracked files)" in a full-screen pager. | Local git; `turn/diff/updated`. Relay `/diff` shows changed files in the inspector. | partial | No full diff pager with untracked files. |
| CX-CMD-041 | `/mention` | "mention a file": inserts `@` and opens the file popup. | Relay does this itself. | missing | |
| CX-CMD-042 | `/status` | "show current session configuration and token usage": status card and a limits refresh. | `thread/read`, `account/read`, `account/rateLimits/read`, `config/read`. Relay prints one note line. | done | Runs in Codex's own program, out of sight, and its screen is drawn as a panel. |
| CX-CMD-043 | `/daemon` | "Manage the local background server". | Local daemon control. | partial | Offered, and runs the same way as Codex's other screens, but not tried here: it changes the person's own background server. |
| CX-CMD-044 | `/rc` (`/remote`) | "manage remote control for the local background server", pairing code. | `remoteControl/*`. | partial | Offered, and runs the same way as Codex's other screens, but not tried here: it lets other devices in. |
| CX-CMD-045 | `/warnings` | "view retained warnings and diagnostic details". | Keep `warning`, `configWarning`, `deprecationNotice`, `guardianWarning`. | partial | A card lists the warnings Codex sent in this session; no details view per warning. |
| CX-CMD-046 | `/cd` | "change the current working directory" (bare goes to `~`). | `thread/settings/update {cwd}` or a fork. | done | Validates directory and updates thread cwd via thread/settings/update. |
| CX-CMD-047 | `/pwd` (`/cwd`) | "show the current working directory". | Relay shows the thread's cwd. | done | |
| CX-CMD-048 | `/usage` | "view account usage or use a usage limit reset": usage menu, daily, weekly, cumulative. | `account/usage/read`, `account/rateLimits/read`, `account/rateLimitResetCredit/consume`. Relay `/usage` opens its own limits view. | done | Runs in Codex's own program, out of sight, and its screen is drawn as a panel. |
| CX-CMD-049 | `/debug-config` | "show config layers and requirement sources for debugging". | `config/read {includeLayers}`, `configRequirements/read`. | missing | |
| CX-CMD-050 | `/title` | "configure which items appear in the terminal title". | Relay does this itself for the window title. | done | Interactive /title configuration card updating Around.Title. |
| CX-CMD-051 | `/statusline` | "configure which items appear in the status line": multi-select picker. | Relay does this itself; saved like `tui.status_line`. | done | Interactive /statusline configuration card updating Around.Items. |
| CX-CMD-052 | `/theme` | "choose a syntax highlighting theme". | Relay does this itself. Relay `/theme` opens its own themes and wallpapers in Settings. | done | Runs in Codex's own program, out of sight, and its screen is drawn as a panel. Offered as `/provider:theme`. The list with its preview is shown as Codex lays it out. |
| CX-CMD-053 | `/pets` (`/pet`) | "choose or hide the terminal pet". | Relay does this itself. | partial | Offered. Codex answers that its terminal cannot show pets, as the hidden one draws no pictures. |
| CX-CMD-054 | `/mcp` | "list MCP tools; /mcp verbose or /mcp login <name>". | `mcpServerStatus/list`, `mcpServer/oauth/login`. Relay lists servers and tools. | done | Interactive /mcp card with Login (mcpServer/oauth/login) and Reload MCP (config/mcpServer/reload). |
| CX-CMD-055 | `/apps` | "manage apps", typed only. | `app/list`, `app/installed`, `app/read`. Relay lists installed apps. | partial | Relay shows it in the menu; list of installed apps only. |
| CX-CMD-056 | `/plugins` | "browse plugins": list or cloud plugin popup. | `plugin/list`, `installed`, `install`, `uninstall`, `marketplace/*`. Relay lists installed plugins. | done | Interactive /plugins card with Browse (plugin/list), Install and Uninstall. |
| CX-CMD-057 | `/logout` | "log out of Codex". | `account/logout`. | done | Calls account/logout and reports sign-out. |
| CX-CMD-058 | `/quit` (`/exit`) | "exit Codex". | Close stdin. Relay opens its end-session review. | partial | Asks through Relay's review instead of quitting. |
| CX-CMD-059 | `/feedback` | "send logs to maintainers or save a ZIP": category and note. | `feedback/upload`, `feedback/save`. | done | Runs in Codex's own program, out of sight, and its screen is drawn as a panel. |
| CX-CMD-060 | `/rollout` | "print the rollout file path" (debug builds only). | `thread.path`. | done | Not offered on a macOS release build; nothing to match. |
| CX-CMD-061 | `/ps` | "list background terminals". | `thread/backgroundTerminals/list`. | done | |
| CX-CMD-062 | `/stop` (`/clean`) | "stop all background terminals". | `thread/backgroundTerminals/clean`. | done | |
| CX-CMD-063 | `/clear` | "clear the terminal and start a new chat". | `thread/start`. Relay `/clear` starts a new Relay session. | partial | New process instead of a new thread; no name argument. |
| CX-CMD-064 | `/test-approval` | "test approval request" (debug builds only). | None. | done | Not offered on a macOS release build; nothing to match. |
| CX-CMD-065 | `/subagents` | "switch between this session's subagents": agent picker. | `thread/loaded/list`, `thread/read`. Relay nests helper output under the delegating step. | done | Interactive /subagents card with Inspect (thread/read) and Alt+Left/Right cycling. |
| CX-CMD-066 | `/debug-m-drop` | "DO NOT USE": stub message "Memory maintenance". | None. | done | Hidden stub; nothing to match. |
| CX-CMD-067 | `/debug-m-update` | "DO NOT USE": stub message "Memory maintenance". | None. | done | Hidden stub; nothing to match. |
| CX-CMD-068 | Custom prompts | Not in 0.177.4: no `~/.codex/prompts` loader; reusable prompts moved to `/presets`. | None needed. | done | Not in this CLI version; nothing to match. |
| CX-CMD-069 | Plugin mentions | `@plugin` and `$plugin` mentions through the mentions popup. | `plugin/installed`; input `{type: mention, path: plugin://...}`. | missing | |
| CX-CMD-070 | App mentions | `$app` mentions of connectors. | `app/list`; input `{type: mention, path: app://...}`. | missing | |
| CX-CMD-071 | MCP tools and resources | No slash command per MCP prompt; `/mcp` lists; resources readable. | `mcpServerStatus/list`, `mcpServer/resource/read`, `mcpServer/tool/call`. | partial | Resources cannot be read or attached. |

## Input

| ID | Item | What the CLI does | How Relay does it | Status | Note |
|---|---|---|---|---|---|
| CX-IN-001 | `/` popup | Popup above the box; Tab completes a unique prefix and adds a space; Enter on a highlighted row runs it; Esc dismisses until the token changes; argument completion for commands with arguments. | Relay does this itself with its own command list. | partial | No argument completion except choice pickers; unknown names refused. |
| CX-IN-002 | `@` mention | Tabs for plugins, files and skills; fuzzy file search over the cwd; a picked file becomes plain path text (quoted if it has spaces). | `fuzzyFileSearch {query, roots}`; path inserted as text. Relay lists files with `ComposerFiles` and sends a chip as a `mention` item. | partial | Ranking is Relay's own; chip instead of plain path text; no plugin or skill tabs. |
| CX-IN-003 | `$` mention | Lists skills and apps, usage ranked; inserts `$name` and adds a `skill` or app `mention` item. | `skills/list`, `app/list`; `turn/start` with text and a `skill` item. Relay's `$` menu filters on a skill category Codex never gets. | partial | `$` offers the skills Codex lists, and a picked one goes as a skill input; apps and plugins are not offered. |
| CX-IN-004 | `$` skills popup | Typing `$` opens the skill popup with fuzzy match; picking binds the skill path. | `skills/list {cwds}`; input `{type: skill, name, path}`. Relay sends skill items from `/name` and from chips. | partial | Skills from `skills/list`, filtered by what is typed; not fuzzy. |
| CX-IN-005 | `!` shell command | Typed leading `!` switches to shell mode ("Shell mode", prompt glyph `!`); Enter runs the line as a user shell command shown as an exec cell; queued while busy. | `thread/shellCommand {threadId, command}`. | partial | Runs through `thread/shellCommand`; a pasted `!` also starts shell mode, and the prompt glyph does not change. |
| CX-IN-006 | Image paste | Ctrl+V reads a clipboard image into an `[Image #N]` placeholder; a pasted image path attaches too; "Paste pending." while staging. | `turn/start` input `localImage` or `image` data URL. Relay pastes, drops and attaches PNG, JPEG, GIF, WebP as data URLs. | partial | Chips instead of positional `[Image #N]`; Cmd+V not Ctrl+V; pasted image paths stay text. |
| CX-IN-007 | Drag and drop | Dropping a file pastes its path; image paths attach as images. | Same as image paste. Relay attaches dropped files. | done | Text goes inside the message under its name, and office documents as Markdown. A workspace file goes by its path, and any other as a copy whose path Codex is told. |
| CX-IN-008 | Large paste placeholder | Over 1000 characters becomes `[Pasted Content N chars]`, expanded on submit, removed by one Backspace. | Relay does this itself; full text goes in the text item. | done | |
| CX-IN-009 | Multi-line | Newline with Shift+Enter, Alt+Enter, Ctrl+J, Ctrl+M; blockquote `>` continues on paste. | Relay does this itself. | partial | Shift+Enter, Alt+Enter and Ctrl+J; not Ctrl+M, and a pasted blockquote does not continue. |
| CX-IN-010 | Queue while a turn runs | Tab queues; shown under "Queued follow-up inputs"; sent in order after the turn; Alt+Up pulls the last one back; slash commands queue too. | Client queue or `thread/queue/add`. Relay drafts go to `thread/queue/add`; plain text goes to `turn/start`. | partial | Tab queues through `thread/queue/add`, the queue is shown as `Queued follow-up inputs` and a message can be taken back; slash commands do not queue and a queued message is not edited in place. |
| CX-IN-011 | Steer a running turn | Enter while a turn runs steers with `turn/steer` and `expectedTurnId`, falls back to the queue when not steerable; preview row. | `turn/steer`. Relay Steer button and Option+Enter use it; plain Enter uses `turn/start`. | partial | Enter steers with `turn/steer` and falls back to the queue; a message Codex had not read when it was stopped is shown in a notice; no preview row. |
| CX-IN-012 | History recall | Up and Down at the first or last line recall prompts from `~/.codex/history.jsonl` plus this session. | Relay keeps 10 prompts per session in memory. | done | |
| CX-IN-013 | History search | Ctrl+R reverse search, Ctrl+S forward; footer `reverse-i-search`; Enter accepts, Esc restores. | Relay does this itself. | done | |
| CX-IN-014 | Esc Esc edit previous | Empty box: Esc primes, second Esc browses past prompts; Enter reverts the thread before that turn and puts the prompt back (files untouched). | `thread/revert {threadId, beforeTurnId}`. | partial | Esc twice lists the person messages and Enter reverts to before the picked one with the prompt back in the box, which must be one that started a turn; no transcript browsing and no priming hint. |
| CX-IN-015 | Fork from a point | `/fork` the whole thread or fork at a turn. | `thread/fork {lastTurnId or beforeTurnId}`. | missing | |
| CX-IN-016 | External editor | Ctrl+G opens `$VISUAL` or `$EDITOR` on the draft. | Relay does this itself. | missing | |
| CX-IN-017 | Prompt predictions | Not used by the 0.177.4 TUI. | `thread/prediction/request` exists. | done | Not in this CLI version; nothing to match. |
| CX-IN-018 | Voice | `/voice`, F8 and F9; live voice strip. | `thread/realtime/*`. | partial | /voice, F8 and mic button dictate into the box; realtime voice strip remains open. |
| CX-IN-019 | Audio attachments | Not a TUI feature; protocol allows audio input. | `localAudio` or `audio`. Relay accepts audio files and sends them. | partial | Relay offers what the CLI does not. |
| CX-IN-020 | Undo and redo | Alt+Z (Cmd+Z, F7) undo, Shift for redo; kill buffer survives submit. | Relay's own history of the draft. | partial | Cmd+Z and Ctrl+Z; no Alt+Z or F7; kill buffer not kept. |
| CX-IN-021 | Vim mode | `/vim` gives normal, insert, operator, text-object and search modes. | Relay does this itself. | declined | Relay does not need Vim keys, decided on 31 December 2026. |
| CX-IN-022 | Quick dials | Numbered saved prompts through `/presets` and a leader key. | Config plus local recall. | missing | |
| CX-IN-023 | Side conversation | `/side` or Ctrl+/ opens an ephemeral side chat. | `thread/fork` side presentation. | done | /side, /btw and Ctrl+/ open an ephemeral side conversation card. |
| CX-IN-024 | IDE context | `/ide` attaches editor selection and open files. | Local IPC. | missing | |
| CX-IN-025 | Question draft recovery | Unsent answers to a question go into the box as blockquotes when the question goes away. | Relay does this itself. | missing | |
| CX-IN-026 | Startup draft | Typing allowed while the thread starts; one submit is held and sent when ready. | Relay holds messages until ready. | done | |
| CX-IN-027 | Message trimming | Leading and trailing whitespace trimmed on submit. | Relay does this itself. | partial | Relay sends text as typed. |

## Keys

| ID | Item | What the CLI does | How Relay does it | Status | Note |
|---|---|---|---|---|---|
| CX-KEY-001 | Ctrl+C | Interrupts a turn; idle, first press shows "⌃c again to quit", second quits; cancels popups. | `turn/interrupt`. Relay has a Stop button and `/interrupt`. | done | |
| CX-KEY-002 | Ctrl+D | Quits on an empty box. | Close stdin. | impossible | Terminal exit key; a window closes instead. Relay offers `/end`. |
| CX-KEY-003 | Ctrl+V, Ctrl+Alt+V | Paste an image from the clipboard. | Image input. Relay takes Cmd+V. | partial | Cmd+V only. |
| CX-KEY-004 | Shift+Tab | Cycles collaboration mode Default and Plan. | `thread/settings/update {collaborationMode}`. | done | |
| CX-KEY-005 | Esc while working | Interrupts the running turn. | `turn/interrupt`. | done | |
| CX-KEY-006 | Esc Esc on empty box | Edit previous message (backtrack). | `thread/revert`. | done | |
| CX-KEY-007 | Alt+Left, Alt+Right | Previous or next agent thread on an empty prompt. | `thread/read` of subagent threads. | done | Alt+Left and Alt+Right on an empty box cycle subagent views via /subagents. |
| CX-KEY-008 | `/` at token start | Opens the slash popup. | Relay does this itself. | done | |
| CX-KEY-009 | `!` at token start | Shell mode. | `thread/shellCommand`. | done | |
| CX-KEY-010 | `@` at token start | File and plugin mention popup. | `fuzzyFileSearch`. Relay opens its file menu. | partial | Relay's own file list; no plugins. |
| CX-KEY-011 | `$` at token start | Skill and app mention popup. | `skills/list`, `app/list`. | done | |
| CX-KEY-012 | Ctrl+T | Open the full transcript pager with details. | Relay does this itself. | missing | |
| CX-KEY-013 | F3 | Find in transcript. | Relay find bar and `/find`. | partial | Different key. |
| CX-KEY-014 | F4 | Inspect activity. | Relay inspector. | partial | No F4 key. |
| CX-KEY-015 | F2 | Open warnings. | Relay does this itself. | done | |
| CX-KEY-016 | Ctrl+G | External editor. | Relay does this itself. | missing | |
| CX-KEY-017 | Ctrl+O | Copy the last response. | Relay `/copy`. | partial | No key. |
| CX-KEY-018 | Ctrl+L | Clear the terminal. | No route. | impossible | Redraws a terminal screen (research 7); the window has nothing to clear. |
| CX-KEY-019 | Alt+R | Toggle raw output. | No route. | impossible | Terminal scrollback mode (research 7); Relay text is always selectable. |
| CX-KEY-020 | Ctrl+/ | Toggle the side conversation. | `thread/fork`. | missing | |
| CX-KEY-021 | Ctrl+Space | Start transcript selection. | No route. | impossible | Terminal selection workaround; the window selects with the mouse natively. |
| CX-KEY-022 | F8 | Toggle voice. | Realtime methods. | done | F8 toggles voice dictation in the message box. |
| CX-KEY-023 | F9 | Mute voice. | Realtime methods. | missing | |
| CX-KEY-024 | Alt+, or Shift+Down | Less reasoning effort. | `thread/settings/update {effort}`. | partial | Alt+, works; Shift+Down does not. |
| CX-KEY-025 | Alt+. or Shift+Up | More reasoning effort. | `thread/settings/update {effort}`. | partial | Alt+. works; Shift+Up does not. |
| CX-KEY-026 | Shift+Left or Alt+Up | Edit the last queued message. | Client queue or `thread/queue/update`. | partial | Alt+Up takes the last queued message back into the box; Shift+Left does not. |
| CX-KEY-027 | Shift+Right or Alt+Down | Prompt stack back. | Relay does this itself. | missing | |
| CX-KEY-028 | Ctrl+] | Skip a question. | Answer with empty answers. | missing | Skip is a button only. |
| CX-KEY-029 | Enter | Submit; steers while running. | `turn/start`, `turn/steer`. | done | |
| CX-KEY-030 | Tab | Queues while running; submits when idle; completes in popups. | Client queue. Relay Tab completes in menus. | done | |
| CX-KEY-031 | `?` on empty box | Toggles the shortcut overlay. | Relay does this itself. | done | |
| CX-KEY-032 | Ctrl+R | History search back. | Relay does this itself. | done | |
| CX-KEY-033 | Ctrl+S | History search forward. | Relay does this itself. | done | |
| CX-KEY-034 | Alt+Z (Cmd+Z, F7) | Undo. | Relay's own history of the draft. | partial | Cmd+Z and Ctrl+Z. |
| CX-KEY-035 | Shift+Alt+Z (Shift+Cmd+Z, Shift+F7) | Redo. | Native redo. | partial | Cmd+Shift+Z only. |
| CX-KEY-036 | Shift+Enter, Alt+Enter, Ctrl+J, Ctrl+M | Insert newline. | Text field. | partial | Shift+Enter, Alt+Enter and Ctrl+J; not Ctrl+M. |
| CX-KEY-037 | Left or Ctrl+B | Cursor left. | Native. | partial | Ctrl+B depends on the native field. |
| CX-KEY-038 | Right or Ctrl+F | Cursor right. | Native. | partial | Ctrl+F depends on the native field. |
| CX-KEY-039 | Up or Ctrl+P | Cursor up, history at the top line. | Native; Up at caret 0 recalls history. | done | |
| CX-KEY-040 | Down or Ctrl+N | Cursor down, history at the last line. | Native. | done | |
| CX-KEY-041 | Alt+B, Alt+Left, Ctrl+Left | Word left. | Native Option+Left. | partial | Option+Left only. |
| CX-KEY-042 | Alt+F, Alt+Right, Ctrl+Right | Word right. | Native Option+Right. | partial | Option+Right only. |
| CX-KEY-043 | Home, Ctrl+A, Cmd+Left | Line start. | Native. | done | |
| CX-KEY-044 | End, Ctrl+E, Cmd+Right | Line end. | Native. | done | |
| CX-KEY-045 | Backspace, Shift+Backspace, Ctrl+H | Delete back. | Native. | done | |
| CX-KEY-046 | Delete, Shift+Delete, Ctrl+D | Delete forward. | Native. | done | |
| CX-KEY-047 | Alt+Backspace, Ctrl+Backspace, Ctrl+W | Delete word back. | Native Option+Backspace. | partial | Ctrl+W and Ctrl+Backspace not bound. |
| CX-KEY-048 | Alt+Delete, Ctrl+Delete, Alt+D | Delete word forward. | Native Option+Delete. | partial | Alt+D and Ctrl+Delete not bound. |
| CX-KEY-049 | Ctrl+U, Cmd+Backspace | Kill to line start. | Native Cmd+Backspace. | partial | Ctrl+U not bound. |
| CX-KEY-050 | Ctrl+K | Kill to line end. | Native macOS text system. | partial | Kill buffer not kept across sends. |
| CX-KEY-051 | Ctrl+Y | Yank. | Native macOS text system. | partial | Kill buffer not kept across sends. |
| CX-KEY-052 | Vim keys | Normal, operator, text object and search keys when `/vim` is on. | Relay does this itself. | declined | Relay does not need Vim keys, decided on 31 December 2026. |
| CX-KEY-053 | Popup and list keys | Up, Down, Ctrl+P, Ctrl+N, j, k, Left, Right, PgUp, PgDn, Home, End, Enter, Esc, number keys pick rows. | Relay menus. | partial | Up, Down, Tab, Enter, Esc only. |
| CX-KEY-054 | Pager keys | Up, Down, j, k, PgUp, PgDn, Space, half page, Home, End, q to close, F3 or `/` find, `m` mark. | No route. | impossible | Terminal pager keys (research 7); Relay scrolls natively and has a find bar. |
| CX-KEY-055 | Esc or Left in backtrack | Previous prompt. | `thread/revert`. | missing | |
| CX-KEY-056 | Right in backtrack | Next prompt. | `thread/revert`. | missing | |
| CX-KEY-057 | Enter in backtrack | Confirm edit of that prompt. | `thread/revert`. | done | |
| CX-KEY-058 | Agents view keys | Groups, o resume, search, n new, w worktree, f fork, r rename, x stop, a archive, Backspace delete, h hide, p pin, g grouping. | `thread/list`, `thread/resume`, `thread/fork`, `thread/name/set`, `turn/interrupt`, `thread/archive`, `thread/delete`. | missing | |
| CX-KEY-059 | Approval `y` | Approve once. | Reply `accept`. | done | |
| CX-KEY-060 | Approval `a` | Approve for the session. | Reply `acceptForSession`. | done | |
| CX-KEY-061 | Approval `p` | Approve for the command prefix. | Reply with the exec-policy amendment. | done | |
| CX-KEY-062 | Approval `d` | Deny and continue. | Reply `decline`. | done | |
| CX-KEY-063 | Approval Esc or `n` | Decline and tell Codex what to do differently. | Reply `cancel`. | partial | n picks the answer that tells Codex what to do differently; Esc picks the last no, which for most prompts is the same. |
| CX-KEY-064 | Approval `c` | Cancel. | Reply `cancel`. | missing | The cancel key of MCP forms is not given. |
| CX-KEY-065 | Approval `o` | Open the requesting thread. | Subagent thread view. | missing | |
| CX-KEY-066 | Approval Ctrl+A | Approval full screen. | Relay does this itself. | missing | |

## Around the box

| ID | Item | What the CLI does | How Relay does it | Status | Note |
|---|---|---|---|---|---|
| CX-BOX-001 | Placeholder | Dim `Ask Codex to do anything` after `›` when empty. | Relay placeholder text. | done | |
| CX-BOX-002 | Shortcut hint | `? for shortcuts` when the box is empty and focused. | Relay does this itself. | done | |
| CX-BOX-003 | Interrupt hint | `esc to interrupt` while a turn streams. | `turn/interrupt`. Relay shows a Stop button. | done | |
| CX-BOX-004 | Context meter | Right side: `72% context left`, or `{n} used` when the window is unknown. | `thread/tokenUsage/updated`. | done | Hovering it shows the last request's cached, new, thinking and reply tokens. |
| CX-BOX-005 | Queue hint | `tab to queue message` with a draft while a turn runs. | Relay does this itself. | done | |
| CX-BOX-006 | Plan mode indicator | `Plan mode (⇧tab to cycle)` in magenta, or `Plan mode`. | `thread/settings/updated`. | partial | `Plan mode (⇧tab to cycle)` is shown under the box, not in magenta. |
| CX-BOX-007 | Goal indicator | `Pursuing goal`, `Goal paused (/goal resume)`, `Goal achieved` and other states with usage. | `thread/goal/updated`, `thread/goal/cleared`. | done | Active goal shown around the message box. |
| CX-BOX-008 | IDE context indicator | Cyan `IDE context`. | Local IDE bridge. | missing | |
| CX-BOX-009 | Quit reminder | `⌃c again to quit` after a first Ctrl+C. | No route. | impossible | Terminal quit flow; a window closes instead. Relay offers `/end`. |
| CX-BOX-010 | Esc backtrack hint | `esc esc to edit previous message`, then `esc again to edit previous message`. | Relay does this itself. | missing | |
| CX-BOX-011 | Shortcut overlay | `Keyboard shortcuts  ·  Tab: Keyboard` with Compose, Session and Transcript columns. | Relay does this itself. | missing | |
| CX-BOX-012 | History search footer | `reverse-i-search: <query>  enter accept · esc cancel`. | Relay does this itself. | done | |
| CX-BOX-013 | Shell mode indicator | Prompt glyph `!` and `Shell mode`. | Relay does this itself. | partial | `Shell mode` is shown; the prompt glyph does not become `!`. |
| CX-BOX-014 | Paste pending | Dim `Paste pending.` while an image attaches. | Relay does this itself. | missing | |
| CX-BOX-015 | Active agent label | Subagent label like `Robie [explorer]` and `← for agents`. | `thread/started`, `collabAgentToolCall`. | missing | Helpers are nested, never named by the box. |
| CX-BOX-016 | Status line row | One dim row, items joined by ` · `; defaults model with reasoning, current dir, thread name. | Relay does this itself from thread data. | done | Configurable status line row driven by /statusline. |
| CX-BOX-017 | Working indicator | `Working (1s • esc to interrupt)` with a spinner. | `turn/started`, `turn/completed`. Relay shows Working, elapsed, Stop. | partial | `Working`, elapsed time and `esc to interrupt`; not in the terminal form `Working (1s • esc to interrupt)`. |
| CX-BOX-018 | Elapsed time format | `59s`, `1m 00s`, `1h 00m 00s`; pauses while an approval is open. | Relay clock. | partial | Hours drop seconds; does not pause while waiting. |
| CX-BOX-019 | Header from reasoning | Header becomes the last bold heading of the reasoning summary. | `item/reasoning/summaryTextDelta`. | missing | Always says Working. |
| CX-BOX-020 | Other headers | `Waiting for background terminal`, `Compacting context`, `Reviewing approval request`, `Booting MCP server: {name}`, `Waiting for startup`, `Reconnecting to server…`. | Terminal interaction, compaction, auto-review, MCP startup and `error` notifications. | missing | |
| CX-BOX-021 | Details line | Dim `  └ ` lines under the header for retries, reviews, waited commands. | Same notifications. | missing | |
| CX-BOX-022 | Inline background summary | Background terminal summary appended to the working row. | Running `commandExecution` items. | missing | |
| CX-BOX-023 | Background terminals footer | `{n} background terminal(s) running · /ps to view · /stop to close`. | Running `commandExecution` items; `thread/backgroundTerminals/*`. | done | Live background terminals strip above the box with per-terminal Stop, plus /ps. |
| CX-BOX-024 | Hook status | `• {Status message}` while a hook runs. | `hook/started`, `hook/completed`. | missing | Hook notifications ignored. |
| CX-BOX-025 | Pending approvals elsewhere | `! Approval needed in {thread label}` and `/subagents to review requests`. | Requests for other threads. Relay shows the ask inline under the helper. | partial | No summary line. |
| CX-BOX-026 | Queued messages preview | `Messages to be submitted after next tool call`, `Queued follow-up inputs`, `↳` rows, `... edit last queued message`. | Client queue, `thread/queue/changed`. | partial | `Queued follow-up inputs` with `↳` rows from `thread/queue/list`; no steer preview section and no edit hint. |
| CX-BOX-027 | Warning count | Warning label in the hint row, opens the warnings view. | `warning`, `configWarning`. | missing | |
| CX-BOX-028 | Actionable banner | Numbered banner, `Press a number to choose · esc to dismiss · type to continue`. | Backend banners. | missing | |
| CX-BOX-029 | Terminal title | Spinner, thread name, project; `[ ! ] Action Required` when input is needed. | Relay window and session list. | done | Configurable session title line driven by /title. |
| CX-BOX-030 | Pets | Optional animated companion. | Relay does this itself. | missing | |
| CX-BOX-031 | Status item `model` | Model display name. | Thread settings. Relay shows it in the `/model` picker. | done | Available in /statusline. |
| CX-BOX-032 | Status item `model-with-reasoning` | `{model} {effort}` plus tier, e.g. `xhigh fast`. | Thread settings. | done | Available in /statusline (default). |
| CX-BOX-033 | Status item `reasoning` | Effort label. | Thread settings. | done | Available in /statusline. |
| CX-BOX-034 | Status item `profile` | `profile: {name}`. | `config/read`. | missing | |
| CX-BOX-035 | Status item `provider` | `provider: {id}`. | `thread/start` response. | done | Available in /statusline. |
| CX-BOX-036 | Status item `current-dir` | Cwd with `~`. | `thread/start` response. Relay shows the branch or folder by the box. | done | Available in /statusline (default). |
| CX-BOX-037 | Status item `project-name` | Project root name. | Local git root. | done | Available in /statusline. |
| CX-BOX-038 | Status item `hostname` | Machine hostname. | Local. | done | Available in /statusline. |
| CX-BOX-039 | Status item `git-branch` | Current branch. | Local git. Relay shows the branch by the box. | done | |
| CX-BOX-040 | Status item `pull-request-number` | `PR #{n}`, linked. | Local `gh`. | missing | |
| CX-BOX-041 | Status item `branch-changes` | `+{adds} -{dels}` or `No changes`. | Local git. | missing | |
| CX-BOX-042 | Status item `run-state` | `Starting`, `Ready`, `Working`, `Waiting`, `Thinking`. | MCP startup, turn and reasoning notifications. Relay status row. | done | Available in /statusline. |
| CX-BOX-043 | Status item `permissions` | Active permission profile; `Permissions unknown` until known. | `thread/start` response. | done | Available in /statusline. |
| CX-BOX-044 | Status item `approval-mode` | Approval mode label. | `thread/start` response. | done | Available in /statusline. |
| CX-BOX-045 | Status item `context-remaining` | `Context {n}% left`. | `thread/tokenUsage/updated`. | done | Available in /statusline. |
| CX-BOX-046 | Status item `context-used` | `Context {n}% used`. | `thread/tokenUsage/updated`. | done | Available in /statusline. |
| CX-BOX-047 | Status item `five-hour-limit` | `5h {n}% left`. | `account/rateLimits/*`. Relay inspector Allowance card. | done | Available in /statusline. |
| CX-BOX-048 | Status item `weekly-limit` | `weekly {n}% left`. | `account/rateLimits/*`. Relay inspector Allowance card. | done | Available in /statusline. |
| CX-BOX-049 | Status item `codex-version` | CLI version. | `initialize` `userAgent`. | done | Available in /statusline. |
| CX-BOX-050 | Status item `context-window-size` | `{n} window`. | `tokenUsage.modelContextWindow`. | done | Available in /statusline. |
| CX-BOX-051 | Status item `used-tokens` | `{n} used`. | `tokenUsage.total`. | done | Available in /statusline. |
| CX-BOX-052 | Status item `total-input-tokens` | `{n} in`. | `tokenUsage.total.inputTokens`. | done | Available in /statusline. |
| CX-BOX-053 | Status item `total-output-tokens` | `{n} out`. | `tokenUsage.total.outputTokens`. | done | Available in /statusline. |
| CX-BOX-054 | Status item `thread-credits` | `{n} credits` (Enterprise). | Thread usage fields. | missing | |
| CX-BOX-055 | Status item `estimated-thread-cost` | Estimated USD (Enterprise). | Thread usage fields. | missing | |
| CX-BOX-056 | Status item `thread-id` | Thread id. | `thread.id`. | done | Available in /statusline. |
| CX-BOX-057 | Status item `fast-mode` | Tier name or `Standard`. | Thread settings. | done | Available in /statusline. |
| CX-BOX-058 | Status item `daybreak` | `Daybreak on` or `Daybreak off`. | `thread.daybreakEnabled`. | missing | |
| CX-BOX-059 | Status item `raw-output` | `raw output` while raw mode is on. | No route. | impossible | Shows the terminal-only raw mode (research 7); Relay has no raw mode. |
| CX-BOX-060 | Status item `thread-name` | Thread name. | `thread/name/updated`. | done | Available in /statusline (default). |
| CX-BOX-061 | Status item `thread-title` | Thread name or id. | `thread/name/updated`. | done | Available in /statusline. |
| CX-BOX-062 | Status item `workspace-headline` | Enterprise workspace headline. | Backend workspace messages. | missing | |
| CX-BOX-063 | Status item `task-progress` | `Tasks {done}/{total}`. | `turn/plan/updated`. | done | Available in /statusline. |
| CX-BOX-064 | Title item `app-name` | `codex`. | Relay names the provider. | done | |
| CX-BOX-065 | Title item `project-name` | Project root name. | Relay workspace name. | done | |
| CX-BOX-066 | Title item `current-dir` | Cwd, 32 characters. | Relay session card. | done | Available in /title. |
| CX-BOX-067 | Title item `activity` | Braille spinner; `[ ! ] Action Required` when input is needed. | Relay session glyphs. | done | Available in /title (default). |
| CX-BOX-068 | Title item `run-state` | `Starting`, `Ready`, `Working`, `Waiting`, `Thinking`. | Relay session status. | done | Available in /title. |
| CX-BOX-069 | Title item `thread-name` | Thread name, 48 characters. | `thread/name/updated`. | done | Available in /title (default). |
| CX-BOX-070 | Title item `thread-title` | Thread name or id. | `thread/name/updated`. | done | Available in /title. |
| CX-BOX-071 | Title item `git-branch` | Branch, 32 characters. | Relay tracks branches. | done | Available in /title. |
| CX-BOX-072 | Title items `context-remaining`, `context-used` | Same strings as the status line. | `thread/tokenUsage/updated`. | done | Available in /title. |
| CX-BOX-073 | Title items `five-hour-limit`, `weekly-limit` | Same strings as the status line. | `account/rateLimits/*`. | done | Available in /title. |
| CX-BOX-074 | Title item `codex-version` | Version. | `initialize`. | done | Available in /title. |
| CX-BOX-075 | Title items for tokens | `used-tokens`, `total-input-tokens`, `total-output-tokens`. | `thread/tokenUsage/updated`. | done | Available in /title. |
| CX-BOX-076 | Title items for credits and cost | Enterprise only. | Thread usage. | missing | |
| CX-BOX-077 | Title item `thread-id` | Thread id. | `thread.id`. | done | Available in /title. |
| CX-BOX-078 | Title items `fast-mode`, `daybreak` | Same strings as the status line. | Thread settings. | missing | |
| CX-BOX-079 | Title items for model and reasoning | `model`, `model-with-reasoning`, `reasoning`. | Thread settings. | done | Available in /title. |
| CX-BOX-080 | Title item `task-progress` | `Tasks {done}/{total}`. | `turn/plan/updated`. | done | Available in /title. |
| CX-BOX-081 | `/status` card: title | Modal `>_ Session status` with the version, tabs `Overview`, `Configuration`, `Session`, footer keys; `c` copies the full report `>_ OpenAI Codex (v{version})`. | `initialize` `userAgent`. Relay prints one note line. | missing | |
| CX-BOX-082 | `/status` card: usage link | `Visit https://chatgpt.com/settings/usage for up-to-date` / `information on rate limits and credits`; `u` opens the usage menu. | Relay does this itself. | missing | |
| CX-BOX-083 | `/status` card: `Server:` | Remote or background server address, or `Local background server`. | Local connection info. | done | Shown only for a remote or background server, which Relay never uses. |
| CX-BOX-084 | `/status` card: `Model:` | `{model} (reasoning {effort}, summaries {auto})`. | Thread settings, `config/read`. | done | |
| CX-BOX-085 | `/status` card: `Model provider:` | Provider id. | `thread/start` response. | done | |
| CX-BOX-086 | `/status` card: `Directory:` | Cwd with `~`. | `thread/start` response. | done | |
| CX-BOX-087 | `/status` card: `Permissions:` | `Read Only ({approval})`, `Workspace ({approval})`, `Full Access` and others. | Thread settings. | partial | `Read Only`, `Workspace` and `Full Access` with the approval label; no network or extra-roots forms. |
| CX-BOX-088 | `/status` card: `Agents.md:` | Instruction files or `<none>`. | `thread/start` `instructionSources`. | done | |
| CX-BOX-089 | `/status` card: `Account:` | Account and plan, or `API key configured (run codex login to use ChatGPT)`. | `account/read`. | done | |
| CX-BOX-090 | `/status` card: `ChatGPT workspace:` | Workspace name. | `account/read`. | done | |
| CX-BOX-091 | `/status` card: `Thread name:` | Thread name. | `thread/name/updated`. | done | Shown in /status when thread name is set. |
| CX-BOX-092 | `/status` card: `Collaboration mode:` | `Default`, `Plan`. | `thread/settings/updated`. | done | |
| CX-BOX-093 | `/status` card: `Session:` | Thread id. | `thread.id`. | done | |
| CX-BOX-094 | `/status` card: `Forked from:` | Parent thread id. | `thread.forkedFromId`. | done | Shown in /status when forkedFromId is present. |
| CX-BOX-095 | `/status` card: `Token usage:` | `{total} total  ({in} input + {out} output)`, hidden for ChatGPT subscribers. | `thread/tokenUsage/updated`. | done | Shown in /status for non-ChatGPT accounts. |
| CX-BOX-096 | `/status` card: `Context window:` | `{n}% left ({used} used / {window})` with a 20-cell bar. | `thread/tokenUsage/updated`. | partial | `{n}% left ({used} used / {window})` without the 20-cell bar. |
| CX-BOX-097 | `/status` card: limits | `5h limit:` and `Weekly limit:` bars, `{n}% left`, `(resets {time})`. | `account/rateLimits/*`. Relay Allowance card and Usage page. | done | Shown in /status with 20-cell bars and reset times. |
| CX-BOX-098 | `/status` card: `Credits:` | `Unlimited`, `{balance} credits` or `Available`. | `rateLimits.credits`. | missing | |
| CX-BOX-099 | `/status` card: `Monthly credit limit:` | `{used} of {limit} credits used` with a bar. | `rateLimits.individualLimit`. | missing | |
| CX-BOX-100 | `/status` card: `Limits:` fallback | `data not available yet`, `refresh requested; run /status again shortly.`, `not available for this account`. | Absence of data. | partial | Relay says `No current reading`. |
| CX-BOX-101 | `/status` card: `Warning:` | `limits may be stale - start new turn to refresh.` | Age of the snapshot. | partial | Relay marks stale readings in its own words. |
| CX-BOX-102 | `/status` card: `Thread usage:` | Enterprise credits, cost, models, reasoning, speed, billed tokens. | Thread usage fields. | missing | |
| CX-BOX-103 | `/status` card: refresh on open | Opening `/status` reads limits again. | `account/rateLimits/read`. Relay reads at start and on every update. | done | |

## Dialogs

| ID | Item | What the CLI does | How Relay does it | Status | Note |
|---|---|---|---|---|---|
| CX-ASK-001 | Command approval | `Would you like to run the following command?` then `$ <command>`; `Yes, proceed` (y), `Yes, and don't ask again for commands that start with <prefix>` (p), `Yes, and don't ask again for this command in this session` (a), `No, continue without running it` (d), `No, and tell Codex what to do differently` (esc); footer `Press enter to confirm or esc to cancel`. | Reply `{decision}`: `accept`, exec-policy amendment, `acceptForSession`, `decline`, `cancel`. Relay: Allow once, Allow for this session, Deny (`decline`). | partial | Question, reason and answers match, each sent as the decision Codex listed; the letter keys and the footer line are missing, number keys work. |
| CX-ASK-002 | Command with extra permissions | Adds a `Permission rule:` line; session option reads `Yes, and allow these permissions for this session`. | Same reply. | partial | The session answer reads `Yes, and allow these permissions for this session`; the `Permission rule:` line is missing. |
| CX-ASK-003 | Network access | `Do you want to approve network access to "<host>"?`: `Yes, just this once`, `Yes, and allow this host for this conversation`, `Yes, and allow this host in the future`, `No, and block this host in the future`, `No, and tell Codex what to do differently`. | Reply with `applyNetworkPolicyAmendment` allow or deny. Relay titles it "Asks before using the network". | partial | Question and answers match, saved allow and block included; letter keys missing. |
| CX-ASK-004 | Terminal input approval | `Would you like to send input to terminal <id>?` with an `Input:` line. | Same as a command. | missing | Shown as a command with empty detail. |
| CX-ASK-005 | File change approval | `Would you like to make the following edits?` with the diff; `Yes, proceed`, `Yes, and don't ask again for these files`, `No, and tell Codex what to do differently` (`cancel`). | Reply `{decision}`. Relay lists files with Allow and Deny. | partial | Question, diff and answers match; the Description and Destination lines and letter keys are missing. |
| CX-ASK-006 | Permissions request | `Would you like to grant these permissions?`: for this turn, for this turn with strict auto review, for this session, `No, continue without permissions`. | Reply with `scope` and `strictAutoReview`. | partial | Question and all four answers match, strict auto review included; the rule line and letter keys are missing. |
| CX-ASK-007 | MCP elicitation | Form from `requestedSchema`, or a link in URL mode; `Accept without optional fields`, `Decline and continue`, `Cancel this request`. | Reply `{action, content}`. | partial | A flat form is asked as questions, a link with Accept, Decline and continue and Cancel this request, and an MCP tool with Allow, Allow for this session, Always allow and Cancel as Codex offers them; OpenAI form and user-verification modes are turned down with a notice. |
| CX-ASK-008 | Legacy exec and patch approvals | Same dialogs for `execCommandApproval` and `applyPatchApproval`. | `approved`, `approved_for_session`, `denied`, `abort`. Relay maps them. | partial | Same label and option gaps as the new approvals. |
| CX-ASK-009 | Dynamic tool call | Not shown unless dynamic tools are registered. | `item/tool/call`. Relay registers none and refuses. | done | |
| CX-ASK-010 | Auth refresh and attestation | Not user-facing. | Relay refuses; it never uses external tokens. | done | |
| CX-ASK-011 | Pending approvals in other threads | `! Approval needed in <thread>` above the box, `/subagents to review requests`. | Requests with another `threadId`. Relay shows them inline under the helper. | partial | No list above the box. |
| CX-ASK-012 | Approval history lines | `✔ You approved codex to run <cmd> this time`, `... every time this session`, `✗ You did not approve ...`, `✗ Request denied for codex to run ...`. | Relay does this itself. The ask card keeps "Allowed" or "Denied". | partial | CLI wording missing. |
| CX-ASK-013 | Question overlay | One question at a time with numbered options, "None of the above" when `isOther`, notes per option, masked input when `isSecret`, `Go back`, non-blocking questions. | Reply `{answers}`. Relay shows all questions on one card with "Something else" and Skip. | partial | Ignores `isOther`, `isSecret` (shown in clear), `isBlocking`; no per-question navigation. |
| CX-ASK-014 | Question draft recovery | Unsent answers go to the box as blockquotes when the request resolves elsewhere. | Relay does this itself. | missing | |
| CX-ASK-015 | Async questions | Deferred questions and replies. | Async messaging items. | missing | |
| CX-ASK-016 | Plan implementation prompt | `Implement this plan?`: `Yes, implement this plan`, `Yes, clear context and implement`, `No, stay in Plan mode`. | `thread/settings/update {collaborationMode: default}` and `turn/start`; `thread/prepareApprovedPlan`. | missing | |
| CX-ASK-017 | Sign in | `Sign in with ChatGPT`, `Sign in with Device Code`, `Use an OpenAI API key` and others; `Finish signing in via your browser`. | `account/login/start`, `account/login/completed`. Relay detects signed-out turns. | done | /login starts account/login/start (ChatGPT, device code, or API key) and displays the browser link; /logout signs out. |
| CX-ASK-018 | Directory trust | `Trust and continue` or `Open restricted`, with a subdirectory note. | Trust saved with `config/batchWrite`. Relay has its own workspace trust. | partial | Codex's trust prompt is never shown or saved. |
| CX-ASK-019 | Sandbox setup | Windows sandbox elevation. | `windowsSandbox/*`. | done | Not offered on a macOS release build; nothing to match. |

## Conversation

| ID | Item | What the CLI does | How Relay does it | Status | Note |
|---|---|---|---|---|---|
| CX-TXT-001 | Proposed plan | Plan mode's plan shown as a `Proposed Plan` markdown block. | `plan` item, `item/plan/delta`. Relay shows it as text. | partial | No `Proposed Plan` block. |
| CX-TXT-002 | Plan updates | `Updated Plan` checklist (✔, □, in progress highlighted) with an explanation. | `turn/plan/updated`. Relay shows an "update_plan" tool row with text marks. | done | |
| CX-TXT-003 | User message | `›` block, images as `[Image #N]`, mentions highlighted. | `userMessage` item. Relay shows the text and attachment names. | partial | Images and mentions not shown as the CLI does. |
| CX-TXT-004 | Agent message | Streamed markdown with highlighting, tables and links. | `item/agentMessage/delta`. Relay renders markdown. | done | |
| CX-TXT-005 | Reasoning | Not a cell in the main view; drives the status header; full text in the Ctrl+T transcript. | `item/reasoning/summaryTextDelta`. Relay shows a folded Thinking row. | partial | Shown in the main view; no header use. |
| CX-TXT-006 | Command execution | `• Running`, `• Ran <cmd>`; output `└` up to 5 lines with `… +N lines`; duration; read-only runs grouped as `Exploring` and `Explored`. | `commandExecution` items, `outputDelta`. Relay shows "Ran <cmd>" with an output tail. | partial | No Exploring grouping, duration or 5-line rule. |
| CX-TXT-007 | Background terminal interaction | `↳ Interacted with background terminal · <cmd>` with `└ <input>`. | `item/commandExecution/terminalInteraction`. | done | Renders item/commandExecution/terminalInteraction as a step with stdin preview. |
| CX-TXT-008 | File change | `• Edited <file> (+a -r)`; diff with line numbers and highlighting; `Failed to apply patch`. | `fileChange` items, `turn/diff/updated`. Relay shows a diff row with counts. | partial | No line numbers; turn diff ignored. |
| CX-TXT-009 | Web search | `Searching the web`, `Searched for <query>`, `Opened page <url>`, `Searched page`. | `webSearch` item. Relay shows Searched and Fetched. | partial | No find-in-page; wording differs. |
| CX-TXT-010 | MCP tool call | `• Calling server.tool(args)`, `• Called ...` with result preview and images. | `mcpToolCall`. Relay shows "Used server: tool" and text. | partial | No arguments or images. |
| CX-TXT-011 | Dynamic tool call | Dynamic cells. | `dynamicToolCall`. Relay shows a basic row. | done | |
| CX-TXT-012 | Images | `Viewed image <path>`; `Generated image` with `Saved to:`; `Image generation failed`. | `imageView`, `imageGeneration`. Relay shows image views. | partial | `imageGeneration` ignored. |
| CX-TXT-013 | Sleep | Sleep tool item. | `sleep` item. | missing | Ignored. |
| CX-TXT-014 | Hook prompt | Hook prompt cell. | `hookPrompt` item. | missing | Ignored. |
| CX-TXT-015 | Hooks | `• Running hook`, `• Hook completed`, `• Hook failed`, `• Blocked by hook`, `Heads up from the hook`. | `hook/started`, `hook/completed`. | missing | Ignored. |
| CX-TXT-016 | Subagents | Spawn, send and wait cells with `Name [role]`; switch into a subagent thread. | `collabAgentToolCall`, `subAgentActivity`, `thread/started`. Relay nests helper items. | done | Shows agent role on Delegated steps and inspects subagent threads via /subagents or Alt+Left/Right. |
| CX-TXT-017 | Review mode | `>> Code review started: <target> <<`, findings, `<< Code review finished >>`. | `enteredReviewMode`, `exitedReviewMode`. Relay shows review text. | partial | No banners. |
| CX-TXT-018 | Context compaction | `Compacting context`, then a notice cell. | `contextCompaction`, `thread/compacted`. Relay notes "Codex compacted the conversation." | partial | No "Compacting context" while it runs. |
| CX-TXT-019 | Auto-review | `Reviewing approval request`; `⚠ Automatic approval review denied (risk: high): <rationale>`; `✗ Request denied for codex to run <cmd>`. | `item/autoApprovalReview/*`, `guardianWarning`. | missing | |
| CX-TXT-020 | Model reroute | TUI ignores `model/rerouted`. | Relay also ignores it. | done | |
| CX-TXT-021 | Model verification | Notice from `model/verification`. | `model/verification`. | missing | |
| CX-TXT-022 | Safety buffering | `Giving this request a little extra thought`; `Retry with a faster model` or `Dismiss and keep waiting`; `Stop this attempt and retry?`. | `model/safetyBuffering/updated`. | missing | |
| CX-TXT-023 | Safety recourse | Recourse flow; `Invalid prompt: we've limited access to this content for safety reasons.` | `turn/moderationMetadata`, `error`. Relay shows the error as a notice. | partial | No recourse flow. |
| CX-TXT-024 | Usage-limit messages | `■ You've hit your usage limit. ...`; `Heads up, you have less than 25% of your usage limit left.`; reset offers. | `error`, `account/rateLimits/updated`, `account/rateLimitResetCredit/consume`. Relay shows the failure text. | partial | No 25% warning, no reset offer. |
| CX-TXT-025 | Errors and retries | `■ <message>`; `Reconnecting... n/m` while retrying; `■ Conversation interrupted - use /feedback if something went wrong`. | `error`, `turn/completed`. Relay shows the final error and "Stopped." | partial | No retry status; interrupt wording differs. |
| CX-TXT-026 | Warnings | `⚠` warning cells, deprecation notices, startup warnings. | `warning`, `configWarning`, `deprecationNotice`. | missing | Ignored. |
| CX-TXT-027 | MCP startup | `Booting MCP server: <name>`, `Starting MCP servers (d/t)`, failure warning. | `mcpServer/startupStatus/updated`. | missing | |
| CX-TXT-028 | Recap cells | `Generating conversation recap...`, `Recap:`, `Next: <action>`. | Ephemeral thread. | missing | |
| CX-TXT-029 | Update notice | `Update available!`, `Update now`, `Skip`, `Skip until next version`. | No route: local version check. | missing | Relay does not update Codex. |
| CX-TXT-030 | Workspace banners | Backend banners and workspace messages. | `account/workspaceMessages/read`. | missing | |

## Sessions

| ID | Item | What the CLI does | How Relay does it | Status | Note |
|---|---|---|---|---|---|
| CX-SES-001 | New thread | `/new`, `/clear` start a thread in the same process. | `thread/start`. Relay starts a new session and process. | partial | Not the same process or thread list. |
| CX-SES-002 | Resume | `codex resume` and `/resume` picker with search, preview, pages, archived toggle, by id or name. | `thread/list`, `thread/read`, `thread/resume`. Relay resumes sessions it recorded. | partial | Any of Codex threads for the folder can be carried on from `/resume`; only this folder is listed. |
| CX-SES-003 | Fork | `/fork [name]`; fork at a turn. | `thread/fork`. | partial | The whole thread is copied; not from a chosen turn. |
| CX-SES-004 | Side conversation | `/side`, `/btw`, Ctrl+/. | `thread/fork` side presentation. | done | /side, /btw and Ctrl+/ via ephemeral thread/fork. |
| CX-SES-005 | Archive | `/archive` with confirmation; unarchive prompt on resume. | `thread/archive`, `thread/unarchive`. | done | /archive confirmation and unarchive. |
| CX-SES-006 | Delete | `/delete` with confirmation. | `thread/delete`. | done | /delete confirmation. |
| CX-SES-007 | Rename | `/rename [name]`, agents view `r`. | `thread/name/set`. Relay renames its own session. | done | `/provider:rename`, see CX-CMD-018. |
| CX-SES-008 | Undo and revert | Esc Esc reverts history, not files; old `/undo` removed. | `thread/revert`. Relay has its own checkpoints. | partial | History is reverted with `thread/revert`; files are untouched, as in Codex. |
| CX-SES-009 | Compact | `/compact` and automatic compaction. | `thread/compact/start`. | done | |
| CX-SES-010 | Review | `/review` presets with branch and commit pickers. | `review/start`. Relay takes text flags. | done | See CX-CMD-017. |
| CX-SES-011 | Goals | `/goal` menu with `Goal:`, `Status:`, `Time used:`, `Tokens used:`, `Token budget:`; `Resume paused goal?`. | `thread/goal/*`. Relay has text commands. | done | Interactive /goal card with budget/time fields and footer Goal indicator. |
| CX-SES-012 | Model and effort | "Select Model and Effort", all efforts including Max, Ultra, Persistent; scope choice "Changes apply only to this session."; Alt+, and Alt+. | `model/list`, `thread/settings/update`; `config/value/write` for a default. | partial | Pickers only; no scope choice; launch efforts limited to low to xhigh. |
| CX-SES-013 | Service tier | `/fast`. | `thread/settings/update {serviceTier}`. | done | |
| CX-SES-014 | Personality | Removed in 0.177.4. | None. | done | Not in this CLI version; nothing to match. |
| CX-SES-015 | Permissions presets | `/permissions`: Ask for approval, Approve for me, Full Access ("Use with caution: Codex can edit files outside this workspace and access the internet without approval"), Read Only, custom profiles. | `permissionProfile/list`, `thread/settings/update`. Relay picks read-only or workspace-write at launch. | partial | All four presets are available in a running session when Codex offers automatic review. Reviewer changes use `turn/settings/update` for subsequent steps. Full Access can cover current requests. Other sandbox changes require a confirmed stop and a new turn. Launch excludes Approve for me and custom profiles are not listed. |
| CX-SES-016 | Collaboration modes | `/plan`, Shift+Tab cycle, "Plan mode (⇧tab to cycle)". | `thread/settings/update {collaborationMode}`. Relay has `/plan`, `/default`. | done | |
| CX-SES-017 | MCP management | `/mcp`, `/mcp verbose`, `/mcp login`; startup status. | `mcpServerStatus/list`, `mcpServer/oauth/login`, `config/mcpServer/reload`. Relay lists. | done | Interactive /mcp card with OAuth login and reload. |
| CX-SES-018 | Apps | `/apps`, `$app` mentions, app link views. | `app/list`, `app/read`. Relay lists installed apps. | partial | No mentions or views. |
| CX-SES-019 | Plugins | `/plugins` list or cloud browser with install and marketplaces. | `plugin/*`, `marketplace/*`. Relay lists installed plugins. | done | Interactive /plugins card with browse, install and uninstall. |
| CX-SES-020 | Skills config | `/skills` enable and disable. | `skills/list`, `skills/config/write`. Relay lists and runs. | done | See CX-CMD-014. |
| CX-SES-021 | Memory | `/memories` settings; memory mode per thread. | `memory/*`, `thread/memoryMode/set`. | done | Interactive /memories card and thread memory mode toggle. |
| CX-SES-022 | Hooks | `/hooks` browser; startup hooks review. | `hooks/list`, config writes. Relay lists. | partial | `/hooks` is Codex's browser with its toggles. The review at the start is only asked when a command first opens Codex's program. |
| CX-SES-023 | Experimental features | `/experimental`. | `experimentalFeature/*`. | done | See CX-CMD-011. |
| CX-SES-024 | Account | Login, logout, usage, resets. | `account/*`. Relay reads limits. | done | `/login`, `/logout` and Codex's own `/usage`. |
| CX-SES-025 | Feedback | `/feedback` with category, note and logs. | `feedback/upload`, `feedback/save`. | done | See CX-CMD-059. |
| CX-SES-026 | Import from Claude Code | `/import`. | `externalAgentConfig/*`. | done | See CX-CMD-015. |
| CX-SES-027 | Cloud tasks | Local and cloud tasks (beta, off). | `environment/*`. | missing | Off by default in the CLI. |
| CX-SES-028 | Remote control | `/rc` pairing and clients. | `remoteControl/*`. | partial | See CX-CMD-044. |
| CX-SES-029 | Background terminals | `/ps`, `/stop`; footer count. | `thread/backgroundTerminals/*`. Relay lists and cleans. | done | Interactive /ps card, single-terminal terminate, and live footer strip. |
| CX-SES-030 | Working directory | `/cd`, `/pwd`. | `thread/settings/update {cwd}`. Relay has `/pwd`. | done | /cd and /pwd. |
| CX-SES-031 | Thread attachments | Worktree tools attach files to threads. | `thread/attachment/*`. | missing | |
| CX-SES-032 | Read state and sections | Agents overview pins and sections. | `thread/readState/update`, `threadSection/*`. | missing | |
| CX-SES-033 | Interrupt | Esc or Ctrl+C. | `turn/interrupt`. Relay Stop button and `/interrupt`. | partial | No Esc or Ctrl+C key. |
| CX-SES-034 | Shell command | `!cmd`. | `thread/shellCommand`. | done | |
| CX-SES-035 | Export and copy | `/export`, `/copy` picker. | Local from `thread/turns/list`. Relay `/copy` copies the last reply. | partial | /export writes Markdown from thread/turns/list; /copy copies the last reply (no block picker). |
