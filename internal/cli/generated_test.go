package cli

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

const generatedList = `{"generatedApks":[{
  "certificateSha256Hash":"0123456789abcdef0123",
  "generatedUniversalApk":{"downloadId":"u1"},
  "generatedSplitApks":[{"moduleName":"base","variantId":1,"downloadId":"s1"},{"moduleName":"base","splitId":"config.arm64_v8a","variantId":1,"downloadId":"s2"}],
  "generatedStandaloneApks":[{"variantId":2,"downloadId":"a1"}],
  "generatedAssetPackSlices":[{"moduleName":"pack","sliceId":"tcf_astc","downloadId":"p1"}]
}]}`

func TestGeneratedAPKsList(t *testing.T) {
	f, srv := newFakePlay(t)
	f.on("GET "+appPrefix+"/generatedApks/21", 200, generatedList)

	res := run(t, srv, "generated-apks", "list", "--version-code", "21")
	if res.code != ExitOK {
		t.Fatalf("exit %d: %s", res.code, res.stderr)
	}
	f.assertCalls("GET " + appPrefix + "/generatedApks/21")
	if !strings.Contains(res.stdout, `"downloadId":"u1"`) {
		t.Errorf("stdout is not the API response: %s", res.stdout)
	}

	res = run(t, srv, "generated-apks", "list", "--version-code", "21", "-o", "table")
	for _, want := range []string{"universal", "u1", "config.arm64_v8a, variant 1", "base, variant 1", "standalone", "variant 2", "asset pack slice", "tcf_astc", "0123456789ab…"} {
		if !strings.Contains(res.stdout, want) {
			t.Errorf("table lacks %q:\n%s", want, res.stdout)
		}
	}
}

func TestGeneratedAPKsDownload(t *testing.T) {
	f, srv := newFakePlay(t)
	f.on("GET "+appPrefix+"/generatedApks/21", 200, generatedList)
	f.on("GET "+appPrefix+"/generatedApks/21/downloads/u1:download", 200, "APK BYTES")
	f.on("GET "+appPrefix+"/generatedApks/21/downloads/s2:download", 200, "SPLIT")
	dir := t.TempDir()
	out := filepath.Join(dir, "app.apk")

	res := run(t, srv, "generated-apks", "download", "--version-code", "21", "--universal", "--out", out)
	if res.code != ExitOK {
		t.Fatalf("exit %d: %s", res.code, res.stderr)
	}
	f.assertCalls(
		"GET "+appPrefix+"/generatedApks/21",
		"GET "+appPrefix+"/generatedApks/21/downloads/u1:download?alt=media",
	)
	if data, err := os.ReadFile(out); err != nil || string(data) != "APK BYTES" {
		t.Errorf("saved %q, %v", data, err)
	}
	if runtime.GOOS != "windows" {
		if info, _ := os.Stat(out); info.Mode().Perm() != 0o600 {
			t.Errorf("mode = %v", info.Mode().Perm())
		}
	}
	if !strings.Contains(res.stdout, `"bytes":9`) || !strings.Contains(res.stdout, `"downloadId":"u1"`) {
		t.Errorf("stdout = %s", res.stdout)
	}

	// --download-id needs no listing. A symbolic link at --out is replaced,
	// not written through.
	target := filepath.Join(dir, "target")
	os.WriteFile(target, []byte("keep"), 0o644)
	link := filepath.Join(dir, "split.apk")
	if err := os.Symlink(target, link); err != nil {
		t.Skip("no symlinks:", err)
	}
	f.calls = nil
	res = run(t, srv, "generated-apks", "download", "--version-code", "21", "--download-id", "s2", "--out", link)
	if res.code != ExitOK {
		t.Fatalf("exit %d: %s", res.code, res.stderr)
	}
	f.assertCalls("GET " + appPrefix + "/generatedApks/21/downloads/s2:download?alt=media")
	if data, _ := os.ReadFile(target); string(data) != "keep" {
		t.Errorf("wrote through the link: %q", data)
	}
	if data, _ := os.ReadFile(link); string(data) != "SPLIT" {
		t.Errorf("saved %q", data)
	}
}

func TestGeneratedAPKsDownloadUniversalChoice(t *testing.T) {
	f, srv := newFakePlay(t)
	out := filepath.Join(t.TempDir(), "app.apk")

	f.on("GET "+appPrefix+"/generatedApks/21", 200, `{"generatedApks":[{"generatedSplitApks":[]}]}`)
	res := run(t, srv, "generated-apks", "download", "--version-code", "21", "--universal", "--out", out)
	if res.code == ExitOK || !strings.Contains(res.stderr, "no universal APK") {
		t.Errorf("exit %d, stderr %q", res.code, res.stderr)
	}

	f.on("GET "+appPrefix+"/generatedApks/21", 200, `{"generatedApks":[{"generatedUniversalApk":{"downloadId":"u1"}},{"generatedUniversalApk":{"downloadId":"u2"}}]}`)
	res = run(t, srv, "generated-apks", "download", "--version-code", "21", "--universal", "--out", out)
	if res.code != ExitUsage || !strings.Contains(res.stderr, "one per signing key") {
		t.Errorf("exit %d, stderr %q", res.code, res.stderr)
	}
	if _, err := os.Stat(out); err == nil {
		t.Error("saved a file")
	}
}

func TestGeneratedAPKsUsageErrorsMakeNoRequests(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "nope", "app.apk")
	tests := map[string]struct {
		args []string
		want string
	}{
		"no version code":   {[]string{"generated-apks", "list"}, "--version-code is required"},
		"neither":           {[]string{"generated-apks", "download", "--version-code", "21", "--out", "a.apk"}, "--download-id <id>"},
		"both":              {[]string{"generated-apks", "download", "--version-code", "21", "--universal", "--download-id", "x", "--out", "a.apk"}, "--download-id <id>"},
		"no out":            {[]string{"generated-apks", "download", "--version-code", "21", "--universal"}, "--out is required"},
		"blank out":         {[]string{"generated-apks", "download", "--version-code", "21", "--universal", "--out", "  "}, "--out is required"},
		"blank id":          {[]string{"generated-apks", "download", "--version-code", "21", "--download-id", " ", "--out", "app.apk"}, "--download-id cannot be blank"},
		"directory as file": {[]string{"generated-apks", "download", "--version-code", "21", "--universal", "--out", t.TempDir()}, "--out"},
		"missing directory": {[]string{"generated-apks", "download", "--version-code", "21", "--universal", "--out", missing}, "does not exist"},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			f, srv := newFakePlay(t)
			res := run(t, srv, tc.args...)
			if res.code != ExitUsage || !strings.Contains(res.stderr, tc.want) {
				t.Errorf("exit %d, stderr %q, want %q", res.code, res.stderr, tc.want)
			}
			f.assertCalls()
		})
	}
}
