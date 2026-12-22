# Using playship in CI

`playship` is built for unattended use: it never prompts, prints JSON when output is not a terminal, and exits non-zero on failure.

## GitHub Actions

Store the service account key file's content in a repository secret named `PLAY_SERVICE_ACCOUNT_JSON` (see [AUTHENTICATION.md](AUTHENTICATION.md) for creating the key).

```yaml
name: Release to internal testing

on:
  push:
    tags: ["v*"]

jobs:
  publish:
    runs-on: ubuntu-latest
    env:
      PLAYSHIP_SERVICE_ACCOUNT_JSON: ${{ secrets.PLAY_SERVICE_ACCOUNT_JSON }}
      PLAYSHIP_PACKAGE: com.example.app
    steps:
      - uses: actions/checkout@v7

      - uses: actions/setup-java@v6
        with:
          distribution: temurin
          java-version: 21

      - name: Build the app bundle
        run: ./gradlew bundleRelease

      - uses: dtkachuk28/playship@v0.28.0

      - name: Publish
        run: |
          playship publish \
            --aab app/build/outputs/bundle/release/app-release.aab \
            --track internal \
            --notes-dir fastlane/metadata/android \
            --confirm
```

When pinned to a release tag, the action downloads that release, verifies its checksums and puts `playship` on `PATH`. It works on Linux, macOS and Windows runners. The optional `version` input overrides the tag.

```yaml
      - uses: dtkachuk28/playship@v0.28.0
        with:
          version: latest
```

Outside GitHub Actions, the install script does the same job:

```bash
curl -fsSL https://raw.githubusercontent.com/dtkachuk28/playship/main/install.sh | sh
```

## Checking a release on pull requests

`--dry-run` uploads the build into a temporary edit, has Google Play validate the whole change, and discards it. Use a trusted job with access to the service account. Run it separately from other edits for the same account and app.

```yaml
      - name: Validate the release
        run: playship publish --aab app-release.aab --track production --dry-run
```

## Checking the build

In v0.28.0 and later, `builds lint` reads the bundle on the runner and reports problems before anything is uploaded: a debuggable build, the wrong application ID or key, a target API level that is too low, or native libraries without 16 KB page support. It needs no credentials, so it can also run on pull requests from forks.

```yaml
      - name: Check the build
        run: playship builds lint --aab app-release.aab --package com.example.app --github-annotations
```

Exit code 9 means it found errors. Add `--strict` to fail on warnings as well. The [README](../README.md#check-a-build-offline) lists every check.

## Checking release notes

In v0.20.0 and later, run `releases lint-notes` before uploading a build. Give it the same `--notes-dir` and inline `--notes` arguments as `publish`. The check runs locally without a build, Play credentials or an open edit.

Save this as `.github/workflows/release-notes-lint.yml` in the app repository. Adjust the directory and the required languages. Run it manually from Actions or [call it from another workflow](https://docs.github.com/en/actions/how-tos/reuse-automations/reuse-workflows) with the Android version code as a string.

```yaml
name: Check release notes
on:
  workflow_dispatch:
    inputs:
      version_code:
        description: Android version codes in build order, separated by commas
        required: true
        type: string
  workflow_call:
    inputs:
      version_code:
        required: true
        type: string

permissions:
  contents: read

jobs:
  notes:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v7
        with:
          persist-credentials: false
      - uses: dtkachuk28/playship@v0.28.0
      - name: Check release notes
        env:
          VERSION_CODE: ${{ inputs.version_code }}
        run: |
          playship releases lint-notes --notes-dir fastlane/metadata/android \
            --version-code "$VERSION_CODE" --require-language en-US,fr-CA \
            --github-annotations --strict -o json
```

In a calling workflow, add the following job under `jobs` and set `needs: check_notes` on your upload job. Replace `"42"` with the actual build code.

```yaml
  check_notes:
    uses: ./.github/workflows/release-notes-lint.yml
    with:
      version_code: "42"
```

`--require-language` accepts repeated or comma-separated exact tags. It adds requirements without filtering out other languages. Omit it if no translations are mandatory.

### Which files are checked

| Layout | Example path under `--notes-dir` | Selection |
| --- | --- | --- |
| Flat files | `en-US.txt` | Every release |
| Upload Google Play action | `whatsnew-fr-CA` | Every release |
| fastlane | `ja/changelogs/42.txt` | First matching version code for that language |
| fastlane fallback | `ja/changelogs/default.txt` | No matching version code |

Supply `--version-code` whenever there are numbered changelogs, even alongside a default. For several builds, list the codes in upload order followed by retained codes. For example, `--version-code 42,43` picks `42.txt` when both exist. Each language can select a different file. The checker examines filenames but reads only the chosen files, so an older translation's contents cannot fail the check.

### Inline notes

```bash
playship releases lint-notes --notes "en-US=Faster search"
playship releases lint-notes --notes-dir notes --notes "en-US=Faster search" --require-language en-US,fr-CA
```

The last `--notes` entry for an exact tag overrides that language's file. Other translations still count. An explicit directory must have matching, readable files because `publish` reads them before applying overrides. Prefer files for private drafts since a shell or CI runner can log command arguments.

### Reading the result

JSON on stdout includes `languages`, `notes`, `errors`, `warnings` and `issues`. Each selected note reports its language and a relative `path` or `"inline":true`, plus a character count when readable. As in an upload, the count excludes trailing line breaks in files and includes them in inline notes. Reports omit draft text. `--github-annotations` writes findings to stderr. Oversized files link to the first line over the limit. Inline findings use labels such as `--notes[en-US]`.

- Errors include missing or blank required translations, invalid filenames, duplicate sources for a language, invalid UTF-8, files over the 64 KiB read limit and notes over 500 Unicode characters.
- A blank optional translation or a language with changelogs for other builds only is a warning. A matching `default.txt` is a valid fallback. A note containing only whitespace or Unicode formatting characters counts as blank.
- Exit 0 means the check passed. Exit 9 indicates errors, or warnings with `--strict`. Bad flags and an inaccessible root directory exit 2.

## Checking store listings

### Check files without secrets

After checking out the files and installing playship v0.17.0 or later, run this step on pull requests. The check runs offline. It needs no Play credentials or package name and leaves local files and open edits alone.

```yaml
      - name: Check local listing files
        run: playship metadata lint --dir metadata --images --strict -o json
```

To require particular translations, add `--language en-US --language fr-CA`. A missing selection is an error. Without a selector, lint checks the local languages it finds. An empty directory is an error. A folder containing only release notes has no listing input.

The report on stdout uses paths relative to `--dir` and omits draft text. For example, a title with 31 characters in an otherwise complete listing produces this report.

```json
{
  "languages": ["en-US"],
  "errors": 1,
  "warnings": 0,
  "issues": [
    {"path":"en-US/title.txt","severity":"error","code":"too_long","message":"31 characters. Maximum 30."}
  ]
}
```

- Exit 0 means there were no errors. Missing or blank text fields and a single local screenshot across all device types for one language produce warnings because other files may already be on Play. Use `--strict` to fail on warnings too.
- Exit 9 means the check completed and found errors or, in strict mode, warnings. Both modes produce the same report. Bad flags and an inaccessible metadata root exit 2.
- Lint checks local text files up to 64 KiB each. It checks a preview link's shape, leaving playback and visibility to YouTube. With `--images` it checks local PNG and JPEG assets. The [Play listing guidance](https://support.google.com/googleplay/android-developer/answer/9866151?hl=en) specifies PNG or JPEG even though the sync commands also recognize WebP.

### Annotate pull requests

In v0.18.0 and later, use `--github-annotations` to show findings on pull requests. Save this workflow as `.github/workflows/listing-lint.yml` in the app repository. Change `--dir` if the listing lives elsewhere. The job needs no Play credentials or write permissions.

```yaml
name: Check store listings
on: pull_request
permissions:
  contents: read

jobs:
  lint:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v7
        with:
          persist-credentials: false
      - uses: dtkachuk28/playship@v0.28.0
      - name: Check store listing files
        run: playship metadata lint --dir metadata --images --github-annotations --strict -o json
```

Errors and warnings go to stderr as [workflow commands](https://docs.github.com/en/actions/reference/workflows-and-actions/workflow-commands#setting-an-error-message). Keep stderr connected to the runner. `--strict` makes warnings fail the step with exit 9. They still appear as warnings.

File links start at `GITHUB_WORKSPACE`, even if the step runs in a subdirectory. Outside Actions, the working directory is the default. For text that exceeds a character limit, playship points to the first line over the limit. Missing files, folders and paths outside the checkout get a message with the relative path instead of a file link.

GitHub [limits each step to 10 warnings and 10 errors](https://docs.github.com/en/rest/checks/runs#create-a-check-run). The JSON report contains every finding, with paths relative to `--dir` and no draft text. To save it for a later step, append `> "$RUNNER_TEMP/listing-lint.json"` to the command. Use `if: always()` on the step that reads the file so it also runs when lint finds errors.

### Check only changed languages

In v0.19.0 and later, `--changed-since REF` limits lint to languages touched by committed listing changes. With Git 2.30 or later, run this from your branch using a local branch, tag or commit ID as the base.

```sh
playship metadata lint --dir metadata --changed-since origin/main --images --strict
```

Git finds the [merge base](https://git-scm.com/docs/git-diff) shared by `REF` and `HEAD`, then compares that commit with `HEAD`. Updates made only on the base branch stay out of scope. Each selected language gets the same checks as a full lint, using the files currently on disk. Uncommitted edits alone never select a language. For local drafts, omit `--changed-since` or use `--language` instead.

- Release notes and unrelated files do not select a language. Add `--images` to include artwork changes and check each selected language's images.
- A rename checks both affected languages. A deleted field can trigger a missing translation warning in the remaining listing. A removed language has nothing left to check.
- If no listings qualify, the command exits 0 with empty `languages` and `issues` arrays, even with `--strict`.
- The command exits 2 if the base or merge history is missing, if the metadata directory is inaccessible or if you combine `--language` with `--changed-since`. It never fetches history.

To limit the [pull request check](#annotate-pull-requests) to changed languages, use this workflow in `.github/workflows/listing-lint.yml`. Set `--dir` to the path of your listing files.

GitHub's default [pull request merge commit](https://docs.github.com/en/actions/reference/workflows-and-actions/events-that-trigger-workflows#pull_request) has the base commit as a parent, so `fetch-depth: 2` includes it. If you check out the PR head directly, use [`fetch-depth: 0`](https://github.com/actions/checkout#fetch-all-history-for-all-tags-and-branches) so Git can find the common ancestor.

```yaml
name: Check changed store listings
on: pull_request
permissions:
  contents: read

jobs:
  lint:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v7
        with:
          fetch-depth: 2
          persist-credentials: false
      - uses: dtkachuk28/playship@v0.28.0
      - name: Check changed store listings
        env:
          BASE_SHA: ${{ github.event.pull_request.base.sha }}
        run: playship metadata lint --dir metadata --changed-since "$BASE_SHA" --images --github-annotations --strict -o json
```

### Compare with Google Play

In v0.16.0 and later, use `metadata diff --check` to catch differences between the listing files in git and Google Play.

```yaml
      - name: Check store listing text and screenshots
        env:
          PLAYSHIP_POLICY: read-only
        run: playship metadata diff --dir metadata --images --check
```

The command writes a JSON `changes` array to stdout. An empty array and exit 0 mean the selected files match. Exit 8 means the comparison succeeded and found differences. Other nonzero codes indicate a failed check. Leave out `--check` to report differences without failing the job. Keep `--show-text` off to keep draft text out of logs.

Only local files count. A missing file or an empty image directory leaves the corresponding item on Play alone. To limit the comparison, repeat `--language`. Run the job separately from other edits for this account and app, or pass `--edit ID` to compare against an open edit without invalidating it.

In v0.16.1 and later each selected language must match a local folder with listing files or, with `--images`, at least one image. An unmatched tag, including a capitalization error, stops `diff` and `push` with exit 2 before contacting Play.

## Checking vitals before widening a rollout

`--fail-above` makes a vitals command a gate. It checks the first metric on the newest day or hour across every page. If any row for that period exceeds the limit, the command prints the data and exits with code 7. If no breach is found but even one row for that period lacks a reading, the check exits with code 1.

In v0.15.1 and later, `--fail-above` fetches every page automatically and rejects `--page-token` because it skips earlier pages. Keep `--paginate` in jobs that also run on v0.15.0 or earlier so they check every page.

```yaml
      - name: Stop if the new version crashes too often
        run: playship vitals crashes --version-code "${VERSION_CODE:?Set VERSION_CODE}" --paginate --fail-above 1.09%

      - name: Widen the rollout
        run: playship releases rollout --track production --version-code "${VERSION_CODE:?Set VERSION_CODE}" --fraction 0.5 --confirm
```

- The limit is on the user-perceived crash rate unless `--metric` puts another metric first. `1.09%` and `0.0109` mean the same. 1.09% is Play Console's own bad behaviour threshold for crashes; for `vitals anrs` it is 0.47%.
- **No data is not a pass.** If Google Play returns nothing for the version, the step fails with exit code 1. Daily data arrives a day or two late and Google leaves out rows with too few users, so run the gate a day or two after the release started, or add `--hourly` for data that arrives within hours.
- Vitals need the Google Play Developer Reporting API enabled and the "View app information" permission; see [AUTHENTICATION.md](AUTHENTICATION.md).

## Watching a rollout and halting it

Use playship v0.14.0 or later for `releases watch`. The action at the top of this page installs a compatible version.

Start the job once the staged rollout is live. Set `VERSION_CODE` to the build you intend to watch. For a single app bundle, use `.bundle.versionCode` from the JSON output of `playship publish`.

```yaml
      - name: Watch the staged release for four hours
        shell: bash
        run: |
          playship releases watch --track production --version-code "${VERSION_CODE:?Set VERSION_CODE}" \
            --crash-rate-above 1.09% --anr-rate-above 0.47% --min-users 500 \
            --duration 4h --halt --confirm
```

- The watch compares the newest available hour for the release's version codes, then each new hour that arrives. It rechecks recent hours for delayed data. `--min-users` skips hours with too few users.
- The watch makes a final check at the end of the duration, even between regular polls. A failed final request fails the job even if earlier readings were healthy.
- The watch stops at the first user-perceived rate **above** its limit. It exits **7** on a breach, **0** when it checked every limit and found no breach, or **1** if it never had enough data to check a limit. Allow for delays in hourly reporting.
- With `--halt`, playship rehearses the halt before watching. On a breach, `--confirm` applies the halt and `--dry-run` validates and discards it. If the release status or set of version codes changed, the halt fails and the job reports an error. Review the current track before retrying.
- Without `--halt` it only reads, so it also runs under the `read-only` policy. Under `no-production`, `--halt` is refused for the production track.
- Allow time for setup and the final check. [GitHub-hosted jobs have a six-hour limit](https://docs.github.com/en/actions/reference/limits). For a 24-hour watch, use a runner and job timeout that support the full duration.

## Check release targets before running a job

Require the variables that select an app or a build. For example, `--version-code "${VERSION_CODE:?Set VERSION_CODE}"` stops the shell if the build number is missing. This protects jobs pinned to older versions of playship as well.

Omit a flag when you intend to use its default. In v0.15.0 and later, explicitly blank account, app, edit, track, release status and version selectors fail with exit code 2 before a request. A missing entry in a version list, such as `--version-code 41,`, also fails. To select a specific release, use its positive version code without a sign or leading zeros. To clear a saved package locally, use `playship auth update --package=""`.

Guard store and tester variables too. Use `--language "${LOCALE:?Set LOCALE}"` and `--google-group "${TEST_GROUP:?Set TEST_GROUP}"`. On v0.15.0, an empty language can select all local listings and an empty group can clear the tester list. In v0.15.1 and later, blank entries in either list and explicitly blank `--developer` or `--bucket` values fail with exit code 2 before a request. Omitting `--google-group` entirely still clears the tester list.

## Jobs that must never ship

Set a policy on jobs that should only check, such as pull request builds. With it, no command in the job can apply a change, whatever flags it is given:

```yaml
    env:
      PLAYSHIP_POLICY: dry-run
```

`dry-run` allows reads and `--dry-run`; `read-only` allows reads only. A refused command exits with code 6. Leave the variable unset in the job that releases.

## Keyless authentication

`playship` reads Application Default Credentials, so it is designed to work with workload identity federation and no long-lived key. With [`google-github-actions/auth`](https://github.com/google-github-actions/auth), authenticate as a service account that is invited in Play Console; the action sets `GOOGLE_APPLICATION_CREDENTIALS`, which `playship` reads.

This path has not been tested end to end yet. If you try it, please [open an issue](https://github.com/dtkachuk28/playship/issues) with what you find, whether it worked or not.

## Tips

- **Keep upload files stable.** Finish generating builds, debug files and screenshots before starting an upload. In v0.15.0 and later, playship checks local files and upload size limits before opening an edit. When you supply `--edit`, a later network error or API rejection can leave partial changes staged. Check the edit before committing.
- **Release notes from files.** `--notes-dir` reads `<language>.txt`, fastlane's `<language>/changelogs/<versionCode>.txt` or `whatsnew-<language>` files. For version-specific notes, provide `default.txt` as a fallback. Play returns the version code after upload, so a missing match can leave builds staged when you use `--edit`. See [MIGRATING.md](MIGRATING.md).
- **Wait for review.** `playship releases wait --track production --version-code 42 --timeout 2h` follows build 42 without opening an edit. Use `--until approved` to stop as soon as review passes. Exit 0 confirms the target. Exit 1 can indicate rejection or a required action. Exit 5 means playship could not confirm the target in time. Check `releases status` before deciding what to do next.
- **Budget the wait.** In v0.15.0 and later, `--timeout` includes token requests, API calls, retries and pauses. Leave time for local credential helpers such as the system keychain to return and for the job to handle exit 5. The default polling interval is five minutes. No extra check starts at the deadline. Avoid polling `releases status` in a loop because Google Play limits how often you can list releases.
- **Handle quota errors.** From v0.16.1 each release check makes one listing request. `releases wait` doubles the delay on quota errors up to 15 minutes, preserving longer configured intervals and longer `Retry-After` delays. The next successful check restores your interval. A timeout still exits 5 even if the server requested a longer pause.
- **One edit at a time.** Google Play allows one open edit per account and app. Do not run two `playship` jobs for the same app concurrently with the same service account.
- **Stable and experimental commands.** In v0.23.0 and later, each command is marked stable or experimental; [STABILITY.md](STABILITY.md) lists them. A stable command keeps its flags and exit codes from release to release. If a job uses an experimental command, pin the action to a version tag, as the examples here do, and read the release notes before raising it.
- **Exit codes.** See the [exit code table](../README.md#output-and-scripting) to distinguish command failures from a vitals breach (7), listing differences (8) or local lint findings (9).
- **Debugging.** Set `PLAYSHIP_DEBUG=1` to log each HTTP request and status code to stderr. Credentials are never logged.
