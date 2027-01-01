# Claude Code parity ledger

Taken from Claude Code 2.1.347 (Agent SDK types 0.3.347) on 2026-12-16. Statuses were checked against Relay's code on the feat/provider-commands branch.

## Commands

| ID | Item | What the CLI does | How Relay does it | Status | Note |
|---|---|---|---|---|---|
| CC-CMD-001 | `/advisor` | Sets the advisor model (`fable`, `opus`, `sonnet`, `off` or an id); with no argument opens a picker. | Message `/advisor <model or off>`; current value in `get_settings.applied.advisor`. | done | Runs in Claude Code's own program, out of sight, and its screen is drawn as a panel. |
| CC-CMD-002 | `/agents` | Prints a reminder; agents live in `.claude/agents/`. | Message; agent list from `initialize.agents`. | done | Lists advertised and .claude/agents/ subagents in a card. |
| CC-CMD-003 | `/auto-mode-setup` | Wizard with a review dialog for auto mode rules. | Message; wizard flags `--wizard ... --propose`, `--apply-file`. | done | Runs in Claude Code's own program, out of sight, and its screen is drawn as a panel. |
| CC-CMD-004 | `/autocompact` | Sets the auto-compact threshold (`auto` or tokens); dialog with no argument. | Message `/autocompact auto` or `/autocompact 500k`. | done | Runs in Claude Code's own program, out of sight, and its screen is drawn as a panel. |
| CC-CMD-005 | `/clear` (`/reset`, `/new`) | Clears the screen and starts a new conversation in the same session. | Message `/clear`, then `conversation_reset`; or a fresh process. | partial | Relay hides it and starts a new Relay session instead; old one kept. |
| CC-CMD-006 | `/color` | Colours the prompt bar (`red`, `blue`, `green`, `yellow`, `purple`, `orange`, `pink`, `cyan`, `default`). | Message `/color x`; the host draws the colour. | partial | Passed through; the colour is never drawn. |
| CC-CMD-007 | `/compact` | Summarizes the conversation with a "Compacting" spinner, then a boundary line. | Message `/compact [instructions]`; watch `system/status` and `system/compact_boundary`. | partial | Runs, but no compacting indicator or boundary marker. |
| CC-CMD-008 | `/config` (`/settings`) | Full settings panel with tabs (Status, Config, Usage). | `/config key=value`; `get_settings`, `apply_flag_settings`, `update_settings`. | done | Runs in Claude Code's own program, out of sight, and its screen is drawn as a panel. Relay's own `/settings` stays Relay's; Claude's is `/config`. With `key=value` it is passed on as text. |
| CC-CMD-009 | `/context` | Coloured context grid with a breakdown. | Message `/context` or `get_context_usage` (`gridRows`). | partial | A card with the model, the share used and each category from `get_context_usage`; no coloured grid. |
| CC-CMD-010 | `/design-consent` | Records design consent; prints text. | Message `/design-consent`. | done | |
| CC-CMD-011 | `/design-revoke` | Revokes design consent; prints text. | Message `/design-revoke`. | done | |
| CC-CMD-012 | `/effort` | Slider for `low`, `medium`, `high`, `xhigh`, `max`, `auto`; Left/Right move, Tab toggles ultracode, `s` for this session only. | Message `/effort <level>`; or `apply_flag_settings {effortLevel}`. | partial | Flat picker with the current value; no slider keys, no session-only choice. |
| CC-CMD-013 | `/extra-usage` | Renamed to `/usage-credits`. | Message. | done | |
| CC-CMD-014 | `/fast` | Fast mode on or off dialog | Applies `fastMode` to the current session through `apply_flag_settings`. | partial | Relay offers the On and Off choices when the provider allows the control. The picker does not copy the terminal’s Tab toggle. |
| CC-CMD-015 | `/focus` | Focus view that collapses turns (needs fullscreen). | Message; `system/init.view_mode`. | missing | Hidden by Relay; no collapsed view. |
| CC-CMD-016 | `/goal` | Sets or clears a goal with a goal indicator. | Message `/goal ...`; active goal message on stdout. | done | Passed through; active goal indicator shown around the box. |
| CC-CMD-017 | `/heapdump` | Writes heap files; hidden from the menu until typed in full. | Message. | partial | Relay lists it in the menu; the CLI hides it until typed. |
| CC-CMD-018 | `/import` | Picker to import from `codex`, `gemini` or `cursor` (`--dry-run`, `--yes`). | Message; in print mode lists findings and the confirming command. | done | Runs in Claude Code's own program, out of sight, and its screen is drawn as a panel. |
| CC-CMD-019 | `/init` | Runs the prompt that writes CLAUDE.md. | Message `/init`. | done | |
| CC-CMD-020 | `/insights` | Writes an HTML report. | Message. | done | |
| CC-CMD-021 | `/list-agents` (`/peers`) | Text list of peers. | Message. | done | |
| CC-CMD-022 | `/mcp` | Interactive server list with reconnect, enable, disable and OAuth. | Text `/mcp`; or `mcp_status`, `mcp_reconnect`, `mcp_toggle`, `mcp_authenticate`. | done | Interactive card from mcp_status with Reconnect, Enable/Disable, Authenticate, and /mcp subcommands. |
| CC-CMD-023 | `/model` | Picker with Left/Right effort, `s` for this session only and a cache warning. | `set_model` or message `/model <name>`; list from `initialize.models`. | partial | Picker with current value; no effort keys, no session-only choice, no cache warning. |
| CC-CMD-024 | `/output-style` | Lists and switches output styles. | Message `/output-style <style>`; list from `available_output_styles`. | done | |
| CC-CMD-025 | `/recap` | One-line recap of the session. | Message `/recap`. | done | |
| CC-CMD-026 | `/reload-plugins` | Reloads plugins (`--force`), prints text. | Message or `reload_plugins`. | done | |
| CC-CMD-027 | `/reload-skills` | Reloads skills, prints text. | Message or `reload_skills`. | done | |
| CC-CMD-028 | `/rename` (`/name`) | Renames the session; name shown on the prompt bar. | `rename_session {title, source:"host"}`; `system/session_title_changed`. | partial | Relay's own `/rename` renames the Relay session; Claude's shows as `provider:rename`; titles not synced. |
| CC-CMD-029 | `/security-review` | Runs the security review prompt. | Message. | done | |
| CC-CMD-030 | `/skill-doctor` | Prints a skill report. | Message. | done | |
| CC-CMD-031 | `/team-onboarding` | Prints onboarding text. | Message. | done | |
| CC-CMD-032 | `/ultrareview` | Cloud review of a PR or branch. | Message. | done | |
| CC-CMD-033 | `/usage` (`/cost`, `/stats`) | Settings panel on the Usage and Stats tabs. | Message `/usage` or `get_usage`. | partial | A card with the session cost and the plan limits from `get_usage`; no Stats tab. |
| CC-CMD-034 | `/usage-credits` | Opens the credits page in the browser. | Message; prints the URL when no browser. | partial | Passed through; the page is not opened. |
| CC-CMD-035 | `/__remote-workflow` | Server-launched sessions only. | Not for hosts. | done | Hidden by Relay, as the CLI hides it outside such sessions. |
| CC-CMD-036 | `/workflow-launch-exec` | Server-launched sessions only. | Not for hosts. | done | Hidden by Relay, as the CLI hides it outside such sessions. |
| CC-CMD-037 | `/batch` | Bundled skill: runs an instruction in batches. | Message `/batch <instruction>`. | done | |
| CC-CMD-038 | `/claude-api` | Bundled skill: Claude API reference. | Message. | done | |
| CC-CMD-039 | `/claude-approvals` | Bundled skill: approvals policy help. | Message. | done | |
| CC-CMD-040 | `/code-review` (`/review`) | Bundled skill: reviews a diff at a level (`--fix`, `--comment`). | Message. | done | |
| CC-CMD-041 | `/dataviz` | Bundled skill: chart guidance. | Message. | done | |
| CC-CMD-042 | `/debug` | Bundled skill: debugs an issue. | Message. | done | |
| CC-CMD-043 | `/deep-research` | Bundled workflow: researches a question. | Message. | done | |
| CC-CMD-044 | `/design` | Bundled skill: design brief, consent or revoke. | Message. | done | |
| CC-CMD-045 | `/design-sync` | Bundled skill: design sync. | Message. | done | |
| CC-CMD-046 | `/doctor` (`/checkup`) | Bundled skill: health check, `prompt-audit`. | Message. | done | |
| CC-CMD-047 | `/eval-builder` | Bundled skill: eval questions. | Message. | done | |
| CC-CMD-048 | `/fewer-permission-prompts` | Bundled skill: suggests allow rules. | Message. | done | |
| CC-CMD-049 | `/loop` (`/proactive`) | Bundled skill: runs a prompt on an interval. | Message. | done | |
| CC-CMD-050 | `/plugin-authoring` | Bundled skill: plugin help. | Message. | done | |
| CC-CMD-051 | `/run` | Bundled skill: runs the project's app. | Message. | done | |
| CC-CMD-052 | `/run-skill-generator` | Bundled skill: writes a run skill. | Message. | done | |
| CC-CMD-053 | `/schedule` (`/routines`) | Bundled skill: scheduled cloud tasks. | Message. | done | |
| CC-CMD-054 | `/send-to-project` | Bundled skill: sends work to another project. | Message. | done | |
| CC-CMD-055 | `/simplify` | Bundled skill: simplifies code. | Message. | done | |
| CC-CMD-056 | `/update-config` | Bundled skill: edits settings. | Message. | done | |
| CC-CMD-057 | `/verify` | Bundled skill: verifies a change. | Message. | done | |
| CC-CMD-058 | `/workflow-authoring` | Bundled skill: workflow script help. | Message. | done | |
| CC-CMD-059 | `/access` | Read-only list of verification programs. | None known. | done | Runs in Claude Code's own program, out of sight, and its screen is drawn as a panel. |
| CC-CMD-060 | `/add-dir` | Adds a working directory with path completion; Tab accepts, then confirm. | `register_repo_root`, `apply_flag_settings {permissions:{additionalDirectories}}`, or `--add-dir` at launch. | done | Validates and adds directories via apply_flag_settings and register_repo_root, and lists added directories when called bare. |
| CC-CMD-061 | `/artifacts` | Lists artifacts. | None known. | missing | |
| CC-CMD-062 | `/artifact-capabilities` | Artifact capability reference. | None known. | missing | |
| CC-CMD-063 | `/artifact-diagramming` | Artifact diagram reference. | None known. | missing | |
| CC-CMD-064 | `/autofix-pr` | Cloud session that watches the PR. | None known in print mode. | partial | Offered, and runs the same way as Claude Code's other screens, but not tried here: it starts a cloud session. |
| CC-CMD-065 | `/background` (`/bg`) | Detaches the session as a background agent. | Not for a host that owns the process; `claude --bg`. | missing | Relay sessions already outlive the window. |
| CC-CMD-066 | `/branch` | Branches the conversation and switches into it. | Restart with `--resume <id> --fork-session`. | partial | `/branch` and `/fork` start a new session on a copy made with `--fork-session` and show it; the first session is kept beside it and not switched away from. |
| CC-CMD-067 | `/btw` | Side question overlay with no tools, kept out of history. | `side_question {question, history}`. | partial | The question and its answer from `side_question` are shown as a card, asked with the earlier side answers; no overlay keys (copy, fork, clear, scroll). |
| CC-CMD-068 | `/bug` (`/share`) | Feedback dialog with consent. | `submit_feedback`. | done | Runs in Claude Code's own program, out of sight, and its screen is drawn as a panel. |
| CC-CMD-069 | `/feedback` | Feedback dialog with consent. | `submit_feedback`. | done | Runs in Claude Code's own program, out of sight, and its screen is drawn as a panel. |
| CC-CMD-070 | `/cd` | Moves the session to another directory with path completion. | `set_cwd {path}` (asks for trust on a new folder), or restart with `--resume`. | done | Changes working directory via set_cwd, surfacing needs_trust without bypassing trust. |
| CC-CMD-071 | `/changelog` (`/release-notes`) | Browses release notes. | Host fetches the changelog page. | done | Runs in Claude Code's own program, out of sight, and its screen is drawn as a panel. |
| CC-CMD-072 | `/chrome` (`/claude-in-chrome`) | Chrome settings and tasks. | Launch flag `--chrome`. | done | Reports --chrome launch state and flag support. |
| CC-CMD-073 | `/copy` | Copies the Nth-latest reply; picker for code blocks; `w` writes to a file. | Host-local from the transcript. | partial | Relay `/copy` copies the last reply only; no N, no block picker, no write. |
| CC-CMD-074 | `/desktop` (`/app`) | Continues in Claude Desktop. | `claude --desktop --resume <id>`. | done | Runs in Claude Code's own program, out of sight, and its screen is drawn as a panel. Claude Desktop opens on the conversation. |
| CC-CMD-075 | `/design-login` | Design sign-in in the browser. | None known. | missing | |
| CC-CMD-076 | `/diff` | Diff panel with per-turn views and an `ask` button for a file. | Host-local: `git diff` plus each turn's `structuredPatch`. | partial | Relay `/diff` shows changed files in the inspector; no per-turn view or "ask about this file". |
| CC-CMD-077 | `/exit` (`/quit`) | Exits. | Host ends the process. | partial | Relay uses `/end`; `/exit` and `/quit` are offered for Codex only. |
| CC-CMD-078 | `/export` | Plain-text export with a copy or save dialog. | `export_conversation` gives `{text, default_filename}`. | partial | Saves the export from `export_conversation` to a file in the session folder, never over an existing one; no copy-to-clipboard choice. |
| CC-CMD-079 | `/fork` | Copies the conversation into a background session. | Second process with `--resume <id> --fork-session`. | partial | The copy opens as a session of its own, not in the background. |
| CC-CMD-080 | `/help` | Help dialog and command list. | Host-local. | done | Runs in Claude Code's own program, out of sight, and its screen is drawn as a panel. |
| CC-CMD-081 | `/hooks` | Read-only hook browser. | `get_hooks_listing`. | done | Runs in Claude Code's own program, out of sight, and its screen is drawn as a panel. |
| CC-CMD-082 | `/ide` | IDE connection status. | Launch flag `--ide`. | done | Reports desktop host and --ide launch state. |
| CC-CMD-083 | `/install-github-app` | Account setup wizard. | None; open the web page. | partial | Offered, and runs the same way as Claude Code's other screens, but not tried here: it changes a GitHub account. |
| CC-CMD-084 | `/install-slack-app` | Account setup wizard. | None; open the web page. | partial | Offered, and runs the same way as Claude Code's other screens, but not tried here: it changes a Slack workspace. |
| CC-CMD-085 | `/web-setup` | Account setup wizard. | None; open the web page. | partial | Offered, and runs the same way as Claude Code's other screens, but not tried here: it links an account. |
| CC-CMD-086 | `/remote-env` | Remote environment setup. | None; open the web page. | done | Runs in Claude Code's own program, out of sight, and its screen is drawn as a panel. |
| CC-CMD-087 | `/mobile` | Mobile app setup. | None; open the web page. | done | Runs in Claude Code's own program, out of sight, and its screen is drawn as a panel. |
| CC-CMD-088 | `/passes` | Guest passes. | None; open the web page. | done | Runs in Claude Code's own program, out of sight, and its screen is drawn as a panel. |
| CC-CMD-089 | `/stickers` | Sticker offer. | None; open the web page. | partial | Offered, and runs the same way as Claude Code's other screens, but not tried here: it opens a shop. |
| CC-CMD-090 | `/radio` | Radio feature. | None; open the web page. | done | Runs in Claude Code's own program, out of sight, and its screen is drawn as a panel. It opens the browser. |
| CC-CMD-091 | `/powerup` | Powerup flow. | None; open the web page. | done | Runs in Claude Code's own program, out of sight, and its screen is drawn as a panel. |
| CC-CMD-092 | `/upgrade` | Plan upgrade. | None; open the web page. | partial | Offered, and runs the same way as Claude Code's other screens, but not tried here: it opens a purchase. |
| CC-CMD-093 | `/privacy-settings` | Privacy settings. | None; open the web page. | done | Runs in Claude Code's own program, out of sight, and its screen is drawn as a panel. |
| CC-CMD-094 | `/keybindings` | Opens `~/.claude/keybindings.json`. | Host opens the file. | done | Runs in Claude Code's own program, out of sight, and its screen is drawn as a panel. The file opens in the Mac's text editor. |
| CC-CMD-095 | `/login` | Browser sign-in with code entry. | `claude_authenticate`, `claude_oauth_callback`, `claude_oauth_wait_for_completion`; or `claude auth login`. | done | Starts claude_authenticate, shows sign-in link, accepts /login <code> via claude_oauth_callback, and reports /login status. |
| CC-CMD-096 | `/logout` | Signs out. | `claude auth logout`. | done | Runs claude auth logout and reports the result. |
| CC-CMD-097 | `/memory` | Edits CLAUDE.md files, toggles auto memory, views entries. | `get_context_usage.memoryFiles`, `system/init.memory_paths`; host opens files; `autoMemoryEnabled` setting. | done | Runs in Claude Code's own program, out of sight, and its screen is drawn as a panel. Files open in the Mac's text editor. |
| CC-CMD-098 | `/permissions` (`/allowed-tools`) | Rule manager with Allow, Ask, Deny, Workspace and Auto mode tabs. | Read `list_permission_rules`; write settings files, `apply_flag_settings {permissions}` or `updatedPermissions`. | done | Runs in Claude Code's own program, out of sight, and its screen is drawn as a panel. |
| CC-CMD-099 | `/plan` | Enters plan mode, optionally starting the task. | `set_permission_mode {mode:"plan"}`, then send the description. | done | |
| CC-CMD-100 | `/plugin` | Plugin manager with Discover, Installed, Marketplaces and Built-in tabs. | `claude plugin ...` subcommands, then `reload_plugins`. | done | Interactive card from claude plugin list --json with Enable, Disable, Uninstall, Install, Marketplaces, and reload_plugins. |
| CC-CMD-101 | `/rate-limit-options` | Menu when a limit is hit. | None; host reads `rate_limit_event` and `result` errors. | done | Runs in Claude Code's own program, out of sight, and its screen is drawn as a panel. |
| CC-CMD-102 | `/remote-control` (`/rc`) | Makes the session reachable from claude.ai. | `remote_control` control (fields to check). | done | Toggles remote_control, displays session URL card, and shows a footer indicator. |
| CC-CMD-103 | `/restart` (`/update`) | Restarts to apply an update. | Host restarts the process with `--resume`. | partial | No `/restart` command; Relay restarts sessions only on its own. |
| CC-CMD-104 | `/resume` (`/continue`) | Full-screen session picker with search, preview, rename and scope keys. | List transcripts or SDK `listSessions()`; start with `--resume <id>`. | partial | Lists Claude Code own conversations for the folder, with search, and carries one on in a new session; no preview, rename, pull-request search, or all-projects, worktree and branch scopes. |
| CC-CMD-105 | `/rewind` (`/checkpoint`, `/undo`) | Pick a past prompt, then **Restore code and conversation**, **Restore conversation**, **Restore code**, **Summarize from here**, **Summarize up to here** or **Never mind**; old prompt goes back in the box. | `rewind_conversation` plus `rewind_files` (needs the checkpointing env var). | done | Offers Restore code and conversation, Restore conversation, Restore code, Summarize from here, Summarize up to here, and Never mind. |
| CC-CMD-106 | `/sandbox` | Toggles the sandbox. | Setting `sandbox` via `--settings`. | done | Toggles sandbox via apply_flag_settings with picker and footer indicator. |
| CC-CMD-107 | `/scroll-speed` | Sets terminal scroll speed. | None. | impossible | Terminal renderer setting with no route; the window scrolls natively. |
| CC-CMD-108 | `/tui` | Terminal UI options. | None. | impossible | Terminal renderer setting with no route and no meaning in a window. |
| CC-CMD-109 | `/terminal-setup` | Configures the terminal's key handling. | None. | impossible | Configures the terminal emulator itself; nothing to configure in a window. |
| CC-CMD-110 | `/theme` | Syntax and colour theme picker. | Host theme. | done | Runs in Claude Code's own program, out of sight, and its screen is drawn as a panel. Offered as `/provider:theme`, since Relay has a `/theme` of its own. |
| CC-CMD-111 | `/voice` | Voice dictation. | Claude Code's own dictation, in its hidden program. | done | /voice and the mic button have Claude Code listen and put its words in the message box. Apple listens when Claude Code can't, or when chosen in Settings. |
| CC-CMD-112 | `/vim` | Removed in 2.1.92; now `/config` Editor mode. | Not applicable. | done | Not in 2.1.347; nothing to match. |
| CC-CMD-113 | `/setup-bedrock` | Bedrock provider wizard. | Env vars at launch. | missing | |
| CC-CMD-114 | `/setup-vertex` | Vertex provider wizard. | Env vars at launch. | missing | |
| CC-CMD-115 | `/ship` | PR watch skill. | Not in the print-mode command list (why: to check). | partial | Offered, and runs the same way as Claude Code's other screens, but not tried here: it acts on a pull request. |
| CC-CMD-116 | `/ship:review` | PR review skill. | Not in the print-mode command list. | missing | |
| CC-CMD-117 | `/steward` | PR watch skill. | Not in the print-mode command list. | partial | Offered, and runs the same way as Claude Code's other screens, but not tried here: it acts on a pull request. |
| CC-CMD-118 | `/skills` | Skill list with token counts; `t` sorts, Space cycles visibility. | `reload_skills`, `get_context_usage.skills`; visibility is `skillOverrides`. | done | Runs in Claude Code's own program, out of sight, and its screen is drawn as a panel. |
| CC-CMD-119 | `/slides` | Artifact skill. | Only in sessions with artifacts. | missing | |
| CC-CMD-120 | `/whiteboard` | Artifact skill. | Only in sessions with artifacts. | missing | |
| CC-CMD-121 | `/motion` | Artifact skill. | Only in sessions with artifacts. | missing | |
| CC-CMD-122 | `/status` | Settings panel on the Status tab (version, session, cwd, login, model, MCP, setting sources). | `get_status` (ready-made sections and rows). | partial | A card with the sections and rows Claude Code gives for its Status tab; no Config and Usage tabs. |
| CC-CMD-123 | `/statusline` | Configures the status line through a subagent. | Host draws its own footer. | done | Interactive card and /statusline `<item>` on\|off\|reset to configure footer items. |
| CC-CMD-124 | `/stop` | Stops a background session. | `stop_task`. | partial | Relay `/stop` interrupts the turn, which is a different action. |
| CC-CMD-125 | `/subtask` | Starts a subtask. | Task messages. | done | Runs in Claude Code's own program, and what came of it is part of the conversation. |
| CC-CMD-126 | `/workflows` | Workflow view. | Task messages. | done | Runs in Claude Code's own program, out of sight, and its screen is drawn as a panel. |
| CC-CMD-127 | `/tags` | Tag view for background sessions. | Task messages. | missing | |
| CC-CMD-128 | `/tasks` (`/bashes`) | Background shells and subagents; open one, see output tail, stop it. | `background_tasks_changed`, `task_*`, `get_task_output`, `stop_task`. | done | Live background tasks card and footer strip with View output, Stop task, and Stop all. |
| CC-CMD-129 | `/teleport` (`/tp`) | Pulls a cloud session. | `claude --teleport`. | done | Supports --teleport launch flag and /teleport guidance card. |
| CC-CMD-130 | `/pr-comments` | Removed in 2.1.91. | Not applicable. | done | Not in 2.1.347; Relay refuses it as unavailable. |
| CC-CMD-131 | `/vim` (removed) | Removed in 2.1.92. | Not applicable. | done | Not in 2.1.347; Relay refuses it as unavailable. |
| CC-CMD-132 | `/ultraplan` | Removed. | Not applicable. | done | Not in 2.1.347; Relay refuses it as unavailable. |
| CC-CMD-133 | User skills | `~/.claude/skills/<name>`; run as `/name args`. | In `initialize.commands`; sent as a message. | done | |
| CC-CMD-134 | Project skills and commands | `.claude/skills`, `.claude/commands/*.md`; run as `/name args`. | Same as user skills. | done | Not exercised in the recordings. |
| CC-CMD-135 | Plugin skills and commands | Named `plugin:name`; the menu also matches the bare name and inserts the full one. | Same list. | partial | Shown, but only prefix match on the full name; no bare-name match. |
| CC-CMD-136 | claude.ai synced skills | Short name with the `anthropic-skills:` alias in one row, ending "(claude.ai sync)". | Arrive in a later `commands_changed`. | partial | Relay lists the name and alias as two separate rows. |
| CC-CMD-137 | Bundled workflows | `deep-research`, ending "(dynamic workflow)". | Message. | done | |
| CC-CMD-138 | MCP prompts | Named like `mcp__server__prompt` or `server:prompt (MCP)`; arrive when the server connects. | `commands_changed`; headless behaviour to check. | partial | Names with a space, like `server:prompt (MCP)`, are dropped by Relay's name filter. |
| CC-CMD-139 | Subagents | Not commands: picked with `@` or typed `@agent-<name>`. | `initialize.agents`; send `@agent-<name>` without `client_composed`. | done | Lists advertised and .claude/agents/ subagents on @ and lets manually typed @agent-<name> resolve. |

## Input

| ID | Item | What the CLI does | How Relay does it | Status | Note |
|---|---|---|---|---|---|
| CC-IN-001 | `/` at start | Opens the command menu; text after the name is arguments. | Line sent as a user message; menu from `initialize.commands`. | done | |
| CC-IN-002 | `/` mid-prompt | After a space, `/com` completes command names; Tab inserts; runs only at the start. | Host-local completion over the same list. | missing | |
| CC-IN-003 | Several skills in one message | `/a /b text` chains up to six skills. | One message; headless chaining to check. | partial | Works only by picking the first command and typing the rest as its argument; unverified. |
| CC-IN-004 | `/` menu matching | Matches name or alias from the start of the name or a word, ignoring `:`, `_`, `-`; close matches after a typo; Enter sends the text as typed; `No commands match "/name"`. | Host-local. | partial | Prefix of the full name only; aliases are separate rows; unknown names are refused with a message, not sent. |
| CC-IN-005 | `@` file and folder mention | Fuzzy path completion; Tab or Enter accepts; file content attached. | `file_suggestions {query}`; send `@path` text without `client_composed`. | partial | Relay's own lister and ranking, chip sent as `@"/abs/path"`; a typed `@path` is sent with `client_composed`, so not expanded. |
| CC-IN-006 | `@` session mention | Suggests other live sessions. | None known. | missing | |
| CC-IN-007 | `@agent` mention | `@` lists subagents next to files; manual `@agent-<name>`. | Runtime catalogue, with selected references sent through Claude Code’s own mention parser. | done | Offers advertised and disk subagents in the picker and resolves manually typed @agent-<name> references. |
| CC-IN-008 | `@server:protocol://path` | MCP resources in the `@` list; the resource is attached. | Send the text as typed; `mcp_read_resource`. | missing | |
| CC-IN-009 | `!` shell mode | Runs a command directly; output joins the context; Tab completes from `!` history; Esc, Backspace or Ctrl+U on empty leaves. | No control request found; host runs it and sends the output. | partial | Runs, shows the output and hands it to Claude Code under the terminal tags, and Esc or Stop ends it with whatever it started; no Tab completion from `!` history, no path list, and `respondToBashCommands` is not read. |
| CC-IN-010 | `#` memory shortcut | Gone in 2.1.347. | Not applicable. | done | Not in 2.1.347; nothing to match. |
| CC-IN-011 | `&` background prefix | Not a prompt prefix in 2.1.347. | Not applicable. | done | Not in 2.1.347; nothing to match. |
| CC-IN-012 | `:` emoji shortcode | `:heart:` replaced on the closing colon; `:hea` suggests. | Host-local. | missing | |
| CC-IN-013 | `?` on empty input | Toggles the shortcut help panel. | Host-local. | done | |
| CC-IN-014 | Paste image | Ctrl+V inserts an `[Image #N]` chip that can be referred to by position. | Image blocks before the text. | partial | Paste, drop and attach button work; chips are not positional `[Image #N]` references. |
| CC-IN-015 | Drag and drop files | Dropping an image adds it like a paste; a typed image path also works. | Image or document blocks, or `@path`. | done | Any file, up to 12 items. Images, PDF, text and office documents (as Markdown) go inside the message, a workspace file as `@path`, and any other as a copy whose path Claude Code is told and may read. |
| CC-IN-016 | Paste long text | Over 800 characters or three lines collapses to `[Pasted text #1 +120 lines]`; marked as pasted. | `pasted_content` or `inline_pastes` on the user message. | partial | More than 800 characters or three lines shows as `[Pasted text #1 +N lines]`, Backspace takes it out whole and the full text is sent; it is not marked to Claude Code as pasted. |
| CC-IN-017 | Invisible characters | Removed on Enter with a notice. | Host-local. | missing | |
| CC-IN-018 | `\` then Enter | Newline. | Host-local. | done | |
| CC-IN-019 | Option+Enter | Newline. | Host-local. | done | |
| CC-IN-020 | Shift+Enter | Newline. | Host-local. | done | |
| CC-IN-021 | Ctrl+J | Newline. | Host-local. | done | |
| CC-IN-022 | `ultrathink` keyword | Adds an in-context instruction, raises the turn to `xhigh` and draws the word in rainbow colours. | Word in the message; per-turn raise for a host to check. | missing | No rainbow, no raise. |
| CC-IN-023 | Queue while working | Enter queues; queued entries shown in grey; Up takes them back; Ctrl+Enter sends now. | `uuid` plus `priority` `next`, `later` or `now`; `cancel_async_message`. | partial | Messages can be sent mid-turn, but no queued list, no take-back, and steer is refused. |
| CC-IN-024 | Prompt suggestions | Grey suggestion after a reply; Tab or Right accepts. | `--prompt-suggestions`, then `prompt_suggestion` lines. | partial | Claude Code is asked for suggestions and one is shown in the empty box, Tab or Right takes it; not seen live yet, since a one-word reply gets none. |
| CC-IN-025 | First-open example prompt | Grey example from git history. | Host-local. | missing | |
| CC-IN-026 | Command history | Up and Down per working directory, across sessions, from `~/.claude/history.jsonl`. | Host reads and writes the same file. | done | |
| CC-IN-027 | Ctrl+R reverse search | Inline search or dialog with session, project and all scopes. | Host-local over the same store. | partial | A search list over the history of this folder; no session, project and all scopes. |
| CC-IN-028 | Stash | Ctrl+S stashes and restores the draft. | Host-local. | done | |
| CC-IN-029 | External editor | Ctrl+G edits the prompt in `$EDITOR`. | Host-local. | missing | |
| CC-IN-030 | Spell check | Optional underline. | Native text box spell check. | done | |
| CC-IN-031 | Voice dictation | Hold or tap Space. | Claude Code's own dictation, in its hidden program. | done | Hold Space on an empty box, click the mic button, or run /voice for dictation into the box. |
| CC-IN-032 | Input length | No small fixed cap. | Not applicable. | partial | Relay refuses a message over 128 KB and keeps it in the box. |

## Keys

| ID | Item | What the CLI does | How Relay does it | Status | Note |
|---|---|---|---|---|---|
| CC-KEY-001 | Enter | Sends, or queues while working. | User message. | done | |
| CC-KEY-002 | Ctrl+X Enter | Sends marked to wait its turn. | `priority:"later"`. | missing | |
| CC-KEY-003 | Ctrl+Enter, Ctrl+X Ctrl+S | Sends queued messages and the draft now. | `priority:"now"`, `origin:{kind:"human"}`. | missing | |
| CC-KEY-004 | Esc | Interrupts the turn, closes a dialog, declines a permission prompt. | `interrupt`; deny answer. | done | |
| CC-KEY-005 | Esc Esc | Clears a non-empty draft; on empty input opens the rewind menu. | Host-local plus `rewind_conversation`, `rewind_files`. | done | |
| CC-KEY-006 | Ctrl+C | Interrupts; else clears input; second press exits. | `interrupt`. | done | |
| CC-KEY-007 | Ctrl+D | Exits when pressed twice. | None. | impossible | Exits the terminal process; a window closes another way, and Ctrl+D is forward delete. |
| CC-KEY-008 | Ctrl+L | Redraws the screen. | None. | impossible | Terminal redraw with no meaning in a window. |
| CC-KEY-009 | Cmd+K | Clears the screen. | None. | impossible | Terminal screen clear with no meaning in a window. |
| CC-KEY-010 | Ctrl+O | Transcript viewer: full tool detail, timestamps, model per message. | Host-local. | partial | Steps fold open one by one; no verbose view, timestamps or model per message. |
| CC-KEY-011 | Ctrl+T | Shows or hides the task checklist. | Host-local from task tool calls. | missing | |
| CC-KEY-012 | Ctrl+B, Ctrl+X Ctrl+B | Backgrounds the running command or subagent. | `background_tasks {tool_use_id}`. | done | Both shortcuts send Claude Code’s background task request. |
| CC-KEY-013 | Ctrl+X Ctrl+K | Stops all background subagents (press twice). | `stop_task` per task. | done | Double Ctrl+X Ctrl+K stops all running background tasks via stop_task. |
| CC-KEY-014 | Ctrl+R | Reverse history search. | Host-local. | done | |
| CC-KEY-015 | Up, Down, Ctrl+P, Ctrl+N | Move in a multi-line draft first, then history; Up takes back queued messages. | Host-local; `cancel_async_message`. | partial | Up, Down, Ctrl+P and Ctrl+N move in the draft first, then recall history; no queued take-back. |
| CC-KEY-016 | Ctrl+S | Stash and restore the draft. | Host-local. | done | |
| CC-KEY-017 | Ctrl+G, Ctrl+X Ctrl+E | Open the prompt in an editor. | Host-local. | missing | |
| CC-KEY-018 | Ctrl+V | Pastes an image. | Image block. | partial | Cmd+V works; Ctrl+V does not. |
| CC-KEY-019 | Ctrl+J | Newline. | Host-local. | done | |
| CC-KEY-020 | Shift+Enter, Option+Enter, `\` Enter | Newline. | Host-local. | done | |
| CC-KEY-021 | Shift+Tab | Cycles Manual, accept edits, plan, then bypass permissions and auto where available. | `set_permission_mode`; `system/status.permissionMode` confirms. | done | |
| CC-KEY-022 | Option+P | Model picker without clearing the prompt. | `set_model`. | done | The picker preserves the prompt and attachments. |
| CC-KEY-023 | Option+T | Toggles extended thinking. | `set_max_thinking_tokens`. | partial | Switches between disabled and the session’s default budget. Always-thinking models report that constraint. |
| CC-KEY-024 | Option+O | Toggles fast mode. | `/fast`. | done | Uses the session-only Fast setting where available. |
| CC-KEY-025 | Ctrl+_, Ctrl+Shift+- | Undo an input edit. | Relay's own history of the draft. | done | Also Cmd+Z and Ctrl+Z. |
| CC-KEY-026 | Tab | Accepts a suggestion; on a permission prompt opens a comment field. | Host-local. | partial | Tab accepts in menus; no comment on approval. |
| CC-KEY-027 | Right arrow | Accepts the prompt suggestion. | Host-local. | done | |
| CC-KEY-028 | Left arrow on empty prompt | Opens the agent view. | None. | impossible | Terminal agent view with no route; Relay's sidebar lists sessions instead. |
| CC-KEY-029 | `?` on empty prompt | Shortcut help. | Host-local. | done | |
| CC-KEY-030 | Space hold or tap | Push to talk dictation. | Host-local. | done | Holding Space on an empty box has Claude Code listen until release. |
| CC-KEY-031 | Ctrl+Z | Suspends the CLI. | None. | impossible | Terminal job control with no meaning in a window. |
| CC-KEY-032 | Readline keys | Ctrl+A, E, K, U, W, Y and Alt+B, F, D, Y with a kill ring. | Native text editing. | partial | Ctrl+A, E, K, U, W and Option+arrows work; Ctrl+Y and the Alt keys use the system kill buffer, not a kill ring. |
| CC-KEY-033 | `command:<name>` binding | Binds any key to a command. | Host-local. | missing | |
| CC-KEY-034 | Autocomplete keys | Tab accepts, Esc dismisses, Up and Down move. | Host-local. | done | |
| CC-KEY-035 | Select list keys | Up, Down, j, k, Ctrl+N, Ctrl+P, PageUp, PageDown, Home, End, Enter, Esc. | Host-local. | partial | Arrows, Enter and Esc only. |
| CC-KEY-036 | Confirmation and permission keys | Enter yes, Esc no, Up and Down, Space toggle, Tab comment, Shift+Tab "allow for the session" or "approve", Ctrl+X R report, Ctrl+X Y and Ctrl+X O for auto mode blocks. | Host-local. | partial | Number keys, Enter and Esc answer; no Space, Tab to the comment, Shift+Tab or Ctrl+X chords. |
| CC-KEY-037 | Tab keys | Tab or Right next tab, Shift+Tab or Left previous. | Host-local. | missing | Relay has no tabbed panels yet. |
| CC-KEY-038 | Model picker keys | Left and Right change effort, `s` this session only. | Host-local. | missing | Flat list. |
| CC-KEY-039 | Effort slider keys | Left and Right, Tab ultracode, `s` session only. | Host-local. | missing | Flat list. |
| CC-KEY-040 | History search keys | Ctrl+R next, Esc or Tab accept, Enter run, Ctrl+C cancel, Ctrl+S scope. | Host-local. | missing | |
| CC-KEY-041 | Transcript viewer keys | `?`, `{` and `}` previous and next prompt, Ctrl+E show all, `[` dump, `v` open in editor, `q` or Esc exit. | Host-local. | missing | Relay has Find and "Jump to latest". |
| CC-KEY-042 | Scrolling keys | PageUp, PageDown, Ctrl+Home, Ctrl+End, wheel, Shift+arrows selection, Cmd+C copy. | Native. | done | |
| CC-KEY-043 | `/btw` overlay keys | Space, Enter or Esc dismiss, Up and Down scroll, Shift+Left and Right older answers, `c` copy, `f` fork, `x` clear. | Host-local. | missing | |
| CC-KEY-044 | Diff dialog keys | Up, Down, Enter, Esc, Tab to source picker, Left and Right source. | Host-local. | missing | |
| CC-KEY-045 | Footer task row keys | Left, Right, Up, Down, Enter open, `x` stop, Esc. | Host-local. | missing | |
| CC-KEY-046 | Attachment keys | Left and Right move, Backspace or Delete remove, Down or Esc exit. | Host-local. | partial | Remove button by mouse only. |
| CC-KEY-047 | Plugin dialog keys | Space toggle, `i` install, `f` favourite. | Host-local. | missing | |
| CC-KEY-048 | Settings panel keys | `/` search, Enter or Space change, `r` retry, `f` fix usage, Esc close. | Host-local. | missing | |
| CC-KEY-049 | Vim mode | `editorMode: "vim"`: insert, normal and visual modes with motions, operators and text objects. | Host-local editor feature. | declined | Relay does not need Vim keys, decided on 31 December 2026. |
| CC-KEY-050 | Keybindings file | `~/.claude/keybindings.json` rebinds keys per context, hot-reloaded, with chords. | Host reads the same file. | missing | |

## Around the box

| ID | Item | What the CLI does | How Relay does it | Status | Note |
|---|---|---|---|---|---|
| CC-BOX-001 | Default status line | Footer with mode, hints, model, context left and PR badge. | Host draws it from `system/init`, `system/status`, `get_settings`, `get_context_usage`, `result`. | partial | Footer shows branch or folder and provider name only. |
| CC-BOX-002 | Custom status line script | Runs the user's `statusLine` command with a JSON payload and prints its output. | Host runs the script itself with the same payload. | impossible | Print mode never runs the script (the spike's script wrote nothing in four runs); Relay could run it itself, not built. |
| CC-BOX-003 | Permission mode indicator | "Manual", "accept edits on", "plan mode on" or "auto mode" under the prompt with a Shift+Tab hint. | `initialize.current_permission_mode`, `system/status.permissionMode`. | done | |
| CC-BOX-004 | Model and effort indicator | Model name in the footer and status panel. | `get_settings.applied`, `system/init.model`. | partial | The model and effort are shown by the box as Claude Code reports them; the terminal shows the model by its display name. |
| CC-BOX-005 | Context-left warning | "Context left until auto-compact: N%" near the limit. | `get_context_usage {detail:"summary"}`. | done | Before the limit it reads "N% context left". Hovering it shows each category. |
| CC-BOX-006 | Token and cost | Tokens in the spinner; `/usage` and `/cost`. | `result.total_cost_usd`, `result.usage`, `get_usage`, `get_session_cost`. | partial | The side panel shows the whole session's tokens and cost. The spinner shows no tokens. |
| CC-BOX-007 | Spinner | Animated verb, elapsed seconds, tokens, "esc to interrupt", "Cooked for Ns" after a reply. | Host-local; `tool_progress`, `thinking_tokens`, `system/status`. | partial | Working, elapsed time, `esc to interrupt` and Stop; no verbs, tokens or turn duration. |
| CC-BOX-008 | Tips | Spinner tips (`spinnerTipsEnabled`, `spinnerTipsOverride`). | `spinnerTipsOverride` from settings; built-in tips not exposed. | missing | |
| CC-BOX-009 | Background task list | Footer rows for shells and agents, plus `/tasks`. | `background_tasks_changed`, `get_task_output`, `stop_task`. | done | Live background task strip above the message box with Output and Stop controls, plus /tasks. |
| CC-BOX-010 | Notifications | Bell or desktop notification on completion, `Notification` hook, phone push. | Host raises its own on `session_state_changed` and turn end. | done | Relay's own session alerts and inbox. |
| CC-BOX-011 | "You should know" notes | Band above the prompt. | Host-local. | missing | |
| CC-BOX-012 | PR badge | Pull request badge in the footer. | Host-local (`gh pr view`). | missing | |
| CC-BOX-013 | Issue links | Linked issues in the footer. | Host-local. | missing | |
| CC-BOX-014 | Queued messages | Grey entries above the prompt. | Host-local from what was sent plus the `isReplay` echo. | missing | |

## Dialogs

| ID | Item | What the CLI does | How Relay does it | Status | Note |
|---|---|---|---|---|---|
| CC-ASK-001 | Plan approval | **Yes, and use auto mode** (or **Yes, auto-accept edits**, or **Yes, and switch to BYPASS PERMISSIONS (no further prompts) for this session**), **Yes, manually approve edits**, **No, keep planning** with what to change; Shift+Tab approves; Ctrl+G edits the plan. | Answer `can_use_tool` allow with `updatedPermissions` `setMode`, or deny with the feedback as `message`. | partial | The answers and the feedback text match; Shift+Tab to approve, Ctrl+G to edit the plan and the row that clears the planning context are missing. |
| CC-ASK-002 | Bash permission | "Bash command", the command, "Do you want to proceed?": **Yes**, **Yes, and don't ask again for: `npm test *`** (saved to `.claude/settings.local.json`), **Yes, and switch to auto mode**, **No**; Tab to amend, Esc to cancel. | `can_use_tool`; allow, allow with the suggestion's `updatedPermissions`, or deny with `message`. | partial | Title, description, question and answers match, and Claude Code saves the rule where it says; every remember-answer Claude Code offers is listed, which may be more than its terminal shows, and there is no comment on a yes. |
| CC-ASK-003 | Edit and Write permission | Diff preview; Yes, allow for the rest of the session ("Until session end", Shift+Tab), No. | Same; suggestion is `setMode acceptEdits`. | partial | The diff and the answers are shown; Shift+Tab does not pick the session answer. |
| CC-ASK-004 | WebFetch permission | Yes, **Yes, and don't ask again for `<domain>`**, No; no comment field. | Same; suggestion `addRules WebFetch(domain:...)`. | done | |
| CC-ASK-005 | MCP tool permission | Yes, Yes, don't ask again for `server - tool`, No. | Same; `mcp_server {name, source}`. | partial | Offered and saved as Claude Code offers it; the wording of the answer is not checked against the terminal. |
| CC-ASK-006 | Answer semantics | Yes plus comment: comment reaches Claude after the result. No plus comment: the reason. Bare No or Esc stops the turn. | Deny `{message, interrupt:true}` for a bare No; comment on allow to check. | partial | A no with a reason and a bare no behave as in the terminal; a comment on a yes is not sent. |
| CC-ASK-007 | Blocked by auto mode | Prompt to allow once or always allow. | `can_use_tool` with `decision_reason_type:"classifier"`. | missing | Shown as an ordinary ask. |
| CC-ASK-008 | AskUserQuestion | Tabs per question, options with descriptions, multi-select, "Other" free text per question, Esc cancels. | Answer `updatedInput.answers`. | partial | One card for all questions with one shared "Something else" field and Skip. |
| CC-ASK-009 | MCP elicitation | Form or URL prompt from an MCP server. | `control_request elicitation`. | partial | A flat form is asked as questions and answered with accept and its content, a link with Accept, Decline and Cancel; a form with fields Relay cannot lay out is declined at once and the person is told. |
| CC-ASK-010 | Trust dialog | "Do you trust the files in this folder?" at first start. | Skipped in print mode; the host gates itself. | done | Relay's own "Trust this folder" step. |
| CC-ASK-011 | Login flow | Browser sign-in and code paste. | `claude_authenticate` family or `claude auth login`. | partial | Detects the signed-out error and says to sign in from Terminal. |

## Conversation

| ID | Item | What the CLI does | How Relay does it | Status | Note |
|---|---|---|---|---|---|
| CC-TXT-001 | Thinking | "Thinking..." then "Thought for Ns"; Ctrl+O shows the text; token estimate. | `stream_event` thinking deltas; `system/thinking_tokens`. | partial | Folded with duration; no token estimate. |
| CC-TXT-002 | Task checklist | Up to five items with pending, in progress and done marks; Ctrl+T. | Task or TodoWrite tool calls. | partial | Each update of the todo list is shown as a checklist with done, in progress and pending marks; not held to five items, and Ctrl+T does not hide it. |
| CC-TXT-003 | Tool calls | One-line header, result preview, "+N lines (ctrl+o to expand)"; runs of reads, searches and MCP calls collapse ("Called slack 3 times"). | From `assistant` tool_use and `user` tool_result blocks, `tool_use_summary`. | partial | Verb and title, 14 lines with "Show all N lines"; no collapsing of runs. |
| CC-TXT-004 | Diffs | Coloured, line-numbered, syntax-highlighted hunks. | `tool_use_result.structuredPatch`. | partial | No line numbers or syntax colours. |
| CC-TXT-005 | Subagents | Nested block with agent type, tool count and tokens; panel for background agents. | `parent_tool_use_id`, `task_*` messages, `--forward-subagent-text`. | done | Nested block with agent type, tool count, tokens, progress summary, and forwarded subagent text. |
| CC-TXT-006 | Plan rendering | Plan shown as Markdown in a box. | `ExitPlanMode` `input.plan`. | done | |
| CC-TXT-007 | Auto-compact notice | "Compacting conversation", then a boundary line. | `system/status compacting`, `system/compact_boundary`. | done | |
| CC-TXT-008 | API retry | "API error, retrying in Ns (attempt x/y)". | `system/api_retry`. | done | |
| CC-TXT-009 | Rate limit messages | Limit reached line with reset time. | `rate_limit_event`, `result` error text. | partial | Usage page only; no line in the chat. |
| CC-TXT-010 | Automatic wait for limit reset | Waits for the limit to reset, then continues. | None. | impossible | The docs say the row "isn't available" for `-p` runs; Relay shows the failure text instead. |
| CC-TXT-011 | Interrupted marker | "Interrupted by user" under the turn. | `result` after `interrupt`. | partial | Relay says "Stopped." |
| CC-TXT-012 | Automatic session recap | One-line recap after being away. | None. | impossible | The docs say it "never appears in non-interactive mode"; `/recap` works on demand. |
| CC-TXT-013 | Hook output | Hook messages in the transcript. | `hook_started`, `hook_response` (`--include-hook-events`). | partial | A hook line is shown when the hook printed something or failed; hooks that ran quietly have none. |

## Sessions

| ID | Item | What the CLI does | How Relay does it | Status | Note |
|---|---|---|---|---|---|
| CC-SES-001 | Resume | `claude --resume`, `/resume` picker. | `--resume <id>`; list transcripts. | partial | Any of Claude Code conversations for the folder can be carried on from `/resume`; only this folder is listed. |
| CC-SES-002 | Continue most recent | `claude -c`. | `--continue`. | missing | |
| CC-SES-003 | Fork or branch | `--fork-session`, `/branch`, `/fork`. | `--resume <id> --fork-session`, `--resume-session-at`. | partial | The whole conversation is copied; not from a chosen message (`--resume-session-at`). |
| CC-SES-004 | Rewind conversation | Esc Esc, `/rewind`; old prompt back in the box. | `rewind_conversation` (`prefillText`). | done | |
| CC-SES-005 | Rewind code | Rewind menu "restore code". | `rewind_files` with the checkpointing env var. | done | |
| CC-SES-006 | Summarize from here or up to here | Rewind menu rows; "Summarized conversation" marker. | No control request found. | partial | Offered in the /rewind menu using scoped /compact instructions; Claude Code exposes no dedicated partial-range summarize control request in -p. |
| CC-SES-007 | Compact | `/compact`, automatic. | Message `/compact`; `--autocompact`. | partial | No indicator. |
| CC-SES-008 | Clear | `/clear` in the same session. | Message `/clear` plus `conversation_reset`, or a new process. | partial | A new Relay session instead. |
| CC-SES-009 | Export | `/export`. | `export_conversation`. | missing | |
| CC-SES-010 | Rename | `/rename`, `-n`. | `rename_session`, `--name`. | partial | Relay title only. |
| CC-SES-011 | Add directory | `/add-dir`, `--add-dir`. | `register_repo_root`, `additionalDirectories`. | done | /add-dir and --add-dir launch flag. |
| CC-SES-012 | Change directory | `/cd`. | `set_cwd {path}` with a trust step. | done | /cd via set_cwd with trust check. |
| CC-SES-013 | Memory files | `/memory`, CLAUDE.md, auto memory. | Files on disk; `get_context_usage.memoryFiles`. | done | `/memory`, see CC-CMD-097. |
| CC-SES-014 | Output styles | `/output-style`. | Message; `update_settings`. | done | |
| CC-SES-015 | Model switch mid-session | `/model`, Option+P. | `/model x` or `set_model`. | done | The Option+P key is CC-KEY-022. |
| CC-SES-016 | Effort switch mid-session | `/effort`. | Message or `apply_flag_settings`. | done | |
| CC-SES-017 | Fast mode | `/fast`, Option+O. | `apply_flag_settings` updates `fastMode`. | done | Changes apply to the live session. |
| CC-SES-018 | Thinking on or off | Option+T. | `set_max_thinking_tokens`. | partial | Switches between disabled and the session’s default budget. Always-thinking models report that constraint. |
| CC-SES-019 | Permission mode switch | Shift+Tab, `/plan`. | `set_permission_mode`. | partial | Shift+Tab and the mode list change the mode, bypass permissions included in a session started with it; `/plan` is still passed through as text. |
| CC-SES-020 | Hooks | Settings `hooks`, `/hooks`. | Hooks run headless; `get_hooks_listing`. | done | Hooks run, and `/hooks` shows them, see CC-CMD-081. |
| CC-SES-021 | MCP server management | `/mcp`, `claude mcp`. | `mcp_status`, `mcp_reconnect`, `mcp_toggle`, `mcp_authenticate`. | done | Interactive /mcp card with reconnect, toggle, and OAuth authentication. |
| CC-SES-022 | Plugins and marketplaces | `/plugin`, `claude plugin`. | Subcommands plus `reload_plugins`. | done | Interactive /plugin manager with claude plugin subcommands and reload_plugins. |
| CC-SES-023 | IDE integration | `/ide`, `--ide`. | Not relevant to a desktop host. | done | Supports --ide launch flag and /ide status card. |
| CC-SES-024 | Remote control | `/remote-control`, `--remote-control`. | `remote_control` control. | done | /remote-control via remote_control control request. |
| CC-SES-025 | Teleport | `/teleport`, `--teleport`. | New process with `--teleport`. | done | Supports --teleport launch flag and /teleport guidance. |
| CC-SES-026 | Background tasks | Ctrl+B, `/tasks`. | `background_tasks`, task messages, `stop_task`; `perTaskStopAffordance`. | done | Ctrl+B, Ctrl+X Ctrl+K, /tasks, live footer strip, perTaskStopAffordance, get_task_output, and stop_task. |
| CC-SES-027 | Side question | `/btw`. | `side_question`. | missing | |
| CC-SES-028 | Goal | `/goal`. | Message; active goal message. | done | /goal with active goal indicator around the box. |
| CC-SES-029 | Loops and schedules | `/loop`, `/schedule`. | Messages; `work_in_flight.session_crons`. | done | |
