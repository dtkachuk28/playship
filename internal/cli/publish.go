package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strconv"

	"github.com/spf13/cobra"

	"github.com/dtkachuk28/playship/internal/output"
	"github.com/dtkachuk28/playship/internal/play"
)

func newPublishCmd(a *app) *cobra.Command {
	var (
		aabs, apks, mappings, symbols, retain []string
		track, deviceTierConfig               string
	)
	rf := &releaseFlags{}
	flags := &editFlags{}
	cmd := &cobra.Command{
		Use:   "publish",
		Short: "Upload a build and release it on a track in one step",
		Long: `Upload an app bundle (or APK), create a release for it on a track, and
commit, all in a single edit so either everything goes live or nothing
does.

Before uploading a build, check --notes-dir and --notes offline with
"playship releases lint-notes".

With --dry-run the build is uploaded into a temporary edit, the whole
change is validated by Google Play, and the edit is discarded.

A release can hold several builds: repeat --aab, or --apk for an app
that publishes several APKs. Give --mapping and --native-symbols once
per build, in the same order. --retain-version-code keeps builds from an
earlier release in this one, such as an APK whose expansion files the
new builds still need. During a staged rollout of the new release, the
completed release on the track keeps serving everyone else.

` + countryHelp + `

` + trackHelp,
		Example: `  # Ship to internal testing
  playship publish --aab app-release.aab --track internal --confirm

  # Start a 10% staged rollout on production with release notes
  playship publish --aab app-release.aab --track production --rollout 0.1 \
      --notes "en-US=Bug fixes and performance improvements" --confirm

  # The same, only in New Zealand and Australia
  playship publish --aab app-release.aab --track production --rollout 0.1 \
      --country NZ,AU --confirm

  # Upload as a draft and finish the release in Play Console
  playship publish --aab app-release.aab --track production --status draft --confirm

  # Check that Google Play would accept the release
  playship publish --aab app-release.aab --track production --dry-run

  # Release two APKs, each with its mapping file, and keep version code 30
  playship publish --apk phone.apk --apk tablet.apk --mapping phone-mapping.txt \
      --mapping tablet-mapping.txt --retain-version-code 30 --track production --confirm`,
		Args: noReleaseArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			builds, err := publishBuilds(aabs, apks, mappings, symbols)
			if err != nil {
				return err
			}
			if err := requireTrack(track); err != nil {
				return err
			}
			if err := a.checkTrackPolicy(track); err != nil {
				return err
			}
			if err := rf.checkTrack(track); err != nil {
				return err
			}
			if err := a.checkEdit(flags); err != nil {
				return err
			}
			retained, err := retainedCodes(splitList(retain))
			if err != nil {
				return err
			}
			// Validate the release flags before uploading anything.
			if err := rf.preflight(cmd); err != nil {
				return err
			}
			query, err := bundleUploadQuery(builds[0].kind, deviceTierConfig)
			if err != nil {
				return err
			}
			// A missing file for a later build must not leave earlier
			// uploads staged in a caller's edit.
			for _, b := range builds {
				if err := b.preflight(); err != nil {
					return err
				}
			}

			raw, err := a.withEdit(cmd.Context(), flags, func(ctx context.Context, c *play.Client, pkg, editID string) (json.RawMessage, error) {
				// Before the upload, which can take minutes.
				if err := refuseStagedFirstRelease(ctx, c, pkg, editID, track, rf.rollout); err != nil {
					return nil, err
				}
				uploaded := map[string][]json.RawMessage{}
				var versionCodes []string
				for _, b := range builds {
					raw, err := a.uploadPath(ctx, c, play.EditPath(pkg, editID, b.collection()), query, b.contentType(), b.file)
					if err != nil {
						return nil, err
					}
					obj, err := play.DecodeObject(raw)
					if err != nil {
						return nil, err
					}
					versionCode := play.String(obj, "versionCode")
					if versionCode == "" {
						return nil, errors.New("upload response has no versionCode")
					}
					a.notef("Uploaded version code %s.", versionCode)
					uploaded[b.kind] = append(uploaded[b.kind], raw)
					versionCodes = append(versionCodes, versionCode)

					for fileType, file := range map[string]publishFile{"proguard": b.mapping, "nativeCode": b.symbols} {
						if file.path == "" {
							continue
						}
						apiPath := play.EditPath(pkg, editID, "apks", versionCode, "deobfuscationFiles", fileType)
						if _, err := a.uploadPath(ctx, c, apiPath, nil, contentTypeBinary, file); err != nil {
							return nil, fmt.Errorf("upload %s deobfuscation file for version code %s: %w", fileType, versionCode, err)
						}
					}
				}
				for _, code := range retained {
					if !slices.Contains(versionCodes, code) {
						versionCodes = append(versionCodes, code)
					}
				}

				spec, err := rf.spec(cmd, versionCodes)
				if err != nil {
					return nil, err
				}
				updated, err := putTrack(ctx, c, pkg, editID, track, spec.Object())
				if err != nil {
					return nil, err
				}
				out := map[string]any{"track": updated}
				if len(builds) == 1 {
					out[builds[0].kind] = uploaded[builds[0].kind][0]
				} else {
					for kind, list := range uploaded {
						out[kind+"s"] = list
					}
				}
				return json.Marshal(out)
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
	fl.StringArrayVar(&aabs, "aab", nil, "path to an .aab file (repeatable, for a release with several builds)")
	fl.StringArrayVar(&apks, "apk", nil, "path to an .apk file (repeatable)")
	fl.StringVar(&track, "track", "", "track to release on")
	fl.StringArrayVar(&mappings, "mapping", nil, "path to the R8/ProGuard mapping.txt for a build; with several builds, one per build in order (repeatable)")
	fl.StringArrayVar(&symbols, "native-symbols", nil, "path to the native debug symbols .zip for a build; with several builds, one per build in order (repeatable)")
	fl.StringArrayVar(&retain, "retain-version-code", nil, "version code from an earlier release to keep in this one (repeatable or comma-separated)")
	fl.StringVar(&deviceTierConfig, "device-tier-config", "", deviceTierConfigHelp)
	rf.register(cmd)
	flags.register(cmd, true)
	return cmd
}

type publishFile struct {
	path  string
	limit int64
}

// A release can have many artifacts. Recheck each path as it is needed
// so the whole set does not have to stay open throughout publication.
func (a *app) uploadPath(ctx context.Context, c *play.Client, apiPath string, query url.Values, contentType string, file publishFile) (json.RawMessage, error) {
	f, err := openUpload(file.path, file.limit)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return a.uploadFile(ctx, c, apiPath, query, contentType, f)
}

// publishBuild is one file publish uploads, with the debug files that go
// with it.
type publishBuild struct {
	kind                   string
	file, mapping, symbols publishFile
}

func (b publishBuild) preflight() error {
	for _, file := range []publishFile{b.file, b.mapping, b.symbols} {
		if file.path == "" {
			continue
		}
		f, err := openUpload(file.path, file.limit)
		if err != nil {
			return err
		}
		if err := f.Close(); err != nil {
			return err
		}
	}
	return nil
}

func (b publishBuild) collection() string {
	if b.kind == "apk" {
		return "apks"
	}
	return "bundles"
}

func (b publishBuild) contentType() string {
	if b.kind == "apk" {
		return contentTypeAPK
	}
	return contentTypeBinary
}

// publishBuilds checks the build flags before anything is sent. The builds
// are all bundles or all APKs, in the order given; --mapping and
// --native-symbols pair with them in that order.
func publishBuilds(aabs, apks, mappings, symbols []string) ([]publishBuild, error) {
	var builds []publishBuild
	for _, f := range aabs {
		if err := requireExt("aab", f, ".aab"); err != nil {
			return nil, err
		}
		builds = append(builds, publishBuild{kind: "bundle", file: publishFile{f, maxBundleBytes}})
	}
	for _, f := range apks {
		if err := requireExt("apk", f, ".apk"); err != nil {
			return nil, err
		}
		builds = append(builds, publishBuild{kind: "apk", file: publishFile{f, maxAPKBytes}})
	}
	if len(aabs) > 0 && len(apks) > 0 {
		return nil, usagef("pass either --aab or --apk, not both")
	}
	if len(builds) == 0 {
		return nil, usagef("--aab or --apk is required")
	}
	for _, pair := range []struct {
		flag  string
		files []string
		set   func(*publishBuild, publishFile)
	}{
		{"mapping", mappings, func(b *publishBuild, f publishFile) { b.mapping = f }},
		{"native-symbols", symbols, func(b *publishBuild, f publishFile) { b.symbols = f }},
	} {
		if len(pair.files) == 0 {
			continue
		}
		if len(pair.files) != len(builds) {
			return nil, usagef("give one --%s per build: %d for %d builds. They pair with the builds in the order given", pair.flag, len(pair.files), len(builds))
		}
		for i, f := range pair.files {
			if f == "" {
				return nil, usagef("--%s needs a file path for build %d", pair.flag, i+1)
			}
			pair.set(&builds[i], publishFile{f, maxDebugFileBytes})
		}
	}
	return builds, nil
}

// retainedCodes checks --retain-version-code values.
func retainedCodes(values []string) ([]string, error) {
	var codes []string
	for _, v := range values {
		if n, err := strconv.ParseInt(v, 10, 64); err != nil || n < 1 {
			return nil, usagef("--retain-version-code %q is not a version code", v)
		}
		if !slices.Contains(codes, v) {
			codes = append(codes, v)
		}
	}
	return codes, nil
}
