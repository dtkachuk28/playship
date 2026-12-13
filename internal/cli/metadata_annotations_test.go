package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dtkachuk28/playship/internal/metadata"
)

func TestMetadataLintGitHubAnnotations(t *testing.T) {
	f, srv := newFakePlay(t)
	workspace := t.TempDir()
	t.Setenv("GITHUB_WORKSPACE", workspace)
	t.Setenv("GITHUB_ACTIONS", "true")
	t.Chdir(workspace)
	dir := filepath.Join("app", "store, 100%")
	writeImages(t, dir, map[string]string{
		"en-US/title.txt":             "Private title",
		"en-US/short_description.txt": "\n",
		"en-US/full_description.txt":  strings.Repeat("é", 3998) + "\r\nX",
		"en-US/images/icon.png":       "not an image",
		"fr-CA/title.txt":             "Another draft",
	})
	args := []string{"metadata", "lint", "--dir", dir, "--language", "en-US", "--images", "--strict"}
	want := "::error file=app/store%2C 100%25/en-US/full_description.txt,line=2,title=playship (too_long)::4001 characters. Maximum 4000.\n" +
		"::error file=app/store%2C 100%25/en-US/images/icon.png,title=playship (invalid_image)::Cannot decode the complete image. Export it again.\n" +
		"::warning file=app/store%2C 100%25/en-US/short_description.txt,line=1,title=playship (empty_text)::Blank translation. An empty file clears the field on Play.\n"
	for _, format := range []string{"json", "table"} {
		plain := runPkg(t, srv, "", append(args, "-o", format, "--pretty")...)
		got := runPkg(t, srv, "", append(args, "-o", format, "--pretty", "--github-annotations")...)
		if plain.code != ExitLint || strings.Contains(plain.stderr, "::") || got.code != plain.code || got.stdout != plain.stdout || got.stderr != want+plain.stderr {
			t.Errorf("%s: plain %+v, with annotations %+v", format, plain, got)
		}
	}
	t.Chdir("app")
	got := run(t, srv, "metadata", "lint", "--dir", "store, 100%", "--language", "fr-CA", "--github-annotations")
	if got.code != ExitOK || strings.Count(got.stderr, "::warning ") != 2 || strings.Contains(got.stderr, "file=") ||
		!strings.Contains(got.stderr, "app/store, 100%25/fr-CA/full_description.txt") || strings.Contains(got.stderr, "Another draft") {
		t.Errorf("missing translations from a nested working directory: %+v", got)
	}
	strict := run(t, srv, "metadata", "lint", "--dir", filepath.Join(workspace, dir), "--language", "fr-CA", "--github-annotations", "--strict")
	if strict.code != ExitLint || strict.stdout != got.stdout || !strings.HasPrefix(strict.stderr, got.stderr) {
		t.Errorf("strict mode should change only the failure status: %+v", strict)
	}
	f.assertCalls()
}

func TestMetadataLintGitHubPaths(t *testing.T) {
	f, srv := newFakePlay(t)
	workspace := t.TempDir()
	t.Chdir(workspace)
	t.Setenv("GITHUB_WORKSPACE", "")
	writeImages(t, "metadata", map[string]string{
		"en-US/title.txt":             "Valid",
		"en-US/short_description.txt": "Short",
		"en-US/full_description.txt":  "Long",
		"fr-CA/title.txt":             "first\n\x00",
	})
	check := func(dir, lang string) result {
		return run(t, srv, "metadata", "lint", "--github-annotations", "--dir", dir, "--language", lang)
	}
	if r := check("metadata", "en-US"); r.code != ExitOK || r.stderr != "" {
		t.Errorf("clean result: %+v", r)
	}
	if r := check("metadata", "de-DE"); r.code != ExitLint || !strings.Contains(r.stderr, "::error title=playship (missing_language)::metadata/de-DE") {
		t.Errorf("absent language: %+v", r)
	}
	if r := check("metadata", "fr-CA"); r.code != ExitLint || !strings.Contains(r.stderr, "file=metadata/fr-CA/title.txt,line=2,") {
		t.Errorf("current directory fallback: %+v", r)
	}
	if r := check("missing", "en-US"); r.code != ExitUsage || r.stdout != "" || strings.Contains(r.stderr, "::") {
		t.Errorf("usage error treated as a finding: %+v", r)
	}
	t.Setenv("GITHUB_WORKSPACE", t.TempDir())
	if r := check(filepath.Join(workspace, "metadata"), "fr-CA"); r.code != ExitLint || strings.Contains(r.stderr, "file=") ||
		strings.Contains(r.stderr, workspace) || !strings.Contains(r.stderr, "::error title=playship (invalid_text)::fr-CA/title.txt") {
		t.Errorf("outside the checkout: %+v", r)
	}
	f.assertCalls()
}

func TestMetadataLintGitHubTreatsFileNamesAsData(t *testing.T) {
	f, srv := newFakePlay(t)
	dir := t.TempDir()
	t.Setenv("GITHUB_WORKSPACE", dir)
	const name = "en-US/##[warning]100%25,extra.txt"
	writeImages(t, dir, map[string]string{name: "private"})
	for _, format := range []string{"json", "table"} {
		got := run(t, srv, "metadata", "lint", "--dir", dir, "-o", format, "--github-annotations")
		if got.code != ExitLint || strings.Contains(got.stdout+got.stderr, "##[") || strings.Contains(got.stdout+got.stderr, "private") ||
			strings.Count(got.stderr, "::error ") != 1 || strings.Contains(got.stderr, "file=") {
			t.Errorf("unexpected workflow output: %+v", got)
		}
		if format == "json" {
			var report metadata.LintReport
			if err := json.Unmarshal([]byte(got.stdout), &report); err != nil || len(report.Issues) != 1 || report.Issues[0].Path != name {
				t.Errorf("JSON path did not round trip: %v, %s", err, got.stdout)
			}
		}
	}
	f.assertCalls()
}

func TestMetadataLintGitHubUsageErrorsStayOnOneLine(t *testing.T) {
	f, srv := newFakePlay(t)
	for _, args := range [][]string{
		{"--dir", filepath.Join(t.TempDir(), "missing\r\n::warning::unexpected")},
		{"--language", "##[warning]unexpected"},
		{"--output", "##[error]unexpected"},
		{"--github-annotations=##[warning]unexpected"},
	} {
		r := run(t, srv, append([]string{"metadata", "lint", "--github-annotations"}, args...)...)
		if r.code != ExitUsage || r.stdout != "" || !strings.HasPrefix(r.stderr, "Error: ") ||
			strings.Count(r.stderr, "\n") != 1 || strings.Contains(r.stderr, "\r") || strings.Contains(r.stderr, "##[") {
			t.Errorf("unsafe usage error for %q: %+v", args, r)
		}
	}
	f.assertCalls()
}

func TestMetadataLintGitHubSymlinks(t *testing.T) {
	f, srv := newFakePlay(t)
	workspace, outside := t.TempDir(), t.TempDir()
	t.Setenv("GITHUB_WORKSPACE", workspace)
	t.Chdir(workspace)
	writeImages(t, outside, map[string]string{"en-US/title.txt": strings.Repeat("x", 31)})
	writeImages(t, "metadata", map[string]string{"en-US/short_description.txt": "Short"})
	if err := os.Symlink(outside, "external"); err != nil {
		t.Skipf("cannot make symlinks: %v", err)
	}
	if err := os.Symlink(filepath.Join(outside, "en-US", "title.txt"), filepath.Join("metadata", "en-US", "title.txt")); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{"external", "metadata"} {
		got := run(t, srv, "metadata", "lint", "--dir", dir, "--github-annotations")
		if got.code != ExitLint || !strings.Contains(got.stderr, "en-US/title.txt") ||
			strings.Contains(got.stderr, "file=") || strings.Contains(got.stderr, outside) {
			t.Errorf("unexpected link for %q: %+v", dir, got)
		}
	}
	f.assertCalls()
}

func TestMetadataLintGitHubEscaping(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("GITHUB_WORKSPACE", dir)
	const name = "shot,100%0A.png"
	if err := os.WriteFile(filepath.Join(dir, name), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	err := writeLintAnnotations(&out, dir, metadata.LintReport{Issues: []metadata.LintIssue{
		{Path: name, Severity: "error", Code: "image_size", Message: "100% full\r\n::warning::next"},
		{Path: "bad\n::error::\x1b[2J.txt", Severity: "warning", Code: "unknown_file", Message: "Check this name."},
	}})
	if err != nil || !strings.HasPrefix(out.String(), "::error file=shot%2C100%250A.png,title=playship (image_size)::100%25 full%0D%0A::warning::next\n") ||
		strings.Count(out.String(), "\n") != 2 || strings.ContainsAny(out.String(), "\r\x1b") || strings.Contains(out.String(), "file=bad") {
		t.Fatalf("unsafe annotation: %q, %v", out.String(), err)
	}
}
