package metadata

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func lintNotes(t *testing.T, dir string, versions []string, languages ...string) LintReport {
	t.Helper()
	r, err := LintReleaseNotes(dir, versions, languages, nil)
	if err != nil || r.Errors+r.Warnings != len(r.Issues) || r.Notes == nil {
		t.Fatalf("unexpected report: %+v, %v", r, err)
	}
	return r
}

func TestLintNotesCountsWhatPublishReads(t *testing.T) {
	dir := t.TempDir()
	for name, value := range map[string]string{
		"en-US.txt":                           strings.Repeat("🍁", 500) + "\r\n\n",
		"whatsnew-fr-CA":                      strings.Repeat("é", 499) + "\nX\n",
		"de/changelogs/42.txt":                "private\n\xff",
		"de/changelogs/41.txt":                "bad\x00history",
		"de/changelogs/default.txt":           "good",
		"ja/changelogs/default.txt":           "First\n\x01",
		"it/changelogs/default.txt":           strings.Repeat("x", maxLintTextBytes+1),
		"it/changelogs/README.md":             "ignore",
		"es-ES/full_description.txt":          "listing",
		"es-ES/images/phoneScreenshots/1.png": "not a note",
	} {
		write(t, filepath.Join(dir, name), value)
	}
	r := lintNotes(t, dir, []string{"42"})
	if r.Errors != 4 || r.Warnings != 0 || !slices.Equal(r.Languages, []string{"de", "en-US", "fr-CA", "it", "ja"}) {
		t.Fatalf("unexpected checks: %+v", r)
	}
	requireIssue(t, r, "de/changelogs/42.txt", "invalid_utf8", "error")
	requireIssue(t, r, "whatsnew-fr-CA", "too_long", "error")
	requireIssue(t, r, "ja/changelogs/default.txt", "invalid_text", "error")
	requireIssue(t, r, "it/changelogs/default.txt", "too_long", "error")
	for _, issue := range r.Issues {
		if !strings.HasPrefix(issue.Path, "it/") && issue.Line != 2 {
			t.Errorf("wrong line: %+v", issue)
		}
	}
	data, err := json.Marshal(r)
	if err != nil || strings.ContainsAny(string(data), "🍁é") || strings.Contains(string(data), "private") ||
		!strings.Contains(string(data), `"path":"en-US.txt","characters":500`) ||
		!strings.Contains(string(data), `"path":"whatsnew-fr-CA","characters":501`) {
		t.Errorf("wrong counts or draft contents: %s, %v", data, err)
	}
}

func TestLintNotesCoverageAndVersionChoice(t *testing.T) {
	dir := t.TempDir()
	requireIssue(t, lintNotes(t, dir, nil), ".", "no_input", "error")
	write(t, filepath.Join(dir, "fr", "changelogs", "41.txt"), "Old")
	r := lintNotes(t, dir, []string{"42"})
	if r.Errors == 0 || len(r.Notes) != 0 {
		t.Fatalf("only historical notes: %+v", r)
	}
	write(t, filepath.Join(dir, "en-US.txt"), " \t\r\n")
	write(t, filepath.Join(dir, "es", "changelogs", "default.txt"), "Default")
	write(t, filepath.Join(dir, "es", "changelogs", "42.txt"), "New")
	r = lintNotes(t, dir, nil)
	requireIssue(t, r, "es/changelogs", "version_required", "error")
	if len(r.Notes) != 1 || r.Notes[0].Characters == nil || *r.Notes[0].Characters != 2 {
		t.Fatalf("guessed a build or changed whitespace: %+v", r.Notes)
	}
	r = lintNotes(t, dir, []string{"42"})
	requireIssue(t, r, "fr/changelogs", "missing_version", "warning")
	requireIssue(t, r, "en-US.txt", "empty_text", "warning")
	r = lintNotes(t, dir, []string{"42"}, "en-US", "fr", "ja")
	requireIssue(t, r, "en-US.txt", "empty_text", "error")
	requireIssue(t, r, "fr", "missing_language", "error")
	requireIssue(t, r, "ja", "missing_language", "error")
	if r.Warnings != 0 || r.Errors != 3 || !slices.Contains(r.Languages, "es") {
		t.Fatalf("required tags must not filter or duplicate diagnostics: %+v", r)
	}
	write(t, filepath.Join(dir, "fr.txt"), "Current")
	r = lintNotes(t, dir, []string{"43"}, "fr")
	if r.Errors != 0 || r.Warnings != 1 || len(r.Notes) != 3 || r.Notes[1].Path != "es/changelogs/default.txt" {
		t.Fatalf("expected default and flat notes: %+v", r)
	}
}

func TestLintNotesDistinguishesChangelogsFromOtherFolders(t *testing.T) {
	dir := t.TempDir()
	for _, file := range []string{"en-US.txt", "archive/42.txt", "assets/default.txt", "fr-CA/full_description.txt"} {
		write(t, filepath.Join(dir, file), "Draft")
	}
	if r := lintNotes(t, dir, []string{"42"}); len(r.Issues) != 0 {
		t.Errorf("unrelated input: %+v", r.Issues)
	}
	write(t, filepath.Join(dir, "de", "changelog", "42.txt"), "Wrong folder")
	write(t, filepath.Join(dir, "fr-CA", "changelogs", "default.md"), "Wrong extension")
	write(t, filepath.Join(dir, "it", "changelogs", "42.txt"), "Numbered")
	r := lintNotes(t, dir, nil, "it")
	requireIssue(t, r, "de/changelog", "unknown_file", "error")
	requireIssue(t, r, "fr-CA/changelogs/default.md", "unknown_file", "error")
	requireIssue(t, r, "it/changelogs", "version_required", "error")
	if len(r.Issues) != 3 {
		t.Errorf("one finding per cause expected: %+v", r.Issues)
	}
}

func TestLintNotesInvisibleTranslations(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "en-US.txt"), "\ufeff\r\n")
	write(t, filepath.Join(dir, "fr-CA.txt"), "\ufeff \t")
	write(t, filepath.Join(dir, "de.txt"), "\u200b\u200d")
	write(t, filepath.Join(dir, "ar.txt"), "\u200fخبر")
	write(t, filepath.Join(dir, "it.txt"), "\ufeff"+strings.Repeat("a", 500))
	r := lintNotes(t, dir, nil, "en-US", "ar", "de")
	requireIssue(t, r, "en-US.txt", "empty_text", "error")
	requireIssue(t, r, "fr-CA.txt", "empty_text", "warning")
	requireIssue(t, r, "de.txt", "empty_text", "error")
	requireIssue(t, r, "it.txt", "too_long", "error")
	if r.Errors != 3 || r.Warnings != 1 || len(r.Notes) != 5 {
		t.Fatalf("unexpected findings: %+v", r)
	}
	for i, count := range []int{4, 2, 1, 3, 501} {
		if n := r.Notes[i].Characters; n == nil || *n != count {
			t.Errorf("unexpected character count for %s, want %d", r.Notes[i].Path, count)
		}
	}
}

func TestLintNotesChecksReadabilityBeforeOverrides(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "de.txt", "nested"), "Not a regular file")
	write(t, filepath.Join(dir, "fr.txt"), "\xff")
	write(t, filepath.Join(dir, "es", "changelogs", "41.txt"), "Historic")
	r, err := LintReleaseNotes(dir, []string{"42"}, []string{"es"}, map[string]string{
		"fr": "Corrected", "de": "Replaced", "es": "Current",
	})
	if err != nil || r.Errors != 1 || r.Warnings != 0 || len(r.Notes) != 3 {
		t.Fatalf("unexpected override report: %+v, %v", r, err)
	}
	requireIssue(t, r, "de.txt", "unreadable", "error")
	for _, note := range r.Notes {
		if !note.Inline || note.Path != "" || note.Characters == nil {
			t.Errorf("unexpected source: %+v", note)
		}
	}
}

func TestLintNotesRejectsAmbiguityAndMistypedPaths(t *testing.T) {
	dir := t.TempDir()
	for _, file := range []string{
		"README.txt", "en-US.txt", "whatsnew-en-US", "fr-CA.txt", "whatsnew-fr-ca",
		"pt_BR/changelogs/default.txt", "es/Changelogs/42.txt", "en-US/42.txt",
		"it/changelogs/042.txt", "it/changelogs/42.TXT", "it/changelogs/0.txt",
		"it/changelogs/9223372036854775808.txt", "de/changelogs/42.md", "whatsnew-ja.txt",
	} {
		write(t, filepath.Join(dir, file), "Draft")
	}
	r := lintNotes(t, dir, []string{"42"})
	requireIssue(t, r, "whatsnew-en-US", "duplicate_language", "error")
	requireIssue(t, r, "whatsnew-fr-ca", "duplicate_language", "error")
	requireIssue(t, r, "pt_BR", "invalid_language", "error")
	for _, file := range []string{"es/Changelogs", "en-US/42.txt", "it/changelogs/042.txt", "it/changelogs/42.TXT",
		"it/changelogs/0.txt", "it/changelogs/9223372036854775808.txt", "de/changelogs/42.md", "whatsnew-ja.txt"} {
		requireIssue(t, r, file, "unknown_file", "error")
	}
}

func TestLintNotesRejectsSymlinksAndSpecialEntries(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(t.TempDir(), "outside")
	write(t, target, "Outside")
	write(t, filepath.Join(dir, "fr", "title.txt"), "Title")
	write(t, filepath.Join(dir, "es", "changelogs", "42.txt", "nested"), "text")
	if err := os.Symlink(target, filepath.Join(dir, "en.txt")); err != nil {
		t.Skip(err)
	}
	if err := os.Symlink(filepath.Dir(target), filepath.Join(dir, "fr", "changelogs")); err != nil {
		t.Fatal(err)
	}
	r := lintNotes(t, dir, []string{"42"})
	for _, name := range []string{"en.txt", "fr/changelogs", "es/changelogs/42.txt"} {
		requireIssue(t, r, name, "unreadable", "error")
	}
}
