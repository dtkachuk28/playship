package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"math/big"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/dtkachuk28/playship/internal/output"
	"github.com/dtkachuk28/playship/internal/play"
)

// thresholdError marks a vitals metric above its --fail-above limit (exit
// code 7).
type thresholdError struct{ msg string }

func (e *thresholdError) Error() string { return e.msg }

func newVitalsCmd(a *app) *cobra.Command {
	cmd := group("vitals", "Read Android vitals: crash and ANR rates, memory, error clusters",
		`Read Android vitals from the Google Play Developer Reporting API: crash
and ANR rates, startup and rendering performance, battery behaviour,
memory use, and the crashes and ANRs Google Play has grouped into issues.

These commands only read. They use a second Google API, so two things have
to be in place beyond the usual setup:

  - the Google Play Developer Reporting API is enabled in the Google Cloud
    project the service account belongs to, and
  - the account has "View app information and download bulk reports" for
    the app in Play Console.

What to know about the numbers:

  - Rates are fractions of users, exactly as Google sends them: 0.0109 is
    1.09%. Each command names the metrics it asks for; Play Console shows
    different ones on different pages (often a 28-day average), so compare
    like with like. The memory and bitmap-memory commands report
    percentiles of a size instead.
  - Daily data is counted in Pacific time (America/Los_Angeles) and arrives
    a day or two late. Each command reads how fresh the data is and ends
    its window there.
  - Google Play leaves out rows with too few users, so a small app or a
    release at a low rollout fraction may return nothing.
  - Which metrics are asked for can change whether there is an answer. On
    one small app, a query for the plain crash rate alone returned no rows
    while the same days with a user-perceived metric returned them. If a
    result is unexpectedly empty, keep a user-perceived metric in the list.

API reference: https://developers.google.com/play/developer/reporting/reference/rest`)
	for _, m := range vitalsMetrics {
		cmd.AddCommand(newVitalsMetricCmd(a, m))
	}
	cmd.AddCommand(newVitalsIssuesCmd(a), newVitalsReportsCmd(a), newVitalsAnomaliesCmd(a), newVitalsReleasesCmd(a))
	return cmd
}

// vitalsMetric is one metric-set command.
type vitalsMetric struct {
	use, short, about string
	set               play.MetricSet
}

var vitalsMetrics = []vitalsMetric{
	{use: "crashes", short: "Show the crash rate over time", set: play.CrashRate,
		about: `The crash rate is the share of users, in each day or hour, who had at least
one crash. The user-perceived rate counts only crashes while the app was in
use (showing an activity or running a foreground service). Play Console's
bad behaviour threshold is on the user-perceived rate: 1.09% overall.`},
	{use: "anrs", short: "Show the ANR rate over time", set: play.AnrRate,
		about: `The ANR rate is the share of users, in each day or hour, who had at least
one "Application Not Responding" error. The user-perceived rate counts only
the kind users notice, which Google currently defines as "Input
dispatching" ANRs. Play Console's bad behaviour threshold is on the
user-perceived rate: 0.47% overall.`},
	{use: "slow-starts", short: "Show the slow start rate over time", set: play.SlowStartRate,
		about: `The slow start rate is the share of users who had a slow start. Google
requires the startType dimension (HOT, WARM or COLD), so it is always
included; add --filter 'startType = COLD' to keep one kind.`},
	{use: "slow-rendering", short: "Show the slow rendering rate over time", set: play.SlowRenderingRate,
		about: `The slow rendering rate is the share of users who had a slow session: one
in which more than a quarter of the frames missed 20, or 30, frames per
second. Google Play only has this metric for games, and refuses the query
for other apps.`},
	{use: "wakeups", short: "Show the excessive wakeup rate over time", set: play.ExcessiveWakeupRate,
		about: `The excessive wakeup rate is the share of users who had more than 10
wakeups per hour from the app's alarms (AlarmManager).`},
	{use: "wakelocks", short: "Show the stuck background wake lock rate over time", set: play.StuckWakelockRate,
		about: `The stuck wake lock rate is the share of users who had a wake lock held in
the background for longer than 1 hour.`},
	{use: "low-memory-kills", short: "Show the low-memory kill rate over time", set: play.LmkRate,
		about: `The low-memory kill rate is the share of users who had the app killed by
the system for lack of memory at least once while they were using it.`},
	{use: "memory", short: "Show how much memory the app uses over time", set: play.AnonRssAndSwapMemoryUsage,
		about: `Percentiles of the app's anonymous memory in RAM plus swap ("anon RSS and
swap"): the memory its processes allocated themselves, such as their
heaps, as opposed to files they mapped. P50 is the typical user and P99
the heaviest one in a hundred.

These are sizes, not rates, and Google's reference does not name their
unit; compare them with each other and over time. The data is daily only,
and OS_PUBLIC is the only user cohort. Besides the usual dimensions, this
metric can be broken down by processName and by appState (for example
FOREGROUND), and by device hardware such as deviceRamBucket.`},
	{use: "bitmap-memory", short: "Show how much memory the app's bitmaps use over time", set: play.BitmapMemoryUsage,
		about: `Percentiles of the memory the app's bitmaps take. P50 is the typical user
and P99 the heaviest one in a hundred.

These are sizes, not rates, and Google's reference does not name their
unit; compare them with each other and over time. The data is daily only,
and OS_PUBLIC is the only user cohort. Besides the usual dimensions, this
metric can be broken down by processName and by appState (for example
FOREGROUND), and by device hardware such as deviceRamBucket.`},
	{use: "error-counts", short: "Count error reports over time", set: play.ErrorCount,
		about: `Counts the error reports Google Play received, and the users they came
from. These are absolute numbers, not rates. Google requires the reportType
dimension (CRASH, APPLICATION_NOT_RESPONDING or NON_FATAL), so it is always
included.`},
}

func newVitalsMetricCmd(a *app, m vitalsMetric) *cobra.Command {
	var (
		days, hours        int
		from, to           string
		hourly             bool
		metrics            []string
		dimensions         []string
		versionCodes       []string
		filter, userCohort string
		failAbove          string
		pageSize           int
		pageToken          string
		paginate           bool
	)
	long := m.about + "\n\nMetrics shown by default: " + strings.Join(m.set.Default, ", ") +
		".\nAll metrics: " + strings.Join(m.set.Metrics, ", ") + `.

Without date flags the window is the last 7 days of data, ending at the
newest day Google Play has. --from and --to are inclusive dates in Pacific
time; a --to later than the newest data is moved back to it.`
	if m.set.Hourly != nil {
		long += `

--hourly reads hourly data in UTC, which arrives sooner than daily data
and is what to watch during a rollout. The 7-day and 28-day averages do
not exist hourly.`
	}
	long += `

--fail-above reads every page and checks the first metric on the newest
day or hour returned. It cannot be combined with --page-token. Give the
limit as the metric's own value (0.0109) or a percentage (1.09%). If any
row exceeds the limit, the command prints the data and exits with code 7.
If no breach is found but any row for that period lacks a reading, or
there is no data, the command exits with code 1.`

	cmd := &cobra.Command{
		Use:   m.use,
		Short: m.short,
		Long:  long,
		Example: "  playship vitals " + m.use + "\n" +
			"  playship vitals " + m.use + " --version-code 42 --dimension versionCode\n" +
			"  playship vitals " + m.use + " --from 2026-11-01 --to 2026-11-14 --dimension countryCode",
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			fl := cmd.Flags()
			window := play.Window{Hourly: hourly, Points: days, From: from, To: to}
			switch {
			case hourly && (fl.Changed("days") || from != "" || to != ""):
				return usagef("--hourly takes --hours, not --days, --from or --to")
			case !hourly && fl.Changed("hours"):
				return usagef("--hours needs --hourly")
			case from != "" && fl.Changed("days"):
				return usagef("--days counts back from the end of the window, so it cannot be combined with --from")
			case hourly:
				window.Points = hours
			}
			for flag, value := range map[string]string{"from": from, "to": to} {
				if _, err := time.Parse("2006-01-02", value); value != "" && err != nil {
					return usagef("--%s %q is not a date; want YYYY-MM-DD", flag, value)
				}
			}
			if window.Points < 1 {
				return usagef("the window must cover at least 1 %s", map[bool]string{false: "day", true: "hour"}[hourly])
			}
			if fl.Changed("page-size") && pageSize < 1 {
				return usagef("--page-size must be at least 1")
			}
			if paginate && pageToken != "" {
				return usagef("--paginate starts from the first page, so it cannot be combined with --page-token")
			}
			limit, err := parseLimit(cmd, "fail-above", failAbove)
			if err != nil {
				return err
			}
			if limit != nil && fl.Changed("page-token") {
				return usagef("--fail-above checks every page, so it cannot be combined with --page-token")
			}
			versions, err := play.VersionClause(splitList(versionCodes))
			if err != nil {
				return usagef("--version-code: %v", err)
			}

			query := play.MetricsQuery{
				Metrics:    metrics,
				Dimensions: withRequired(dimensions, m.set.Required),
				Filter:     play.Filter(versions, filter),
				UserCohort: userCohort,
				PageSize:   pageSize,
				PageToken:  pageToken,
			}
			if len(query.Metrics) == 0 {
				query.Metrics = m.set.Default
				if hourly {
					query.Metrics = m.set.Hourly
				}
			}

			pkg, err := a.packageName()
			if err != nil {
				return err
			}
			c, err := a.reportingAPI(cmd.Context())
			if err != nil {
				return err
			}

			// The API rejects a query with no timeline, and one that ends
			// after the newest data. Ask how fresh the data is first.
			period, unit := play.PeriodDaily, "Daily"
			if hourly {
				period, unit = play.PeriodHourly, "Hourly"
			}
			resource := play.ReportingAppPath(pkg, m.set.Resource)
			info, err := c.Do(cmd.Context(), http.MethodGet, resource, nil, nil)
			if err != nil {
				return err
			}
			freshness, ok, err := play.Freshness(info, period)
			if err != nil {
				return err
			}
			if !ok {
				return fmt.Errorf("Google Play reports no %s data for this metric yet", strings.ToLower(unit))
			}
			spec, clamped, err := window.Timeline(freshness)
			if err != nil {
				return usagef("%v", err)
			}
			query.TimelineSpec = spec
			if clamped {
				a.notef("--to %s is later than the newest data, so the window ends there instead.", to)
			}
			a.notef("%s data from %s up to, not including, %s (%s).", unit, spec.StartTime, spec.EndTime, spec.StartTime.TimeZone.ID)

			raw, err := queryMetrics(cmd.Context(), c, resource+":query", query, paginate, limit != nil)
			if err != nil {
				return err
			}
			rows, err := play.DecodeMetricsRows(raw)
			if err != nil {
				return err
			}
			if limit != nil {
				for _, row := range rows {
					if !row.StartTime.HasPeriod() {
						return fmt.Errorf("a row has no valid startTime, so the newest period cannot be checked")
					}
				}
			}
			if err := a.print(raw, func(play.Object) *output.TableData {
				return metricsTable(rows, query.Dimensions, query.Metrics)
			}); err != nil {
				return err
			}
			if len(rows) == 0 {
				a.notef("No rows. Google Play leaves out data with too few users, and a new release needs a day or two to appear.")
			}
			if limit != nil {
				return checkLimit(rows, query.Metrics[0], limit, failAbove)
			}
			return nil
		},
	}
	fl := cmd.Flags()
	fl.IntVar(&days, "days", 7, "days of data to read, ending at --to or at the newest data")
	fl.StringVar(&from, "from", "", "first day of the window, YYYY-MM-DD (Pacific time)")
	fl.StringVar(&to, "to", "", "last day of the window, YYYY-MM-DD (default: the newest day with data)")
	if m.set.Hourly != nil {
		fl.BoolVar(&hourly, "hourly", false, "read hourly data in UTC instead of daily data")
		fl.IntVar(&hours, "hours", 24, "with --hourly, hours of data to read, ending at the newest data")
	}
	fl.StringSliceVar(&metrics, "metric", nil, "metric to read (repeatable or comma-separated; default: see above)")
	fl.StringSliceVar(&dimensions, "dimension", nil, "break the numbers down by a dimension, e.g. versionCode, countryCode, apiLevel, deviceModel (repeatable)")
	fl.StringArrayVar(&versionCodes, "version-code", nil, "only count these version codes (repeatable or comma-separated)")
	fl.StringVar(&filter, "filter", "", "extra filter on dimensions, e.g. 'countryCode = US OR countryCode = CA'")
	fl.StringVar(&userCohort, "user-cohort", "", "whose data to read: OS_PUBLIC (default), APP_TESTERS or OS_BETA")
	fl.StringVar(&failAbove, "fail-above", "", "read all pages and exit with code 7 if the first metric exceeds this on the newest day or hour, e.g. 1.09% or 0.0109")
	fl.IntVar(&pageSize, "page-size", 0, "rows per page (API default: 1000, maximum 10000)")
	fl.StringVar(&pageToken, "page-token", "", "page token from a previous response's nextPageToken")
	fl.BoolVar(&paginate, "paginate", false, "fetch all pages and merge them")
	return cmd
}

// withRequired puts a metric set's mandatory dimensions first, once.
func withRequired(dimensions, required []string) []string {
	out := append([]string{}, required...)
	for _, d := range dimensions {
		if !contains(out, d) {
			out = append(out, d)
		}
	}
	return out
}

// queryMetrics runs a metric query. One page is returned exactly as the
// API sent it; merged pages keep each row's JSON unmodified.
func queryMetrics(ctx context.Context, c *play.Client, path string, query play.MetricsQuery, paginate, checkLimit bool) (json.RawMessage, error) {
	if !paginate && !checkLimit {
		return c.Do(ctx, http.MethodPost, path, nil, query)
	}
	rows, single, err := queryMetricRows[json.RawMessage](ctx, c, path, query)
	if err != nil {
		return nil, err
	}
	if !paginate && single != nil {
		return single, nil
	}
	return json.Marshal(map[string]any{"rows": rows})
}

func queryMetricRows[T any](ctx context.Context, c *play.Client, path string, query play.MetricsQuery) ([]T, json.RawMessage, error) {
	return collectPages[T]("rows", "pageToken", query.PageToken, func(token string) (json.RawMessage, error) {
		query.PageToken = token
		return c.Do(ctx, http.MethodPost, path, nil, query)
	})
}

// metricsTable shows one line per row, oldest first, with Google's own
// names for dimensions and metrics as the column headers and its values
// untouched.
func metricsTable(rows []play.MetricsRow, dimensions, metrics []string) *output.TableData {
	t := &output.TableData{Headers: []string{"START"}}
	t.Headers = append(t.Headers, dimensions...)
	t.Headers = append(t.Headers, metrics...)
	sorted := append([]play.MetricsRow{}, rows...)
	sort.SliceStable(sorted, func(i, j int) bool {
		return sorted[i].StartTime.String() < sorted[j].StartTime.String()
	})
	for _, r := range sorted {
		line := []string{r.StartTime.String()}
		for _, d := range dimensions {
			line = append(line, r.Dimension(d))
		}
		for _, m := range metrics {
			v, _ := r.Metric(m)
			line = append(line, v)
		}
		t.Rows = append(t.Rows, line)
	}
	return t
}

// Compare Google's decimal values exactly. In float64, 0.47 / 100 is
// slightly less than 0.0047 and would trigger a halt at the limit.
func metricNumber(s string) (*big.Rat, bool) {
	// Keep the accepted numeric syntax and range (no fractions like 1/2).
	// Rat rejects NaN and infinities and parses the original decimal.
	if _, err := strconv.ParseFloat(s, 64); err != nil {
		return nil, false
	}
	return new(big.Rat).SetString(s)
}

// parseLimit reads a limit flag in the metric's own unit or as a percentage.
// An explicit empty value must not disable a check.
func parseLimit(cmd *cobra.Command, flag, s string) (*big.Rat, error) {
	if !cmd.Flags().Changed(flag) {
		return nil, nil
	}
	number, percent := strings.CutSuffix(strings.TrimSpace(s), "%")
	limit, ok := metricNumber(strings.TrimSpace(number))
	if !ok || limit.Sign() < 0 {
		return nil, usagef("--%s %q is invalid. Give a nonnegative number such as 0.0109 or a percentage such as 1.09%%", flag, s)
	}
	if percent {
		limit.Quo(limit, big.NewRat(100, 1))
	}
	return limit, nil
}

// checkLimit compares the newest rows' value of metric with the limit.
func checkLimit(rows []play.MetricsRow, metric string, limit *big.Rat, asGiven string) error {
	var newest string
	for _, r := range rows {
		newest = max(newest, r.StartTime.String())
	}
	if newest == "" {
		return fmt.Errorf("Google Play returned no %s for this window, so the limit of %s could not be checked", metric, asGiven)
	}
	// A missing reading for one dimension prevents a pass, but should
	// never hide a confirmed breach for another dimension.
	var incomplete error
	var over []string
	for _, r := range rows {
		if r.StartTime.String() != newest {
			continue
		}
		raw, ok := r.Metric(metric)
		if !ok {
			incomplete = fmt.Errorf("a row for %s has no %s, so the limit of %s could not be checked", newest, metric, asGiven)
			continue
		}
		value, ok := metricNumber(raw)
		if !ok {
			incomplete = fmt.Errorf("Google Play sent %s = %q, which is not a finite number", metric, raw)
			continue
		}
		if value.Cmp(limit) > 0 {
			where := ""
			for _, d := range r.Dimensions {
				where += fmt.Sprintf(", %s %s", d.Dimension, r.Dimension(d.Dimension))
			}
			over = append(over, raw+where)
		}
	}
	if len(over) > 0 {
		return &thresholdError{msg: fmt.Sprintf("%s for %s is above the limit of %s: %s", metric, newest, asGiven, strings.Join(over, "; "))}
	}
	return incomplete
}

// errorSearchFlags are the flags shared by the issue and report searches.
type errorSearchFlags struct {
	kind         string
	versionCodes []string
	perceived    bool
	filter       string
	days         int
	page         pageFlags
}

func (f *errorSearchFlags) register(cmd *cobra.Command) {
	fl := cmd.Flags()
	fl.StringVar(&f.kind, "type", "", "only this kind of error: crash, anr or non-fatal")
	fl.StringArrayVar(&f.versionCodes, "version-code", nil, "only errors in these version codes (repeatable or comma-separated)")
	fl.BoolVar(&f.perceived, "user-perceived", false, "only errors the user is likely to have noticed")
	fl.StringVar(&f.filter, "filter", "", "extra filter, e.g. 'apiLevel = 34' or 'deviceBrand = \"Google\"'")
	fl.IntVar(&f.days, "days", 0, "look back this many days (default: Google's own default, the last 24 hours)")
	f.page.register(cmd)
}

// query builds the search's query parameters. extra holds further filter
// clauses.
func (f *errorSearchFlags) query(cmd *cobra.Command, now time.Time, extra ...string) (url.Values, error) {
	if err := f.page.check(cmd); err != nil {
		return nil, err
	}
	var kind string
	switch strings.ToLower(f.kind) {
	case "":
	case "crash":
		kind = "errorIssueType = CRASH"
	case "anr":
		kind = "errorIssueType = ANR"
	case "non-fatal", "nonfatal", "non_fatal":
		kind = "errorIssueType = NON_FATAL"
	default:
		return nil, usagef("unknown --type %q (want crash, anr or non-fatal)", f.kind)
	}
	perceived := ""
	if f.perceived {
		perceived = "isUserPerceived"
	}
	versions, err := play.VersionClause(splitList(f.versionCodes))
	if err != nil {
		return nil, usagef("--version-code: %v", err)
	}
	query := url.Values{}
	clauses := append([]string{versions, kind, perceived}, extra...)
	if filter := play.Filter(append(clauses, f.filter)...); filter != "" {
		query.Set("filter", filter)
	}
	if cmd.Flags().Changed("days") {
		if f.days < 1 {
			return nil, usagef("--days must be at least 1")
		}
		// The interval must be aligned to the hour, in UTC.
		end := now.UTC().Truncate(time.Hour)
		setIntervalTime(query, "interval.startTime", end.AddDate(0, 0, -f.days))
		setIntervalTime(query, "interval.endTime", end)
	}
	return query, nil
}

func setIntervalTime(query url.Values, prefix string, t time.Time) {
	query.Set(prefix+".year", strconv.Itoa(t.Year()))
	query.Set(prefix+".month", strconv.Itoa(int(t.Month())))
	query.Set(prefix+".day", strconv.Itoa(t.Day()))
	query.Set(prefix+".hours", strconv.Itoa(t.Hour()))
}

func (a *app) now() time.Time {
	if a.Now != nil {
		return a.Now()
	}
	return time.Now()
}

func newVitalsIssuesCmd(a *app) *cobra.Command {
	var f errorSearchFlags
	var orderBy string
	var sample bool
	cmd := &cobra.Command{
		Use:   "issues",
		Short: "List crashes and ANRs grouped into issues",
		Long: `List the issues Google Play has grouped error reports into: each issue is
one cause (an exception type or ANR kind) at one location, with how many
reports and users it has in the window and the version codes it was seen
in. This is the list behind "Crashes and ANRs" in Play Console.

Without --days Google looks at the last 24 hours. Counts only include
reports that match the filters.`,
		Example: `  playship vitals issues --type crash --days 7 --order-by "errorReportCount desc"
  playship vitals issues --version-code 42 --user-perceived
  playship vitals issues --days 28 --paginate`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			query, err := f.query(cmd, a.now())
			if err != nil {
				return err
			}
			if orderBy != "" {
				query.Set("orderBy", orderBy)
			}
			if sample {
				query.Set("sampleErrorReportLimit", "1")
			}
			pkg, err := a.packageName()
			if err != nil {
				return err
			}
			c, err := a.reportingAPI(cmd.Context())
			if err != nil {
				return err
			}
			raw, err := f.page.listQuery(cmd.Context(), c, play.ReportingAppPath(pkg, "errorIssues:search"), "errorIssues", query)
			if err != nil {
				return err
			}
			return a.print(raw, issuesTable)
		},
	}
	f.register(cmd)
	cmd.Flags().StringVar(&orderBy, "order-by", "", `sort order: "errorReportCount desc" or "distinctUsers desc" (or asc)`)
	cmd.Flags().BoolVar(&sample, "sample", false, "include the name of one sample report per issue; read it with vitals reports --report-id")
	return cmd
}

func issuesTable(obj play.Object) *output.TableData {
	t := &output.TableData{Headers: []string{"ISSUE", "TYPE", "REPORTS", "USERS", "VERSIONS", "LAST SEEN", "CAUSE", "LOCATION"}}
	for _, issue := range play.Objects(obj, "errorIssues") {
		t.Rows = append(t.Rows, []string{
			lastSegment(play.String(issue, "name")),
			play.String(issue, "type"),
			play.String(issue, "errorReportCount"),
			play.String(issue, "distinctUsers"),
			versionRange(issue),
			play.String(issue, "lastErrorReportTime"),
			play.String(issue, "cause"),
			play.String(issue, "location"),
		})
	}
	return t
}

// lastSegment returns the part of a resource name after the last slash.
func lastSegment(name string) string {
	return name[strings.LastIndex(name, "/")+1:]
}

func versionRange(issue play.Object) string {
	first, last := nestedString(issue, "firstAppVersion", "versionCode"), nestedString(issue, "lastAppVersion", "versionCode")
	if first == last || last == "" {
		return first
	}
	return first + "-" + last
}

func nestedString(obj play.Object, field, inner string) string {
	child, _ := obj[field].(play.Object)
	return play.String(child, inner)
}

func newVitalsReportsCmd(a *app) *cobra.Command {
	var f errorSearchFlags
	var issueID, reportID string
	cmd := &cobra.Command{
		Use:   "reports",
		Short: "List individual error reports, with stack traces",
		Long: `List the error reports Google Play received: one report is one crash, ANR
or non-fatal error on one device, with the stack trace in reportText, the
device, the Android version and the version code.

Without --days Google looks at the last 24 hours. Use --issue-id with an
ID from ` + "`playship vitals issues`" + ` to read the reports behind one issue.`,
		Example: `  playship vitals reports --issue-id 4c5d6e7f --days 7
  playship vitals reports --type crash --version-code 42 --page-size 5`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			var extra []string
			for flag, id := range map[string]string{"issue-id": issueID, "report-id": reportID} {
				if strings.ContainsAny(id, " \t\"'()=") {
					return usagef("--%s %q is not an ID", flag, id)
				}
			}
			if issueID != "" {
				extra = append(extra, "errorIssueId = "+issueID)
			}
			if reportID != "" {
				extra = append(extra, "errorReportId = "+reportID)
			}
			query, err := f.query(cmd, a.now(), extra...)
			if err != nil {
				return err
			}
			pkg, err := a.packageName()
			if err != nil {
				return err
			}
			c, err := a.reportingAPI(cmd.Context())
			if err != nil {
				return err
			}
			raw, err := f.page.listQuery(cmd.Context(), c, play.ReportingAppPath(pkg, "errorReports:search"), "errorReports", query)
			if err != nil {
				return err
			}
			return a.print(raw, reportsTable)
		},
	}
	f.register(cmd)
	cmd.Flags().StringVar(&issueID, "issue-id", "", "only reports of this issue")
	cmd.Flags().StringVar(&reportID, "report-id", "", "only the report with this ID")
	return cmd
}

func reportsTable(obj play.Object) *output.TableData {
	t := &output.TableData{Headers: []string{"REPORT", "TYPE", "ISSUE", "TIME", "VERSION", "API", "DEVICE", "FIRST LINE"}}
	for _, r := range play.Objects(obj, "errorReports") {
		device, _ := r["deviceModel"].(play.Object)
		firstLine, _, _ := strings.Cut(strings.TrimSpace(play.String(r, "reportText")), "\n")
		t.Rows = append(t.Rows, []string{
			lastSegment(play.String(r, "name")),
			play.String(r, "type"),
			lastSegment(play.String(r, "issue")),
			play.String(r, "eventTime"),
			nestedString(r, "appVersion", "versionCode"),
			nestedString(r, "osVersion", "apiLevel"),
			play.String(device, "marketingName"),
			firstLine,
		})
	}
	return t
}

func newVitalsAnomaliesCmd(a *app) *cobra.Command {
	var filter string
	var page pageFlags
	cmd := &cobra.Command{
		Use:   "anomalies",
		Short: "List anomalies Google Play detected in the app's vitals",
		Long: `List anomalies: metrics that Google Play found to be unusually high for
some version, device or Android release, compared with the app's history.

--filter takes Google's activeBetween function to pick a time range.`,
		Example: `  playship vitals anomalies
  playship vitals anomalies --filter 'activeBetween("2026-11-01T00:00:00Z", UNBOUNDED)'`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := page.check(cmd); err != nil {
				return err
			}
			query := url.Values{}
			if filter != "" {
				query.Set("filter", filter)
			}
			pkg, err := a.packageName()
			if err != nil {
				return err
			}
			c, err := a.reportingAPI(cmd.Context())
			if err != nil {
				return err
			}
			raw, err := page.listQuery(cmd.Context(), c, play.ReportingAppPath(pkg, "anomalies"), "anomalies", query)
			if err != nil {
				return err
			}
			return a.print(raw, anomaliesTable)
		},
	}
	page.register(cmd)
	cmd.Flags().StringVar(&filter, "filter", "", `filter, e.g. 'activeBetween("2026-11-01T00:00:00Z", UNBOUNDED)'`)
	return cmd
}

func newVitalsReleasesCmd(a *app) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "releases",
		Short: "Show each track's active releases and their version codes",
		Long: `Show the tracks of the app with the releases each is serving and the
version codes in them, as the Reporting API groups them for filtering
vitals. Use it to find the version codes to pass to --version-code.

This is one request to the Reporting API. It opens no edit and does not
count against the small quota for listing releases, but it shows only
what is being served: no drafts, no rollout fraction and no review state.
For those, use ` + "`playship tracks list`" + ` and ` + "`playship releases status`" + `.`,
		Example: `  playship vitals releases
  playship vitals releases -o table`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			pkg, err := a.packageName()
			if err != nil {
				return err
			}
			c, err := a.reportingAPI(cmd.Context())
			if err != nil {
				return err
			}
			path := play.ReportingPrefix + "/apps/" + url.PathEscape(pkg) + ":fetchReleaseFilterOptions"
			raw, err := c.Do(cmd.Context(), http.MethodGet, path, nil, nil)
			if err != nil {
				return err
			}
			return a.print(nonEmpty(raw), releaseFiltersTable)
		},
	}
	return cmd
}

// releaseFiltersTable shows one line per serving release, and one for a
// track that serves none.
func releaseFiltersTable(obj play.Object) *output.TableData {
	t := &output.TableData{Headers: []string{"TRACK", "TYPE", "RELEASE", "VERSION CODES"}}
	for _, track := range play.Objects(obj, "tracks") {
		name, kind := play.String(track, "displayName"), play.String(track, "type")
		releases := play.Objects(track, "servingReleases")
		if len(releases) == 0 {
			t.Rows = append(t.Rows, []string{name, kind, "", ""})
		}
		for _, r := range releases {
			var codes []string
			if list, ok := r["versionCodes"].([]any); ok {
				for _, v := range list {
					codes = append(codes, output.Cell(v))
				}
			}
			t.Rows = append(t.Rows, []string{name, kind, play.String(r, "displayName"), strings.Join(codes, ",")})
		}
	}
	return t
}

func anomaliesTable(obj play.Object) *output.TableData {
	t := &output.TableData{Headers: []string{"ANOMALY", "METRIC SET", "METRIC", "VALUE", "DIMENSIONS"}}
	for _, an := range play.Objects(obj, "anomalies") {
		metric, _ := an["metric"].(play.Object)
		var dims []string
		for _, d := range play.Objects(an, "dimensions") {
			value := play.String(d, "stringValue")
			if value == "" {
				value = play.String(d, "int64Value")
			}
			dims = append(dims, play.String(d, "dimension")+"="+value)
		}
		t.Rows = append(t.Rows, []string{
			lastSegment(play.String(an, "name")),
			lastSegment(play.String(an, "metricSet")),
			play.String(metric, "metric"),
			nestedString(metric, "decimalValue", "value"),
			strings.Join(dims, ","),
		})
	}
	return t
}
