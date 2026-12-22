package cli

import (
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"runtime"
	"strings"

	"github.com/spf13/cobra"

	"github.com/dtkachuk28/playship/internal/play"
)

func newAPICmd(a *app) *cobra.Command {
	var queries []string
	var body, bodyFile string
	var confirm bool
	cmd := &cobra.Command{
		Use:   "api <method> <path>",
		Short: "Call any Play Developer API method directly",
		Long: `Send an authenticated request to any Google Play Developer API method,
for endpoints playship has no dedicated command for yet.

The path is relative to /androidpublisher/v3/. The placeholder {package}
is replaced with the selected package name. Requests other than GET
require --confirm, except those that change nothing on Google Play:
opening, validating and deleting an edit, as "playship edits" does without
--confirm.

A path that starts with v1beta1/ goes to the Google Play Developer
Reporting API (Android vitals) instead. Its metric queries are POSTs that
only read, so they need no --confirm; neither does the regional price
calculation, pricing:convertRegionPrices.

API references:
  https://developers.google.com/android-publisher/api-ref/rest
  https://developers.google.com/play/developer/reporting/reference/rest`,
		Example: `  playship api GET applications/{package}/subscriptions
  playship api GET applications/{package}/reviews --query maxResults=5
  playship api POST applications/{package}/edits
  playship api PUT applications/{package}/edits/EDIT_ID/tracks/beta --body-file track.json --confirm
  playship api GET v1beta1/apps/{package}/crashRateMetricSet`,
		Args: func(_ *cobra.Command, args []string) error {
			if len(args) != 2 {
				return usagef("expected a method and a path, e.g. `playship api GET applications/{package}/reviews`")
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			method := strings.ToUpper(args[0])
			switch method {
			case http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
			default:
				return usagef("unsupported method %q (want GET, POST, PUT, PATCH or DELETE)", args[0])
			}
			if body != "" && bodyFile != "" {
				return usagef("pass either --body or --body-file, not both")
			}

			path := args[1]
			if strings.Contains(path, "?") {
				return usagef("put query parameters in --query key=value, not in the path")
			}
			// Everything after a # would be cut off before sending.
			if strings.Contains(path, "#") {
				return usagef("the path cannot contain #; write it as %%23 if it is part of a name")
			}
			if strings.Contains(path, "{package}") || strings.Contains(path, "{packageName}") {
				pkg, err := a.packageName()
				if err != nil {
					return err
				}
				path = strings.NewReplacer("{package}", url.PathEscape(pkg), "{packageName}", url.PathEscape(pkg)).Replace(path)
			}
			// The Reporting API is a separate service with its own root.
			reporting := strings.HasPrefix(strings.TrimPrefix(path, "/"), strings.TrimPrefix(play.ReportingPrefix, "/")+"/")
			switch {
			case reporting:
				path = "/" + strings.TrimPrefix(path, "/")
			case !strings.HasPrefix(path, play.APIPrefix+"/"):
				path = play.APIPrefix + "/" + strings.TrimPrefix(path, "/")
			}
			if !confirm && !play.ChangesNothing(method, path) {
				return usagef("%s requests can change your app on Google Play; pass --confirm to send", method)
			}

			query := url.Values{}
			for _, q := range queries {
				k, v, ok := strings.Cut(q, "=")
				if !ok || k == "" {
					return usagef("invalid --query %q: want key=value", q)
				}
				query.Add(k, v)
			}

			var payload any
			switch {
			case bodyFile != "":
				data, err := os.ReadFile(bodyFile)
				if err != nil {
					return usagef("cannot read --body-file: %v", err)
				}
				payload = data
			case body != "":
				payload = []byte(body)
			}
			if data, ok := payload.([]byte); ok && !json.Valid(data) {
				return usagef("request body is not valid JSON")
			}

			connect := a.api
			if reporting {
				connect = a.reportingAPI
			}
			c, err := connect(cmd.Context())
			if err != nil {
				return err
			}
			raw, err := c.Do(cmd.Context(), method, path, query, payload)
			if err != nil {
				return err
			}
			return a.print(raw, nil)
		},
	}
	fl := cmd.Flags()
	fl.StringArrayVar(&queries, "query", nil, "query parameter as key=value (repeatable)")
	fl.StringVar(&body, "body", "", "JSON request body")
	fl.StringVar(&bodyFile, "body-file", "", "read the JSON request body from a file")
	fl.BoolVar(&confirm, "confirm", false, "send a request that can change the app on Google Play")
	return cmd
}

func newVersionCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print version information",
		Args:  noArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			return a.printValue(map[string]any{
				"version": a.version,
				"go":      runtime.Version(),
				"os":      runtime.GOOS,
				"arch":    runtime.GOARCH,
			}, nil)
		},
	}
}
