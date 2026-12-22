package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/spf13/cobra"

	"github.com/dtkachuk28/playship/internal/output"
	"github.com/dtkachuk28/playship/internal/play"
)

const trackHelp = `Track identifiers are defined by Google Play. Run "playship tracks list" to
see the ones your app has: production, the open testing track, the internal
testing track, and any closed testing tracks you created. Form factor
tracks carry a prefix, for example wear:production or tv:production.`

func newTracksCmd(a *app) *cobra.Command {
	cmd := group("tracks", "List and inspect release tracks",
		"List and inspect an app's release tracks and the releases on them.\n\n"+trackHelp)
	cmd.AddCommand(newTracksListCmd(a), newTracksGetCmd(a), newTracksAvailabilityCmd(a), newTracksCreateCmd(a))
	return cmd
}

func requireTrack(track string) error {
	if track == "" {
		return usagef("--track is required; run `playship tracks list` to see track names")
	}
	return nil
}

func newTracksListCmd(a *app) *cobra.Command {
	flags := &editFlags{}
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List all tracks and their releases",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			raw, err := a.withEdit(cmd.Context(), flags, func(ctx context.Context, c *play.Client, pkg, editID string) (json.RawMessage, error) {
				return c.Do(ctx, http.MethodGet, play.EditPath(pkg, editID, "tracks"), nil, nil)
			})
			if err != nil {
				return err
			}
			return a.print(raw, func(obj play.Object) *output.TableData {
				return releaseTable(play.Objects(obj, "tracks"))
			})
		},
	}
	flags.register(cmd, false)
	return cmd
}

func newTracksGetCmd(a *app) *cobra.Command {
	var track string
	flags := &editFlags{}
	cmd := &cobra.Command{
		Use:   "get",
		Short: "Show one track and its releases",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := requireTrack(track); err != nil {
				return err
			}
			raw, err := a.withEdit(cmd.Context(), flags, func(ctx context.Context, c *play.Client, pkg, editID string) (json.RawMessage, error) {
				return c.Do(ctx, http.MethodGet, play.EditPath(pkg, editID, "tracks", track), nil, nil)
			})
			if err != nil {
				return err
			}
			return a.print(raw, trackTable)
		},
	}
	cmd.Flags().StringVar(&track, "track", "", "track identifier")
	flags.register(cmd, false)
	return cmd
}

func newTracksCreateCmd(a *app) *cobra.Command {
	var track, formFactor string
	flags := &editFlags{}
	cmd := &cobra.Command{
		Use:   "create",
		Short: "Create a closed testing track",
		Long: `Create a custom closed testing track. Closed testing is the only track
type the API can create.

The name of a Wear OS or Android Automotive OS track starts with "wear:"
or "automotive:" and needs the matching --form-factor. Turn the form
factor on first, under Advanced settings in Play Console.`,
		Example: `  playship tracks create --track qa-team --dry-run
  playship tracks create --track wear:qa-team --form-factor wear --confirm`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := requireTrack(track); err != nil {
				return err
			}
			ff := strings.ToUpper(formFactor)
			switch ff {
			case "DEFAULT", "WEAR", "AUTOMOTIVE":
			default:
				return usagef("invalid --form-factor %q (want default, wear or automotive)", formFactor)
			}
			for _, name := range []string{"wear", "automotive"} {
				prefixed := strings.HasPrefix(track, name+":")
				if wanted := ff == strings.ToUpper(name); wanted && !prefixed {
					return usagef("the name of a track with --form-factor %s starts with %q, e.g. --track %s:%s", name, name+":", name, track)
				} else if prefixed && !wanted {
					return usagef("track %q needs --form-factor %s", track, name)
				}
			}
			raw, err := a.withEdit(cmd.Context(), flags, func(ctx context.Context, c *play.Client, pkg, editID string) (json.RawMessage, error) {
				body := play.Object{"track": track, "formFactor": ff, "type": "CLOSED_TESTING"}
				return c.Do(ctx, http.MethodPost, play.EditPath(pkg, editID, "tracks"), nil, body)
			})
			if err != nil {
				return err
			}
			return a.print(raw, trackTable)
		},
	}
	cmd.Flags().StringVar(&track, "track", "", "name for the new track")
	cmd.Flags().StringVar(&formFactor, "form-factor", "default", "form factor: default, wear or automotive")
	flags.register(cmd, true)
	return cmd
}

// trackTable renders a single Track resource.
func trackTable(obj play.Object) *output.TableData {
	return releaseTable([]play.Object{obj})
}

// releaseTable renders one row per release; tracks with no releases get a
// single row so they still show up.
func releaseTable(tracks []play.Object) *output.TableData {
	t := &output.TableData{Headers: []string{"TRACK", "STATUS", "VERSION CODES", "ROLLOUT", "COUNTRIES", "NAME"}}
	for _, track := range tracks {
		name := play.String(track, "track")
		releases := play.Objects(track, "releases")
		if len(releases) == 0 {
			t.Rows = append(t.Rows, []string{name, "-", "", "", "", ""})
			continue
		}
		for _, rel := range releases {
			t.Rows = append(t.Rows, []string{
				name,
				play.String(rel, "status"),
				strings.Join(play.Strings(rel, "versionCodes"), ", "),
				rolloutCell(rel),
				countryList(rel),
				play.String(rel, "name"),
			})
		}
	}
	return t
}

func rolloutCell(rel play.Object) string {
	if f, ok := play.UserFraction(rel); ok {
		return fmt.Sprintf("%.4g%%", f*100)
	}
	if play.String(rel, "status") == play.StatusCompleted {
		return "100%"
	}
	return ""
}

// Country availability is read through an edit; the API has no method to
// change it.
// https://developers.google.com/android-publisher/api-ref/rest/v3/edits.countryavailability
func newTracksAvailabilityCmd(a *app) *cobra.Command {
	var track string
	flags := &editFlags{}
	cmd := &cobra.Command{
		Use:   "availability",
		Short: "Show the countries where a track's releases are available",
		Long: `Show the countries and regions where the releases on a track are
available, whether they are available in the rest of the world, and
whether the track uses the production track's countries.

A track that syncs with production reports production's countries. A
country is listed even if only some carriers in it are targeted. The
table shortens a long country list; --output json has all of it. The
internal testing track has no country availability.

Google Play has no method to change country availability; change it in
Play Console.`,
		Example: "  playship tracks availability --track production",
		Args:    noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := requireTrack(track); err != nil {
				return err
			}
			raw, err := a.withEdit(cmd.Context(), flags, func(ctx context.Context, c *play.Client, pkg, editID string) (json.RawMessage, error) {
				return c.Do(ctx, http.MethodGet, play.EditPath(pkg, editID, "countryAvailability", track), nil, nil)
			})
			if err != nil {
				return err
			}
			return a.print(raw, func(obj play.Object) *output.TableData {
				var codes []string
				for _, c := range play.Objects(obj, "countries") {
					codes = append(codes, play.String(c, "countryCode"))
				}
				return &output.TableData{
					Headers: []string{"TRACK", "SYNCED WITH PRODUCTION", "REST OF WORLD", "COUNTRIES"},
					Rows:    [][]string{{track, yesNo(obj["syncWithProduction"] == true), yesNo(obj["restOfWorld"] == true), fmt.Sprintf("%d: %s", len(codes), strings.Join(codes, ", "))}},
				}
			})
		},
	}
	cmd.Flags().StringVar(&track, "track", "", "track identifier")
	flags.register(cmd, false)
	return cmd
}

func yesNo(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}
