package cli

import (
	"context"
	"encoding/json"
	"net/http/httptest"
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

// watch runs `releases watch` with a sleep that returns at once and records
// the pauses.
func watch(t *testing.T, srv *httptest.Server, args ...string) (result, []time.Duration) {
	t.Helper()
	var sleeps []time.Duration
	streams := Streams{Sleep: func(_ context.Context, d time.Duration) error {
		sleeps = append(sleeps, d)
		return nil
	}}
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

	res, _ := watch(t, srv, "--crash-rate-above", "1%", "--halt", "--confirm")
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
	if r := watchOutput(t, res.stdout); r.Result != watchHalted || len(r.Halt) == 0 {
		t.Errorf("result = %+v", r)
	}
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
	res := runPolicy(t, srv, "read-only", "releases", "watch", "--track", "production", "--crash-rate-above", "1%", "--duration", "30m")
	if res.code != ExitOK {
		t.Fatalf("exit %d: %s", res.code, res.stderr)
	}
}
