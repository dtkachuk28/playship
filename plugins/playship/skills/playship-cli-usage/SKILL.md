---
name: playship-cli-usage
description: How to use the playship CLI and its MCP tools for Google Play - command discovery, flags, output formats, credentials, the confirm and dry-run safety gates, exit codes and Google Play's limits. Use when asked to run or design playship commands, to look something up on Google Play Console from the terminal, or when another playship skill needs the basics.
---

# playship basics

`playship` manages Android apps on Google Play through the Play Developer API. It can be driven two ways:

- **MCP tools** (`tracks_list`, `publish`, ...) when the playship MCP server is connected. Prefer these: they return structured results and are dry-run by default.
- **The CLI** through the shell, when the tools are not available or a command has no tool.

Both run the same commands with the same safety gates.

## Find the right command

The built-in help is the source of truth. Do not guess flags.

```bash
playship --help
playship releases --help
playship releases rollout --help
```

The CLI includes `auth`, `doctor`, `apps`, `tracks`, `releases`, `publish`, `bundles`, `apks`, `expansion-files`, `generated-apks`, `system-apks`, `device-tier-configs`, `app-recovery`, `data-safety`, `internal-sharing`, `listings`, `metadata`, `images`, `details`, `testers`, `reviews`, `vitals`, `subscriptions`, `products`, `catalog`, `pricing`, `orders`, `purchases`, `reports`, `users`, `grants`, `edits`, `api` and `mcp`.

For Android system images, use `playship system-apks list --version-code 42` and `playship system-apks get --version-code 42 --variant-id 7`. Both reads are available through MCP. Creation is immediate and needs explicit user approval. Review the device and signing options first.

In v0.23.0 and later, some commands are marked experimental: their `--help` ends with a line starting "Experimental". Their flags and output may change in a later release, so in a script or CI job that must keep working, prefer a stable command where one does the job, and pin the playship version when the job depends on an experimental one. Experimental commands are as safe as the others: the same `--confirm`, dry run and policy rules apply.

Use `playship api GET <path>` only when no dedicated command exists. Paths are relative to `/androidpublisher/v3/`, and `{package}` is replaced with the selected package.

## Flags

- Every input is a flag. There are no positional arguments (except `api <method> <path>`) and no prompts.
- `--package` / `-p` selects the app (e.g. `com.example.app`). It defaults to `PLAYSHIP_PACKAGE`, then the active profile.
- Names are the same everywhere: `--track`, `--language`, `--version-code`, `--file`.
- Track names come from the app. Run `playship tracks list` before assuming `internal`, `beta` or a custom track exists.

## Output

- JSON when piped, a table in a terminal. Force one with `--output json` or `--output table`; add `--pretty` to indent.
- Direct API calls return [Google's JSON](https://developers.google.com/android-publisher/api-ref/rest) unchanged. Local reports such as `doctor` and `metadata diff` have their own fields.
- Results go to stdout. Progress, notes and errors go to stderr.

```bash
playship tracks get --track production | jq -r '.releases[].versionCodes[]'
```

## The safety gates

Anything that changes Google Play refuses to run until told how:

| Flag | Effect |
| --- | --- |
| `--dry-run` | Makes the change in a temporary edit, has Google Play validate it, then discards it. Nothing reaches users. |
| `--confirm` | Applies the change. |
| `--edit <id>` | Stages the change in an edit opened with `playship edits create`; nothing is committed. |

Rules for an agent:

1. Run `--dry-run` first and show the user the result.
2. Run `--confirm` only after the user has agreed to that exact change.
3. Never add `--confirm` to make an error go away.

With the MCP tools the same applies: changes are dry runs unless `apply: true` is passed, and `apply` only works if the user started the server with `--allow-apply`.

A few changes have no dry run because they are not part of an edit. Treat them as immediate:

- `reviews reply` and non-GET `api` calls take `--confirm` only.
- Creating, changing, activating and deleting subscriptions, base plans, offers and one-time products take `--confirm` only. They change what users can buy, and at what price, at once. Show the user the exact file or IDs and get their agreement first; there are no MCP tools for these.
- `orders refund`, `orders review-refund` and the `purchases` commands that change a purchase (`cancel`, `revoke`, `plan-transition`, `offer-targeting`, `acknowledge`, `consume`) take `--confirm` only; `purchases subscriptions defer` also takes `--dry-run`. They move a customer's money or change their access, and most cannot be undone. Never run one unless the user asked for that exact order or purchase; there are no MCP tools for these.
- `users` and `grants` commands that invite, change or remove access take `--confirm` only, and granting Admin also needs `--allow-admin`. They decide who can change the app. Never run one unless the user asked for exactly that change, for that person; there are no MCP tools for these.
- `internal-sharing upload` shares the build as soon as it is uploaded, so it needs `--confirm` and has no dry run; it returns a download link for testers. An account owner must first accept the internal app sharing terms in Play Console; until then Google Play answers `TOS_NOT_ACCEPTED`, after receiving the whole file.

## Policies

The user can limit a profile or a shell to `no-production` (everything except changing the production track), `dry-run` (reads and rehearsals) or `read-only` (reads), with `PLAYSHIP_POLICY` or `playship auth login --policy`. `playship auth status` shows the policy in force. Under a policy, a command that would go further exits with code 6 and sends nothing.

A policy is the user's decision. Never unset `PLAYSHIP_POLICY`, edit the config file, switch profile, or log in again to get around one. Do what the policy allows, report what was refused, and let the user lift it if they want the change made.

## Credentials

```bash
playship auth status              # which credentials and package are in use
playship auth status --validate   # also confirm they work and can read the app
```

- Never print, read or copy the service account key. `auth status` shows everything needed and never shows key material.
- If there are no credentials, tell the user to run `playship auth login` (see the `playship-setup` skill). Do not create keys or ask for key contents.
- `--profile <name>` selects a saved profile; `playship auth list` shows them.

## Exit codes

| Code | Meaning | What to do |
| --- | --- | --- |
| 0 | Success | |
| 1 | Other error | Read the message |
| 2 | Usage error | Fix the flags; no request was sent |
| 3 | Authentication or permission | See `playship-troubleshooting` |
| 4 | Google Play rejected the request | Read Google's message; see `playship-troubleshooting` |
| 5 | `releases wait` timed out | The target is unconfirmed. Check `releases status` for the selected build. |
| 6 | Refused by a policy | The user limited this profile or shell on purpose; see below |
| 7 | A vitals metric is above its limit (`--fail-above`, or a `releases watch` limit) | Not an error in the command; report the numbers |
| 8 | `metadata diff --check` found differences | Summarize the changes. The preview uploaded nothing. |
| 9 | `builds lint`, `metadata lint` or `releases lint-notes` found errors or, with `--strict`, warnings | Read `issues` for relative paths and fixes. The check was offline. |

## Limits set by Google Play

- **One open edit per account.** Commands that support `--edit` can invalidate an existing edit when you omit the flag, even for reads. Reuse its ID to keep the edit open. `releases status`, `releases wait`, `generated-apks` and `system-apks` work without opening an edit.
- **Listing releases is rate limited.** `releases status` and `releases wait` share a small quota per app. Do not call `releases status` in a loop; use `releases wait`, which paces itself.
- **The app must already exist** in Play Console, with its first build uploaded there.
- **Reviews** are only available for the last week, and only those with a comment.

## Debugging

`--debug` logs each HTTP request and status code to stderr. Credentials are never logged.
