# Security

## Reporting a vulnerability

Report it privately through **Security > Report a vulnerability** on this repository. Do not open a public issue. Include the commit you built, your macOS version, the provider tools and their versions, and the steps to reproduce.

Fixes land on `main`. Releases include source and an ad-hoc signed Apple Silicon app with a SHA-256 checksum.

## Known limit, not a vulnerability

Relay is not a sandbox. Every session it starts runs under your account with what its provider's mode allows, and can reach Relay's own database and sockets. The README's "What Relay is not" says more. One session affecting another by acting as you, outside Relay's own commands, is that limit.

## In scope

- Relay answering, bypassing or pre-approving a provider's own permission prompt, beyond the one allow rule the README names.
- A session in a mode that skips its provider's checks without the person having picked that mode for that session in Relay's own window: started in one, or changed to one, by a worker, a handoff, Autopilot, a message or anything else.
- Relay merging, pushing or deleting without the person.
- A shell command running that the person did not type after `!` in Relay's own message box.
- Anything but a click in Relay's own window answering what a provider asks, or a message being taken as an answer.
- The hidden provider program behind a command's panel doing anything the person did not click: a key that reaches it by itself or lands on another line or screen than the one clicked, an approval it answers, or one started for a worker or Autopilot.
- Anything but that program reaching the private socket through which it joins a Codex conversation.
- A page a session made reaching anything outside its frame: the network, files, Relay's calls, or the conversation without a click on Send answers.
- What Relay writes for the providers: the settings file it passes to Claude Code, the messages you send, added to each provider's own prompt history, the allow or deny rule added to Antigravity's settings when you pick one of its always answers, and its removal of an entry an earlier version left in Antigravity's hooks file.
- The host that runs a session's provider (`relay host`) and its socket, the commands sessions call (`relay task`, `relay checkpoint`, `relay inbox`), and what a report can make Relay store, send or start.
- How Relay runs Git in a folder it is pointed at, and the files and sockets it keeps in `~/Library/Application Support/Relay`.
- Release downloads and verification, Keychain credentials, GitHub lookups, opt-in provider calls and anything that could leak through crash reports or issue links.

Problems in Claude Code, Codex, the Antigravity CLI or Herdr Core belong with their vendors.
