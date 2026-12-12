---
name: playship-reports
description: List and download Play Console's monthly bulk reports with playship - installs and uninstalls, ratings, crashes, store listing visitors and conversion, every review, subscriptions and cancellations, sales and earnings - and read the CSV files. Use when the user asks for install or uninstall numbers, downloads by country or device, store listing conversion, rating history, revenue or earnings reports, an export of all reviews, or wants Play Console data as files for analysis.
---

# Play Console's bulk reports

Play Console exports its statistics as CSV files, one per month and breakdown, into a private Cloud Storage bucket that belongs to the developer account. These commands list and download them. They only read.

MCP tool: `reports_list`. Downloading is CLI only.

## The bucket

Every command needs the bucket's name. It looks like `pubsite_prod_rev_01234567890987654321`. playship takes it from `--bucket`, then `PLAYSHIP_REPORTS_BUCKET`, then the active profile; `playship auth status` shows the profile's. Do not guess it. If none is set, ask the user to open Download reports in Play Console, pick any report and click "Copy Cloud Storage URI", then offer to save it in the profile so they never need to pass it again:

```bash
playship auth update --reports-bucket gs://pubsite_prod_rev_01234567890987654321
```

Access follows Play Console's permissions: "View app information and download bulk reports" for statistics and reviews, and "View financial data" for sales, earnings and subscription reports. A new permission takes time to reach the bucket: it has still been refused on the day of the grant and worked two days later. If access was granted today, say so and try again the next day; do not conclude the setup is wrong.

## List

```bash
playship reports list --type installs
playship reports list --type installs --month 2026-11 --output table
playship reports list --type earnings --paginate
playship reports list --prefix stats/ --max-results 50
```

Report types: installs, ratings, crashes, store-performance, reviews, subscriptions, cancellations, retained-installers, buyers, sales, earnings, invoices. `playship reports --help` describes each. Statistics are per app, for the selected package; sales, earnings and invoices are for the whole account.

An empty list is normal: a report exists only once there is something in it. A new app has install statistics long before it has anything else.

## Download

```bash
playship reports download --type installs --month 2026-11 --dir reports --utf8
playship reports download --object <full object name from the list> --dir reports --utf8
```

- **Always pass `--utf8` for CSV reports.** Play Console writes them as UTF-16, which most tools do not read; `--utf8` converts them on the way.
- Sales and earnings reports are zip files and are saved as they are.
- Download into a directory of its own and keep it out of version control. The files hold the app's business data. playship saves each file readable by the user only, creates a missing directory the same way and leaves an existing directory's permissions alone.
- If two reports have names the destination filesystem treats as identical, download each with `--object` into a separate directory.

## Read the files

A statistics report comes in several files for the same month. Installs, for example, has an overview and one file per breakdown: app version, country, device, language, Android version and carrier. Each has one row per day, or per day and breakdown value.

```bash
head -1 reports/*overview.csv        # the column names
```

- Read the header before computing anything. Columns differ between report types, and the names say whether a number is per day or a running total, and whether it counts devices, users or events.
- **Data arrives three to seven days late**, into the current month's file. The last days of the newest file are missing or incomplete; say which day the data ends on.
- The current month's file grows during the month. Download it again for fresh numbers.
- Sum daily columns over a period; never sum a running total.
- These files are what Play Console's Statistics page is built from, but its charts can use other metrics and time zones. If a figure differs from Play Console, name the column that was used.

## Guardrails

- Give figures with their column name, period and the day the data ends on.
- Do not publish or paste whole reports into chats, issues or commits. Summarise.
- For crash rates and stack traces use `playship-app-health`, which is a day or two behind, not a week. For this week's reviews use `playship-reviews`.
