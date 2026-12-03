package play

import (
	"strings"
	"testing"
)

func TestUserPaths(t *testing.T) {
	if got := DeveloperPath("123", "users"); got != "/androidpublisher/v3/developers/123/users" {
		t.Errorf("DeveloperPath = %s", got)
	}
	if got := UserPath("123", "dev@example.com", "grants", "com.example.app"); got != "/androidpublisher/v3/developers/123/users/dev@example.com/grants/com.example.app" {
		t.Errorf("UserPath = %s", got)
	}
	// Nothing in an email may break out of its path segment.
	if got := UserPath("123", "a/b?c@example.com"); strings.Contains(strings.TrimPrefix(got, "/androidpublisher/v3/developers/123/users/"), "/") || strings.Contains(got, "?") {
		t.Errorf("UserPath did not escape: %s", got)
	}
}

func TestCheckPermissions(t *testing.T) {
	got, admin, err := CheckPermissions(AppPermissions, []string{"can_manage_track_apks", " CAN_REPLY_TO_REVIEWS ", "CAN_MANAGE_TRACK_APKS", ""})
	if err != nil || admin || strings.Join(got, ",") != "CAN_MANAGE_TRACK_APKS,CAN_REPLY_TO_REVIEWS" {
		t.Errorf("got %v, admin %v, err %v", got, admin, err)
	}
	if _, admin, err := CheckPermissions(AppPermissions, []string{"CAN_MANAGE_PERMISSIONS"}); err != nil || !admin {
		t.Errorf("admin = %v, err = %v", admin, err)
	}
	if _, admin, err := CheckPermissions(AccountPermissions, []string{"CAN_MANAGE_PERMISSIONS_GLOBAL"}); err != nil || !admin {
		t.Errorf("admin = %v, err = %v", admin, err)
	}
	// An account-wide name is not an app permission, and the reverse.
	if _, _, err := CheckPermissions(AppPermissions, []string{"CAN_MANAGE_TRACK_APKS_GLOBAL"}); err == nil {
		t.Error("an account-wide permission was accepted for an app")
	}
	if _, _, err := CheckPermissions(AccountPermissions, []string{"CAN_MANAGE_TRACK_APKS"}); err == nil {
		t.Error("an app permission was accepted for the account")
	}
	if got, _, err := CheckPermissions(AppPermissions, nil); err != nil || got == nil || len(got) != 0 {
		t.Errorf("empty = %#v, %v", got, err)
	}
}

func TestPermissionSetsHaveOneAdminEach(t *testing.T) {
	for name, set := range map[string][]Permission{"account": AccountPermissions, "app": AppPermissions} {
		admins, seen := 0, map[string]bool{}
		for _, p := range set {
			if p.Name == "" || p.Desc == "" || seen[p.Name] || strings.Contains(p.Name, "UNSPECIFIED") {
				t.Errorf("%s: bad entry %+v", name, p)
			}
			seen[p.Name] = true
			if p.Admin {
				admins++
			}
			if global := strings.HasSuffix(p.Name, "_GLOBAL"); global != (name == "account") {
				t.Errorf("%s: %s is in the wrong set", name, p.Name)
			}
		}
		if admins != 1 {
			t.Errorf("%s: %d admin permissions", name, admins)
		}
	}
}

func TestPolicyRefusesUserChanges(t *testing.T) {
	for _, p := range []Policy{PolicyDryRun, PolicyReadOnly} {
		for method, path := range map[string]string{
			"POST":   DeveloperPath("123", "users"),
			"PATCH":  UserPath("123", "dev@example.com"),
			"DELETE": UserPath("123", "dev@example.com", "grants", "com.example.app"),
		} {
			if err := p.Check(method, path); err == nil {
				t.Errorf("%s allows %s %s", p, method, path)
			}
		}
		if err := p.Check("GET", DeveloperPath("123", "users")); err != nil {
			t.Errorf("%s refuses listing users: %v", p, err)
		}
	}
}
