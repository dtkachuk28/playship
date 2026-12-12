package cli

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/spf13/cobra"

	"github.com/dtkachuk28/playship/internal/output"
	"github.com/dtkachuk28/playship/internal/play"
)

func newDoctorCmd(a *app) *cobra.Command {
	var offline, vitals bool
	cmd := &cobra.Command{
		Use:   "doctor",
		Short: "Check your configuration, credentials and access to the selected app",
		Long: `Check the active profile, policy and package, then obtain credentials and
read the app without opening an edit. Add --vitals to check the Reporting
API as well. These checks do not establish permission to publish.

With --offline, only check local configuration. This skips credentials,
including the keychain and any configured key command, and makes no requests.

The report goes to stdout even if a check fails. The exit code reflects
the first failure. The report includes the profile and package names,
but omits key paths, account emails and raw error messages. This command
suppresses HTTP debug traces even when --debug is set.`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if offline && vitals {
				return usagef("--offline and --vitals cannot be used together")
			}
			r := a.diagnose(cmd.Context(), offline, vitals)
			if err := a.printValue(r, r.table); err != nil {
				return err
			}
			return r.failure
		},
	}
	cmd.Flags().BoolVar(&offline, "offline", false, "check local configuration without accessing credentials or the network")
	cmd.Flags().BoolVar(&vitals, "vitals", false, "also check read access to Android vitals")
	return cmd
}

type doctorCheck struct {
	Name   string `json:"name"`
	Status string `json:"status"`
	Detail string `json:"detail"`
}

type doctorReport struct {
	OK      bool          `json:"ok"`
	Checks  []doctorCheck `json:"checks"`
	failure error
}

// Credential helpers, OAuth servers and proxies may echo private data in
// errors. Keep only the exit code and our own explanation, even on stderr.
type doctorFailure struct {
	code int
	msg  string
}

func (e *doctorFailure) Error() string { return e.msg }

func (r *doctorReport) add(name, status, detail string) {
	r.Checks = append(r.Checks, doctorCheck{Name: name, Status: status, Detail: detail})
}

func (r *doctorReport) fail(name, detail string, code int) {
	r.add(name, "failed", detail)
	r.OK = false
	if r.failure == nil {
		r.failure = &doctorFailure{code: code, msg: name + ": " + detail}
	}
}

func (r doctorReport) table(_ play.Object) *output.TableData {
	t := &output.TableData{Headers: []string{"CHECK", "STATUS", "DETAIL"}}
	for _, c := range r.Checks {
		t.Rows = append(t.Rows, []string{c.Name, c.Status, c.Detail})
	}
	return t
}

func (a *app) diagnose(ctx context.Context, offline, vitals bool) doctorReport {
	r := doctorReport{OK: true}
	_, profile, err := a.activeProfile()
	if err != nil {
		detail := "Check PLAYSHIP_CONFIG, file permissions and the config file's JSON."
		if exitCode(err) == ExitUsage {
			detail = "Profile not found. Run playship auth list and check the selected profile."
		}
		r.fail("profile", detail, exitCode(err))
		return r
	}
	if profile == "" {
		profile = "none selected"
	}
	r.add("profile", "ok", profile)

	if policy, err := a.policy(); err != nil {
		r.fail("policy", "Check PLAYSHIP_POLICY and the policy saved in your profile.", exitCode(err))
	} else {
		r.add("policy", "ok", string(policy))
	}
	pkg, err := a.packageName()
	if err != nil || strings.TrimSpace(pkg) == "" {
		r.fail("package", "Pass --package or set PLAYSHIP_PACKAGE to the application ID.", ExitUsage)
	} else {
		r.add("package", "ok", pkg)
	}
	if !r.OK {
		return r
	}
	if offline {
		r.add("credentials", "skipped", "Offline")
		r.add("publisher", "skipped", "Offline")
		return r
	}

	c, err := a.api(ctx)
	if err != nil {
		r.fail("credentials", "Check the key source or run playship auth login --service-account FILE.", exitCode(err))
		return r
	}
	if _, err := a.tokens.Token(); err != nil {
		r.fail("credentials", "Could not obtain a token. Check the key, system clock and connection.", ExitAuth)
		return r
	}
	r.add("credentials", "ok", a.source.Kind)
	// Transport errors and proxy URLs may contain private information.
	// Keep raw HTTP traces out of both the CLI and MCP diagnostics.
	c.Debug = nil
	r.access("publisher", c.CheckAppAccess(ctx, pkg))

	// The APIs can be enabled separately. Check both even if the first
	// refuses access. No metric rows are needed to verify the second.
	if vitals {
		client, err := a.reportingAPI(ctx)
		if err == nil {
			client.Debug = nil
			err = client.CheckVitalsAccess(ctx, pkg)
		}
		r.access("vitals", err)
	}
	return r
}

func (r *doctorReport) access(name string, err error) {
	if err == nil {
		r.add(name, "ok", "Read access confirmed")
		return
	}
	var api *play.APIError
	if !errors.As(err, &api) {
		r.fail(name, "Could not read the API response. Check your connection and proxy settings.", exitCode(err))
		return
	}
	hint := "Check the package and API configuration."
	switch {
	case api.QuotaExceeded():
		hint = "Quota exceeded. Wait before retrying."
	case api.StatusCode == http.StatusUnauthorized:
		hint = "Credentials rejected. Check or refresh the token."
	case api.StatusCode == http.StatusForbidden && name == "vitals":
		hint = "Check the Play Developer Reporting API and app permissions."
	case api.StatusCode == http.StatusForbidden:
		hint = "Check the Android Developer API and app permissions in Play Console."
	case api.StatusCode == http.StatusNotFound:
		hint = "Check the package name and app access in Play Console."
	case api.StatusCode >= 500:
		hint = "Google Play returned a server error. Try again later."
	}
	r.fail(name, fmt.Sprintf("HTTP %d. %s", api.StatusCode, hint), exitCode(err))
}
