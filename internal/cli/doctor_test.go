package cli

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/dtkachuk28/playship/internal/auth"
)

const doctorRead = "GET " + appPrefix + "/deviceTierConfigs?pageSize=1"

func doctorChecks(t *testing.T, res result, wantCode int) map[string]doctorCheck {
	t.Helper()
	if res.code != wantCode {
		t.Fatalf("exit %d, want %d: %s %s", res.code, wantCode, res.stdout, res.stderr)
	}
	var r doctorReport
	if err := json.Unmarshal([]byte(res.stdout), &r); err != nil || r.OK != (wantCode == ExitOK) {
		t.Fatalf("bad doctor report: %s (%v)", res.stdout, err)
	}
	for _, secret := range []string{"test-token", "sensitive-value", "ci@test-project", "key.json", "PRIVATE KEY"} {
		if strings.Contains(res.stdout+res.stderr, secret) {
			t.Errorf("output includes %q", secret)
		}
	}
	checks := make(map[string]doctorCheck)
	for _, c := range r.Checks {
		checks[c.Name] = c
	}
	return checks
}

func TestDoctorReadOnly(t *testing.T) {
	f, srv := newFakePlay(t)
	f.on(doctorRead, 200, `{}`)
	checks := doctorChecks(t, runPolicy(t, srv, "read-only", "doctor"), ExitOK)
	if checks["policy"].Detail != "read-only" || checks["package"].Detail != testPkg ||
		checks["credentials"].Detail != "access-token-env" || checks["publisher"].Status != "ok" {
		t.Errorf("checks = %+v", checks)
	}
	f.assertCalls(doctorRead)
}

func TestDoctorOffline(t *testing.T) {
	f, srv := newFakePlay(t)
	s := newSession(t, srv)
	s.cfg = writeFile(t, "config.json", `{"default_profile":"ci","profiles":{"ci":{"key_command":"exit 1","policy":"read-only","package":"com.example.app"}}}`)
	s.extraEnv = map[string]string{EnvPolicy: "dry-run"}
	checks := doctorChecks(t, s.run("doctor", "--offline"), ExitOK)
	if checks["profile"].Detail != "ci" || checks["policy"].Detail != "read-only" ||
		checks["package"].Detail != testPkg || checks["credentials"].Status != "skipped" || checks["publisher"].Status != "skipped" {
		t.Errorf("checks = %+v", checks)
	}
	// An offline check must not even try to load the named credential file.
	res := s.run("doctor", "--offline", "--service-account", "missing.json", "-o", "table")
	if res.code != ExitOK || !strings.Contains(res.stdout, "skipped") || !strings.Contains(res.stdout, testPkg) {
		t.Errorf("offline table: %+v", res)
	}
	f.assertCalls()
}

func TestDoctorLocalFailures(t *testing.T) {
	f, srv := newFakePlay(t)
	if res := run(t, srv, "doctor", "--offline", "--vitals"); res.code != ExitUsage || res.stdout != "" {
		t.Errorf("incompatible flags: %+v", res)
	}
	for name, res := range map[string]result{
		"policy":  runPolicy(t, srv, "typo", "doctor"),
		"profile": run(t, srv, "doctor", "--profile", "unknown"),
		"package": runPkg(t, srv, "", "doctor", "--service-account", "missing.json"),
	} {
		checks := doctorChecks(t, res, ExitUsage)
		if checks[name].Status != "failed" {
			t.Errorf("expected %s failure, got %+v", name, checks)
		}
	}
	s := newSession(t, srv)
	s.extraEnv = map[string]string{EnvPackage: testPkg, auth.EnvServiceAccountJSON: `{"type":"sensitive-value"}`}
	if checks := doctorChecks(t, s.run("doctor", "--vitals"), ExitAuth); checks["credentials"].Status != "failed" {
		t.Errorf("checks = %+v", checks)
	}
	s.cfg = writeFile(t, "config.json", "{")
	if checks := doctorChecks(t, s.run("doctor"), ExitError); checks["profile"].Status != "failed" {
		t.Errorf("checks = %+v", checks)
	}
	f.assertCalls()
}

func TestDoctorOAuth(t *testing.T) {
	f, srv := newFakePlay(t)
	key := writeServiceAccountKey(t, srv)
	args := []string{"doctor", "--vitals", "--service-account", key, "--debug"}
	f.then("POST /token", 400, `{"error":"invalid_grant","error_description":"sensitive-value"}`)
	if checks := doctorChecks(t, run(t, srv, args...), ExitAuth); checks["credentials"].Status != "failed" {
		t.Errorf("checks = %+v", checks)
	}
	f.assertCalls("POST /token")
	f.on(doctorRead, 200, `{}`)
	f.on("GET "+crashSet, 200, `{}`)
	checks := doctorChecks(t, run(t, srv, args...), ExitOK)
	if checks["credentials"].Detail != "flag" || checks["vitals"].Status != "ok" {
		t.Errorf("checks = %+v", checks)
	}
	f.assertCalls("POST /token", "POST /token", doctorRead, "GET "+crashSet)
}

func TestDoctorAccessFailures(t *testing.T) {
	for _, tc := range []struct {
		name    string
		status  int
		message string
		code    int
		hint    string
	}{
		{"token", 401, "unauthenticated", ExitAuth, "token"},
		{"permission", 403, "The caller does not have permission", ExitAuth, "permissions"},
		{"quota", 403, "Quota exceeded", ExitAPI, "Quota"},
		{"missing", 404, "not found", ExitAPI, "package"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, srv := newFakePlay(t)
			f.on(doctorRead, tc.status, `{"error":{"message":"`+tc.message+` sensitive-value"}}`)
			checks := doctorChecks(t, run(t, srv, "doctor", "--debug"), tc.code)
			if c := checks["publisher"]; c.Status != "failed" || !strings.Contains(c.Detail, tc.hint) {
				t.Errorf("publisher = %+v", c)
			}
			f.assertCalls(doctorRead)
		})
	}
}

func TestDoctorEmptyDeviceTierList(t *testing.T) {
	f, srv := newFakePlay(t)
	f.then(doctorRead, 200, "")
	f.then(doctorRead, 200, " \n")
	f.on(doctorRead, 204, "")
	if res := run(t, srv, "auth", "status", "--validate"); res.code != ExitOK || !strings.Contains(res.stdout, `"app_access":true`) {
		t.Fatalf("empty list: %+v", res)
	}
	doctorChecks(t, run(t, srv, "doctor"), ExitOK)
	doctorChecks(t, run(t, srv, "doctor"), ExitOK)
	f.assertCalls(doctorRead, doctorRead, doctorRead)
}

func TestDoctorRejectsUnexpectedSuccessBodies(t *testing.T) {
	f, srv := newFakePlay(t)
	f.on(doctorRead, 200, `<html>Sign in: sensitive-value</html>`)
	f.on("GET "+crashSet, 200, `null`)
	checks := doctorChecks(t, run(t, srv, "doctor", "--vitals"), ExitError)
	if checks["publisher"].Status != "failed" || checks["vitals"].Status != "failed" {
		t.Errorf("checks = %+v", checks)
	}
	f.assertCalls(doctorRead, "GET "+crashSet)
}

func TestDoctorRedactsDebugPaths(t *testing.T) {
	f, srv := newFakePlay(t)
	s := newSession(t, srv)
	const prefix = "/sensitive-value"
	s.extraEnv = map[string]string{
		EnvPackage: testPkg, auth.EnvAccessToken: "test-token", EnvDebug: "1",
		EnvBaseURL: srv.URL + prefix, EnvReportingBaseURL: srv.URL + prefix,
	}
	read := strings.Replace(doctorRead, "GET ", "GET "+prefix, 1)
	f.on(read, 200, `{}`)
	f.on("GET "+prefix+crashSet, 403, `{"error":{"message":"API is disabled"}}`)
	doctorChecks(t, s.run("doctor", "--vitals"), ExitAuth)
	f.assertCalls(read, "GET "+prefix+crashSet)
}

func TestDoctorIndependentAPIs(t *testing.T) {
	f, srv := newFakePlay(t)
	f.on(doctorRead, 404, `{}`)
	f.on("GET "+crashSet, 403, `{"error":{"message":"API is disabled sensitive-value"}}`)
	checks := doctorChecks(t, run(t, srv, "doctor", "--vitals"), ExitAPI)
	if checks["publisher"].Status != "failed" || checks["vitals"].Status != "failed" || !strings.Contains(checks["vitals"].Detail, "Reporting API") {
		t.Errorf("checks = %+v", checks)
	}
	f.assertCalls(doctorRead, "GET "+crashSet)
}

func TestDoctorMCP(t *testing.T) {
	f, srv := newFakePlay(t)
	f.on(doctorRead, 200, `{}`)
	f.on("GET "+crashSet, 403, `{"error":{"message":"API is disabled sensitive-value"}}`)
	cs := mcpClient(t, srv, mcpOptions{readOnly: true})
	if text, failed, res := call(t, cs, "doctor", nil); failed || res.StructuredContent == nil {
		t.Fatalf("doctor: %s", text)
	}
	text, failed, _ := call(t, cs, "doctor", map[string]any{"vitals": true})
	if !failed || !strings.Contains(text, "Reporting API") || strings.Contains(text, "sensitive-value") {
		t.Errorf("tool failure: %q", text)
	}
	f.assertCalls(doctorRead, doctorRead, "GET "+crashSet)
}
