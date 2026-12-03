# Security policy

`playship` handles credentials that can publish apps, so security reports are taken seriously.

## Reporting a vulnerability

Please do not open a public issue for security problems.

Report privately through GitHub: open the repository's **Security** tab and choose **Report a vulnerability**, or use [this link](https://github.com/dtkachuk28/Google-Play-Console-CLI/security/advisories/new).

Include what you found, how to reproduce it, and the version (`playship version`). You should get a response within a week. Once a fix is released, the report is disclosed and you are credited unless you prefer otherwise.

## Scope

Examples of what is in scope:

- Credentials, tokens or key material being logged, printed, or written somewhere unexpected
- A command changing Google Play without `--confirm`
- Requests being sent anywhere other than Google's APIs
- Problems in the release pipeline or published binaries

Vulnerabilities in Google Play or the Google Play Developer API itself should be reported to [Google](https://bughunters.google.com/).

## If a key leaks

If a service account key is exposed, delete that key in Google Cloud Console (**IAM & Admin > Service Accounts > Keys**) and create a new one. Removing it from git history is not enough.
