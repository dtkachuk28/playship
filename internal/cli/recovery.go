package cli

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/dtkachuk28/playship/internal/output"
	"github.com/dtkachuk28/playship/internal/play"
)

// App recovery fixes a broken release on devices that already installed it,
// by asking those users to update with a remote in-app update:
// https://developers.google.com/android-publisher/api-ref/rest/v3/apprecovery
func newAppRecoveryCmd(a *app) *cobra.Command {
	cmd := group("app-recovery", "Recover users stuck on a broken app version",
		`Create, deploy and cancel app recovery actions. A recovery action asks
users of a broken app version to update, with a remote in-app update,
even if the app itself cannot prompt them. It targets app versions, and
optionally regions or Android API levels.

The usual order: release a fixed version, create a recovery action (a
draft), test the recovery module it generates (see "playship
generated-apks list"), then deploy it. Deploying reaches every targeted
user at once.`)
	cmd.AddCommand(newRecoveryListCmd(a), newRecoveryCreateCmd(a), newRecoveryTargetingCmd(a),
		newRecoveryStateCmd(a, "deploy", "Deploy a draft recovery action to its users",
			`Deploy a recovery action that is a draft. It becomes active for every
targeted user at once.`, "deploys the recovery action to every targeted user"),
		newRecoveryStateCmd(a, "cancel", "Cancel a recovery action",
			`Cancel a recovery action that is active. Its status becomes canceled.`, "cancels the recovery action"),
	)
	return cmd
}

func newRecoveryListCmd(a *app) *cobra.Command {
	var versionCode int
	cmd := &cobra.Command{
		Use:     "list",
		Short:   "List the recovery actions for an app version",
		Example: "  playship app-recovery list --version-code 20",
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
			raw, err := c.Do(cmd.Context(), http.MethodGet, play.AppPath(pkg, "appRecoveries"), url.Values{"versionCode": {code}}, nil)
			if err != nil {
				return err
			}
			return a.print(raw, func(obj play.Object) *output.TableData {
				t := &output.TableData{Headers: []string{"RECOVERY ID", "STATUS", "CREATED", "DEPLOYED"}}
				for _, r := range play.Objects(obj, "recoveryActions") {
					t.Rows = append(t.Rows, []string{
						play.String(r, "appRecoveryId"),
						strings.ToLower(strings.TrimPrefix(play.String(r, "status"), "RECOVERY_STATUS_")),
						play.String(r, "createTime"), play.String(r, "deployTime"),
					})
				}
				return t
			})
		},
	}
	cmd.Flags().IntVar(&versionCode, "version-code", 0, "app version code the recovery actions target")
	return cmd
}

// recoveryTargets are the targeting flags that both create and
// add-targeting take.
type recoveryTargets struct {
	regions  []string
	sdks     []int
	allUsers bool
}

func (t *recoveryTargets) register(cmd *cobra.Command) {
	fl := cmd.Flags()
	fl.StringSliceVar(&t.regions, "region", nil, "target users in this region, e.g. US (repeatable)")
	fl.IntSliceVar(&t.sdks, "sdk-level", nil, "target devices on this Android API level, e.g. 34 (repeatable)")
	fl.BoolVar(&t.allUsers, "all-users", false, "target every user of the targeted versions")
}

// build adds the targeting to obj and reports whether there was any.
func (t *recoveryTargets) build(obj play.Object) (bool, error) {
	if t.allUsers && (len(t.regions) > 0 || len(t.sdks) > 0) {
		return false, usagef("--all-users already targets everyone; leave out --region and --sdk-level")
	}
	if t.allUsers {
		obj["allUsers"] = play.Object{"isAllUsersRequested": true}
	}
	if len(t.regions) > 0 {
		var codes []string
		for _, r := range t.regions {
			r = strings.ToUpper(strings.TrimSpace(r))
			if !regionCode.MatchString(r) {
				return false, usagef("--region %q is not a two-letter region code such as US", r)
			}
			codes = append(codes, r)
		}
		obj["regions"] = play.Object{"regionCode": codes}
	}
	if len(t.sdks) > 0 {
		var levels []string
		for _, l := range t.sdks {
			if l < 1 {
				return false, usagef("--sdk-level %d is not an Android API level", l)
			}
			levels = append(levels, strconv.Itoa(l))
		}
		obj["androidSdks"] = play.Object{"sdkLevels": levels}
	}
	return t.allUsers || len(t.regions) > 0 || len(t.sdks) > 0, nil
}

func newRecoveryCreateCmd(a *app) *cobra.Command {
	var (
		versions               []int
		versionFrom, versionTo int
		targets                recoveryTargets
		confirm                bool
	)
	cmd := &cobra.Command{
		Use:   "create",
		Short: "Create a draft recovery action",
		Long: `Create a recovery action, as a draft, that asks users of the targeted app
versions to update with a remote in-app update. It reaches nobody until
"playship app-recovery deploy". Google Play also generates a recovery
module for testing, listed by "playship generated-apks list".

Target app versions with --version-code (repeatable) or with
--version-from and --version-to, and users with --all-users, or with
--region and --sdk-level. Only the kinds of user targeting chosen here
can be widened later with "playship app-recovery add-targeting".

The draft is created at once, so this needs --confirm.`,
		Example: `  playship app-recovery create --version-code 20 --all-users --confirm
  playship app-recovery create --version-from 18 --version-to 20 --region US --region CA --confirm`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			targeting := play.Object{}
			switch {
			case len(versions) > 0 && (versionFrom > 0 || versionTo > 0):
				return usagef("give versions as --version-code or as --version-from and --version-to, not both")
			case len(versions) > 0:
				var codes []string
				for _, v := range versions {
					if v < 1 {
						return usagef("--version-code %d is not a version code", v)
					}
					codes = append(codes, strconv.Itoa(v))
				}
				targeting["versionList"] = play.Object{"versionCodes": codes}
			case versionFrom > 0 && versionTo > 0:
				if versionFrom > versionTo {
					return usagef("--version-from %d is above --version-to %d", versionFrom, versionTo)
				}
				targeting["versionRange"] = play.Object{"versionCodeStart": strconv.Itoa(versionFrom), "versionCodeEnd": strconv.Itoa(versionTo)}
			case versionFrom > 0 || versionTo > 0:
				return usagef("--version-from and --version-to go together")
			default:
				return usagef("say which app versions to recover: --version-code, or --version-from and --version-to")
			}
			targeted, err := targets.build(targeting)
			if err != nil {
				return err
			}
			if !targeted {
				return usagef("say which users to target: --all-users, or --region and/or --sdk-level")
			}
			if err := needConfirm(confirm, "creates a draft recovery action"); err != nil {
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
			body := play.Object{
				"targeting":         targeting,
				"remoteInAppUpdate": play.Object{"isRemoteInAppUpdateRequested": true},
			}
			raw, err := c.Do(cmd.Context(), http.MethodPost, play.AppPath(pkg, "appRecoveries"), nil, body)
			if err != nil {
				return err
			}
			return a.print(raw, nil)
		},
	}
	fl := cmd.Flags()
	fl.IntSliceVar(&versions, "version-code", nil, "app version code to recover (repeatable)")
	fl.IntVar(&versionFrom, "version-from", 0, "lowest app version code to recover, with --version-to")
	fl.IntVar(&versionTo, "version-to", 0, "highest app version code to recover, inclusive")
	targets.register(cmd)
	fl.BoolVar(&confirm, "confirm", false, "create the draft")
	return cmd
}

func newRecoveryTargetingCmd(a *app) *cobra.Command {
	var (
		id      string
		targets recoveryTargets
		confirm bool
	)
	cmd := &cobra.Command{
		Use:   "add-targeting",
		Short: "Widen a recovery action to more users",
		Long: `Add regions or Android API levels to a recovery action, or widen it to
all users. Only the kinds of targeting the action was created with can be
widened. On an active action this reaches the added users at once, so it
needs --confirm.`,
		Example: "  playship app-recovery add-targeting --recovery-id 123 --region MX --confirm",
		Args:    noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if id == "" {
				return usagef("--recovery-id is required (see \"playship app-recovery list\")")
			}
			update := play.Object{}
			targeted, err := targets.build(update)
			if err != nil {
				return err
			}
			if !targeted {
				return usagef("say whom to add: --all-users, --region or --sdk-level")
			}
			if err := needConfirm(confirm, "widens the recovery action"); err != nil {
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
			raw, err := c.Do(cmd.Context(), http.MethodPost, play.AppPath(pkg, "appRecoveries", id+":addTargeting"), nil, play.Object{"targetingUpdate": update})
			if err != nil {
				return err
			}
			return a.print(nonEmpty(raw), nil)
		},
	}
	cmd.Flags().StringVar(&id, "recovery-id", "", "recovery action ID")
	targets.register(cmd)
	cmd.Flags().BoolVar(&confirm, "confirm", false, "apply the change")
	return cmd
}

func newRecoveryStateCmd(a *app, verb, short, long, what string) *cobra.Command {
	var (
		id      string
		confirm bool
	)
	cmd := &cobra.Command{
		Use:     verb,
		Short:   short,
		Long:    long + " There is no dry run, so this needs --confirm.",
		Example: "  playship app-recovery " + verb + " --recovery-id 123 --confirm",
		Args:    noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if id == "" {
				return usagef("--recovery-id is required (see \"playship app-recovery list\")")
			}
			if err := needConfirm(confirm, what); err != nil {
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
			raw, err := c.Do(cmd.Context(), http.MethodPost, play.AppPath(pkg, "appRecoveries", id+":"+verb), nil, play.Object{})
			if err != nil {
				return err
			}
			return a.print(nonEmpty(raw), nil)
		},
	}
	cmd.Flags().StringVar(&id, "recovery-id", "", "recovery action ID")
	cmd.Flags().BoolVar(&confirm, "confirm", false, "apply the change")
	return cmd
}
