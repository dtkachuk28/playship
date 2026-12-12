package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/dtkachuk28/playship/internal/auth"
	"github.com/dtkachuk28/playship/internal/config"
	"github.com/dtkachuk28/playship/internal/keychain"
	"github.com/dtkachuk28/playship/internal/output"
	"github.com/dtkachuk28/playship/internal/play"
)

func newAuthCmd(a *app) *cobra.Command {
	cmd := group("auth", "Manage credentials and profiles",
		`Manage the credentials playship uses to call the Google Play Developer API.

Credentials are resolved in this order:
  1. --service-account flag
  2. PLAYSHIP_ACCESS_TOKEN             an OAuth access token
  3. PLAYSHIP_SERVICE_ACCOUNT_JSON     key file content (raw JSON or base64)
  4. PLAYSHIP_SERVICE_ACCOUNT          key file path
  5. PLAYSHIP_SERVICE_ACCOUNT_COMMAND  a command that prints the key
  6. the active profile (saved with "playship auth login")
  7. Application Default Credentials (GOOGLE_APPLICATION_CREDENTIALS,
     gcloud, workload identity federation)

A profile records where the key is, never the key itself: a file path, an
item in the system keychain (--keychain), or a command that prints the key
(--key-command).`)
	cmd.AddCommand(newAuthLoginCmd(a), newAuthUpdateCmd(a), newAuthStatusCmd(a), newAuthListCmd(a), newAuthUseCmd(a), newAuthLogoutCmd(a))
	return cmd
}

// Storage kinds reported for a profile.
const (
	storageFile     = "file"
	storageKeychain = "keychain"
	storageCommand  = "command"
)

func profileStorage(p config.Profile) string {
	switch {
	case p.Keychain:
		return storageKeychain
	case p.KeyCommand != "":
		return storageCommand
	}
	return storageFile
}

// The global --profile selects credentials. Do not silently change a
// different profile when a command also has a --name target or default.
func (a *app) checkProfileTarget(name string) error {
	if a.profile != "" && a.profile != name {
		return usagef("--profile conflicts with the profile this command would change. Use --name to select the intended profile")
	}
	return nil
}

func newAuthLoginCmd(a *app) *cobra.Command {
	var name, keyCommand, policyName, reportsBucket string
	var skipValidation, useKeychain bool
	cmd := &cobra.Command{
		Use:   "login",
		Short: "Save a service account key as a profile",
		Long: `Save a named profile that tells playship where a service account key is.
The saved profile becomes the default. When replacing an existing
profile, its policy stays in force unless you pass --policy.
Use --name to choose the profile to save. An explicit --profile must
agree with that name.

There are three ways to keep the key:

  --service-account FILE              record the file's path; the file stays
                                      where it is
  --service-account FILE --keychain   copy the key into the system keychain
                                      (macOS, Windows or Linux). You can
                                      then delete the file.
  --key-command COMMAND               run COMMAND each time and read the key
                                      from its output, for password managers

Unless --skip-validation is passed, playship requests an access token to
confirm the key works, and when --package is given it also confirms the
account can read that app.

--policy limits what the profile may do, whatever flags a command is given:

  read-only      reading only
  dry-run        reading, and rehearsing changes with --dry-run
  no-production  everything except changing the production track:
                 releasing, promoting, rolling out, halting or
                 completing there, even as a dry run. Other changes,
                 such as the store listing or prices, are allowed.
  full           everything (the default for a new profile)

The PLAYSHIP_POLICY environment variable sets the same limit for a shell or
a CI job. The stricter of the two applies, and no flag can loosen either.`,
		Example: `  playship auth login --service-account ~/keys/play.json --package com.example.app
  playship auth login --service-account ~/Downloads/key.json --keychain --package com.example.app
  playship auth login --key-command "op read op://Private/play-key/key.json" --package com.example.app
  playship auth login --name client-a --service-account ./client-a.json`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := a.checkProfileTarget(name); err != nil {
				return err
			}
			switch {
			case keyCommand != "" && (a.serviceAccount != "" || useKeychain):
				return usagef("--key-command cannot be combined with --service-account or --keychain")
			case keyCommand == "" && a.serviceAccount == "":
				return usagef("--service-account is required (or --key-command)")
			}
			if useKeychain {
				if err := keychain.CheckAccount(name); err != nil {
					return &usageError{msg: err.Error()}
				}
			}
			cfg, err := a.config()
			if err != nil {
				return err
			}
			old, hadProfile := cfg.Profiles[name]
			if hadProfile && !cmd.Flags().Changed("policy") {
				policyName = old.Policy
			}
			profilePolicy, err := play.ParsePolicy(policyName)
			if err != nil {
				return usagef("--policy: %v", err)
			}
			if reportsBucket != "" {
				if reportsBucket, err = play.ReportsBucket(reportsBucket); err != nil {
					return usagef("--reports-bucket: %v", err)
				}
			}

			profile := config.Profile{Package: a.pkg, ReportsBucket: reportsBucket}
			if profilePolicy != play.PolicyFull {
				profile.Policy = string(profilePolicy)
			}
			result := map[string]any{"profile": name, "package": a.pkg, "validated": !skipValidation}
			setIf(result, "reports_bucket", reportsBucket)
			var (
				opts    auth.Options // how to reach the key, for validation
				keyData []byte
				keyPath string
			)
			if keyCommand != "" {
				profile.KeyCommand = keyCommand
				opts = auth.Options{ProfileCommand: keyCommand, ProfileName: name}
			} else {
				var err error
				if keyPath, err = filepath.Abs(a.serviceAccount); err != nil {
					return err
				}
				if keyData, err = os.ReadFile(keyPath); err != nil {
					return usagef("cannot read key file: %v", err)
				}
				src, err := auth.Inspect(keyData)
				if err != nil {
					return usagef("%s: %v", keyPath, err)
				}
				result["client_email"] = src.ClientEmail
				opts = auth.Options{FlagPath: keyPath}
				if useKeychain {
					profile.Keychain = true
				} else {
					profile.ServiceAccount = keyPath
					result["service_account"] = keyPath
				}
			}
			result["storage"] = profileStorage(profile)
			result["policy"] = string(profilePolicy)

			if !skipValidation {
				src, err := a.validate(cmd.Context(), opts, a.pkg)
				if err != nil {
					return err
				}
				result["client_email"] = src.ClientEmail
			}

			cfg.Set(name, profile)
			cfg.DefaultProfile = name
			if useKeychain {
				// Store the key only once it is known to work.
				var compact bytes.Buffer
				if err := json.Compact(&compact, keyData); err != nil {
					return usagef("%s: not valid JSON", keyPath)
				}
				err := saveKeychainProfile(cfg, a.keychain(), name, compact.Bytes())
				if errors.Is(err, keychain.ErrUnsupported) {
					return usagef("--keychain cannot be used here: %v. Use --key-command with your password manager, or a key file", err)
				}
				if err != nil {
					return err
				}
			} else {
				if err := cfg.Save(); err != nil {
					return err
				}
				// Leave the old key available until the profile on disk no
				// longer needs it.
				if hadProfile && old.Keychain {
					a.forgetKeychainItem(name)
				}
			}
			a.notef("Saved profile %q to %s", name, cfg.FilePath())
			if useKeychain {
				a.notef("The key is now in the keychain. playship no longer needs %s; delete it when you are ready.", keyPath)
			}
			return a.printValue(result, nil)
		},
	}
	cmd.Flags().StringVar(&name, "name", config.DefaultProfileName, "profile name")
	cmd.Flags().BoolVar(&useKeychain, "keychain", false, "store the key in the system keychain instead of recording the file path (macOS Keychain, Windows Credential Manager, or the Linux Secret Service)")
	cmd.Flags().StringVar(&keyCommand, "key-command", "", "shell command that prints the key file's content, raw or base64")
	cmd.Flags().BoolVar(&skipValidation, "skip-validation", false, "save the profile without contacting Google")
	cmd.Flags().StringVar(&policyName, "policy", "", "limit what this profile may do: full (new profiles), no-production, dry-run or read-only")
	cmd.Flags().StringVar(&reportsBucket, "reports-bucket", "", "the developer account's reports bucket, as a name or a gs:// URI, used by playship reports")
	return cmd
}

func newAuthUpdateCmd(a *app) *cobra.Command {
	var name, reportsBucket string
	cmd := &cobra.Command{
		Use:   "update",
		Short: "Change a saved profile's default package or reports bucket",
		Long: `Change the defaults saved in a profile without touching its key: the
package (--package) and the reports bucket (--reports-bucket) that
"playship reports" lists. Pass an empty value to remove one.

The reports bucket belongs to the developer account. To find it, open
Download reports in Play Console, pick any report and click "Copy Cloud
Storage URI"; it looks like gs://pubsite_prod_rev_01234567890987654321.

Nothing is sent to Google.`,
		Example: `  playship auth update --reports-bucket gs://pubsite_prod_rev_01234567890987654321
  playship auth update --name client-a --package com.example.other`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			setPackage := cmd.Flags().Changed("package")
			setBucket := cmd.Flags().Changed("reports-bucket")
			if !setPackage && !setBucket {
				return usagef("nothing to change: pass --package or --reports-bucket")
			}
			if setBucket && reportsBucket != "" {
				var err error
				if reportsBucket, err = play.ReportsBucket(reportsBucket); err != nil {
					return usagef("--reports-bucket: %v", err)
				}
			}
			cfg, err := a.config()
			if err != nil {
				return err
			}
			if name == "" {
				name = a.profile
			}
			if name == "" {
				name = os.Getenv(EnvProfile)
			}
			if name == "" {
				name = cfg.DefaultProfile
			}
			if err := a.checkProfileTarget(name); err != nil {
				return err
			}
			profile, ok := cfg.Profiles[name]
			if !ok && name != "" {
				return usagef("profile %q not found; run `playship auth list`", name)
			}
			if !ok {
				return usagef("no profile to update; save one first with `playship auth login`, or see `playship auth list`")
			}
			if setPackage {
				profile.Package = a.pkg
			}
			if setBucket {
				profile.ReportsBucket = reportsBucket
			}
			cfg.Profiles[name] = profile
			if err := cfg.Save(); err != nil {
				return err
			}
			a.notef("Updated profile %q in %s", name, cfg.FilePath())
			return a.printValue(map[string]any{"profile": name, "package": profile.Package, "reports_bucket": profile.ReportsBucket}, nil)
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "profile to change (default: the active profile)")
	cmd.Flags().StringVar(&reportsBucket, "reports-bucket", "", "the developer account's reports bucket, as a name or a gs:// URI")
	return cmd
}

// validate confirms that exactly the given key source can obtain a token
// and, when pkg is set, that the account can read the app. The check does
// not open an edit, so it cannot disturb work in progress.
func (a *app) validate(ctx context.Context, opts auth.Options, pkg string) (auth.Source, error) {
	opts.Keychain = a.keychain()
	ts, src, err := auth.ResolveExplicit(ctx, opts)
	if err != nil {
		return src, &authError{err: err}
	}
	if _, err := ts.Token(); err != nil {
		return src, &authError{err: fmt.Errorf("could not obtain an access token: %w", err)}
	}
	if pkg == "" {
		return src, nil
	}
	return src, a.newClient(ctx, ts, os.Getenv(EnvBaseURL)).CheckAppAccess(ctx, pkg)
}

// Keep any previous key in memory until the profile has been saved. A
// keychain that stores a key in parts can also fail midway through Set.
func saveKeychainProfile(cfg *config.Config, store keychain.Store, name string, key []byte) error {
	if err := cfg.CheckUnchanged(); err != nil {
		return err
	}
	previous, err := store.Get(name)
	hadKey := err == nil
	if err != nil && !errors.Is(err, keychain.ErrNotFound) {
		return err
	}
	if hadKey && bytes.Equal(previous, key) {
		return cfg.Save()
	}
	if err = store.Set(name, key); err == nil {
		err = cfg.Save()
	}
	if err == nil {
		return nil
	}

	// Avoid overwriting an unchanged item or a different writer's key.
	current, readErr := store.Get(name)
	missing := errors.Is(readErr, keychain.ErrNotFound)
	switch {
	case missing && !hadKey, readErr == nil && hadKey && bytes.Equal(current, previous):
		return err
	case !missing && (readErr != nil || !bytes.Equal(current, key)):
		return errors.Join(err, errors.New("could not verify the keychain item after the failed login"))
	case hadKey:
		if restoreErr := store.Set(name, previous); restoreErr != nil {
			return errors.Join(err, errors.New("could not restore the previous keychain item"))
		}
	default:
		if deleteErr := store.Delete(name); deleteErr != nil && !errors.Is(deleteErr, keychain.ErrNotFound) {
			return errors.Join(err, errors.New("could not remove the new keychain item after the failed login"))
		}
	}
	return err
}

// forgetKeychainItem removes a profile's key from the keychain. A missing
// item is fine; anything else is reported but does not stop the command.
func (a *app) forgetKeychainItem(name string) {
	err := a.keychain().Delete(name)
	if err != nil && !errors.Is(err, keychain.ErrNotFound) {
		a.notef("Warning: could not remove the keychain item for profile %q: %v", name, err)
	}
}

func newAuthStatusCmd(a *app) *cobra.Command {
	var validate bool
	cmd := &cobra.Command{
		Use:   "status",
		Short: "Show which credentials are in use",
		Long: `Show where credentials come from and which package is selected.

With --validate, playship also requests an access token and, when a package
is selected, confirms the account can read that app.`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			c, err := a.api(ctx)
			if err != nil {
				return err
			}
			pkg, _ := a.packageName()
			cfg, err := a.config()
			if err != nil {
				return err
			}
			status := map[string]any{
				"source":      a.source.Kind,
				"config_file": cfg.FilePath(),
			}
			setIf(status, "profile", a.source.Profile)
			setIf(status, "storage", a.source.Storage)
			setIf(status, "path", a.source.Path)
			setIf(status, "type", a.source.Type)
			setIf(status, "client_email", a.source.ClientEmail)
			setIf(status, "project_id", a.source.ProjectID)
			setIf(status, "package", pkg)
			if profile, _, err := a.activeProfile(); err == nil {
				setIf(status, "reports_bucket", profile.ReportsBucket)
			}
			policy, err := a.policy()
			if err != nil {
				return err
			}
			status["policy"] = string(policy)
			if validate {
				// A token from the environment is only a string until an API
				// call accepts it, so it needs an app to be checked against.
				static := a.source.Kind == "access-token-env"
				if static && pkg == "" {
					return usagef("an access token can only be validated against an app; pass --package")
				}
				if !static {
					if _, err := a.tokens.Token(); err != nil {
						return &authError{err: fmt.Errorf("could not obtain an access token: %w", err)}
					}
					status["token_valid"] = true
				}
				if pkg != "" {
					if err := c.CheckAppAccess(ctx, pkg); err != nil {
						return err
					}
					status["token_valid"] = true
					status["app_access"] = true
				}
			}
			return a.printValue(status, nil)
		},
	}
	cmd.Flags().BoolVar(&validate, "validate", false, "contact Google to confirm the credentials work")
	return cmd
}

func setIf(m map[string]any, key, value string) {
	if value != "" {
		m[key] = value
	}
}

func newAuthListCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List saved profiles",
		Args:  noArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			cfg, err := a.config()
			if err != nil {
				return err
			}
			profiles := make([]any, 0, len(cfg.Profiles))
			for _, name := range cfg.Names() {
				p := cfg.Profiles[name]
				entry := map[string]any{
					"name":    name,
					"default": name == cfg.DefaultProfile,
					"storage": profileStorage(p),
					"package": p.Package,
				}
				if p.Policy != "" {
					entry["policy"] = p.Policy
				}
				setIf(entry, "service_account", p.ServiceAccount)
				setIf(entry, "key_command", p.KeyCommand)
				setIf(entry, "reports_bucket", p.ReportsBucket)
				profiles = append(profiles, entry)
			}
			return a.printValue(map[string]any{"profiles": profiles}, func(obj play.Object) *output.TableData {
				t := &output.TableData{Headers: []string{"NAME", "DEFAULT", "PACKAGE", "STORAGE", "KEY"}}
				for _, p := range play.Objects(obj, "profiles") {
					def := ""
					if p["default"] == true {
						def = "*"
					}
					key := play.String(p, "service_account")
					if key == "" {
						key = play.String(p, "key_command")
					}
					t.Rows = append(t.Rows, []string{play.String(p, "name"), def, play.String(p, "package"), play.String(p, "storage"), key})
				}
				return t
			})
		},
	}
}

func newAuthUseCmd(a *app) *cobra.Command {
	var name string
	cmd := &cobra.Command{
		Use:   "use",
		Short: "Set the default profile",
		Args:  noArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			if name == "" {
				return usagef("--name is required")
			}
			if err := a.checkProfileTarget(name); err != nil {
				return err
			}
			cfg, err := a.config()
			if err != nil {
				return err
			}
			if _, ok := cfg.Profiles[name]; !ok {
				return usagef("profile %q not found; run `playship auth list`", name)
			}
			cfg.DefaultProfile = name
			if err := cfg.Save(); err != nil {
				return err
			}
			return a.printValue(map[string]any{"default_profile": name}, nil)
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "profile to make the default")
	return cmd
}

func newAuthLogoutCmd(a *app) *cobra.Command {
	var name string
	var all bool
	cmd := &cobra.Command{
		Use:   "logout",
		Short: "Remove a saved profile",
		Long: `Remove the default profile or choose another with --name. An explicit
--profile must match the profile being removed. Use --all on its own
to remove every profile.

Keys stored in the keychain are removed after saving the profile changes.
Key files are never deleted.`,
		Args: noArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			cfg, err := a.config()
			if err != nil {
				return err
			}
			var removed []string
			switch {
			case all && (name != "" || a.profile != ""):
				return usagef("--all cannot be combined with --name or --profile")
			case all:
				removed = cfg.Names()
			default:
				if name == "" {
					name = cfg.DefaultProfile
				}
				if err := a.checkProfileTarget(name); err != nil {
					return err
				}
				if _, ok := cfg.Profiles[name]; !ok {
					return usagef("no profile to remove; run `playship auth list`")
				}
				removed = []string{name}
			}
			var keychainItems []string
			for _, n := range removed {
				if cfg.Profiles[n].Keychain {
					keychainItems = append(keychainItems, n)
				}
				cfg.Remove(n)
			}
			if err := cfg.Save(); err != nil {
				return err
			}
			for _, n := range keychainItems {
				a.forgetKeychainItem(n)
			}
			return a.printValue(map[string]any{"removed": removed}, nil)
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "profile to remove (default: the default profile)")
	cmd.Flags().BoolVar(&all, "all", false, "remove every profile")
	return cmd
}
