package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/dtkachuk28/playship/internal/output"
	"github.com/dtkachuk28/playship/internal/play"
)

func newPublishCmd(a *app) *cobra.Command {
	var aab, apk, track, mapping, nativeSymbols, deviceTierConfig string
	rf := &releaseFlags{}
	flags := &editFlags{}
	cmd := &cobra.Command{
		Use:   "publish",
		Short: "Upload a build and release it on a track in one step",
		Long: `Upload an app bundle (or APK), create a release for it on a track, and
commit, all in a single edit so either everything goes live or nothing
does.

With --dry-run the build is uploaded into a temporary edit, the whole
change is validated by Google Play, and the edit is discarded.

` + trackHelp,
		Example: `  # Ship to internal testing
  playship publish --aab app-release.aab --track internal --confirm

  # Start a 10% staged rollout on production with release notes
  playship publish --aab app-release.aab --track production --rollout 0.1 \
      --notes "en-US=Bug fixes and performance improvements" --confirm

  # Upload as a draft and finish the release in Play Console
  playship publish --aab app-release.aab --track production --status draft --confirm

  # Check that Google Play would accept the release
  playship publish --aab app-release.aab --track production --dry-run`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			kind, file, contentType, err := pickArtifact(aab, apk)
			if err != nil {
				return err
			}
			if err := requireTrack(track); err != nil {
				return err
			}
			if err := a.checkTrackPolicy(track); err != nil {
				return err
			}
			// Validate the release flags before uploading anything.
			if err := rf.preflight(cmd); err != nil {
				return err
			}
			collection := "bundles"
			if kind == "apk" {
				collection = "apks"
			}
			query, err := bundleUploadQuery(kind, deviceTierConfig)
			if err != nil {
				return err
			}

			raw, err := a.withEdit(cmd.Context(), flags, func(ctx context.Context, c *play.Client, pkg, editID string) (json.RawMessage, error) {
				// Before the upload, which can take minutes.
				if err := refuseStagedFirstRelease(ctx, c, pkg, editID, track, rf.rollout); err != nil {
					return nil, err
				}
				uploaded, err := a.uploadFile(ctx, c, play.EditPath(pkg, editID, collection), query, contentType, file)
				if err != nil {
					return nil, err
				}
				obj, err := play.DecodeObject(uploaded)
				if err != nil {
					return nil, err
				}
				versionCode := play.String(obj, "versionCode")
				if versionCode == "" {
					return nil, errors.New("upload response has no versionCode")
				}
				a.notef("Uploaded version code %s.", versionCode)

				for fileType, path := range map[string]string{"proguard": mapping, "nativeCode": nativeSymbols} {
					if path == "" {
						continue
					}
					apiPath := play.EditPath(pkg, editID, "apks", versionCode, "deobfuscationFiles", fileType)
					if _, err := a.uploadFile(ctx, c, apiPath, nil, contentTypeBinary, path); err != nil {
						return nil, fmt.Errorf("upload %s deobfuscation file: %w", fileType, err)
					}
				}

				spec, err := rf.spec(cmd, []string{versionCode})
				if err != nil {
					return nil, err
				}
				updated, err := putTrack(ctx, c, pkg, editID, track, spec.Object())
				if err != nil {
					return nil, err
				}
				return json.Marshal(map[string]json.RawMessage{kind: uploaded, "track": updated})
			})
			if err != nil {
				return err
			}
			a.noteReviewState(flags, track)
			return a.print(raw, func(obj play.Object) *output.TableData {
				if t, ok := obj["track"].(play.Object); ok {
					return trackTable(t)
				}
				return output.KeyValue(obj)
			})
		},
	}
	fl := cmd.Flags()
	fl.StringVar(&aab, "aab", "", "path to the .aab file")
	fl.StringVar(&apk, "apk", "", "path to an .apk file (instead of --aab)")
	fl.StringVar(&track, "track", "", "track to release on")
	fl.StringVar(&mapping, "mapping", "", "path to the R8/ProGuard mapping.txt for this build")
	fl.StringVar(&nativeSymbols, "native-symbols", "", "path to the native debug symbols .zip for this build")
	fl.StringVar(&deviceTierConfig, "device-tier-config", "", deviceTierConfigHelp)
	rf.register(cmd)
	flags.register(cmd, true)
	return cmd
}
