# Relay screenshot attachments, recovery and PR monitoring

Proposal for review. [Implementation checklist](todo.md)

## Screenshot to chat

Ship independently of Autopilot. Start with the recorded Antigravity session on macOS. Reproduce in the desktop app before changing the existing attachment path. The clip shows no attachment appearing. It does not establish which clipboard format or input gesture reached Relay.

- Take a screenshot directly from Add attachments with a proposed Take screenshot action. Select a region using macOS and return to the same draft. Cancel leaves the draft untouched.
- Support pasting a copied screenshot with ⌘V, dragging the floating macOS screenshot thumbnail into the composer and choosing a saved image. Reuse the shared composer for new and existing chats.
- Show a removable image thumbnail before sending. Keep typed text, allow an optional caption and never send automatically. Avoid attaching a capture to a different session if the user switches chats.
- Keep existing attachment limits. Show a clear reason for capture permission denial, oversized images or providers without image support. Never substitute a file path for image content. Check that Antigravity, Claude Code and Codex receive the image when supported.

## Recovery and PR monitoring

Relay watches active tasks and linked GitHub pull requests without calling a model. Autopilot controls whether Relay can start work. An agent that you start manually can still use tokens.

## What happens overnight

If the worker exits two hours in, confirm the process is gone through Core. Losing contact, waiting for approval, finishing normally and a deliberate stop are separate outcomes. Record the last confirmed step and offer Resume. With Autopilot enabled, try the saved conversation first. Inspect the checkout and unfinished work before continuing. If a push, deployment or other external action might already have happened, require confirmation before repeating it.

If a linked PR is waiting on CI, leave agents idle. A new failure or formal request for changes creates one Inbox item with the relevant details. With Autopilot off, offer Fix or Address feedback. With it on, wake one eligible worker only after rechecking permissions, current PR head and task ownership. Treat review text and logs as untrusted input. Existing approval requirements still apply. Never merge automatically.

Passing checks notify without completing the task. A confirmed merge completes the linked PR step and completes the task only if no other work remains. A closed, unmerged PR stops monitoring and asks for a decision. Quota exhaustion offers a handoff or uses existing Autopilot routing when allowed.

## Proposed boundaries

- Start with Relay running, including a hidden window. Reconcile missed events on launch and after sleep. No monitoring while fully quit in v1. A separate background service would need its own decision.
- Move linked PR polling from the inspector into Go. Share results with the card. Track repository and PR number across branch changes. Keep discovery for unlinked branches on demand. Honor GitHub Off. Poll pending checks every minute and waiting reviews every five minutes. Back off on API errors and rate limits.
- Use existing SQLite state, Core lifecycle events, Inbox and handoff paths. Persist checkpoints at milestones and periodically during active work using local metadata only. Keep provider conversation references, branch, revision, known progress and pending actions. No automatic commits or model summaries.
- Allow up to three recovery attempts per incident with increasing delays. Then try one permitted handoff if context and workspace state are safe. Otherwise ask. Cap automatic PR fixes at two rounds per PR before asking, including across new commits. Stop queued launches immediately if Autopilot turns off.

## Smooth scrolling on ProMotion displays

Target smooth native scrolling up to the display's available refresh rate. The development Mac reports a 120 Hz maximum. Neither the 30 fps recording nor a roughly 60 Hz JavaScript callback rate establishes how often native scroll frames reach the display.

Profile actual trackpad gestures in the built app with long conversations, expanding tool output and streaming replies. Compare frame intervals, hitches and input response against a plain native WebKit scroll area on the same display. If Relay misses frames, isolate layout reads, rendering and scroll position writes before changing the implementation. Preserve momentum, reading position and automatic following. Avoid a fixed timer or forcing maximum refresh while idle.

## Voice dictation

Keep the existing macOS Speech integration. No new dependencies, separate model downloads or paid transcription services. Voice changes are out of scope for this release.
