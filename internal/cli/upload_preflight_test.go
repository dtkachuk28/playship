package cli

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/dtkachuk28/playship/internal/auth"
)

func TestImagesCheckAllFilesBeforeChangingAnEdit(t *testing.T) {
	good := writeFile(t, "first.png", "image")
	large := writeFile(t, "large.png", "x")
	if err := os.Truncate(large, (15<<20)+1); err != nil {
		t.Fatal(err)
	}
	for name, path := range map[string]string{
		"missing": filepath.Join(t.TempDir(), "missing.png"),
		"empty":   writeFile(t, "empty.png", ""),
		"large":   large,
	} {
		t.Run(name, func(t *testing.T) {
			f, srv := newFakePlay(t)
			base := editPath + "/listings/en-US/phoneScreenshots"
			f.on("DELETE "+base, 200, `{}`)
			f.on("POST /upload"+base, 200, `{"image":{"id":"1"}}`)
			res := run(t, srv, "images", "upload", "--language", "en-US", "--type", "phoneScreenshots",
				"--file", good, "--file", path, "--replace", "--edit", "e1")
			if res.code != ExitUsage || !strings.Contains(res.stderr, filepath.Base(path)) {
				t.Errorf("exit %d, stderr %q", res.code, res.stderr)
			}
			f.assertCalls()
		})
	}
}

func TestImagesUploadFromCheckedHandles(t *testing.T) {
	f, _ := newFakePlay(t)
	base := editPath + "/listings/en-US/phoneScreenshots"
	route := "POST /upload" + base
	f.on("DELETE "+base, 200, `{}`)
	f.on(route, 200, `{"image":{"id":"1"}}`)
	path := writeFile(t, "screen.png", shotA)
	replacement := filepath.Join(filepath.Dir(path), "next.png")
	if err := os.WriteFile(replacement, []byte(shotB), 0o600); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			// Simulate a build replacing the screenshot after preflight.
			// Windows can refuse to replace a file while it is open.
			if err := os.Rename(replacement, path); err != nil && runtime.GOOS != "windows" {
				t.Errorf("replace screenshot: %v", err)
			}
		}
		f.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	res := run(t, srv, "images", "upload", "--language", "en-US", "--type", "phoneScreenshots",
		"--file", path, "--replace", "--edit", "e1")
	if res.code != ExitOK || f.bodies[route] != shotA {
		t.Errorf("exit %d, stderr %q, uploaded %q", res.code, res.stderr, f.bodies[route])
	}
	f.assertCalls("DELETE "+base, route+"?uploadType=media")
}

func TestInvalidUploadsDoNotOpenEdits(t *testing.T) {
	missing := t.TempDir()
	for _, args := range [][]string{
		{"bundles", "upload", "--aab", filepath.Join(missing, "missing.aab"), "--confirm"},
		{"apks", "upload", "--apk", writeFile(t, "empty.apk", ""), "--dry-run"},
		{"images", "upload", "--language", "en-US", "--type", "icon", "--file", filepath.Join(missing, "missing.png"), "--replace", "--confirm"},
		{"expansion-files", "upload", "--version-code", "42", "--file", missing, "--confirm"},
	} {
		t.Run(args[0], func(t *testing.T) {
			f, srv := newFakePlay(t)
			if res := run(t, srv, args...); res.code != ExitUsage {
				t.Errorf("exit %d, stderr %q", res.code, res.stderr)
			}
			f.assertCalls()
		})
	}
}

func TestInternalSharingChecksFileBeforeCredentials(t *testing.T) {
	f, srv := newFakePlay(t)
	s := newSession(t, srv)
	s.extraEnv = map[string]string{EnvPackage: testPkg, auth.EnvServiceAccountJSON: "invalid"}
	res := s.run("internal-sharing", "upload", "--apk", writeFile(t, "empty.apk", ""), "--confirm")
	if res.code != ExitUsage || !strings.Contains(res.stderr, "empty.apk") {
		t.Errorf("exit %d, stderr %q", res.code, res.stderr)
	}
	f.assertCalls()
}

func TestUploadSizeLimit(t *testing.T) {
	path := writeFile(t, "app.aab", "abcd")
	input, err := openUpload(path, 4)
	if err != nil {
		t.Fatalf("file at limit: %v", err)
	}
	input.Close()
	if input, err := openUpload(path, 3); err == nil {
		input.Close()
		t.Error("accepted file larger than the upload limit")
	} else if exitCode(err) != ExitUsage {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestUploadChecksPolicyBeforeOpeningFiles(t *testing.T) {
	f, srv := newFakePlay(t)
	missing := filepath.Join(t.TempDir(), "missing.aab")
	if res := runPolicy(t, srv, "read-only", "bundles", "upload", "--aab", missing, "--confirm"); res.code != ExitPolicy {
		t.Errorf("exit %d, stderr %q", res.code, res.stderr)
	}
	f.assertCalls()
}

func TestMetadataRejectsInvalidReplacementImages(t *testing.T) {
	f, srv := newFakePlay(t)
	dir := t.TempDir()
	writeImages(t, dir, map[string]string{"en-US/images/icon.png": ""})
	for _, size := range []int64{0, (15 << 20) + 1} {
		if err := os.Truncate(filepath.Join(dir, "en-US", "images", "icon.png"), size); err != nil {
			t.Fatal(err)
		}
		res := run(t, srv, "metadata", "push", "--dir", dir, "--images", "--edit", "e1")
		if res.code != ExitUsage || !strings.Contains(res.stderr, "icon.png") {
			t.Errorf("size %d: exit %d, stderr %q", size, res.code, res.stderr)
		}
	}
	f.assertCalls()
}
