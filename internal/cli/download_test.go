package cli

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDownloadFailurePreservesDestination(t *testing.T) {
	const apk = "GET " + appPrefix + "/generatedApks/21/downloads/u1:download?alt=media"
	const report = "GET /storage/v1/b/" + testBucket + "/o/report.csv?alt=media"
	for _, tc := range []struct {
		name    string
		path    string
		status  int
		header  string
		value   string
		content string
	}{
		{"truncated APK", apk, 200, "Content-Length", "1000", "partial"},
		{"empty APK", apk, 200, "", "", ""},
		{"login page", apk, 200, "Content-Type", "text/html", " \n<!doctype html><html>sign in</html>"},
		{"error envelope", apk, 200, "Content-Type", "application/octet-stream", `{"error":{"message":"Unavailable"}}`},
		{"partial APK", apk, 206, "Content-Range", "bytes 0-2/1000", "APK"},
		{"API error", apk, 404, "", "", `{"error":{"message":"Not found"}}`},
		{"truncated report", report, 200, "Content-Length", "1000", utf16le("partial")},
		{"unexpected range", report, 200, "Content-Range", "bytes 0-2/1000", "CSV"},
		{"no content", report, 204, "", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, _ := newFakePlay(t)
			f.on(tc.path, tc.status, tc.content)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if tc.header != "" {
					w.Header().Set(tc.header, tc.value)
				}
				f.ServeHTTP(w, r)
			}))
			defer srv.Close()
			dir := t.TempDir()
			name := "app.apk"
			args := []string{"generated-apks", "download", "--version-code", "21", "--download-id", "u1", "--out", filepath.Join(dir, name)}
			if tc.path == report {
				name = "report.csv"
				args = []string{"reports", "download", "--bucket", testBucket, "--object", name, "--dir", dir, "--utf8"}
			}
			dest := filepath.Join(dir, name)
			if err := os.WriteFile(dest, []byte("previous"), 0o600); err != nil {
				t.Fatal(err)
			}
			res := run(t, srv, args...)
			if res.code == ExitOK || res.stdout != "" {
				t.Errorf("unexpected successful output: %+v", res)
			}
			f.assertCalls(tc.path)
			if data, err := os.ReadFile(dest); err != nil || string(data) != "previous" {
				t.Errorf("original file lost: %q, %v", data, err)
			}
			if files, err := os.ReadDir(dir); err != nil || len(files) != 1 {
				t.Errorf("unexpected files after failure: %v, %v", files, err)
			}
		})
	}
}

func TestReportsDownloadUTF8KeepsOtherData(t *testing.T) {
	f, srv := newFakePlay(t)
	dir := t.TempDir()
	for name, data := range map[string]string{
		"empty.csv": "",
		"raw.csv":   "\xff\xfeX",
		"data.zip":  "PK\x03\x04binary",
		"plain.csv": "City\nMontréal\n",
	} {
		f.on("GET /storage/v1/b/"+testBucket+"/o/"+name+"?alt=media", 200, data)
		res := run(t, srv, "reports", "download", "--object", name, "--bucket", testBucket, "--dir", dir, "--utf8")
		if res.code != ExitOK || strings.Contains(res.stdout, "convertedToUtf8") {
			t.Errorf("%s: unexpected result %+v", name, res)
		}
		if got, err := os.ReadFile(filepath.Join(dir, name)); err != nil || string(got) != data {
			t.Errorf("%s: got %q, %v", name, got, err)
		}
	}
	if files, err := os.ReadDir(dir); err != nil || len(files) != 4 {
		t.Errorf("unexpected files after download: %v, %v", files, err)
	}
}
