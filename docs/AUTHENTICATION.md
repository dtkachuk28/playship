# Authentication

`playship` calls the Google Play Developer API as a Google Cloud service account that you have invited to your Play Console account. Setup takes about five minutes and follows Google's [getting started guide](https://developers.google.com/android-publisher/getting_started).

## 1. Create a service account

1. Open the [Google Cloud Console](https://console.cloud.google.com/) and create a project, or pick an existing one. It does not need to be linked to your Play Console account.
2. Enable the **Google Play Android Developer API** for that project: search for `androidpublisher.googleapis.com` under **APIs & Services** and click **Enable**.
3. Go to **IAM & Admin > Service Accounts** and create a service account. It needs no Google Cloud roles.
4. Open the service account, go to **Keys**, choose **Add key > Create new key > JSON**, and save the file somewhere private. Treat it like a password.

## 2. Invite the service account in Play Console

1. Open [Play Console](https://play.google.com/console) and go to **Users and permissions**.
2. Click **Invite new users** and enter the service account's email address (it ends in `.iam.gserviceaccount.com`).
3. Grant it access to the apps it should manage, with the permissions your workflow needs. Typical choices:
   - releasing to testing tracks and to production
   - managing store presence, for listings and screenshots
   - replying to reviews
4. Click **Invite user**.

Grant only what you use. A CI job that uploads to internal testing does not need production release rights.

## 3. Tell playship about the key

Save it as a profile:

```bash
playship auth login --service-account ~/keys/play.json --package com.example.app
```

This records the *path* to the key file and your default package in `~/.config/playship/config.json`. The key itself is not copied. `login` requests an access token to confirm the key works and, when `--package` is given, confirms the account can read that app.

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

## Other ways to supply credentials

Credentials are resolved in this order; the first one found wins.

| Source | Use it for |
| --- | --- |
| `--service-account <path>` | One-off commands |
| `PLAYSHIP_ACCESS_TOKEN` | A short-lived OAuth access token you obtained elsewhere |
| `PLAYSHIP_SERVICE_ACCOUNT_JSON` | CI secrets: the key file's content, as raw JSON or base64 |
| `PLAYSHIP_SERVICE_ACCOUNT` | A key file path set by the environment |
| Active profile | Day-to-day local use |
| Application Default Credentials | `GOOGLE_APPLICATION_CREDENTIALS`, `gcloud`, and keyless workload identity federation |

## Troubleshooting

**`403 PERMISSION_DENIED`** The service account is not invited in Play Console, has no access to this app, or lacks the permission for this action. New invitations can take a little while to take effect. Also confirm the Google Play Android Developer API is enabled in the service account's Cloud project.

**`404 NOT_FOUND` for the package** Check the package name. The app must already exist in Play Console and its first build must have been uploaded there; the API cannot create apps.

**`404` on an edit** The edit expired or was invalidated. Opening another edit, committing one, or changing the app in Play Console discards open edits.

**Something else** Run the command with `--debug` to see each HTTP request and status code. Credentials are never logged.
