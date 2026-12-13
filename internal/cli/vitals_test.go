package cli

import (
	"encoding/base64"
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/dtkachuk28/playship/internal/auth"
)

const (
	vitalsPrefix = "/v1beta1/apps/" + testPkg
	crashSet     = vitalsPrefix + "/crashRateMetricSet"
	crashQuery   = "POST " + crashSet + ":query"

	// Daily data through December 1, hourly data through 12:00 UTC on
	// December 3: the shape Google Play returns.
	freshnessJSON = `{"name":"apps/com.example.app/x","freshnessInfo":{"freshnesses":[` +
		`{"aggregationPeriod":"HOURLY","latestEndTime":{"year":2026,"month":12,"day":3,"hours":13,"timeZone":{"id":"UTC"}}},` +
		`{"aggregationPeriod":"DAILY","latestEndTime":{"year":2026,"month":12,"day":2,"timeZone":{"id":"America/Los_Angeles"}}}]}}`

	dailyWindow = `"timelineSpec":{"aggregationPeriod":"DAILY",` +
		`"startTime":{"year":2026,"month":11,"day":25,"timeZone":{"id":"America/Los_Angeles"}},` +
		`"endTime":{"year":2026,"month":12,"day":2,"timeZone":{"id":"America/Los_Angeles"}}}`
)

// crashRow is one row of a crash rate response for a day of December 2026.
func crashRow(day int, rate string) string {
	return `{"aggregationPeriod":"DAILY","startTime":{"year":2026,"month":12,"day":` + strconv.Itoa(day) + `,"timeZone":{"id":"America/Los_Angeles"}},` +
		`"metrics":[{"metric":"userPerceivedCrashRate","decimalValue":{"value":"` + rate + `"}},{"metric":"distinctUsers","decimalValue":{"value":"1200"}}]}`
}

func vitalsServer(t *testing.T) (*fakePlay, *httptest.Server) {
	t.Helper()
	f, srv := newFakePlay(t)
	f.on("GET "+crashSet, 200, freshnessJSON)
	return f, srv
}

// A query needs a timeline, and one that ends no later than the newest
// data; both rivals' vitals commands failed on this. The window comes from
// the metric set's own freshness.
func TestVitalsCrashesDefaultWindowEndsAtTheNewestData(t *testing.T) {
	f, srv := vitalsServer(t)
	response := `{"rows":[` + crashRow(1, "0.0042") + `]}`
	f.on(crashQuery, 200, response)

	res := run(t, srv, "vitals", "crashes")
	if res.code != ExitOK {
		t.Fatalf("exit %d: %s", res.code, res.stderr)
	}
	f.assertCalls("GET "+crashSet, crashQuery)
	f.assertBody(crashQuery, `{`+dailyWindow+`,"metrics":["userPerceivedCrashRate","userPerceivedCrashRate28dUserWeighted","crashRate","distinctUsers"]}`)
	// Google's response, untouched.
	if res.stdout != response+"\n" {
		t.Errorf("stdout = %q", res.stdout)
	}
	if !strings.Contains(res.stderr, "Daily data from 2026-11-25 up to, not including, 2026-12-02 (America/Los_Angeles)") {
		t.Errorf("stderr = %q", res.stderr)
	}
}

func TestVitalsWindowFlags(t *testing.T) {
	tests := []struct {
		name       string
		args       []string
		start, end string // as JSON date fields
		note       string
	}{
		{name: "days", args: []string{"--days", "2"}, start: `"month":11,"day":30`, end: `"month":12,"day":2`},
		{name: "from and to are inclusive", args: []string{"--from", "2026-11-01", "--to", "2026-11-14"}, start: `"month":11,"day":1`, end: `"month":11,"day":15`},
		{name: "days before to", args: []string{"--days", "3", "--to", "2026-11-20"}, start: `"month":11,"day":18`, end: `"month":11,"day":21`},
		{name: "to after the newest data is moved back", args: []string{"--from", "2026-11-28", "--to", "2026-12-31"},
			start: `"month":11,"day":28`, end: `"month":12,"day":2`, note: "--to 2026-12-31 is later than the newest data"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, srv := vitalsServer(t)
			f.on(crashQuery, 200, `{}`)
			res := run(t, srv, append([]string{"vitals", "crashes", "--metric", "crashRate"}, tt.args...)...)
			if res.code != ExitOK {
				t.Fatalf("exit %d: %s", res.code, res.stderr)
			}
			f.assertBody(crashQuery, `{"timelineSpec":{"aggregationPeriod":"DAILY",`+
				`"startTime":{"year":2026,`+tt.start+`,"timeZone":{"id":"America/Los_Angeles"}},`+
				`"endTime":{"year":2026,`+tt.end+`,"timeZone":{"id":"America/Los_Angeles"}}},"metrics":["crashRate"]}`)
			if !strings.Contains(res.stderr, tt.note) {
				t.Errorf("stderr = %q, want %q", res.stderr, tt.note)
			}
			if !strings.Contains(res.stderr, "No rows.") {
				t.Errorf("an empty answer must be explained: %q", res.stderr)
			}
		})
	}
}

func TestVitalsHourly(t *testing.T) {
	f, srv := vitalsServer(t)
	f.on(crashQuery, 200, `{}`)
	res := run(t, srv, "vitals", "crashes", "--hourly", "--hours", "3")
	if res.code != ExitOK {
		t.Fatalf("exit %d: %s", res.code, res.stderr)
	}
	// UTC, hour-aligned, and without the multi-day averages, which Google
	// Play rejects for hourly data.
	f.assertBody(crashQuery, `{"timelineSpec":{"aggregationPeriod":"HOURLY",`+
		`"startTime":{"year":2026,"month":12,"day":3,"hours":10,"timeZone":{"id":"UTC"}},`+
		`"endTime":{"year":2026,"month":12,"day":3,"hours":13,"timeZone":{"id":"UTC"}}},`+
		`"metrics":["userPerceivedCrashRate","crashRate","distinctUsers"]}`)
	if !strings.Contains(res.stderr, "Hourly data from 2026-12-03 10:00 up to, not including, 2026-12-03 13:00 (UTC)") {
		t.Errorf("stderr = %q", res.stderr)
	}
}

func TestVitalsQueryOptions(t *testing.T) {
	f, srv := vitalsServer(t)
	f.on(crashQuery, 200, `{}`)
	res := run(t, srv, "vitals", "crashes", "--days", "7",
		"--metric", "crashRate,distinctUsers", "--dimension", "versionCode", "--dimension", "countryCode",
		"--version-code", "42", "--version-code", "43", "--filter", "countryCode = US OR countryCode = CA",
		"--user-cohort", "APP_TESTERS", "--page-size", "50", "--page-token", "p2")
	if res.code != ExitOK {
		t.Fatalf("exit %d: %s", res.code, res.stderr)
	}
	f.assertBody(crashQuery, `{`+dailyWindow+`,"metrics":["crashRate","distinctUsers"],"dimensions":["versionCode","countryCode"],`+
		`"filter":"versionCode = 42 OR versionCode = 43 AND countryCode = US OR countryCode = CA","userCohort":"APP_TESTERS","pageSize":50,"pageToken":"p2"}`)
}

// Google Play rejects a slow start query without startType and an error
// count query without reportType.
func TestVitalsRequiredDimensions(t *testing.T) {
	for command, want := range map[string]struct{ resource, required, body string }{
		"slow-starts": {"slowStartRateMetricSet", "startType",
			`"metrics":["slowStartRate","slowStartRate28dUserWeighted","distinctUsers"],"dimensions":["startType","versionCode"]`},
		"error-counts": {"errorCountMetricSet", "reportType",
			`"metrics":["errorReportCount","distinctUsers"],"dimensions":["reportType","versionCode"]`},
	} {
		t.Run(command, func(t *testing.T) {
			f, srv := newFakePlay(t)
			set := vitalsPrefix + "/" + want.resource
			f.on("GET "+set, 200, freshnessJSON)
			f.on("POST "+set+":query", 200, `{}`)
			// Asking for the required dimension again must not repeat it.
			res := run(t, srv, "vitals", command, "--dimension", "versionCode", "--dimension", want.required)
			if res.code != ExitOK {
				t.Fatalf("exit %d: %s", res.code, res.stderr)
			}
			body := f.bodies["POST "+set+":query"]
			if !strings.Contains(body, want.body) {
				t.Errorf("body = %s\nwant it to contain %s", body, want.body)
			}
		})
	}
}

func TestVitalsEveryMetricCommandQueriesItsOwnSet(t *testing.T) {
	for command, resource := range map[string]string{
		"crashes": "crashRateMetricSet", "anrs": "anrRateMetricSet", "slow-starts": "slowStartRateMetricSet",
		"slow-rendering": "slowRenderingRateMetricSet", "wakeups": "excessiveWakeupRateMetricSet",
		"wakelocks": "stuckBackgroundWakelockRateMetricSet", "low-memory-kills": "lmkRateMetricSet", "error-counts": "errorCountMetricSet",
		"memory": "anonRssAndSwapMemoryUsageMetricSet", "bitmap-memory": "bitmapMemoryUsageMetricSet",
	} {
		t.Run(command, func(t *testing.T) {
			f, srv := newFakePlay(t)
			set := vitalsPrefix + "/" + resource
			f.on("GET "+set, 200, freshnessJSON)
			f.on("POST "+set+":query", 200, `{}`)
			if res := run(t, srv, "vitals", command); res.code != ExitOK {
				t.Fatalf("exit %d: %s", res.code, res.stderr)
			}
			f.assertCalls("GET "+set, "POST "+set+":query")
		})
	}
}

func TestVitalsTable(t *testing.T) {
	f, srv := vitalsServer(t)
	// Rows out of order, with a dimension.
	withVersion := func(row, version string) string {
		return strings.Replace(row, `"metrics":`, `"dimensions":[{"dimension":"versionCode","int64Value":"`+version+`"}],"metrics":`, 1)
	}
	november30 := strings.Replace(crashRow(30, "0.0101"), `"month":12`, `"month":11`, 1)
	f.on(crashQuery, 200, `{"rows":[`+withVersion(crashRow(1, "0.0042"), "43")+`,`+withVersion(november30, "42")+`]}`)

	res := run(t, srv, "vitals", "crashes", "-o", "table", "--metric", "userPerceivedCrashRate,distinctUsers", "--dimension", "versionCode")
	if res.code != ExitOK {
		t.Fatalf("exit %d: %s", res.code, res.stderr)
	}
	want := "START       versionCode  userPerceivedCrashRate  distinctUsers\n" +
		"2026-11-30  42           0.0101                  1200\n" +
		"2026-12-01  43           0.0042                  1200\n"
	if res.stdout != want {
		t.Errorf("stdout:\n%s\nwant:\n%s", res.stdout, want)
	}
}

func TestVitalsPaginate(t *testing.T) {
	f, srv := vitalsServer(t)
	f.then(crashQuery, 200, `{"rows":[`+crashRow(1, "0.0042")+`],"nextPageToken":"p2"}`)
	f.then(crashQuery, 200, `{"rows":[`+crashRow(2, "0.0043")+`]}`)
	res := run(t, srv, "vitals", "crashes", "--paginate")
	if res.code != ExitOK {
		t.Fatalf("exit %d: %s", res.code, res.stderr)
	}
	f.assertCalls("GET "+crashSet, crashQuery, crashQuery)
	if !strings.Contains(f.bodies[crashQuery], `"pageToken":"p2"`) {
		t.Errorf("second request body = %s", f.bodies[crashQuery])
	}
	if want := `{"rows":[` + crashRow(1, "0.0042") + `,` + crashRow(2, "0.0043") + `]}` + "\n"; res.stdout != want {
		t.Errorf("stdout = %s\nwant %s", res.stdout, want)
	}
}

func TestVitalsPaginateDoesNotPrintPartialResults(t *testing.T) {
	f, srv := vitalsServer(t)
	f.then(crashQuery, 200, `{"rows":[`+crashRow(1, "0.0042")+`],"nextPageToken":"p2"}`)
	f.on(crashQuery, 503, `{"error":{"message":"Try again"}}`)
	res := run(t, srv, "vitals", "crashes", "--paginate")
	if res.code != ExitAPI || res.stdout != "" {
		t.Errorf("exit %d, stdout %q, stderr %q", res.code, res.stdout, res.stderr)
	}
	f.assertCalls("GET "+crashSet, crashQuery, crashQuery)
}

func TestVitalsFailAboveUsesEveryPage(t *testing.T) {
	byVersion := func(version, rate string) string {
		return strings.Replace(crashRow(1, rate), `"metrics":`, `"dimensions":[{"dimension":"versionCode","int64Value":"`+version+`"}],"metrics":`, 1)
	}
	low, high := byVersion("42", "0.004"), byVersion("43", "0.03")
	missing := strings.Replace(high, "userPerceivedCrashRate", "crashRate", 1)
	olderHigh := strings.Replace(high, `"month":12,"day":1`, `"month":11,"day":30`, 1)
	olderLow := strings.Replace(low, `"month":12,"day":1`, `"month":11,"day":30`, 1)
	for _, tc := range []struct {
		name, first, second string
		code                int
	}{
		{"breach on second page", low, high, ExitThreshold},
		{"only newest day counts", olderHigh, low, ExitOK},
		{"older rate cannot pass for missing latest rate", olderLow, missing, ExitError},
		{"one version lacks latest rate", low, missing, ExitError},
		{"one version has empty latest rate", byVersion("43", ""), low, ExitError},
		{"known breach with missing rate", missing, byVersion("42", "0.03"), ExitThreshold},
		{"known breach with invalid rate", byVersion("42", "NaN"), high, ExitThreshold},
		{"older missing rate does not hide latest reading", strings.Replace(olderLow, "userPerceivedCrashRate", "crashRate", 1), high, ExitThreshold},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, srv := vitalsServer(t)
			f.then(crashQuery, 200, `{"rows":[`+tc.first+`],"nextPageToken":"p2"}`)
			f.on(crashQuery, 200, rows(tc.second))
			res := run(t, srv, "vitals", "crashes", "--dimension", "versionCode", "--metric", "userPerceivedCrashRate", "--page-size", "1", "--fail-above", "1%")
			if res.code != tc.code || res.stdout != rows(tc.first, tc.second)+"\n" {
				t.Fatalf("exit %d, stdout %q, stderr %q", res.code, res.stdout, res.stderr)
			}
			f.assertCalls("GET "+crashSet, crashQuery, crashQuery)
			f.assertBody(crashQuery, `{`+dailyWindow+`,"metrics":["userPerceivedCrashRate"],"dimensions":["versionCode"],"pageSize":1,"pageToken":"p2"}`)
		})
	}
}

func TestVitalsFailAboveRequiresCompleteResults(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
		code   int
	}{
		{"failed second page", 503, `{"error":{"message":"Try again"}}`, ExitAPI},
		{"error in a successful HTTP response", 200, `{"error":{"code":502,"message":"Incomplete page"}}`, ExitError},
		{"null page", 200, `null`, ExitError},
		{"invalid rows", 200, `{"rows":null}`, ExitError},
		{"row without a date", 200, rows(strings.Replace(crashRow(1, "0.03"), `"startTime"`, `"missing"`, 1)), ExitError},
		{"invalid date", 200, rows(crashRow(32, "0.03")), ExitError},
		{"null row", 200, `{"rows":[null]}`, ExitError},
		{"repeated token", 200, `{"nextPageToken":"p2"}`, ExitError},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, srv := vitalsServer(t)
			f.then(crashQuery, 200, `{"rows":[`+crashRow(1, "0.001")+`],"nextPageToken":"p2"}`)
			f.then(crashQuery, tc.status, tc.body)
			f.on(crashQuery, 400, `{}`)
			res := run(t, srv, "vitals", "crashes", "--fail-above", "1%")
			if res.code != tc.code || res.stdout != "" {
				t.Errorf("exit %d, stdout %q, stderr %q", res.code, res.stdout, res.stderr)
			}
			f.assertCalls("GET "+crashSet, crashQuery, crashQuery)
		})
	}
}

func TestVitalsFailAbove(t *testing.T) {
	rows := `{"rows":[` + crashRow(1, "0.0150") + `,` + strings.Replace(crashRow(30, "0.0500"), `"month":12`, `"month":11`, 1) + `]}`
	tests := []struct {
		name   string
		rows   string
		limit  string
		code   int
		stderr string
	}{
		{name: "above, as a percentage", rows: rows, limit: "1.09%", code: ExitThreshold,
			stderr: "userPerceivedCrashRate for 2026-12-01 is above the limit of 1.09%: 0.0150"},
		{name: "above, as the metric's own value", rows: rows, limit: "0.0109", code: ExitThreshold, stderr: "above the limit of 0.0109"},
		// Only the newest day is judged: November 30 was 5%, December 1 is 1.5%.
		{name: "an older day above the limit does not fail", rows: rows, limit: "2%", code: ExitOK},
		{name: "equal is not above", rows: rows, limit: "1.5%", code: ExitOK},
		{name: "equal decimal percent", rows: `{"rows":[` + crashRow(1, "0.0047") + `]}`, limit: "0.47%", code: ExitOK},
		{name: "just above the limit", rows: `{"rows":[` + crashRow(1, "0.0047000000000000001") + `]}`, limit: "0.0047", code: ExitThreshold},
		{name: "no data is not a pass", rows: `{}`, limit: "1.09%", code: ExitError, stderr: "could not be checked"},
		{name: "single page keeps unknown fields", rows: `{"future":9007199254740993,"rows":[` + crashRow(1, "0.001") + `]}`, limit: "1%", code: ExitOK},
		{name: "invalid rate is not a pass", rows: `{"rows":[` + crashRow(1, "NaN") + `]}`, limit: "1%", code: ExitError, stderr: "NaN"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, srv := vitalsServer(t)
			f.on(crashQuery, 200, tt.rows)
			res := run(t, srv, "vitals", "crashes", "--fail-above", tt.limit)
			if res.code != tt.code || !strings.Contains(res.stderr, tt.stderr) {
				t.Errorf("exit %d, stderr %q; want exit %d with %q", res.code, res.stderr, tt.code, tt.stderr)
			}
			// The data is printed either way.
			if res.stdout != tt.rows+"\n" {
				t.Errorf("stdout = %q", res.stdout)
			}
		})
	}

	t.Run("each row of the newest day is judged", func(t *testing.T) {
		f, srv := vitalsServer(t)
		byVersion := func(version, rate string) string {
			return strings.Replace(crashRow(1, rate), `"metrics":`, `"dimensions":[{"dimension":"versionCode","int64Value":"`+version+`"}],"metrics":`, 1)
		}
		f.on(crashQuery, 200, `{"rows":[`+byVersion("42", "0.0010")+`,`+byVersion("43", "0.0300")+`]}`)
		res := run(t, srv, "vitals", "crashes", "--dimension", "versionCode", "--fail-above", "1.09%")
		if res.code != ExitThreshold || !strings.Contains(res.stderr, "0.0300, versionCode 43") || strings.Contains(res.stderr, "versionCode 42") {
			t.Errorf("exit %d, stderr %q", res.code, res.stderr)
		}
	})
}

func TestVitalsUsageErrorsMakeNoRequests(t *testing.T) {
	for name, args := range map[string][]string{
		"hourly with days":       {"vitals", "crashes", "--hourly", "--days", "3"},
		"hourly with from":       {"vitals", "crashes", "--hourly", "--from", "2026-11-01"},
		"hours without hourly":   {"vitals", "crashes", "--hours", "3"},
		"days with from":         {"vitals", "crashes", "--days", "3", "--from", "2026-11-01"},
		"zero days":              {"vitals", "crashes", "--days", "0"},
		"bad from":               {"vitals", "crashes", "--from", "yesterday"},
		"bad to":                 {"vitals", "crashes", "--to", "12/01/2026"},
		"bad limit":              {"vitals", "crashes", "--fail-above", "low"},
		"negative limit":         {"vitals", "crashes", "--fail-above", "-1"},
		"empty limit":            {"vitals", "crashes", "--fail-above="},
		"NaN limit":              {"vitals", "crashes", "--fail-above", "NaN"},
		"infinite limit":         {"vitals", "crashes", "--fail-above", "+Inf%"},
		"bad version code":       {"vitals", "crashes", "--version-code", "42 OR apiLevel = 1"},
		"paginate with token":    {"vitals", "crashes", "--paginate", "--page-token", "p2"},
		"threshold with token":   {"vitals", "crashes", "--fail-above", "1%", "--page-token", "p2"},
		"threshold blank token":  {"vitals", "crashes", "--fail-above", "1%", "--page-token="},
		"hourly on a daily set":  {"vitals", "slow-starts", "--hourly"},
		"positional argument":    {"vitals", "crashes", "now"},
		"unknown subcommand":     {"vitals", "crash"},
		"issues: bad type":       {"vitals", "issues", "--type", "freeze"},
		"issues: bad version":    {"vitals", "issues", "--version-code", "x"},
		"issues: zero days":      {"vitals", "issues", "--days", "0"},
		"reports: id with space": {"vitals", "reports", "--issue-id", "1 OR errorIssueId = 2"},
	} {
		t.Run(name, func(t *testing.T) {
			f, srv := vitalsServer(t)
			res := run(t, srv, args...)
			if res.code != ExitUsage {
				t.Errorf("exit %d, stderr %q", res.code, res.stderr)
			}
			f.assertCalls()
		})
	}
}

func TestVitalsWindowErrors(t *testing.T) {
	f, srv := vitalsServer(t)
	res := run(t, srv, "vitals", "crashes", "--from", "2027-01-01")
	if res.code != ExitUsage || !strings.Contains(res.stderr, "the newest data Google Play has is for 2026-12-01") {
		t.Errorf("exit %d, stderr %q", res.code, res.stderr)
	}
	f.assertCalls("GET " + crashSet) // no query was sent

	f, srv = newFakePlay(t)
	f.on("GET "+crashSet, 200, `{"name":"apps/com.example.app/crashRateMetricSet"}`)
	res = run(t, srv, "vitals", "crashes")
	if res.code != ExitError || !strings.Contains(res.stderr, "no daily data") {
		t.Errorf("exit %d, stderr %q", res.code, res.stderr)
	}
}

// The memory sets report percentiles of a size, daily only.
func TestVitalsMemory(t *testing.T) {
	f, srv := newFakePlay(t)
	set := vitalsPrefix + "/anonRssAndSwapMemoryUsageMetricSet"
	f.on("GET "+set, 200, freshnessJSON)
	f.on("POST "+set+":query", 200, `{"rows":[{"aggregationPeriod":"DAILY","startTime":{"year":2026,"month":12,"day":1,"timeZone":{"id":"America/Los_Angeles"}},`+
		`"dimensions":[{"dimension":"appState","stringValue":"FOREGROUND"}],`+
		`"metrics":[{"metric":"anonRssAndSwapMemoryUsageP50","decimalValue":{"value":"181000"}},{"metric":"anonRssAndSwapMemoryUsageP90","decimalValue":{"value":"262000"}},`+
		`{"metric":"anonRssAndSwapMemoryUsageP99","decimalValue":{"value":"410000"}},{"metric":"distinctUsers","decimalValue":{"value":"1200"}}]}]}`)

	res := run(t, srv, "vitals", "memory", "--dimension", "appState", "-o", "table")
	if res.code != ExitOK {
		t.Fatalf("exit %d: %s", res.code, res.stderr)
	}
	f.assertBody("POST "+set+":query", `{"metrics":["anonRssAndSwapMemoryUsageP50","anonRssAndSwapMemoryUsageP90","anonRssAndSwapMemoryUsageP99","distinctUsers"],`+
		`"dimensions":["appState"],`+dailyWindow+`}`)
	want := "START       appState    anonRssAndSwapMemoryUsageP50  anonRssAndSwapMemoryUsageP90  anonRssAndSwapMemoryUsageP99  distinctUsers\n" +
		"2026-12-01  FOREGROUND  181000                        262000                        410000                        1200\n"
	if res.stdout != want {
		t.Errorf("table:\n%s\nwant:\n%s", res.stdout, want)
	}

	// A limit works on a size as it does on a rate.
	res = run(t, srv, "vitals", "memory", "--metric", "anonRssAndSwapMemoryUsageP99", "--fail-above", "400000")
	if res.code != ExitThreshold || !strings.Contains(res.stderr, "anonRssAndSwapMemoryUsageP99") {
		t.Errorf("--fail-above: exit %d, stderr %q", res.code, res.stderr)
	}

	// There is no hourly memory data, so there is no --hourly to ask for it.
	f.calls = nil
	for _, command := range []string{"memory", "bitmap-memory"} {
		if res := run(t, srv, "vitals", command, "--hourly"); res.code != ExitUsage {
			t.Errorf("%s --hourly: exit %d, stderr %q", command, res.code, res.stderr)
		}
	}
	f.assertCalls()
}

func TestVitalsReleases(t *testing.T) {
	f, srv := newFakePlay(t)
	route := "GET " + vitalsPrefix + ":fetchReleaseFilterOptions"
	answer := `{"tracks":[{"displayName":"production","type":"Production","servingReleases":[{"displayName":"1.0.2 (20)","versionCodes":["20"]},{"displayName":"1.1.0","versionCodes":["24","25"]}]},` +
		`{"displayName":"beta","type":"Open testing"}]}`
	f.on(route, 200, answer)

	res := run(t, srv, "vitals", "releases")
	if res.code != ExitOK || res.stdout != answer+"\n" {
		t.Fatalf("exit %d, stdout %q, stderr %q", res.code, res.stdout, res.stderr)
	}
	f.assertCalls(route)

	res = run(t, srv, "vitals", "releases", "-o", "table")
	want := "TRACK       TYPE          RELEASE     VERSION CODES\n" +
		"production  Production    1.0.2 (20)  20\n" +
		"production  Production    1.1.0       24,25\n" +
		"beta        Open testing              \n"
	if res.stdout != want {
		t.Errorf("table:\n%s\nwant:\n%s", res.stdout, want)
	}
}

func TestAppsList(t *testing.T) {
	f, srv := newFakePlay(t)
	route := "GET /v1beta1/apps:search"
	f.on(route, 200, `{"apps":[{"name":"apps/com.example.app","packageName":"com.example.app","displayName":"Example"}],"nextPageToken":"p2"}`)
	f.on(route+"?pageToken=p2", 200, `{"apps":[{"name":"apps/com.example.other","packageName":"com.example.other","displayName":"Other App"}]}`)

	// No package is needed to ask which apps there are.
	res := runPkg(t, srv, "", "apps", "list", "--paginate", "-o", "table")
	if res.code != ExitOK {
		t.Fatalf("exit %d: %s", res.code, res.stderr)
	}
	want := "PACKAGE            TITLE\n" +
		"com.example.app    Example\n" +
		"com.example.other  Other App\n"
	if res.stdout != want {
		t.Errorf("table:\n%s\nwant:\n%s", res.stdout, want)
	}
	f.assertCalls(route, route+"?pageToken=p2")

	f.calls = nil
	f.on(route+"?pageSize=1", 200, `{}`)
	if res := run(t, srv, "apps", "list", "--page-size", "1"); res.code != ExitOK {
		t.Fatalf("--page-size: exit %d: %s", res.code, res.stderr)
	}
	f.assertCalls(route + "?pageSize=1")

	f.calls = nil
	for name, args := range map[string][]string{
		"zero page size":     {"apps", "list", "--page-size", "0"},
		"paginate and token": {"apps", "list", "--paginate", "--page-token", "p2"},
		"an argument":        {"apps", "list", "com.example.app"},
		"an unknown command": {"apps", "search"},
	} {
		if res := run(t, srv, args...); res.code != ExitUsage {
			t.Errorf("%s: exit %d, stderr %q", name, res.code, res.stderr)
		}
	}
	f.assertCalls()
}

// Vitals are reads, even though a metric query is a POST: the read-only
// policy allows them.
func TestVitalsAllowedUnderReadOnlyPolicy(t *testing.T) {
	f, srv := vitalsServer(t)
	f.on(crashQuery, 200, `{}`)
	f.on("GET "+vitalsPrefix+"/errorIssues:search", 200, `{}`)
	f.on("GET "+vitalsPrefix+":fetchReleaseFilterOptions", 200, `{}`)
	f.on("GET /v1beta1/apps:search", 200, `{}`)
	f.on("GET "+vitalsPrefix+"/bitmapMemoryUsageMetricSet", 200, freshnessJSON)
	f.on("POST "+vitalsPrefix+"/bitmapMemoryUsageMetricSet:query", 200, `{}`)
	for _, args := range [][]string{{"vitals", "crashes"}, {"vitals", "issues"}, {"vitals", "releases"}, {"vitals", "bitmap-memory"}, {"apps", "list"}} {
		if res := runPolicy(t, srv, "read-only", args...); res.code != ExitOK {
			t.Errorf("%v: exit %d: %s", args, res.code, res.stderr)
		}
	}
}

// The Reporting API is a different service: its requests go to its own
// root, and publishing requests do not.
func TestVitalsUseTheReportingAPI(t *testing.T) {
	publishing, srv := newFakePlay(t)
	reporting, reportingSrv := vitalsServer(t)
	reporting.on(crashQuery, 200, `{}`)
	setTestEnv(t, srv, testPkg)
	t.Setenv(EnvReportingBaseURL, reportingSrv.URL)
	var out, errOut strings.Builder
	if code := Run(t.Context(), "test", Streams{Out: &out, Err: &errOut}, []string{"vitals", "crashes"}); code != ExitOK {
		t.Fatalf("exit %d: %s", code, errOut.String())
	}
	publishing.assertCalls()
	reporting.assertCalls("GET "+crashSet, crashQuery)
}

func fixedClock() Streams {
	return Streams{Now: func() time.Time { return time.Date(2026, 12, 3, 14, 37, 12, 0, time.FixedZone("CET", 3600)) }}
}

func TestVitalsIssues(t *testing.T) {
	f, srv := newFakePlay(t)
	route := "GET " + vitalsPrefix + "/errorIssues:search"
	response := `{"errorIssues":[{"name":"apps/com.example.app/errorIssues/4c5d","type":"CRASH","cause":"java.lang.IllegalStateException",` +
		`"location":"com.example.app.MainActivity.onCreate","errorReportCount":"120","distinctUsers":"80","lastErrorReportTime":"2026-12-03T11:00:00Z",` +
		`"firstAppVersion":{"versionCode":"41"},"lastAppVersion":{"versionCode":"43"}}]}`
	f.on(route, 200, response)

	res := runStreams(t, srv, testPkg, fixedClock(), "vitals", "issues", "--type", "crash", "--version-code", "42", "--version-code", "43",
		"--user-perceived", "--filter", "apiLevel = 34", "--days", "7", "--order-by", "errorReportCount desc", "--sample", "--page-size", "20")
	if res.code != ExitOK {
		t.Fatalf("exit %d: %s", res.code, res.stderr)
	}
	// The interval is hour-aligned UTC: 14:37 CET is 13:37 UTC.
	f.assertCalls(route + "?filter=versionCode+%3D+42+OR+versionCode+%3D+43+AND+errorIssueType+%3D+CRASH+AND+isUserPerceived+AND+apiLevel+%3D+34" +
		"&interval.endTime.day=3&interval.endTime.hours=13&interval.endTime.month=12&interval.endTime.year=2026" +
		"&interval.startTime.day=26&interval.startTime.hours=13&interval.startTime.month=11&interval.startTime.year=2026" +
		"&orderBy=errorReportCount+desc&pageSize=20&sampleErrorReportLimit=1")
	if res.stdout != response+"\n" {
		t.Errorf("stdout = %q", res.stdout)
	}

	// With no flags nothing is sent but the path: Google's defaults apply.
	f.calls = nil
	res = run(t, srv, "vitals", "issues", "-o", "table")
	f.assertCalls(route)
	want := "ISSUE  TYPE   REPORTS  USERS  VERSIONS  LAST SEEN             CAUSE                            LOCATION\n" +
		"4c5d   CRASH  120      80     41-43     2026-12-03T11:00:00Z  java.lang.IllegalStateException  com.example.app.MainActivity.onCreate\n"
	if res.stdout != want {
		t.Errorf("table:\n%s\nwant:\n%s", res.stdout, want)
	}
}

func TestVitalsIssuesPaginate(t *testing.T) {
	f, srv := newFakePlay(t)
	route := "GET " + vitalsPrefix + "/errorIssues:search"
	f.on(route+"?filter=errorIssueType+%3D+ANR", 200, `{"errorIssues":[{"name":"a"}],"nextPageToken":"p2"}`)
	f.on(route+"?filter=errorIssueType+%3D+ANR&pageToken=p2", 200, `{"errorIssues":[{"name":"b"}]}`)
	res := run(t, srv, "vitals", "issues", "--type", "anr", "--paginate")
	if res.code != ExitOK || res.stdout != `{"errorIssues":[{"name":"a"},{"name":"b"}]}`+"\n" {
		t.Errorf("exit %d, stdout %q, stderr %q", res.code, res.stdout, res.stderr)
	}
}

func TestVitalsReports(t *testing.T) {
	f, srv := newFakePlay(t)
	route := "GET " + vitalsPrefix + "/errorReports:search"
	f.on(route, 200, `{"errorReports":[{"name":"apps/com.example.app/errorReports/r1","type":"CRASH","issue":"apps/com.example.app/errorIssues/4c5d",`+
		`"eventTime":"2026-12-03T11:00:00Z","appVersion":{"versionCode":"43"},"osVersion":{"apiLevel":"34"},`+
		`"deviceModel":{"marketingName":"Pixel 8","deviceId":{"buildBrand":"google","buildDevice":"shiba"}},`+
		`"reportText":"java.lang.IllegalStateException: boom\n  at com.example.app.MainActivity.onCreate(MainActivity.kt:42)"}]}`)
	res := run(t, srv, "vitals", "reports", "--issue-id", "4c5d", "--type", "non-fatal", "-o", "table")
	if res.code != ExitOK {
		t.Fatalf("exit %d: %s", res.code, res.stderr)
	}
	f.assertCalls(route + "?filter=errorIssueType+%3D+NON_FATAL+AND+errorIssueId+%3D+4c5d")
	want := "REPORT  TYPE   ISSUE  TIME                  VERSION  API  DEVICE   FIRST LINE\n" +
		"r1      CRASH  4c5d   2026-12-03T11:00:00Z  43       34   Pixel 8  java.lang.IllegalStateException: boom\n"
	if res.stdout != want {
		t.Errorf("table:\n%s\nwant:\n%s", res.stdout, want)
	}
}

func TestVitalsAnomalies(t *testing.T) {
	f, srv := newFakePlay(t)
	route := "GET " + vitalsPrefix + "/anomalies"
	f.on(route, 200, `{"anomalies":[{"name":"apps/com.example.app/anomalies/an1","metricSet":"apps/com.example.app/crashRateMetricSet",`+
		`"metric":{"metric":"crashRate","decimalValue":{"value":"0.0412"}},"dimensions":[{"dimension":"versionCode","int64Value":"43"},{"dimension":"apiLevel","stringValue":"34"}]}]}`)
	res := run(t, srv, "vitals", "anomalies", "--filter", `activeBetween("2026-11-01T00:00:00Z", UNBOUNDED)`, "-o", "table")
	if res.code != ExitOK {
		t.Fatalf("exit %d: %s", res.code, res.stderr)
	}
	f.assertCalls(route + "?filter=activeBetween%28%222026-11-01T00%3A00%3A00Z%22%2C+UNBOUNDED%29")
	want := "ANOMALY  METRIC SET          METRIC     VALUE   DIMENSIONS\n" +
		"an1      crashRateMetricSet  crashRate  0.0412  versionCode=43,apiLevel=34\n"
	if res.stdout != want {
		t.Errorf("table:\n%s\nwant:\n%s", res.stdout, want)
	}
}

// The raw api command reaches the Reporting API for paths under v1beta1/,
// and treats a metric query as the read it is.
func TestAPICommandReachesTheReportingAPI(t *testing.T) {
	f, srv := vitalsServer(t)
	f.on(crashQuery, 200, `{"rows":[]}`)

	res := run(t, srv, "api", "GET", "v1beta1/apps/{package}/crashRateMetricSet")
	if res.code != ExitOK || res.stdout != freshnessJSON+"\n" {
		t.Errorf("GET: exit %d, stdout %q, stderr %q", res.code, res.stdout, res.stderr)
	}
	res = run(t, srv, "api", "POST", "/v1beta1/apps/{package}/crashRateMetricSet:query", "--body", `{"metrics":["crashRate"]}`)
	if res.code != ExitOK {
		t.Errorf("query without --confirm: exit %d, stderr %q", res.code, res.stderr)
	}
	f.assertCalls("GET "+crashSet, crashQuery)

	// Anything else that is not a GET still needs --confirm.
	res = run(t, srv, "api", "POST", "v1beta1/apps/{package}/somethingElse")
	if res.code != ExitUsage || !strings.Contains(res.stderr, "--confirm") {
		t.Errorf("exit %d, stderr %q", res.code, res.stderr)
	}
}

// One token has to work for every service, so a service account asks for
// all their scopes: publishing, vitals, and read-only Cloud Storage for
// reports.
func TestServiceAccountTokenCoversEveryAPI(t *testing.T) {
	f, srv := vitalsServer(t)
	f.on(crashQuery, 200, `{}`)
	s := newSession(t, srv)
	key := writeServiceAccountKey(t, srv)
	if res := s.run("vitals", "crashes", "--service-account", key, "--package", testPkg); res.code != ExitOK {
		t.Fatalf("exit %d: %s", res.code, res.stderr)
	}
	form, err := url.ParseQuery(f.bodies["POST /token"])
	if err != nil {
		t.Fatal(err)
	}
	parts := strings.Split(form.Get("assertion"), ".")
	if len(parts) != 3 {
		t.Fatalf("token request carries no signed assertion: %q", f.bodies["POST /token"])
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		t.Fatal(err)
	}
	var claims struct {
		Scope string `json:"scope"`
	}
	if err := json.Unmarshal(payload, &claims); err != nil {
		t.Fatal(err)
	}
	if want := auth.Scope + " " + auth.ReportingScope + " " + auth.StorageScope; claims.Scope != want {
		t.Errorf("scope = %q, want %q", claims.Scope, want)
	}
}
