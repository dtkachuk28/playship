package cli

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/spf13/cobra"

	"github.com/dtkachuk28/playship/internal/play"
)

func newDetailsCmd(a *app) *cobra.Command {
	cmd := group("details", "Read and update app contact details",
		"Read and update the app's user-visible contact details and default language.")

	getFlags := &editFlags{}
	get := &cobra.Command{
		Use:   "get",
		Short: "Show contact details and default language",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			raw, err := a.withEdit(cmd.Context(), getFlags, func(ctx context.Context, c *play.Client, pkg, editID string) (json.RawMessage, error) {
				return c.Do(ctx, http.MethodGet, play.EditPath(pkg, editID, "details"), nil, nil)
			})
			if err != nil {
				return err
			}
			return a.print(raw, nil)
		},
	}
	getFlags.register(get, false)

	var email, phone, website, language string
	updFlags := &editFlags{}
	update := &cobra.Command{
		Use:     "update",
		Short:   "Update contact details or the default language",
		Long:    "Update the given fields. Fields that are not passed keep their current value.",
		Example: "  playship details update --contact-email support@example.com --confirm",
		Args:    noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			body := play.Object{}
			for flag, field := range map[string]struct {
				name  string
				value *string
			}{
				"contact-email":    {"contactEmail", &email},
				"contact-phone":    {"contactPhone", &phone},
				"contact-website":  {"contactWebsite", &website},
				"default-language": {"defaultLanguage", &language},
			} {
				if cmd.Flags().Changed(flag) {
					body[field.name] = *field.value
				}
			}
			if len(body) == 0 {
				return usagef("nothing to update: pass --contact-email, --contact-phone, --contact-website or --default-language")
			}
			raw, err := a.withEdit(cmd.Context(), updFlags, func(ctx context.Context, c *play.Client, pkg, editID string) (json.RawMessage, error) {
				return c.Do(ctx, http.MethodPatch, play.EditPath(pkg, editID, "details"), nil, body)
			})
			if err != nil {
				return err
			}
			return a.print(raw, nil)
		},
	}
	uf := update.Flags()
	uf.StringVar(&email, "contact-email", "", "user-visible support email")
	uf.StringVar(&phone, "contact-phone", "", "user-visible support phone number")
	uf.StringVar(&website, "contact-website", "", "user-visible website")
	uf.StringVar(&language, "default-language", "", "default language tag, e.g. en-US")
	updFlags.register(update, true)

	cmd.AddCommand(get, update)
	return cmd
}

func newTestersCmd(a *app) *cobra.Command {
	cmd := group("testers", "Manage the Google Groups that can test a track",
		`Read and set the Google Groups whose members can test a track.

The API only manages Google Groups. Tester email lists can only be edited
in Play Console.`)

	var getTrackName string
	getFlags := &editFlags{}
	get := &cobra.Command{
		Use:   "get",
		Short: "Show the tester groups of a track",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := requireTrack(getTrackName); err != nil {
				return err
			}
			raw, err := a.withEdit(cmd.Context(), getFlags, func(ctx context.Context, c *play.Client, pkg, editID string) (json.RawMessage, error) {
				return c.Do(ctx, http.MethodGet, play.EditPath(pkg, editID, "testers", getTrackName), nil, nil)
			})
			if err != nil {
				return err
			}
			return a.print(raw, nil)
		},
	}
	get.Flags().StringVar(&getTrackName, "track", "", "track identifier")
	getFlags.register(get, false)

	var updTrack string
	var groups []string
	updFlags := &editFlags{}
	update := &cobra.Command{
		Use:   "update",
		Short: "Set the tester groups of a track",
		Long: `Replace the track's tester groups with the given list. Omit --google-group
to clear the list. A blank group is an error.

The account needs the permission "Manage testing tracks and edit tester
lists" in Play Console.`,
		Example: `  playship testers update --track internal \
      --google-group qa@example.com --google-group beta@example.com --confirm`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := requireTrack(updTrack); err != nil {
				return err
			}
			list, err := nonBlankList("google-group", groups)
			if err != nil {
				return err
			}
			if list == nil {
				list = []string{} // An omitted flag clears the list with [], not null.
			}
			raw, err := a.withEdit(cmd.Context(), updFlags, func(ctx context.Context, c *play.Client, pkg, editID string) (json.RawMessage, error) {
				return c.Do(ctx, http.MethodPut, play.EditPath(pkg, editID, "testers", updTrack), nil, play.Object{"googleGroups": list})
			})
			if err != nil {
				return err
			}
			return a.print(raw, nil)
		},
	}
	update.Flags().StringVar(&updTrack, "track", "", "track identifier")
	update.Flags().StringArrayVar(&groups, "google-group", nil, "Google Group email address (repeatable or comma-separated)")
	updFlags.register(update, true)

	cmd.AddCommand(get, update)
	return cmd
}
