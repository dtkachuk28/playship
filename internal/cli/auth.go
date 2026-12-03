package cli

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/dtkachuk28/Google-Play-Console-CLI/internal/auth"
	"github.com/dtkachuk28/Google-Play-Console-CLI/internal/config"
	"github.com/dtkachuk28/Google-Play-Console-CLI/internal/output"
	"github.com/dtkachuk28/Google-Play-Console-CLI/internal/play"
)

func newAuthCmd(a *app) *cobra.Command {
	cmd := group("auth", "Manage credentials and profiles",
		`Manage the credentials playship uses to call the Google Play Developer API.

Credentials are resolved in this order:
  1. --service-account flag
  2. PLAYSHIP_ACCESS_TOKEN          an OAuth access token
  3. PLAYSHIP_SERVICE_ACCOUNT_JSON  key file content (raw JSON or base64)
  4. PLAYSHIP_SERVICE_ACCOUNT       key file path
  5. the active profile (saved with "playship auth login")
  6. Application Default Credentials (GOOGLE_APPLICATION_CREDENTIALS,
     gcloud, workload identity federation)

Profiles store the path to a key file, never the key itself.`)
	cmd.AddCommand(newAuthLoginCmd(a), newAuthStatusCmd(a), newAuthListCmd(a), newAuthUseCmd(a), newAuthLogoutCmd(a))
	return cmd
}

func newAuthLoginCmd(a *app) *cobra.Command {
	var name string
	var skipValidation bool
	cmd := &cobra.Command{
		Use:   "login",
		Short: "Save a service account key file as a profile",
		Long: `Save the path of a service account key file as a named profile.

The key file stays where it is; only its path is recorded. The saved
profile becomes the default. Unless
--skip-validation is passed, playship requests an access token to confirm
the key works, and when --package is given it also confirms the account can
read that app.`,
		Example: `  playship auth login --service-account ~/keys/play.json --package com.example.app
  playship auth login --name client-a --service-account ./client-a.json`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if a.serviceAccount == "" {
				return usagef("--service-account is required")
			}
			path, err := filepath.Abs(a.serviceAccount)
			if err != nil {
				return err
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return usagef("cannot read key file: %v", err)
			}
			src, err := auth.Inspect(data)
			if err != nil {
				return usagef("%s: %v", path, err)
			}
			if !skipValidation {
				if err := a.validate(cmd.Context(), path, a.pkg); err != nil {
					return err
				}
			}
			cfg, err := a.config()
			if err != nil {
				return err
			}
			cfg.Set(name, config.Profile{ServiceAccount: path, Package: a.pkg})
			cfg.DefaultProfile = name
			if err := cfg.Save(); err != nil {
				return err
			}
			a.notef("Saved profile %q to %s", name, cfg.FilePath())
			return a.printValue(map[string]any{
				"profile":         name,
				"service_account": path,
				"client_email":    src.ClientEmail,
				"package":         a.pkg,
				"validated":       !skipValidation,
			}, nil)
		},
	}
	cmd.Flags().StringVar(&name, "name", config.DefaultProfileName, "profile name")
	cmd.Flags().BoolVar(&skipValidation, "skip-validation", false, "save the profile without contacting Google")
	return cmd
}

// validate confirms a key file can obtain a token and, when pkg is set, that
// the account can read the app. The check uses tracks.releases.list, which
// does not open an edit and so cannot disturb work in progress.
func (a *app) validate(ctx context.Context, keyPath, pkg string) error {
	a.serviceAccount = keyPath
	a.client = nil
	c, err := a.api(ctx)
	if err != nil {
		return err
	}
	if _, err := a.tokens.Token(); err != nil {
		return &authError{err: fmt.Errorf("could not obtain an access token: %w", err)}
	}
	if pkg == "" {
		return nil
	}
	_, err = c.Do(ctx, http.MethodGet, play.AppPath(pkg, "tracks", "production", "releases"), nil, nil)
	return err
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
			setIf(status, "path", a.source.Path)
			setIf(status, "type", a.source.Type)
			setIf(status, "client_email", a.source.ClientEmail)
			setIf(status, "project_id", a.source.ProjectID)
			setIf(status, "package", pkg)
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
					if _, err := c.Do(ctx, http.MethodGet, play.AppPath(pkg, "tracks", "production", "releases"), nil, nil); err != nil {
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
				profiles = append(profiles, map[string]any{
					"name":            name,
					"default":         name == cfg.DefaultProfile,
					"service_account": p.ServiceAccount,
					"package":         p.Package,
				})
			}
			return a.printValue(map[string]any{"profiles": profiles}, func(obj play.Object) *output.TableData {
				t := &output.TableData{Headers: []string{"NAME", "DEFAULT", "PACKAGE", "SERVICE ACCOUNT"}}
				for _, p := range play.Objects(obj, "profiles") {
					def := ""
					if p["default"] == true {
						def = "*"
					}
					t.Rows = append(t.Rows, []string{play.String(p, "name"), def, play.String(p, "package"), play.String(p, "service_account")})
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
		Long:  "Remove a saved profile. The key file itself is not deleted.",
		Args:  noArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			cfg, err := a.config()
			if err != nil {
				return err
			}
			var removed []string
			switch {
			case all:
				removed = cfg.Names()
				for _, n := range removed {
					cfg.Remove(n)
				}
			default:
				if name == "" {
					name = cfg.DefaultProfile
				}
				if name == "" || !cfg.Remove(name) {
					return usagef("no profile to remove; run `playship auth list`")
				}
				removed = []string{name}
			}
			if err := cfg.Save(); err != nil {
				return err
			}
			return a.printValue(map[string]any{"removed": removed}, nil)
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "profile to remove (default: the default profile)")
	cmd.Flags().BoolVar(&all, "all", false, "remove every profile")
	return cmd
}
