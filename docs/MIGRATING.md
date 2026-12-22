# Moving to playship

How to replace [fastlane supply](https://docs.fastlane.tools/actions/upload_to_play_store/) (`upload_to_play_store`) or the [`r0adkll/upload-google-play`](https://github.com/r0adkll/upload-google-play) GitHub Action with `playship`. Both tables list every option of the other tool, including the ones `playship` does not have.

Three things differ from both tools, and they matter more than any single option:

- **Nothing is released without `--confirm`.** Both tools publish as soon as they run, and both default to a completed release; fastlane also defaults to the production track. `playship` refuses to run a change unless you pass `--confirm`, and it has no default track.
- **`--dry-run` is checked by Google.** It uploads the build into a temporary edit, has Google Play validate the whole change, and discards it. Use it on pull requests.
- **Your files can stay where they are.** `playship` reads fastlane's metadata directory and both tools' release notes layouts as they are.

## From fastlane supply

A typical lane:

```ruby
upload_to_play_store(
  track: "internal",
  aab: "app/build/outputs/bundle/release/app-release.aab",
  json_key: "play-key.json",
  mapping: "app/build/outputs/mapping/release/mapping.txt",
  skip_upload_metadata: true,
  skip_upload_images: true,
  skip_upload_screenshots: true
)
```

becomes:

```bash
playship publish --aab app/build/outputs/bundle/release/app-release.aab --track internal \
  --mapping app/build/outputs/mapping/release/mapping.txt \
  --notes-dir fastlane/metadata/android --confirm
```

with the key supplied once by `playship auth login --service-account play-key.json --package com.example.app`, or by `PLAYSHIP_SERVICE_ACCOUNT_JSON` in CI.

supply does several jobs in one call, depending on which `skip_` options are set. In `playship` each job is a command:

| Job | supply | playship |
| --- | --- | --- |
| Upload a build and release it | `upload_to_play_store` | `playship publish` |
| Upload listing text and images | the same call, unless skipped | `playship metadata push --dir fastlane/metadata/android --images` |
| Download listing text and images | `fastlane supply init` | `playship metadata pull --dir fastlane/metadata/android --images` |
| Promote a release | `track` with `track_promote_to` | `playship releases promote --from internal --to production` |
| Change a rollout | `track`, `version_code` and `rollout` | `playship releases rollout --track production --fraction 0.5` |

### Options

| supply option | playship |
| --- | --- |
| `package_name` | `--package`, `PLAYSHIP_PACKAGE`, or saved with `playship auth login --package` |
| `json_key` | `playship auth login --service-account <file>`, `--service-account <file>`, or `PLAYSHIP_SERVICE_ACCOUNT` |
| `json_key_data` | `PLAYSHIP_SERVICE_ACCOUNT_JSON` (raw JSON or base64) |
| `key`, `issuer` (p12, deprecated) | Not supported. Create a JSON key for the service account. |
| `aab` | `publish --aab <file>` |
| `apk` | `publish --apk <file>` |
| `aab_paths`, `apk_paths` | Repeat `--aab` or `--apk` in one `publish` command. Use one build type per release. |
| `track` | `--track`. There is no default; supply's is `production`. |
| `release_status` | `--status draft\|inProgress\|halted\|completed`. The default is `completed`, or `inProgress` when `--rollout` is given. |
| `rollout` | `--rollout`, a fraction greater than 0 and less than 1. supply accepts 1 to mean a full release; here use `--status completed`, or `playship releases complete` for a rollout that is under way. |
| `version_name` | `--name` sets the release name. Google Play generates one from the version name if it is left out. |
| `version_code` | `--version-code` on `releases promote`, `rollout`, `halt`, `resume` and `complete`. |
| `track_promote_to` | `releases promote --from <track> --to <track>` |
| `track_promote_release_status` | `releases promote --status ...` |
| `track_promote_force` | Not supported: the release must still be on the source track. For a build that is no longer on any track, use `releases create --track <track> --version-code <code>`, which releases a build Google Play already has. |
| `validate_only` | `--dry-run` |
| `mapping` | `--mapping <mapping.txt>` and `--native-symbols <symbols.zip>` |
| `mapping_paths` | For each file type you supply, repeat `--mapping` or `--native-symbols` once per build in the same order. |
| `metadata_path` | `--dir` on `metadata pull`, `metadata lint`, `metadata diff` and `metadata push`. Use `--notes-dir` on `publish` for release notes. |
| `skip_upload_metadata`, `skip_upload_images`, `skip_upload_screenshots` | Nothing to skip: `publish` never touches the listing. Run `metadata push` when you want it, with `--images` for images. |
| `skip_upload_changelogs` | Leave out `--notes-dir` and `--notes`. |
| `skip_upload_apk`, `skip_upload_aab` | Use `metadata push` alone. |
| `sync_image_upload` | Always on with `metadata push --images`: files are compared with Google Play by SHA-256 and only image types that differ are replaced. |
| `changes_not_sent_for_review` | `--changes-not-sent-for-review` |
| `rescue_changes_not_sent_for_review` | No automatic retry. When Google Play asks for it, the error's hint says to run the command again with `--changes-not-sent-for-review` (see [ERRORS.md](ERRORS.md)). |
| `in_app_update_priority` | `--priority` |
| `version_codes_to_retain` | Repeat `--retain-version-code` on `publish` for each earlier build to keep. |
| `ack_bundle_installation_warning` | Not supported; Google has deprecated the parameter. |
| `obb_main_references_version`, `obb_main_file_size`, `obb_patch_references_version`, `obb_patch_file_size` | Not supported. Expansion files apply to APKs only; `playship api` can call the expansion file methods. |
| `root_url` | `PLAYSHIP_API_BASE_URL` |
| `timeout` | Not configurable: two minutes for an API call, ten for each upload request. Large files are uploaded in resumable chunks. |
| `check_superseded_tracks`, `deactivate_on_promote` (deprecated) | Not supported. |

### Files

`playship` reads supply's directory as it is:

```
fastlane/metadata/android/
  en-US/
    title.txt
    short_description.txt
    full_description.txt
    video.txt
    changelogs/
      42.txt          release notes for version code 42
      default.txt     used when there is no file for the version code
    images/
      icon.png
      featureGraphic.png
      phoneScreenshots/1.png, 2.png, ...
```

- In v0.17.0 and later, `playship metadata lint --dir fastlane/metadata/android --images` [checks the local files offline](../README.md#check-store-listings-offline). It skips `changelogs/` and leaves the files untouched.
- In v0.20.0 and later, `playship releases lint-notes --notes-dir fastlane/metadata/android --version-code 42` [checks the changelogs for build 42](CI.md#checking-release-notes). It shows the selected files, including any `default.txt` fallbacks.
- `playship metadata diff --dir fastlane/metadata/android --images` [previews changes](../README.md#preview-store-listing-changes) without uploading or overwriting your files.
- `playship metadata push --dir fastlane/metadata/android --images --dry-run` uploads the text and images to a temporary edit for validation.
- `playship publish --notes-dir fastlane/metadata/android` takes release notes from `changelogs/`. supply uploads changelogs as part of metadata; here they belong to the release.

In v0.15.2 and later, `metadata push --images` and `metadata pull --images` require a valid SHA-256 hash for every remote image they check.

Commit local drafts before pulling. A successful `metadata pull --images` replaces the local text and images for every language listed on Play by default. In v0.16.0 and later, use `playship metadata pull --dir fastlane/metadata/android --language fr-CA --images` to refresh just one language. Match the language tag on Play exactly.

## From r0adkll/upload-google-play

```yaml
- uses: r0adkll/upload-google-play@v1
  with:
    serviceAccountJsonPlainText: ${{ secrets.PLAY_SERVICE_ACCOUNT_JSON }}
    packageName: com.example.app
    releaseFiles: app/build/outputs/bundle/release/app-release.aab
    track: production
    status: inProgress
    userFraction: 0.1
    whatsNewDirectory: distribution/whatsnew
    mappingFile: app/build/outputs/mapping/release/mapping.txt
```

becomes:

```yaml
- uses: dtkachuk28/playship@v0.28.0

- name: Publish
  env:
    PLAYSHIP_SERVICE_ACCOUNT_JSON: ${{ secrets.PLAY_SERVICE_ACCOUNT_JSON }}
    PLAYSHIP_PACKAGE: com.example.app
  run: |
    playship publish \
      --aab app/build/outputs/bundle/release/app-release.aab \
      --track production --rollout 0.1 \
      --notes-dir distribution/whatsnew \
      --mapping app/build/outputs/mapping/release/mapping.txt \
      --confirm
```

The first step installs `playship`; the second is an ordinary command, so the same line works on your machine. See [CI.md](CI.md) for a full workflow.

### Inputs

| Action input | playship |
| --- | --- |
| `serviceAccountJsonPlainText` | `PLAYSHIP_SERVICE_ACCOUNT_JSON` (raw JSON or base64) |
| `serviceAccountJson` | `PLAYSHIP_SERVICE_ACCOUNT`, the path to the key file |
| `packageName` | `PLAYSHIP_PACKAGE` or `--package` |
| `releaseFiles` (one file) | `publish --aab <file>` or `publish --apk <file>`. Globs are expanded by the shell. |
| `releaseFiles` (several files) | Repeat `--aab` or `--apk` once per build in a single `publish` command. |
| `releaseFile` (deprecated) | `--aab` or `--apk` |
| `releaseName` | `--name` |
| `track` | `--track`. The value `internalsharing` is a command of its own: `playship internal-sharing upload --aab <file> --confirm`, which prints the download URL. |
| `tracks` (deprecated) | One `publish` per track, or `releases promote` to copy a release to another track without uploading again. |
| `status` | `--status`. The default is `completed`, or `inProgress` when `--rollout` is given. |
| `userFraction` | `--rollout` |
| `inAppUpdatePriority` | `--priority` |
| `whatsNewDirectory` | `--notes-dir`. The action's `whatsnew-<language>` files are read as they are. Check them offline with `playship releases lint-notes --notes-dir distribution/whatsnew` in v0.20.0 and later. |
| `mappingFile` | `--mapping` |
| `debugSymbols` | `--native-symbols`, a `.zip` file. The action also accepts a folder and zips it; here, zip it first. |
| `changesNotSentForReview` | `--changes-not-sent-for-review` |
| `existingEditId` | `--edit <id>`, which stages the change and leaves the edit open; commit with `playship edits commit --edit <id> --confirm`. |
| `versionCodesToRetain` | Repeat `--retain-version-code` on `publish` for each earlier build to keep. |
| output `internalSharingDownloadUrl` | The `downloadUrl` field in the output of `playship internal-sharing upload`. |

## What you gain

- **A rehearsal on every pull request:** `playship publish ... --dry-run`.
- **Waiting for review:** `playship releases wait --track production --timeout 2h` blocks until the release is live and exits with a code you can branch on.
- **A job that cannot ship:** `PLAYSHIP_POLICY=dry-run` on a workflow makes every change in it a refusal, whatever flags it is given.
- **Errors that say what is wrong:** the [messages Google Play sends](ERRORS.md), explained.
- **The rest of the release:** rollouts, halts, promotion, listings, screenshots, reviews and vitals, with the same binary.

If an option you depend on is listed as not supported, please [open an issue](https://github.com/dtkachuk28/playship/issues).
