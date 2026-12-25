# Authentication

`playship` calls the Google Play Developer API as a Google Cloud service account that you have invited to your Play Console account. Setup takes about five minutes and follows Google's [getting started guide](https://developers.google.com/android-publisher/getting_started).

## 1. Create a service account

1. Open the [Google Cloud Console](https://console.cloud.google.com/) and create a project, or pick an existing one. It does not need to be linked to your Play Console account.
2. Enable the **Google Play Android Developer API** for that project: search for `androidpublisher.googleapis.com` under **APIs & Services** and click **Enable**. To read Android vitals with `playship vitals`, also enable the **Google Play Developer Reporting API** (`playdeveloperreporting.googleapis.com`).
3. Go to **IAM & Admin > Service Accounts** and create a service account. It needs no Google Cloud roles.
4. Open the service account, go to **Keys**, choose **Add key > Create new key > JSON**, and save the file somewhere private. Treat it like a password.

## 2. Invite the service account in Play Console

1. Open [Play Console](https://play.google.com/console) and go to **Users and permissions**.
2. Click **Invite new users** and enter the service account's email address (it ends in `.iam.gserviceaccount.com`).
3. Grant it access to the apps it should manage, with the permissions your workflow needs. Typical choices:
   - releasing to testing tracks and to production
   - managing store presence, for listings, screenshots, products, subscriptions and prices
   - editing and deleting draft apps, for products, subscriptions and prices in an app that was never published to production
   - replying to reviews
   - viewing app information and downloading bulk reports, for Android vitals and `playship reports`
   - viewing financial data, for orders, purchases and the sales and earnings reports
4. Click **Invite user**.

Grant only what you use. A CI job that uploads to internal testing does not need production release rights.

Once one account with the Admin permission is set up, the same steps can be done from the command line: `playship users create` invites a user or service account, and `playship grants create` gives it access to one app with the permissions you name. See `playship users --help` for the permission names.

## 3. Tell playship about the key

Save it as a profile. There are three ways to keep the key; pick one.

**In the system keychain (recommended on your own machine).** The key is copied into the operating system's credential store, and the profile only records that it is there:

```bash
playship auth login --service-account ~/Downloads/key.json --keychain --package com.example.app
```

After this `playship` no longer needs the file, so you can delete it and the key is not left in plain text on disk. `playship auth logout` removes the keychain item again.

| System | Where the key goes | What it needs |
| --- | --- | --- |
| macOS | The login Keychain | Nothing |
| Windows | Credential Manager, as generic credentials named `playship:<profile>` | Nothing |
| Linux | The Secret Service: GNOME Keyring, KWallet and others | `secret-tool` (package `libsecret-tools` on Debian and Ubuntu, `libsecret` on Fedora and Arch) and a running keyring, which a desktop session has and a server or container usually does not |

The item is encrypted at rest and locked with your sign-in or keyring. Note that other programs running as your user can read it without a prompt, the same as most command-line tools' keychain items. A key too large for one item (Windows and macOS both limit their size) is split over several; `playship` puts it back together.

**As a file.** The profile records the file's path, and the file stays where it is:

```bash
playship auth login --service-account ~/keys/play.json --package com.example.app
```

Keep the file outside any repository and readable only by you (`chmod 600`).

**Through a password manager.** The profile records a command, which `playship` runs each time and reads the key from its output (raw JSON or base64):

```bash
playship auth login --key-command "op read op://Private/play-key/key.json" --package com.example.app
```

This works with tools such as 1Password's `op`, `pass`, `secret-tool` on Linux, or a Vault client. The command runs through your shell, so treat it like any other command in your configuration.

In every case the profile is saved in `~/.config/playship/config.json` and never contains the key. `login` requests an access token to confirm the key works and, when `--package` is given, confirms the account can read that app.

A profile can also keep the developer account's reports bucket, so `playship reports` needs no `--bucket`. Copy it from Play Console (Download reports, any report, "Copy Cloud Storage URI") and save it once, at login or later; `auth update` changes a profile's defaults without touching its key:

```bash
playship auth update --reports-bucket gs://pubsite_prod_rev_01234567890987654321
```

Check what is in use at any time:

```bash
playship auth status --validate
```

### Several apps or accounts

```bash
playship auth login --name client-a --service-account ./client-a.json --package com.clienta.app
playship auth list
playship auth use --name client-a
playship tracks list --profile client-a
```

Use `--name` to choose the profile to save or remove. `auth login` saves to the name `default` if you omit it. `auth logout` removes the current default profile. An explicit `--profile` that conflicts with the target stops the command. Use `auth logout --all` on its own to remove every profile.

Keep the old key available until a replacement succeeds. If saving a profile fails after a keychain update, playship tries to restore the previous key. If that recovery fails, the error says so. Run `playship auth status --profile NAME --validate` and check that `source` is `profile` and `storage` is `keychain` before relying on the stored key. Environment credentials can take precedence.

Avoid editing profiles in parallel. If playship detects a change to the config during a command, it stops the save. Run `playship auth list` to check the latest settings before retrying.

## Diagnose app access

In v0.15.0 and later, run `playship doctor` to find where setup fails. On older versions, use `playship auth status --validate`.

```bash
playship doctor --offline                  # check profile, policy and package locally
playship doctor --package com.example.app  # also load credentials and read the app
playship doctor --vitals                   # also check the Reporting API
```

The offline check skips key commands, the keychain and all network calls. If the default profile is missing, run `playship auth list` and select an existing profile with `playship auth use --name NAME`. A missing profile stops the check even when environment credentials are set.

The online checks use the normal credential sources. They read device tier configurations and, with `--vitals`, the crash rate metric set. Neither opens an edit or needs any crash data. A successful read leaves publishing permissions untested.

For CI, `playship doctor --output json` writes an `ok` boolean and a `checks` array to stdout even when a check fails. Each check has a `name`, a `status` (`ok`, `failed` or `skipped`) and a `detail`. A failed prerequisite stops dependent checks. The exit code reflects the first failure. The report includes the profile and package names, so review it before sharing.

## Limit what a profile can do

A profile can carry a policy that applies whatever flags a command is given:

```bash
playship auth login --name look --service-account key.json --package com.example.app --policy read-only
playship auth login --name rehearse --service-account key.json --package com.example.app --policy dry-run
playship auth login --name agent --service-account key.json --package com.example.app --policy no-production
```

- `read-only`: reading only.
- `dry-run`: reading, and rehearsing changes with `--dry-run`. Nothing can be applied.
- `no-production`: everything except changing the production track. Releasing, promoting, rolling out, halting or completing on production is refused, even as a dry run. Other changes that reach every user, such as the store listing, prices or app recovery, are allowed.
- `full`: everything, with `--confirm`. This is the default.

In v0.15.0 and later, replacing a profile with `auth login` preserves its policy unless you specify `--policy`. Supply `--package` and `--reports-bucket` again if the new credentials should use the same defaults. On older versions, also repeat the policy when rotating credentials.

`PLAYSHIP_POLICY` sets the same limit for a shell or a CI job. The stricter of the two applies, so neither can be used to loosen the other. `playship auth status` shows the policy in force, and a refused command exits with code 6 without sending anything.

Use it for the profile you hand to an AI agent, or for a terminal where you only mean to look. It guards against mistakes and over-eager automation; it is not a security boundary, because anything running as you can change the environment or the config file. For a hard limit, give the service account only the Play Console permissions it should have.

## Other ways to supply credentials

Credentials are resolved in this order; the first one found wins.

| Source | Use it for |
| --- | --- |
| `--service-account <path>` | One-off commands |
| `PLAYSHIP_ACCESS_TOKEN` | A short-lived OAuth access token you obtained elsewhere |
| `PLAYSHIP_SERVICE_ACCOUNT_JSON` | CI secrets: the key file's content, as raw JSON or base64 |
| `PLAYSHIP_SERVICE_ACCOUNT` | A key file path set by the environment |
| `PLAYSHIP_SERVICE_ACCOUNT_COMMAND` | A command that prints the key, for example a password manager CLI |
| Active profile | Day-to-day local use: a key file, the Keychain, or a key command |
| Application Default Credentials | `GOOGLE_APPLICATION_CREDENTIALS`, `gcloud`, and keyless workload identity federation |

## Troubleshooting

**`403 PERMISSION_DENIED`** The service account is not invited in Play Console, has no access to this app, or lacks the permission for this action. New invitations can take a little while to take effect. Also confirm the Google Play Android Developer API is enabled in the service account's Cloud project.

**`playship vitals` is refused, other commands work** Vitals use the Google Play Developer Reporting API. Enable it in the service account's Cloud project (the error message carries the link) and give the account "View app information and download bulk reports" for the app. Some metric sets are limited by Google: slow rendering is "only accessible to games".

**`404 NOT_FOUND` for the package** Check the package name. The app must already exist in Play Console and its first build must have been uploaded there; the API cannot create apps.

**`404` on an edit** The edit expired or was invalidated. Opening another edit, committing one, or changing the app in Play Console discards open edits.

**Something else** Run the command with `--debug` to see each HTTP request and status code. Credentials are never logged.
