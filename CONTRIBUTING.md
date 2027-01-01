# Contributing

Bug reports and pull requests are welcome. For a security problem, follow [SECURITY.md](SECURITY.md) and do not open a public issue.

## Set up

You need what the [README](README.md#requirements) lists, and the build tools under [Build from source](README.md#build-from-source). Tests that start sessions need Herdr Core and skip themselves without it.

## Before you open a pull request

| Command | What it checks |
|---|---|
| `make check` | Formatting, `go vet`, the TypeScript types and the browser preview build |
| `make test` | The Go tests under the race detector |
| `make window` | The real window, hidden, with stand-in providers. Run it if you changed the window or how the app is wired |
| `make test-ci`, `make window-ci` | The same two as CI runs them: shuffled, and no test may skip unless `tests/ci` lists it |

- Give the pull request a [Conventional Commit](https://www.conventionalcommits.org/) title, such as `fix: keep the sidebar clear of the window buttons`.
- If the window changed, look at it in the built app (`make run`), in both themes.
- Keep real account data, home paths, session identifiers and raw provider output out of fixtures and screenshots.
- Say so if an AI coding agent helped, and review its diff yourself.

## What a pull request goes through

`main` changes only through pull requests, and each one must pass the title check and the gate, the one required result made of the other checks. All run on GitHub Actions with read-only access and no account credentials. A new commit cancels the run for the one before it:

| Check | What it does |
|---|---|
| **Conventional PR title** | The title becomes the commit on `main`, and a release reads it to work out the next version |
| **Lint workflows and scripts** | actionlint, ShellCheck, and zizmor for security mistakes in the workflows (runs when `.github/` or `scripts/` changed, nightly, and on releases) |
| **Dependency review** | Fails if the pull request adds a dependency with a known vulnerability |
| **Static analysis** | On Linux: `make check`, tidy module files, golangci-lint, govulncheck and `npm audit` (skipped when a pull request changes only docs and `.github`, other than `checks.yml` and the setup action) |
| **Tests** | On Linux: `make test-ci`, with the race detector, shuffled order and real sessions in a real Herdr Core (those pull requests run only the privacy check on published files) |
| **Mac build and window tests** | On a Mac: `make window-ci`, then `make app` and its signature. Runs on releases and manual runs, not on pull requests, so run both on your own Mac before you open one that changes the app |

A test that skips fails the run unless `tests/ci` lists it. The only ones listed need a provider signed in to an account, and those you run yourself (see the proofs below).

`tests/promises` reads the source and fails if Relay gains a flag that removes a provider's checks, a Git command other than the ones it uses to look and to make a worktree, a new place that starts a program, a network call, or published data that is not a stand-in. Each has a list in that file. Adding to a list is how a change says it meant to.

The owner's own pull request merges itself once the gate is green, as the last step of CI, and its branch is deleted. So does a Dependabot update to Go or npm packages that changes no major version and no package's maintainers. Either must be up to date with `main`. A draft waits, and so does any pull request that changes `.github`, a major update, or one to GitHub Actions. The Linux checks run on `main` every night to catch newly published vulnerabilities and upstream tool changes; releases also run the full suite on a Mac. Pull requests run only on Linux, because GitHub has few Macs to give out and a job that gets none fails after 15 minutes.

## Rules a change must keep

Relay passes on the person's permission choices. Keep automatic answers within the selected mode and session. Only an explicit Full Access confirmation during a Codex turn covers further sandbox requests in that turn. Preserve provider safety checks and never turn a one-time grant into a saved rule. Relay never chooses a mode that removes checks or merges, pushes or deletes by itself. The README's "What Relay will not do" is the list. A change that touches `internal/providers/`, `internal/session/`, `internal/task/`, `internal/repo/` or `cmd/relay/` should say how it keeps them.

## Proofs with the real providers

`make window` uses stand-in providers and costs nothing. These send one small prompt each to a real provider, and skip unless you name a folder to run that provider in. `RELAY_PROOF_DIR` is for Claude Code, `RELAY_PROOF_CODEX_DIR` for Codex and `RELAY_PROOF_AGY_DIR` for Antigravity:

```sh
RELAY_PROOF_WAILS=1 RELAY_PROOF_DIR=/a/folder go test ./tests/appsmoke/ -run RealSession   # the real window, one case for each variable set
RELAY_PROOF_DIR=/a/git/folder go test ./tests/delegation/ -run RealWorker                  # a worker that reports by itself
```
