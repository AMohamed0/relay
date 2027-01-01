# Parity ledger

Relay runs Claude Code, Codex and Antigravity without their terminal screens and draws its own chat. Using each one in Relay should feel exactly like using its own CLI. These files list everything each CLI's chat box does and how far Relay matches it, one row per thing:

- [Claude Code](claude-code.md), taken from Claude Code 2.1.347 (Agent SDK types 0.3.347)
- [Codex](codex.md), taken from codex-cli 0.177.4
- [Antigravity](antigravity.md), taken from agy 1.5.31, with recordings from 1.5.30

All three were taken on 16 December 2026. Each file has the same seven sections: Commands, Input, Keys, Around the box, Dialogs, Conversation and Sessions.

The commands that only a terminal has were gone through again on 31 December 2026, with Claude Code 2.1.358, codex-cli 0.180.0 and agy 1.6.5, when they began to run in the provider's own program ([how](../how-it-works.md#a-providers-own-commands)). A command that a later version adds that way needs no row here to work.

## Statuses

- `done`: Relay behaves like the CLI, with the same keys, options and wording where they matter.
- `partial`: some of it works. The note says what is missing or different.
- `missing`: not built yet.
- `impossible`: the provider gives no way to do it without its terminal. The note gives the evidence and any stand-in Relay can offer.
- `declined`: the owner decided Relay does not need it. The note says so, and since when.

Something the owner has decided Relay will do is never `impossible`, even when it is not built yet.

## When work lands

Change the row's status in the same change as the code, and lower the matching number in `remaining` at the top of `tests/parity/parity_test.go`. The test counts the rows that are `missing` or `partial` in each file and fails when the count and the number disagree, so a finished row cannot be forgotten and a new gap cannot slip in unseen.

- A new CLI feature gets a new row with the next free number in its section. If it is not finished, raise the number in `remaining`.
- IDs never change and are never reused. A row that no longer applies stays, marked `done` with a note saying the CLI dropped it.
- A bar inside a cell is written as `\|`.

Run `go test ./tests/parity/ -v` to check the ledger and see a summary per file.

When a CLI updates, go through its file again against the new version and change the version above.
