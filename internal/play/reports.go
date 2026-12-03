package play

import (
	"encoding/binary"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"unicode/utf16"
)

// Play Console's bulk reports (installs, ratings, reviews, earnings and
// others) are monthly files in a private Cloud Storage bucket that belongs
// to the developer account. They are read with the Cloud Storage JSON API:
// https://cloud.google.com/storage/docs/json_api
//
// The bucket, the folders and the file names are described in "Download
// and export monthly reports":
// https://support.google.com/googleplay/android-developer/answer/6135870
const (
	// DefaultStorageBaseURL is the Cloud Storage API root.
	DefaultStorageBaseURL = "https://storage.googleapis.com"
	// StoragePrefix is the Cloud Storage API's versioned service path.
	StoragePrefix = "/storage/v1"
)

var reportsBucket = regexp.MustCompile(`^pubsite_prod(_rev)?_[0-9]+$`)

// ReportsBucket reads a reports bucket given as its name or as the Cloud
// Storage URI that Play Console copies, gs://pubsite_prod_rev_0123/...
func ReportsBucket(s string) (string, error) {
	name := strings.TrimPrefix(strings.TrimSpace(s), "gs://")
	name, _, _ = strings.Cut(name, "/")
	if !reportsBucket.MatchString(name) {
		return "", fmt.Errorf("%q is not a reports bucket; it looks like pubsite_prod_rev_01234567890987654321", s)
	}
	return name, nil
}

// BucketObjectsPath lists a bucket's objects.
func BucketObjectsPath(bucket string) string {
	return StoragePrefix + "/b/" + url.PathEscape(bucket) + "/o"
}

// BucketObjectPath names one object. The object's name, slashes included,
// is a single path segment.
func BucketObjectPath(bucket, object string) string {
	return BucketObjectsPath(bucket) + "/" + url.PathEscape(object)
}

// ReportType is one kind of report in the bucket.
type ReportType struct {
	Name string
	// Dir is the folder, with a trailing slash.
	Dir string
	// File starts every file name in the folder.
	File string
	// PerApp says the package name follows File, so one app's reports can
	// be selected.
	PerApp bool
	Desc   string
}

// ReportTypes are the reports Google documents, with their folders.
var ReportTypes = []ReportType{
	{Name: "installs", Dir: "stats/installs/", File: "installs_", PerApp: true, Desc: "installs and uninstalls, by app version, carrier, country, device, language and Android version"},
	{Name: "ratings", Dir: "stats/ratings/", File: "ratings_", PerApp: true, Desc: "ratings, by the same dimensions"},
	{Name: "crashes", Dir: "stats/crashes/", File: "crashes_", PerApp: true, Desc: "crashes and ANRs, by app version, device and Android version"},
	{Name: "store-performance", Dir: "stats/store_performance/", File: "store_performance_", PerApp: true, Desc: "store listing visitors and acquisitions, by country and traffic source"},
	{Name: "reviews", Dir: "reviews/", File: "reviews_", PerApp: true, Desc: "every review, with its text and rating"},
	{Name: "subscriptions", Dir: "financial-stats/subscriptions/", File: "subscriptions_", PerApp: true, Desc: "subscription counts per product, by country and device"},
	{Name: "cancellations", Dir: "subscriptions/cancellations/", File: "freeform_", PerApp: true, Desc: "what subscribers wrote when they cancelled"},
	{Name: "retained-installers", Dir: "acquisition/retained_installers/", File: "retained_installers_", PerApp: true, Desc: "installers who kept the app, by channel and country"},
	{Name: "buyers", Dir: "acquisition/buyers_7d/", File: "buyers_7d_", PerApp: true, Desc: "installers who bought within seven days, by channel and country"},
	{Name: "sales", Dir: "sales/", File: "salesreport_", Desc: "estimated sales, for the whole account"},
	{Name: "earnings", Dir: "earnings/", File: "earnings_", Desc: "earnings, for the whole account"},
	{Name: "invoices", Dir: "invoice_billing_reports/", File: "invoice_billing_report_", Desc: "invoice billing, for the whole account"},
	{Name: "play-balance-krw", Dir: "play_balance_krw/", File: "play_balance_krw_", Desc: "Play balance funded in Korean won, for the whole account"},
}

// FindReportType looks a report type up by name.
func FindReportType(name string) (ReportType, bool) {
	for _, t := range ReportTypes {
		if t.Name == name {
			return t, true
		}
	}
	return ReportType{}, false
}

var reportMonth = regexp.MustCompile(`^(20[0-9]{2})-(0[1-9]|1[0-2])$`)

// ReportSelection turns a report type, an app and a month into the query
// that lists the matching files: a prefix, and when a month is given a
// glob, because the month's place in the file name differs between
// reports. pkg is ignored for account-wide reports and may be empty to
// select every app. month is YYYY-MM or empty.
func ReportSelection(t ReportType, pkg, month string) (url.Values, error) {
	prefix := t.Dir + t.File
	if t.PerApp && pkg != "" {
		prefix += pkg + "_"
	}
	query := url.Values{"prefix": {prefix}}
	if month == "" {
		return query, nil
	}
	m := reportMonth.FindStringSubmatch(month)
	if m == nil {
		return nil, fmt.Errorf("%q is not a month; want YYYY-MM", month)
	}
	query.Set("matchGlob", prefix+"*"+m[1]+m[2]+"*")
	return query, nil
}

// DecodeUTF16 converts text that starts with a UTF-16 byte order mark to
// UTF-8, as Play Console's CSV reports do. Anything else is returned as it
// is, with ok false.
func DecodeUTF16(data []byte) (out []byte, ok bool) {
	if len(data) < 2 || len(data)%2 != 0 {
		return data, false
	}
	var order binary.ByteOrder
	switch {
	case data[0] == 0xFF && data[1] == 0xFE:
		order = binary.LittleEndian
	case data[0] == 0xFE && data[1] == 0xFF:
		order = binary.BigEndian
	default:
		return data, false
	}
	units := make([]uint16, 0, len(data)/2-1)
	for i := 2; i < len(data); i += 2 {
		units = append(units, order.Uint16(data[i:]))
	}
	return []byte(string(utf16.Decode(units))), true
}
