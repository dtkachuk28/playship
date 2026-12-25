---
name: playship-troubleshooting
description: Diagnose failed playship commands and stuck Google Play releases - permission errors, "quota exceeded", reused version codes, expired or invalidated edits, package not found, server errors on validation, and releases that stay in review or are rejected. Use when a playship command or MCP tool returns an error, exits non-zero, or a release is not showing up as expected.
---

# When something fails

Start from the exit code and Google's message. `playship` prints the API's own error and, for the messages it recognises, a `Hint:` line with the real cause and the next step. Read both before trying anything, and trust the hint over the status: Google reports many unrelated refusals as `PERMISSION_DENIED`. The full list is in the repository's `docs/ERRORS.md`.

```bash
playship <command> --debug      # adds each HTTP request and status code, on stderr
```

Do not retry a failed change with `--confirm` instead of `--dry-run`, and do not loop on a failing command.

## By exit code

| Code | Meaning | First step |
| --- | --- | --- |
| 2 | Usage error; nothing was sent | Fix the flags. `playship <command> --help` |
| 3 | Credentials or permission | See below |
| 4 | Google Play rejected the request | Read Google's message; find it below |
| 5 | `releases wait` timed out | Check `releases status` for the selected build. A timeout alone cannot tell you its current state. |
| 6 | Refused by a policy | Not a failure; see "Refused by the policy" below |
| 7 | A vitals metric is above its `--fail-above` limit | Not a failure of the command; the data was printed, report it |
| 8 | `metadata diff --check` found differences | Read the `changes` array. Compare the selected languages and files before any upload. |
| 9 | `builds lint`, `metadata lint` or `releases lint-notes` found errors or, with `--strict`, warnings | Read `issues` and check the named files. No Play access is needed. |
| 1 | Anything else | Read the message |

## Refused by the policy (exit 6)

The message reads "refused by the no-production policy", "refused by the dry-run policy" or "refused by the read-only policy". The user limited this profile or shell on purpose, with `PLAYSHIP_POLICY` or `playship auth login --policy`. Nothing was sent to Google Play.

- Under `no-production`, release to a testing track instead, or tell the user the production step is theirs.
- Under `dry-run`, run the same change with `--dry-run` and show the result.
- Under `read-only`, only read.
- Tell the user what was refused and why. Do not unset the variable, edit the config, switch profile or log in again to get past it.

## Credentials and permissions (exit 3)

When available, use `playship doctor` to identify the failed check. Add `--vitals` for Reporting API problems. Use `--offline` for local configuration only, without accessing credentials. A passing check confirms only the reads it performed. On older versions use the following command.

```bash
playship auth status --validate
```

- **"no credentials found"**: nothing is configured. Use `playship-setup`.
- **"could not obtain an access token"**: the key is invalid, revoked, or the machine's clock is wrong.
- **"The caller does not have permission"**: the service account is known to Google Play but lacks a permission for this action. Permissions are granted per kind of change in Play Console, under Users and permissions:
  - reads work, release to a testing track fails: needs "Release apps to testing tracks"
  - testing tracks work, production fails: needs "Release to production"
  - listing text, screenshots or contact details fail on validation: needs "Manage store presence"
  - changing products, subscriptions or prices fails: needs "Manage store presence", and in an app that was never published to production also "Edit and delete draft apps"
  - replying to reviews fails: needs "Reply to reviews"
- A new invitation or permission can take a while to take effect.

Granting permissions is the user's decision. Tell them which one is missing; do not look for another way around it.

## Google Play rejected the request (exit 4)

**"Version code N has already been used"**. Every upload needs a version code higher than any used before, even for builds that were never released. Raise `versionCode` in the build and build again. Google reports this with a 403 status; it is not a permission problem.

**"Listing releases quota exceeded"**. `releases status` and `releases wait` share a small quota per app, across all its tracks. Wait several minutes before listing again, and never call `releases status` in a loop. `releases wait` paces itself and keeps going through this error. Everything else keeps working meanwhile, including `tracks list`, which shows release status without using this quota.

**404 for the package**. Check the package name. The app must already exist in Play Console and its first build must have been uploaded there; the API cannot create apps.

**404 inside an edit, or "edit not found"**. The edit expired or was invalidated. Google Play allows one open edit per account, so any other playship command for the same app (even a read), another tool using the same service account, or a change made in Play Console discards it. Run the command again, and do not run two playship commands for one app at the same time.

**"Track not found"**. Run `playship tracks list` and use a name from it.

**400 on a rollout**. A fraction must be greater than 0 and less than 1 and only applies to a staged (`inProgress`) or halted release. For 100% use `releases complete`. "The first release on a track cannot be staged" means the track has no release yet: release to everyone first, then stage later releases.

**`TOS_NOT_ACCEPTED` from `internal-sharing upload`**. Internal app sharing has terms of its own. An account owner opens Internal app sharing in Play Console and accepts them once; then upload again. The service account cannot accept them, and Google Play only checks after the whole file is sent.

**"changes cannot be sent for review automatically"**, or a rejection about review. Commit with `--changes-not-sent-for-review` and send the changes for review from Play Console.

**500 on validation or commit**. Google Play also answers this way for some changes it does not allow, such as halting a release when no earlier release can take over. One retry is reasonable; a second failure means the change itself is the problem.

## A release that is not showing up

```bash
playship tracks list --output table           # status, version codes, rollout
playship releases status --track production   # review state (rate limited: call once)
```

| State | Meaning | Next step |
| --- | --- | --- |
| `DRAFT` | Prepared, not rolled out | `playship releases complete --track <track> --version-code <n>` |
| `NOT_SENT_FOR_REVIEW` | Committed but waiting for you | Send the changes for review in Play Console |
| `IN_REVIEW` | With Google | Wait; `playship releases wait` |
| `APPROVED_NOT_PUBLISHED` | Passed review, managed publishing is on | Publish it in Play Console |
| `NOT_APPROVED` | Rejected | The reason is in Play Console and the account owner's email |
| `PUBLISHED` | Live on the track | Devices pick it up gradually |

A published staged rollout reaches only its fraction of users, and Google Play serves updates over hours. A device not offering the update yet does not mean the release failed.

**`releases status` shows no releases on a track that has one**. Google Play's release list can be empty for a track that has releases: an open testing track with a completed release came back empty. playship says so on stderr. Run `tracks list` to see what is on the track. It shows the release's own status but not its review state, so for review state check Play Console.

## What to tell the user

Quote Google's message, say which of the cases above it is, and name the one next step. If the fix is in Play Console or Google Cloud, it is theirs to do.
