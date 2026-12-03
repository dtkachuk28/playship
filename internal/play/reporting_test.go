package play

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func day(y, m, d int) DateTime {
	return DateTime{Year: y, Month: m, Day: d, TimeZone: &TimeZone{ID: DailyTimeZone}}
}

func hour(y, m, d, h int) DateTime {
	return DateTime{Year: y, Month: m, Day: d, Hours: h, TimeZone: &TimeZone{ID: HourlyTimeZone}}
}

func TestFreshness(t *testing.T) {
	// The shape Google Play returns for errorCountMetricSet, hours included.
	set := json.RawMessage(`{"name":"apps/com.example.app/errorCountMetricSet","freshnessInfo":{"freshnesses":[
		{"aggregationPeriod":"HOURLY","latestEndTime":{"year":2026,"month":12,"day":3,"hours":9,"timeZone":{"id":"UTC"}}},
		{"aggregationPeriod":"DAILY","latestEndTime":{"year":2026,"month":12,"day":3,"hours":1,"timeZone":{"id":"America/Los_Angeles"}}}]}}`)
	got, ok, err := Freshness(set, PeriodDaily)
	if err != nil || !ok || got.Date() != "2026-12-03" || got.TimeZone.ID != DailyTimeZone {
		t.Errorf("daily = %+v, %v, %v", got, ok, err)
	}
	got, ok, err = Freshness(set, PeriodHourly)
	if err != nil || !ok || got.String() != "2026-12-03 09:00" {
		t.Errorf("hourly = %v, %v, %v", got, ok, err)
	}
	if _, ok, err := Freshness(json.RawMessage(`{"name":"x"}`), PeriodDaily); ok || err != nil {
		t.Errorf("no freshness: ok=%v err=%v", ok, err)
	}
	if _, _, err := Freshness(json.RawMessage(`[`), PeriodDaily); err == nil {
		t.Error("invalid JSON must be an error")
	}
}

func TestWindowTimeline(t *testing.T) {
	fresh := day(2026, 12, 2) // data through December 1
	tests := []struct {
		name       string
		window     Window
		freshness  DateTime
		start, end string
		period     string
		clamped    bool
		wantErr    string
	}{
		{name: "default ends at the newest data", window: Window{Points: 7}, freshness: fresh,
			start: "2026-11-25", end: "2026-12-02", period: PeriodDaily},
		{name: "one day", window: Window{Points: 1}, freshness: fresh,
			start: "2026-12-01", end: "2026-12-02", period: PeriodDaily},
		{name: "to is inclusive", window: Window{Points: 3, To: "2026-11-20"}, freshness: fresh,
			start: "2026-11-18", end: "2026-11-21", period: PeriodDaily},
		{name: "to on the newest day is not clamped", window: Window{Points: 2, To: "2026-12-01"}, freshness: fresh,
			start: "2026-11-30", end: "2026-12-02", period: PeriodDaily},
		{name: "to after the newest data is moved back", window: Window{Points: 2, To: "2026-12-02"}, freshness: fresh,
			start: "2026-11-30", end: "2026-12-02", period: PeriodDaily, clamped: true},
		{name: "from and to", window: Window{From: "2026-11-01", To: "2026-11-14"}, freshness: fresh,
			start: "2026-11-01", end: "2026-11-15", period: PeriodDaily},
		{name: "from alone runs to the newest data", window: Window{From: "2026-11-28"}, freshness: fresh,
			start: "2026-11-28", end: "2026-12-02", period: PeriodDaily},
		{name: "month boundary", window: Window{Points: 3}, freshness: day(2027, 1, 2),
			start: "2026-12-30", end: "2027-01-02", period: PeriodDaily},
		{name: "daily freshness with an hour is cut to the day", window: Window{Points: 7},
			freshness: DateTime{Year: 2026, Month: 12, Day: 3, Hours: 1, TimeZone: &TimeZone{ID: DailyTimeZone}},
			start:     "2026-11-26", end: "2026-12-03", period: PeriodDaily},
		{name: "hourly", window: Window{Hourly: true, Points: 24}, freshness: hour(2026, 12, 3, 13),
			start: "2026-12-02 13:00", end: "2026-12-03 13:00", period: PeriodHourly},
		{name: "hourly across midnight", window: Window{Hourly: true, Points: 3}, freshness: hour(2026, 12, 3, 1),
			start: "2026-12-02 22:00", end: "2026-12-03 01:00", period: PeriodHourly},
		{name: "from after the newest data", window: Window{From: "2027-01-01"}, freshness: fresh,
			wantErr: "the newest data Google Play has is for 2026-12-01"},
		{name: "from after to", window: Window{From: "2026-11-10", To: "2026-11-01"}, freshness: fresh, wantErr: "window is empty"},
		{name: "bad from", window: Window{From: "yesterday"}, freshness: fresh, wantErr: "--from"},
		{name: "bad to", window: Window{Points: 1, To: "12/01/2026"}, freshness: fresh, wantErr: "--to"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			spec, clamped, err := tt.window.Timeline(tt.freshness)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if spec.StartTime.String() != tt.start || spec.EndTime.String() != tt.end || spec.AggregationPeriod != tt.period || clamped != tt.clamped {
				t.Errorf("got %s to %s (%s, clamped %v), want %s to %s (%s, clamped %v)",
					spec.StartTime, spec.EndTime, spec.AggregationPeriod, clamped, tt.start, tt.end, tt.period, tt.clamped)
			}
		})
	}
}

// The API accepts daily data in Pacific time only and hourly data in UTC
// only, and rejects FULL_RANGE for rate metrics. Hours must not be sent for
// daily data.
func TestTimelineWireFormat(t *testing.T) {
	spec, _, err := Window{Points: 2}.Timeline(day(2026, 12, 2))
	if err != nil {
		t.Fatal(err)
	}
	got, _ := json.Marshal(spec)
	want := `{"aggregationPeriod":"DAILY","startTime":{"year":2026,"month":11,"day":30,"timeZone":{"id":"America/Los_Angeles"}},"endTime":{"year":2026,"month":12,"day":2,"timeZone":{"id":"America/Los_Angeles"}}}`
	if string(got) != want {
		t.Errorf("daily:\n%s\nwant:\n%s", got, want)
	}
	spec, _, err = Window{Hourly: true, Points: 2}.Timeline(hour(2026, 12, 3, 13))
	if err != nil {
		t.Fatal(err)
	}
	got, _ = json.Marshal(spec)
	want = `{"aggregationPeriod":"HOURLY","startTime":{"year":2026,"month":12,"day":3,"hours":11,"timeZone":{"id":"UTC"}},"endTime":{"year":2026,"month":12,"day":3,"hours":13,"timeZone":{"id":"UTC"}}}`
	if string(got) != want {
		t.Errorf("hourly:\n%s\nwant:\n%s", got, want)
	}
}

func TestFilter(t *testing.T) {
	versions, err := VersionClause([]string{"42", " 43 "})
	if err != nil || versions != "versionCode = 42 OR versionCode = 43" {
		t.Errorf("versions = %q, %v", versions, err)
	}
	for _, bad := range []string{"4.2", "abc", "42 OR apiLevel = 1", "-1", ""} {
		if _, err := VersionClause([]string{bad}); err == nil {
			t.Errorf("VersionClause(%q) must fail", bad)
		}
	}
	if got := Filter(versions, "", " countryCode = US OR countryCode = CA "); got != "versionCode = 42 OR versionCode = 43 AND countryCode = US OR countryCode = CA" {
		t.Errorf("filter = %q", got)
	}
	if got := Filter("", " "); got != "" {
		t.Errorf("empty filter = %q", got)
	}
}

func TestDecodeMetricsRows(t *testing.T) {
	rows, err := DecodeMetricsRows(json.RawMessage(`{"rows":[{"aggregationPeriod":"DAILY",
		"startTime":{"year":2026,"month":12,"day":1,"timeZone":{"id":"America/Los_Angeles"}},
		"dimensions":[{"dimension":"versionCode","int64Value":"42"},{"dimension":"countryCode","stringValue":"US","valueLabel":"United States"}],
		"metrics":[{"metric":"crashRate","decimalValue":{"value":"0.0123"}},{"metric":"distinctUsers","decimalValue":{"value":"1200"}}]}]}`))
	if err != nil || len(rows) != 1 {
		t.Fatalf("rows = %v, %v", rows, err)
	}
	r := rows[0]
	if r.StartTime.String() != "2026-12-01" || r.Dimension("versionCode") != "42" || r.Dimension("countryCode") != "US" || r.Dimension("apiLevel") != "" {
		t.Errorf("row = %+v", r)
	}
	if v, ok := r.Metric("crashRate"); !ok || v != "0.0123" {
		t.Errorf("crashRate = %q, %v", v, ok)
	}
	if _, ok := r.Metric("anrRate"); ok {
		t.Error("anrRate must be absent")
	}
	if rows, err := DecodeMetricsRows(json.RawMessage(`{}`)); err != nil || len(rows) != 0 {
		t.Errorf("empty = %v, %v", rows, err)
	}
}

// Every default metric must be one the set supports, and hourly defaults
// must leave out the multi-day averages, which do not exist hourly.
func TestMetricSetDefaults(t *testing.T) {
	for _, set := range []MetricSet{CrashRate, AnrRate, SlowStartRate, SlowRenderingRate, ExcessiveWakeupRate, StuckWakelockRate, LmkRate, ErrorCount} {
		if len(set.Default) == 0 {
			t.Errorf("%s has no default metrics", set.Resource)
		}
		for _, m := range append(append([]string{}, set.Default...), set.Hourly...) {
			if !contains(set.Metrics, m) {
				t.Errorf("%s: %s is not one of its metrics", set.Resource, m)
			}
		}
		for _, m := range set.Hourly {
			if strings.HasSuffix(m, "UserWeighted") {
				t.Errorf("%s: %s is not available hourly", set.Resource, m)
			}
		}
	}
}

func TestPolicyTreatsMetricQueriesAsReads(t *testing.T) {
	query := ReportingAppPath("com.example.app", CrashRate.Resource+":query")
	if query != "/v1beta1/apps/com.example.app/crashRateMetricSet:query" {
		t.Fatalf("path = %s", query)
	}
	for _, p := range Policies {
		if err := p.Check(http.MethodPost, query); err != nil {
			t.Errorf("%s refuses a metric query: %v", p, err)
		}
		if err := p.Check(http.MethodGet, ReportingAppPath("com.example.app", "errorIssues:search")); err != nil {
			t.Errorf("%s refuses an issue search: %v", p, err)
		}
	}
	// Nothing else under the Reporting API is waved through.
	for _, path := range []string{
		"/v1beta1/apps/com.example.app/crashRateMetricSet",
		"/v1beta1/apps/com.example.app/crashRateMetricSet:delete",
		"/v1beta1/apps/com.example.app/anomalies",
		"/v1beta1/apps/a/b/crashRateMetricSet:query",
		APIPrefix + "/applications/com.example.app/crashRateMetricSet:query",
	} {
		for _, p := range []Policy{PolicyDryRun, PolicyReadOnly} {
			if err := p.Check(http.MethodPost, path); err == nil {
				t.Errorf("%s allows POST %s", p, path)
			}
		}
	}
}
