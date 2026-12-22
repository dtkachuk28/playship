# Notes for coding agents

This file orients AI coding agents working in this repository. Humans should start with [CONTRIBUTING.md](CONTRIBUTING.md), which this file summarises and does not replace.

## What this is

`playship` is a Go CLI for the Google Play Developer API (androidpublisher v3). Module path: `github.com/dtkachuk28/playship`. Entry point: `cmd/playship`.

## Commands to run

```bash
make check    # gofmt check, go vet, go.mod tidy, tests with -race, docs up to date. Run before finishing.
make test     # tests only
make docs     # regenerate docs/COMMANDS.md and docs/surface.txt after changing any command, flag or help text
make build    # ./bin/playship
make lint     # staticcheck, which CI also runs
make api-check # has Google added, changed or removed an API method?
```

A clone may have the hooks in `.githooks` enabled (`make hooks`): pre-commit checks staged changes for private keys, formatting and stale docs, and pre-push runs `make check`. Fix what a hook reports; do not bypass it with `--no-verify`.

## Where things live

| Path | Contents |
| --- | --- |
| `internal/cli/root.go` | Global flags, exit codes, `withEdit`, `editFlags`, output helpers |
| `internal/cli/*.go` | One file per command group |
| `internal/cli/cli_test.go` | End-to-end command tests against `fakePlay` |
| `internal/cli/mcp.go`, `mcp_tools.go` | MCP server: a table mapping tools to commands; add a row to expose a command |
| `internal/cli/stability.go`, `surface.go` | Which commands are stable, and the snapshot of what scripts rely on (`docs/surface.txt`); [docs/STABILITY.md](docs/STABILITY.md) is the promise |
| `plugins/playship/` | Plugin for Claude Code, Codex and Antigravity: `skills/*/SKILL.md`, and a manifest and MCP file per assistant; `internal/cli/plugin_test.go` checks the manifests agree and every command the skills show exists |
| `internal/play/client.go` | HTTP, retries, `APIError` and its hints |
| `internal/play/upload.go` | Simple and resumable uploads |
| `internal/play/reporting.go` | Android vitals: metric sets, time windows and filters for the Reporting API |
| `internal/play/release.go` | Release validation and staged-rollout transitions |
| `internal/play/known_errors.go` | Catalog of Google Play error messages with their real cause and fix; `docs/ERRORS.md` is generated from it |
| `internal/play/policy.go` | Read-only and dry-run policies, enforced on every request |
| `internal/auth`, `internal/config` | Credential resolution, profiles |
| `internal/keychain` | System keychain storage; tests use `keychain.NewMemory()` |
| `internal/build` | Offline reader and checks for `.aab` and `.apk` files; Google Play's limits are at the top of `check.go` |
| `internal/metadata` | Listing and release-notes file layout |

## Rules

1. Check the API before writing code. Paths, query parameters, enums and field names come from the discovery document at `https://androidpublisher.googleapis.com/$discovery/rest?version=v3`, and for `vitals` from the Reporting API's at `https://playdeveloperreporting.googleapis.com/$discovery/rest?version=v1beta1`. Do not write them from memory.
2. JSON output is the API response, unmodified.
3. Commands that change Google Play must be gated: use `editFlags.register(cmd, true)` with `withEdit`, or an explicit `--confirm` for calls outside an edit. Add the command to `TestMutationsNeedConfirmation`.
4. Validate flags before any network call and return `usagef(...)` so the exit code is 2.
5. Never prompt for input. Never print or persist credentials.
6. Tests must not reach the network or the real keychain. Use `newFakePlay` and assert exact requests; `run` and `newSession` inject an in-memory keychain.
7. Handle tracks and releases as generic JSON objects (`play.Object`) when reading and writing them back, so unknown fields survive.
8. After changing commands or help text, run `make docs` and include `docs/COMMANDS.md` and `docs/surface.txt` in the change.
9. Do not break a stable command. A new command starts experimental: leave it out of `stableCommands` in `internal/cli/stability.go`. Do not remove, rename or retype a flag of a stable command, change its default, or change an exit code or a `PLAYSHIP_` variable; add the new form beside the old one, as [docs/STABILITY.md](docs/STABILITY.md) describes. `make docs` stops when a change breaks the promise. Do not answer that with `ALLOW_BREAKING=1` unless the user asked for that break.
10. Do not add dependencies without a clear need. The direct dependencies are cobra (with its flag library pflag), `golang.org/x/oauth2`, `golang.org/x/term` and, for `playship mcp`, `github.com/modelcontextprotocol/go-sdk`.

## Never do

- Run commands with `--confirm` against a real Play Console account unless the user explicitly asks for that exact action.
- Commit service account keys, tokens, or real package names from a user's account.
