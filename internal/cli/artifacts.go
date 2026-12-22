package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/dtkachuk28/playship/internal/output"
	"github.com/dtkachuk28/playship/internal/play"
)

const (
	contentTypeBinary = "application/octet-stream"
	contentTypeAPK    = "application/vnd.android.package-archive"

	// mediaUpload.maxSize from the Publisher discovery document. Internal
	// app sharing accepts smaller builds than an edit does.
	maxBundleBytes    = 50 << 30
	maxAPKBytes       = 10 << 30
	maxSharedBundle   = 10 << 30
	maxSharedAPK      = 1 << 30
	maxDebugFileBytes = 2000 << 20
)

type uploadInput struct {
	*os.File
	size int64
}

func checkUploadFile(file string, info os.FileInfo, limit int64) error {
	if info.IsDir() {
		return usagef("%s is a directory", file)
	}
	if !info.Mode().IsRegular() {
		return usagef("%s is not a regular file", file)
	}
	if info.Size() == 0 {
		return usagef("%s is empty", file)
	}
	if info.Size() > limit {
		return usagef("%s exceeds the upload limit of %d bytes", file, limit)
	}
	return nil
}

// Check the type before opening a possible pipe, then check the actual
// file descriptor so a replaced path cannot invalidate the size check.
func openUpload(file string, limit int64) (*uploadInput, error) {
	info, err := os.Stat(file)
	if err != nil {
		return nil, usagef("cannot inspect upload file: %v", err)
	}
	if err := checkUploadFile(file, info, limit); err != nil {
		return nil, err
	}
	f, err := os.Open(file)
	if err != nil {
		return nil, usagef("cannot open file: %v", err)
	}
	info, err = f.Stat()
	if err != nil {
		f.Close()
		return nil, usagef("cannot inspect upload file: %v", err)
	}
	if err := checkUploadFile(file, info, limit); err != nil {
		f.Close()
		return nil, err
	}
	return &uploadInput{File: f, size: info.Size()}, nil
}

type uploadEditFunc func(ctx context.Context, c *play.Client, pkg, editID string, files []*uploadInput) (json.RawMessage, error)

// Open every input before opening an edit or deleting existing images in
// a caller's edit. Stream from these handles even if a path changes later.
func (a *app) withUploadEdit(ctx context.Context, flags *editFlags, paths []string, limit int64, fn uploadEditFunc) (json.RawMessage, error) {
	if err := a.checkEdit(flags); err != nil {
		return nil, err
	}
	files := make([]*uploadInput, 0, len(paths))
	for _, path := range paths {
		f, err := openUpload(path, limit)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		files = append(files, f)
	}
	return a.withEdit(ctx, flags, func(ctx context.Context, c *play.Client, pkg, editID string) (json.RawMessage, error) {
		return fn(ctx, c, pkg, editID, files)
	})
}

func (a *app) uploadFile(ctx context.Context, c *play.Client, apiPath string, query url.Values, contentType string, f *uploadInput) (json.RawMessage, error) {
	return a.upload(ctx, c, apiPath, query, contentType, filepath.Base(f.Name()), f, f.size)
}

// upload sends size bytes from r, showing progress if stderr is a terminal. name is
// what the progress note calls it.
func (a *app) upload(ctx context.Context, c *play.Client, apiPath string, query url.Values, contentType, name string, r io.ReaderAt, size int64) (json.RawMessage, error) {
	a.notef("Uploading %s (%s)...", name, humanSize(size))
	var progress play.ProgressFunc
	if a.ErrIsTerminal {
		progress = func(sent, total int64) {
			fmt.Fprintf(a.Err, "\r  %3d%%", sent*100/total)
			if sent == total {
				fmt.Fprintln(a.Err)
			}
		}
	}
	return c.Upload(ctx, apiPath, query, contentType, r, size, progress)
}

func humanSize(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGT"[exp])
}

// requireExt checks a file's extension before any network call.
func requireExt(flag, file string, exts ...string) error {
	if file == "" {
		return usagef("--%s is required", flag)
	}
	ext := strings.ToLower(filepath.Ext(file))
	for _, e := range exts {
		if ext == e {
			return nil
		}
	}
	return usagef("--%s expects a %s file, got %q", flag, strings.Join(exts, " or "), filepath.Base(file))
}

func versionCodeTable(field string) tableFunc {
	return func(obj play.Object) *output.TableData {
		t := &output.TableData{Headers: []string{"VERSION CODE", "SHA256"}}
		for _, item := range play.Objects(obj, field) {
			sha := play.String(item, "sha256")
			if bin, ok := item["binary"].(play.Object); ok {
				sha = play.String(bin, "sha256")
			}
			t.Rows = append(t.Rows, []string{play.String(item, "versionCode"), sha})
		}
		return t
	}
}

func newBundlesCmd(a *app) *cobra.Command {
	cmd := group("bundles", "List and upload Android App Bundles",
		`List and upload Android App Bundles (.aab).

Uploading only adds the build to Google Play; it is not served to anyone
until a release puts it on a track. To upload and release in one step, use
"playship publish".`)

	listFlags := &editFlags{}
	list := &cobra.Command{
		Use:   "list",
		Short: "List uploaded app bundles",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			raw, err := a.withEdit(cmd.Context(), listFlags, func(ctx context.Context, c *play.Client, pkg, editID string) (json.RawMessage, error) {
				return c.Do(ctx, http.MethodGet, play.EditPath(pkg, editID, "bundles"), nil, nil)
			})
			if err != nil {
				return err
			}
			return a.print(raw, versionCodeTable("bundles"))
		},
	}
	listFlags.register(list, false)

	var aab, deviceTierConfig string
	uploadFlags := &editFlags{}
	upload := &cobra.Command{
		Use:     "upload",
		Short:   "Upload an app bundle without releasing it",
		Example: "  playship bundles upload --aab app/build/outputs/bundle/release/app-release.aab --confirm",
		Args:    noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := requireExt("aab", aab, ".aab"); err != nil {
				return err
			}
			query, err := bundleUploadQuery("bundle", deviceTierConfig)
			if err != nil {
				return err
			}
			raw, err := a.withUploadEdit(cmd.Context(), uploadFlags, []string{aab}, maxBundleBytes, func(ctx context.Context, c *play.Client, pkg, editID string, files []*uploadInput) (json.RawMessage, error) {
				return a.uploadFile(ctx, c, play.EditPath(pkg, editID, "bundles"), query, contentTypeBinary, files[0])
			})
			if err != nil {
				return err
			}
			return a.print(raw, nil)
		},
	}
	upload.Flags().StringVar(&aab, "aab", "", "path to the .aab file")
	upload.Flags().StringVar(&deviceTierConfig, "device-tier-config", "", deviceTierConfigHelp)
	uploadFlags.register(upload, true)

	cmd.AddCommand(list, upload)
	return cmd
}

func newApksCmd(a *app) *cobra.Command {
	cmd := group("apks", "List and upload APKs",
		`List and upload APKs. New apps on Google Play must publish with Android
App Bundles; see "playship bundles".

An organization that uses Managed Google Play can also register an APK it
hosts itself, with "add-externally-hosted".`)

	listFlags := &editFlags{}
	list := &cobra.Command{
		Use:   "list",
		Short: "List uploaded APKs",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			raw, err := a.withEdit(cmd.Context(), listFlags, func(ctx context.Context, c *play.Client, pkg, editID string) (json.RawMessage, error) {
				return c.Do(ctx, http.MethodGet, play.EditPath(pkg, editID, "apks"), nil, nil)
			})
			if err != nil {
				return err
			}
			return a.print(raw, versionCodeTable("apks"))
		},
	}
	listFlags.register(list, false)

	var apk string
	uploadFlags := &editFlags{}
	upload := &cobra.Command{
		Use:   "upload",
		Short: "Upload an APK without releasing it",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := requireExt("apk", apk, ".apk"); err != nil {
				return err
			}
			raw, err := a.withUploadEdit(cmd.Context(), uploadFlags, []string{apk}, maxAPKBytes, func(ctx context.Context, c *play.Client, pkg, editID string, files []*uploadInput) (json.RawMessage, error) {
				return a.uploadFile(ctx, c, play.EditPath(pkg, editID, "apks"), nil, contentTypeAPK, files[0])
			})
			if err != nil {
				return err
			}
			return a.print(raw, nil)
		},
	}
	upload.Flags().StringVar(&apk, "apk", "", "path to the .apk file")
	uploadFlags.register(upload, true)

	cmd.AddCommand(list, upload, newApksAddExternallyHostedCmd(a))
	return cmd
}

func newInternalSharingCmd(a *app) *cobra.Command {
	cmd := group("internal-sharing", "Share builds through internal app sharing",
		`Upload a build to internal app sharing and get a download link for
testers. Shared builds skip review and do not need a new version code.`)

	var aab, apk string
	var confirm, dryRun bool
	upload := &cobra.Command{
		Use:   "upload",
		Short: "Upload a build and print its download URL",
		Long: `Upload a build to internal app sharing and print its download URL. The
build is shared as soon as it is uploaded, and anyone who has the link
and is an internal app sharing tester can install it, so this requires
--confirm. There is no dry run: Google Play has nothing to validate
without sharing the build.

Internal app sharing has terms of service of its own. Until an account
owner accepts them in Play Console (Internal app sharing, under Setup in
the app's menu), Google Play refuses every upload with TOS_NOT_ACCEPTED,
and only after receiving the whole file.`,
		Example: "  playship internal-sharing upload --aab app-release.aab --confirm | jq -r .downloadUrl",
		Args:    noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if dryRun {
				return usagef("internal sharing has no dry run: the build is shared with testers as soon as it is uploaded; pass --confirm to upload it")
			}
			kind, file, contentType, err := pickArtifact(aab, apk)
			if err != nil {
				return err
			}
			if !confirm {
				return usagef("this shares the build with testers at once; pass --confirm to upload it")
			}
			// Say no before reading the file; the client would refuse
			// the request anyway.
			if err := a.requireApply("uploading to internal app sharing shares the build at once"); err != nil {
				return err
			}
			limit := int64(maxSharedBundle)
			if kind == "apk" {
				limit = maxSharedAPK
			}
			input, err := openUpload(file, limit)
			if err != nil {
				return err
			}
			defer input.Close()
			pkg, err := a.packageName()
			if err != nil {
				return err
			}
			c, err := a.api(cmd.Context())
			if err != nil {
				return err
			}
			// The method path is .../applications/internalappsharing/{package}/artifacts/{bundle|apk}.
			apiPath := play.APIPrefix + "/applications/internalappsharing/" + url.PathEscape(pkg) + "/artifacts/" + kind
			raw, err := a.uploadFile(cmd.Context(), c, apiPath, nil, contentType, input)
			if err != nil {
				return err
			}
			return a.print(raw, nil)
		},
	}
	upload.Flags().StringVar(&aab, "aab", "", "path to an .aab file")
	upload.Flags().StringVar(&apk, "apk", "", "path to an .apk file")
	upload.Flags().BoolVar(&confirm, "confirm", false, "upload and share the build")
	// Refused with an explanation rather than cobra's "unknown flag".
	upload.Flags().BoolVar(&dryRun, "dry-run", false, "not supported: internal sharing has no dry run")
	_ = upload.Flags().MarkHidden("dry-run")
	cmd.AddCommand(upload)
	return cmd
}

// pickArtifact validates that exactly one of --aab / --apk was given. kind
// is "bundle" or "apk".
func pickArtifact(aab, apk string) (kind, file, contentType string, err error) {
	switch {
	case aab != "" && apk != "":
		return "", "", "", usagef("pass either --aab or --apk, not both")
	case aab != "":
		return "bundle", aab, contentTypeBinary, requireExt("aab", aab, ".aab")
	case apk != "":
		return "apk", apk, contentTypeAPK, requireExt("apk", apk, ".apk")
	}
	return "", "", "", usagef("--aab or --apk is required")
}

const deviceTierConfigHelp = `device tier config whose tiers the bundle's assets target: its ID, or LATEST for the last one created (see "playship device-tier-configs list")`

// bundleUploadQuery names the device tier config Google Play uses to build
// a bundle's APKs. Only bundles have one.
func bundleUploadQuery(kind, deviceTierConfig string) (url.Values, error) {
	if deviceTierConfig == "" {
		return nil, nil
	}
	if kind != "bundle" {
		return nil, usagef("--device-tier-config applies to app bundles; drop it or upload an .aab")
	}
	return url.Values{"deviceTierConfigId": {deviceTierConfig}}, nil
}
