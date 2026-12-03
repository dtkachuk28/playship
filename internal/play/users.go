package play

import (
	"fmt"
	"net/url"
	"strings"
)

// Play Console users and their access. A user has permissions that apply
// across the developer account, and grants that apply to one app each.
// Paths and permission names follow the discovery document (resources
// "users" and "grants").

// DeveloperPath builds /androidpublisher/v3/developers/{developer}/seg/...
func DeveloperPath(developer string, segs ...string) string {
	var b strings.Builder
	b.WriteString(APIPrefix + "/developers/" + url.PathEscape(developer))
	for _, s := range segs {
		b.WriteString("/" + url.PathEscape(s))
	}
	return b.String()
}

// UserPath is the resource path of one user of a developer account.
func UserPath(developer, email string, segs ...string) string {
	return DeveloperPath(developer, append([]string{"users", email}, segs...)...)
}

// Permission is one permission name with what Google says it allows.
type Permission struct {
	Name string
	Desc string
	// Admin marks the permission that includes all the others.
	Admin bool
}

// AccountPermissions apply across the developer account
// (User.developerAccountPermissions). Deprecated and unsupported values are
// left out.
var AccountPermissions = []Permission{
	{Name: "CAN_VIEW_NON_FINANCIAL_DATA_GLOBAL", Desc: "View app information and download bulk reports (read-only)"},
	{Name: "CAN_VIEW_FINANCIAL_DATA_GLOBAL", Desc: "View financial data, orders, and cancellation survey responses"},
	{Name: "CAN_VIEW_APP_QUALITY_GLOBAL", Desc: "View app quality information for all apps"},
	{Name: "CAN_MANAGE_TRACK_APKS_GLOBAL", Desc: "Release to testing tracks"},
	{Name: "CAN_MANAGE_TRACK_USERS_GLOBAL", Desc: "Manage testing tracks and edit tester lists"},
	{Name: "CAN_MANAGE_PUBLIC_APKS_GLOBAL", Desc: "Release to production, exclude devices, and use app signing by Google Play"},
	{Name: "CAN_MANAGE_PUBLIC_LISTING_GLOBAL", Desc: "Manage store presence"},
	{Name: "CAN_MANAGE_APP_CONTENT_GLOBAL", Desc: "Manage policy related pages on all apps"},
	{Name: "CAN_MANAGE_ORDERS_GLOBAL", Desc: "Manage orders and subscriptions"},
	{Name: "CAN_REPLY_TO_REVIEWS_GLOBAL", Desc: "Reply to reviews"},
	{Name: "CAN_MANAGE_DEEPLINKS_GLOBAL", Desc: "Manage the deep links setup for all apps"},
	{Name: "CAN_MANAGE_DRAFT_APPS_GLOBAL", Desc: "Create, edit, and delete draft apps"},
	{Name: "CAN_CREATE_MANAGED_PLAY_APPS_GLOBAL", Desc: "Create and publish private apps to your organization"},
	{Name: "CAN_EDIT_GAMES_GLOBAL", Desc: "Edit Play Games Services projects"},
	{Name: "CAN_PUBLISH_GAMES_GLOBAL", Desc: "Publish Play Games Services projects"},
	{Name: "CAN_VIEW_CONNECTED_APPS_GLOBAL", Desc: "View connected apps"},
	{Name: "CAN_EDIT_CONNECTED_APPS_GLOBAL", Desc: "Edit connected apps"},
	{Name: "CAN_MANAGE_PERMISSIONS_GLOBAL", Desc: "Admin (all permissions)", Admin: true},
}

// AppPermissions apply to one app (Grant.appLevelPermissions).
var AppPermissions = []Permission{
	{Name: "CAN_VIEW_NON_FINANCIAL_DATA", Desc: "View app information (read-only)"},
	{Name: "CAN_VIEW_FINANCIAL_DATA", Desc: "View financial data"},
	{Name: "CAN_VIEW_APP_QUALITY", Desc: "View app quality data such as vitals and crashes"},
	{Name: "CAN_MANAGE_TRACK_APKS", Desc: "Release to testing tracks"},
	{Name: "CAN_MANAGE_TRACK_USERS", Desc: "Manage testing tracks and edit tester lists"},
	{Name: "CAN_MANAGE_PUBLIC_APKS", Desc: "Release to production, exclude devices, and use app signing by Google Play"},
	{Name: "CAN_MANAGE_PUBLIC_LISTING", Desc: "Manage store presence"},
	{Name: "CAN_MANAGE_APP_CONTENT", Desc: "Manage policy related pages"},
	{Name: "CAN_MANAGE_ORDERS", Desc: "Manage orders and subscriptions"},
	{Name: "CAN_REPLY_TO_REVIEWS", Desc: "Reply to reviews"},
	{Name: "CAN_MANAGE_DEEPLINKS", Desc: "Manage the deep links setup of the app"},
	{Name: "CAN_MANAGE_DRAFT_APPS", Desc: "Edit and delete draft apps"},
	{Name: "CAN_MANAGE_PERMISSIONS", Desc: "Admin (all permissions)", Admin: true},
}

// CheckPermissions normalises permission names to the API's spelling and
// rejects names the set does not have. admin reports whether any of them
// is the admin permission.
func CheckPermissions(set []Permission, names []string) (out []string, admin bool, err error) {
	out = []string{}
	seen := map[string]bool{}
	for _, raw := range names {
		name := strings.ToUpper(strings.TrimSpace(raw))
		if name == "" || seen[name] {
			continue
		}
		var found *Permission
		for i := range set {
			if set[i].Name == name {
				found = &set[i]
			}
		}
		if found == nil {
			return nil, false, fmt.Errorf("unknown permission %q", raw)
		}
		seen[name] = true
		out = append(out, name)
		admin = admin || found.Admin
	}
	return out, admin, nil
}
