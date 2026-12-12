package play

import (
	"context"
	"encoding/binary"
	"fmt"
	"io"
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

// DecodeUTF16 writes a UTF-16 report to dst in UTF-8, one block at a
// time. For an odd length or a missing byte order mark it writes nothing
// and returns false so the caller can keep the original file.
func DecodeUTF16(ctx context.Context, src io.ReaderAt, size int64, dst io.Writer) (int64, bool, error) {
	if size < 2 || size%2 != 0 {
		return 0, false, nil
	}
	var mark [2]byte
	if _, err := src.ReadAt(mark[:], 0); err != nil {
		return 0, false, err
	}
	var order binary.ByteOrder
	switch mark {
	case [2]byte{0xFF, 0xFE}:
		order = binary.LittleEndian
	case [2]byte{0xFE, 0xFF}:
		order = binary.BigEndian
	default:
		return 0, false, nil
	}
	buf := make([]byte, 32*1024)
	units := make([]uint16, len(buf)/2)
	var written int64
	for offset := int64(2); offset < size; {
		if err := ctx.Err(); err != nil {
			return written, false, err
		}
		block := buf[:min(int64(len(buf)), size-offset)]
		if _, err := src.ReadAt(block, offset); err != nil {
			return written, false, err
		}
		n := len(block) / 2
		for i := range n {
			units[i] = order.Uint16(block[i*2:])
		}
		// Re-read a trailing high surrogate with its possible low
		// surrogate in the next block, preserving split characters.
		if last := units[n-1]; offset+int64(len(block)) < size && last >= 0xD800 && last <= 0xDBFF {
			n--
		}
		offset += int64(n * 2)
		text := string(utf16.Decode(units[:n]))
		count, err := io.WriteString(dst, text)
		written += int64(count)
		if err != nil {
			return written, false, err
		}
		if count != len(text) {
			return written, false, io.ErrShortWrite
		}
	}
	return written, true, ctx.Err()
}
