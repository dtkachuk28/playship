package cli

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/dtkachuk28/playship/internal/output"
	"github.com/dtkachuk28/playship/internal/play"
)

// https://developers.google.com/android-publisher/api-ref/rest/v3/systemapks.variants
func newSystemAPKsCmd(a *app) *cobra.Command {
	cmd := group("system-apks", "Manage APK variants for Android system images",
		`Manage APKs for preinstallation in an Android system image. Each variant
comes from an uploaded app bundle and a device specification. Google Play
assigns a variant ID when you create one.

Use "playship generated-apks" for the APKs Google Play generates for
ordinary app distribution. Neither group needs an edit.`)
	cmd.AddCommand(newSystemAPKReadCmd(a, false), newSystemAPKReadCmd(a, true), newSystemAPKCreateCmd(a), newSystemAPKDownloadCmd(a))
	return cmd
}

type systemAPKTarget struct {
	version, id string
}

func (t *systemAPKTarget) register(cmd *cobra.Command, single bool) {
	cmd.Flags().StringVar(&t.version, "version-code", "", "version code of the uploaded app bundle")
	if single {
		cmd.Flags().StringVar(&t.id, "variant-id", "", "system APK variant ID from system-apks list")
	}
}

func (t *systemAPKTarget) check(cmd *cobra.Command) error {
	if err := requireFlags("version-code", t.version); err != nil {
		return err
	}
	if err := checkVersionSelector(cmd, t.version); err != nil {
		return err
	}
	if cmd.Flags().Lookup("variant-id") != nil {
		if t.id == "" {
			return usagef("--variant-id is required")
		}
		id, err := strconv.ParseUint(t.id, 10, 32)
		if err != nil || strconv.FormatUint(id, 10) != t.id {
			return usagef("--variant-id must be an unsigned 32-bit integer without signs or leading zeros")
		}
	}
	return nil
}

func (t *systemAPKTarget) path(pkg string) string {
	path := play.AppPath(pkg, "systemApks", t.version, "variants")
	if t.id != "" {
		path += "/" + t.id
	}
	return path
}

func newSystemAPKReadCmd(a *app, single bool) *cobra.Command {
	var target systemAPKTarget
	cmd := &cobra.Command{
		Use:     "list",
		Short:   "List system APK variants for an uploaded bundle",
		Example: "  playship system-apks list --version-code 42",
		Args:    noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := target.check(cmd); err != nil {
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
			raw, err := c.Do(cmd.Context(), http.MethodGet, target.path(pkg), nil, nil)
			if err != nil {
				return err
			}
			if single {
				return a.print(raw, systemAPKTable)
			}
			return a.print(raw, func(obj play.Object) *output.TableData {
				return systemAPKRows(play.Objects(obj, "variants"))
			})
		},
	}
	if single {
		cmd.Use = "get"
		cmd.Short = "Show one system APK variant and its device specification"
		cmd.Example = "  playship system-apks get --version-code 42 --variant-id 7"
	}
	target.register(cmd, single)
	return cmd
}

var systemAPKOptions = []string{"uncompressedNativeLibraries", "uncompressedDexFiles", "rotated"}

func systemAPKTable(variant play.Object) *output.TableData {
	return systemAPKRows([]play.Object{variant})
}

func systemAPKRows(variants []play.Object) *output.TableData {
	t := &output.TableData{Headers: []string{"VARIANT ID", "ABIS", "LOCALES", "DPI", "OPTIONS"}}
	for _, variant := range variants {
		spec, _ := variant["deviceSpec"].(play.Object)
		opts, _ := variant["options"].(play.Object)
		var enabled []string
		for _, name := range systemAPKOptions {
			if opts[name] == true {
				enabled = append(enabled, name)
			}
		}
		t.Rows = append(t.Rows, []string{
			play.String(variant, "variantId"), strings.Join(play.Strings(spec, "supportedAbis"), ", "),
			strings.Join(play.Strings(spec, "supportedLocales"), ", "), play.String(spec, "screenDensity"), strings.Join(enabled, ", "),
		})
	}
	return t
}

func newSystemAPKCreateCmd(a *app) *cobra.Command {
	var target systemAPKTarget
	var file string
	var confirm bool
	cmd := &cobra.Command{
		Use:   "create",
		Short: "Create a system APK variant from a JSON file",
		Long: `Create a system APK from an uploaded app bundle. Supply a Variant JSON
object with a deviceSpec and optional options. For example:

  {
    "deviceSpec": {
      "supportedAbis": ["arm64-v8a", "armeabi-v7a"],
      "supportedLocales": ["en-US"],
      "screenDensity": 420
    },
    "options": {"uncompressedNativeLibraries": true}
  }

You can reuse JSON from "system-apks get". The output-only variantId
is ignored. Check the device settings and signing option before creating
the variant. The request takes effect immediately and has no dry run.`,
		Example: "  playship system-apks create --version-code 42 --file variant.json --confirm",
		Args:    noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := target.check(cmd); err != nil {
				return err
			}
			if err := requireFlags("file", file); err != nil {
				return err
			}
			if err := needConfirm(confirm, "creates a system APK variant"); err != nil {
				return err
			}
			// Refuse disallowed writes before waiting for --file -.
			if err := a.requireApply("creating a system APK variant"); err != nil {
				return err
			}
			pkg, err := a.packageName()
			if err != nil {
				return err
			}
			obj, err := readJSONFile(a, file)
			if err != nil {
				return err
			}
			if err := validateSystemAPK(obj); err != nil {
				return err
			}
			delete(obj, "variantId")
			c, err := a.api(cmd.Context())
			if err != nil {
				return err
			}
			raw, err := c.Do(cmd.Context(), http.MethodPost, target.path(pkg), nil, obj)
			if err != nil {
				return err
			}
			return a.print(raw, systemAPKTable)
		},
	}
	target.register(cmd, false)
	cmd.Flags().StringVar(&file, "file", "", "Variant JSON file, or - for standard input")
	cmd.Flags().BoolVar(&confirm, "confirm", false, "create the system APK variant")
	return cmd
}

// Check known fields without rebuilding the resource. Preserve ABI order
// and pass through new fields that Google Play may add.
func validateSystemAPK(obj play.Object) error {
	spec, ok := obj["deviceSpec"].(play.Object)
	if !ok {
		return usagef("--file must contain a deviceSpec object")
	}
	for _, field := range []string{"supportedAbis", "supportedLocales"} {
		if value, found := spec[field]; found {
			values, ok := value.([]any)
			if !ok {
				return usagef("--file: deviceSpec.%s must be an array of strings", field)
			}
			for _, v := range values {
				if s, ok := v.(string); !ok || strings.TrimSpace(s) == "" {
					return usagef("--file: deviceSpec.%s entries must be non-empty strings", field)
				}
			}
		}
	}
	if value, found := spec["screenDensity"]; found {
		n, ok := value.(json.Number)
		if _, err := strconv.ParseUint(n.String(), 10, 32); !ok || err != nil {
			return usagef("--file: deviceSpec.screenDensity must be an unsigned 32-bit integer")
		}
	}
	if value, found := obj["options"]; found {
		options, ok := value.(play.Object)
		if !ok {
			return usagef("--file: options must be an object")
		}
		for _, field := range systemAPKOptions {
			if v, found := options[field]; found {
				if _, ok := v.(bool); !ok {
					return usagef("--file: options.%s must be a boolean", field)
				}
			}
		}
	}
	return nil
}

func newSystemAPKDownloadCmd(a *app) *cobra.Command {
	var target systemAPKTarget
	var out string
	cmd := &cobra.Command{
		Use:   "download",
		Short: "Save a previously created system APK to a file",
		Long: `Download a system APK by variant ID. The APK streams to a private
temporary file beside --out. Only a complete download replaces the
destination.`,
		Example: "  playship system-apks download --version-code 42 --variant-id 7 --out system.apk",
		Args:    noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := target.check(cmd); err != nil {
				return err
			}
			return a.downloadAPK(cmd, out, func(_ *play.Client, pkg string) (string, play.Object, error) {
				return target.path(pkg) + ":download", play.Object{
					"versionCode": json.Number(target.version), "variantId": json.Number(target.id),
				}, nil
			})
		},
	}
	target.register(cmd, true)
	cmd.Flags().StringVar(&out, "out", "", "file to save the APK as")
	return cmd
}
