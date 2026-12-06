package cli

import (
	"strings"
	"testing"
)

func TestAppRecoveryList(t *testing.T) {
	f, srv := newFakePlay(t)
	f.on("GET "+appPrefix+"/appRecoveries", 200, `{"recoveryActions":[{"appRecoveryId":"9","status":"RECOVERY_STATUS_ACTIVE","createTime":"2026-12-01T00:00:00Z","deployTime":"2026-12-02T00:00:00Z"}]}`)
	res := run(t, srv, "app-recovery", "list", "--version-code", "20", "-o", "table")
	if res.code != ExitOK {
		t.Fatalf("exit %d: %s", res.code, res.stderr)
	}
	f.assertCalls("GET " + appPrefix + "/appRecoveries?versionCode=20")
	for _, want := range []string{"9", "active", "2026-12-02T00:00:00Z"} {
		if !strings.Contains(res.stdout, want) {
			t.Errorf("table lacks %q:\n%s", want, res.stdout)
		}
	}
}

func TestAppRecoveryCreate(t *testing.T) {
	route := "POST " + appPrefix + "/appRecoveries"
	tests := map[string]struct {
		args []string
		body string
	}{
		"list, all users": {
			[]string{"--version-code", "19", "--version-code", "20", "--all-users"},
			`{"remoteInAppUpdate":{"isRemoteInAppUpdateRequested":true},"targeting":{"allUsers":{"isAllUsersRequested":true},"versionList":{"versionCodes":["19","20"]}}}`,
		},
		"range, regions and sdks": {
			[]string{"--version-from", "18", "--version-to", "20", "--region", "us,CA", "--sdk-level", "33", "--sdk-level", "34"},
			`{"remoteInAppUpdate":{"isRemoteInAppUpdateRequested":true},"targeting":{"androidSdks":{"sdkLevels":["33","34"]},"regions":{"regionCode":["US","CA"]},"versionRange":{"versionCodeEnd":"20","versionCodeStart":"18"}}}`,
		},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			f, srv := newFakePlay(t)
			f.on(route, 200, `{"appRecoveryId":"9","status":"RECOVERY_STATUS_DRAFT"}`)
			res := run(t, srv, append(append([]string{"app-recovery", "create"}, tc.args...), "--confirm")...)
			if res.code != ExitOK {
				t.Fatalf("exit %d: %s", res.code, res.stderr)
			}
			f.assertCalls(route)
			f.assertBody(route, tc.body)
		})
	}
}

func TestAppRecoveryActions(t *testing.T) {
	f, srv := newFakePlay(t)
	for _, verb := range []string{"deploy", "cancel"} {
		route := "POST " + appPrefix + "/appRecoveries/9:" + verb
		f.on(route, 200, `{}`)
		res := run(t, srv, "app-recovery", verb, "--recovery-id", "9", "--confirm")
		if res.code != ExitOK {
			t.Fatalf("%s: exit %d: %s", verb, res.code, res.stderr)
		}
		f.assertBody(route, `{}`)
	}
	route := "POST " + appPrefix + "/appRecoveries/9:addTargeting"
	f.on(route, 200, `{}`)
	res := run(t, srv, "app-recovery", "add-targeting", "--recovery-id", "9", "--region", "MX", "--confirm")
	if res.code != ExitOK {
		t.Fatalf("exit %d: %s", res.code, res.stderr)
	}
	f.assertBody(route, `{"targetingUpdate":{"regions":{"regionCode":["MX"]}}}`)
	f.assertCalls(
		"POST "+appPrefix+"/appRecoveries/9:deploy",
		"POST "+appPrefix+"/appRecoveries/9:cancel",
		route,
	)
}

func TestAppRecoveryUsageErrorsMakeNoRequests(t *testing.T) {
	tests := map[string]struct {
		args []string
		want string
	}{
		"list no version":    {[]string{"app-recovery", "list"}, "--version-code is required"},
		"no versions":        {[]string{"app-recovery", "create", "--all-users", "--confirm"}, "which app versions"},
		"both version forms": {[]string{"app-recovery", "create", "--version-code", "1", "--version-from", "1", "--version-to", "2", "--all-users", "--confirm"}, "not both"},
		"half a range":       {[]string{"app-recovery", "create", "--version-from", "1", "--all-users", "--confirm"}, "go together"},
		"reversed range":     {[]string{"app-recovery", "create", "--version-from", "3", "--version-to", "2", "--all-users", "--confirm"}, "is above"},
		"no users":           {[]string{"app-recovery", "create", "--version-code", "20", "--confirm"}, "which users"},
		"all and region":     {[]string{"app-recovery", "create", "--version-code", "20", "--all-users", "--region", "US", "--confirm"}, "already targets everyone"},
		"bad region":         {[]string{"app-recovery", "create", "--version-code", "20", "--region", "USA", "--confirm"}, "two-letter"},
		"no confirm":         {[]string{"app-recovery", "create", "--version-code", "20", "--all-users"}, "pass --confirm"},
		"deploy no id":       {[]string{"app-recovery", "deploy", "--confirm"}, "--recovery-id is required"},
		"deploy no confirm":  {[]string{"app-recovery", "deploy", "--recovery-id", "9"}, "pass --confirm"},
		"targeting nothing":  {[]string{"app-recovery", "add-targeting", "--recovery-id", "9", "--confirm"}, "whom to add"},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			f, srv := newFakePlay(t)
			res := run(t, srv, tc.args...)
			if res.code != ExitUsage || !strings.Contains(res.stderr, tc.want) {
				t.Errorf("exit %d, stderr %q, want %q", res.code, res.stderr, tc.want)
			}
			f.assertCalls()
		})
	}
}
