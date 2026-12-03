---
name: playship-rollout-management
description: Manage a Google Play release that already exists with playship - check what is live and whether it is in review, widen a staged rollout, halt a bad release, resume it, roll out to everyone, or promote a build between tracks. Use when the user asks about rollout percentage, wants to pause, stop, roll back, resume or complete a release, or asks which version is live.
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

`releases status` is rate limited by Google Play (a small quota shared by all tracks of the app). Call it once when needed, not in a loop.

## Change a rollout

Every command below needs `--dry-run` first, then `--confirm` once the user agrees. With MCP tools, the default is a dry run.

```bash
# Widen a staged rollout from its current fraction to 50%
playship releases rollout --track production --fraction 0.5 --dry-run

# Stop serving a release to new users
playship releases halt --track production --dry-run

# Resume a halted release at its previous fraction, or at a new one
playship releases resume --track production --dry-run
playship releases resume --track production --fraction 0.2 --dry-run

# Roll out to everyone
playship releases complete --track production --dry-run
```

- `rollout` needs a fraction greater than 0 and less than 1. For 100%, use `complete`.
- Each command acts on the track's in-progress (or halted) release. If a track has more than one candidate, select one with `--version-code`.
- `complete` also rolls out a draft or a halted release selected with `--version-code`.

## Promote between tracks

Take the release from one track and create it on another. The source track is unchanged, and the build is not uploaded again.

```bash
playship releases promote --from internal --to production --rollout 0.05 --dry-run
```

The release with the highest version code on the source track is promoted unless `--version-code` picks another. Its name and release notes carry over unless overridden with `--name` and `--notes`.

## When something is wrong in production

1. **Halt first.** `releases halt` stops new users from getting the build. It does not remove it from users who already have it.
2. **There is no rollback of an installed version.** Google Play cannot downgrade devices. The fix is a new build with a higher version code, released through `playship-release-flow`.
3. **Halting a fully rolled out release** only works when an earlier release can take over. If Google Play answers with a server error on halt, that is usually why; say so and do not retry in a loop.

## Guardrails

- Never change a production rollout without the user agreeing to the exact new state (fraction, halt, or complete).
- Report the state before and after every change, from the command output, not from memory.
- A permission error on production changes means the service account lacks "Release to production" in Play Console. Tell the user; do not look for another route.
- Changes go live when the edit commits, but Google Play can take time to serve them. Do not conclude a change failed because a device has not updated yet.
