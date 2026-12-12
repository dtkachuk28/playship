package play

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestReportsBucket(t *testing.T) {
	for in, want := range map[string]string{
		"pubsite_prod_rev_01234567890987654321":                      "pubsite_prod_rev_01234567890987654321",
		"gs://pubsite_prod_rev_01234567890987654321":                 "pubsite_prod_rev_01234567890987654321",
		"gs://pubsite_prod_rev_01234567890987654321/stats/installs/": "pubsite_prod_rev_01234567890987654321",
		" pubsite_prod_1234 ":                                        "pubsite_prod_1234",
	} {
		if got, err := ReportsBucket(in); err != nil || got != want {
			t.Errorf("ReportsBucket(%q) = %q, %v", in, got, err)
		}
	}
	// Only a reports bucket: this command must not become a way to read
	// any bucket the credentials can reach.
	for _, bad := range []string{"", "my-bucket", "gs://company-backups/keys", "pubsite_prod_rev_", "pubsite_prod_rev_12?x=1", "gs://other/pubsite_prod_rev_12"} {
		if _, err := ReportsBucket(bad); err == nil {
			t.Errorf("ReportsBucket(%q) must fail", bad)
		}
	}
}

func TestReportPaths(t *testing.T) {
	if got := BucketObjectsPath("pubsite_prod_rev_1"); got != "/storage/v1/b/pubsite_prod_rev_1/o" {
		t.Errorf("objects path = %s", got)
	}
	// An object's name is one path segment, slashes included.
	if got := BucketObjectPath("pubsite_prod_rev_1", "stats/installs/installs_com.example.app_202611_country.csv"); got != "/storage/v1/b/pubsite_prod_rev_1/o/stats%2Finstalls%2Finstalls_com.example.app_202611_country.csv" {
		t.Errorf("object path = %s", got)
	}
	// Reports are only ever read.
	for _, p := range Policies {
		if err := p.Check(http.MethodGet, BucketObjectsPath("pubsite_prod_rev_1")); err != nil {
			t.Errorf("%s refuses listing reports: %v", p, err)
		}
	}
}

func TestReportSelection(t *testing.T) {
	installs, _ := FindReportType("installs")
	sales, _ := FindReportType("sales")
	tests := []struct {
		t            ReportType
		pkg, month   string
		prefix, glob string
	}{
		{installs, "com.example.app", "", "stats/installs/installs_com.example.app_", ""},
		{installs, "com.example.app", "2026-11", "stats/installs/installs_com.example.app_", "stats/installs/installs_com.example.app_*202611*"},
		{installs, "", "2026-11", "stats/installs/installs_", "stats/installs/installs_*202611*"},
		// Account-wide reports ignore the package.
		{sales, "com.example.app", "2026-11", "sales/salesreport_", "sales/salesreport_*202611*"},
	}
	for _, tt := range tests {
		q, err := ReportSelection(tt.t, tt.pkg, tt.month)
		if err != nil || q.Get("prefix") != tt.prefix || q.Get("matchGlob") != tt.glob {
			t.Errorf("%s %q %q: %v, %v", tt.t.Name, tt.pkg, tt.month, q, err)
		}
	}
	for _, bad := range []string{"2026-13", "202611", "November", "2026-1"} {
		if _, err := ReportSelection(installs, "com.example.app", bad); err == nil {
			t.Errorf("month %q must fail", bad)
		}
	}
	seen := map[string]bool{}
	for _, rt := range ReportTypes {
		if rt.Name == "" || rt.Desc == "" || rt.File == "" || rt.Dir == "" || rt.Dir[len(rt.Dir)-1] != '/' || seen[rt.Name] {
			t.Errorf("bad report type %+v", rt)
		}
		seen[rt.Name] = true
	}
}

func TestDecodeUTF16(t *testing.T) {
	decode := func(data []byte) (string, bool) {
		t.Helper()
		var out bytes.Buffer
		n, converted, err := DecodeUTF16(t.Context(), bytes.NewReader(data), int64(len(data)), &out)
		if err != nil || n != int64(out.Len()) {
			t.Fatalf("wrote %d bytes, reported %d, error %v", out.Len(), n, err)
		}
		return out.String(), converted
	}
	// "Date,Daily Installs\né,1" in UTF-16 little endian with a byte order mark.
	le := []byte{0xFF, 0xFE, 'D', 0, 'a', 0, 't', 0, 'e', 0, ',', 0, '1', 0, '\n', 0, 0xE9, 0, ',', 0, '2', 0}
	if got, ok := decode(le); !ok || got != "Date,1\né,2" {
		t.Errorf("little endian: %q, %v", got, ok)
	}
	be := []byte{0xFE, 0xFF, 0, 'a', 0x20, 0xAC} // "a€"
	if got, ok := decode(be); !ok || got != "a€" {
		t.Errorf("big endian: %q, %v", got, ok)
	}
	// A character outside the basic plane is a surrogate pair.
	pair := []byte{0xFF, 0xFE, 0x3D, 0xD8, 0x00, 0xDE} // U+1F600
	if got, ok := decode(pair); !ok || got != "\U0001F600" {
		t.Errorf("surrogate pair: %q, %v", got, ok)
	}
	// The high surrogate falls at the end of the first 32 KiB block.
	split := append([]byte{0xFF, 0xFE}, bytes.Repeat([]byte{'a', 0}, 16383)...)
	split = append(split, pair[2:]...)
	if got, ok := decode(split); !ok || got != strings.Repeat("a", 16383)+"\U0001F600" {
		t.Error("lost a surrogate pair across blocks")
	}
	// Anything without the mark is left alone: a zip file, UTF-8 text.
	for _, plain := range [][]byte{[]byte("PK\x03\x04zip"), []byte("Date,Installs\n"), {}, {0xFF}, {0xFF, 0xFE, 'a'}} {
		if got, ok := decode(plain); ok || got != "" {
			t.Errorf("%q was converted", plain)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, _, err := DecodeUTF16(ctx, bytes.NewReader(le), int64(len(le)), io.Discard); !errors.Is(err, context.Canceled) {
		t.Errorf("expected cancellation, got %v", err)
	}
	if _, _, err := DecodeUTF16(t.Context(), bytes.NewReader(le), int64(len(le))+2, io.Discard); !errors.Is(err, io.EOF) {
		t.Errorf("expected short read to fail, got %v", err)
	}
}
