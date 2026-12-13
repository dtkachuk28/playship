package play

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Android vitals come from a second service, the Google Play Developer
// Reporting API. Paths, metrics and dimensions follow its discovery
// document:
// https://playdeveloperreporting.googleapis.com/$discovery/rest?version=v1beta1
const (
	// DefaultReportingBaseURL is the Reporting API root.
	DefaultReportingBaseURL = "https://playdeveloperreporting.googleapis.com"
	// ReportingPrefix is the Reporting API's versioned service path.
	ReportingPrefix = "/v1beta1"
)

// Aggregation periods of a metric timeline. The API also defines
// FULL_RANGE, which no metric set accepts in a query.
const (
	PeriodDaily  = "DAILY"
	PeriodHourly = "HOURLY"
)

// Time zones the API accepts, per aggregation period. Daily data exists in
// Pacific time only, "due to historical constraints"; hourly data in UTC
// only.
const (
	DailyTimeZone  = "America/Los_Angeles"
	HourlyTimeZone = "UTC"
)

// ReportingAppPath builds /v1beta1/apps/{package}/{resource}. resource is
// one path segment, optionally followed by a custom verb such as ":query".
func ReportingAppPath(pkg, resource string) string {
	return ReportingPrefix + "/apps/" + url.PathEscape(pkg) + "/" + resource
}

// MetricSet describes one vitals metric set.
type MetricSet struct {
	// Resource is the API resource name, e.g. crashRateMetricSet.
	Resource string
	// Metrics are all the metrics the set supports.
	Metrics []string
	// Default are the metrics queried when none are asked for, the
	// headline metric first.
	Default []string
	// Hourly are the default metrics for hourly aggregation. It is nil for
	// sets that only have daily data.
	Hourly []string
	// Required are dimensions the API demands in every query.
	Required []string
}

// The metric sets, from the discovery document's resource descriptions.
var (
	CrashRate = MetricSet{
		Resource: "crashRateMetricSet",
		Metrics: []string{"crashRate", "crashRate7dUserWeighted", "crashRate28dUserWeighted",
			"userPerceivedCrashRate", "userPerceivedCrashRate7dUserWeighted", "userPerceivedCrashRate28dUserWeighted", "distinctUsers"},
		Default: []string{"userPerceivedCrashRate", "userPerceivedCrashRate28dUserWeighted", "crashRate", "distinctUsers"},
		Hourly:  []string{"userPerceivedCrashRate", "crashRate", "distinctUsers"},
	}
	AnrRate = MetricSet{
		Resource: "anrRateMetricSet",
		Metrics: []string{"anrRate", "anrRate7dUserWeighted", "anrRate28dUserWeighted",
			"userPerceivedAnrRate", "userPerceivedAnrRate7dUserWeighted", "userPerceivedAnrRate28dUserWeighted", "distinctUsers"},
		Default: []string{"userPerceivedAnrRate", "userPerceivedAnrRate28dUserWeighted", "anrRate", "distinctUsers"},
		Hourly:  []string{"userPerceivedAnrRate", "anrRate", "distinctUsers"},
	}
	SlowStartRate = MetricSet{
		Resource: "slowStartRateMetricSet",
		Metrics:  []string{"slowStartRate", "slowStartRate7dUserWeighted", "slowStartRate28dUserWeighted", "distinctUsers"},
		Default:  []string{"slowStartRate", "slowStartRate28dUserWeighted", "distinctUsers"},
		Required: []string{"startType"},
	}
	SlowRenderingRate = MetricSet{
		Resource: "slowRenderingRateMetricSet",
		Metrics: []string{"slowRenderingRate20Fps", "slowRenderingRate20Fps7dUserWeighted", "slowRenderingRate20Fps28dUserWeighted",
			"slowRenderingRate30Fps", "slowRenderingRate30Fps7dUserWeighted", "slowRenderingRate30Fps28dUserWeighted", "distinctUsers"},
		Default: []string{"slowRenderingRate20Fps", "slowRenderingRate30Fps", "distinctUsers"},
	}
	ExcessiveWakeupRate = MetricSet{
		Resource: "excessiveWakeupRateMetricSet",
		Metrics:  []string{"excessiveWakeupRate", "excessiveWakeupRate7dUserWeighted", "excessiveWakeupRate28dUserWeighted", "distinctUsers"},
		Default:  []string{"excessiveWakeupRate", "excessiveWakeupRate28dUserWeighted", "distinctUsers"},
	}
	StuckWakelockRate = MetricSet{
		Resource: "stuckBackgroundWakelockRateMetricSet",
		Metrics:  []string{"stuckBgWakelockRate", "stuckBgWakelockRate7dUserWeighted", "stuckBgWakelockRate28dUserWeighted", "distinctUsers"},
		Default:  []string{"stuckBgWakelockRate", "stuckBgWakelockRate28dUserWeighted", "distinctUsers"},
	}
	LmkRate = MetricSet{
		Resource: "lmkRateMetricSet",
		Metrics:  []string{"userPerceivedLmkRate", "userPerceivedLmkRate7dUserWeighted", "userPerceivedLmkRate28dUserWeighted", "distinctUsers"},
		Default:  []string{"userPerceivedLmkRate", "userPerceivedLmkRate28dUserWeighted", "distinctUsers"},
	}
	// The two memory sets report percentiles of a size, not rates. They
	// have daily data only, and OS_PUBLIC is their only user cohort.
	AnonRssAndSwapMemoryUsage = MetricSet{
		Resource: "anonRssAndSwapMemoryUsageMetricSet",
		Metrics: []string{"anonRssAndSwapMemoryUsageP50", "anonRssAndSwapMemoryUsageP75", "anonRssAndSwapMemoryUsageP90",
			"anonRssAndSwapMemoryUsageP95", "anonRssAndSwapMemoryUsageP99", "distinctUsers"},
		Default: []string{"anonRssAndSwapMemoryUsageP50", "anonRssAndSwapMemoryUsageP90", "anonRssAndSwapMemoryUsageP99", "distinctUsers"},
	}
	BitmapMemoryUsage = MetricSet{
		Resource: "bitmapMemoryUsageMetricSet",
		Metrics: []string{"bitmapMemoryUsageP50", "bitmapMemoryUsageP75", "bitmapMemoryUsageP90",
			"bitmapMemoryUsageP95", "bitmapMemoryUsageP99", "distinctUsers"},
		Default: []string{"bitmapMemoryUsageP50", "bitmapMemoryUsageP90", "bitmapMemoryUsageP99", "distinctUsers"},
	}
	ErrorCount = MetricSet{
		Resource: "errorCountMetricSet",
		Metrics:  []string{"errorReportCount", "distinctUsers"},
		Default:  []string{"errorReportCount", "distinctUsers"},
		Hourly:   []string{"errorReportCount", "distinctUsers"},
		Required: []string{"reportType"},
	}
)

// DateTime is google.type.DateTime, as far as the Reporting API uses it:
// a calendar date, an hour for hourly data, and a named time zone.
type DateTime struct {
	Year     int       `json:"year,omitempty"`
	Month    int       `json:"month,omitempty"`
	Day      int       `json:"day,omitempty"`
	Hours    int       `json:"hours,omitempty"`
	TimeZone *TimeZone `json:"timeZone,omitempty"`
}

// TimeZone is google.type.TimeZone.
type TimeZone struct {
	ID string `json:"id,omitempty"`
}

// civil returns the date and hour as a time in UTC, for arithmetic. It is
// not the instant the DateTime denotes.
func (d DateTime) civil() time.Time {
	return time.Date(d.Year, time.Month(d.Month), d.Day, d.Hours, 0, 0, 0, time.UTC)
}

// IsZero reports whether no date is set.
func (d DateTime) IsZero() bool { return d.Year == 0 && d.Month == 0 && d.Day == 0 }

// HasPeriod reports whether a row can be ordered by day or hour.
// DateTime allows partial dates, and time.Date normalizes invalid ones.
func (d DateTime) HasPeriod() bool {
	t := d.civil()
	return d.Year > 0 && d.Year <= 9999 && t.Year() == d.Year &&
		int(t.Month()) == d.Month && t.Day() == d.Day && t.Hour() == d.Hours
}

// Date formats the date as YYYY-MM-DD.
func (d DateTime) Date() string { return d.civil().Format("2006-01-02") }

// String formats the date, with the hour for a time that has one or is in
// UTC (hourly data).
func (d DateTime) String() string {
	if d.Hours != 0 || (d.TimeZone != nil && d.TimeZone.ID == HourlyTimeZone) {
		return d.civil().Format("2006-01-02 15:04")
	}
	return d.Date()
}

func fromCivil(t time.Time, zone string, hourly bool) DateTime {
	d := DateTime{Year: t.Year(), Month: int(t.Month()), Day: t.Day(), TimeZone: &TimeZone{ID: zone}}
	if hourly {
		d.Hours = t.Hour()
	}
	return d
}

// TimelineSpec is the time window and granularity of a metric query.
// StartTime is inclusive and EndTime exclusive.
type TimelineSpec struct {
	AggregationPeriod string   `json:"aggregationPeriod"`
	StartTime         DateTime `json:"startTime"`
	EndTime           DateTime `json:"endTime"`
}

// Freshness reads, from a metric set resource, the end of the newest data
// for an aggregation period. The value is exclusive: daily data "through
// June 23" has a freshness of June 24, so it can be used as a query's end
// time as it is. ok is false when the resource has no data for the period.
func Freshness(metricSet json.RawMessage, period string) (end DateTime, ok bool, err error) {
	var set struct {
		FreshnessInfo struct {
			Freshnesses []struct {
				AggregationPeriod string   `json:"aggregationPeriod"`
				LatestEndTime     DateTime `json:"latestEndTime"`
			} `json:"freshnesses"`
		} `json:"freshnessInfo"`
	}
	if err := json.Unmarshal(metricSet, &set); err != nil {
		return DateTime{}, false, fmt.Errorf("decode API response: %w", err)
	}
	for _, f := range set.FreshnessInfo.Freshnesses {
		if f.AggregationPeriod == period && !f.LatestEndTime.IsZero() {
			return f.LatestEndTime, true, nil
		}
	}
	return DateTime{}, false, nil
}

// Window describes the time range a caller asked for.
type Window struct {
	// Hourly selects hourly data in UTC over daily data in Pacific time.
	Hourly bool
	// Points is how many days (or hours) to cover, ending at the newest
	// data, when From is not set.
	Points int
	// From and To are inclusive calendar dates, YYYY-MM-DD, for daily
	// data. To may be empty, meaning the newest data.
	From, To string
}

// Timeline turns a requested window into a query's timeline, given the
// metric set's freshness for the period.
//
// The API rejects an end time later than the freshness, so a To date past
// the newest data is moved back; clamped reports that. The time zone is
// the one the freshness itself carries, falling back to the only zone the
// API documents for the period.
func (w Window) Timeline(freshness DateTime) (spec TimelineSpec, clamped bool, err error) {
	period, zone := PeriodDaily, DailyTimeZone
	step := 24 * time.Hour
	if w.Hourly {
		period, zone, step = PeriodHourly, HourlyTimeZone, time.Hour
	}
	if freshness.TimeZone != nil && freshness.TimeZone.ID != "" {
		zone = freshness.TimeZone.ID
	}
	// Some metric sets report daily freshness with an hour in it; a daily
	// window can only end on a day boundary at or before that.
	latest := freshness.civil().Truncate(step)
	end := latest
	if w.To != "" {
		to, err := parseDate(w.To)
		if err != nil {
			return TimelineSpec{}, false, fmt.Errorf("--to: %w", err)
		}
		if end = to.Add(step); end.After(latest) {
			end, clamped = latest, true
		}
	}
	var start time.Time
	if w.From != "" {
		if start, err = parseDate(w.From); err != nil {
			return TimelineSpec{}, false, fmt.Errorf("--from: %w", err)
		}
	} else {
		start = end.Add(-time.Duration(w.Points) * step)
	}
	if !start.Before(end) {
		newest := fromCivil(latest.Add(-step), zone, w.Hourly)
		return TimelineSpec{}, false, fmt.Errorf("the window is empty: it starts %s, and the newest data Google Play has is for %s (%s)",
			fromCivil(start, zone, w.Hourly), newest, zone)
	}
	return TimelineSpec{
		AggregationPeriod: period,
		StartTime:         fromCivil(start, zone, w.Hourly),
		EndTime:           fromCivil(end, zone, w.Hourly),
	}, clamped, nil
}

func parseDate(s string) (time.Time, error) {
	t, err := time.Parse("2006-01-02", s)
	if err != nil {
		return time.Time{}, fmt.Errorf("%q is not a date; want YYYY-MM-DD", s)
	}
	return t, nil
}

// MetricsQuery is the body of a metric set's query method.
type MetricsQuery struct {
	TimelineSpec TimelineSpec `json:"timelineSpec"`
	Metrics      []string     `json:"metrics"`
	Dimensions   []string     `json:"dimensions,omitempty"`
	Filter       string       `json:"filter,omitempty"`
	UserCohort   string       `json:"userCohort,omitempty"`
	PageSize     int          `json:"pageSize,omitempty"`
	PageToken    string       `json:"pageToken,omitempty"`
}

// Filter builds a filter expression (AIP-160) from clauses that must all
// hold. The Reporting API documents filters as conjunctions of
// disjunctions in which OR binds tighter than AND, so the clauses are
// joined with AND and need no parentheses. Empty clauses are dropped.
func Filter(clauses ...string) string {
	var kept []string
	for _, c := range clauses {
		if c = strings.TrimSpace(c); c != "" {
			kept = append(kept, c)
		}
	}
	return strings.Join(kept, " AND ")
}

// VersionClause matches any of the given version codes, or is empty. A
// version code that is not a whole number is an error, so that nothing but
// digits can reach the filter.
func VersionClause(versionCodes []string) (string, error) {
	parts := make([]string, len(versionCodes))
	for i, v := range versionCodes {
		n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
		if err != nil || n < 0 {
			return "", fmt.Errorf("version code %q is not a whole number", v)
		}
		parts[i] = "versionCode = " + strconv.FormatInt(n, 10)
	}
	return strings.Join(parts, " OR "), nil
}

// MetricsRow is one row of a metric query's response.
type MetricsRow struct {
	StartTime  DateTime `json:"startTime"`
	Dimensions []struct {
		Dimension   string `json:"dimension"`
		StringValue string `json:"stringValue"`
		Int64Value  string `json:"int64Value"`
		ValueLabel  string `json:"valueLabel"`
	} `json:"dimensions"`
	Metrics []struct {
		Metric       string `json:"metric"`
		DecimalValue struct {
			Value string `json:"value"`
		} `json:"decimalValue"`
	} `json:"metrics"`
}

// Dimension returns the value of a dimension in the row, or "".
func (r MetricsRow) Dimension(name string) string {
	for _, d := range r.Dimensions {
		if d.Dimension == name {
			if d.StringValue != "" {
				return d.StringValue
			}
			return d.Int64Value
		}
	}
	return ""
}

// Metric returns the value of a metric in the row exactly as Google sent
// it, a decimal string, and whether the row has it.
func (r MetricsRow) Metric(name string) (string, bool) {
	for _, m := range r.Metrics {
		if m.Metric == name {
			return m.DecimalValue.Value, m.DecimalValue.Value != ""
		}
	}
	return "", false
}

// DecodeMetricsRows reads the rows of a query response.
func DecodeMetricsRows(raw json.RawMessage) ([]MetricsRow, error) {
	var resp struct {
		Rows []MetricsRow `json:"rows"`
	}
	if len(raw) == 0 {
		return nil, nil
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, fmt.Errorf("decode API response: %w", err)
	}
	return resp.Rows, nil
}
