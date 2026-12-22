---
name: playship-release-flow
description: Ship an Android build to Google Play with playship - check readiness, dry-run, upload an app bundle and release it on a track, optionally as a staged rollout or a draft, then wait for review. Use when the user wants to publish, upload, release or submit an Android app or a new version to internal testing, a testing track or production. For changing a rollout that is already live, use playship-rollout-management.
---

# Releasing a build

Carry a build from a file on disk to a release on a Google Play track. This skill ends when the release is committed (and, if asked, when review finishes). Changing a rollout afterwards belongs to `playship-rollout-management`.

## Before starting

Confirm three things. Do not skip them; each one is a common cause of a failed release.

```bash
playship auth status --validate          # credentials work and can read the app
playship tracks list --output table      # which tracks exist, what is live on each
```

1. **Credentials and package** are the ones the user means. If `auth status` fails, stop and use `playship-setup`.
2. **The track exists** under the name you plan to use. Internal testing is usually `internal`; never assume.
3. **The version code is new.** It must be higher than every version code Google Play has seen, on a track or only uploaded. `playship releases next-version-code` prints the highest one and the next. Google Play rejects a reused code after the whole file has uploaded.

Also ask the user, if they have not said:

- Which track?
- For production: full release, staged rollout (what fraction?), or a draft to finish in Play Console?
- Release notes, and in which languages?

## Build the artifact

`playship` uploads; it does not build. Use the project's own build, typically:

```bash
./gradlew bundleRelease
# app/build/outputs/bundle/release/app-release.aab
```

Upload an `.aab`. New apps cannot publish with an `.apk`.

## Check the build

In v0.28.0 or later, check the file before uploading it. This is offline and quick, and finds a debuggable build, the wrong application ID, a target API level that is too low, a debug key or missing 16 KB page support:

```bash
playship builds lint --aab app-release.aab
```

With the MCP tool: `builds_lint` with `aab`. Fix errors before going on, and tell the user about warnings.

## Dry run

When using release notes with v0.20.0 or later, run `releases_lint_notes` or `playship releases lint-notes` with the same `--notes-dir` and `--notes` inputs before uploading. Supply `--version-code` for numbered changelogs and `--require-language` for required translations. See `playship-release-notes` for examples.

Always dry-run first. It uploads the build into a temporary edit, creates the release there, has Google Play validate everything, and discards it.

```bash
playship publish --aab app-release.aab --track internal --dry-run
```

With the MCP tool: `publish` with `aab` and `track` (dry run is the default).

Show the user the result. If it fails, fix the cause; do not switch to `--confirm`.

## Release

Only after the dry run passed and the user agreed:

```bash
# Testing track, available to testers at once
playship publish --aab app-release.aab --track internal --confirm

# Production, staged to 10% of users
playship publish --aab app-release.aab --track production --rollout 0.1 \
    --notes "en-US=Bug fixes and performance improvements" --confirm

# Production, as a draft to review and send from Play Console
playship publish --aab app-release.aab --track production --status draft --confirm
```

Options worth knowing:

| Flag | Use |
| --- | --- |
| `--rollout 0.1` | Staged rollout; a fraction greater than 0 and less than 1. Implies status `inProgress`. Not allowed for the first release on a track: Google Play requires that one to go to everyone, and playship refuses it before uploading. |
| `--country NZ,AU` | Limit a staged rollout to these countries. Only with `--rollout`, on the production track. More can be added later, but none removed. `--rest-of-world` includes the countries Play Console groups under that name. |
| `--status draft` | Upload and prepare, but serve to nobody. |
| `--notes "lang=text"` | Release notes, repeatable per language. |
| `--notes-dir DIR` | Notes from files; see `playship-release-notes`. |
| `--name` | Release name; Google Play generates one otherwise. |
| `--mapping mapping.txt` | R8/ProGuard mapping, for readable crash reports. |
| `--native-symbols symbols.zip` | Native debug symbols. |
| `--aab a.aab --aab b.aab` | Several builds in one release (or several `--apk`). Give `--mapping` and `--native-symbols` once per build, in the same order. |
| `--retain-version-code 30` | Keep a build from an earlier release in this one. Only when the user says a build must stay, such as an APK whose expansion files the new builds need. |
| `--changes-not-sent-for-review` | Commit without sending for review; send later from Play Console. Needed when Google Play says changes cannot be sent for review automatically. |

To promote a build that is already on another track, do not upload again:

```bash
playship releases promote --from internal --to production --rollout 0.05 --dry-run
```

## After the commit

Report the version code, track and status from the command's output. Then, if the user wants to know when it is live:

```bash
playship releases wait --track production --timeout 2h
```

- Exit 0 confirms publication, or approval with `--until approved`. Exit 5 means the target was unconfirmed when the wait timed out. Report the last known state if available and check the same track and version code before retrying. For exit 1, relay the error and any action Play Console requires.
- Do not poll `releases status` in a loop. Listing releases is rate limited; `releases wait` paces itself.
- A testing-track release is usually available within minutes. Production review can take hours or days.

## Guardrails

- Never run `--confirm`, or pass `apply: true`, without the user's agreement to that specific release: file, track, rollout and notes.
- Never raise the version code yourself or edit build files to get past a rejection without telling the user.
- One release at a time per app: a second playship command for the same app would discard the first one's edit.
- If Google Play answers with a permission error for production but not for testing tracks, the service account lacks "Release to production". That is the user's decision in Play Console, not something to work around.
