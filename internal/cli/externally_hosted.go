package cli

import (
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/dtkachuk28/playship/internal/play"
)

// newApksAddExternallyHostedCmd registers an APK that Google Play does
// not store: the organization hosts the file and Google Play is told
// where it is and what is in it.
func newApksAddExternallyHostedCmd(a *app) *cobra.Command {
	var file, apk string
	flags := &editFlags{}
	cmd := &cobra.Command{
		Use:   "add-externally-hosted",
		Short: "Register an APK hosted outside Google Play",
		Long: `Add an APK to the app without uploading it: the file stays on your own
server and Google Play is given its address and a description of it.

Google Play allows this only for organizations that use Managed Google
Play, and only for an app whose distribution is restricted to the
organization. For any other app, upload the build with "playship apks
upload" or "playship bundles upload".

--file is a JSON file holding the description, Google's
ExternallyHostedApk: externallyHostedUrl (an https address), versionCode,
versionName, applicationLabel, minimumSdk, fileSize, fileSha1Base64,
fileSha256Base64, certificateBase64s, iconBase64, and what the APK asks
for in usesPermissions, usesFeatures and nativeCodes. packageName may be
left out; if it is there it must be the app's.

--apk names a local copy of the hosted file. playship then fills in
fileSize, fileSha1Base64 and fileSha256Base64 from it, and refuses to go
on if the file gives different values, which catches a description
written for another build. The copy is only read; it is not uploaded.

The APK is added but not released: put its version code on a track with
"playship releases create".`,
		Example: `  playship apks add-externally-hosted --file hosted.json --apk app-release.apk --dry-run
  playship apks add-externally-hosted --file hosted.json --apk app-release.apk --confirm`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			desc, err := readJSONFile(a, file)
			if err != nil {
				return err
			}
			// Google's request wraps the description; accept it either way.
			if inner, ok := desc["externallyHostedApk"].(map[string]any); ok && len(desc) == 1 {
				desc = inner
			}
			if address, _ := desc["externallyHostedUrl"].(string); !strings.HasPrefix(address, "https://") {
				return usagef("--file must have an externallyHostedUrl that starts with https://")
			}
			if desc["versionCode"] == nil {
				return usagef("--file must have a versionCode")
			}
			pkg, err := a.packageName()
			if err != nil {
				return err
			}
			if in, present := desc["packageName"]; present && in != pkg {
				return usagef("--file is for package %v, but the selected app is %s", in, pkg)
			}
			desc["packageName"] = pkg
			if apk != "" {
				if err := requireExt("apk", apk, ".apk"); err != nil {
					return err
				}
				if err := describeHostedFile(desc, apk); err != nil {
					return err
				}
			}
			raw, err := a.withEdit(cmd.Context(), flags, func(ctx context.Context, c *play.Client, pkg, editID string) (json.RawMessage, error) {
				return c.Do(ctx, http.MethodPost, play.EditPath(pkg, editID, "apks", "externallyHosted"), nil,
					play.Object{"externallyHostedApk": desc})
			})
			if err != nil {
				return err
			}
			return a.print(raw, nil)
		},
	}
	cmd.Flags().StringVar(&file, "file", "", "JSON file describing the hosted APK, or - for standard input")
	cmd.Flags().StringVar(&apk, "apk", "", "local copy of the hosted .apk, to fill in its size and checksums")
	flags.register(cmd, true)
	return cmd
}

// describeHostedFile fills in the size and checksums of the local copy,
// and refuses a description that already gives other values.
func describeHostedFile(desc play.Object, path string) error {
	f, err := os.Open(path)
	if err != nil {
		return usagef("cannot read --apk: %v", err)
	}
	defer f.Close()
	sum1, sum256 := sha1.New(), sha256.New()
	size, err := io.Copy(io.MultiWriter(sum1, sum256), f)
	if err != nil {
		return usagef("cannot read --apk: %v", err)
	}
	// fileSize is a string in Google's schema, as 64-bit integers are.
	for _, field := range []struct{ name, value string }{
		{"fileSize", fmt.Sprint(size)},
		{"fileSha1Base64", base64.StdEncoding.EncodeToString(sum1.Sum(nil))},
		{"fileSha256Base64", base64.StdEncoding.EncodeToString(sum256.Sum(nil))},
	} {
		if in, present := desc[field.name]; present && fmt.Sprint(in) != field.value {
			return usagef("--file gives %s %v, but --apk has %s: the description is for another file", field.name, in, field.value)
		}
		desc[field.name] = field.value
	}
	return nil
}
