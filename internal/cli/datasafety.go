package cli

import (
	"bytes"
	"io"
	"net/http"
	"os"
	"unicode/utf8"

	"github.com/spf13/cobra"

	"github.com/dtkachuk28/playship/internal/play"
)

// maxDataSafetyCSV bounds the file read; the real form is a few hundred
// rows.
const maxDataSafetyCSV = 4 << 20

// The data safety form is the app's declaration of the data it collects
// and shares, shown on its store listing. The API writes it from the CSV
// file Play Console exports; there is no method to read it.
// https://developers.google.com/android-publisher/api-ref/rest/v3/applications/dataSafety
func newDataSafetyCmd(a *app) *cobra.Command {
	cmd := group("data-safety", "Update the data safety form",
		`Update the app's data safety form: what user data it collects and
shares, and how it handles it, as shown in the Data safety section of
its store listing.

The form is sent as the CSV file that the Data safety page in Play
Console exports ("Export to CSV"); its format is described at
https://support.google.com/googleplay/android-developer/answer/10787469.
Google Play has no method to read the form back, so keep the CSV in
version control.`)

	var (
		file    string
		confirm bool
	)
	update := &cobra.Command{
		Use:   "update",
		Short: "Replace the data safety form with a CSV file",
		Long: `Replace the app's data safety form with the answers in a CSV file
exported from Play Console and edited. The whole form is replaced at
once and there is no dry run, so this needs --confirm.`,
		Example: "  playship data-safety update --file data_safety.csv --confirm",
		Args:    noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			csv, err := readDataSafetyCSV(a, file)
			if err != nil {
				return err
			}
			if err := needConfirm(confirm, "replaces the data safety form"); err != nil {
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
			raw, err := c.Do(cmd.Context(), http.MethodPost, play.AppPath(pkg, "dataSafety"), nil, map[string]string{"safetyLabels": csv})
			if err != nil {
				return err
			}
			return a.print(nonEmpty(raw), nil)
		},
	}
	update.Flags().StringVar(&file, "file", "", "CSV file exported from Play Console, or - for standard input")
	update.Flags().BoolVar(&confirm, "confirm", false, "apply the change")
	cmd.AddCommand(update)
	return cmd
}

func readDataSafetyCSV(a *app, file string) (string, error) {
	if file == "" {
		return "", usagef("--file is required: the data safety CSV exported from Play Console")
	}
	var r io.Reader
	if file == "-" {
		r = a.In
	} else {
		f, err := os.Open(file)
		if err != nil {
			return "", usagef("cannot read --file: %v", err)
		}
		defer f.Close()
		r = f
	}
	data, err := io.ReadAll(io.LimitReader(r, maxDataSafetyCSV+1))
	if err != nil {
		return "", usagef("cannot read --file: %v", err)
	}
	if len(data) > maxDataSafetyCSV {
		return "", usagef("--file is larger than %d MiB; it is not a data safety CSV", maxDataSafetyCSV>>20)
	}
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	if len(bytes.TrimSpace(data)) == 0 {
		return "", usagef("--file is empty")
	}
	if !utf8.Valid(data) {
		return "", usagef("--file is not UTF-8 text; export it again from Play Console")
	}
	return string(data), nil
}
