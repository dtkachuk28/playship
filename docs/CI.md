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

      - uses: dtkachuk28/playship@v0.7.4

      - name: Publish
        run: |
          playship publish \
            --aab app/build/outputs/bundle/release/app-release.aab \
            --track internal \
            --notes-dir fastlane/metadata/android \
            --confirm
```

The `dtkachuk28/playship` action downloads the release it is pinned to (here 0.6.0), verifies it against the release's published checksums, and puts `playship` on `PATH`. It works on Linux, macOS and Windows runners. To install a different version than the one the action is pinned to, pass `version`:

```yaml
      - uses: dtkachuk28/playship@v0.7.4
        with:
          version: latest
```

Outside GitHub Actions, the install script does the same job:

```bash
curl -fsSL https://raw.githubusercontent.com/dtkachuk28/playship/main/install.sh | sh
```

## Checking a release on pull requests

`--dry-run` uploads the build into a temporary edit, has Google Play validate the whole change, and discards it. Nothing reaches users, so it is safe on every pull request:

```yaml
      - name: Validate the release
        run: playship publish --aab app-release.aab --track production --dry-run
```

## Checking vitals before widening a rollout

`--fail-above` makes a vitals command a gate. It prints the data and then exits with code 7 if the newest value of the first metric is above the limit:

```yaml
      - name: Stop if the new version crashes too often
        run: playship vitals crashes --version-code "$VERSION_CODE" --fail-above 1.09%

      - name: Widen the rollout
        run: playship releases rollout --track production --fraction 0.5 --confirm
```

- The limit is on the user-perceived crash rate unless `--metric` puts another metric first. `1.09%` and `0.0109` mean the same. 1.09% is Play Console's own bad behaviour threshold for crashes; for `vitals anrs` it is 0.47%.
- **No data is not a pass.** If Google Play returns nothing for the version, the step fails with exit code 1. Daily data arrives a day or two late and Google leaves out rows with too few users, so run the gate a day or two after the release started, or add `--hourly` for data that arrives within hours.
- Vitals need the Google Play Developer Reporting API enabled and the "View app information" permission; see [AUTHENTICATION.md](AUTHENTICATION.md).

## Watching a rollout and halting it

`releases watch` checks a staged rollout's crash and ANR rates every hour for as long as you set, and stops when one goes above its limit. With `--halt --confirm` it also halts the release, so it reaches no more users:

```yaml
      - name: Release to 10%
        run: playship publish --aab app-release.aab --track production --rollout 0.1 --confirm

      - name: Watch for a day, halt if it crashes
        run: |
          playship releases watch --track production \
            --crash-rate-above 1.09% --anr-rate-above 0.47% --min-users 500 \
            --duration 24h --halt --confirm
```

- It reads hourly data, in UTC, for the release's version codes only, and compares the newest hour Google Play has. Limits are on the user-perceived rates, the ones Play Console's bad behaviour thresholds use.
- **It exits 0** when every limit was checked and none was exceeded, **7** when a limit was exceeded (and, with `--halt`, the release was halted), and **1** when a limit could never be checked because Google Play had no data, or too few users, for the whole watch.
- `--min-users` skips an hour with fewer users than that. A rate over a handful of users is noise: one crash among ten users is 10%.
- Before watching, the halt is rehearsed as a dry run, so a missing permission shows up at once and not when the halt is needed. `--halt --dry-run` rehearses the halt at the end too, to try the pipeline without changing anything.
- Without `--halt` it only reads, so it also runs under the `read-only` policy. Under `no-production`, `--halt` is refused for the production track.
- Keep the job's timeout longer than `--duration`.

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

- **Release notes from files.** `--notes-dir` reads `<language>.txt` files, a fastlane-style `<language>/changelogs/<versionCode>.txt` with `default.txt` as the fallback, or the `whatsnew-<language>` files of the `r0adkll/upload-google-play` action. Coming from one of those tools? See [MIGRATING.md](MIGRATING.md).
- **Wait for review.** `playship releases wait --track production --timeout 2h` blocks until the release is live. It exits 0 when it is, 5 if the timeout runs out first, and 1 if the release was rejected or needs an action from you. Use `--until approved` to stop as soon as review passes. It reads live state without opening an edit. It checks every five minutes, because Google Play only allows a small number of release listings in a short time; avoid running `releases status` in a tight loop for the same reason.
- **One edit at a time.** Google Play allows one open edit per account and app. Do not run two `playship` jobs for the same app concurrently with the same service account.
- **Exit codes.** 2 is a usage error, 3 is authentication or permissions, 4 is a rejection from Google Play, 5 is a `releases wait` timeout, 6 is a refusal by `PLAYSHIP_POLICY`, 7 is a vitals metric above its limit (`--fail-above`, or a `releases watch` limit). See the [README](../README.md#output-and-scripting).
- **Debugging.** Set `PLAYSHIP_DEBUG=1` to log each HTTP request and status code to stderr. Credentials are never logged.
