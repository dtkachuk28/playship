# Releasing

For maintainers. Pushing a tag such as `v0.8.0` runs `.github/workflows/release.yml`, which tests, builds every platform with GoReleaser and publishes a GitHub release with the archives and `checksums.txt`.

```bash
git tag -a v0.8.0 origin/main -m "playship v0.8.0"
git push origin v0.8.0
```

Then write the release notes on the release page. With the secrets below in place, the release also signs and notarizes the macOS binaries and pushes the cask to the tap; check both in the run's log. The "Release config" job in CI checks `.goreleaser.yaml` and builds a snapshot on every pull request, so a mistake in the config shows up before a tag is pushed.

The release is built with the Go version on the `toolchain` line of `go.mod` and the GoReleaser version named in `release.yml` and `ci.yml`. Neither moves by itself. Before a release, raise the toolchain to the latest patch of its Go version, so that the binaries have Go's security fixes: `go get toolchain@go1.26.12`. The weekly "Upkeep" workflow fails when playship is affected by a known vulnerability, Go's own included. It also fails when Google changes the methods of its Play APIs. In that case, decide whether playship should follow, run `make api-methods` and commit the new list.

After a stable release, check the published archives against `checksums.txt`. Test the default installer in a temporary directory and compare the reported version with the tag. Using the full path avoids picking up an older copy on `PATH`.

```sh
dir=$(mktemp -d) &&
  PLAYSHIP_INSTALL_DIR="$dir" PLAYSHIP_VERSION=latest sh ./install.sh &&
  "$dir/playship" --version
```

For a signed release, run `codesign --verify --strict -vvvv -R="notarized" --check-notarization "$dir/playship"` on macOS. Look for `explicit requirement satisfied` in [Apple's notarization check](https://developer.apple.com/videos/play/wwdc2019/703/?time=1968). When the cask is published, compare its URLs and hashes with the release assets.

Once the downloads are available, update the `dtkachuk28/playship@v…` examples in [README.md](../README.md), [CI.md](CI.md) and [MIGRATING.md](MIGRATING.md), and `version` in [server.json](../server.json). A test fails when `server.json` and the README name different versions. A pinned action installs the version named by its tag unless the workflow supplies a `version` input. Keep older minimum versions where they describe when a feature first shipped.

## Listings

Two directories can list playship beyond this repository. The release workflow updates neither: each takes a step by a maintainer, so nothing is listed by accident.

**GitHub Marketplace** lists the `Set up playship` action in [action.yml](../action.yml). GitHub offers this only on the release page in a browser; `gh` and the API cannot do it.

1. Once: turn on two-factor authentication, and accept the GitHub Marketplace Developer Agreement. The release form links to it.
2. Open the release, choose "Edit", tick "Publish this Action to the GitHub Marketplace", pick a category and save.

GitHub's [guide](https://docs.github.com/en/actions/how-tos/create-and-publish-actions/publish-in-github-marketplace) describes the box for a release drafted by hand. The action has been listed since v0.27.0. Releases made by the workflow are listed without ticking the box again: v0.28.0 was.

**The MCP Registry** lists the server that `playship mcp` runs. [server.json](../server.json) is the entry. To publish it, run the "MCP Registry" workflow on `main` after the pull request that updates `version` is merged:

```bash
gh workflow run mcp-registry.yml --repo dtkachuk28/playship
```

The workflow signs in with its own identity, which the registry accepts for the `io.github.dtkachuk28` namespace, so it needs no secret. The entry names no package: the registry installs servers from npm, PyPI, NuGet, Cargo, a container image or an MCPB bundle, and playship is released as archives. It points to [MCP.md](MCP.md) for the setup instead.

The plugin in `plugins/playship` is a separate matter: each assistant has its own plugin directory, and the plugin's owner submits to it by hand.

## Google Play's rules for builds

`builds lint` knows Google Play's requirements as of the day it was released. Before a release, check whether these pages have changed, and update the constants at the top of `internal/build/check.go`:

- [Target API level](https://developer.android.com/google/play/requirements/target-sdk), which rises around 31 August each year. It has separate levels for Wear OS, Android TV, Automotive OS and Android XR.
- [16 KB page sizes](https://developer.android.com/guide/practices/page-sizes). Updates without support are to be refused from 1 February 2027. Once that is in force, make the `page_size_` findings errors.
- [64-bit libraries](https://developer.android.com/google/play/requirements/64-bit), [version codes](https://developer.android.com/studio/publish/versioning) and [certificate validity](https://developer.android.com/studio/publish/app-signing), which rarely change.

## Signing and Homebrew

Two optional parts of a release are switched on by repository secrets. Without them a release still works: the macOS binaries are unsigned and no Homebrew cask is published.

**Signed and notarized macOS binaries.** All five secrets are needed. They come from an Apple Developer account:

| Secret | What it is |
| --- | --- |
| `MACOS_SIGN_P12` | A "Developer ID Application" certificate exported as `.p12`, base64-encoded |
| `MACOS_SIGN_PASSWORD` | The password of that `.p12` file |
| `MACOS_NOTARY_KEY` | An App Store Connect API key, the `.p8` file, base64-encoded |
| `MACOS_NOTARY_KEY_ID` | The key's ID |
| `MACOS_NOTARY_ISSUER_ID` | The issuer ID shown with the key |

Store the files without printing them:

```bash
base64 -i Certificates.p12 | gh secret set MACOS_SIGN_P12 --repo dtkachuk28/playship
base64 -i AuthKey_XXXXXXXXXX.p8 | gh secret set MACOS_NOTARY_KEY --repo dtkachuk28/playship
```

`gh secret set NAME --repo dtkachuk28/playship` with no input asks for the value, for the other three. Signing runs in the release job on Linux; no Mac is needed.

**The Homebrew cask.** `HOMEBREW_TAP_TOKEN` is a fine-grained personal access token that can write to [dtkachuk28/homebrew-tap](https://github.com/dtkachuk28/homebrew-tap) and nothing else: repository access "Only select repositories", permission "Contents: Read and write". The job's own token cannot push to another repository. GitHub lets you give the token an expiry date or none. With a date, renew it before then: once it has expired, the cask step of a release fails.

The cask is published only when the signing secrets are set too. Homebrew quarantines what a cask installs, and macOS refuses to run unsigned software that is quarantined, so an unsigned cask would install a tool that does not start.

These secrets can sign software as the account holder. Treat them like a release keystore: keep the files off shared disks, and delete the local copies once the secrets are stored.

## Live check

`.github/workflows/live.yml` builds `playship` from every push to `main` and reads a real app with it: tracks, bundles, listings, reviews, products, vitals. It catches a change that passes the tests but fails against Google Play. It runs `scripts/live-check.sh`, which you can also run on your own machine with `make live-check`.

It is switched on by two repository secrets and does nothing without them:

| Secret | What it is |
| --- | --- |
| `PLAYSHIP_LIVE_SERVICE_ACCOUNT_JSON` | The JSON key of a service account that can view an app |
| `PLAYSHIP_LIVE_PACKAGE` | That app's package name |

```bash
gh secret set PLAYSHIP_LIVE_SERVICE_ACCOUNT_JSON --repo dtkachuk28/playship < key.json
gh secret set PLAYSHIP_LIVE_PACKAGE --repo dtkachuk28/playship
```

Use a service account made for this, with read access only: in Play Console, "View app information" for the one app, and "View app quality information" comes with it. Do not reuse an account that can release. Three things keep the check from doing harm even so:

- Every command runs under the `read-only` policy, which refuses changes below the command line. The check also confirms that a change is refused.
- The script prints the name and result of each check and nothing else, because the log is public and the commands' output names the app and the service account.
- It never runs for pull requests, so code from a pull request does not run with the credentials.

A separate account matters for one more reason: Google Play keeps one open edit per account and app, and most reads open a short-lived edit. A check that shared an account with a person or a release job could invalidate an edit they have open.

## Sandbox check

The live check only reads. `make sandbox-check` makes real changes: it creates, updates, activates, stops and deletes one-time products, subscriptions and offers, pushes a catalog, and reads each change back. It covers the commands under `products`, `subscriptions` and `catalog`, and ends with the list Google Play accepted. That list is the evidence for calling a command [stable](STABILITY.md#how-a-command-becomes-stable). Run it by hand after changing one of those commands.

It needs an app made for nothing else. It refuses one whose package name does not have "sandbox" in its last part, and one with a release in production. To set the app up, once:

1. Choose a package name such as `com.example.playshipsandbox`. Google Play never lets a package name be used again.
2. Build the app: `PLAYSHIP_SANDBOX_PACKAGE=com.example.playshipsandbox make sandbox-app`. The result in `bin/sandbox-app` is one empty screen with the Play Billing Library, without which Google Play offers no products. The script needs the Android SDK, a JDK and the library, and says what is missing.
3. In Play Console, create the app under that package name, with English (United States) as its default language. Upload the bundle to internal testing and roll it out. Never release it to production.
4. In "Users and permissions", give a service account "View app information", "Manage store presence" and "Edit and delete draft apps" for this app. The second covers products and prices, but in an app that was never published to production Google Play refuses them without the third. The account that has passed this check also had "View financial data" and "Release apps to testing tracks", which alone did not help. An account that `playship` already uses will do.

Then, adding `PLAYSHIP_PROFILE` if the account is not the default profile's:

```bash
PLAYSHIP_SANDBOX_PACKAGE=com.example.playshipsandbox make sandbox-check
```

Products get a new ID on every run, because Google Play does not allow an ID to be used twice, and are deleted at the end. The subscription `sandbox_permanent` stays, stopped: once a base plan has been active, its subscription cannot be deleted. A run that fails part of the way can leave products whose IDs start with `sb_`; `playship products list` shows them.

Pre-orders are skipped when Google Play has not enabled them for the app, and then `products offers cancel` is not tried. Purchases, orders and refunds are not covered. They need a purchase made on a device by a license tester.

## Mac jobs in CI

GitHub is often short of Mac runners. A job that never gets one is cancelled after about 15 minutes with no steps run, and "Test (macos-latest)" is required to merge. Start the cancelled jobs again; nothing is wrong with the change:

```bash
gh run rerun <run-id> --failed --repo dtkachuk28/playship
```

A pull request that only changes documentation, `server.json`, `LICENSE` or an issue form skips the Mac jobs, which GitHub counts as a pass. `scripts/docs-only.sh` holds the list. Everything else runs them, and so does every push to `main`, so `main` can show a failed run for this reason alone.
