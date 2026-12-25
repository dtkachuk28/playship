# Stability

`playship` is used from scripts, CI jobs and AI assistants, which break when a flag is renamed or an exit code changes. This page says what you can build on today and what may still change. The promise starts with v0.23.0.

Every command has one of two levels:

- **Stable.** Its name, flags, exit codes and output keep working as described below.
- **Experimental.** It works and is tested, but its flags and output may still change in any release.

Experimental does not mean unsafe. Every command that changes Google Play needs `--confirm` whatever its level, obeys the [policy in force](../README.md#limiting-what-can-be-changed), and is covered by tests.

## How to tell which level a command has

- `playship <command> --help` says "Experimental" for an experimental command and nothing for a stable one.
- [COMMANDS.md](COMMANDS.md) gives the level under each command.
- The [table at the end of this page](#commands-by-level) lists every command.
- [surface.txt](surface.txt) is the exact list, with every flag: one line per item, made for `diff` and `grep`.

## What stable promises

For a stable command, these do not change in a way that breaks a script:

- **Its name** and its place among the commands.
- **Its flags:** their names, their types and their defaults. The same goes for its positional arguments.
- **Its confirmation.** A command that needs `--confirm` today never starts changing Google Play without it.
- **Its JSON output**, in one of two ways:
  - Most commands print Google Play's answer unmodified. Those fields are Google's, and follow Google's API, not this promise.
  - Where `playship` builds the answer itself, for example `auth status`, `releases next-version-code`, `reports list` and the result of `metadata push`, fields are not removed, renamed or given another type. New fields may appear.

These hold for every command, stable or not:

- **Exit codes.** The numbers in the [README's table](../README.md#output-and-scripting) keep their meaning. A new code may be added, so treat any code you do not know as a failure.
- **Streams.** The result goes to stdout. Progress, notes and errors go to stderr.
- **Format.** Output is JSON when stdout is not a terminal, and `--output json` always gives JSON.
- **Global flags:** `--package`, `--profile`, `--service-account`, `--output`, `--pretty` and `--debug`.
- **Environment variables:** the `PLAYSHIP_` variables listed in [surface.txt](surface.txt).
- **Policies.** The names `full`, `no-production`, `dry-run` and `read-only` stay, and none of them starts allowing what it refuses today.
- **Saved settings.** A config file or a saved profile written by an older version is still read.
- **Metadata and catalog folders.** The files that `metadata pull` and `catalog pull` write, and `metadata push` and `catalog push` read, keep their names and places. New files may be added.

For AI assistants, the [MCP tools](MCP.md) follow their commands: a tool that runs a stable command keeps its name and its parameters, and an optional parameter stays optional.

## What is not promised

- **Table output.** Tables are for people. Columns and wording change; use JSON in scripts.
- **Text on stderr:** error messages, hints, progress lines and `--debug` output. Check the exit code, not the wording.
- **Help text** and the wording of this documentation.
- **The order of keys** in JSON, and the spacing `--pretty` adds.
- **Fields in Google Play's answers.** Google adds, and sometimes retires, fields in its API.
- **Anything about an experimental command.**
- **Go packages.** Everything is under `internal/`; there is no Go API.
- **The wording of the plugin's skills.**

## How a stable command changes

Sometimes a stable flag turns out to be wrong. Then:

1. The new form is added, and the old one keeps working for at least one more minor release. A flag deprecated in v0.24 is removed in v0.26 at the earliest.
2. While it still works, the old form prints a warning on stderr that names its replacement. Exit codes and stdout are unchanged.
3. The release notes list the change under "Breaking changes" when the old form is finally removed.

From 1.0 on, a stable item is removed only in a new major version.

Two things are fixed without that wait, and are named in the release notes:

- **A bug.** If a command did something other than what its help or Google's documentation says, it is corrected.
- **A change on Google's side.** When Google removes or changes a part of its API, the command that used it follows.

## How a command becomes stable

A new command starts experimental. It becomes stable when:

1. Google Play itself, not only the test server, has accepted the requests it sends.
   - For a command that works through an edit, a dry run counts: it sends the same requests, Google Play validates them, and committing an edit has been done for real.
   - For a command that changes Google Play at once, only a real change counts.
2. Its flags have gone at least one release without changing.
3. Nothing is known to be open about its shape.

That is why some commands are still experimental:

- **Not yet accepted by Google Play.** The commands that change purchases and orders, everything under `external-transactions`, `users` and `grants`, and `reviews reply` need customers, purchases or permissions the project's test app does not have. Of `external-transactions`, only a lookup of an ID that does not exist has been tried. `vitals slow-rendering` is in the same position as the others: Google Play answers it only for games. If you use one of these and it works, or does not, please [say so in an issue](https://github.com/dtkachuk28/playship/issues).
- **Not yet seen with real data.** `releases watch` has not followed a real staged rollout. Google Play accepts `vitals memory` and `vitals bitmap-memory` but has returned no rows for the project's test app, so the shape of a row is known only from Google's reference.
- **Not available to the project's apps.** `products offers cancel` stops a pre-order, and Google Play answers "Pre-order offers are not enabled" when one is made.
- **New.** `builds lint` never contacts Google Play, so nothing about it waits for an answer from there. Its flags and report have not been through a release yet.
- **Refused for lack of a permission.** `testers update` needs "Manage testing tracks and edit tester lists", which the project's service account does not have. Google Play took the request and refused the change when it was validated.
- **No build to try them with.** `apks upload` and `apks add-externally-hosted` need an APK of the test app, which is published as a bundle.
- **Rarely needed, and only read so far.** `app-recovery`, `device-tier-configs`, `system-apks`, `expansion-files`, `data-safety` and `internal-sharing`: where they have a command that only reads, it has run for real, but their changes have not.

## What has run against a live app

Every command is covered by tests against a fake API server. These have also run against a real app on Google Play:

- **Reads and dry runs:** tracks, bundles, listings, contact details, reviews, subscriptions, one-time products, `apps list`, `doctor` and `metadata diff`.
- **A store listing change:** new screenshots and a feature graphic, staged in one edit and committed.
- **A release of a new build:** an app bundle and its mapping file published to internal testing, promoted to closed testing and then to production at 100%, and followed through review with `releases status` and `releases wait`. Release notes came from `--notes-dir`.
- **A staged rollout** on a testing track: created at 20%, halted, resumed, widened to 50% and completed.
- **Store details, tracks and deletions:** dry runs of `details update`, `tracks create` and `images delete --id`. `listings delete` and `images delete --all` ran in an edit that was validated and then discarded, on a language and an image added for it. For Wear OS and Android Automotive OS, `tracks create` got as far as Google Play answering that the test app has not turned them on.
- **A listing in a new language:** a dry run of `listings update`.
- **A rollout limited to countries:** dry runs of `releases promote` with `--country` and `--rest-of-world`. Adding countries to a rollout under way has not run.
- **Android vitals** and `vitals releases`.
- **Money:** the price conversion, and looking up orders and voided purchases. A purchase token read from `--token-file` (a file or standard input) stays out of `--debug` output.
- **Products and subscriptions:** real changes in an app made for that, never published to production: one-time products, purchase options, discount offers, subscriptions, base plans and subscription offers were created, updated, activated, deactivated and deleted, and a catalog was pushed. The check reads most of these changes back. Pre-order offers have not run, and neither has a purchase of any of these. `subscriptions base-plans migrate-prices` was accepted, but there were no subscribers to move. The [sandbox check](RELEASING.md#sandbox-check) repeats all of it.
- **Reports:** listing and downloading install and store performance statistics, with and without `--utf8`. The sales and earnings reports have not been downloaded.
- **Refusals:** `internal-sharing upload` without `--confirm`, and under the `dry-run` and `read-only` policies. A successful `internal-sharing upload` has not run.

A [live check](RELEASING.md#live-check) repeats the reads against a real app on every change to `main`.

## How the promise is kept

The promise is checked by the build, not by memory:

- `internal/cli/stability.go` names the stable commands. Anything not named there is experimental.
- `make docs` writes [surface.txt](surface.txt) from the program itself. If the new snapshot takes something away from the stable surface (a stable command, one of its flags, a flag's type or default, an environment variable, an exit code), `make docs` stops and lists what broke.
- `make check`, which CI runs on every pull request, fails when the snapshot does not match the program. So a change to the surface cannot be merged without the snapshot changing in the same pull request, where a reviewer sees it.
- A break that is meant has to be asked for by name: `ALLOW_BREAKING=1 make docs`.

The snapshot covers names, flags, defaults, exit codes, environment variables and MCP tools. The fields of the JSON that `playship` builds itself, the metadata folder layout and the config file are guarded by each command's own tests.

## Commands by level

<!-- levels:start (generated by `make docs`; do not edit by hand) -->
| Commands | Stable | Experimental |
| --- | --- | --- |
| [`api`](COMMANDS.md#playship-api) | `(itself)` |  |
| [`apks`](COMMANDS.md#playship-apks) | `list` | `add-externally-hosted`, `upload` |
| [`app-recovery`](COMMANDS.md#playship-app-recovery) |  | `add-targeting`, `cancel`, `create`, `deploy`, `list` |
| [`apps`](COMMANDS.md#playship-apps) | `list` |  |
| [`auth`](COMMANDS.md#playship-auth) | `list`, `login`, `logout`, `status`, `update`, `use` |  |
| [`builds`](COMMANDS.md#playship-builds) |  | `lint` |
| [`bundles`](COMMANDS.md#playship-bundles) | `list`, `upload` |  |
| [`catalog`](COMMANDS.md#playship-catalog) | `pull`, `push` |  |
| [`data-safety`](COMMANDS.md#playship-data-safety) |  | `update` |
| [`details`](COMMANDS.md#playship-details) | `get`, `update` |  |
| [`device-tier-configs`](COMMANDS.md#playship-device-tier-configs) |  | `create`, `get`, `list` |
| [`doctor`](COMMANDS.md#playship-doctor) | `(itself)` |  |
| [`edits`](COMMANDS.md#playship-edits) | `commit`, `create`, `delete`, `get`, `validate` |  |
| [`expansion-files`](COMMANDS.md#playship-expansion-files) |  | `get`, `reference`, `upload` |
| [`external-transactions`](COMMANDS.md#playship-external-transactions) |  | `create`, `get`, `refund` |
| [`generated-apks`](COMMANDS.md#playship-generated-apks) | `list` | `download` |
| [`grants`](COMMANDS.md#playship-grants) |  | `create`, `delete`, `update` |
| [`images`](COMMANDS.md#playship-images) | `delete`, `list`, `upload` |  |
| [`internal-sharing`](COMMANDS.md#playship-internal-sharing) |  | `upload` |
| [`listings`](COMMANDS.md#playship-listings) | `delete`, `get`, `list`, `update` |  |
| [`mcp`](COMMANDS.md#playship-mcp) | `(itself)` |  |
| [`metadata`](COMMANDS.md#playship-metadata) | `diff`, `lint`, `pull`, `push` |  |
| [`orders`](COMMANDS.md#playship-orders) | `get` | `refund`, `review-refund` |
| [`pricing`](COMMANDS.md#playship-pricing) | `convert` |  |
| [`products`](COMMANDS.md#playship-products) | `create`, `delete`, `get`, `list`, `offers activate`, `offers create`, `offers deactivate`, `offers delete`, `offers get`, `offers list`, `offers update`, `purchase-options activate`, `purchase-options deactivate`, `purchase-options delete`, `update` | `offers cancel` |
| [`publish`](COMMANDS.md#playship-publish) | `(itself)` |  |
| [`purchases`](COMMANDS.md#playship-purchases) | `voided` | `products acknowledge`, `products consume`, `products get`, `subscriptions acknowledge`, `subscriptions cancel`, `subscriptions defer`, `subscriptions get`, `subscriptions offer-targeting activate`, `subscriptions offer-targeting deactivate`, `subscriptions plan-transition cancel`, `subscriptions plan-transition schedule`, `subscriptions revoke` |
| [`releases`](COMMANDS.md#playship-releases) | `complete`, `create`, `halt`, `lint-notes`, `next-version-code`, `promote`, `resume`, `rollout`, `status`, `wait` | `watch` |
| [`reports`](COMMANDS.md#playship-reports) | `download`, `list` |  |
| [`reviews`](COMMANDS.md#playship-reviews) | `list` | `get`, `reply` |
| [`subscriptions`](COMMANDS.md#playship-subscriptions) | `base-plans activate`, `base-plans deactivate`, `base-plans delete`, `base-plans migrate-prices`, `create`, `delete`, `get`, `list`, `offers`, `offers activate`, `offers create`, `offers deactivate`, `offers delete`, `offers get`, `offers update`, `update` |  |
| [`system-apks`](COMMANDS.md#playship-system-apks) |  | `create`, `download`, `get`, `list` |
| [`testers`](COMMANDS.md#playship-testers) | `get` | `update` |
| [`tracks`](COMMANDS.md#playship-tracks) | `availability`, `create`, `get`, `list` |  |
| [`users`](COMMANDS.md#playship-users) |  | `create`, `delete`, `get`, `list`, `update` |
| [`version`](COMMANDS.md#playship-version) | `(itself)` |  |
| [`vitals`](COMMANDS.md#playship-vitals) | `anomalies`, `anrs`, `crashes`, `error-counts`, `issues`, `low-memory-kills`, `releases`, `reports`, `slow-starts`, `wakelocks`, `wakeups` | `bitmap-memory`, `memory`, `slow-rendering` |
<!-- levels:end -->
