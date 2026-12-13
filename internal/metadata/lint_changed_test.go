package metadata

import (
	"os"
	"path/filepath"
	"testing"
)

func TestChangedListingCandidates(t *testing.T) {
	for _, tc := range []struct {
		name   string
		images bool
		want   string
	}{
		{"en-US/title.txt", false, "en-US"},
		{"en-US/Title.TXT", false, "en-US"},
		{"en-US/extra\nfr-CA.txt", false, "en-US"},
		{"pt_BR/short_description.txt", false, "pt_BR"},
		{"title.txt", false, "title.txt"},
		{"fr-CA", false, "fr-CA"},
		{"de-DE/changelogs/41.txt", true, ""},
		{"de-DE/README.md", true, ""},
		{"de-DE/images/icon.png", false, ""},
		{"de-DE/icon.png", true, "de-DE"},
		{"de-DE/images/featureGraphic.jpg", true, "de-DE"},
		{"de-DE/images/icon.invalid", true, "de-DE"},
		{"de-DE/images/phoneScreenshots/.hidden.png", true, "de-DE"},
		{"de-DE/images/phoneScreenshots/README", true, ""},
		{"de-DE/images/phoneScreenshots/notes.md", true, ""},
		{"de-DE/images/phoneScreenshots/01.bmp", true, "de-DE"},
		{"de-DE/images/phoneScreenshots/subdir/01.png", true, ""},
		{"de-DE/images/phoneScreenshots/01.png/source.png", true, "de-DE"},
		{"de-DE/images/unknown/01.png", true, "de-DE"},
		{"de-DE/Images/icon.png", true, "de-DE"},
		{"de-DE/images/.gitkeep", true, ""},
	} {
		if got := changedListing(tc.name, tc.images); got != tc.want {
			t.Errorf("changedListing(%q, %t) = %q, want %q", tc.name, tc.images, got, tc.want)
		}
	}
}

func TestLintChangedAliasRequiresListingInput(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "en-US", "images", ".gitkeep"), "")
	write(t, filepath.Join(dir, "en-US", "images", "phoneScreenshots", "README.md"), "Notes")
	write(t, filepath.Join(dir, "de-DE", "images", "phoneScreenshots", "01.png"), "Unrelated broken screenshot")
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	// Simulate the differently capitalized additions even on macOS,
	// where both names might not be able to exist simultaneously.
	l := linter{root: root}
	seen := make(map[string]string)
	l.recordUnchangedAliases(entries, true, map[string]bool{"en-us": true, "de-de": true}, seen)
	if len(seen) != 1 || seen["de-de"] != "de-DE" || len(l.report.Issues) != 0 {
		t.Fatalf("unexpected collisions or diagnostics: %v, %+v", seen, l.report)
	}
}

func TestLintChangedLanguageConflictsWithUnchangedFolder(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "en-US", "title.txt"), "An unchanged partial listing")
	if _, err := os.Stat(filepath.Join(dir, "en-us")); err == nil {
		t.Skip("case-insensitive file system")
	}
	write(t, filepath.Join(dir, "en-us", "title.txt"), "New")
	r, err := lint(dir, false, nil, map[string]bool{"en-us": true})
	if err != nil || len(r.Languages) != 1 || r.Languages[0] != "en-us" || r.Warnings != 2 {
		t.Fatalf("unexpected scope: %+v, %v", r, err)
	}
	requireIssue(t, r, "en-us", "duplicate_language", "error")
}
