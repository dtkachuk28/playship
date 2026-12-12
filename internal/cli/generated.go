package cli

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/dtkachuk28/playship/internal/output"
	"github.com/dtkachuk28/playship/internal/play"
)

// Generated APKs are the APKs Google Play builds and signs from an uploaded
// app bundle: https://developers.google.com/android-publisher/api-ref/rest/v3/generatedapks
func newGeneratedAPKsCmd(a *app) *cobra.Command {
	cmd := group("generated-apks", "List and download the APKs Google Play generated from a bundle",
		`List and download the APKs that Google Play generated and signed from an
uploaded app bundle: the universal APK, split APKs, standalone APKs for
older devices, asset pack slices and recovery modules.

They are signed with the app signing key, so they are the same files
Google Play serves: useful for testing on a device, or for distribution
outside Google Play.`)
	cmd.AddCommand(newGeneratedAPKsListCmd(a), newGeneratedAPKsDownloadCmd(a))
	return cmd
}

func versionCodeArg(v int) (string, error) {
	if v <= 0 {
		return "", usagef("--version-code is required: the version code of an uploaded app bundle")
	}
	return strconv.Itoa(v), nil
}

func newGeneratedAPKsListCmd(a *app) *cobra.Command {
	var versionCode int
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List the APKs generated from an app bundle",
		Long: `List the APKs generated from an app bundle, grouped by the key they are
signed with. Each has a download ID for "playship generated-apks download".`,
		Example: "  playship generated-apks list --version-code 21",
		Args:    noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			code, err := versionCodeArg(versionCode)
			if err != nil {
				return err
			}
			pkg, err := a.packageName()
			if err != nil {
				return err
			}
			c, err := a.api(cmd.Context())
			if err != nil {
				return err
			}
			raw, err := c.Do(cmd.Context(), http.MethodGet, play.AppPath(pkg, "generatedApks", code), nil, nil)
			if err != nil {
				return err
			}
			return a.print(raw, generatedAPKsTable)
		},
	}
	cmd.Flags().IntVar(&versionCode, "version-code", 0, "version code of the app bundle")
	return cmd
}

// generatedAPKsTable shows one row per downloadable file.
func generatedAPKsTable(obj play.Object) *output.TableData {
	t := &output.TableData{Headers: []string{"KIND", "MODULE", "SPLIT / VARIANT", "DOWNLOAD ID", "SIGNING CERTIFICATE"}}
	for _, key := range play.Objects(obj, "generatedApks") {
		cert := play.String(key, "certificateSha256Hash")
		if len(cert) > 12 {
			cert = cert[:12] + "…"
		}
		add := func(kind, module, split string, item play.Object) {
			t.Rows = append(t.Rows, []string{kind, module, split, play.String(item, "downloadId"), cert})
		}
		if u, ok := key["generatedUniversalApk"].(play.Object); ok {
			add("universal", "", "", u)
		}
		for _, kinds := range []struct{ field, kind string }{
			{"generatedSplitApks", "split"},
			{"unprotectedGeneratedSplitApks", "split (unprotected)"},
		} {
			for _, s := range play.Objects(key, kinds.field) {
				add(kinds.kind, play.String(s, "moduleName"), splitLabel(s), s)
			}
		}
		for _, kinds := range []struct{ field, kind string }{
			{"generatedStandaloneApks", "standalone"},
			{"unprotectedGeneratedStandaloneApks", "standalone (unprotected)"},
		} {
			for _, s := range play.Objects(key, kinds.field) {
				add(kinds.kind, "", "variant "+output.Cell(s["variantId"]), s)
			}
		}
		for _, s := range play.Objects(key, "generatedAssetPackSlices") {
			add("asset pack slice", play.String(s, "moduleName"), play.String(s, "sliceId"), s)
		}
		for _, s := range play.Objects(key, "generatedRecoveryModules") {
			add("recovery module", play.String(s, "moduleName"), play.String(s, "recoveryId")+" ("+play.String(s, "recoveryStatus")+")", s)
		}
	}
	return t
}

func splitLabel(s play.Object) string {
	split := play.String(s, "splitId")
	if split == "" {
		split = "base"
	}
	return split + ", variant " + output.Cell(s["variantId"])
}

func newGeneratedAPKsDownloadCmd(a *app) *cobra.Command {
	var (
		versionCode int
		downloadID  string
		universal   bool
		out         string
	)
	cmd := &cobra.Command{
		Use:   "download",
		Short: "Download one APK generated from an app bundle",
		Long: `Download one APK generated from an app bundle, by its download ID from
"playship generated-apks list", or the universal APK with --universal.

The APK streams to a private temporary file beside --out. A complete
download replaces the destination. An interrupted, partial or empty
download leaves the previous file intact.`,
		Example: `  playship generated-apks download --version-code 21 --universal --out app-universal.apk
  playship generated-apks download --version-code 21 --download-id <id> --out base-arm64.apk`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			code, err := versionCodeArg(versionCode)
			if err != nil {
				return err
			}
			if cmd.Flags().Changed("download-id") && strings.TrimSpace(downloadID) == "" {
				return usagef("--download-id cannot be blank")
			}
			if universal == (downloadID != "") {
				return usagef("say which APK to download: --download-id <id> (from \"playship generated-apks list\") or --universal")
			}
			return a.downloadAPK(cmd, out, func(c *play.Client, pkg string) (string, play.Object, error) {
				if universal {
					if downloadID, err = universalDownloadID(cmd, c, pkg, code); err != nil {
						return "", nil, err
					}
				}
				path := play.AppPath(pkg, "generatedApks", code, "downloads", downloadID+":download")
				return path, play.Object{"versionCode": versionCode, "downloadId": downloadID}, nil
			})
		},
	}
	cmd.Flags().IntVar(&versionCode, "version-code", 0, "version code of the app bundle")
	cmd.Flags().StringVar(&downloadID, "download-id", "", "download ID from \"playship generated-apks list\"")
	cmd.Flags().BoolVar(&universal, "universal", false, "download the universal APK")
	cmd.Flags().StringVar(&out, "out", "", "file to save the APK as")
	return cmd
}

// downloadAPK checks the destination before any API calls, including
// resolving a universal APK's download ID. Both APK services use the
// same private file and replacement checks.
func (a *app) downloadAPK(cmd *cobra.Command, out string, resolve func(*play.Client, string) (string, play.Object, error)) error {
	if strings.TrimSpace(out) == "" {
		return usagef("--out is required: the file to save the APK as")
	}
	dir, name := filepath.Split(out)
	if name == "" || name == "." || name == ".." {
		return usagef("--out %q is not a file name", out)
	}
	if dir == "" {
		dir = "."
	}
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return usagef("--out: directory %q does not exist", dir)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return usagef("--out: %v", err)
	}
	defer root.Close()
	if info, err := root.Lstat(name); err == nil {
		if !info.Mode().IsRegular() && info.Mode()&os.ModeSymlink == 0 {
			return usagef("--out %q is not a regular file or symlink", out)
		}
	} else if !os.IsNotExist(err) {
		return usagef("--out: %v", err)
	}
	pkg, err := a.packageName()
	if err != nil {
		return err
	}
	file, err := newPrivateFile(root)
	if err != nil {
		return fmt.Errorf("save %s: %w", out, err)
	}
	defer file.discard()
	c, err := a.api(cmd.Context())
	if err != nil {
		return err
	}
	path, result, err := resolve(c, pkg)
	if err != nil {
		return err
	}
	a.notef("Downloading %s...", out)
	n, err := c.Download(cmd.Context(), path, file)
	if err != nil {
		return err
	}
	if err := checkAPKDownload(file.File); err != nil {
		return err
	}
	if err := file.install(name); err != nil {
		return fmt.Errorf("save %s: %w", out, err)
	}
	result["path"], result["bytes"] = out, n
	return a.printValue(result, nil)
}

// Proxies sometimes answer with a sign-in page or a JSON error and
// status 200. Check a bounded prefix before replacing an existing APK.
// This guards against those responses, not a corrupt or unsigned APK.
func checkAPKDownload(file *os.File) error {
	prefix, err := io.ReadAll(io.NewSectionReader(file, 0, 512))
	if err != nil {
		return err
	}
	prefix = bytes.TrimSpace(bytes.TrimPrefix(prefix, []byte("\uFEFF")))
	if len(prefix) == 0 {
		return fmt.Errorf("downloaded APK is empty")
	}
	if prefix[0] == '{' || strings.HasPrefix(http.DetectContentType(prefix), "text/html") {
		return fmt.Errorf("expected an APK but received JSON or HTML. Check the API endpoint and proxy settings")
	}
	return nil
}

// universalDownloadID finds the universal APK's download ID. An app that
// changed its signing key has one per key; then the choice is the user's.
func universalDownloadID(cmd *cobra.Command, c *play.Client, pkg, code string) (string, error) {
	raw, err := c.Do(cmd.Context(), http.MethodGet, play.AppPath(pkg, "generatedApks", code), nil, nil)
	if err != nil {
		return "", err
	}
	obj, err := play.DecodeObject(raw)
	if err != nil {
		return "", err
	}
	var ids []string
	for _, key := range play.Objects(obj, "generatedApks") {
		if u, ok := key["generatedUniversalApk"].(play.Object); ok && play.String(u, "downloadId") != "" {
			ids = append(ids, play.String(u, "downloadId"))
		}
	}
	switch len(ids) {
	case 0:
		return "", fmt.Errorf("Google Play generated no universal APK for version code %s", code)
	case 1:
		return ids[0], nil
	default:
		return "", usagef("version code %s has %d universal APKs, one per signing key; pick one with --download-id (see \"playship generated-apks list\")", code, len(ids))
	}
}
