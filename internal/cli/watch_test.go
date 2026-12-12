package cli

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

const (
	anrSet   = vitalsPrefix + "/anrRateMetricSet"
	anrQuery = "POST " + anrSet + ":query"

	productionTrack = "GET " + editPath + "/tracks/production"
	productionPut   = "PUT " + editPath + "/tracks/production"
	stagedTrack     = `{"track":"production","releases":[` +
		`{"name":"2.1","status":"inProgress","userFraction":0.1,"versionCodes":["42"]},` +
		`{"name":"2.0","status":"completed","versionCodes":["41"]}]}`
)

// hourRow is one row of an hourly response for an hour of December 3, 2026.
func hourRow(metric string, hour int, rate, users string) string {
	return `{"aggregationPeriod":"HOURLY","startTime":{"year":2026,"month":12,"day":3,"hours":` + strconv.Itoa(hour) + `,"timeZone":{"id":"UTC"}},` +
		`"metrics":[{"metric":"` + metric + `","decimalValue":{"value":"` + rate + `"}},{"metric":"distinctUsers","decimalValue":{"value":"` + users + `"}}]}`
}

func rows(r ...string) string { return `{"rows":[` + strings.Join(r, ",") + `]}` }

func watchServer(t *testing.T) (*fakePlay, *httptest.Server) {
	t.Helper()
	f, srv := newFakePlay(t)
	f.on(productionTrack, 200, stagedTrack)
	f.on("GET "+crashSet, 200, freshnessJSON)
	f.on("GET "+anrSet, 200, freshnessJSON)
	return f, srv
}

// watch records pauses and advances a fake clock instead of sleeping.
func watch(t *testing.T, srv *httptest.Server, args ...string) (result, []time.Duration) {
	t.Helper()
	var sleeps []time.Duration
	var now time.Time
	streams := Streams{
		Now: func() time.Time { return now },
		Sleep: func(_ context.Context, d time.Duration) error {
			sleeps = append(sleeps, d)
			now = now.Add(d)
			return nil
		},
	}
	res := runStreams(t, srv, testPkg, streams, append([]string{"releases", "watch", "--track", "production"}, args...)...)
	return res, sleeps
}

func watchOutput(t *testing.T, stdout string) watchResult {
	t.Helper()
	var r watchResult
	if err := json.Unmarshal([]byte(stdout), &r); err != nil {
		t.Fatalf("stdout is not a watch result: %q", stdout)
	}
	return r
}

func TestReleasesWatchPasses(t *testing.T) {
	f, srv := watchServer(t)
	f.on(crashQuery, 200, rows(hourRow("userPerceivedCrashRate", 11, "0.004", "900"), hourRow("userPerceivedCrashRate", 12, "0.006", "1200")))

	res, sleeps := watch(t, srv, "--crash-rate-above", "1%", "--duration", "2h")
	if res.code != ExitOK {
		t.Fatalf("exit %d: %s", res.code, res.stderr)
	}
	// Checks at the start, after one hour and after two: then the duration
	// is up.
	if len(sleeps) != 2 || sleeps[0] != time.Hour {
		t.Errorf("sleeps = %v", sleeps)
	}
	// The release is read in a temporary edit, and nothing is changed.
	f.assertCalls(
		"POST "+appPrefix+"/edits", productionTrack, "DELETE "+editPath,
		"GET "+crashSet, crashQuery,
		"GET "+crashSet, crashQuery,
		"GET "+crashSet, crashQuery,
	)
	// Hourly, for the release's version codes only, ending at the newest
	// data.
	f.assertBody(crashQuery, `{"timelineSpec":{"aggregationPeriod":"HOURLY",`+
		`"startTime":{"year":2026,"month":12,"day":3,"hours":7,"timeZone":{"id":"UTC"}},`+
		`"endTime":{"year":2026,"month":12,"day":3,"hours":13,"timeZone":{"id":"UTC"}}},`+
		`"metrics":["userPerceivedCrashRate","distinctUsers"],"filter":"versionCode = 42"}`)
	r := watchOutput(t, res.stdout)
	if r.Result != watchPassed || len(r.Checks) != 1 || r.Checks[0].Value != "0.006" || r.Checks[0].Hour != "2026-12-03 12:00" || r.Checks[0].OverLimit {
		t.Errorf("result = %+v", r)
	}
	if !strings.Contains(res.stderr, `Watching release "2.1" on production (inProgress, version code 42 at 10%)`) {
		t.Errorf("stderr = %q", res.stderr)
	}
}

func TestReleasesWatchChecksAtTheDeadline(t *testing.T) {
	for _, tc := range []struct {
		duration string
		sleeps   []time.Duration
	}{
		{"30m", []time.Duration{30 * time.Minute}},
		{"90m", []time.Duration{time.Hour, 30 * time.Minute}},
	} {
		t.Run(tc.duration, func(t *testing.T) {
			f, srv := watchServer(t)
			calls := []string{"POST " + appPrefix + "/edits", productionTrack, "DELETE " + editPath}
			for range tc.sleeps {
				f.then(crashQuery, 200, rows(hourRow("userPerceivedCrashRate", 11, "0.001", "900")))
				calls = append(calls, "GET "+crashSet, crashQuery)
			}
			f.on(crashQuery, 200, rows(hourRow("userPerceivedCrashRate", 12, "0.05", "1200")))
			res, sleeps := watch(t, srv, "--crash-rate-above", "1%", "--duration", tc.duration)
			if res.code != ExitThreshold || !slices.Equal(sleeps, tc.sleeps) {
				t.Fatalf("exit %d, sleeps %v: %s", res.code, sleeps, res.stderr)
			}
			f.assertCalls(append(calls, "GET "+crashSet, crashQuery)...)
		})
	}
}

func TestReleasesWatchCatchesHoursBetweenPolls(t *testing.T) {
	f, srv := watchServer(t)
	row := func(hour int, rate, users string) string {
		return hourRow("userPerceivedCrashRate", hour, rate, users)
	}
	// The high rate before the initial sample must not trigger a halt.
	f.then(crashQuery, 200, rows(row(11, "0.08", "1200"), row(12, "0.001", "1200")))
	f.then("GET "+crashSet, 200, freshnessJSON)
	f.on("GET "+crashSet, 200, strings.Replace(freshnessJSON, `"hours":13`, `"hours":21`, 1))
	// The first new hour exceeds the limit but has too few users. The
	// next one exceeds it with enough users, even though the latest is OK.
	f.on(crashQuery, 200, rows(row(20, "0.001", "1200"), row(14, "0.05", "1200"), row(13, "0.1", "10")))
	res, sleeps := watch(t, srv, "--crash-rate-above", "1%", "--min-users", "100", "--duration", "24h", "--interval", "8h")
	if res.code != ExitThreshold || !slices.Equal(sleeps, []time.Duration{8 * time.Hour}) {
		t.Fatalf("exit %d, sleeps %v: %s", res.code, sleeps, res.stderr)
	}
	r := watchOutput(t, res.stdout)
	if len(r.Checks) != 1 || r.Checks[0].Hour != "2026-12-03 14:00" || r.Checks[0].Value != "0.05" {
		t.Errorf("result = %+v", r)
	}
	f.assertCalls("POST "+appPrefix+"/edits", productionTrack, "DELETE "+editPath,
		"GET "+crashSet, crashQuery, "GET "+crashSet, crashQuery)
	f.assertBody(crashQuery, `{"timelineSpec":{"aggregationPeriod":"HOURLY",`+
		`"startTime":{"year":2026,"month":12,"day":3,"hours":13,"timeZone":{"id":"UTC"}},`+
		`"endTime":{"year":2026,"month":12,"day":3,"hours":21,"timeZone":{"id":"UTC"}}},`+
		`"metrics":["userPerceivedCrashRate","distinctUsers"],"filter":"versionCode = 42"}`)
}

func TestReleasesWatchFirstDataAfterEmptyCheck(t *testing.T) {
	for _, tc := range []struct {
		name string
		end  int
		code int
	}{
		{"ignore old spike", 13, ExitOK},
		{"catch new spike", 15, ExitThreshold},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, srv := watchServer(t)
			f.then("GET "+crashSet, 200, freshnessJSON)
			f.on("GET "+crashSet, 200, strings.Replace(freshnessJSON, `"hours":13`, `"hours":`+strconv.Itoa(tc.end), 1))
			f.then(crashQuery, 200, `{}`)
			f.then(crashQuery, 200, `{}`)
			// Both hours arrive together, newest first on a separate page.
			newest := hourRow("userPerceivedCrashRate", tc.end-1, "0.001", "1200")
			spike := hourRow("userPerceivedCrashRate", tc.end-2, "0.05", "1200")
			f.then(crashQuery, 200, `{"rows":[`+newest+`],"nextPageToken":"more"}`)
			f.on(crashQuery, 200, rows(spike))
			res, _ := watch(t, srv, "--crash-rate-above", "1%", "--duration", "2h")
			if res.code != tc.code {
				t.Fatalf("exit %d, want %d: %s", res.code, tc.code, res.stderr)
			}
			f.assertCalls("POST "+appPrefix+"/edits", productionTrack, "DELETE "+editPath,
				"GET "+crashSet, crashQuery, "GET "+crashSet, crashQuery, "GET "+crashSet, crashQuery, crashQuery)
		})
	}
}

func TestReleasesWatchRechecksRecentHours(t *testing.T) {
	row := func(hour int, rate, users string) string {
		return hourRow("userPerceivedCrashRate", hour, rate, users)
	}
	for name, middle := range map[string]string{
		"missing hour":  rows(row(14, "0.001", "1200")),
		"too few users": rows(row(13, "0.05", "10")),
		"revised rate":  rows(row(13, "0.001", "1200"), row(14, "0.001", "1200")),
	} {
		t.Run(name, func(t *testing.T) {
			f, srv := watchServer(t)
			f.then("GET "+crashSet, 200, freshnessJSON)
			f.on("GET "+crashSet, 200, strings.Replace(freshnessJSON, `"hours":13`, `"hours":15`, 1))
			f.then(crashQuery, 200, rows(row(12, "0.001", "1200")))
			f.then(crashQuery, 200, middle)
			f.on(crashQuery, 200, rows(row(13, "0.05", "1200"), row(14, "0.001", "1200")))
			res, sleeps := watch(t, srv, "--crash-rate-above", "1%", "--min-users", "100", "--duration", "2h")
			if res.code != ExitThreshold || len(sleeps) != 2 || watchOutput(t, res.stdout).Checks[0].Hour != "2026-12-03 13:00" {
				t.Fatalf("exit %d, sleeps %v: %s", res.code, sleeps, res.stderr)
			}
			f.assertCalls("POST "+appPrefix+"/edits", productionTrack, "DELETE "+editPath,
				"GET "+crashSet, crashQuery, "GET "+crashSet, crashQuery, "GET "+crashSet, crashQuery)
		})
	}
}

func TestReleasesWatchIncompleteFinalPoll(t *testing.T) {
	for _, tc := range []struct {
		name, rate   string
		status, code int
	}{
		{"failure cannot pass", "0.001", 503, ExitAPI},
		{"quota cannot pass", "0.001", 429, ExitAPI},
		{"known breach still counts", "0.05", 503, ExitThreshold},
		{"page cycle cannot pass", "0.001", 200, ExitError},
		{"page cycle cannot hide a breach", "0.05", 200, ExitThreshold},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, srv := watchServer(t)
			f.then(crashQuery, 200, rows(hourRow("userPerceivedCrashRate", 11, "0.001", "1200")))
			newHour := hourRow("userPerceivedCrashRate", 12, tc.rate, "1200")
			f.then(crashQuery, 200, `{"rows":[`+newHour+`],"nextPageToken":"more"}`)
			if tc.status == 200 {
				f.then(crashQuery, 200, `{"nextPageToken":"more"}`)
				f.on(crashQuery, 400, `{}`)
			} else {
				f.on(crashQuery, tc.status, `{"error":{"message":"Try again"}}`)
			}
			res, _ := watch(t, srv, "--crash-rate-above", "1%", "--duration", "1h")
			if res.code != tc.code || strings.Contains(res.stdout, watchPassed) {
				t.Fatalf("exit %d, want %d: %s, %s", res.code, tc.code, res.stdout, res.stderr)
			}
			f.assertCalls("POST "+appPrefix+"/edits", productionTrack, "DELETE "+editPath,
				"GET "+crashSet, crashQuery, "GET "+crashSet, crashQuery, crashQuery)
		})
	}
}

func TestReleasesWatchRetriesIncompleteFirstData(t *testing.T) {
	f, srv := watchServer(t)
	f.then(crashQuery, 200, `{}`)
	// The partial page cannot establish which hour is the newest.
	old := hourRow("userPerceivedCrashRate", 11, "0.001", "1200")
	f.then(crashQuery, 200, `{"rows":[`+old+`],"nextPageToken":"more"}`)
	f.then(crashQuery, 503, `{"error":{"message":"Try again"}}`)
	f.on(crashQuery, 200, rows(old, hourRow("userPerceivedCrashRate", 12, "0.05", "1200")))
	res, _ := watch(t, srv, "--crash-rate-above", "1%", "--duration", "2h")
	if res.code != ExitThreshold || watchOutput(t, res.stdout).Checks[0].Hour != "2026-12-03 12:00" {
		t.Fatalf("exit %d: %s", res.code, res.stderr)
	}
	f.assertCalls("POST "+appPrefix+"/edits", productionTrack, "DELETE "+editPath,
		"GET "+crashSet, crashQuery, "GET "+crashSet, crashQuery, crashQuery, "GET "+crashSet, crashQuery)
}

func TestReleasesWatchStopsAtTheLimit(t *testing.T) {
	f, srv := watchServer(t)
	f.then(crashQuery, 200, rows(hourRow("userPerceivedCrashRate", 11, "0.004", "900")))
	f.on(crashQuery, 200, rows(hourRow("userPerceivedCrashRate", 12, "0.021", "1200")))
	f.on(anrQuery, 200, rows(hourRow("userPerceivedAnrRate", 12, "0.001", "1200")))

	res, sleeps := watch(t, srv, "--crash-rate-above", "0.0109", "--anr-rate-above", "0.47%", "--duration", "24h")
	if res.code != ExitThreshold {
		t.Fatalf("exit %d, want %d: %s", res.code, ExitThreshold, res.stderr)
	}
	if len(sleeps) != 1 {
		t.Errorf("the watch must stop at the first check over the limit: sleeps = %v", sleeps)
	}
	if !strings.Contains(res.stderr, "userPerceivedCrashRate 0.021 for 2026-12-03 12:00 is above the limit of 0.0109") {
		t.Errorf("stderr = %q", res.stderr)
	}
	r := watchOutput(t, res.stdout)
	if r.Result != watchLimitExceeded || !r.Checks[0].OverLimit || r.Checks[1].OverLimit {
		t.Errorf("result = %+v", r)
	}
	for _, call := range f.calls {
		if strings.HasPrefix(call, "PUT ") {
			t.Errorf("without --halt nothing may change: %v", f.calls)
		}
	}
}

func TestReleasesWatchHalts(t *testing.T) {
	f, srv := watchServer(t)
	f.on(productionPut, 200, `{"track":"production","releases":[{"name":"2.1","status":"halted","userFraction":0.1,"versionCodes":["42"]}]}`)
	f.on(crashQuery, 200, rows(hourRow("userPerceivedCrashRate", 12, "0.05", "1200")))
	// Once a breach is known, another query must not delay or prevent the halt.
	f.on(anrQuery, 400, `{"error":{"code":400,"message":"invalid query","status":"INVALID_ARGUMENT"}}`)

	res, _ := watch(t, srv, "--crash-rate-above", "1%", "--anr-rate-above", "0.47%", "--halt", "--confirm")
	if res.code != ExitThreshold {
		t.Fatalf("exit %d: %s", res.code, res.stderr)
	}
	f.assertCalls(
		// Find the release.
		"POST "+appPrefix+"/edits", productionTrack, "DELETE "+editPath,
		// Rehearse the halt.
		"POST "+appPrefix+"/edits", productionTrack, productionPut, "POST "+editPath+":validate", "DELETE "+editPath,
		// Watch.
		"GET "+crashSet, crashQuery,
		// Halt.
		"POST "+appPrefix+"/edits", productionTrack, productionPut, "POST "+editPath+":commit",
	)
	// Only the watched release is sent, halted.
	f.assertBody(productionPut, `{"track":"production","releases":[{"name":"2.1","status":"halted","userFraction":0.1,"versionCodes":["42"]}]}`)
	if !strings.Contains(res.stderr, "the release was halted") {
		t.Errorf("stderr = %q", res.stderr)
	}
	if r := watchOutput(t, res.stdout); r.Result != watchHalted || len(r.Halt) == 0 || len(r.Checks) != 2 || r.Checks[1].Value != "" {
		t.Errorf("result = %+v", r)
	}
}

func TestReleasesWatchDoesNotHaltAtExactLimit(t *testing.T) {
	f, srv := watchServer(t)
	f.on(productionPut, 200, `{"track":"production"}`)
	f.on(anrQuery, 200, rows(hourRow("userPerceivedAnrRate", 12, "0.0047", "1200")))
	res, _ := watch(t, srv, "--anr-rate-above", "0.47%", "--duration", "30m", "--halt", "--confirm")
	if res.code != ExitOK || watchOutput(t, res.stdout).Result != watchPassed {
		t.Fatalf("exit %d: %s", res.code, res.stderr)
	}
	f.assertCalls(
		"POST "+appPrefix+"/edits", productionTrack, "DELETE "+editPath,
		"POST "+appPrefix+"/edits", productionTrack, productionPut, "POST "+editPath+":validate", "DELETE "+editPath,
		"GET "+anrSet, anrQuery, "GET "+anrSet, anrQuery,
	)
}

func TestReleasesWatchRefusesToHaltChangedRelease(t *testing.T) {
	for _, tc := range []struct {
		name            string
		changed         string
		beforeRehearsal bool
	}{
		{"replaced before rehearsal", `{"status":"inProgress","versionCodes":["43","42"]}`, true},
		{"retained code", `{"status":"inProgress","versionCodes":["43","42"]}`, false},
		{"completed", `{"status":"completed","versionCodes":["42"]}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, srv := watchServer(t)
			f.then(productionTrack, 200, stagedTrack)
			calls := []string{"POST " + appPrefix + "/edits", productionTrack, "DELETE " + editPath}
			if !tc.beforeRehearsal {
				f.then(productionTrack, 200, stagedTrack)
				calls = append(calls, "POST "+appPrefix+"/edits", productionTrack, productionPut,
					"POST "+editPath+":validate", "DELETE "+editPath, "GET "+crashSet, crashQuery)
			}
			f.on(productionTrack, 200, `{"track":"production","releases":[`+tc.changed+`]}`)
			f.on(productionPut, 200, `{"track":"production"}`)
			f.on(crashQuery, 200, rows(hourRow("userPerceivedCrashRate", 12, "0.05", "1200")))
			res, _ := watch(t, srv, "--version-code", "42", "--crash-rate-above", "1%", "--halt", "--confirm")
			if res.code != ExitError || !strings.Contains(res.stderr, "refusing to halt") {
				t.Errorf("exit %d: %s", res.code, res.stderr)
			}
			// Only the earlier rehearsal, if any, may send a PUT.
			f.assertCalls(append(calls, "POST "+appPrefix+"/edits", productionTrack, "DELETE "+editPath)...)
		})
	}
}

func TestReleasesWatchHaltsReorderedBuilds(t *testing.T) {
	f, srv := watchServer(t)
	initial := `{"track":"production","releases":[{"status":"inProgress","versionCodes":["42","43"],"userFraction":0.1}]}`
	f.then(productionTrack, 200, initial)
	f.then(productionTrack, 200, initial)
	f.on(productionTrack, 200, `{"track":"production","releases":[{"status":"inProgress","versionCodes":["43","42"],"userFraction":0.2,"extra":true}]}`)
	f.on(productionPut, 200, `{"track":"production"}`)
	f.on(anrQuery, 200, rows(hourRow("userPerceivedAnrRate", 12, "0.05", "1200")))
	res, _ := watch(t, srv, "--anr-rate-above", "0.47%", "--halt", "--confirm")
	if res.code != ExitThreshold || watchOutput(t, res.stdout).Result != watchHalted {
		t.Fatalf("exit %d: %s", res.code, res.stderr)
	}
	// Keep the latest fraction, order and unknown fields.
	f.assertBody(productionPut, `{"track":"production","releases":[{"status":"halted","versionCodes":["43","42"],"userFraction":0.2,"extra":true}]}`)
}

func TestReleasesWatchHaltDryRun(t *testing.T) {
	f, srv := watchServer(t)
	f.on(productionPut, 200, `{"track":"production"}`)
	f.on(crashQuery, 200, rows(hourRow("userPerceivedCrashRate", 12, "0.05", "1200")))

	res, _ := watch(t, srv, "--crash-rate-above", "1%", "--halt", "--dry-run")
	if res.code != ExitThreshold {
		t.Fatalf("exit %d: %s", res.code, res.stderr)
	}
	for _, call := range f.calls {
		if strings.HasSuffix(call, ":commit") {
			t.Errorf("a dry run committed: %v", f.calls)
		}
	}
	if r := watchOutput(t, res.stdout); r.Result != watchHaltValidated {
		t.Errorf("result = %+v", r)
	}
}

// A missing permission shows up before the watch, not hours later when the
// halt is needed.
func TestReleasesWatchRehearsalFailureStopsBeforeWatching(t *testing.T) {
	f, srv := watchServer(t)
	f.on(productionPut, 403, `{"error":{"code":403,"message":"The caller does not have permission","status":"PERMISSION_DENIED"}}`)

	res, sleeps := watch(t, srv, "--crash-rate-above", "1%", "--halt", "--confirm")
	if res.code == ExitOK || res.code == ExitThreshold {
		t.Fatalf("exit %d: %s", res.code, res.stderr)
	}
	if !strings.Contains(res.stderr, "the watch did not start") {
		t.Errorf("stderr = %q", res.stderr)
	}
	for _, call := range f.calls {
		if strings.Contains(call, "MetricSet") {
			t.Errorf("watched after a failed rehearsal: %v", f.calls)
		}
	}
	if len(sleeps) != 0 {
		t.Errorf("sleeps = %v", sleeps)
	}
}

// No data, or too few users, is not a pass.
func TestReleasesWatchNeverChecked(t *testing.T) {
	for name, tt := range map[string]struct {
		response string
		args     []string
		note     string
	}{
		"no data":       {response: `{}`, note: "no hourly data for this release yet"},
		"too few users": {response: rows(hourRow("userPerceivedCrashRate", 12, "0.5", "8")), args: []string{"--min-users", "100"}, note: "8 users, fewer than --min-users 100"},
	} {
		t.Run(name, func(t *testing.T) {
			f, srv := watchServer(t)
			f.on(crashQuery, 200, tt.response)
			res, _ := watch(t, srv, append([]string{"--crash-rate-above", "1%", "--duration", "1h"}, tt.args...)...)
			if res.code != ExitError {
				t.Fatalf("exit %d: %s", res.code, res.stderr)
			}
			if !strings.Contains(res.stderr, tt.note) || !strings.Contains(res.stderr, "was never checked") {
				t.Errorf("stderr = %q", res.stderr)
			}
			if r := watchOutput(t, res.stdout); r.Result != "notChecked" {
				t.Errorf("result = %+v", r)
			}
		})
	}
}

func TestReleasesWatchUsage(t *testing.T) {
	for _, args := range [][]string{
		{},
		{"--crash-rate-above", "lots"},
		{"--crash-rate-above", "NaN", "--halt", "--confirm"},
		{"--crash-rate-above", "1%", "--anr-rate-above", "Inf"},
		{"--crash-rate-above", "1%", "--anr-rate-above="},
		{"--crash-rate-above", "1%", "--version-code=", "--halt", "--confirm"},
		{"--crash-rate-above", "1%", "--version-code", "bad"},
		{"--crash-rate-above", "1%", "--confirm"},
		{"--crash-rate-above", "1%", "--halt", "--confirm", "--dry-run"},
		{"--crash-rate-above", "1%", "--interval", "1m"},
		{"--crash-rate-above", "1%", "--duration", "0"},
	} {
		f, srv := watchServer(t)
		res, _ := watch(t, srv, args...)
		if res.code != ExitUsage {
			t.Errorf("%v: exit %d (%s)", args, res.code, res.stderr)
		}
		if len(f.calls) != 0 {
			t.Errorf("%v: made API calls: %v", args, f.calls)
		}
	}
}

// Watching only reads, so a read-only policy allows it.
func TestReleasesWatchUnderReadOnlyPolicy(t *testing.T) {
	f, srv := watchServer(t)
	f.on(crashQuery, 200, rows(hourRow("userPerceivedCrashRate", 12, "0.001", "1200")))
	res := runPolicy(t, srv, "read-only", "releases", "watch", "--track", "production", "--crash-rate-above", "1%", "--duration", "1ms")
	if res.code != ExitOK {
		t.Fatalf("exit %d: %s", res.code, res.stderr)
	}

	// Refuse the rehearsal before opening even the first temporary edit.
	f.calls = nil
	res = runPolicy(t, srv, "read-only", "releases", "watch", "--track", "production", "--crash-rate-above", "1%", "--halt", "--dry-run")
	if res.code != ExitPolicy {
		t.Fatalf("exit %d: %s", res.code, res.stderr)
	}
	f.assertCalls()
}
