package cli

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dtkachuk28/playship/internal/build"
)

// writeBundle writes an app bundle of com.example.app, version code 42, with
// a library for 4 KB pages. The manifest is one of the build package's:
// manifest.pb is debuggable, release.pb is not.
func writeBundle(t *testing.T, manifest string) string {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for name, source := range map[string]string{
		"base/manifest/AndroidManifest.xml": manifest,
		"base/lib/arm64-v8a/liba.so":        "pages-4k.so",
		"META-INF/CERT.RSA":                 "rsa.p7",
	} {
		content, err := os.ReadFile(filepath.Join("..", "build", "testdata", source))
		if err != nil {
			t.Fatal(err)
		}
		f, err := w.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write(content); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return writeFile(t, "app-release.aab", buf.String())
}

func TestBuildsLint(t *testing.T) {
	f, srv := newFakePlay(t)
	aab := writeBundle(t, "manifest.pb")
	decode := func(r result) build.Report {
		t.Helper()
		var report build.Report
		if err := json.Unmarshal([]byte(r.stdout), &report); err != nil || r.code != ExitLint {
			t.Fatalf("exit %d, %v: %s%s", r.code, err, r.stdout, r.stderr)
		}
		return report
	}

	// Without a package in use, the application ID is only reported.
	r := runPkg(t, srv, "", "builds", "lint", "--aab", aab)
	report := decode(r)
	if report.ApplicationID != "com.example.app" || report.Errors != 1 || report.Warnings != 1 || report.Issues[0].Code != "debuggable" {
		t.Errorf("unexpected report: %+v", report)
	}
	if !strings.Contains(r.stderr, "build checks failed") || strings.Contains(r.stdout+r.stderr, filepath.Dir(aab)) {
		t.Errorf("unexpected output: %+v", r)
	}

	if got := decode(runPkg(t, srv, "com.example.other", "builds", "lint", "--aab", aab)); got.Errors != 2 || got.Issues[0].Code != "wrong_package" {
		t.Errorf("other package: %+v", got)
	}
	if got := decode(runPkg(t, srv, "", "builds", "lint", "--aab", aab, "--min-target-sdk", "99", "--certificate-sha256", strings.Repeat("ab", 32))); got.Errors != 3 {
		t.Errorf("own limits: %+v", got)
	}

	table := runPkg(t, srv, "", "builds", "lint", "--aab", aab, "-o", "table", "--github-annotations")
	for _, want := range []string{"1.2.0 (42)", "arm64-v8a", "C8:5C:05", "warning"} {
		if !strings.Contains(table.stdout, want) {
			t.Errorf("table lacks %q:\n%s", want, table.stdout)
		}
	}
	if !strings.Contains(table.stderr, "::error title=playship (debuggable)::base/manifest/AndroidManifest.xml — ") ||
		!strings.Contains(table.stderr, "::warning title=playship (page_size_segments)::") || strings.Contains(table.stderr, "file=") {
		t.Errorf("annotations: %s", table.stderr)
	}
	f.assertCalls()
}

func TestBuildsLintStrict(t *testing.T) {
	f, srv := newFakePlay(t)
	aab := writeBundle(t, "release.pb")
	r := run(t, srv, "builds", "lint", "--aab", aab)
	if r.code != ExitOK || r.stderr != "" || !strings.Contains(r.stdout, `"errors":0,"warnings":1`) {
		t.Errorf("%+v", r)
	}
	if strict := run(t, srv, "builds", "lint", "--aab", aab, "--strict"); strict.code != ExitLint || strict.stdout != r.stdout {
		t.Errorf("strict: %+v", strict)
	}
	f.assertCalls()
}

func TestMCPBuildsLint(t *testing.T) {
	f, srv := newFakePlay(t)
	cs := mcpClient(t, srv, mcpOptions{readOnly: true})
	t.Setenv(EnvPackage, "")
	aab := writeBundle(t, "manifest.pb")
	tool := toolNames(t, cs)["builds_lint"]
	if tool == nil || !tool.Annotations.ReadOnlyHint {
		t.Fatal("a read-only server must offer builds_lint as read-only")
	}
	text, failed, res := call(t, cs, "builds_lint", map[string]any{"aab": aab})
	if failed || !strings.Contains(text, "debuggable") || res.StructuredContent == nil {
		t.Errorf("findings: %s", text)
	}
	if text, failed, _ := call(t, cs, "builds_lint", map[string]any{"aab": aab, "package": "com.example.other"}); failed || !strings.Contains(text, "wrong_package") {
		t.Errorf("other package: %s", text)
	}
	if text, failed, _ := call(t, cs, "builds_lint", map[string]any{}); !failed {
		t.Errorf("no build: %s", text)
	}
	f.assertCalls()
}

func TestBuildsLintUsage(t *testing.T) {
	f, srv := newFakePlay(t)
	aab := writeBundle(t, "manifest.pb")
	for _, tc := range []struct {
		want string
		args []string
	}{
		{"--aab or --apk is required", nil},
		{"not both", []string{"--aab", aab, "--apk", "a.apk"}},
		{"expects a .aab file", []string{"--aab", "app.zip"}},
		{"cannot inspect", []string{"--aab", "missing.aab"}},
		{"not a readable ZIP archive", []string{"--aab", writeFile(t, "bad.aab", "text")}},
		{"--min-target-sdk", []string{"--aab", aab, "--min-target-sdk", "0"}},
		{"--certificate-sha256", []string{"--aab", aab, "--certificate-sha256", ""}},
	} {
		if r := run(t, srv, append([]string{"builds", "lint"}, tc.args...)...); r.code != ExitUsage || !strings.Contains(r.stderr, tc.want) {
			t.Errorf("%v: %+v", tc.args, r)
		}
	}
	f.assertCalls()
}
