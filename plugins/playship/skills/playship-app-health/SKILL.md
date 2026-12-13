---
name: playship-app-health
description: Read an Android app's health from Google Play with playship - crash and ANR rates, slow starts, slow rendering, battery and memory metrics, the crashes and ANRs grouped into issues, stack traces of single reports, and anomalies Google Play detected. Use when the user asks whether the app is crashing or freezing, what the top crashes are, for a stack trace, how startup or rendering performs, how a metric differs by country, device or Android version, or wants a CI job to fail when the crash rate is too high.
---

# Reading an app's health

These commands read Android vitals. They change nothing, so they need no `--dry-run` or `--confirm`. To judge one release during a rollout, `playship-rollout-management` has the short version; this skill covers the rest.

MCP tools: `vitals_crashes`, `vitals_anrs`, `vitals_issues`, `vitals_reports`, and in v0.22.0 and later `vitals_releases`. The other metrics are CLI only.

## What has to be in place

Vitals come from a second Google API. If every vitals command is refused while other commands work, one of these is missing; tell the user, and see `playship-troubleshooting`:

- the Google Play Developer Reporting API is enabled in the service account's Google Cloud project, and
- the account has "View app information and download bulk reports" for the app in Play Console.

## Rates over time

```bash
playship vitals crashes                       # last 7 days of data
playship vitals anrs --days 28
playship vitals slow-starts --filter 'startType = COLD'
playship vitals slow-rendering
playship vitals low-memory-kills
playship vitals wakelocks
playship vitals wakeups
playship vitals error-counts                  # absolute numbers of reports, not rates
```

Memory, in v0.22.0 and later. These are percentiles of a size, not rates, and Google does not document the unit: compare them with each other and over time, and do not present them as megabytes.

```bash
playship vitals memory                        # anonymous memory in RAM plus swap: P50, P90, P99
playship vitals bitmap-memory                 # memory taken by bitmaps
playship vitals memory --dimension appState   # also processName, deviceRamBucket
```

They have daily data only (no `--hourly`) and one user cohort, `OS_PUBLIC`.

To find the version codes to filter by, in v0.22.0 and later:

```bash
playship vitals releases                      # each track's serving releases and their version codes
```

It is one request and opens no edit, but it shows no drafts, rollout fractions or review state; `playship-rollout-management` covers those.

Break a number down, or narrow it:

```bash
playship vitals crashes --dimension versionCode --days 14 --output table
playship vitals crashes --dimension countryCode --from 2026-11-01 --to 2026-11-14
playship vitals anrs --dimension apiLevel --version-code 42
playship vitals crashes --version-code 42 --hourly --hours 12
```

Each command's `--help` lists its metrics, the ones shown by default, and its dimensions.

## How to read the numbers

- **Rates are fractions of users.** `0.0109` is 1.09%. Say percentages to the user.
- **Play Console's bad behaviour thresholds** are on the user-perceived rates: 1.09% for crashes and 0.47% for ANRs.
- **Empty is not zero.** Google Play leaves out rows with too few users, and daily data arrives a day or two late. If nothing comes back, say there is no data; do not report the app as healthy.
- **`distinctUsers` is the sample size.** A rate over a few hundred users is noisy; say so.
- **Compare like with like.** Play Console often shows a 28-day average; the commands show daily values and name each metric. Do not set a daily value against a 28-day one.
- Daily data is counted in Pacific time. Hourly data is in UTC and arrives sooner.
- If a result is unexpectedly empty, keep a user-perceived metric in the list: on a small app the plain rate alone has returned no rows where the same days with a user-perceived metric returned them.
- Some metrics exist only for games. Google reports that as a permission error; the hint under the error says what it really is.

## What is crashing

```bash
# Issues: one cause at one location, with report and user counts
playship vitals issues --type crash --days 7 --order-by "errorReportCount desc"
playship vitals issues --type anr --days 7 --user-perceived
playship vitals issues --version-code 42 --days 7 --sample

# The reports behind one issue; the stack trace is in reportText
playship vitals reports --issue-id <id> --days 7 --page-size 3

# What Google Play itself flagged as unusual
playship vitals anomalies
```

Without `--days`, `issues` and `reports` look at the last 24 hours only. Pass `--days` unless the user asked about today.

When reporting an issue, give its cause and location, how many reports and users it has, and which version codes it appears in. Quote the top frames of the stack trace; do not paste a whole trace unless asked.

## Failing a CI job on a bad number

```bash
playship vitals crashes --version-code 42 --paginate --fail-above 1.09%
playship vitals anrs --paginate --fail-above 0.47%
```

`--fail-above` checks the first metric on the newest day or hour returned. Include `--paginate` for compatibility with v0.15.0 and earlier so the check covers every page. A breach prints the data and exits with code 7. Missing data exits with code 1. Report a missing reading as an incomplete check.

## Guardrails

- Report numbers from the command output, with the window and the metric name. Do not round a rate to "fine" or "bad" without the figure.
- Do not query in a loop to wait for data. Daily data is a day or two behind; say when to look again.
- A health problem in production is handled in `playship-rollout-management` (halt the release) and fixed with a new build through `playship-release-flow`.
