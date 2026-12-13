---
name: playship-access-management
description: See and change who has access to a Google Play developer account and its apps with playship - list users and their permissions, invite a person or service account, give or change access to one app, set an expiry, and remove access. Use when the user asks who can access the Play Console account or an app, wants to invite a teammate or a CI service account, audit permissions, limit someone to one app, or remove a former colleague.
---

# Who has access

`users` commands are about the whole developer account. `grants` commands are about one app, the selected package. Listing is safe. **Every change takes effect at once, with no dry run**, and decides who can change the app.

MCP tool: `users_list`, read only. Changes are CLI only.

## What has to be in place

- **The developer account ID**: the number after `developers/` in any Play Console address. Pass it with `--developer` or set `PLAYSHIP_DEVELOPER`. Ask the user for it; do not guess.
- **The calling account needs Admin** in Play Console to see or change users. Most service accounts set up for releasing do not have it, and should not. If the command is refused, say so; do not suggest granting Admin just to make it work.

## Read

```bash
playship users list --developer 1234567890123456789 --output table
playship users get --developer 1234567890123456789 --email dev@example.com
```

Each user has account-wide permissions, which apply to every app, and per-app grants. A user marked partial has access this account cannot see or manage, for example the account owner.

For an audit, report per user: the state of the invitation, account-wide permissions, grants per app, and the expiry if there is one. Point out Admin, access with no expiry for people outside the team, and service accounts with more than their job needs.

`playship users --help` and `playship grants --help` list every permission with Play Console's name for it.

## Change

Do none of these unless the user asked for exactly that change, for that person. Read the user's current access first and show what will be different.

```bash
# Invite to the account with no account-wide permission, then give access to one app
playship users create --developer 1234567890123456789 --email qa@example.com --confirm
playship grants create --developer 1234567890123456789 --email qa@example.com --permission CAN_MANAGE_TRACK_APKS --confirm

# Access that ends by itself
playship users create --developer 1234567890123456789 --email contractor@example.com --expires 2027-01-31T00:00:00Z --confirm

# Take away access to this app, or to everything
playship grants delete --developer 1234567890123456789 --email qa@example.com --confirm
playship users delete --developer 1234567890123456789 --email former@example.com --confirm
```

What to know before changing:

- **`--permission` on `users update` and `grants update` replaces the whole list.** Permissions that are not named are removed. Read the current list with `users get`, and pass every permission the user should have afterwards.
- **A grant for one app does not limit account-wide permissions.** Removing a grant leaves them in force for that app. To limit someone to one app, they must have no account-wide permission.
- **Admin includes every other permission**, and granting it also needs `--allow-admin`. Add that flag only when the user asked for Admin in so many words.
- Google sends the invitation by email. The person has no access until they accept; a service account needs no acceptance.
- `users delete` removes account-wide permissions and every per-app grant.

## Least privilege for a service account

Suggest the smallest set that does the job, per app and not account-wide where possible:

| The account is for | Permissions |
| --- | --- |
| Reading state, vitals and reviews | View app information, View app quality |
| Releasing to testing tracks | Add: Release to testing tracks |
| Releasing to production | Add: Release to production |
| Store listing and screenshots | Add: Manage store presence |
| Replying to reviews | Add: Reply to reviews |
| Looking up orders | Add: View financial data |
| Refunds, cancellations and other changes to a customer's purchase | Add: Manage orders and subscriptions |

Bulk reports are the exception: reading the reports bucket needs "View app information and download bulk reports" for the developer account, not for one app.

## Guardrails

- One request covers one person and one change. Never widen access beyond what was asked, and never grant Admin on your own judgement.
- Check the email address with the user, character by character, before inviting. An invitation to the wrong address gives a stranger access.
- Report the user's access before and after, from the command output.
- Never change the access of the account that is running the commands, or of the account owner, unless the user asked for that specifically.
- Tester lists for a track are not users; see `playship testers --help`.
