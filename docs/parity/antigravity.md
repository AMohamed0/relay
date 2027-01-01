# Antigravity parity ledger

Taken from Antigravity CLI (agy) 1.5.31, with recordings from 1.5.30, on 2026-12-16. Statuses were checked against Relay's code on the feat/provider-commands branch.

## Commands

| ID | Item | What the CLI does | How Relay does it | Status | Note |
|---|---|---|---|---|---|
| AG-CMD-001 | `/plan [task]` | Explores, clarifies and writes an implementation plan artifact before any edit. | Advertised over ACP; Relay forwards `/plan args` as `session/prompt` text. | done | Forwards /plan and surfaces an interactive Artifact Review card when implementation_plan.md is written. |
| AG-CMD-002 | `/grill-me [task]` | Interviews one question at a time with a recommended answer. | Forwarded as prompt text; questions come back as `elicitation/create` forms. | done | Refused while a turn runs. |
| AG-CMD-003 | `/goal <objective>` | Runs on its own until the goal is verified, with a status row. | Forwarded as prompt text; Relay asks for an objective. | done | Refused while a turn runs. |
| AG-CMD-004 | `/boost <task>` | Multi-agent deep reasoning (paid). | Forwarded as prompt text. | done | Refused while a turn runs. |
| AG-CMD-005 | `/teamwork <task>` | A team of agents for long projects, shown as team rows. | Forwarded as prompt text. | done | Team rows are tracked in AG-TXT-013. |
| AG-CMD-006 | `/swarm <task>` | Named workers and a verifier on a message board. | Advertised as a skill entry and forwarded as prompt text. | done | The live board is AG-CMD-007. |
| AG-CMD-007 | `/swarm board` | Opens the live swarm board full screen. | Not advertised; the host must build it from sub-agent tool calls. | done | Renders the Swarm Board card from live and completed subagent/swarm tool calls. |
| AG-CMD-008 | `/run-workflow [task]` | Writes and runs a multi-agent Python workflow. | Advertised as a skill entry and forwarded as prompt text. | done | |
| AG-CMD-009 | `/browser <task>` | Delegates to the browser sub-agent in Chrome. | Forwarded as prompt text. | done | |
| AG-CMD-010 | `/schedule <when> <task>` | One-shot timer or cron that wakes the agent in this conversation, with a timer row. | Forwarded as prompt text; wake-ups arrive as updates after the turn. | partial | No pending-timer row; updates that arrive with no turn open are not shown as activity. |
| AG-CMD-011 | `/learn [instruction]` | Turns corrections into rules or skills through a proposal. | Forwarded as prompt text. | done | How the proposal is approved over ACP is unverified. |
| AG-CMD-012 | `/compact [message]` | Summarizes into a checkpoint and prints "N steps summarized · context A -> B". | Forwarded as prompt text; the summary line is what agy streams. | done | |
| AG-CMD-013 | `/agy-customizations [request]` | Loads the customization reference. | Forwarded as prompt text. | done | |
| AG-CMD-014 | `/antigravity-guide [question]` | Answers from the official docs. | Advertised as a skill entry and forwarded as prompt text. | done | |
| AG-CMD-015 | `/btw <question>` | Read-only side question in a fork; the answer shows in a side panel and stays out of history; `/copy btw` copies it. | Not advertised. Route: `session/fork`, prompt the fork in `plan` mode, show the answer aside, `session/close` the fork. | partial | Implemented via session/fork + plan mode + session/close into a /btw card; exact read-only side question without saving a fork has no ACP route. |
| AG-CMD-016 | `/model <model> <prompt>` | Runs one prompt on another model without changing the default. | `session/set_model` before the prompt and back after `end_turn`. | done | Runs in agy's own program, asks before it uses a tool as the session does, and hands the conversation back on its own model. |
| AG-CMD-017 | `/model [name]` | Model picker; the choice is saved to settings.json. | Relay's `/model` picker from `availableModels`, applied with `session/set_model`. | partial | The choice lasts for the session only; agy saves it as the default. |
| AG-CMD-018 | `/effort [level]` | Picker for `none, low, medium, high, xhigh, max`, per model. | Relay's `/effort` picker, applied with `session/set_config_option thought_level`. | partial | Relay only offers low, medium, high and xhigh that exist as model ids; `none` and `max` cannot be chosen. |
| AG-CMD-019 | `/thinking [on, off]` | Streams the full thinking and keeps it expanded (`showThinking`). | Host-side display toggle over `agent_thought_chunk`. | partial | Offered, and runs the same way as agy's other screens, but not tried here: it changes the person's settings. |
| AG-CMD-020 | `/permissions` | Interactive allow, ask and deny rules editor. | Edit `permissions` in `~/.gemini/antigravity-cli/settings.json`, which ACP honours. | done | Reads and edits allow/ask/deny rules in ~/.gemini/antigravity-cli/settings.json with an interactive card. |
| AG-CMD-021 | `/config` (`/settings`) | Settings Editor overlay for every settings.json key. | Read and write settings.json; mode and model through ACP. | done | Runs in agy's own program, out of sight, and its screen is drawn as a panel. |
| AG-CMD-022 | `/theme [scheme]` | Colour scheme picker with live preview. | Host theme. | done | Runs in agy's own program, out of sight, and its screen is drawn as a panel. Offered as `/provider:theme`. The list with its preview is shown as agy lays it out. |
| AG-CMD-023 | `/statusline [on, off, cmd]` | Turns the status line on or off, or sets a script. | Host builds the status line from ACP state (see Around the box). | partial | Offered, and runs the same way as agy's other screens, but not tried here: it changes the person's settings. |
| AG-CMD-024 | `/title [on, off]` | Live terminal window titles. | `session_info_update.title` carries the title. | partial | Offered, and runs the same way as agy's other screens, but not tried here: it changes the person's settings. |
| AG-CMD-025 | `/keybindings` | Opens keybindings.json in the editor. | Host key settings. | done | Runs in agy's own program, out of sight, and its screen is drawn as a panel. The file opens in the Mac's text editor. |
| AG-CMD-026 | `/context` | Context usage visualization panel. | Relay's own `/context` from `usage_update {used, size}`. | done | Runs in agy's own program, out of sight, and its screen is drawn as a panel. |
| AG-CMD-027 | `/usage` (`/quota`) | Model quota panel with weekly and 5-hour remaining and reset times. | Advertised on 1.5.31; forwarded, and agy answers in Markdown without a model call. | done | Relay's own `/usage` is hidden while agy offers it. |
| AG-CMD-028 | `/credits` | AI credit balance and purchase links. | Not over ACP; `agy -p /credits` prints a report. | done | Shows plan tier from _meta.antigravity.tier and runs agy -p /credits. |
| AG-CMD-029 | `/resume` (`/switch`, `/conversation`) | Conversation picker grouped by workspace, with rename (F2) and delete (F4). | `session/list`, then `session/load` or `session/resume`. | partial | Lists agy conversations for the folder, with search, and carries one on in a new session; no rename, delete or grouping by workspace. |
| AG-CMD-030 | `/clear` (`/new`) | Resets to a new conversation. | Relay's `/new` and `/clear` start a new Relay session. | done | Relay starts a new process instead of `session/close` plus `session/new`. |
| AG-CMD-031 | `/fork` (`/branch`) `[project_id]` | Branches into a new parallel conversation. | `session/fork`, or after a given turn with `_meta.jetbrains.air.fork.messageId`. | partial | `/fork` and `/branch` start a new session on the copy `session/fork` makes; no project argument, and not from a chosen turn. |
| AG-CMD-032 | `/rewind` (`/undo`) | Rolls the conversation back to an earlier message; picker asks "Yes, run command again to rewind". | No `session/rewind`; nearest is `session/fork` at the `messageId` before the chosen turn. | partial | Goes on in a copy cut at agy's own reply before the prompt, or in a new conversation for the first one, and restores the prompt. A prompt that follows a step or another prompt is refused, as agy names no point there; file revert is impossible over ACP. |
| AG-CMD-033 | `/rename <name>` | Renames the conversation, even before the first message. | None: `session/set_title` answers `-32601`. | done | Runs in agy's own program, out of sight, and its screen is drawn as a panel. Offered as `/provider:rename`, since Relay's `/rename` names the Relay session. |
| AG-CMD-034 | `/copy [n or btw]` | Copies the last, the n-th response, or the last btw answer. | Host-side from the transcript. | partial | Relay copies the last reply only; no n, no btw. |
| AG-CMD-035 | `/diff` | Diff viewer: workspace changes, commits, per-turn changes. | Host builds it from `tool_call` diffs plus git. | partial | Relay's `/diff` shows changed files in the inspector; no per-turn or commit views. |
| AG-CMD-036 | `/artifact` | Artifact Review panel (Ctrl+R). | Host-side from artifact tool calls under the conversation folder. | done | Interactive Artifact Review card with Approve, Request changes, and /artifact comment. |
| AG-CMD-037 | `/agents` | Agent Manager: switch custom agent, monitor background sub-agents. | List with `agy agents`; switching only at launch (`agy acp --agent`); monitoring from sub-agent tool calls. | done | Runs in agy's own program, out of sight, and its screen is drawn as a panel. |
| AG-CMD-038 | `/tasks` | Task Manager with background shell logs. | Host-side from background `tool_call` updates. | done | Task Manager card and live footer strip for background commands. |
| AG-CMD-039 | `/skills [reload]` | Browses loaded skills; reloads them from disk. | Skills arrive in `available_commands_update` (name and description only). | done | Runs in agy's own program, out of sight, and its screen is drawn as a panel. |
| AG-CMD-040 | `/hooks` | Browses and edits hooks. | Read and write `.agents/hooks.json` and `~/.gemini/config/hooks.json`. | done | Browses configured hooks from .agents/hooks.json and ~/.gemini/config/hooks.json. |
| AG-CMD-041 | `/mcp` | MCP server manager. | `agy mcp list, add, remove, enable, disable`; `session/new.mcpServers`. | done | Manages MCP servers via agy mcp list/enable/disable/remove. |
| AG-CMD-042 | `/plugin` (`/plugins`) | Plugins Manager and Marketplace: list, install, uninstall, enable, disable, disconnect. | `agy plugin list --json`, `install`, `uninstall`, `enable`, `disable`. | done | Interactive /plugin card via agy plugin list --json with Enable, Disable, Uninstall, Install and Import. |
| AG-CMD-043 | `/migrate-agent-settings` | Imports Claude Code, Codex, Cursor or Gemini CLI settings into a plugin. | `agy plugin import [source]` (partial equivalent). | partial | Offered, and runs the same way as agy's other screens, but not tried here: it imports other tools' settings. |
| AG-CMD-044 | `/projects` | Creates and edits local or remote projects. | None: `agy acp` has no `--project` or `--new-project`. | done | Runs in agy's own program, out of sight, and its screen is drawn as a panel. |
| AG-CMD-045 | `/add-dir <path>` | Adds a folder to the workspace. | `additionalDirectories` on `session/new` or `load`, or `agy acp --add-dir`. | done | agy takes folders only as it opens a session, so /add-dir goes on in a copy made with `additionalDirectories`, or in a new session while nothing was said. A resumed session needs the folder added again. |
| AG-CMD-046 | `/open <path>` | Opens a file in the external editor. | Host opens the file. | partial | Offered, and runs the same way as agy's other screens, but not tried here: it opens an editor. |
| AG-CMD-047 | `/memory [on, off, clear]` | Per-conversation memory toggle and clear. | None known over ACP. | missing | Seen only in binary strings; may be gated. |
| AG-CMD-048 | `/remote-control [on, off]` | Exposes the session to web and mobile Remote Control. | `agy remote-control start, status, stop` (machine-wide daemon). | missing | |
| AG-CMD-049 | `/credentials` (`/creds`) | Remote Agents secrets: list, delete. | None in `agy acp`. | impossible | Evidence: remote agents are not reachable from `agy acp` (no `--remote-agent`). |
| AG-CMD-050 | `/voice` | Voice call or dictation: live, dictate, duplex, speed, volume. | Host speech-to-text into the box, or `audio` blocks. | partial | /voice dictates into the box through Claude Code, or Apple; Gemini Live voice call has no ACP route. |
| AG-CMD-051 | `/record` | Dictation into the prompt. | Host speech-to-text, or an `audio` block. | done | /record and the mic button dictate locally into the message box. |
| AG-CMD-052 | `/codesearch` (`/cs`, `/search`) | Removed; prints a removal notice. | None. | partial | Relay answers "/codesearch is unavailable here" instead of agy's notice; Relay's `/search` finds sessions. |
| AG-CMD-053 | `/changelog` | Release notes viewer. | `agy changelog`. | done | Runs in agy's own program, out of sight, and its screen is drawn as a panel. |
| AG-CMD-054 | `/help` | Help panel. | Host-side. | done | Runs in agy's own program, out of sight, and its screen is drawn as a panel. |
| AG-CMD-055 | `/feedback` | Feedback panel. | None. | partial | Offered, and runs the same way as agy's other screens, but not tried here: it sends a report. |
| AG-CMD-056 | `/login` | Sign-in flow. | ACP `authenticate {methodId}`; `agy login`. | done | Calls ACP authenticate and supports /login status via agy login --status. |
| AG-CMD-057 | `/logout` | Signs out. | ACP `logout` (capability `auth.logout`); `agy logout`. | done | Calls ACP logout. |
| AG-CMD-058 | `/exit` (`/quit`) | Closes the TUI. | `session/close` or ending the process. | partial | No `/exit` or `/quit` for Antigravity; Relay's `/end` opens a review first. |
| AG-CMD-059 | Skills as commands | User, workspace and plugin skills appear as `/<skill-name>`; `disable-slash-command: true` hides one. | Forwarded from `available_commands_update` (no category or argument hint). | partial | Relay cannot tell skills from commands; menu matches by prefix of the full name only. |
| AG-CMD-060 | Chained commands | `/plan /grill-me task` activates each leading command in order. | Typed `/plan /grill-me task` runs `/plan` with the rest as arguments, sent as one prompt text. | done | Works only when the first command is in the menu. |
| AG-CMD-061 | Command plus attachments | `/plan` with @files or images in one prompt. | Text block plus resource, resource_link or image blocks in one `session/prompt`. | missing | Relay's `Slash` sends text only; attachments stay in the box. |
| AG-CMD-062 | Custom agent's commands | The `/` menu follows the active custom agent. | `available_commands_update` reflects the `--agent` agent. | done | Relay starts no custom agent, so the list is the default agent's. |
| AG-CMD-063 | MCP prompts | Not documented as slash commands in agy. | None. | done | Not a CLI feature; nothing to match. |
| AG-CMD-064 | `/usage` reply on 1.5.31 | One Markdown message, `end_turn`, no `turnUsage`. | Forwarded; the reply shows as agy's message. | done | |

## Input

| ID | Item | What the CLI does | How Relay does it | Status | Note |
|---|---|---|---|---|---|
| AG-IN-001 | Plain prompt | Sticky prompt box; Enter sends. | `session/prompt` with a `text` block. | done | |
| AG-IN-002 | Multi-line | Shift+Enter, Ctrl+J, Alt/Option+Enter and trailing `\` + Enter insert a newline. | Host-side; newlines travel in the text block. | partial | Only Shift+Enter; Option+Enter steers or sends, Ctrl+J and `\` + Enter do nothing. |
| AG-IN-003 | `/` command menu | Typeahead, Tab completes, chained leading commands. | Relay menu from `available_commands_update`; known names run when typed. | partial | Prefix match on the full name only; unknown typed names are refused; no category or argument hints. |
| AG-IN-004 | `@` file and folder mentions | Fuzzy path search showing File or Directory and full path; Tab into a folder lists its children; `@~/` or `@/` reach outside the workspace; the pick stays as `@path` text. | `resource_link` per mention from Relay's `ComposerFiles` search. | partial | Pick becomes a chip, not inline `@path`; paths outside the workspace refused; no Tab into folders. |
| AG-IN-005 | `@<type>:<role>` message to a sub-agent | First token `@research:Name ...`; suggests running sub-agents; confirms "Sent message to ...". | None advertised; agy may parse a leading `@name` in prompt text (unverified). | missing | |
| AG-IN-006 | `!` bash mode | In an empty prompt `!` switches to shell mode; output shows in the conversation; Esc leaves. | No ACP method; the host runs the command and sends the output as text. | partial | Runs and shows the output; the output is not sent to agy, since its terminal does not document that it is. |
| AG-IN-007 | `?` on empty prompt | Opens the Keyboard Shortcuts list. | Host-side. | done | |
| AG-IN-008 | Paste or attach images | Ctrl+V, Alt+V, Cmd+V; PNG, JPEG, GIF, WebP, BMP, TIFF, SVG. | `image` block. | done | BMP, TIFF and HEIC are converted, and SVG goes as text. |
| AG-IN-009 | Paste or attach video | MP4, MOV, WebM, AVI. | Embedded `resource` with a `video/*` blob. | done | Accepts mp4, webm, mov and mkv attachments and sends them as embedded ACP resource blocks. |
| AG-IN-010 | Audio | Dictation gives text; audio files attach. | `audio` block. | done | |
| AG-IN-011 | PDF and other files | Drag or attach any file. | `resource` with a blob, or `resource_link`. | done | Text and PDF go inside the message, and office documents as Markdown. Relay keeps a copy of any other file and names its path. Up to 12 items. |
| AG-IN-012 | Screenshots | Paste from the clipboard. | `image` block from paste or drop. | done | |
| AG-IN-013 | Queue while working | Default `queuedMessages: "queue"` holds a message until the turn ends; queued messages are visible. | Relay holds the message and sends it after `end_turn`. | partial | Queued messages are shown and can be taken back; not edited in place. |
| AG-IN-014 | Send into the running turn (steer) | `queuedMessages: "send-immediately"` or Alt+M; agy reads it after its current step. | A second `session/prompt` during the turn; Relay's Steer button or Option+Return. | partial | No setting to make steering the default; key differs (see AG-KEY-012). |
| AG-IN-015 | `/btw` side question | Read-only fork; answer in a side panel; no history entry. | Emulate with `session/fork`, a `plan` mode prompt and `session/close`. | partial | Emulated via /btw using session/fork + plan mode + session/close. |
| AG-IN-016 | Prompt history recall | Up/Down over `historySize` (2000) entries on disk, shared across sessions. | Host-side; agy's history file is not served over ACP, so the host must read it. | done | |
| AG-IN-017 | History search | Not documented for the prompt. | None. | done | Not a CLI feature; nothing to match. |
| AG-IN-018 | External editor | Ctrl+G opens `$EDITOR` for the prompt. | Host-side. | missing | |
| AG-IN-019 | Edit and resend an earlier prompt (rewind) | Esc Esc on an empty idle prompt opens a chat-only rewind picker; the chosen prompt goes back in the box. | `session/fork` at the `messageId` before the chosen prompt; put the text back in the box. | partial | Esc Esc and /rewind go on in a copy cut before the prompt and put it back in the box; refused where agy names no point (see AG-CMD-032). |
| AG-IN-020 | Fork | `/fork [project_id]`. | `session/fork`. | partial | `/fork` copies the whole conversation into a new session with `session/fork`; not from a chosen message. |
| AG-IN-021 | Voice dictation | F5, `/voice dictate` or `/record`; live transcript into the prompt. | Host speech-to-text into the box, or an `audio` block. | done | F5, `/voice`, `/record` and the mic button dictate into the message box through Claude Code, or Apple when it can't listen or is chosen. |
| AG-IN-022 | Voice live call | F6 start or mute, Shift+F6 mute, F7 end; duplex, speed, volume. | None. | impossible | Evidence: TUI-local Gemini Live feature with nothing in ACP. Stand-in: dictation. |
| AG-IN-023 | Vim editor mode | `editorMode: "vim"`, `vimInsertFirst`; normal, insert, visual modes, motions, `:` search. | Host-side editor feature. | declined | Relay does not need Vim keys, decided on 31 December 2026. |
| AG-IN-024 | Undo, redo, yank in the prompt | Ctrl+_ undo, Ctrl+Shift+Z redo, Ctrl+Y yank, Ctrl+A and Ctrl+E line start and end. | Relay's own history of the draft. | partial | Undo, redo and Ctrl+A/E work; the kill ring does not. |
| AG-IN-025 | Quote selected text | App only (Cmd+L); not in the CLI. | None. | done | Not a CLI feature; nothing to match. |
| AG-IN-026 | `@rules:`, `@conversation:` mentions | App only; not in the CLI. | None. | done | Not a CLI feature; nothing to match. |
| AG-IN-027 | Run one prompt on another model | `/model <model> <prompt>`. | `set_model` around one prompt. | missing | |
| AG-IN-028 | Startup flags | `--mode`, `--model`, `--effort`, `--agent`, `--add-dir`, `-c`, `-r`, `-i`, `--sandbox`, `--dangerously-skip-permissions` and others. | Mode, model, effort through ACP; `agy acp --agent`, `--add-dir`, `--sandbox`; resume with `session/list` and `load`. | partial | Relay sets mode, model, effort, first prompt and resume of Relay-known conversations; no agent, add-dir, sandbox, continue-latest or skip-permissions. |
| AG-IN-029 | Plan mode prefix | In `plan` mode the CLI prepends `/plan` to prompts. | `set_mode plan`; agy applies the prefix itself. | partial | Only when chosen at launch; no switch into plan mode later. |
| AG-IN-030 | Trust prompt | "Yes, I trust this folder" before first use of a folder. | None over ACP. | done | Relay's own "Trust this folder" step stands in. |

## Keys

| ID | Item | What the CLI does | How Relay does it | Status | Note |
|---|---|---|---|---|---|
| AG-KEY-001 | Enter | Sends the prompt or picks a menu item. | `session/prompt`. | done | |
| AG-KEY-002 | Shift+Enter, Ctrl+J, Alt+Enter | Newline. | Host. | done | |
| AG-KEY-003 | `\` then Enter | Newline. | Host. | done | |
| AG-KEY-004 | Esc | Interrupts the turn, closes a panel, clears search. | `session/cancel`; pending permissions answered `cancelled`. | done | |
| AG-KEY-005 | Esc Esc on a non-empty prompt | Clears the prompt. | Host. | done | |
| AG-KEY-006 | Esc Esc on an empty idle prompt | Opens transcript mode or the chat-only rewind picker. | Fork at `messageId` (see AG-IN-019). | done | Esc Esc on an empty prompt opens the rewind picker. |
| AG-KEY-007 | Ctrl+C | Interrupts; twice when idle exits. | `session/cancel`. | done | |
| AG-KEY-008 | Ctrl+D | Exits on an empty prompt; forward delete otherwise. | `session/close`. | partial | Forward delete works natively; exit on an empty prompt does nothing. |
| AG-KEY-009 | Ctrl+L | Redraws the screen. | None. | impossible | Evidence: a terminal redraw has no meaning in a window and no ACP route. |
| AG-KEY-010 | Ctrl+Z | Suspends the CLI. | None. | impossible | Evidence: terminal job control has no equivalent in a window app. |
| AG-KEY-011 | Shift+Tab | Cycles `default > accept-edits > auto > plan > default` (`auto` skipped when unavailable); in `default` with a pending edit prompt, switching approves the pending edits. | `session/set_mode` or `set_config_option mode`; echoed by `current_mode_update`. | partial | Cycles and switches as agy lists its modes; whether a switch approves a pending edit prompt is not checked. |
| AG-KEY-012 | Alt+M | Sends with the opposite Queued Messages behaviour. | Steer is a `session/prompt` during a turn; queue is host-side. | partial | Alt+M sends into the running turn; there is no setting to make that the default. |
| AG-KEY-013 | Ctrl+B twice | Moves the running shell command to the background. | None. | missing | |
| AG-KEY-014 | Ctrl+O | Expands or collapses step details. | Host. | partial | Steps open one by one; no global toggle. |
| AG-KEY-015 | Ctrl+R | Opens the Artifact Review panel. | Host, from artifact tool calls. | missing | |
| AG-KEY-016 | Ctrl+G | Opens the prompt in `$EDITOR`; in a command approval, edits the command full screen before approving. | Host for the prompt. | missing | Editing a command before approval is impossible: the permission reply carries only an optionId. |
| AG-KEY-017 | Ctrl+V, Alt+V, Cmd+V | Pastes text, image or video. | `image` and `resource` blocks. | partial | Cmd+V only; no video; images limited to PNG, JPEG, GIF, WebP. |
| AG-KEY-018 | Ctrl+_ or Ctrl+Shift+- | Undo. | Host. | done | Also Cmd+Z and Ctrl+Z. |
| AG-KEY-019 | Ctrl+Shift+Z | Redo. | Host. | partial | Native Cmd+Shift+Z only. |
| AG-KEY-020 | Ctrl+Y | Yanks from the kill ring. | Host. | partial | Depends on the text field's own Ctrl+K and Ctrl+Y. |
| AG-KEY-021 | Ctrl+A, Ctrl+E | Line start and end. | Native macOS editing. | done | |
| AG-KEY-022 | Up, Down | Prompt history. | Host. | done | |
| AG-KEY-023 | `?` on an empty prompt | Keyboard Shortcuts list. | Host. | done | |
| AG-KEY-024 | `!` on an empty prompt | Bash mode. | Host shell. | done | |
| AG-KEY-025 | Alt+J | Focuses the next sub-agent waiting for approval. | Sub-agent asks arrive as ordinary `session/request_permission`. | missing | The ask shows inline; no jump. |
| AG-KEY-026 | Ctrl+K | Approves the waiting sub-agent request. | Reply `allow` to that request. | missing | |
| AG-KEY-027 | Alt+S | Opens the live swarm board. | Host. | missing | |
| AG-KEY-028 | Alt+X | Dismisses a finished swarm status row. | Host. | missing | |
| AG-KEY-029 | F5 | Starts dictation. | Host. | done | F5 starts or stops voice dictation into the message box. |
| AG-KEY-030 | F6 | Starts or mutes a live voice call. | None. | impossible | Evidence: Gemini Live is TUI-local with nothing in ACP. |
| AG-KEY-031 | Shift+F6 | Mutes the live voice call. | None. | impossible | Evidence: Gemini Live is TUI-local with nothing in ACP. |
| AG-KEY-032 | F7 | Ends the live voice call. | None. | impossible | Evidence: Gemini Live is TUI-local with nothing in ACP. |
| AG-KEY-033 | Down from the prompt | Moves into the status rows (swarm, sub-agents). | Host. | missing | |
| AG-KEY-034 | Lists: Up/Down, PgUp/PgDn, Shift+Up/Down, Ctrl+Home/End | Moves and scrolls in lists and pickers. | Host. | partial | Menus take Up and Down only. |
| AG-KEY-035 | Lists: Left/Right | Switches tabs or pages. | Host. | missing | Relay has none of the tabbed panels yet. |
| AG-KEY-036 | Lists: Tab | Completes the highlighted suggestion; goes into folders for `@`. | Host. | partial | Tab completes in `/` and `@` menus; no folder descent. |
| AG-KEY-037 | y, n | Approve or reject a tool, command or artifact. | `session/request_permission` reply `allow` or `deny`. | partial | Buttons only; no y or n keys. |
| AG-KEY-038 | Shift+A, Shift+R | Approve or reject all artifacts in Review. | Host; the review goes back as a chat reply. | missing | |
| AG-KEY-039 | F2 in `/resume` | Renames a conversation. | None (`session/set_title` is `-32601`). | impossible | Evidence: `session/set_title` answers `-32601`. Stand-in: Relay's own session label. |
| AG-KEY-040 | F4 in `/resume` | Deletes a conversation. | `agy conversations clean <id>`; `session/delete` is `-32601`. | missing | |
| AG-KEY-041 | Ctrl+F in `/resume` | Flat or grouped by workspace. | Host over `session/list` (`cwd` per entry). | missing | |
| AG-KEY-042 | Ctrl+E in `/resume` | Expands or collapses a group. | Host. | missing | |
| AG-KEY-043 | Tab in `/resume` | Switches between the CLI tab and the Other tab of other surfaces' conversations. | None. | impossible | Evidence: ACP hides other apps' sessions and `load`, `resume`, `fork` answer `-32002`. |
| AG-KEY-044 | Transcript: `/` then n, Shift+N | Searches the conversation. | Host. | partial | Relay's Find bar uses Cmd+F, Enter and Shift+Enter instead. |
| AG-KEY-045 | Transcript: `[`, `]` | Previous or next prompt you sent. | Host. | missing | |
| AG-KEY-046 | Transcript: r, r | Rewinds to a prompt (chat only, files untouched). | Fork at `messageId` (see AG-IN-019). | missing | |
| AG-KEY-047 | Transcript: j, k, g, Shift+G | Scrolls; top and bottom. | Host. | partial | Native scrolling and "Jump to latest"; no j, k, g or Shift+G. |
| AG-KEY-048 | Transcript: q, Esc | Closes transcript mode. | Host. | missing | No transcript mode to close. |
| AG-KEY-049 | `/diff` panel keys | Left/Right or Tab switch All Changes, Per Turn, Commit Tree; Up/Down or K/J; Enter detail; N, Shift+N next and previous change; half-page keys; line comments then Esc to "Unsent Comments". | Host panel. | missing | |
| AG-KEY-050 | Artifact Review keys | Up/Down; h/l between open, approve, reject; y/n; Shift+A; Shift+R; p preview; Enter open; Esc submits the review; g, Shift+G, c comment, m raw mermaid, zoom. | Host panel. | missing | |
| AG-KEY-051 | `/agents` keys | Up/Down; Enter expands a group or opens Subagent Detail View; K kills a running sub-agent; Esc applies and exits. | Host panel. | missing | |
| AG-KEY-052 | `/permissions` keys | Up/Down or J/K; Left/Right or Tab across allow, deny, ask; E or Ctrl+G edits a rule; Enter saves; Esc back. | Host panel. | missing | |
| AG-KEY-053 | Swarm board keys | j/k, Enter, Space, p filter, Tab and Shift+Tab panes, Esc back. | Host panel. | missing | |
| AG-KEY-054 | `/config` keys | Up/Down, type to search, Left/Right change, Enter options, Esc. | Host panel. | missing | |
| AG-KEY-055 | Vim mode keys | Esc normal mode, i/a/o insert, v/V visual, motions, Enter submits in normal mode. | Host editor. | declined | Relay does not need Vim keys, decided on 31 December 2026. |

## Around the box

| ID | Item | What the CLI does | How Relay does it | Status | Note |
|---|---|---|---|---|---|
| AG-BOX-001 | Mode indicator | Bottom right shows `accept-edits`, `auto` or `plan`; nothing in default. | `current_mode_update`, `config_option_update` (`mode`). | done | |
| AG-BOX-002 | Placeholder per mode | e.g. `Auto mode: edits & safe commands auto-approved (shift+tab to cycle)`. | Host text keyed on the mode. | done | |
| AG-BOX-003 | Model and effort | Shown in the built-in status line. | `config_option_update` (`model`, `thought_level`). | done | |
| AG-BOX-004 | Quota bar | `▇ 82%` and reset `(3h)` (opt-in `usageIndicators`). | `agy usage --json`; `/usage` reply. | partial | Relay's limits view is global, not by the box. |
| AG-BOX-005 | Context on the divider | `ctx 42%` (opt-in). | `usage_update {used, size}`. | partial | Shown by the box whenever agy reports it, not only when `usageIndicators` is on. Hovering it shows the last request's cached, new, thinking and reply tokens. |
| AG-BOX-006 | Custom `statusLine` script | Runs a script with a JSON payload (cwd, title, model, context, quota, mode, sub-agents, pending input and more). | Host assembles most fields from ACP updates and `agy usage --json`, then runs the script. | missing | Cost, email, sandbox state, task count and transcript path have no ACP source, so those fields are impossible. |
| AG-BOX-007 | Running light, tips, progress | `runningLightSpeed`, `showTips`, OSC 9;4 progress while working. | Host. | partial | Relay shows "Working" and elapsed time; no tips. |
| AG-BOX-008 | Active sub-agents and background tasks | Listed below the prompt (`hideActiveItems`). | Sub-agent and background tool calls (shape unverified). | done | Live background tasks strip above the box plus /agents and /tasks. |
| AG-BOX-009 | Swarm status row | Title, latest post, count, `alt+s board`. | Inferred from swarm tool calls. | missing | |
| AG-BOX-010 | Queued message indicator | Count of queued messages below the prompt. | Host. | partial | The queued messages are listed above the box, not counted below it. |
| AG-BOX-011 | Window title (`/title`) | Live conversation title in the title bar. | `session_info_update.title`. | missing | Ignored by Relay. |
| AG-BOX-012 | Notifications | Desktop notification and bell on approval, question or finish (`notifications`). | Host on `request_permission`, `elicitation/create`, `end_turn`. | done | Relay's own session alerts. |

## Dialogs

| ID | Item | What the CLI does | How Relay does it | Status | Note |
|---|---|---|---|---|---|
| AG-ASK-001 | Command permission | "Run this command?" with Yes, the always-allow, conversation, Auto, tell-agy and always-deny variants, No. | ACP offers only `allow` (allow_once) and `deny` (reject_once); Relay shows those two. | partial | The question and its yes and no read as in the terminal; the always-allow, conversation, Auto and tell-agy answers are AG-ASK-009 to AG-ASK-012. |
| AG-ASK-002 | File edit permission | "Accept this file edit?" with an inline syntax-highlighted diff: "Yes, accept this change" / "No, reject this change"; "Yes, allow creation" / "No, deny creation". | `allow` or `deny`; diff from `toolCall.content`, shown in the ask. | partial | The question, the diff and the answers match; no syntax colours and no widening to a path. |
| AG-ASK-003 | File access outside the workspace | "Yes, allow access" / "Yes, and always allow access to '%s'" / "... in this conversation" / "No, deny access" / "No, and always deny access to '%s'". | `allow` or `deny`. | partial | Two options only. |
| AG-ASK-004 | MCP or other tool permission | "Yes, allow tool call" / "Yes, and always allow tool '%s'" / "... in this conversation" / "No, deny tool call" / "No, and always deny tool '%s'". | `allow` or `deny`. | partial | Two options only. |
| AG-ASK-005 | URL read or execute permission | "Yes, grant permission (for %s)" / "... in this conversation" / "No, deny permission" and always variants. | `allow` or `deny`. | partial | Two options only. |
| AG-ASK-006 | Sandbox elevation | "Yes, elevate" when a command must leave the sandbox. | Unknown over ACP. | done | Preserves Yes, elevate option wording and surfaces sandbox elevation note. |
| AG-ASK-007 | Auto-review escalation | In `auto` or `accept-edits`, an escalated request shows why. | `_meta.antigravity.autoReview {decision, mode, trigger.type}` on requests and tool calls. | done | Surfaces _meta.antigravity.autoReview escalation trigger and reason in the approval card. |
| AG-ASK-008 | Sub-agent request | Status alert, Alt+J jump, Ctrl+K approve. | Forwarded as an ordinary `session/request_permission`. | partial | Shown like any ask; no alert, jump or quick approve. |
| AG-ASK-009 | Always allow and always deny answers | "Yes, and always allow ..." and "No, and always deny ..." save a rule. | Write the rule to `permissions` in agy's settings.json (honoured by ACP), then answer `allow` or `deny`. | partial | For commands and file reads, the always answers save a `command(...)` or `read_file(...)` rule to agy settings.json as its terminal does, then answer agy; MCP tools and URLs have none yet. That agy honours a rule saved mid-session is from its docs, not checked live. |
| AG-ASK-010 | "Yes, and use Auto mode until you exit" | Approves and switches to Auto mode. | Answer `allow`, then `session/set_mode auto`. | done | |
| AG-ASK-011 | "... in this conversation" grants | Approves the same kind of call for the rest of the conversation. | None. | impossible | Evidence: ACP offered only allow_once and reject_once in every recorded request and the reply carries just an optionId. |
| AG-ASK-012 | "Yes/No, and tell agy what to do next/differently" | Answers and lets the person type guidance. | None as a permission answer. | partial | A no with a reason answers no and sends the reason into the running turn; there is no yes with guidance. |
| AG-ASK-013 | Questions (`ask_question`) | Inline question with options, a recommended answer and free text (grill-me, plan clarifications). | `elicitation/create` form, since Relay declares `elicitation.form`. | partial | Flat forms only (single or multi choice, booleans, one free-text field); other schemas are refused with `-32602`. |
| AG-ASK-014 | Trust folder prompt | "Yes, I trust this folder" on first run in a folder. | None observed over ACP. | done | Relay's own workspace trust step. |
| AG-ASK-015 | Settings Error screen | Shown on an invalid settings.json. | None; ACP falls back per field. | missing | The host would have to check settings.json itself. |
| AG-ASK-016 | Implementation plan artifact | Plan written to `implementation_plan.md` in the conversation's brain folder; status bar "/artifact to review"; Ctrl+R review with approve, reject, comment; `artifactReviewPolicy` decides whether the agent waits. | A `write_file` tool call with `rawInput.ArtifactMetadata`; turn ends "Reply to approve or review it with `/artifact`."; approval is a normal reply. | done | Surfaces an interactive Artifact Review card with preview, Approve, and Request changes controls. |
| AG-ASK-017 | Orchestrator plan selection | Orchestrator models may ask for a plan choice. | `NeedsPlanSelection` and `CommitUnifiedPlan` exist; wire form unknown. | missing | Wire form unverified. |
| AG-ASK-018 | Signed out | Sign-in screen with an OAuth URL, a paste-code option and license selection. | `-32000 Authentication required`, then `authenticate {methodId}`. | partial | Relay shows the signed-out state and waits; no in-app sign-in. |
| AG-ASK-019 | Logout | `/logout`. | ACP `logout` method. | done | /logout calls ACP logout. |

## Conversation

| ID | Item | What the CLI does | How Relay does it | Status | Note |
|---|---|---|---|---|---|
| AG-TXT-001 | Task list | Checklist in the transcript. | ACP `plan` update (`entries[{content, status}]`). | done | Whether agy emits `plan` is unverified. |
| AG-TXT-002 | Thinking | Collapsed summary; `/thinking on` streams it in full and keeps it open. | `agent_thought_chunk`, shown folded with its duration. | done | The on, off toggle is AG-CMD-019. |
| AG-TXT-003 | Verbosity | High, medium or low: groups tool calls or collapses them into a token summary. | Host-side over `tool_call`s. | partial | One fixed style. |
| AG-TXT-004 | Tool rows | Expand with Ctrl+O, "(ctrl+o to collapse)", "@@ N lines hidden @@". | `tool_call` and `tool_call_update`; Relay verbs Ran, Edited, Wrote, Read, Searched, Fetched, Used. | partial | Relay's own wording and fold; output clipped at 64 KB. |
| AG-TXT-005 | Background command | "(run in background)", moved to the background after a timeout; the turn stays open. | `run_command` `WaitMsBeforeAsync`. | partial | Shown as a running tool. |
| AG-TXT-006 | Mermaid, inline images, LaTeX | Rendered in the terminal. | Markdown text in `agent_message_chunk`. | partial | Depends on Relay's Markdown renderer; not checked. |
| AG-TXT-007 | `conversation://` links | Shown as an 8-character short id. | Plain text. | missing | |
| AG-TXT-008 | Turn token summary | Low verbosity shows token usage per turn. | `_meta.antigravity.turnUsage`, `usage` on the prompt result. | missing | Ignored. |
| AG-TXT-009 | Inline edit diff | Syntax-highlighted diff. | `content[type=diff]{path, oldText, newText}`. | partial | +/- lines and counts; no syntax colours. |
| AG-TXT-010 | `/diff` viewer | All Changes, Per Turn, Commit Tree; line comments sent to the agent. | Group diffs by prompt, git for commits, comments as prompt text. | partial | Inspector lists changed files only. |
| AG-TXT-011 | Artifact Review | Plans, walkthroughs, task lists, media; approve or reject each, comments, Shift+A. | Files from `write_file` calls with `ArtifactMetadata`; review goes back as a chat message. | done | Interactive Artifact Review card for plans, walkthroughs and task lists. |
| AG-TXT-012 | Walkthrough and task.md artifacts | Written to the conversation's brain folder. | Same as Artifact Review (inferred). | done | Detects walkthrough.md and task.md artifacts alongside implementation_plan.md. |
| AG-TXT-013 | Sub-agents | Grouped rows with status, `/agents` detail view, message a sub-agent with `@name` (invoke_subagent, browser, teamwork, boost, swarm). | Unverified: expected as tool calls. | done | Labels subagent tool calls as Delegated with role metadata and lists them in /agents and /swarm board. |
| AG-TXT-014 | Scheduled wake-ups and background completions | Timer row; agent wakes later. | Updates and asks arrive outside any `session/prompt`. | done | Transitions to working when scheduled wake-up or background updates arrive outside an active turn. |
| AG-TXT-015 | Browser agent screenshots | Saved as media artifacts. | Tool call content may carry images (unverified). | done | Renders base64 image blocks from tool call content directly inside tool steps. |
| AG-TXT-016 | Model or quota error | "Upgrade to keep going", "AI: %d (/credits to add more)". | Failed `session/prompt` with agy's text. | done | |
| AG-TXT-017 | Retry notices | Retries are silent. | Silent. | done | |
| AG-TXT-018 | Refusal, max tokens, max turn requests | Message for each stop reason. | `stopReason`. | done | |
| AG-TXT-019 | Plan tier and upgrade link | In `/usage` and `/credits`. | `session/new._meta.antigravity.tier {name, id, upgradeUri}`. | done | Captures _meta.antigravity.tier and displays it in /credits. |
| AG-TXT-020 | Update available notice | "update available", `agy update`. | None over ACP. | impossible | Evidence: no ACP message carries it. Stand-in: none; Relay's update checks cover Relay only. |
| AG-TXT-021 | Feedback survey | Shown after tasks (`showFeedbackSurvey`). | None over ACP. | impossible | Evidence: no ACP message or method carries the survey. |

## Sessions

| ID | Item | What the CLI does | How Relay does it | Status | Note |
|---|---|---|---|---|---|
| AG-SES-001 | New conversation | At start, `/clear`, `/new`. | `session/new {cwd, mcpServers}`. | done | |
| AG-SES-002 | Continue most recent (`-c`) | Opens the latest conversation. | `session/list` by `updatedAt`, then `session/load`. | missing | |
| AG-SES-003 | Resume by id | `--conversation`, `-r`, `/resume <id-or-prefix>`. | `session/load` (replays history) or `session/resume`. | done | |
| AG-SES-004 | List conversations | `/resume` picker. | `session/list` gives `sessionId, cwd, title, updatedAt`; `agy conversations list` adds size and status. | partial | Listed for the workspace folder in `/resume`; not across workspaces. |
| AG-SES-005 | Rename | `/rename`, F2. | None (`session/set_title` is `-32601`). | done | See AG-CMD-033. |
| AG-SES-006 | Delete | F4 in the picker. | `agy conversations clean`; `session/delete` is `-32601`. | missing | |
| AG-SES-007 | Auto title | Updates as the session goes on. | `session_info_update.title`. | missing | Ignored. |
| AG-SES-008 | Fork | `/fork [project_id]`. | `session/fork`; after a turn with `_meta.jetbrains.air.fork.messageId` (`step-N` ids). | partial | The whole conversation is copied; not from a chosen turn. |
| AG-SES-009 | Rewind or undo | `/rewind` reverts history and files; Esc Esc history only. | History only by fork at `messageId`. | partial | History rewind via session/fork + session/close, where agy names a point (see AG-CMD-032); file revert is impossible over ACP. |
| AG-SES-010 | Close | Exit. | `session/close`, which also stops sub-agents and background tasks. | done | Sends session/close on clean shutdown. |
| AG-SES-011 | Compact | `/compact [msg]` and auto-compaction. | `/compact` prompt. | done | |
| AG-SES-012 | Projects | `/projects`, `--project`, `--new-project`. | None in ACP or `agy acp` flags. | done | `/projects`, see AG-CMD-044. |
| AG-SES-013 | Custom agents | `/agents`, `--agent`, `agy agents`. | `agy acp --agent <name>` at process start; list with `agy agents`. | missing | Switching inside a running session is impossible; stand-in: a new process per agent. |
| AG-SES-014 | Modes | Shift+Tab, `--mode`, `agentMode`: `default`, `accept-edits`, `auto`, `plan`. | `session/set_mode` or `set_config_option mode`; `current_mode_update`. | done | |
| AG-SES-015 | Mode that skips every check | `--dangerously-skip-permissions`, `toolPermission: "always-proceed"` ("turbo"). | `agy acp --dangerously-skip-permissions`; settings.json. | partial | Relay offers a reversible Skip permissions choice at launch and during the session. It answers one-time tool requests without enabling the process flag or editing `toolPermission`. |
| AG-SES-016 | Model switch | `/model` saves the choice; `--model`. | `session/set_model` or `set_config_option model`. | partial | Session only; not saved to settings.json. |
| AG-SES-017 | Thinking level | `/effort`, `--effort`. | `set_config_option thought_level`. | partial | `none` and `max` unreachable. |
| AG-SES-018 | Orchestrator mode | Orchestrator models (Neon, Carbon, Argon). | Models in the list. | done | Planner and executor overrides only through settings.json. |
| AG-SES-019 | MCP servers | `/mcp`, `agy mcp`, `mcp_config.json`. | Config loaded by `agy acp`; client servers on `session/new.mcpServers`. | done | Manages MCP servers via /mcp (agy mcp subcommands). |
| AG-SES-020 | Plugins and marketplace | `/plugin`, `agy plugin`. | `agy plugin` subcommands; plugin skills arrive in the command list. | done | Manages plugins via /plugin (agy plugin subcommands). |
| AG-SES-021 | Skills | `/skills`, `/skills reload`. | Listed in `available_commands_update`; reload over ACP unknown. | done | See AG-CMD-039. |
| AG-SES-022 | Rules | AGENTS.md, GEMINI.md, `.agents/rules`. | Loaded by agy itself. | done | |
| AG-SES-023 | Hooks | `/hooks`. | `agy acp` runs the hooks files. | done | Browses configured hooks via /hooks. |
| AG-SES-024 | Permission rules | `/permissions`. | settings.json `permissions`, honoured by ACP. | done | Views and edits allow/ask/deny permission rules via /permissions. |
| AG-SES-025 | Additional directories | `/add-dir`, `--add-dir`. | `additionalDirectories` on `session/new` or `load`, or `agy acp --add-dir`. | done | Added through a copy opened with `additionalDirectories` (see AG-CMD-045); a resumed session needs them added again. |
| AG-SES-026 | Sandbox | `--sandbox`, `enableTerminalSandbox`. | `agy acp --sandbox`; `auto` mode turns it on. | done | Supports --sandbox launch flag and /sandbox toggle in settings.json. |
| AG-SES-027 | Remote control | `/remote-control`, `--remote-control`. | `agy remote-control start, status, stop`. | missing | |
| AG-SES-028 | Remote agents | `--remote-agent`, `/credentials`. | None in `agy acp`. | impossible | Evidence: `agy acp --help` has no `--remote-agent`. |
| AG-SES-029 | Usage and quota | `/usage`, `agy usage`. | `agy usage --json`, `/usage` prompt, `usage_update`, `turnUsage`. | partial | Relay's limits view; no per-turn tokens. |
| AG-SES-030 | Credits | `/credits`, `useG1Credits`. | `agy -p /credits`. | done | /credits displays plan tier and agy -p /credits output. |
| AG-SES-031 | Sign in and out | Sign-in screen, `/login`, `/logout`, `agy login --status`. | `authenticate {methodId}`, `logout`. | done | /login via ACP authenticate (+ /login status) and /logout via ACP logout. |
| AG-SES-032 | System prompt append | Not a TUI feature. | `_meta.antigravity.systemPrompt.append` (unused). | done | Not a CLI feature; nothing to match. |
