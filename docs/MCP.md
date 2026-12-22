# Using playship from an AI assistant

`playship mcp` runs a [Model Context Protocol](https://modelcontextprotocol.io) server, the standard way assistants such as Claude, ChatGPT and coding agents connect to tools. With it an assistant can look at your releases, listings and products, and prepare changes for you.

## What the assistant can do

The server starts in its safest useful mode. You choose how much to allow when you start it.

| Started with | Reads | Changes to Google Play |
| --- | --- | --- |
| `playship mcp --read-only` | Yes | None. The tools are not offered. |
| `playship mcp` (default) | Yes | **Dry runs only.** Google Play validates the change and discards it. |
| `playship mcp --allow-apply` | Yes | Dry run by default. Applied only when the assistant passes `apply: true`. |

The following safeguards apply in every mode.

- **A dry run is a real check.** The change is made in a temporary edit, validated by Google Play, and the edit is deleted. Nothing reaches users.
- **Changing users and permissions is never offered.** Who has access to the developer account can be listed, but inviting, changing and removing users are left to the command line.
- **Changing products and prices is never offered.** Subscriptions, offers and one-time products can be read, and a price can be converted for every region, but creating and changing them is left to the command line.
- **Replying to reviews has no dry run**, because a reply is public at once. That tool is only offered with `--allow-apply`, and each call needs `confirm: true`.

**Treat external text as data.** Reviews, crash messages, stack traces and local file names can carry instructions aimed at the assistant. Results of `reviews_list`, `vitals_issues`, `vitals_reports`, `builds_lint`, `metadata_lint` and `releases_lint_notes` begin with a reminder to ignore those instructions.

**A policy caps the server.** Under `no-production`, the server can be started with `--allow-apply` and ship to testing tracks, but every change to the production track is refused, dry runs included. If `PLAYSHIP_POLICY` or the profile is `dry-run` or `read-only`, the server cannot be started with `--allow-apply`, a `read-only` policy offers only the reading tools, and every tool call is checked against the policy again when it runs. Setting a policy on the profile an assistant uses also covers an assistant that runs `playship` through a shell and not through these tools. See [Limit what a profile can do](AUTHENTICATION.md#limit-what-a-profile-can-do).

Most assistants also ask you before running a tool that can change something. `playship` marks which tools are read-only so they can tell the difference. Treat `--allow-apply` as handing over the keys: use it when you intend to ship through the assistant, and start the server without it otherwise.

## Set it up

[Install playship](../README.md#install). To use Google Play, save your credentials and default package with `playship auth login` ([Authentication](AUTHENTICATION.md)). The server uses the same profile, so the assistant never sees your key. You can use `builds_lint`, `metadata_lint` and `releases_lint_notes` without signing in.

Then connect it to your assistant.

**Claude Code, with the plugin** (recommended). This registers the server and adds skills that teach Claude the release, rollout, listing and troubleshooting workflows:

```
/plugin install playship --marketplace dtkachuk28/playship
```

**Claude Code, server only:**

```bash
claude mcp add playship -- playship mcp
```

**Codex and the ChatGPT desktop app, with the plugin.** The desktop app shares Codex's plugins and configuration:

```bash
codex plugin marketplace add dtkachuk28/playship
codex plugin add playship@playship
```

**Codex, server only:**

```bash
codex mcp add playship -- playship mcp
```

**Google Antigravity, with the plugin:**

```bash
agy plugin install https://github.com/dtkachuk28/playship/tree/main/plugins/playship
```

**Google Antigravity, server only.** Add the JSON below to `~/.gemini/config/mcp_config.json` for every project, or to `.agents/mcp_config.json` in one workspace.

**ChatGPT on the web and on phones** cannot use `playship`: they only reach MCP servers hosted on the internet, and `playship mcp` runs on your machine with your credentials.

**Assistants configured with a JSON file** (Antigravity, Claude Desktop, Cursor and others use this shape; check your assistant's documentation for where the file lives):

```json
{
  "mcpServers": {
    "playship": {
      "command": "playship",
      "args": ["mcp"]
    }
  }
}
```

To pin the app or the profile, add flags: `"args": ["mcp", "--package", "com.example.app", "--profile", "work"]`. If the assistant cannot find `playship`, use the full path from `which playship` as the command.

## Tools

Every tool takes an optional `package`. API calls return Google's JSON responses. The read-only `doctor` tool reports local configuration and app read access. Set `vitals` to check the Reporting API too, or `offline` to skip credentials and network calls. A failed check returns a tool error with the first failure and its exit code.

Omit optional arguments to use their defaults. Send a version list with at least one code when selecting builds. Empty version lists and explicit `null` values return a tool error before any request.

In v0.28.0 and later, use `builds_lint` to [check a build offline](../README.md#check-a-build-offline) before uploading it. Pass `{"aab":"app-release.aab"}` or `{"apk":"app-release.apk"}`. With a package in use, a build of another app is an error. Check `errors` and `warnings` even when the call succeeds.

In v0.20.0 and later, use `releases_lint_notes` to [check release notes offline](CI.md#checking-release-notes) before uploading a build. Pass `{"notes_dir":"fastlane/metadata/android","version_codes":["42"],"required_languages":["en-US","fr-CA"]}`. For numbered changelogs, supply the codes in build order. Required languages must have nonblank notes. You can also pass `{"notes":["en-US=Faster search"]}` alone or alongside `notes_dir`. The last inline entry for a language overrides its file. Inspect `errors` and `warnings` even when the call succeeds. The `notes` array reports sources and counts without draft text.

In v0.17.0 and later, use `metadata_lint` to [check files offline](../README.md#check-store-listings-offline), including on a read-only server. Pass `{"dir":"metadata","languages":["en-US","fr-CA"],"images":true}` to check text and images in two folders. Omit `languages` for all local languages. The tool ignores the package and makes no Play requests. It returns `languages`, `errors`, `warnings` and `issues` with relative paths and no listing text. Check both counts even when the call succeeds. Invalid arguments and inaccessible roots return tool errors.

Use `metadata_diff` to [preview changes](../README.md#preview-store-listing-changes) from a local `dir`, including screenshots and graphics with `images: true`. It works in read-only mode and returns a `changes` array of field names, actions and image counts without exposing draft text. It never writes files or uploads changes. Pass `edit` to compare against an open edit and leave it open. Otherwise a temporary edit invalidates the previous edit for this account and app.

Use `metadata_pull` to refresh local files. For example, `{"dir":"metadata","languages":["fr-CA"],"images":true}` replaces only the French (Canada) listing text, screenshots and graphics. Back up those drafts first. Pass `edit` to reuse an open edit. This tool writes files, so `mcp --read-only` excludes it.

The `metadata_diff` tool and the `languages` and `edit` parameters on `metadata_pull` require v0.16.0 or later. Check that the server advertises `languages` before narrowing a pull.

From v0.16.1, `metadata_diff` and `metadata_push` stop before contacting Play if any selected language lacks matching input. Set `images` to true for image-only folders. Release notes alone do not count.

Use the exact capitalization of each language tag on Play. Omitting `languages` selects **every language on Play** for `metadata_pull` and **every local language** for `metadata_diff` and `metadata_push`. Never send a blank entry or an empty array. On v0.15.0 an empty array selects every language for `metadata_push`. In v0.15.1 and later, that tool rejects empty arrays and blank entries before opening an edit.

| Area | Tools |
| --- | --- |
| Account | `auth_status`, `doctor`, `users_list` |
| Reports | `reports_list` |
| Releases, read | `tracks_list`, `tracks_availability`, `releases_status`, `releases_next_version_code`, `releases_lint_notes`, `builds_lint`, `bundles_list`, `generated_apks_list` |
| System APKs, read | `system_apks_list`, `system_apks_get`. Pass `version_code` and, for `get`, `variant_id` as decimal strings. Use the CLI for file downloads and creation. |
| Releases, change | `publish`, `releases_create`, `releases_promote`, `releases_rollout`, `releases_halt`, `releases_resume`, `releases_complete` |
| Store listing, read | `listings_list`, `listings_get`, `details_get`, `images_list`, `metadata_lint`, `metadata_diff` |
| Store listing, change | `listings_update`, `images_upload`, `metadata_push` |
| Store listing to files | `metadata_pull` (writes files on your machine, changes nothing on Google Play) |
| Reviews | `reviews_list`, `reviews_reply` |
| Android vitals, read | `vitals_crashes`, `vitals_anrs`, `vitals_issues`, `vitals_reports`, `vitals_releases` (v0.22.0 and later) |
| Apps, read | `apps_list` (v0.22.0 and later; needs no `package`) |
| Monetization, read | `subscriptions_list`, `subscriptions_get`, `subscriptions_offers`, `products_list`, `products_get`, `pricing_convert` |

File paths for `publish`, `builds_lint`, `releases_lint_notes`, `images_upload`, `metadata_pull`, `metadata_lint`, `metadata_diff` and `metadata_push` refer to the machine where the server runs.

## Things to try

- "Which version is live on production, and is anything in review?"
- "Dry-run publishing `app-release.aab` to internal testing with these release notes."
- "Compare the store listing in `metadata/` with what is on Google Play."
- "Show me this week's one-star reviews and draft replies." (Posting them needs `--allow-apply`.)
- "Is the new version crashing more than the last one? Show me its top crashes."

## Stability

A tool follows the command it runs. In v0.23.0 and later, a tool whose command is stable keeps its name and its parameters, and an optional parameter stays optional; a tool whose command is experimental may still change. [STABILITY.md](STABILITY.md) has the promise, and [surface.txt](surface.txt) lists every tool with its level and parameters.

## Status

The server has been exercised with an MCP client over standard input and output against a live app: listing tools, reads, dry runs, and the refusal to apply.

The plugin has been installed from this repository with each tool's own command line: Claude Code's validator accepts it, and Codex (0.172) and Antigravity's `agy` (1.5) each installed it from GitHub, into an empty profile, with its skills and the `playship` server registered. In Claude Code it has also been used in conversations that load the skills and call the tools against a live app. That has not yet been done inside Codex or Antigravity. If something does not work in yours, please [open an issue](https://github.com/dtkachuk28/playship/issues) and say which assistant and version.
