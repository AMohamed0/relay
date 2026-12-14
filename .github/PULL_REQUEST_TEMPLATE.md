## Summary
<!-- Briefly describe what changed and why. -->

## Verification
- [ ] `make check test-ci` passes locally
- [ ] `make window-ci` passes, if the window or the app's wiring changed
- [ ] If the window changed, looked at it in the built app, in both themes
- [ ] Fixtures and screenshots contain only stand-in data (no real account data, tokens, emails, home paths or session identifiers)

## Security & AI Disclosure
- [ ] Nothing here lets Relay answer a provider's own prompt, start a provider in a mode that removes its checks, or merge, push or delete without the person. If a list in `tests/promises` grew, the reason is above
- [ ] No network calls, telemetry or unpinned GitHub Actions were introduced, and any new dependency is named above
- [ ] Changes to security-sensitive paths (`internal/providers/`, `internal/session/`, `internal/task/`, `internal/repo/`, `cmd/relay/`, `.github/`) are explicitly noted above
- [ ] If an AI coding agent assisted with this PR, a human reviewed the diff and verified the checks above
