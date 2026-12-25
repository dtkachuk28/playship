# playship

A command-line tool for publishing and managing Android apps on Google Play.

`playship` wraps the [Google Play Developer API](https://developers.google.com/android-publisher) so you can ship from a terminal, a CI job, or a coding agent instead of clicking through Play Console:

```bash
playship publish --aab app-release.aab --track production --rollout 0.1 \
    --notes "en-US=Bug fixes and performance improvements" --confirm
```

- **One static binary.** No Ruby, JVM or Node runtime to install.
- **Safe by default.** Anything that changes what is live needs `--confirm`. `--dry-run` asks Google Play to validate the change and then discards it.
- **Scriptable.** JSON on stdout when piped, a table in a terminal, status messages on stderr, and meaningful exit codes.
- **Works with AI assistants.** A built-in MCP server lets an assistant read your app's state and dry-run changes, without being able to ship unless you allow it.
- **Errors that say what is wrong.** Google Play often answers with a terse message and a misleading status. playship recognises the common ones and prints the real cause and the next step; see [docs/ERRORS.md](docs/ERRORS.md).
- **Faithful to the API.** Direct API calls return [Google's JSON](https://developers.google.com/android-publisher/api-ref/rest) unchanged. Commands that compute a local result, such as `doctor` and `metadata diff`, return their own reports.

> **Status: early.** Every command is covered by tests against a fake API server. Publishing a build, staged rollouts, store listings, reviews, Android vitals, reports, order lookups and changes to products and subscriptions have also run against a live app. The commands that change purchases, orders and users have not, and are marked experimental. [docs/STABILITY.md](docs/STABILITY.md) gives each command's level, [what has run for real](docs/STABILITY.md#what-has-run-against-a-live-app) and what a script can rely on. Try `--dry-run` first and please [report](https://github.com/dtkachuk28/playship/issues) anything that behaves differently from Play Console.

## Install

**Homebrew**, on macOS:

```bash
brew install dtkachuk28/tap/playship
```

To upgrade, run `brew update` first: without it, Homebrew can report the installed version as the latest.

```bash
brew update && brew upgrade playship
```

**Install script** (macOS, Linux, and Git Bash on Windows). Downloads the latest release for your machine, checks it against the release's published SHA-256 sums, and installs it to `~/.local/bin`. Nothing is installed if the check fails, and no `sudo` is used:

```bash
curl -fsSL https://raw.githubusercontent.com/dtkachuk28/playship/main/install.sh | sh
```

Set `PLAYSHIP_VERSION` to pin a version and `PLAYSHIP_INSTALL_DIR` to choose the directory.

**GitHub Actions.** One step installs it in a workflow; see [docs/CI.md](docs/CI.md):

```yaml
- uses: dtkachuk28/playship@v0.28.1
```

**Manual download.** The [latest release](https://github.com/dtkachuk28/playship/releases/latest) has archives for macOS, Linux and Windows, each for `amd64` and `arm64`. Compare the SHA-256 checksum for your archive with its entry in `checksums.txt` before extracting it.

On an Apple Silicon Mac, run this in an empty directory. It checks the download, extracts the binary and prints its version.

```bash
(
  set -eu
  base=https://github.com/dtkachuk28/playship/releases
  url=$(curl -fsSLI -o /dev/null -w '%{url_effective}' "$base/latest")
  tag=${url##*/}
  archive="playship_${tag#v}_darwin_arm64.tar.gz"
  curl -fsSLO "$base/download/$tag/$archive"
  curl -fsSLO "$base/download/$tag/checksums.txt"
  awk -v file="$archive" '$2 == file' checksums.txt | shasum -a 256 --check -
  tar -xzf "$archive" playship
  ./playship --version
)
```

After the check succeeds, move `playship` to a directory on your `PATH`. Both macOS binaries are signed and notarized.

**With Go** 1.26 or newer:

```bash
go install github.com/dtkachuk28/playship/cmd/playship@latest
```

**From source:**

```bash
git clone https://github.com/dtkachuk28/playship.git
cd playship
make build        # writes ./bin/playship
```

## Quick start

1. Create a service account and invite it to your Play Console account. [docs/AUTHENTICATION.md](docs/AUTHENTICATION.md) walks through it.

2. Save the key and your app's package name as a profile:

   ```bash
   playship auth login --service-account ~/keys/play.json --package com.example.app
   ```

3. Look around. These commands only read:

   ```bash
   playship tracks list
   playship releases status --track production
   playship listings list
   ```

4. Check that a release would be accepted, then ship it:

   ```bash
   playship publish --aab app-release.aab --track internal --dry-run
   playship publish --aab app-release.aab --track internal --confirm
   ```

Track names come from your app, so run `playship tracks list` to see them. The examples here use `internal` for the internal testing track; Google's [track guide](https://developers.google.com/android-publisher/tracks) lists it as `qa`. Use whichever name `tracks list` shows.

## What you can do

| Task | Command |
| --- | --- |
| [Check a build offline](#check-a-build-offline) before uploading it (v0.28.0 and later) | `playship builds lint --aab app.aab` |
| Upload a build and release it | `playship publish --aab app.aab --track production --rollout 0.1 --confirm` |
| Release several builds at once, keeping one from an earlier release | `playship publish --apk phone.apk --apk tablet.apk --retain-version-code 30 --track production --confirm` |
| Upload as a draft to finish in Play Console | `playship publish --aab app.aab --track production --status draft --confirm` |
| Promote a tested build | `playship releases promote --from internal --to production --rollout 0.05 --confirm` |
| Widen a staged rollout | `playship releases rollout --track production --fraction 0.5 --confirm` |
| Start a rollout in some countries only | `playship releases promote --from internal --to production --rollout 0.2 --country NZ,AU --confirm` |
| Add countries to that rollout | `playship releases rollout --track production --add-country GB,IE --confirm` |
| Halt, resume or finish a rollout | `playship releases halt` / `resume` / `complete --track production --confirm` |
| See which countries a track is available in | `playship tracks availability --track production` |
| See whether a release is in review | `playship releases status --track production` |
| Get the next unused version code for a CI build | `playship releases next-version-code` |
| [Check release notes offline](#check-release-notes-offline) | `playship releases lint-notes --notes-dir notes --require-language en-US,fr-CA` |
| Wait in CI until a release is live | `playship releases wait --track production --timeout 2h` |
| Attach a main or patch expansion file (.obb) to an APK | `playship expansion-files upload --version-code 42 --type main --file main.obb --confirm` |
| Download the universal APK Google Play built and signed from a bundle | `playship generated-apks download --version-code 42 --universal --out app.apk` |
| Find APKs for preinstallation in an Android system image | `playship system-apks list --version-code 42` |
| Register an APK your organization hosts itself, for a private app on Managed Google Play (v0.24.0 and later) | `playship apks add-externally-hosted --file hosted.json --apk app-release.apk --dry-run` |
| Ask users stuck on a broken version to update | `playship app-recovery create --version-code 41 --all-users --confirm`, then `playship app-recovery deploy --recovery-id <id> --confirm` |
| Update the data safety form from the CSV Play Console exports | `playship data-safety update --file data_safety.csv --confirm` |
| Share a build with testers via a link | `playship internal-sharing upload --aab app.aab --confirm` |
| Keep the store listing in git, text and screenshots | `playship metadata pull --dir metadata --images`, then `playship metadata push --dir metadata --images --confirm` |
| [Check local listings offline](#check-store-listings-offline) | `playship metadata lint --dir metadata --images` |
| [Preview listing changes](#preview-store-listing-changes) without staging them | `playship metadata diff --dir metadata --images` |
| Replace screenshots | `playship images upload --language en-US --type phoneScreenshots --file 1.png --file 2.png --replace --confirm` |
| Reply to a review | `playship reviews reply --review-id <id> --text "Thanks!" --confirm` |
| Check crash and ANR rates, and stop a pipeline when they are too high | `playship vitals crashes --version-code 42 --paginate --fail-above 1.09%` |
| Watch a staged rollout and halt it if it crashes too often | `playship releases watch --track production --crash-rate-above 1.09% --duration 24h --halt --confirm` |
| List the apps the account can see, and the version codes each track is serving | `playship apps list`, `playship vitals releases` |
| See the top crashes of a release, with stack traces | `playship vitals issues --type crash --version-code 42 --days 7`, then `playship vitals reports --issue-id <id>` |
| See who has access, invite a user, give them one app | `playship users list`, `playship users create --email dev@example.com --confirm`, `playship grants create --email dev@example.com --permission CAN_MANAGE_TRACK_APKS --confirm` |
| See subscriptions, base plans, offers and one-time products | `playship subscriptions list`, `playship subscriptions offers`, `playship products list` |
| Create or change a subscription, offer or product from a JSON file | `playship subscriptions get --product-id premium > premium.json`, edit, then `playship subscriptions update --file premium.json --confirm` |
| Keep every subscription and one-time product in git, and push changes back | `playship catalog pull --dir catalog`, then `playship catalog push --dir catalog --dry-run` and `--confirm` |
| Run a discount or pre-order on a one-time product | `playship products offers create --file launch.json --confirm`, then `playship products offers activate --product-id coins --purchase-option-id buy --offer-id launch --confirm` |
| Move existing subscribers to a new price | `playship subscriptions base-plans migrate-prices --product-id premium --base-plan-id monthly --region US --before 2026-12-01T00:00:00Z --confirm` |
| Turn a base plan or offer on or off | `playship subscriptions base-plans activate --product-id premium --base-plan-id monthly --confirm` |
| Look up an order or a customer's subscription, refund or cancel it | `playship orders get --order-id GPA.1234-5678-9012-34567`, `playship orders refund --order-id <id> --confirm`, `playship purchases subscriptions cancel --token <token> --type USER_REQUESTED_STOP_RENEWALS --confirm` |
| Download Play Console's reports (installs, ratings, reviews, earnings) | `playship auth update --reports-bucket gs://pubsite_prod_rev_<id>` once, then `playship reports download --type installs --month 2026-11 --dir reports --utf8` |
| Give a subscriber extra time, or move them to another plan at renewal | `playship purchases subscriptions defer --token <token> --by 7d --etag <etag> --dry-run`, `playship purchases subscriptions plan-transition schedule --token <token> --product-id premium --not-before 2027-01-15T00:00:00Z --mode tentative --confirm` |
| Settle a purchase your backend missed | `playship purchases products acknowledge --product-id coins_100 --token <token> --confirm`, `playship purchases products consume --product-id coins_100 --token <token> --confirm` |
| Report a payment made outside Google Play's billing, or a refund of one | `playship external-transactions create --transaction-id <your id> --file payment.json --confirm`, `playship external-transactions refund --transaction-id <your id> --full --refund-time 2026-12-21T09:30:00Z --confirm` |
| Answer a chargeback review | `playship orders review-refund --order-id <id> --pending-refund-token <token> --preference decline --sample-provided --confirm` |
| See what was refunded or charged back | `playship purchases voided --subscriptions --paginate` |
| Work out a price for every region | `playship pricing convert --price 4.99 --currency USD` |
| Call any other API method | `playship api GET applications/{package}/subscriptions` |

Use `--rollout` only for a fraction greater than 0 and less than 1, on a track that already has a release. To prepare a draft, omit `--rollout` and pass `--status draft`. **Avoid `--rollout 0` on older builds** such as v0.13.0, which can treat zero as a full release.

`--country` works only with `--rollout` on the production track, which is where Google Play allows it. Countries can be added to a rollout but not removed, and `playship releases complete` ends the limit: the release then goes to every country the track is available in.

The full reference is in [docs/COMMANDS.md](docs/COMMANDS.md), generated from the built-in help. `playship <command> --help` is always current.

### Check a build offline

In v0.28.0 and later, find out what is wrong with a build before you upload it. The check reads the `.aab` or `.apk` itself. It needs no Play account, network connection or Android SDK.

```bash
playship builds lint --aab app-release.aab --package com.example.app
```

It shows the application ID, version, API levels, native code and signing certificate, then what it found:

| Finding | Severity |
| --- | --- |
| Another application ID than the package in use, or one Google Play cannot accept | Error |
| A missing version code, or one above 2100000000 | Error |
| A debuggable or `testOnly` build | Error |
| A target API level below [Google Play's requirement](https://developer.android.com/google/play/requirements/target-sdk) for phones, Wear OS, Android TV, Automotive OS or Android XR | Error |
| No signature, the debug key, or another certificate than `--certificate-sha256` | Error |
| 32-bit native libraries without [64-bit ones](https://developer.android.com/google/play/requirements/64-bit) | Error; a warning for an APK, since another APK in the release may have them |
| Native libraries that do not support [16 KB memory pages](https://developer.android.com/guide/practices/page-sizes), which updates need from 1 February 2027 | Warning |
| A certificate that ends before 23 October 2033 | Warning; an error for an APK |

`--strict` fails on warnings too, and `--github-annotations` shows the findings on the workflow run. Google changes its requirements about once a year. If your copy of `playship` is older than a change, or your app is private and exempt, set the level yourself with `--min-target-sdk`.

A clean report is not a promise. The check does not verify the signature, and only Google Play knows which version codes are used and which key it expects. `playship publish --dry-run` asks it.

### Check release notes offline

In v0.20.0 and later, check the notes you plan to publish before uploading a build. Pass the same `--notes-dir` and `--notes` flags you use for `publish`. You can run this without a Play account or a network connection.

```bash
playship releases lint-notes --notes-dir notes --require-language en-US,fr-CA
playship releases lint-notes --notes-dir fastlane/metadata/android --version-code 42 --strict
```

The first command requires nonblank US English and Canadian French notes. It still checks every other selected language. The second checks the changelogs for build 42 and fails on warnings too. For each language, playship looks for `42.txt` first, then `default.txt`.

For inline notes, run `playship releases lint-notes --notes "en-US=Faster search"`. When you combine files and inline notes, the last `--notes` entry for an exact language tag wins.

The report shows the selected source and character count for each language. Draft text stays out of the report. The check catches duplicate languages, invalid text and notes over [Google Play's limit of 500 Unicode characters per language](https://support.google.com/googleplay/android-developer/answer/9859348?hl=en). See the [CI example](docs/CI.md#checking-release-notes) for multiple builds, warnings and GitHub annotations.

### Check store listings offline

In v0.17.0 and later you can check a listing before giving a job access to Google Play. Run these commands from the directory containing `metadata/`.

```bash
playship metadata lint --dir metadata --images
playship metadata lint --language en-US --language fr-CA --strict -o json
```

The first command checks local listing text, screenshots and graphics. The second checks text in two folders and fails on incomplete translations. Both leave files and open edits untouched. Neither needs credentials, a package name or a network connection.

- Text checks cover UTF-8, file names, direct YouTube links and Google's [listing limits](https://support.google.com/googleplay/android-developer/answer/9859152?hl=en). Titles allow 30 characters, short descriptions 80 and full descriptions 4,000. The check counts Unicode code points after removing trailing line breaks.
- With `--images`, playship decodes local files and checks [asset requirements](https://support.google.com/googleplay/android-developer/answer/9866151?hl=en) such as dimensions, formats and the eight-screenshot limit per device type.
- Each `--language` must match local input exactly. Missing or blank translations in a partial text listing are warnings. A missing file leaves the live field alone. An empty file can clear it. Video is optional and release notes are ignored.

Exit 9 means errors were found, or warnings with `--strict`. Reports include paths relative to `--dir` and omit draft text. See [the CI example](docs/CI.md#checking-store-listings) for JSON output and live comparisons.

In v0.18.0 and later, add `--github-annotations` to [show findings on pull requests](docs/CI.md#annotate-pull-requests). GitHub Actions reads the annotations from stderr, so you can still save the full JSON report from stdout.

In v0.19.0 and later, [check only languages changed on your branch](docs/CI.md#check-only-changed-languages) with Git 2.30 or later.

```bash
playship metadata lint --changed-since origin/main --images --strict
```

Committed changes select the languages. The check reads each selected listing from disk, including its other fields. Omit `--changed-since` to check local drafts before committing.

### Preview store listing changes

In v0.16.0 and later, run `playship metadata diff` before pushing local changes. It reads the files you would push, leaves your drafts intact and sends no listing text or image data to Play.

```bash
playship metadata diff --dir metadata --images
playship metadata diff --dir metadata --language fr-CA --show-text -o json
```

The first command shows which fields would change and which image groups would be replaced because their count, content or order changed. The second includes the full current and proposed text for one language. The default output omits the text.

Save listing text as UTF-8. An empty text file clears a populated field. A missing text file leaves the field alone. If a screenshot directory contains any images, a push replaces the whole group when it differs. An empty directory leaves the group alone.

In v0.16.1 and later, every language selected for `metadata diff` or `metadata push` must have local input. Match the folder name exactly and include `--images` for image-only languages. If even one selection has no matching files, the command exits 2 before contacting Play.

Images for a new language appear as `pending` because Play may require the listing first. Use `metadata push --dry-run` when you want Play to validate the upload.

To refresh just one language after reviewing your drafts, use `playship metadata pull --dir metadata --language fr-CA --images`. The `--language` filter on `pull` requires v0.16.0 or later. Repeat `--language` or separate tags with commas. Match the capitalization on Play exactly.

**Back up drafts before pulling.** A pull replaces the four listing text files and, with `--images`, all screenshots and graphics for the selected languages. Omit `--language` to pull every language on Play. Release notes stay untouched. A missing listing or a failed image download stops the pull before any files change. A disk error during replacement can leave a partial update.

For both `diff` and `pull`, pass `--edit ID` if you already have an edit open. Otherwise the command creates and discards a temporary edit, which [invalidates the previous edit](https://developers.google.com/android-publisher/edits/) for that account and app.

### System APKs

In v0.15.0 and later, use `system-apks` to manage [system image variants](https://developers.google.com/android-publisher/api-ref/rest/v3/systemapks.variants) from an uploaded app bundle. Use the ID returned by `list` for the same version code.

```bash
playship system-apks list --version-code 42
playship system-apks get --version-code 42 --variant-id 7 > variant.json
playship system-apks download --version-code 42 --variant-id 7 --out system.apk
```

To generate a new variant, review the device specification and signing options in the JSON. `playship system-apks create --help` shows a complete example. Creation requires `--confirm` and takes effect immediately. These commands have been tested against a fake API.

## Use it from an AI assistant

**As a plugin.** One plugin in this repository works in Claude Code, Codex (and the ChatGPT desktop app, which shares its plugins) and Google Antigravity. It installs skills that teach the assistant how to release, manage rollouts, sync the store listing, write release notes, read crash rates and reviews, look after products and orders, download reports and diagnose failures, and connects playship's tools:

```bash
# Claude Code
claude plugin install playship --marketplace dtkachuk28/playship

# Codex and the ChatGPT desktop app
codex plugin marketplace add dtkachuk28/playship
codex plugin add playship@playship

# Google Antigravity
agy plugin install https://github.com/dtkachuk28/playship/tree/main/plugins/playship
```

**Any assistant that supports MCP.** `playship mcp` runs a local MCP server, so any assistant that can start one can use playship as a tool:

```bash
claude mcp add playship -- playship mcp
codex mcp add playship -- playship mcp
```

Either way, the assistant can read everything and dry-run changes, and cannot apply anything. Applying needs you to start the server with `--allow-apply`. See [docs/MCP.md](docs/MCP.md) and the [plugin's README](plugins/playship/README.md).

## How changes are applied

Google Play applies changes through *edits*: you open an edit, stage changes in it, and commit. Nothing is live until the commit, and a commit applies everything or nothing.

`playship` manages this for you:

| You pass | What happens |
| --- | --- |
| `--confirm` | Opens an edit, makes the change, commits it. |
| `--dry-run` | Opens an edit, makes the change, asks Google Play to validate it, then discards the edit. |
| `--edit <id>` | Stages the change in an edit you opened; nothing is committed. |
| none of these | The command refuses to run and makes no API calls. |

To make several changes go live together, open an edit yourself:

```bash
EDIT=$(playship edits create | jq -r .id)
playship bundles upload --aab app.aab --edit "$EDIT"
playship listings update --language en-US --title "New title" --edit "$EDIT"
playship edits validate --edit "$EDIT"
playship edits commit --edit "$EDIT" --confirm
```

### Limiting what can be changed

`--confirm` is a flag, so a script or an AI agent with a shell can add it. A policy puts the limit somewhere a flag cannot reach:

```bash
export PLAYSHIP_POLICY=dry-run     # this shell or CI job can rehearse changes, never apply them
playship auth login --service-account key.json --policy read-only   # this profile can only read
```

| Policy | Reads | `--dry-run` | Applying changes |
| --- | --- | --- | --- |
| `full` (default) | Yes | Yes | Yes, with `--confirm` |
| `no-production` | Yes | Yes, except on production | Yes, except on the production track |
| `dry-run` | Yes | Yes | Refused |
| `read-only` | Yes | Refused | Refused |

`no-production` suits an agent that should ship to testing tracks but never to production users. It refuses any change to the production track, including a halt and a dry run. Other changes that reach every user, such as the store listing, prices or app recovery, are still allowed; use `dry-run` to stop those as well.

The stricter of the environment's and the profile's policy applies, and neither can loosen the other. The check sits in the code that sends requests, so it covers every command, including `playship api`. A refused command exits with code 6 and sends nothing.

A policy guards against mistakes and over-eager automation. It is not a security boundary: anything running as you can change the environment or the config file. The hard limit is the set of permissions you give the service account in Play Console.

Two rules from Google are worth knowing:

- An account can have one open edit per app. Opening another one, which any `playship` command without `--edit` does (reads included), invalidates the first. `playship releases status` is the exception: it reads live state without an edit.
- Changing the app in Play Console discards open edits.

## Android vitals

`playship vitals` reads crash and ANR rates, startup, battery and memory metrics, and the crashes Google Play has grouped into issues. It only reads.

```bash
playship vitals crashes                                    # the last 7 days of data
playship vitals crashes --version-code 42 --dimension versionCode
playship vitals anrs --hourly                              # hourly data arrives sooner than daily
playship vitals issues --type crash --days 7 --order-by "errorReportCount desc"
playship vitals memory --dimension appState                # v0.22.0 and later: percentiles of memory use
playship vitals releases                                   # v0.22.0 and later: version codes each track is serving
```

Vitals come from a second Google API, so two things have to be in place: the **Google Play Developer Reporting API** is enabled in the service account's Google Cloud project, and the account has **View app information and download bulk reports** for the app in Play Console.

What to know about the numbers:

- **Rates are fractions of users, as Google sends them:** `0.0109` is 1.09%. Each command's `--help` names the metrics it asks for. Play Console shows different metrics on different pages, often a 28-day average, so compare like with like.
- **The window always ends where the data does.** Google Play rejects a query with no dates, and one that ends after the newest data. `playship` asks how fresh the data is first and ends the window there; daily data is counted in Pacific time and arrives a day or two late.
- **Empty is not zero.** Google Play leaves out rows with too few users, so a small app, or a release at a low rollout fraction, may return nothing.

In v0.15.1 and later, `--fail-above` checks the first metric across every page. If any reading on the newest day or hour exceeds the limit, the command exits with code 7. If there is no breach but a reading is missing for that period, it exits with code 1. See the [CI example](docs/CI.md#checking-vitals-before-widening-a-rollout).

`releases watch` (v0.14.0 and later) checks each new hour of a staged rollout's crash and ANR rates. With `--halt --confirm` it halts the release on the first rate above its limit. See [the CI example](docs/CI.md#watching-a-rollout-and-halting-it) for setup and timing.

## Output and scripting

- **Format:** JSON when stdout is piped, a table in a terminal. Override with `--output json|table` or `PLAYSHIP_OUTPUT`. Add `--pretty` to indent JSON.
- **Streams:** results go to stdout; progress, notes and errors go to stderr.
- **Exit codes:**

  | Code | Meaning |
  | --- | --- |
  | 0 | Success |
  | 1 | Other error |
  | 2 | Usage error: bad flags, or a missing `--confirm` |
  | 3 | Authentication or permission error |
  | 4 | Google Play API rejected the request |
  | 5 | `releases wait` timed out before it could confirm the target |
  | 6 | Refused by the policy in force (`PLAYSHIP_POLICY` or the profile) |
  | 7 | A vitals metric was above its limit (`--fail-above`, or a `releases watch` limit) |
  | 8 | [`metadata diff --check`](docs/CI.md#checking-store-listings) found differences |
  | 9 | [`builds lint`](#check-a-build-offline), [`metadata lint`](#check-store-listings-offline) or [`releases lint-notes`](#check-release-notes-offline) found errors or, with `--strict`, warnings |

```bash
# Version codes on the production track
playship tracks get --track production | jq -r '.releases[].versionCodes[]'
```

In v0.23.0 and later, [docs/STABILITY.md](docs/STABILITY.md) says which commands, flags and outputs keep working from release to release, and which are still experimental. An experimental command says so in its `--help`.

## Authentication

`playship` looks for credentials in this order:

1. `--service-account <path>`
2. `PLAYSHIP_ACCESS_TOKEN`: an OAuth access token
3. `PLAYSHIP_SERVICE_ACCOUNT_JSON`: key file content, raw JSON or base64 (useful for CI secrets)
4. `PLAYSHIP_SERVICE_ACCOUNT`: key file path
5. `PLAYSHIP_SERVICE_ACCOUNT_COMMAND`: a command that prints the key
6. The active profile, saved with `playship auth login`
7. [Application Default Credentials](https://cloud.google.com/docs/authentication/application-default-credentials), including workload identity federation

Profiles are stored in `~/.config/playship/config.json` and record where the key is, never the key itself. A profile can point at a key file, at the system keychain (macOS Keychain, Windows Credential Manager, or the Linux Secret Service), or at a command that prints the key:

```bash
playship auth login --service-account key.json --package com.example.app              # remember the file's path
playship auth login --service-account key.json --keychain --package com.example.app   # copy the key into the Keychain
playship auth login --key-command "op read op://Private/play/key.json"                # ask a password manager each time
```

Run `playship doctor` (v0.15.0 and later) for a [step-by-step check](docs/AUTHENTICATION.md#diagnose-app-access) of the profile, policy, package, credentials and app read access. Add `--vitals` to check the Reporting API too. To see which credentials are in use and validate them on older versions, run `playship auth status --validate`.

Other environment variables: `PLAYSHIP_PACKAGE`, `PLAYSHIP_PROFILE`, `PLAYSHIP_POLICY`, `PLAYSHIP_OUTPUT`, `PLAYSHIP_DEBUG`, `PLAYSHIP_CONFIG`.

See [docs/AUTHENTICATION.md](docs/AUTHENTICATION.md) for setup and [docs/CI.md](docs/CI.md) for GitHub Actions.

Coming from fastlane supply or the `r0adkll/upload-google-play` action? [docs/MIGRATING.md](docs/MIGRATING.md) maps every option of both to a `playship` command, and `playship` reads their metadata and release notes files as they are.

## Limits set by Google Play

- The app must already exist in Play Console, and its first build must be uploaded there. The API cannot create apps.
- Reviews are only available for the last week, and only those with a comment.
- Tester email lists can only be edited in Play Console. The API manages tester Google Groups.
- All tracks of an app share a small quota for listing releases. Eight calls in about ten minutes have exhausted it. Use `releases status` for a single check and `releases wait` for monitoring. Starting in v0.16.1 each check makes one listing request. The wait defaults to five minutes between checks, backs off on quota errors and respects longer `Retry-After` delays from Play.

## Roadmap

Not built yet, and good places to contribute:

- App signing: enrolling an app and rotating its signing key

Until a command exists, `playship api` can call any method directly.

## Contributing

Contributions are welcome. [CONTRIBUTING.md](CONTRIBUTING.md) explains how to build, test and add a command; most new commands are a few dozen lines. Please read the [Code of Conduct](CODE_OF_CONDUCT.md), and report security problems privately as described in [SECURITY.md](SECURITY.md).

## License

[MIT](LICENSE)

`playship` is an independent open source project. It is not affiliated with, endorsed by, or sponsored by Google LLC. Google Play and Android are trademarks of Google LLC.
