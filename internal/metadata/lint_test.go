package metadata

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func lintFiles(t *testing.T, dir string, images bool, only ...string) LintReport {
	t.Helper()
	report, err := Lint(dir, images, only...)
	if err != nil {
		t.Fatal(err)
	}
	if report.Errors+report.Warnings != len(report.Issues) {
		t.Fatalf("bad totals: %+v", report)
	}
	return report
}

func requireIssue(t *testing.T, r LintReport, path, code, severity string) {
	t.Helper()
	for _, issue := range r.Issues {
		if issue.Path == path && issue.Code == code && issue.Severity == severity && issue.Message != "" {
			return
		}
	}
	t.Errorf("missing %s %q for %s in %+v", severity, code, path, r.Issues)
}

func TestLintCountsCharactersInTheTextPushReads(t *testing.T) {
	dir := t.TempDir()
	for file, limit := range map[string]int{"title.txt": 30, "short_description.txt": 80, "full_description.txt": 4000} {
		write(t, filepath.Join(dir, "en-US", file), strings.Repeat("福", limit)+"\r\n\n")
		write(t, filepath.Join(dir, "fr-CA", file), strings.Repeat("é", limit+1)+"\r\n")
	}
	write(t, filepath.Join(dir, "en-US", "video.txt"), "\n")
	if r := lintFiles(t, dir, false, "en-US"); len(r.Issues) > 0 {
		t.Fatalf("boundary values rejected: %+v", r)
	}
	r := lintFiles(t, dir, false)
	if r.Errors != 3 || r.Warnings != 0 {
		t.Errorf("extra issues: %+v", r)
	}
	for _, name := range []string{"title.txt", "short_description.txt", "full_description.txt"} {
		requireIssue(t, r, "fr-CA/"+name, "too_long", "error")
	}
	encoded, _ := json.Marshal(r)
	if strings.Contains(string(encoded), "é") || strings.Contains(string(encoded), "福") {
		t.Errorf("report contains original text: %s", encoded)
	}
}

func TestLintOffendingTextLine(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "en-US", "title.txt"), strings.Repeat("福", 28)+"\nAB\nC")
	write(t, filepath.Join(dir, "en-US", "short_description.txt"), "valid replacement \uFFFD\r\nsecond\n\x01")
	write(t, filepath.Join(dir, "en-US", "full_description.txt"), "\x00\n\xff")
	r := lintFiles(t, dir, false)
	want := map[string]int{"too_long": 2, "invalid_text": 3, "invalid_utf8": 2}
	if len(r.Issues) != len(want) {
		t.Fatalf("unexpected findings: %+v", r)
	}
	for _, issue := range r.Issues {
		if line, ok := want[issue.Code]; !ok || issue.Line != line {
			t.Errorf("unexpected location: %+v, want line %d", issue, line)
		}
		delete(want, issue.Code)
	}
	data, err := json.Marshal(r)
	if err != nil || strings.Contains(strings.ToLower(string(data)), `"line":`) {
		t.Errorf("annotation locations changed the JSON report: %v, %s", err, data)
	}
}

func TestLintPartialAndMalformedListings(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "en-US", "title.txt"), " \n")
	write(t, filepath.Join(dir, "en-US", "short_description.txt"), "\xff")
	write(t, filepath.Join(dir, "en-US", "full_description.txt"), "private\x00text")
	write(t, filepath.Join(dir, "de-DE", "title.txt"), "Titel")
	write(t, filepath.Join(dir, "de-DE", "short-description.txt"), "Kurz")
	write(t, filepath.Join(dir, "pt_BR", "title.txt"), "Nome")
	write(t, filepath.Join(dir, "fr-CA", "changelogs", "42.txt"), "notes")
	write(t, filepath.Join(dir, "whatsnew-fr-CA"), "other notes")
	write(t, filepath.Join(dir, ".git", "title.txt"), "ignored")
	r := lintFiles(t, dir, false)
	requireIssue(t, r, "en-US/title.txt", "empty_text", "warning")
	requireIssue(t, r, "en-US/short_description.txt", "invalid_utf8", "error")
	requireIssue(t, r, "en-US/full_description.txt", "invalid_text", "error")
	requireIssue(t, r, "de-DE/short-description.txt", "unknown_file", "error")
	requireIssue(t, r, "de-DE/short_description.txt", "missing_text", "warning")
	requireIssue(t, r, "de-DE/full_description.txt", "missing_text", "warning")
	requireIssue(t, r, "pt_BR", "invalid_language", "error")
	if len(r.Issues) != 7 || !reflect.DeepEqual(r, lintFiles(t, dir, false)) {
		t.Fatalf("unexpected or unstable report: %+v", r)
	}
	scoped := lintFiles(t, dir, false, "de-DE", "fr-CA", "en-us", "es-ES")
	for _, name := range []string{"fr-CA", "en-us", "es-ES"} {
		requireIssue(t, scoped, name, "missing_language", "error")
	}
	for _, issue := range scoped.Issues {
		if strings.HasPrefix(issue.Path, "en-US") || strings.HasPrefix(issue.Path, "pt_BR") {
			t.Errorf("leaked unselected path: %+v", issue)
		}
	}
}

func TestLintRejectsEmptyAndUnreadableInputs(t *testing.T) {
	dir := t.TempDir()
	requireIssue(t, lintFiles(t, dir, false), ".", "no_input", "error")
	if _, err := Lint(filepath.Join(dir, "absent"), false); err == nil {
		t.Error("absent directory must be a usage error")
	}
	if err := os.MkdirAll(filepath.Join(dir, "en-US", "title.txt"), 0o755); err != nil {
		t.Fatal(err)
	}
	requireIssue(t, lintFiles(t, dir, false), "en-US/title.txt", "unreadable", "error")
	write(t, filepath.Join(dir, "en-US", "short_description.txt"), strings.Repeat("s", 1<<20))
	if r := lintFiles(t, dir, false); r.Errors < 2 {
		t.Fatalf("oversized file escaped validation: %+v", r)
	}
}

func TestLintDoesNotFollowLinks(t *testing.T) {
	dir, outside := t.TempDir(), t.TempDir()
	write(t, filepath.Join(outside, "private.txt"), "private string")
	symlink(t, filepath.Join(outside, "private.txt"), filepath.Join(dir, "en-US", "title.txt"))
	symlink(t, outside, filepath.Join(dir, "en-US", "images"))
	symlink(t, outside, filepath.Join(dir, "de-DE"))
	symlink(t, filepath.Join(outside, "private.txt"), filepath.Join(dir, "fr-CA", "images", "phoneScreenshots", "1.png"))
	r := lintFiles(t, dir, true)
	for _, name := range []string{"en-US/title.txt", "en-US/images", "de-DE", "fr-CA/images/phoneScreenshots/1.png"} {
		requireIssue(t, r, name, "unreadable", "error")
	}
	encoded, _ := json.Marshal(r)
	if strings.Contains(string(encoded), "private") || strings.Contains(string(encoded), outside) {
		t.Errorf("report disclosed linked data: %s", encoded)
	}
}

func TestLintVideoLinks(t *testing.T) {
	dir := t.TempDir()
	for value, valid := range map[string]bool{
		"": true, "https://www.youtube.com/watch?v=aBc12D_-34Z": true,
		"https://youtu.be/aBc12D_-34Z": true, "https://youtube.com/shorts/aBc12D_-34Z": true,
		"https://example.com/watch?v=aBc12D_-34Z": false, "https://youtube.com.evil.invalid/watch?v=abc": false,
		"https://youtube.com/playlist?list=123": false, "https://youtube.com/channel/name": false,
		"https://youtube.com/watch?v=aBc12D_-34Z&t=20": false, "https://youtube.com/watch?v=": false, "not a URL": false,
		"https://youtube.com/watch?v=abc": false, "https://youtu.be/abcdefghijklm": false,
		"https://youtube.com/watch?v=aBc12D_-34Z#t=20": false,
		"https://youtube.com/@aBc12D_-34Z":             false,
	} {
		write(t, filepath.Join(dir, "en-US", "video.txt"), value+"\n")
		r := lintFiles(t, dir, false)
		if valid && r.Errors != 0 {
			t.Errorf("rejected %q: %+v", value, r)
		}
		if !valid {
			requireIssue(t, r, "en-US/video.txt", "invalid_video", "error")
		}
	}
}

func TestLintLengthIncludesSpaces(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "en-US", "title.txt"), strings.Repeat(" ", 31))
	requireIssue(t, lintFiles(t, dir, false), "en-US/title.txt", "too_long", "error")
}
