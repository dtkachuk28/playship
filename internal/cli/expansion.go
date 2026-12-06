package cli

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"strconv"

	"github.com/spf13/cobra"

	"github.com/dtkachuk28/playship/internal/output"
	"github.com/dtkachuk28/playship/internal/play"
)

// maxExpansionFile is the API's limit on an uploaded expansion file.
const maxExpansionFile = 2 << 30

// Expansion files (OBB) carry extra content for an APK. They belong to APKs
// only: apps published with app bundles use asset packs instead.
// https://developers.google.com/android-publisher/api-ref/rest/v3/edits.expansionfiles
func newExpansionFilesCmd(a *app) *cobra.Command {
	cmd := group("expansion-files", "Manage APK expansion files (OBB)",
		`Read, upload and share APK expansion files: the main and patch .obb
files an APK can carry for content too large for the APK itself.

Expansion files belong to APKs. Apps published with Android App Bundles
cannot use them and deliver large content with Play Asset Delivery
instead. Each APK has at most one main and one patch file, either
uploaded to it or referenced from another APK of the same app.`)
	cmd.AddCommand(newExpansionGetCmd(a), newExpansionUploadCmd(a), newExpansionReferenceCmd(a))
	return cmd
}

// expansionTarget is the APK and file type every expansion-files command
// names.
type expansionTarget struct {
	versionCode int
	fileType    string
}

func (t *expansionTarget) register(cmd *cobra.Command) {
	cmd.Flags().IntVar(&t.versionCode, "version-code", 0, "version code of the APK")
	cmd.Flags().StringVar(&t.fileType, "type", "main", "expansion file type: main or patch")
}

// check validates the flags before any network call.
func (t *expansionTarget) check() error {
	if t.versionCode < 1 {
		return usagef("--version-code is required: the version code of an uploaded APK")
	}
	if t.fileType != "main" && t.fileType != "patch" {
		return usagef("--type %q is not main or patch", t.fileType)
	}
	return nil
}

func (t *expansionTarget) path(pkg, editID string) string {
	return play.EditPath(pkg, editID, "apks", strconv.Itoa(t.versionCode), "expansionFiles", t.fileType)
}

func (t *expansionTarget) table(obj play.Object) *output.TableData {
	if file, ok := obj["expansionFile"].(play.Object); ok {
		obj = file
	}
	size, ref := play.String(obj, "fileSize"), play.String(obj, "referencesVersion")
	if size != "" {
		if n, err := strconv.ParseInt(size, 10, 64); err == nil {
			size = humanSize(n)
		}
	}
	return &output.TableData{
		Headers: []string{"VERSION CODE", "TYPE", "SIZE", "REFERENCES VERSION"},
		Rows:    [][]string{{strconv.Itoa(t.versionCode), t.fileType, size, ref}},
	}
}

func newExpansionGetCmd(a *app) *cobra.Command {
	var target expansionTarget
	flags := &editFlags{}
	cmd := &cobra.Command{
		Use:   "get",
		Short: "Show an APK's expansion file",
		Long: `Show an APK's main or patch expansion file: its size if a file was
uploaded to the APK, or the version code of the APK whose file it
references.`,
		Example: "  playship expansion-files get --version-code 42 --type main",
		Args:    noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := target.check(); err != nil {
				return err
			}
			raw, err := a.withEdit(cmd.Context(), flags, func(ctx context.Context, c *play.Client, pkg, editID string) (json.RawMessage, error) {
				return c.Do(ctx, http.MethodGet, target.path(pkg, editID), nil, nil)
			})
			if err != nil {
				return err
			}
			return a.print(raw, target.table)
		},
	}
	target.register(cmd)
	flags.register(cmd, false)
	return cmd
}

func newExpansionUploadCmd(a *app) *cobra.Command {
	var (
		target expansionTarget
		file   string
	)
	flags := &editFlags{}
	cmd := &cobra.Command{
		Use:   "upload",
		Short: "Upload an expansion file to an APK",
		Long: `Upload a main or patch expansion file, up to 2 GiB, and attach it to an
APK. The APK must have been uploaded in the same edit or before.
Google Play serves the file with the APK once a release includes it.`,
		Example: `  playship expansion-files upload --version-code 42 --type main --file main.42.com.example.app.obb --confirm
  playship expansion-files upload --version-code 42 --type patch --file patch.obb --edit <id>`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := target.check(); err != nil {
				return err
			}
			if file == "" {
				return usagef("--file is required: the .obb expansion file to upload")
			}
			if info, err := os.Stat(file); err == nil && info.Size() > maxExpansionFile {
				return usagef("%s is larger than 2 GiB, Google Play's limit for an expansion file", file)
			}
			raw, err := a.withEdit(cmd.Context(), flags, func(ctx context.Context, c *play.Client, pkg, editID string) (json.RawMessage, error) {
				return a.uploadFile(ctx, c, target.path(pkg, editID), nil, contentTypeBinary, file)
			})
			if err != nil {
				return err
			}
			return a.print(raw, target.table)
		},
	}
	target.register(cmd)
	cmd.Flags().StringVar(&file, "file", "", "path to the .obb file")
	flags.register(cmd, true)
	return cmd
}

func newExpansionReferenceCmd(a *app) *cobra.Command {
	var (
		target expansionTarget
		from   int
	)
	flags := &editFlags{}
	cmd := &cobra.Command{
		Use:   "reference",
		Short: "Use another APK's expansion file",
		Long: `Make an APK use the main or patch expansion file of another APK of the
same app, instead of uploading the file again. The other APK must have
the file uploaded to it, not referenced.`,
		Example: "  playship expansion-files reference --version-code 43 --type main --from-version-code 42 --confirm",
		Args:    noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := target.check(); err != nil {
				return err
			}
			if from < 1 {
				return usagef("--from-version-code is required: the APK whose expansion file to use")
			}
			if from == target.versionCode {
				return usagef("--from-version-code names the same APK as --version-code")
			}
			raw, err := a.withEdit(cmd.Context(), flags, func(ctx context.Context, c *play.Client, pkg, editID string) (json.RawMessage, error) {
				return c.Do(ctx, http.MethodPatch, target.path(pkg, editID), nil, play.Object{"referencesVersion": from})
			})
			if err != nil {
				return err
			}
			return a.print(raw, target.table)
		},
	}
	target.register(cmd)
	cmd.Flags().IntVar(&from, "from-version-code", 0, "version code of the APK whose expansion file to use")
	flags.register(cmd, true)
	return cmd
}
