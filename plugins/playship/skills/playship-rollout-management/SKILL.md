---
name: playship-rollout-management
description: Manage a Google Play release that already exists with playship - check what is live and whether it is in review, check its crash and ANR rates, widen a staged rollout, halt a bad release or watch a rollout and halt it automatically, resume it, roll out to everyone, or promote a build between tracks. Use when the user asks about rollout percentage, wants to pause, stop, roll back, resume or complete a release, asks which version is live, or asks whether a release is crashing.
---

# Managing a live release

Use this skill once a release exists on a track. To upload and release a new build, use `playship-release-flow`.

## See the current state first

```bash
playship tracks list --output table          # every track: status, version codes, rollout
playship releases status --track production  # review state: in review, approved, published
```

Read the result before changing anything. A release has one of four statuses:

| Status | Meaning |
| --- | --- |
| `draft` | Prepared, served to nobody |
| `inProgress` | Staged rollout to a fraction of users |
| `halted` | Stopped; users who already have it keep it |
| `completed` | Served to all users of the track |

`releases status` is rate limited by Google Play (a small quota shared by all tracks of the app; eight calls in ten minutes have used it up). Call it once, for the one track you need, not in a loop and not for every track. `tracks list` shows what is on every track without that limit.

## Check the release's health before widening

Android vitals say whether the new version crashes or freezes more than it should. These commands only read (MCP tools: `vitals_crashes`, `vitals_anrs`, `vitals_issues`, `vitals_reports`).

```bash
# Crash and ANR rates of one version, per day
playship vitals crashes --version-code 42
playship vitals anrs --version-code 42

# Compare versions side by side
playship vitals crashes --dimension versionCode --days 14 --output table

# Sooner than daily data, during the first hours of a rollout
playship vitals crashes --version-code 42 --hourly

# What is crashing, and one stack trace
playship vitals issues --type crash --version-code 42 --days 7 --order-by "errorReportCount desc"
playship vitals reports --issue-id <id> --page-size 1
```

How to read the result:

- Rates are fractions of users: `0.0109` is 1.09%. Play Console's bad behaviour thresholds are 1.09% for the user-perceived crash rate and 0.47% for the user-perceived ANR rate.
- **Empty is not zero.** Google Play leaves out rows with too few users, and daily data arrives a day or two late. If a new version returns nothing, say that there is no data yet; do not report it as healthy.
- `distinctUsers` is the sample size. A rate over a few hundred users is noisy; say so.
- Compare the new version with the previous one over the same days before calling a number bad.
- If the command is refused while other commands work, the Google Play Developer Reporting API is not enabled for the service account's project, or the account lacks "View app information" in Play Console. Tell the user; see `playship-troubleshooting`.

## Change a rollout

Every command below needs `--dry-run` first, then `--confirm` once the user agrees. With MCP tools, the default is a dry run.

```bash
# Widen a staged rollout from its current fraction to 50%
playship releases rollout --track production --fraction 0.5 --dry-run

# Add countries to a rollout that is limited to some
playship releases rollout --track production --add-country GB,IE --dry-run

# Stop serving a release to new users
playship releases halt --track production --dry-run

# Resume a halted release at its previous fraction, or at a new one
playship releases resume --track production --dry-run
playship releases resume --track production --fraction 0.2 --dry-run

# Roll out to everyone
playship releases complete --track production --dry-run
```

- `rollout` needs a fraction greater than 0 and less than 1. For 100%, use `complete`.
- **The first release on a track cannot be staged.** Google Play requires a track's first release to go to everyone, so `releases create`, `publish` or `promote` with `--rollout` onto a track with no releases is refused (playship checks before uploading). Check with `tracks list`; on an empty track, release to 100% first and stage later releases.
- Each command acts on the track's in-progress (or halted) release. If a track has more than one candidate, select one with `--version-code`.
- `complete` also rolls out a draft or a halted release selected with `--version-code`.
- **A rollout can be limited to countries**, in the production track only: `--country NZ,AU` with `--rollout` on `publish`, `releases create` or `releases promote`. `tracks list --output table` shows the countries of a release. A country can be added later but never removed, so confirm the list with the user first. A rollout without a limit cannot be given one with `--add-country`.
- **`complete` ends a limit to countries.** The release goes to every country the track is available in. If the rollout is limited, say so and get agreement to that before running it.

## Promote between tracks

Take the release from one track and create it on another. The source track is unchanged, and the build is not uploaded again.

```bash
playship releases promote --from internal --to production --rollout 0.05 --dry-run
```

`--rollout` only works if the destination track already has a release; see above. The release with the highest version code on the source track is promoted unless `--version-code` picks another. Its name, release notes and in-app update priority carry over unless overridden with `--name`, `--notes` and `--priority`.

## Watch a rollout and halt it automatically

`releases watch` checks a staged rollout's hourly crash and ANR rates at intervals, and stops when one is over its limit. With `--halt --confirm` it halts the release at that point. It is long running (24 hours by default), so it is for CI or a terminal the user leaves open, not for a quick answer; it has no MCP tool.

```bash
# Only report: exit 7 if a limit is exceeded
playship releases watch --track production --crash-rate-above 1.09% --anr-rate-above 0.47% --duration 24h

# Halt the release when a limit is exceeded
playship releases watch --track production --crash-rate-above 1.09% --min-users 500 --duration 48h --halt --confirm
```

- Exit 0 means every limit was checked and none exceeded. Exit 7 means a rate exceeded its limit. Check the result to distinguish a reported breach, a validated halt and an applied halt. Exit 1 can mean there was never enough data to check a limit.
- Use `--version-code` when monitoring a specific build. The watch checks each new hour and stops at the first breach. If the release status or version codes change before a halt, inspect the track again before suggesting further action.
- `--halt --confirm` halts a live release without asking again, so it needs the same agreement from the user as `releases halt --confirm`: the track, the limits and the duration. `--halt --dry-run` rehearses the whole flow without changing anything.
- Suggest `--min-users` (a few hundred or more) so a handful of users cannot trip the halt.

## When something is wrong in production

1. **Halt first.** `releases halt` stops new users from getting the build. It does not remove it from users who already have it.
2. **There is no rollback of an installed version.** Google Play cannot downgrade devices. The fix is a new build with a higher version code, released through `playship-release-flow`.
3. **Halting a fully rolled out release** only works when an earlier release can take over. If Google Play answers with a server error on halt, that is usually why; say so and do not retry in a loop.
4. **Users stuck on the broken version** can be asked to update with app recovery, once the fixed build is live. It creates a draft first, and deploying it reaches every targeted user at once, so deploy only when the user asks:

```bash
playship app-recovery create --version-code 41 --all-users --confirm
playship app-recovery list --version-code 41
playship app-recovery deploy --recovery-id <id> --confirm
```

## Guardrails

- Never change a production rollout without the user agreeing to the exact new state (fraction, countries, halt, or complete).
- Report the state before and after every change, from the command output, not from memory.
- A permission error on production changes means the service account lacks "Release to production" in Play Console. Tell the user; do not look for another route.
- Changes go live when the edit commits, but Google Play can take time to serve them. Do not conclude a change failed because a device has not updated yet.
