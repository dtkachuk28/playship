package metadata

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestListingRoundTrip(t *testing.T) {
	dir := t.TempDir()
	in := Listing{Language: "en-US", Fields: map[string]string{
		"title":            "My App",
		"shortDescription": "Short",
		"fullDescription":  "Line one\n\nLine two",
		"video":            "",
	}}
	if err := WriteListing(dir, in); err != nil {
		t.Fatal(err)
	}
	got, err := ReadListings(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, []Listing{in}) {
		t.Errorf("got %+v, want %+v", got, in)
	}
}

func TestPullChecksEffectiveWritePermission(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "fr-CA", "title.txt")
	write(t, path, "Draft")
	// A write bit for the group does not grant the owner write access.
	if err := os.Chmod(path, 0o464); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, 0o644) })
	if f, err := os.OpenFile(path, os.O_WRONLY, 0); err == nil {
		f.Close()
		t.Skip("this filesystem or user does not enforce owner write permission")
	} else if !os.IsPermission(err) {
		t.Fatal(err)
	}
	if err := CheckPullTargets(dir, []string{"fr-CA"}, false); err == nil {
		t.Error("accepted a file the owner cannot write")
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != "Draft" {
		t.Errorf("draft changed: %q, %v", got, err)
	}
}

func TestPullRefusesReadOnlyListingFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "fr-CA", "title.txt")
	write(t, path, "Draft")
	if err := os.Chmod(path, 0o444); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, 0o644) })
	l := Listing{Language: "fr-CA", Fields: map[string]string{"title": "New"}}
	if err := CheckPullTargets(dir, []string{l.Language}, false); err == nil {
		t.Error("accepted a read-only title")
	}
	if err := WriteListing(dir, l); err == nil {
		t.Error("replaced a read-only title")
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != "Draft" {
		t.Errorf("draft changed: %q, %v", got, err)
	}
}

func TestReadListingsOnlyReturnsPresentFields(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "de-DE", "title.txt"), "Meine App\n")
	write(t, filepath.Join(dir, "en-US", "title.txt"), "My App\r\n")
	write(t, filepath.Join(dir, "en-US", "short_description.txt"), "Short")
	write(t, filepath.Join(dir, "fr-FR", "changelogs", "1.txt"), "notes only, no listing")
	write(t, filepath.Join(dir, "images", "title.txt"), "not a language directory")
	write(t, filepath.Join(dir, "README.md"), "ignored")

	got, err := ReadListings(dir)
	if err != nil {
		t.Fatal(err)
	}
	want := []Listing{
		{Language: "de-DE", Fields: map[string]string{"title": "Meine App"}},
		{Language: "en-US", Fields: map[string]string{"title": "My App", "shortDescription": "Short"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v\nwant %+v", got, want)
	}
}

func TestReadReleaseNotes(t *testing.T) {
	t.Run("flat files", func(t *testing.T) {
		dir := t.TempDir()
		write(t, filepath.Join(dir, "en-US.txt"), "Bug fixes\n")
		write(t, filepath.Join(dir, "de-DE.txt"), "Fehlerbehebungen")
		write(t, filepath.Join(dir, "notes.md"), "ignored")
		got, err := ReadReleaseNotes(dir, []string{"42"})
		if err != nil {
			t.Fatal(err)
		}
		want := []Note{{"de-DE", "Fehlerbehebungen"}, {"en-US", "Bug fixes"}}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("got %+v, want %+v", got, want)
		}
	})
	t.Run("whatsnew files of the upload-google-play action", func(t *testing.T) {
		dir := t.TempDir()
		write(t, filepath.Join(dir, "whatsnew-en-US"), "Bug fixes\n")
		write(t, filepath.Join(dir, "whatsnew-ja-JP"), "バグ修正")
		write(t, filepath.Join(dir, "whatsnew-"), "no language")
		write(t, filepath.Join(dir, "whatsnew-not a language"), "ignored")
		got, err := ReadReleaseNotes(dir, []string{"42"})
		if err != nil {
			t.Fatal(err)
		}
		want := []Note{{"en-US", "Bug fixes"}, {"ja-JP", "バグ修正"}}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("got %+v, want %+v", got, want)
		}
	})
	t.Run("changelogs prefer the version code", func(t *testing.T) {
		dir := t.TempDir()
		write(t, filepath.Join(dir, "en-US", "changelogs", "42.txt"), "For 42")
		write(t, filepath.Join(dir, "en-US", "changelogs", "default.txt"), "Default")
		write(t, filepath.Join(dir, "de-DE", "changelogs", "default.txt"), "Standard")
		write(t, filepath.Join(dir, "fr-FR", "changelogs", "41.txt"), "Other version")
		got, err := ReadReleaseNotes(dir, []string{"42"})
		if err != nil {
			t.Fatal(err)
		}
		want := []Note{{"de-DE", "Standard"}, {"en-US", "For 42"}}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("got %+v, want %+v", got, want)
		}
	})
	t.Run("empty directory is an error", func(t *testing.T) {
		if _, err := ReadReleaseNotes(t.TempDir(), []string{"42"}); err == nil {
			t.Error("expected an error")
		}
	})
}

func TestCheckReleaseNotes(t *testing.T) {
	for file, valid := range map[string]bool{
		"en-US.txt":                     true,
		"whatsnew-fr":                   true,
		"de/changelogs/default.txt":     true,
		"ja/changelogs/42.txt":          true,
		"en-US/changelogs/previous.txt": false,
		"fr/title.txt":                  false,
	} {
		dir := t.TempDir()
		write(t, filepath.Join(dir, file), "Release notes")
		if err := CheckReleaseNotes(dir); (err == nil) != valid {
			t.Errorf("CheckReleaseNotes with %s returned %v, want valid=%v", file, err, valid)
		}
	}
}

func TestWriteListingRejectsUnsafeLanguage(t *testing.T) {
	dir := t.TempDir()
	for _, lang := range []string{"../up", "en-US/../../up", "/abs", "", ".", "en US"} {
		err := WriteListing(dir, Listing{Language: lang, Fields: map[string]string{"title": "x"}})
		if err == nil {
			t.Errorf("WriteListing(%q) succeeded, want an error", lang)
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 0 {
		t.Errorf("directory should be untouched: %v, %v", entries, err)
	}
}
