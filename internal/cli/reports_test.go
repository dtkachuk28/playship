package cli

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

const (
	testBucket   = "pubsite_prod_rev_01234567890987654321"
	bucketRoute  = "GET /storage/v1/b/" + testBucket + "/o"
	installsFile = "stats/installs/installs_com.example.app_202611_country.csv"
)

// utf16le encodes ASCII text the way Play Console's CSV reports are.
func utf16le(text string) string {
	b := []byte{0xFF, 0xFE}
	for _, c := range []byte(text) {
		b = append(b, c, 0)
	}
	return string(b)
}

func TestReportsList(t *testing.T) {
	f, srv := newFakePlay(t)
	listing := `{"kind":"storage#objects","items":[{"name":"` + installsFile + `","size":"2048","updated":"2026-12-02T08:00:00.000Z"}]}`
	f.on(bucketRoute, 200, listing)

	// The selected package and the month narrow the listing on the server.
	res := run(t, srv, "reports", "list", "--bucket", "gs://"+testBucket+"/stats", "--type", "installs", "--month", "2026-11")
	if res.code != ExitOK || res.stdout != listing+"\n" {
		t.Fatalf("exit %d, stdout %q, stderr %q", res.code, res.stdout, res.stderr)
	}
	f.assertCalls(bucketRoute + "?matchGlob=stats%2Finstalls%2Finstalls_com.example.app_%2A202611%2A&prefix=stats%2Finstalls%2Finstalls_com.example.app_")

	f.calls = nil
	res = run(t, srv, "reports", "list", "--bucket", testBucket, "--type", "installs", "--all-apps", "-o", "table")
	want := "NAME                                                        SIZE  UPDATED\n" +
		installsFile + "  2048  2026-12-02T08:00:00.000Z\n"
	if res.stdout != want {
		t.Errorf("table:\n%s\nwant:\n%s", res.stdout, want)
	}
	f.assertCalls(bucketRoute + "?prefix=stats%2Finstalls%2Finstalls_")

	// Account-wide reports do not need a package.
	f.calls = nil
	if res := runPkg(t, srv, "", "reports", "list", "--bucket", testBucket, "--type", "earnings", "--max-results", "10"); res.code != ExitOK {
		t.Fatalf("exit %d: %s", res.code, res.stderr)
	}
	f.assertCalls(bucketRoute + "?maxResults=10&prefix=earnings%2Fearnings_")
}

func TestReportsBucketFromEnvironmentAndPaging(t *testing.T) {
	f, srv := newFakePlay(t)
	f.on(bucketRoute+"?prefix=reviews%2F", 200, `{"items":[{"name":"reviews/a.csv"}],"nextPageToken":"p2"}`)
	f.on(bucketRoute+"?pageToken=p2&prefix=reviews%2F", 200, `{"items":[{"name":"reviews/b.csv"}]}`)
	setTestEnv(t, srv, testPkg)
	t.Setenv(EnvReportsBucket, testBucket)
	var out, errOut strings.Builder
	code := Run(t.Context(), "test", Streams{Out: &out, Err: &errOut}, []string{"reports", "list", "--prefix", "reviews/", "--paginate"})
	if code != ExitOK || out.String() != `{"items":[{"name":"reviews/a.csv"},{"name":"reviews/b.csv"}]}`+"\n" {
		t.Errorf("exit %d, stdout %q, stderr %q", code, out.String(), errOut.String())
	}
}

func TestReportsDownload(t *testing.T) {
	f, srv := newFakePlay(t)
	object := "GET /storage/v1/b/" + testBucket + "/o/" + installsFile
	f.on(bucketRoute, 200, `{"items":[{"name":"stats/installs/"},{"name":"`+installsFile+`"}]}`)
	f.on(object, 200, utf16le("Date,Installs\n2026-11-01,42\n"))
	dir := filepath.Join(t.TempDir(), "reports")

	res := run(t, srv, "reports", "download", "--bucket", testBucket, "--type", "installs", "--month", "2026-11", "--dir", dir, "--utf8")
	if res.code != ExitOK {
		t.Fatalf("exit %d: %s", res.code, res.stderr)
	}
	// The object's name is one path segment in the request.
	if got := f.calls[len(f.calls)-1]; got != "GET /storage/v1/b/"+testBucket+"/o/"+installsFile+"?alt=media" {
		t.Errorf("download request = %s", got)
	}
	saved := filepath.Join(dir, "installs_com.example.app_202611_country.csv")
	if data, err := os.ReadFile(saved); err != nil || string(data) != "Date,Installs\n2026-11-01,42\n" {
		t.Errorf("saved file = %q, %v", data, err)
	}
	if !strings.Contains(res.stdout, `"convertedToUtf8":true`) || !strings.Contains(res.stdout, `"bytes":28`) {
		t.Errorf("stdout = %s", res.stdout)
	}

	// Without --utf8 the bytes are saved untouched, and --object names a file.
	res = run(t, srv, "reports", "download", "--bucket", testBucket, "--object", installsFile, "--dir", dir)
	if res.code != ExitOK {
		t.Fatalf("exit %d: %s", res.code, res.stderr)
	}
	if data, _ := os.ReadFile(saved); string(data) != utf16le("Date,Installs\n2026-11-01,42\n") {
		t.Errorf("raw file = %q", data)
	}
}

// File names come from the bucket; nothing may be written outside the
// download directory.
func TestReportsDownloadStaysInItsDirectory(t *testing.T) {
	f, srv := newFakePlay(t)
	parent := t.TempDir()
	dir := filepath.Join(parent, "reports")
	f.on("GET /storage/v1/b/"+testBucket+"/o/reviews/../../escape.csv", 200, "x")
	res := run(t, srv, "reports", "download", "--bucket", testBucket, "--object", "reviews/../../escape.csv", "--dir", dir)
	if _, err := os.Stat(filepath.Join(parent, "escape.csv")); err == nil {
		t.Errorf("wrote outside the directory (exit %d)", res.code)
	}
	if res.code == ExitOK {
		if _, err := os.Stat(filepath.Join(dir, "escape.csv")); err != nil {
			t.Errorf("neither refused nor saved inside the directory: %v", err)
		}
	}

	res = run(t, srv, "reports", "download", "--bucket", testBucket, "--object", "a/x.csv", "--object", "b/x.csv", "--dir", dir)
	if res.code == ExitOK || !strings.Contains(res.stderr, "both be saved as x.csv") {
		t.Errorf("exit %d, stderr %q", res.code, res.stderr)
	}
}

func TestReportDestinationsRespectFilesystemNames(t *testing.T) {
	for _, tc := range []struct{ name, a, b string }{
		{"case", "Sales.csv", "sales.csv"},
		{"Unicode normalization", "caf\u00e9.csv", "cafe\u0301.csv"},
		{"distinct", "sales.csv", "earnings.csv"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, srv := newFakePlay(t)
			dir := t.TempDir()
			first, second := filepath.Join(dir, tc.a), filepath.Join(dir, tc.b)
			if err := os.WriteFile(first, []byte("previous"), 0o600); err != nil {
				t.Fatal(err)
			}
			// Check the actual destination volume rather than assuming the
			// default for this operating system.
			_, err := os.Stat(second)
			if err != nil && !os.IsNotExist(err) {
				t.Fatal(err)
			}
			alias := err == nil
			getA := bucketRoute + "/a/" + tc.a + "?alt=media"
			getB := bucketRoute + "/b/" + tc.b + "?alt=media"
			f.on(getA, 200, "A")
			f.on(getB, 200, "B")
			res := run(t, srv, "reports", "download", "--bucket", testBucket, "--dir", dir,
				"--object", "a/"+tc.a, "--object", "b/"+tc.b)
			if alias {
				if res.code == ExitOK || res.stdout != "" || !strings.Contains(res.stderr, "separately") {
					t.Errorf("conflicting names accepted: %+v", res)
				}
				f.assertCalls()
				if b, err := os.ReadFile(first); err != nil || string(b) != "previous" {
					t.Errorf("previous report lost: %q, %v", b, err)
				}
			} else {
				if res.code != ExitOK {
					t.Fatal(res.stderr)
				}
				f.assertCalls(getA, getB)
				for path, want := range map[string]string{first: "A", second: "B"} {
					if b, err := os.ReadFile(path); err != nil || string(b) != want {
						t.Errorf("%s: got %q, %v", path, b, err)
					}
				}
			}
			want := 2
			if alias {
				want = 1
			}
			if entries, err := os.ReadDir(dir); err != nil || len(entries) != want {
				t.Errorf("unexpected directory contents: %v, %v", entries, err)
			}
		})
	}
}

func TestReportsUsageErrorsMakeNoRequests(t *testing.T) {
	tests := map[string]struct {
		args []string
		want string
	}{
		"no bucket":            {[]string{"reports", "list"}, "no reports bucket"},
		"not a reports bucket": {[]string{"reports", "list", "--bucket", "gs://company-backups"}, "not a reports bucket"},
		"unknown type":         {[]string{"reports", "list", "--bucket", testBucket, "--type", "downloads"}, "report types: installs"},
		"type and prefix":      {[]string{"reports", "list", "--bucket", testBucket, "--type", "installs", "--prefix", "stats/"}, "not both"},
		"month without type":   {[]string{"reports", "list", "--bucket", testBucket, "--month", "2026-11"}, "need --type"},
		"bad month":            {[]string{"reports", "list", "--bucket", testBucket, "--type", "installs", "--month", "Nov"}, "want YYYY-MM"},
		"download nothing":     {[]string{"reports", "download", "--bucket", testBucket}, "say what to download"},
		"object and type":      {[]string{"reports", "download", "--bucket", testBucket, "--object", "a.csv", "--type", "installs"}, "not both"},
		"paginate with token":  {[]string{"reports", "list", "--bucket", testBucket, "--paginate", "--page-token", "p2"}, "--paginate"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			f, srv := newFakePlay(t)
			res := run(t, srv, tt.args...)
			if res.code != ExitUsage || !strings.Contains(res.stderr, tt.want) {
				t.Errorf("exit %d, stderr %q, want %q", res.code, res.stderr, tt.want)
			}
			f.assertCalls()
		})
	}
}

// Reports are a third service: requests go to Cloud Storage's root, not to
// the publishing API's, and reading them is allowed under every policy.
func TestReportsUseCloudStorage(t *testing.T) {
	publishing, srv := newFakePlay(t)
	storage, storageSrv := newFakePlay(t)
	storage.on(bucketRoute, 200, `{}`)
	setTestEnv(t, srv, testPkg)
	t.Setenv(EnvStorageBaseURL, storageSrv.URL)
	t.Setenv(EnvPolicy, "read-only")
	var out, errOut strings.Builder
	if code := Run(t.Context(), "test", Streams{Out: &out, Err: &errOut}, []string{"reports", "list", "--bucket", testBucket}); code != ExitOK {
		t.Fatalf("exit %d: %s", code, errOut.String())
	}
	publishing.assertCalls()
	storage.assertCalls(bucketRoute)
}

// Reports hold sales, earnings and reviews: a directory made for them and
// the files saved are the owner's only, and a link where a report goes is
// replaced, not written through.
func TestReportsDownloadIsPrivate(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix permissions")
	}
	f, srv := newFakePlay(t)
	f.on("GET /storage/v1/b/"+testBucket+"/o/"+installsFile, 200, "Date,Installs\n")
	dir := filepath.Join(t.TempDir(), "reports")
	name := "installs_com.example.app_202611_country.csv"

	if res := run(t, srv, "reports", "download", "--bucket", testBucket, "--object", installsFile, "--dir", dir); res.code != ExitOK {
		t.Fatalf("exit %d: %s", res.code, res.stderr)
	}
	if info, err := os.Stat(dir); err != nil || info.Mode().Perm() != 0o700 {
		t.Errorf("directory mode = %v, %v", info.Mode().Perm(), err)
	}
	if info, err := os.Stat(filepath.Join(dir, name)); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("file mode = %v, %v", info.Mode().Perm(), err)
	}

	outside := filepath.Join(t.TempDir(), "elsewhere.csv")
	if err := os.WriteFile(outside, []byte("mine"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, name)); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, name)); err != nil {
		t.Fatal(err)
	}
	if res := run(t, srv, "reports", "download", "--bucket", testBucket, "--object", installsFile, "--dir", dir); res.code != ExitOK {
		t.Fatalf("exit %d: %s", res.code, res.stderr)
	}
	if data, _ := os.ReadFile(outside); string(data) != "mine" {
		t.Errorf("the link's target was overwritten: %q", data)
	}
	if info, err := os.Lstat(filepath.Join(dir, name)); err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0o600 {
		t.Errorf("saved file = %v, %v", info.Mode(), err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		t.Errorf("files left in the directory: %d", len(entries))
	}
}

// The reports bucket belongs to the developer account, so a profile can
// keep it: `reports` then needs neither --bucket nor the variable.
func TestReportsBucketFromProfile(t *testing.T) {
	const other = "pubsite_prod_rev_11111111111111111111"
	f, srv := newFakePlay(t)
	f.on(bucketRoute, 200, `{"items":[]}`)
	f.on("GET /storage/v1/b/"+other+"/o", 200, `{"items":[]}`)
	s := newSession(t, srv)
	key := writeServiceAccountKey(t, srv)

	if res := s.run("auth", "login", "--service-account", key, "--package", testPkg, "--reports-bucket", "gs://"+testBucket+"/stats", "--skip-validation"); res.code != ExitOK {
		t.Fatalf("login exit %d: %s", res.code, res.stderr)
	} else if !strings.Contains(res.stdout, `"reports_bucket":"`+testBucket+`"`) {
		t.Errorf("login output = %s", res.stdout)
	}
	data, err := os.ReadFile(s.cfg)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"reports_bucket": "`+testBucket+`"`) {
		t.Errorf("config = %s", data)
	}

	f.calls = nil
	if res := s.run("reports", "list"); res.code != ExitOK {
		t.Fatalf("list exit %d: %s", res.code, res.stderr)
	}
	if res := s.run("auth", "status"); !strings.Contains(res.stdout, `"reports_bucket":"`+testBucket+`"`) {
		t.Errorf("status = %s", res.stdout)
	}

	// The variable wins over the profile, and --bucket over both.
	s.extraEnv = map[string]string{EnvReportsBucket: other}
	if res := s.run("reports", "list"); res.code != ExitOK {
		t.Fatalf("list exit %d: %s", res.code, res.stderr)
	}
	if res := s.run("reports", "list", "--bucket", testBucket); res.code != ExitOK {
		t.Fatalf("list exit %d: %s", res.code, res.stderr)
	}
	var lists []string
	for _, c := range f.calls {
		if strings.HasPrefix(c, "GET /storage/") {
			lists = append(lists, c)
		}
	}
	want := []string{bucketRoute, "GET /storage/v1/b/" + other + "/o", bucketRoute}
	if strings.Join(lists, "\n") != strings.Join(want, "\n") {
		t.Errorf("listings:\n%s\nwant:\n%s", strings.Join(lists, "\n"), strings.Join(want, "\n"))
	}
}

func TestAuthUpdateChangesDefaultsOnly(t *testing.T) {
	f, srv := newFakePlay(t)
	s := newSession(t, srv)
	key := writeServiceAccountKey(t, srv)

	// Without a profile there is nothing to update.
	if res := s.run("auth", "update", "--reports-bucket", testBucket); res.code != ExitUsage || !strings.Contains(res.stderr, "auth login") {
		t.Errorf("exit %d, stderr %q", res.code, res.stderr)
	}
	if res := s.run("auth", "login", "--service-account", key, "--package", testPkg, "--skip-validation"); res.code != ExitOK {
		t.Fatalf("login exit %d: %s", res.code, res.stderr)
	}
	before, err := os.ReadFile(s.cfg)
	if err != nil {
		t.Fatal(err)
	}

	for _, tt := range []struct {
		args []string
		want string
	}{
		{[]string{"auth", "update"}, "nothing to change"},
		{[]string{"auth", "update", "--reports-bucket", "gs://company-backups"}, "not a reports bucket"},
		{[]string{"auth", "update", "--name", "nope", "--reports-bucket", testBucket}, `profile "nope" not found`},
	} {
		if res := s.run(tt.args...); res.code != ExitUsage || !strings.Contains(res.stderr, tt.want) {
			t.Errorf("%v: exit %d, stderr %q, want %q", tt.args, res.code, res.stderr, tt.want)
		}
	}
	if after, _ := os.ReadFile(s.cfg); string(after) != string(before) {
		t.Errorf("a refused update changed the config:\n%s", after)
	}

	res := s.run("auth", "update", "--reports-bucket", "gs://"+testBucket)
	if res.code != ExitOK {
		t.Fatalf("update exit %d: %s", res.code, res.stderr)
	}
	if want := `{"package":"` + testPkg + `","profile":"default","reports_bucket":"` + testBucket + `"}`; strings.TrimSpace(res.stdout) != want {
		t.Errorf("stdout = %s, want %s", res.stdout, want)
	}
	res = s.run("auth", "update", "--package", "com.example.other", "--reports-bucket", "")
	if res.code != ExitOK {
		t.Fatalf("update exit %d: %s", res.code, res.stderr)
	}
	after, err := os.ReadFile(s.cfg)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(after), "reports_bucket") || !strings.Contains(string(after), `"package": "com.example.other"`) ||
		!strings.Contains(string(after), `"service_account": "`+strings.ReplaceAll(key, `\`, `\\`)+`"`) {
		t.Errorf("config = %s", after)
	}
	f.assertCalls()
}
