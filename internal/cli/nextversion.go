package cli

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"

	"github.com/spf13/cobra"

	"github.com/dtkachuk28/playship/internal/output"
	"github.com/dtkachuk28/playship/internal/play"
)

// newReleasesNextVersionCodeCmd finds the version code a new build should
// use. Google Play refuses any version code it has seen before, on a
// track or only uploaded, so every source counts.
func newReleasesNextVersionCodeCmd(a *app) *cobra.Command {
	flags := &editFlags{}
	cmd := &cobra.Command{
		Use:   "next-version-code",
		Short: "Print the next unused version code",
		Long: `Print the highest version code Google Play has for the app, and the next
one, for a CI build to use. Google Play refuses a version code it has
seen before, so this counts every release on every track and every
uploaded app bundle and APK, released or not.

This opens a temporary edit to read, as other reads do; run it before
the build, not while another playship command is running for the app.`,
		Example: `  playship releases next-version-code
  ./gradlew bundleRelease -PversionCode=$(playship releases next-version-code -o json | jq -r .nextVersionCode)`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			raw, err := a.withEdit(cmd.Context(), flags, func(ctx context.Context, c *play.Client, pkg, editID string) (json.RawMessage, error) {
				var best highestCode
				tracks, err := getObject(ctx, c, play.EditPath(pkg, editID, "tracks"))
				if err != nil {
					return nil, err
				}
				for _, t := range play.Objects(tracks, "tracks") {
					for _, rel := range play.Objects(t, "releases") {
						for _, code := range play.Strings(rel, "versionCodes") {
							best.consider(code, "track "+play.String(t, "track"))
						}
					}
				}
				for _, kind := range []string{"bundles", "apks"} {
					list, err := getObject(ctx, c, play.EditPath(pkg, editID, kind))
					if err != nil {
						return nil, err
					}
					for _, item := range play.Objects(list, kind) {
						best.consider(play.String(item, "versionCode"), "uploaded "+map[string]string{"bundles": "app bundle", "apks": "APK"}[kind])
					}
				}
				if best.code == 0 {
					a.notef("Google Play has no version codes for this app yet; the first build can use 1.")
				}
				return json.Marshal(map[string]any{
					"highestVersionCode": best.code,
					"nextVersionCode":    best.code + 1,
					"foundIn":            best.where,
				})
			})
			if err != nil {
				return err
			}
			return a.print(raw, func(obj play.Object) *output.TableData {
				return &output.TableData{
					Headers: []string{"NEXT VERSION CODE", "HIGHEST", "FOUND IN"},
					Rows:    [][]string{{play.String(obj, "nextVersionCode"), play.String(obj, "highestVersionCode"), play.String(obj, "foundIn")}},
				}
			})
		},
	}
	flags.register(cmd, false)
	return cmd
}

// highestCode keeps the highest version code seen and where it was first
// seen.
type highestCode struct {
	code  int64
	where string
}

func (h *highestCode) consider(code, where string) {
	n, err := strconv.ParseInt(code, 10, 64)
	if err != nil || n <= h.code {
		return
	}
	h.code, h.where = n, where
}

func getObject(ctx context.Context, c *play.Client, path string) (play.Object, error) {
	raw, err := c.Do(ctx, http.MethodGet, path, nil, nil)
	if err != nil {
		return nil, err
	}
	return play.DecodeObject(nonEmpty(raw))
}
