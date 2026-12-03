# Releasing

For maintainers. Pushing a tag such as `v0.8.0` runs `.github/workflows/release.yml`, which tests, builds every platform with GoReleaser and publishes a GitHub release with the archives and `checksums.txt`.

```bash
git tag -a v0.8.0 origin/main -m "playship v0.8.0"
git push origin v0.8.0
```

Then write the release notes on the release page. The "Release config" job in CI checks `.goreleaser.yaml` and builds a snapshot on every pull request, so a mistake in the config shows up before a tag is pushed.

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

**The Homebrew cask.** `HOMEBREW_TAP_TOKEN` is a fine-grained personal access token that can write to [dtkachuk28/homebrew-tap](https://github.com/dtkachuk28/homebrew-tap) and nothing else: repository access "Only select repositories", permission "Contents: Read and write". The job's own token cannot push to another repository. The token expires after at most a year; when it does, the release still succeeds apart from the cask step, so renew it before then.

The cask is published only when the signing secrets are set too. Homebrew quarantines what a cask installs, and macOS refuses to run unsigned software that is quarantined, so an unsigned cask would install a tool that does not start.

These secrets can sign software as the account holder. Treat them like a release keystore: keep the files off shared disks, and delete the local copies once the secrets are stored.
