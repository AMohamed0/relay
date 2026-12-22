# Delivery order

Each phase ends with a working path and its checks. Phases 2 and 3 can proceed independently after phase 1. Enable automatic actions only after both paths pass.

### Verification status

- The original Antigravity session recorded two quota errors as completed turns. The adapter now requires a matching HTTP 429 in the current ACP process log for this warning. Tests cover the warning, a stale error, queued input and a live worker with 5.67% cached allowance. Repeat with a real default-model session and verify the other allowance group stays unchanged.
- Manual Codex handoff now offers Full Access after confirmation. The hidden window test checks the receiver's saved mode. Automatic handoffs cannot request Full Access.
- The hidden test app no longer plays notification sounds. Normal Relay alerts use the configured clips and silent system banners.
- Adapter tests cover image bytes and input limits. Hidden-window tests cover composer gestures and small scroll steps. Native capture, floating screenshot drops, physical trackpad frame measurements and overnight sleep/wake still need hands-on verification.
- PR discovery requires explicit linking before monitoring. Check ownership with two visible sessions on one checkout, including a branch switch and restart.
- 2026-12-19 (latest run, after worktree PR watching, cleanup, forks, 120 Hz and the Jump to latest glide): make check, make test, make window, make app APP=bin/Relay-verified.app, golangci-lint 2.15.0 and codesign all pass. Every open item below needs the running app, a real quota rejection, physical input or an overnight run.
- 2026-12-19: WebKit keeps a page's own drawing near 60 fps by default (PreferPageRenderingUpdatesNear60FPSEnabled). `go run -tags frames,production ./tests/frames` measured Relay's window at 60 Hz before and 120 Hz after turning it off; a scroll the page makes went from 61 to 104 frames a second. A plain WKWebView measured the same. Hand scrolling runs on WebKit's scrolling thread either way.

### High priority: missed handoff on quota exhaustion

- [ ] Q1. Reproduce in Relay with Autopilot on, Antigravity running Gemini 4 Neon, an empty saved model ID and 5.67% cached Gemini allowance. Confirm that “Individual quota reached” leaves the session alive without a handoff.
- [ ] Q2. Resolve the active model and quota group when a provider selects its default. Verify Neon maps to Gemini Models and leaves the Claude and GPT allowance untouched.
- [ ] Q3. Detect explicit quota rejections from Antigravity, Claude Code and Codex. Refresh usage immediately and let the rejection override stale readings for the affected session, even above the 5% threshold. Test that quoted errors in chat or tool output never trigger recovery.
- [ ] Q4. With Autopilot on, hand off once to an eligible worker. With it off, offer manual handoff. Preserve interrupted work and pending messages without replaying completed actions. Test repeated rejections and show the reason in the Inbox whenever automatic handoff is skipped.

### Screenshot attachments (independent)

- [ ] S1. Reproduce in native Relay with Antigravity. Compare clipboard image only, image plus text, floating thumbnail drop and file picker. Record the failing step without logging clipboard contents.
- [ ] S2. Fix confirmed input failures in the shared draft flow. Verify one image per gesture, preserved text, removable previews, normal text paste and both new and existing chats.
- [ ] S3. Add Take screenshot to the composer. Verify region capture, Escape, denied access, switching sessions and no automatic send.
- [ ] S4. Test image-only and captioned sends with each provider adapter. Check actual image bytes, unsupported inputs and size errors. Repeat the recorded workflow in the macOS app.

### Recovery and PR monitoring

- [x] 1a. Persist task checkpoints and incident identity. Restart Relay mid-task and verify the latest checkpoint survives without an AI call.
- [ ] 1b. Reconcile Core exits into the Inbox. Kill a worker and see one Resume action. Test disconnects, user stops, approvals and normal completion for false alarms.
- [ ] 2a. Link PRs to tasks and share Go polling results with the inspector. Hide the window and switch branches. Verify one polling stream per PR, none when GitHub is off.
- [x] 2b. Replay pending, failure, review, passing, closed and merged responses. Verify one notification per change, correct completion rules, rate-limit backoff and no model calls.
- [ ] 2c. Track task and PR ownership across restarts. Show the full PR card for the linked task. Collapse another task’s PR and link to its originating session when known. Offer “Link to this task” for unassigned PRs.
- [ ] 2d. Label shared checkout changes in the Changes panel. Open two sessions in the same checkout and verify that pre-existing edits are not attributed to the new task.
- [ ] 2e. Require a confirmed task link before routing PR events or launching Autopilot. With two tasks on one branch, verify that CI failures and review requests only reach the linked task and a merge cannot complete the other task.
- [x] 3a. Wire manual Resume, Fix, Address feedback and handoff. Verify no launches before a click with Autopilot off. Check missing history and uncertain side effects require user input.
- [ ] 3b. Gate automatic recovery on workspace policy and a single active worker. Test a crash loop, exhausted quota, cancellation during backoff and a restart during handoff. Verify limits persist.
- [x] 4a. Connect eligible PR events to the same policy. Replay duplicate events, stale commits, hostile review instructions and repeated failures. Verify one worker, bounded attempts and unchanged approval gates.
- [ ] 4b. Run overnight scenarios in both modes with controlled provider and GitHub responses. Check launch counts, Inbox history and recovery after sleep. Run make check, make test, make window, make app and golangci-lint run ./... before release.

### Worktree per writing session

- [x] W1. A new session works in its own folder and branch by default, made from the checkout's commit, with a per-workspace setup command. Changes and diffs are the folder's own.
- [x] W2. A pull request from a folder's own branch is linked to its task or session and watched in the background. Fix and Address feedback reach the session writing in the folder.
- [x] W3. A merged folder is removed once no program runs in it and Git agrees it holds nothing beyond the pull request; anything else stays, with an Inbox item. Branches go only with `branch -d`.
- [x] W4. A fork copies its source's folder, uncommitted and untracked work included. A resumed earlier conversation can carry on in a folder of its own.
- [ ] W5. In the running app: start two own-folder sessions, open a PR from one, merge it, and confirm the folder goes after the session ends while the other is untouched.

### ProMotion scrolling (independent)

- [x] Let the page draw at the display's rate. Measured 60 Hz before and 120 Hz after in Relay and in a plain WKWebView.
- [ ] Measure presented frames and hitches during native trackpad scrolling in Relay at 120 Hz. Test both static history and streaming tool output.
- [ ] Reproduce any remaining hitch before optimizing. Repeat the same gestures and compare missed frames. Verify small steps, direction changes, fast flicks, reading position and idle behavior. Jump to latest now glides to the end in about 0.4 s (1.5 screens at most), stops when the person scrolls, and jumps at once with Reduce Motion.
