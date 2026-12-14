# Contributing

Bug reports and pull requests are welcome. For a security problem, follow [SECURITY.md](SECURITY.md) and do not open a public issue.

## Set up

You need what the [README](README.md#requirements) lists. Tests that start sessions need Herdr Core and skip themselves without it.

## Before you open a pull request

| Command | What it checks |
|---|---|
| `make check` | Formatting, `go vet`, the TypeScript types and the browser preview build |
| `make test` | The Go tests under the race detector and the usage rule tests |
| `make window` | The real window, hidden, with stand-in providers. Run it if you changed the window or how the app is wired |

- Give the pull request a [Conventional Commit](https://www.conventionalcommits.org/) title, such as `fix: keep the sidebar clear of the window buttons`.
- If the window changed, look at it in the built app (`make run`), in both themes.
- Keep real account data, home paths, session identifiers and raw provider output out of fixtures and screenshots.
- Say so if an AI coding agent helped, and review its diff yourself.

## Rules a change must keep

Relay never answers a provider's own prompt, never starts a provider in a mode that removes its checks, and never merges, pushes or deletes by itself. The README's "What Relay will not do" is the list. A change that touches `internal/providers/`, `internal/session/`, `internal/task/`, `internal/repo/` or `cmd/relay/` should say how it keeps them.

## Proofs with the real providers

`make window` uses stand-in providers and costs nothing. These send one small prompt each to a real provider, and skip unless you name a folder that tool already trusts:

```sh
RELAY_PROOF_DIR=/path/claude/trusts go test ./cmd/relay/ -run ClaudeCode
RELAY_PROOF_AGY_DIR=/path/antigravity/trusts go test ./cmd/relay/ -run Antigravity
RELAY_PROOF_WAILS=1 RELAY_PROOF_DIR=/path/claude/trusts go test ./tests/appsmoke/ -run RealSession
go test ./tests/delegation/ -run RealWorker   # uses RELAY_PROOF_DIR, RELAY_PROOF_CODEX_DIR, RELAY_PROOF_AGY_DIR
```
