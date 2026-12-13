---
name: playship-release-notes
description: Write Google Play release notes ("What's new") for an Android release and attach them with playship - from git history, a changelog or the user's bullet points, per language, within Google Play's length limit. Use when the user asks for release notes, a changelog or "what's new" text for a Play Store release, or wants notes translated for other listing languages.
---

# Release notes for Google Play

Release notes are the "What's new" text users see on the store page and in update prompts. They are attached to a release, per language.

## Gather the changes

Use what the user gives you. If they point at the repository, read what changed since the last release:

```bash
git describe --tags --abbrev=0                       # last tag
git log --oneline <last-tag>..HEAD                   # commits since then
```

To find what is currently live, and its notes:

```bash
playship tracks get --track production | jq '.releases[] | {name, versionCodes, releaseNotes}'
```

Do not infer changes that are not in the history or the user's notes.

## Write them

- **Limit: 500 characters per language.** Count before attaching; Google Play rejects longer notes, and the dry run will say so.
- Lead with what users will notice. Leave out refactors, dependency bumps and internal fixes.
- Plain sentences or a short list with `-` or `•`. No markdown headings, links or HTML; they are shown as typed.
- Say what changed, not that something changed: "Archived groups now have their own tab" beats "Improvements to groups".
- "Bug fixes and performance improvements" is acceptable only when that is all there is.
- Match the voice of the previous notes for the app.

## Languages

Notes need one entry per language the release should show them in. List the app's listing languages:

```bash
playship listings list --output table
```

Write the default language first, get the user's approval, then translate. Translate meaning, not word for word, and keep each translation under 500 characters; translations often run longer than English. A language with no entry shows no notes.

## Check notes before uploading

In v0.20.0 and later, check release notes locally with `releases_lint_notes` or the CLI. Use the actual directory, build codes, inline overrides and required languages for the release.

```bash
playship releases lint-notes --notes-dir notes --require-language en-US,de-DE
playship releases lint-notes --notes-dir fastlane/metadata/android --version-code 42 --strict
playship releases lint-notes --notes "en-US=Faster search"
```

For numbered changelogs, pass the version codes in build order. Check which sources were selected for each language, including any `default.txt` fallbacks and inline overrides. Inspect errors and warnings even when the MCP call succeeds. The report omits draft text, but command arguments can appear in shell history.

## Attach them

Inline, for one or two languages:

```bash
playship publish --aab app-release.aab --track production --rollout 0.1 \
    --notes "en-US=Archived groups now have their own tab." \
    --notes "de-DE=Archivierte Gruppen haben jetzt einen eigenen Tab." --dry-run
```

From files, which is better for several languages and keeps the notes in git:

```
notes/
  en-US.txt
  de-DE.txt
```

```bash
playship publish --aab app-release.aab --track production --notes-dir notes --dry-run
```

`--notes-dir` also reads fastlane's layout, `<language>/changelogs/<versionCode>.txt` with `default.txt` as the fallback, so it can point at `fastlane/metadata/android`, and the `whatsnew-<language>` files of the `r0adkll/upload-google-play` action. An inline `--notes` entry overrides a file for the same language.

The same flags work on `playship releases create` and `playship releases promote`. Promoting carries the source release's notes over unless new ones are given.

## Guardrails

- Show the user the final text, in every language, before it is attached to anything.
- Follow `playship-release-flow` for the release itself: dry run first, `--confirm` only with the user's agreement.
- Do not promise features, dates or fixes the build does not contain.
