package cli

import (
	"strings"
	"testing"
	"time"
)

const (
	testDeveloper = "1234567890123456789"
	devPrefix     = "/androidpublisher/v3/developers/" + testDeveloper
	usersRoute    = devPrefix + "/users"
	userRoute     = usersRoute + "/dev@example.com"
	grantRoute    = userRoute + "/grants/" + testPkg

	usersJSON = `{"users":[` +
		`{"name":"developers/1234567890123456789/users/owner@example.com","email":"owner@example.com","accessState":"ACCESS_GRANTED","partial":true},` +
		`{"name":"developers/1234567890123456789/users/dev@example.com","email":"dev@example.com","accessState":"INVITED","expirationTime":"2027-01-31T00:00:00Z",` +
		`"developerAccountPermissions":["CAN_REPLY_TO_REVIEWS_GLOBAL"],` +
		`"grants":[{"name":"developers/1234567890123456789/users/dev@example.com/grants/com.example.app","packageName":"com.example.app","appLevelPermissions":["CAN_MANAGE_TRACK_APKS"]}]}]}`
)

// dev prepends the developer account to a users or grants command.
func dev(args ...string) []string {
	return append(args, "--developer", testDeveloper)
}

// Google Play rejects any page size but -1 for this list ("Pagination is
// not currently available"), so it is always sent.
func TestUsersList(t *testing.T) {
	f, srv := newFakePlay(t)
	f.on("GET "+usersRoute, 200, usersJSON)

	res := run(t, srv, dev("users", "list")...)
	if res.code != ExitOK || res.stdout != usersJSON+"\n" {
		t.Fatalf("exit %d, stdout %q, stderr %q", res.code, res.stdout, res.stderr)
	}
	f.assertCalls("GET " + usersRoute + "?pageSize=-1")

	res = run(t, srv, dev("users", "list", "-o", "table")...)
	want := "EMAIL              STATE           EXPIRES               ACCOUNT PERMISSIONS          APPS\n" +
		"owner@example.com  ACCESS_GRANTED\n" +
		"dev@example.com    INVITED         2027-01-31T00:00:00Z  CAN_REPLY_TO_REVIEWS_GLOBAL  com.example.app\n"
	var got []string
	for _, line := range strings.Split(res.stdout, "\n") {
		got = append(got, strings.TrimRight(line, " "))
	}
	if strings.Join(got, "\n") != want {
		t.Errorf("table:\n%s\nwant:\n%s", res.stdout, want)
	}
}

func TestUsersDeveloperFromEnvironment(t *testing.T) {
	f, srv := newFakePlay(t)
	f.on("GET "+usersRoute, 200, usersJSON)
	setTestEnv(t, srv, testPkg)
	t.Setenv(EnvDeveloper, testDeveloper)
	var out, errOut strings.Builder
	if code := Run(t.Context(), "test", Streams{Out: &out, Err: &errOut}, []string{"users", "list"}); code != ExitOK {
		t.Fatalf("exit %d: %s", code, errOut.String())
	}
	f.assertCalls("GET " + usersRoute + "?pageSize=-1")
}

func TestUsersGet(t *testing.T) {
	f, srv := newFakePlay(t)
	f.on("GET "+usersRoute, 200, usersJSON)

	res := run(t, srv, dev("users", "get", "--email", "Dev@Example.com")...)
	if res.code != ExitOK {
		t.Fatalf("exit %d: %s", res.code, res.stderr)
	}
	// The user exactly as Google returned it.
	if !strings.HasPrefix(res.stdout, `{"name":"developers/1234567890123456789/users/dev@example.com","email":"dev@example.com","accessState":"INVITED"`) ||
		!strings.Contains(res.stdout, `"appLevelPermissions":["CAN_MANAGE_TRACK_APKS"]`) || strings.Contains(res.stdout, "owner@example.com") {
		t.Errorf("stdout = %q", res.stdout)
	}

	res = run(t, srv, dev("users", "get", "--email", "nobody@example.com")...)
	if res.code != ExitError || !strings.Contains(res.stderr, "no user nobody@example.com") {
		t.Errorf("exit %d, stderr %q", res.code, res.stderr)
	}
}

func fixedNow() Streams {
	return Streams{Now: func() time.Time { return time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC) }}
}

func TestUsersCreate(t *testing.T) {
	f, srv := newFakePlay(t)
	f.on("POST "+usersRoute, 200, `{"name":"developers/1234567890123456789/users/dev@example.com","email":"dev@example.com","accessState":"INVITED"}`)

	res := runStreams(t, srv, testPkg, fixedNow(), dev("users", "create", "--email", "dev@example.com",
		"--permission", "can_manage_track_apks_global", "--permission", "CAN_REPLY_TO_REVIEWS_GLOBAL", "--expires", "2027-01-31T00:00:00Z", "--confirm")...)
	if res.code != ExitOK {
		t.Fatalf("exit %d: %s", res.code, res.stderr)
	}
	f.assertCalls("POST " + usersRoute)
	f.assertBody("POST "+usersRoute, `{"email":"dev@example.com","developerAccountPermissions":["CAN_MANAGE_TRACK_APKS_GLOBAL","CAN_REPLY_TO_REVIEWS_GLOBAL"],"expirationTime":"2027-01-31T00:00:00Z"}`)

	// With no permissions the user is only invited; apps are granted separately.
	res = run(t, srv, dev("users", "create", "--email", "dev@example.com", "--confirm")...)
	if res.code != ExitOK {
		t.Fatalf("exit %d: %s", res.code, res.stderr)
	}
	f.assertBody("POST "+usersRoute, `{"email":"dev@example.com"}`)
}

func TestUsersUpdate(t *testing.T) {
	f, srv := newFakePlay(t)
	f.on("PATCH "+userRoute, 200, `{"email":"dev@example.com"}`)

	res := run(t, srv, dev("users", "update", "--email", "dev@example.com", "--permission", "CAN_REPLY_TO_REVIEWS_GLOBAL", "--confirm")...)
	if res.code != ExitOK {
		t.Fatalf("exit %d: %s", res.code, res.stderr)
	}
	f.assertCalls("PATCH " + userRoute + "?updateMask=developerAccountPermissions")
	f.assertBody("PATCH "+userRoute, `{"developerAccountPermissions":["CAN_REPLY_TO_REVIEWS_GLOBAL"]}`)

	// An empty --permission removes every account-wide permission: the
	// list is sent empty, not left out.
	f.calls = nil
	res = runStreams(t, srv, testPkg, fixedNow(), dev("users", "update", "--email", "dev@example.com", "--permission", "", "--expires", "2027-06-30T00:00:00Z", "--confirm")...)
	if res.code != ExitOK {
		t.Fatalf("exit %d: %s", res.code, res.stderr)
	}
	f.assertCalls("PATCH " + userRoute + "?updateMask=developerAccountPermissions%2CexpirationTime")
	f.assertBody("PATCH "+userRoute, `{"developerAccountPermissions":[],"expirationTime":"2027-06-30T00:00:00Z"}`)
}

func TestUsersDelete(t *testing.T) {
	f, srv := newFakePlay(t)
	f.on("DELETE "+userRoute, 204, ``)
	res := run(t, srv, dev("users", "delete", "--email", "dev@example.com", "--confirm")...)
	if res.code != ExitOK || !strings.Contains(res.stderr, "Removed dev@example.com") {
		t.Fatalf("exit %d: %s", res.code, res.stderr)
	}
	f.assertCalls("DELETE " + userRoute)
}

func TestGrants(t *testing.T) {
	f, srv := newFakePlay(t)
	f.on("POST "+userRoute+"/grants", 200, `{"packageName":"com.example.app","appLevelPermissions":["CAN_MANAGE_TRACK_APKS"]}`)
	f.on("PATCH "+grantRoute, 200, `{"packageName":"com.example.app","appLevelPermissions":["CAN_MANAGE_PUBLIC_LISTING"]}`)
	f.on("DELETE "+grantRoute, 204, ``)

	res := run(t, srv, dev("grants", "create", "--email", "dev@example.com", "--permission", "CAN_MANAGE_TRACK_APKS,CAN_REPLY_TO_REVIEWS", "--confirm")...)
	if res.code != ExitOK {
		t.Fatalf("create: exit %d: %s", res.code, res.stderr)
	}
	f.assertBody("POST "+userRoute+"/grants", `{"packageName":"com.example.app","appLevelPermissions":["CAN_MANAGE_TRACK_APKS","CAN_REPLY_TO_REVIEWS"]}`)

	res = run(t, srv, dev("grants", "update", "--email", "dev@example.com", "--permission", "CAN_MANAGE_PUBLIC_LISTING", "--confirm")...)
	if res.code != ExitOK {
		t.Fatalf("update: exit %d: %s", res.code, res.stderr)
	}
	f.assertBody("PATCH "+grantRoute, `{"appLevelPermissions":["CAN_MANAGE_PUBLIC_LISTING"]}`)

	res = run(t, srv, dev("grants", "delete", "--email", "dev@example.com", "--confirm")...)
	if res.code != ExitOK {
		t.Fatalf("delete: exit %d: %s", res.code, res.stderr)
	}
	f.assertCalls("POST "+userRoute+"/grants", "PATCH "+grantRoute+"?updateMask=appLevelPermissions", "DELETE "+grantRoute)
}

// Admin includes every other permission, so --confirm alone does not grant
// it.
func TestGrantingAdminNeedsItsOwnFlag(t *testing.T) {
	f, srv := newFakePlay(t)
	f.on("POST "+userRoute+"/grants", 200, `{}`)
	f.on("POST "+usersRoute, 200, `{}`)
	f.on("PATCH "+userRoute, 200, `{}`)
	f.on("PATCH "+grantRoute, 200, `{}`)

	for _, args := range [][]string{
		{"grants", "create", "--email", "dev@example.com", "--permission", "CAN_MANAGE_PERMISSIONS", "--confirm"},
		{"grants", "update", "--email", "dev@example.com", "--permission", "CAN_REPLY_TO_REVIEWS,can_manage_permissions", "--confirm"},
		{"users", "create", "--email", "dev@example.com", "--permission", "CAN_MANAGE_PERMISSIONS_GLOBAL", "--confirm"},
		{"users", "update", "--email", "dev@example.com", "--permission", "CAN_MANAGE_PERMISSIONS_GLOBAL", "--confirm"},
	} {
		res := run(t, srv, dev(args...)...)
		if res.code != ExitUsage || !strings.Contains(res.stderr, "--allow-admin") {
			t.Errorf("%v: exit %d, stderr %q", args[:2], res.code, res.stderr)
		}
	}
	f.assertCalls()

	res := run(t, srv, dev("grants", "create", "--email", "dev@example.com", "--permission", "CAN_MANAGE_PERMISSIONS", "--allow-admin", "--confirm")...)
	if res.code != ExitOK {
		t.Fatalf("exit %d: %s", res.code, res.stderr)
	}
	f.assertBody("POST "+userRoute+"/grants", `{"packageName":"com.example.app","appLevelPermissions":["CAN_MANAGE_PERMISSIONS"]}`)
}

func TestUsersAndGrantsUsageErrorsMakeNoRequests(t *testing.T) {
	tests := map[string]struct {
		args []string
		want string
	}{
		"no developer":             {[]string{"users", "list"}, "no developer account"},
		"developer is not an id":   {[]string{"users", "list", "--developer", "my-company"}, "not a developer account ID"},
		"no email":                 {dev("users", "create", "--confirm"), "--email is required"},
		"email with a slash":       {dev("users", "delete", "--email", "a/b@example.com", "--confirm"), "not an email address"},
		"not an email":             {dev("users", "get", "--email", "dev"), "not an email address"},
		"unknown permission":       {dev("users", "create", "--email", "dev@example.com", "--permission", "CAN_DO_ANYTHING", "--confirm"), "valid permissions: CAN_VIEW_NON_FINANCIAL_DATA_GLOBAL"},
		"app permission on user":   {dev("users", "create", "--email", "dev@example.com", "--permission", "CAN_MANAGE_TRACK_APKS", "--confirm"), "unknown permission"},
		"user permission on app":   {dev("grants", "create", "--email", "dev@example.com", "--permission", "CAN_MANAGE_TRACK_APKS_GLOBAL", "--confirm"), "unknown permission"},
		"expiry is not a time":     {dev("users", "create", "--email", "dev@example.com", "--expires", "next month", "--confirm"), "RFC 3339"},
		"expiry in the past":       {dev("users", "create", "--email", "dev@example.com", "--expires", "2020-01-01T00:00:00Z", "--confirm"), "in the past"},
		"update with nothing":      {dev("users", "update", "--email", "dev@example.com", "--confirm"), "nothing to change"},
		"grant with no permission": {dev("grants", "create", "--email", "dev@example.com", "--confirm"), "--permission is required"},
		"grant emptied by update":  {dev("grants", "update", "--email", "dev@example.com", "--permission", "", "--confirm"), "grants delete"},
		"create without confirm":   {dev("users", "create", "--email", "dev@example.com"), "--confirm"},
		"update without confirm":   {dev("users", "update", "--email", "dev@example.com", "--permission", "CAN_REPLY_TO_REVIEWS_GLOBAL"), "--confirm"},
		"delete without confirm":   {dev("users", "delete", "--email", "dev@example.com"), "--confirm"},
		"grant without confirm":    {dev("grants", "create", "--email", "dev@example.com", "--permission", "CAN_REPLY_TO_REVIEWS"), "--confirm"},
		"regrant without confirm":  {dev("grants", "update", "--email", "dev@example.com", "--permission", "CAN_REPLY_TO_REVIEWS"), "--confirm"},
		"revoke without confirm":   {dev("grants", "delete", "--email", "dev@example.com"), "--confirm"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			f, srv := newFakePlay(t)
			res := run(t, srv, tt.args...)
			if res.code != ExitUsage || !strings.Contains(res.stderr, tt.want) {
				t.Errorf("exit %d, stderr %q, want %q", res.code, res.stderr, tt.want)
			}
			f.assertCalls()
		})
	}
}

func TestGrantsNeedAPackage(t *testing.T) {
	f, srv := newFakePlay(t)
	res := runPkg(t, srv, "", dev("grants", "create", "--email", "dev@example.com", "--permission", "CAN_REPLY_TO_REVIEWS", "--confirm")...)
	if res.code != ExitUsage || !strings.Contains(res.stderr, "no package name") {
		t.Errorf("exit %d, stderr %q", res.code, res.stderr)
	}
	f.assertCalls()
}
