package cli

import (
	"net/url"

	"github.com/spf13/cobra"

	"github.com/dtkachuk28/playship/internal/output"
	"github.com/dtkachuk28/playship/internal/play"
)

func newAppsCmd(a *app) *cobra.Command {
	cmd := group("apps", "List the apps the account can see",
		`List the apps the credentials can reach.

The Play Developer API has no method that lists apps; this comes from the
Google Play Developer Reporting API, the one `+"`playship vitals`"+` uses. It
has to be enabled in the Google Cloud project the service account belongs
to.`)

	var page pageFlags
	list := &cobra.Command{
		Use:   "list",
		Short: "List the apps the account can see",
		Long: `List the apps the credentials can reach, with each app's package name
and its title. The title is the latest one set in Play Console, which may
not have been reviewed yet and so may differ from the one on Google Play.

No --package is needed. Use it to find a package name, or to check which
apps a service account was given.`,
		Example: `  playship apps list
  playship apps list --paginate -o table`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := page.check(cmd); err != nil {
				return err
			}
			c, err := a.reportingAPI(cmd.Context())
			if err != nil {
				return err
			}
			raw, err := page.listQuery(cmd.Context(), c, play.ReportingPrefix+"/apps:search", "apps", url.Values{})
			if err != nil {
				return err
			}
			return a.print(raw, appsTable)
		},
	}
	page.register(list)
	list.Flags().Lookup("page-size").Usage = "apps per page (API default: 50, maximum 1000)"
	cmd.AddCommand(list)
	return cmd
}

func appsTable(obj play.Object) *output.TableData {
	t := &output.TableData{Headers: []string{"PACKAGE", "TITLE"}}
	for _, app := range play.Objects(obj, "apps") {
		t.Rows = append(t.Rows, []string{play.String(app, "packageName"), play.String(app, "displayName")})
	}
	return t
}
