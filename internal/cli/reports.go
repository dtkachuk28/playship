package cli

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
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
	path := play.BucketObjectsPath(bucket)
	raw, err := c.Do(cmd.Context(), http.MethodGet, path, query, nil)
	if err != nil || !all {
		return raw, err
	}
	items := []json.RawMessage{}
	for {
		var page struct {
			Items         []json.RawMessage `json:"items"`
			NextPageToken string            `json:"nextPageToken"`
		}
		if err := json.Unmarshal(nonEmpty(raw), &page); err != nil {
			return nil, fmt.Errorf("decode API response: %w", err)
		}
		items = append(items, page.Items...)
		if page.NextPageToken == "" {
			break
		}
		query.Set("pageToken", page.NextPageToken)
		if raw, err = c.Do(cmd.Context(), http.MethodGet, path, query, nil); err != nil {
			return nil, err
		}
	}
	return json.Marshal(map[string]any{"items": items})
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
	if name == "." || name == "/" || name == ".." || strings.ContainsAny(name, `\`+"\x00") {
		return "", fmt.Errorf("object %q has no usable file name", object)
	}
	return name, nil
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

Play Console's CSV reports are encoded as UTF-16, which many tools do not
read. --utf8 converts them to UTF-8 on the way; other files, such as the
zipped sales and earnings reports, are saved as they are.`,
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
			type saved struct {
				Object    string `json:"object"`
				Path      string `json:"path"`
				Bytes     int    `json:"bytes"`
				Converted bool   `json:"convertedToUtf8,omitempty"`
			}
			files := []saved{}
			for i, object := range objects {
				a.notef("Downloading %s...", object)
				data, err := c.Do(cmd.Context(), http.MethodGet, play.BucketObjectPath(bucket, object), url.Values{"alt": {"media"}}, nil)
				if err != nil {
					return err
				}
				content, converted := []byte(data), false
				if utf8 {
					content, converted = play.DecodeUTF16(content)
				}
				target := filepath.Join(dir, names[i])
				if err := writePrivateFile(root, names[i], content); err != nil {
					return fmt.Errorf("save %s: %w", target, err)
				}
				files = append(files, saved{Object: object, Path: target, Bytes: len(content), Converted: converted})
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

// writePrivateFile replaces name below root with data, readable by the owner
// only. It writes a new file and renames it into place, so an existing file
// keeps none of its old permissions, a symbolic link in its place is
// replaced rather than followed, and an interrupted download leaves the old
// file whole.
func writePrivateFile(root *os.Root, name string, data []byte) error {
	var suffix [8]byte
	if _, err := rand.Read(suffix[:]); err != nil {
		return err
	}
	tmp := "." + name + "." + hex.EncodeToString(suffix[:]) + ".tmp"
	f, err := root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = root.Rename(tmp, name)
	}
	if err != nil {
		_ = root.Remove(tmp)
	}
	return err
}
