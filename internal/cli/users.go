package cli

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/dtkachuk28/playship/internal/output"
	"github.com/dtkachuk28/playship/internal/play"
)

// EnvDeveloper is the Play Console developer account ID, for the users and
// grants commands.
const EnvDeveloper = "PLAYSHIP_DEVELOPER"

const developerHelp = `
The developer account is identified by its numeric ID, the number after
"developers/" in any Play Console address:
https://play.google.com/console/u/0/developers/<ID>/app-list. Pass it with
--developer or set ` + EnvDeveloper + `.

The calling account needs the Admin permission in Play Console to see or
change users. These commands take effect at once and have no dry run, so
each change needs --confirm. Granting the Admin permission, which includes
every other permission, also needs --allow-admin.`

var developerID = regexp.MustCompile(`^[0-9]+$`)

// developerFlag is the --developer flag shared by the users and grants
// commands.
type developerFlag struct{ id string }

// register adds --developer to each of a group's commands.
func (f *developerFlag) register(cmds ...*cobra.Command) {
	for _, cmd := range cmds {
		cmd.Flags().StringVar(&f.id, "developer", "", "developer account ID, the number in the Play Console address (env "+EnvDeveloper+")")
	}
}

func (f *developerFlag) resolve() (string, error) {
	id := f.id
	if id == "" {
		id = os.Getenv(EnvDeveloper)
	}
	if id == "" {
		return "", usagef("no developer account: pass --developer or set %s. It is the number after \"developers/\" in the Play Console address", EnvDeveloper)
	}
	if !developerID.MatchString(id) {
		return "", usagef("--developer %q is not a developer account ID; it is a number, e.g. 1234567890123456789", id)
	}
	return id, nil
}

// checkEmail rejects values that cannot be an email address, before they
// are put into a request path.
func checkEmail(email string) error {
	if email == "" {
		return usagef("--email is required")
	}
	at := strings.LastIndex(email, "@")
	if at < 1 || at == len(email)-1 || strings.ContainsAny(email, " \t\n/?#") {
		return usagef("--email %q is not an email address", email)
	}
	return nil
}

// permissionFlags reads --permission and applies the admin guard.
type permissionFlags struct {
	names      []string
	allowAdmin bool
	set        []play.Permission
}

func (f *permissionFlags) register(cmd *cobra.Command, set []play.Permission, usage string) {
	f.set = set
	cmd.Flags().StringSliceVar(&f.names, "permission", nil, usage)
	cmd.Flags().BoolVar(&f.allowAdmin, "allow-admin", false, "allow granting the Admin permission, which includes every other permission")
}

func (f *permissionFlags) resolve() ([]string, error) {
	names, admin, err := play.CheckPermissions(f.set, f.names)
	if err != nil {
		valid := make([]string, len(f.set))
		for i, p := range f.set {
			valid[i] = p.Name
		}
		return nil, usagef("%v; valid permissions: %s", err, strings.Join(valid, ", "))
	}
	if admin && !f.allowAdmin {
		return nil, usagef("this grants Admin, which includes every other permission; pass --allow-admin as well if that is intended")
	}
	return names, nil
}

func permissionList(set []play.Permission) string {
	var b strings.Builder
	for _, p := range set {
		fmt.Fprintf(&b, "  %-36s %s\n", p.Name, p.Desc)
	}
	return strings.TrimRight(b.String(), "\n")
}

func newUsersCmd(a *app) *cobra.Command {
	var dev developerFlag
	cmd := group("users", "Manage who has access to the Play Console developer account",
		`List the users of a Play Console developer account, invite and remove
them, and change the permissions they have across the whole account. For
access to a single app, see `+"`playship grants`"+`.
`+developerHelp+`

Account-wide permissions:
`+permissionList(play.AccountPermissions))
	subs := []*cobra.Command{newUsersListCmd(a, &dev), newUsersGetCmd(a, &dev), newUsersCreateCmd(a, &dev), newUsersUpdateCmd(a, &dev), newUsersDeleteCmd(a, &dev)}
	dev.register(subs...)
	cmd.AddCommand(subs...)
	return cmd
}

// listUsers fetches every user of the developer account. Google Play does
// not page this list: it rejects any page size but -1 ("Pagination is not
// currently available. The page_size parameter must be set to -1.").
func listUsers(cmd *cobra.Command, c *play.Client, developer string) (json.RawMessage, error) {
	return c.Do(cmd.Context(), http.MethodGet, play.DeveloperPath(developer, "users"), url.Values{"pageSize": {"-1"}}, nil)
}

func newUsersListCmd(a *app, dev *developerFlag) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List the users of the developer account",
		Long: `List every user with access to the developer account, with the state of
their invitation, their account-wide permissions and their per-app grants.

A user marked partial has access this account cannot see or manage, for
example the account owner.`,
		Example: `  playship users list --developer 1234567890123456789`,
		Args:    noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			developer, err := dev.resolve()
			if err != nil {
				return err
			}
			c, err := a.api(cmd.Context())
			if err != nil {
				return err
			}
			raw, err := listUsers(cmd, c, developer)
			if err != nil {
				return err
			}
			return a.print(raw, usersTable)
		},
	}
	return cmd
}

func usersTable(obj play.Object) *output.TableData {
	t := &output.TableData{Headers: []string{"EMAIL", "STATE", "EXPIRES", "ACCOUNT PERMISSIONS", "APPS"}}
	for _, u := range play.Objects(obj, "users") {
		var apps []string
		for _, g := range play.Objects(u, "grants") {
			name := play.String(g, "packageName")
			if name == "" {
				name = lastPathSegment(play.String(g, "name"))
			}
			apps = append(apps, name)
		}
		t.Rows = append(t.Rows, []string{
			play.String(u, "email"),
			play.String(u, "accessState"),
			play.String(u, "expirationTime"),
			strings.Join(play.Strings(u, "developerAccountPermissions"), ","),
			strings.Join(apps, ","),
		})
	}
	return t
}

func lastPathSegment(name string) string {
	return name[strings.LastIndex(name, "/")+1:]
}

func newUsersGetCmd(a *app, dev *developerFlag) *cobra.Command {
	var email string
	cmd := &cobra.Command{
		Use:   "get",
		Short: "Show one user, with their per-app grants",
		Long: `Show one user of the developer account. The API has no method for a single
user, so this lists all users and prints the one asked for, exactly as
Google returned it.`,
		Example: `  playship users get --email dev@example.com`,
		Args:    noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := checkEmail(email); err != nil {
				return err
			}
			developer, err := dev.resolve()
			if err != nil {
				return err
			}
			c, err := a.api(cmd.Context())
			if err != nil {
				return err
			}
			raw, err := listUsers(cmd, c, developer)
			if err != nil {
				return err
			}
			var list struct {
				Users []json.RawMessage `json:"users"`
			}
			if err := json.Unmarshal(nonEmpty(raw), &list); err != nil {
				return fmt.Errorf("decode API response: %w", err)
			}
			for _, user := range list.Users {
				var u struct {
					Email string `json:"email"`
				}
				if json.Unmarshal(user, &u) == nil && strings.EqualFold(u.Email, email) {
					return a.print(user, nil)
				}
			}
			return fmt.Errorf("no user %s in developer account %s (%d users)", email, developer, len(list.Users))
		},
	}
	cmd.Flags().StringVar(&email, "email", "", "the user's email address")
	return cmd
}

// checkExpiry validates an expiry time; Google requires RFC 3339 and a time
// in the future.
func checkExpiry(a *app, expires string) error {
	if expires == "" {
		return nil
	}
	t, err := time.Parse(time.RFC3339, expires)
	if err != nil {
		return usagef("--expires %q is not a time; want RFC 3339, e.g. 2027-01-31T00:00:00Z", expires)
	}
	if !t.After(a.clock()) {
		return usagef("--expires %s is in the past; Google Play only accepts a time in the future", expires)
	}
	return nil
}

func (a *app) clock() time.Time {
	if a.Now != nil {
		return a.Now()
	}
	return time.Now()
}

func newUsersCreateCmd(a *app, dev *developerFlag) *cobra.Command {
	var email, expires string
	var perms permissionFlags
	var confirm bool
	cmd := &cobra.Command{
		Use:   "create",
		Short: "Invite a user to the developer account",
		Long: `Invite a user to the developer account, with account-wide permissions,
none, or an expiry. Google sends the invitation by email. To give access
to single apps only, invite with no --permission and then use
` + "`playship grants create`" + `. Requires --confirm.`,
		Example: `  playship users create --email dev@example.com --confirm
  playship users create --email qa@example.com --permission CAN_MANAGE_TRACK_APKS_GLOBAL --expires 2027-01-31T00:00:00Z --confirm`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := checkEmail(email); err != nil {
				return err
			}
			names, err := perms.resolve()
			if err != nil {
				return err
			}
			if err := checkExpiry(a, expires); err != nil {
				return err
			}
			developer, err := dev.resolve()
			if err != nil {
				return err
			}
			if !confirm {
				return usagef("this invites %s to the developer account at once; pass --confirm to do it", email)
			}
			body := play.Object{"email": email}
			if len(names) > 0 {
				body["developerAccountPermissions"] = names
			}
			if expires != "" {
				body["expirationTime"] = expires
			}
			c, err := a.api(cmd.Context())
			if err != nil {
				return err
			}
			raw, err := c.Do(cmd.Context(), http.MethodPost, play.DeveloperPath(developer, "users"), nil, body)
			if err != nil {
				return err
			}
			return a.print(raw, nil)
		},
	}
	cmd.Flags().StringVar(&email, "email", "", "email address of the person or service account to invite")
	perms.register(cmd, play.AccountPermissions, "account-wide permission to grant (repeatable; see `playship users --help`)")
	cmd.Flags().StringVar(&expires, "expires", "", "when the access ends, RFC 3339, e.g. 2027-01-31T00:00:00Z")
	cmd.Flags().BoolVar(&confirm, "confirm", false, "send the invitation")
	return cmd
}

func newUsersUpdateCmd(a *app, dev *developerFlag) *cobra.Command {
	var email, expires string
	var perms permissionFlags
	var confirm bool
	cmd := &cobra.Command{
		Use:   "update",
		Short: "Change a user's account-wide permissions or expiry",
		Long: `Change a user's account-wide permissions, their expiry, or both. Only what
is passed changes.

--permission replaces the whole list: permissions that are not named are
removed. Run ` + "`playship users get`" + ` first to see what the user has, and pass
--permission "" to remove every account-wide permission. Requires
--confirm.`,
		Example: `  playship users update --email qa@example.com --permission CAN_MANAGE_TRACK_APKS_GLOBAL,CAN_REPLY_TO_REVIEWS_GLOBAL --confirm
  playship users update --email qa@example.com --expires 2027-06-30T00:00:00Z --confirm`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := checkEmail(email); err != nil {
				return err
			}
			fl := cmd.Flags()
			if !fl.Changed("permission") && !fl.Changed("expires") {
				return usagef("nothing to change: pass --permission, --expires or both")
			}
			body, mask := play.Object{}, []string{}
			if fl.Changed("permission") {
				names, err := perms.resolve()
				if err != nil {
					return err
				}
				body["developerAccountPermissions"] = names
				mask = append(mask, "developerAccountPermissions")
			}
			if fl.Changed("expires") {
				if expires == "" {
					return usagef("--expires needs a time; removing an expiry is not supported here, do it in Play Console")
				}
				if err := checkExpiry(a, expires); err != nil {
					return err
				}
				body["expirationTime"] = expires
				mask = append(mask, "expirationTime")
			}
			developer, err := dev.resolve()
			if err != nil {
				return err
			}
			if !confirm {
				return usagef("this changes %s's access at once; pass --confirm to do it", email)
			}
			c, err := a.api(cmd.Context())
			if err != nil {
				return err
			}
			raw, err := c.Do(cmd.Context(), http.MethodPatch, play.UserPath(developer, email), url.Values{"updateMask": {strings.Join(mask, ",")}}, body)
			if err != nil {
				return err
			}
			return a.print(raw, nil)
		},
	}
	cmd.Flags().StringVar(&email, "email", "", "the user's email address")
	perms.register(cmd, play.AccountPermissions, "the user's account-wide permissions after the change (repeatable; replaces the current list)")
	cmd.Flags().StringVar(&expires, "expires", "", "when the access ends, RFC 3339, e.g. 2027-01-31T00:00:00Z")
	cmd.Flags().BoolVar(&confirm, "confirm", false, "apply the change")
	return cmd
}

func newUsersDeleteCmd(a *app, dev *developerFlag) *cobra.Command {
	var email string
	var confirm bool
	cmd := &cobra.Command{
		Use:   "delete",
		Short: "Remove a user from the developer account",
		Long: `Remove all of a user's access to the developer account: account-wide
permissions and every per-app grant. Requires --confirm.`,
		Example: `  playship users delete --email former@example.com --confirm`,
		Args:    noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := checkEmail(email); err != nil {
				return err
			}
			developer, err := dev.resolve()
			if err != nil {
				return err
			}
			if !confirm {
				return usagef("this removes all of %s's access at once; pass --confirm to do it", email)
			}
			c, err := a.api(cmd.Context())
			if err != nil {
				return err
			}
			if _, err := c.Do(cmd.Context(), http.MethodDelete, play.UserPath(developer, email), nil, nil); err != nil {
				return err
			}
			a.notef("Removed %s from developer account %s.", email, developer)
			return a.print(json.RawMessage(`{}`), nil)
		},
	}
	cmd.Flags().StringVar(&email, "email", "", "the user's email address")
	cmd.Flags().BoolVar(&confirm, "confirm", false, "remove the user")
	return cmd
}

func newGrantsCmd(a *app) *cobra.Command {
	var dev developerFlag
	cmd := group("grants", "Manage a user's access to one app",
		`Give a user of the developer account access to one app, change it, or
take it away. The app is the selected package (--package). The user must
already be in the account; invite them with `+"`playship users create`"+`.
To see a user's grants, run `+"`playship users get`"+`.
`+developerHelp+`

App permissions:
`+permissionList(play.AppPermissions))
	subs := []*cobra.Command{newGrantsCreateCmd(a, &dev), newGrantsUpdateCmd(a, &dev), newGrantsDeleteCmd(a, &dev)}
	dev.register(subs...)
	cmd.AddCommand(subs...)
	return cmd
}

// grantChange is the shared body of grants create and update.
func grantChange(a *app, dev *developerFlag, cmd *cobra.Command, email string, perms *permissionFlags, confirm, create bool) error {
	if err := checkEmail(email); err != nil {
		return err
	}
	names, err := perms.resolve()
	if err != nil {
		return err
	}
	if len(names) == 0 {
		return usagef("--permission is required; to take away all access to the app, use `playship grants delete`")
	}
	developer, err := dev.resolve()
	if err != nil {
		return err
	}
	pkg, err := a.packageName()
	if err != nil {
		return err
	}
	if !confirm {
		return usagef("this changes %s's access to %s at once; pass --confirm to do it", email, pkg)
	}
	c, err := a.api(cmd.Context())
	if err != nil {
		return err
	}
	var raw json.RawMessage
	if create {
		raw, err = c.Do(cmd.Context(), http.MethodPost, play.UserPath(developer, email, "grants"), nil,
			play.Object{"packageName": pkg, "appLevelPermissions": names})
	} else {
		raw, err = c.Do(cmd.Context(), http.MethodPatch, play.UserPath(developer, email, "grants", pkg),
			url.Values{"updateMask": {"appLevelPermissions"}}, play.Object{"appLevelPermissions": names})
	}
	if err != nil {
		return err
	}
	return a.print(raw, nil)
}

func newGrantsCreateCmd(a *app, dev *developerFlag) *cobra.Command {
	var email string
	var perms permissionFlags
	var confirm bool
	cmd := &cobra.Command{
		Use:   "create",
		Short: "Give a user access to the app",
		Long: `Give a user access to the selected app, with the permissions named. Use
this for a user who has no grant for the app yet; to change an existing
grant use ` + "`playship grants update`" + `. Requires --confirm.`,
		Example: `  playship grants create --email ci@project.iam.gserviceaccount.com --permission CAN_MANAGE_TRACK_APKS --confirm
  playship grants create --email writer@example.com --permission CAN_MANAGE_PUBLIC_LISTING,CAN_REPLY_TO_REVIEWS --confirm`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return grantChange(a, dev, cmd, email, &perms, confirm, true)
		},
	}
	cmd.Flags().StringVar(&email, "email", "", "the user's email address")
	perms.register(cmd, play.AppPermissions, "app permission to grant (repeatable; see `playship grants --help`)")
	cmd.Flags().BoolVar(&confirm, "confirm", false, "grant the access")
	return cmd
}

func newGrantsUpdateCmd(a *app, dev *developerFlag) *cobra.Command {
	var email string
	var perms permissionFlags
	var confirm bool
	cmd := &cobra.Command{
		Use:   "update",
		Short: "Change a user's permissions for the app",
		Long: `Replace a user's permissions for the selected app with the ones named.
Permissions that are not named are removed, so run ` + "`playship users get`" + `
first to see what the user has. Requires --confirm.`,
		Example: `  playship grants update --email writer@example.com --permission CAN_MANAGE_PUBLIC_LISTING --confirm`,
		Args:    noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return grantChange(a, dev, cmd, email, &perms, confirm, false)
		},
	}
	cmd.Flags().StringVar(&email, "email", "", "the user's email address")
	perms.register(cmd, play.AppPermissions, "the user's permissions for the app after the change (repeatable; replaces the current list)")
	cmd.Flags().BoolVar(&confirm, "confirm", false, "apply the change")
	return cmd
}

func newGrantsDeleteCmd(a *app, dev *developerFlag) *cobra.Command {
	var email string
	var confirm bool
	cmd := &cobra.Command{
		Use:   "delete",
		Short: "Take away a user's access to the app",
		Long: `Remove a user's grant for the selected app. Their account-wide permissions,
if any, still apply to it. Requires --confirm.`,
		Example: `  playship grants delete --email writer@example.com --confirm`,
		Args:    noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := checkEmail(email); err != nil {
				return err
			}
			developer, err := dev.resolve()
			if err != nil {
				return err
			}
			pkg, err := a.packageName()
			if err != nil {
				return err
			}
			if !confirm {
				return usagef("this removes %s's access to %s at once; pass --confirm to do it", email, pkg)
			}
			c, err := a.api(cmd.Context())
			if err != nil {
				return err
			}
			if _, err := c.Do(cmd.Context(), http.MethodDelete, play.UserPath(developer, email, "grants", pkg), nil, nil); err != nil {
				return err
			}
			a.notef("Removed %s's grant for %s.", email, pkg)
			return a.print(json.RawMessage(`{}`), nil)
		},
	}
	cmd.Flags().StringVar(&email, "email", "", "the user's email address")
	cmd.Flags().BoolVar(&confirm, "confirm", false, "remove the grant")
	return cmd
}
