package cli

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/dtkachuk28/playship/internal/output"
	"github.com/dtkachuk28/playship/internal/play"
)

// EnvReportsBucket names the Cloud Storage bucket with the developer
// account's reports.
const EnvReportsBucket = "PLAYSHIP_REPORTS_BUCKET"

func reportTypeList() string {
	var b strings.Builder
	for _, t := range play.ReportTypes {
		fmt.Fprintf(&b, "  %-20s %s\n", t.Name, t.Desc)
	}
	return strings.TrimRight(b.String(), "\n")
}

func newReportsCmd(a *app) *cobra.Command {
	cmd := group("reports", "List and download Play Console's bulk reports",
		`List and download the monthly reports Play Console exports: installs,
ratings, crashes, reviews, subscriptions, sales, earnings and others.

The reports are files in a private Google Cloud Storage bucket that belongs
to your developer account. Find its name in Play Console: open Download
reports, pick any report, and click "Copy Cloud Storage URI". It looks like
gs://pubsite_prod_rev_01234567890987654321. Save it in your profile once:

  playship auth update --reports-bucket gs://pubsite_prod_rev_01234567890987654321

or pass the name or the whole URI with --bucket, or set `+EnvReportsBucket+`.
--bucket wins over the variable, and the variable over the profile.

Access follows Play Console's permissions: the account needs "View app
information and download bulk reports", and "View financial data" for
sales, earnings and subscription reports. A permission granted just now
does not reach the bucket at once: when tested, the bucket still refused
the account on the day of the grant and could be read two days later.
Google adds each day's data three to seven days later, into one file per
month.

Report types:
`+reportTypeList())
	cmd.AddCommand(newReportsListCmd(a), newReportsDownloadCmd(a))
	return cmd
}

// reportFlags select reports: a bucket, and a type and month or a prefix.
type reportFlags struct {
	bucket, kind, month, prefix string
	allApps                     bool
}

func (f *reportFlags) register(cmd *cobra.Command) {
	fl := cmd.Flags()
	fl.StringVar(&f.bucket, "bucket", "", "reports bucket, as a name or a gs:// URI (env "+EnvReportsBucket+"; default: the profile's)")
	fl.StringVar(&f.kind, "type", "", "report type, e.g. installs, ratings, reviews, earnings (see playship reports --help)")
	fl.StringVar(&f.month, "month", "", "only reports for this month, YYYY-MM")
	fl.StringVar(&f.prefix, "prefix", "", "only objects whose name starts with this, instead of --type")
	fl.BoolVar(&f.allApps, "all-apps", false, "with --type, reports of every app in the account, not only the selected package")
}

// resolve returns the bucket and the query that lists the selection.
func (f *reportFlags) resolve(a *app) (string, url.Values, error) {
	bucket := f.bucket
	if bucket == "" {
		bucket = os.Getenv(EnvReportsBucket)
	}
	if bucket == "" {
		profile, _, err := a.activeProfile()
		if err != nil {
			return "", nil, err
		}
		bucket = profile.ReportsBucket
	}
	if bucket == "" {
		return "", nil, usagef("no reports bucket: save it with `playship auth update --reports-bucket <bucket>`, pass --bucket, or set %s. To find it, open Download reports in Play Console and click \"Copy Cloud Storage URI\"", EnvReportsBucket)
	}
	bucket, err := play.ReportsBucket(bucket)
	if err != nil {
		return "", nil, usagef("--bucket: %v", err)
	}
	switch {
	case f.kind != "" && f.prefix != "":
		return "", nil, usagef("pass either --type or --prefix, not both")
	case f.kind == "" && (f.month != "" || f.allApps):
		return "", nil, usagef("--month and --all-apps need --type")
	case f.kind == "":
		query := url.Values{}
		if f.prefix != "" {
			query.Set("prefix", f.prefix)
		}
		return bucket, query, nil
	}
	kind, ok := play.FindReportType(strings.ToLower(f.kind))
	if !ok {
		names := make([]string, len(play.ReportTypes))
		for i, t := range play.ReportTypes {
			names[i] = t.Name
		}
		return "", nil, usagef("unknown --type %q; report types: %s", f.kind, strings.Join(names, ", "))
	}
	pkg := ""
	if kind.PerApp && !f.allApps {
		if pkg, err = a.packageName(); err != nil {
			return "", nil, err
		}
	}
	query, err := play.ReportSelection(kind, pkg, f.month)
	if err != nil {
		return "", nil, usagef("--month: %v", err)
	}
	return bucket, query, nil
}

// listObjects fetches one page of a bucket listing, or every page.
func listObjects(cmd *cobra.Command, c *play.Client, bucket string, query url.Values, all bool) (json.RawMessage, error) {
	return getList(cmd.Context(), c, play.BucketObjectsPath(bucket), query, "items", "pageToken", all)
}

func newReportsListCmd(a *app) *cobra.Command {
	var f reportFlags
	var maxResults int
	var pageToken string
	var paginate bool
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List the report files in the bucket",
		Long: `List report files. --type selects one kind of report, for the selected
package unless it is an account-wide report or --all-apps is given, and
--month one month of it. With neither --type nor --prefix, everything in
the bucket is listed.`,
		Example: `  playship reports list --type installs --month 2026-11
  playship reports list --type earnings --paginate
  playship reports list --prefix stats/ --max-results 50`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if cmd.Flags().Changed("max-results") && maxResults < 1 {
				return usagef("--max-results must be at least 1")
			}
			if paginate && pageToken != "" {
				return usagef("--paginate starts from the first page, so it cannot be combined with --page-token")
			}
			bucket, query, err := f.resolve(a)
			if err != nil {
				return err
			}
			if maxResults > 0 {
				query.Set("maxResults", strconv.Itoa(maxResults))
			}
			if pageToken != "" {
				query.Set("pageToken", pageToken)
			}
			c, err := a.storageAPI(cmd.Context())
			if err != nil {
				return err
			}
			raw, err := listObjects(cmd, c, bucket, query, paginate)
			if err != nil {
				return err
			}
			return a.print(raw, reportsFilesTable)
		},
	}
	f.register(cmd)
	cmd.Flags().IntVar(&maxResults, "max-results", 0, "files per page (API default: 1000)")
	cmd.Flags().StringVar(&pageToken, "page-token", "", "page token from a previous response's nextPageToken")
	cmd.Flags().BoolVar(&paginate, "paginate", false, "fetch all pages and merge them")
	return cmd
}

func reportsFilesTable(obj play.Object) *output.TableData {
	t := &output.TableData{Headers: []string{"NAME", "SIZE", "UPDATED"}}
	for _, o := range play.Objects(obj, "items") {
		t.Rows = append(t.Rows, []string{play.String(o, "name"), play.String(o, "size"), play.String(o, "updated")})
	}
	return t
}

// localReportName turns an object's name into a file name inside the
// download directory. Names come from the bucket, so nothing but the last
// path element is used.
func localReportName(object string) (string, error) {
	name := path.Base(object)
	if name == "." || !filepath.IsLocal(name) || strings.ContainsAny(name, `\`+"\x00") {
		return "", fmt.Errorf("object %q has no usable file name", object)
	}
	return name, nil
}

// A case-insensitive or Unicode-normalizing volume may give distinct
// object names the same destination. Test the names in a private, empty
// directory on that volume before downloading or replacing any report.
func checkReportAliases(root *os.Root, names []string) error {
	if len(names) < 2 {
		return nil
	}
	probe := ".playship-names-" + rand.Text()
	if err := root.Mkdir(probe, 0o700); err != nil {
		return err
	}
	defer root.RemoveAll(probe)
	for _, name := range names {
		if err := root.Mkdir(filepath.Join(probe, name), 0o700); err != nil {
			if os.IsExist(err) {
				return fmt.Errorf("%q conflicts with another report name on this filesystem, download them separately", name)
			}
			return fmt.Errorf("check report name %q: %w", name, err)
		}
	}
	return nil
}

func newReportsDownloadCmd(a *app) *cobra.Command {
	var f reportFlags
	var objects []string
	var dir string
	var utf8 bool
	cmd := &cobra.Command{
		Use:   "download",
		Short: "Download report files",
		Long: `Download report files into a directory, each under its own file name.
Choose them with --type and --month, as for ` + "`playship reports list`" + `, or name
them with --object.

The files hold private data, such as sales and earnings, so each is saved
readable by you only, and a --dir that does not exist yet is created the
same way.

If two objects would have the same file name on the destination
filesystem, the command stops before downloading either one.
Downloads stream to private temporary files. Each report replaces its
destination only after a complete download and any requested conversion.
--utf8 converts UTF-16 CSV reports to UTF-8 and leaves other files, such
as zipped reports, unchanged. During conversion, allow disk space for
both the original and converted versions of one report.`,
		Example: `  playship reports download --type installs --month 2026-11 --dir reports --utf8
  playship reports download --object earnings/earnings_202611_1234567890-1.zip`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			objects = cleanList(objects)
			if len(objects) > 0 && (f.kind != "" || f.prefix != "" || f.month != "" || f.allApps) {
				return usagef("pass either --object or a selection with --type, --month or --prefix, not both")
			}
			if len(objects) == 0 && f.kind == "" && f.prefix == "" {
				return usagef("say what to download: --type (with --month), --prefix or --object")
			}
			bucket, query, err := f.resolve(a)
			if err != nil {
				return err
			}
			c, err := a.storageAPI(cmd.Context())
			if err != nil {
				return err
			}
			if len(objects) == 0 {
				raw, err := listObjects(cmd, c, bucket, query, true)
				if err != nil {
					return err
				}
				var list struct {
					Items []struct {
						Name string `json:"name"`
					} `json:"items"`
				}
				if err := json.Unmarshal(raw, &list); err != nil {
					return fmt.Errorf("decode API response: %w", err)
				}
				for _, item := range list.Items {
					// A name ending in a slash is a folder placeholder.
					if item.Name != "" && !strings.HasSuffix(item.Name, "/") {
						objects = append(objects, item.Name)
					}
				}
				if len(objects) == 0 {
					return fmt.Errorf("no report files match; `playship reports list` with the same flags shows what is there")
				}
			}
			// Check every name before writing anything.
			names := make([]string, len(objects))
			seen := map[string]string{}
			for i, object := range objects {
				name, err := localReportName(object)
				if err != nil {
					return err
				}
				if other, dup := seen[name]; dup {
					return fmt.Errorf("%s and %s would both be saved as %s; download them separately", other, object, name)
				}
				seen[name], names[i] = object, name
			}
			// Reports hold private data such as sales and earnings, so a
			// directory made here and every file written are for the owner
			// only. An existing directory is left as it is.
			if err := os.MkdirAll(dir, 0o700); err != nil {
				return err
			}
			root, err := os.OpenRoot(dir)
			if err != nil {
				return err
			}
			defer root.Close()
			if err := checkReportAliases(root, names); err != nil {
				return err
			}
			type saved struct {
				Object    string `json:"object"`
				Path      string `json:"path"`
				Bytes     int64  `json:"bytes"`
				Converted bool   `json:"convertedToUtf8,omitempty"`
			}
			files := []saved{}
			for i, object := range objects {
				a.notef("Downloading %s...", object)
				target := filepath.Join(dir, names[i])
				n, converted, err := downloadReport(cmd.Context(), c, play.BucketObjectPath(bucket, object), root, names[i], utf8)
				if err != nil {
					return fmt.Errorf("save %s: %w", target, err)
				}
				files = append(files, saved{Object: object, Path: target, Bytes: n, Converted: converted})
			}
			return a.printValue(map[string]any{"bucket": bucket, "files": files}, func(obj play.Object) *output.TableData {
				t := &output.TableData{Headers: []string{"FILE", "BYTES", "UTF-8"}}
				for _, file := range play.Objects(obj, "files") {
					converted := ""
					if v, _ := file["convertedToUtf8"].(bool); v {
						converted = "converted"
					}
					t.Rows = append(t.Rows, []string{play.String(file, "path"), output.Cell(file["bytes"]), converted})
				}
				return t
			})
		},
	}
	f.register(cmd)
	cmd.Flags().StringSliceVar(&objects, "object", nil, "object to download, by its full name in the bucket (repeatable)")
	cmd.Flags().StringVar(&dir, "dir", ".", "directory to save into")
	cmd.Flags().BoolVar(&utf8, "utf8", false, "convert UTF-16 CSV reports to UTF-8")
	return cmd
}

// Keep the original available until we know whether the whole file is
// UTF-16. This also handles downloads without a Content-Length.
func downloadReport(ctx context.Context, c *play.Client, path string, root *os.Root, name string, utf8 bool) (int64, bool, error) {
	raw, err := newPrivateFile(root)
	if err != nil {
		return 0, false, err
	}
	defer raw.discard()
	n, err := c.Download(ctx, path, raw)
	if err != nil {
		return 0, false, err
	}
	if utf8 {
		out, err := newPrivateFile(root)
		if err != nil {
			return 0, false, err
		}
		defer out.discard()
		written, converted, err := play.DecodeUTF16(ctx, raw, n, out)
		if err != nil {
			return 0, false, err
		}
		if converted {
			return written, true, out.install(name)
		}
	}
	return n, false, raw.install(name)
}
