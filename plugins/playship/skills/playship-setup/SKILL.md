---
name: playship-setup
description: Set up playship for a Google Play app - install the CLI, create and invite a service account, save credentials in the system keychain or behind a password manager, pick the default package, connect the MCP server, and wire it into CI. Use when playship is not installed, reports no credentials, the playship tools are missing, or the user is setting up Google Play publishing for the first time.
---

# Setting up playship

Work through the steps in order and stop at the first one that is already done. Several steps happen in Google's consoles and are the user's to do; guide them, do not try to do them.

## 1. Is it installed?

```bash
playship version
```

If the command is not found, the user installs it. On macOS with Homebrew:

```bash
brew install dtkachuk28/tap/playship
```

Otherwise the install script in the repository's README, a prebuilt binary for macOS, Linux or Windows from the [releases page](https://github.com/dtkachuk28/playship/releases/latest), or, with Go 1.26 or newer:

```bash
go install github.com/dtkachuk28/playship/cmd/playship@latest
```

Ask before installing anything on the user's machine.

## 2. Are there credentials?

```bash
playship auth status --validate
```

If this succeeds and shows the right package, setup is done. Skip to step 5.

## 3. Create and invite a service account (the user does this)

`playship` calls Google Play as a Google Cloud service account that has been invited to the Play Console account. Walk the user through it:

1. **Google Cloud Console**: pick or create a project, enable the "Google Play Android Developer API", create a service account (it needs no Cloud roles), and create a JSON key for it.
2. **Play Console**: Users and permissions, Invite new users, enter the service account's email, give it access to the app with the permissions the work needs, and send the invite.

Permissions to suggest, least first: view app information; release to testing tracks; release to production (only if they want production releases from the CLI); manage store presence (listings, screenshots, products and prices); edit and delete draft apps (only for products and prices in an app that was never published to production); reply to reviews.

The full walkthrough is in the repository's `docs/AUTHENTICATION.md`.

## 4. Save the credentials

Never read, print or copy the key file's contents. Only pass its path to `playship`.

```bash
# Own machine: copy the key into the system keychain (macOS Keychain, Windows Credential Manager,
# Linux Secret Service); the file is then no longer needed
playship auth login --service-account ~/Downloads/key.json --keychain --package com.example.app

# Any system: remember the file's path (keep it outside the repository, chmod 600)
playship auth login --service-account ~/keys/play.json --package com.example.app

# Password manager: run a command each time and read the key from its output
playship auth login --key-command "op read op://Private/play-key/key.json" --package com.example.app
```

Add `--policy no-production`, `--policy dry-run` or `--policy read-only` to make a profile that can do everything except change the production track, only rehearse changes, or only read, whatever flags a command is given. Suggest one of these for a profile meant for an assistant.

`login` checks that the key works and can read the app before saving anything. Use `--name` for more than one account or app, then `playship auth list` and `playship auth use --name <name>`.

Find the package name in the Android project: `applicationId` in `app/build.gradle(.kts)`. Once credentials work, `playship apps list` (v0.22.0 and later; MCP tool `apps_list`) shows the apps the account can reach, if the Google Play Developer Reporting API is enabled in the service account's project.

After a Keychain login, tell the user the key file is no longer needed and that deleting it is their call. Do not delete it.

## 5. Connect the MCP server (optional)

The MCP server gives the assistant structured tools. If this skill came from the playship plugin, the server is already registered and starts in its default mode. Otherwise:

```bash
claude mcp add playship -- playship mcp
```

| Mode | Started with | The assistant can |
| --- | --- | --- |
| Read only | `playship mcp --read-only` | Read |
| Default | `playship mcp` | Read, and dry-run changes |
| Apply | `playship mcp --allow-apply` | Also apply changes, when a call passes `apply: true` |

Do not switch the server to `--allow-apply` yourself. That is a decision for the user, to make when they intend to ship through the assistant.

## 6. CI (optional)

In CI there is no profile; pass credentials through the environment:

```yaml
env:
  PLAYSHIP_SERVICE_ACCOUNT_JSON: ${{ secrets.PLAY_SERVICE_ACCOUNT_JSON }}
  PLAYSHIP_PACKAGE: com.example.app
```

The secret holds the key file's content, raw or base64. Never write a key into a workflow file, a script or the repository. A full GitHub Actions example is in the repository's `docs/CI.md`.

## Check

```bash
playship auth status --validate
playship tracks list --output table
```

Both succeeding means the app is reachable. From here use `playship-release-flow` to ship, or `playship-metadata-sync` for the store listing.
