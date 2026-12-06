package cli

import (
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/dtkachuk28/playship/internal/output"
	"github.com/dtkachuk28/playship/internal/play"
)

// Device tier configs group devices by their capabilities (RAM, system on
// chip, device model) and users by country, so an app bundle can deliver
// different assets to each tier:
// https://developers.google.com/android-publisher/api-ref/rest/v3/applications.deviceTierConfigs
func newDeviceTierConfigsCmd(a *app) *cobra.Command {
	cmd := group("device-tier-configs", "List and create device tier configs",
		`List and create device tier configs. A config defines device groups (by
RAM, system on chip or device model), the device tiers built from them,
and user country sets. An app bundle targets them to deliver different
assets to each tier or country set; see "Device targeting" in the Play
Console help.

Google Play keeps every config; there is no update or delete. A config
applies to a bundle when the bundle is uploaded with
--device-tier-config (on "playship bundles upload" or "playship
publish"), naming its ID or LATEST.`)

	pages := &pageFlags{}
	list := &cobra.Command{
		Use:     "list",
		Short:   "List device tier configs, newest first",
		Example: "  playship device-tier-configs list --paginate",
		Args:    noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := pages.check(cmd); err != nil {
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
			raw, err := pages.list(cmd.Context(), c, play.AppPath(pkg, "deviceTierConfigs"), "deviceTierConfigs")
			if err != nil {
				return err
			}
			return a.print(raw, func(obj play.Object) *output.TableData {
				t := &output.TableData{Headers: []string{"CONFIG ID", "DEVICE GROUPS", "TIERS", "COUNTRY SETS"}}
				for _, cfg := range play.Objects(obj, "deviceTierConfigs") {
					var tiers []play.Object
					if set, ok := cfg["deviceTierSet"].(play.Object); ok {
						tiers = play.Objects(set, "deviceTiers")
					}
					t.Rows = append(t.Rows, []string{
						play.String(cfg, "deviceTierConfigId"),
						names(play.Objects(cfg, "deviceGroups")),
						fmt.Sprint(len(tiers)),
						names(play.Objects(cfg, "userCountrySets")),
					})
				}
				return t
			})
		},
	}
	pages.register(list)

	var getID string
	get := &cobra.Command{
		Use:     "get",
		Short:   "Show one device tier config",
		Example: "  playship device-tier-configs get --config-id 1234567890",
		Args:    noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if getID == "" {
				return usagef("--config-id is required (see \"playship device-tier-configs list\")")
			}
			pkg, err := a.packageName()
			if err != nil {
				return err
			}
			c, err := a.api(cmd.Context())
			if err != nil {
				return err
			}
			raw, err := c.Do(cmd.Context(), http.MethodGet, play.AppPath(pkg, "deviceTierConfigs", getID), nil, nil)
			if err != nil {
				return err
			}
			return a.print(raw, nil)
		},
	}
	get.Flags().StringVar(&getID, "config-id", "", "device tier config ID")

	var (
		file           string
		allowUnknown   bool
		confirmCreated bool
	)
	create := &cobra.Command{
		Use:   "create",
		Short: "Create a device tier config from a JSON file",
		Long: `Create a device tier config from a JSON file holding a DeviceTierConfig
resource: deviceGroups, deviceTierSet and, optionally, userCountrySets.
Google Play assigns the ID.

A config cannot be changed or deleted once created, and there is no dry
run, so this needs --confirm.`,
		Example: `  playship device-tier-configs get --config-id 1234567890 > tiers.json
  # edit tiers.json
  playship device-tier-configs create --file tiers.json --confirm`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			obj, err := readJSONFile(a, file)
			if err != nil {
				return err
			}
			// A config read with "get" carries its output-only ID; Google
			// Play assigns a new one.
			delete(obj, "deviceTierConfigId")
			if err := needConfirm(confirmCreated, "creates a device tier config"); err != nil {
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
			var query url.Values
			if allowUnknown {
				query = url.Values{"allowUnknownDevices": {"true"}}
			}
			raw, err := c.Do(cmd.Context(), http.MethodPost, play.AppPath(pkg, "deviceTierConfigs"), query, obj)
			if err != nil {
				return err
			}
			return a.print(raw, nil)
		},
	}
	create.Flags().StringVar(&file, "file", "", "JSON file with the DeviceTierConfig, or - for standard input")
	create.Flags().BoolVar(&allowUnknown, "allow-unknown-devices", false, "accept device IDs that Play's device catalog does not know")
	create.Flags().BoolVar(&confirmCreated, "confirm", false, "create the config")

	cmd.AddCommand(list, get, create)
	return cmd
}

// names joins the "name" field of each object.
func names(objs []play.Object) string {
	var out []string
	for _, o := range objs {
		out = append(out, play.String(o, "name"))
	}
	return strings.Join(out, ", ")
}

// readJSONFile reads a JSON object from a file, or from standard input
// when file is "-".
func readJSONFile(a *app, file string) (play.Object, error) {
	if file == "" {
		return nil, usagef("--file is required")
	}
	var data []byte
	var err error
	if file == "-" {
		data, err = io.ReadAll(a.In)
	} else {
		data, err = os.ReadFile(file)
	}
	if err != nil {
		return nil, usagef("cannot read --file: %v", err)
	}
	obj, err := play.DecodeResource(data)
	if err != nil {
		return nil, usagef("--file is not a JSON object: %v", err)
	}
	return obj, nil
}
