package metadata

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// symlink makes a symbolic link, or skips the test where the system does
// not let an ordinary user make one (Windows without developer mode).
func symlink(t *testing.T, target, link string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		if runtime.GOOS == "windows" {
			t.Skipf("cannot make symbolic links here: %v", err)
		}
		t.Fatal(err)
	}
}

// A metadata directory can come from anywhere, such as a cloned
// repository. What push reads is sent to Google Play, so a link that points
// outside the directory must not be followed.
func TestReadingRefusesLinksOutOfTheDirectory(t *testing.T) {
	outside := t.TempDir()
	write(t, filepath.Join(outside, "secret.txt"), "private")
	write(t, filepath.Join(outside, "shot.png"), string(pngA))

	dir := t.TempDir()
	write(t, filepath.Join(dir, "en-US", "short_description.txt"), "Short")
	symlink(t, filepath.Join(outside, "secret.txt"), filepath.Join(dir, "en-US", "title.txt"))
	if _, err := ReadListings(dir); err == nil || !strings.Contains(err.Error(), "not a regular file") {
		t.Errorf("ReadListings with a linked title: err = %v", err)
	}

	notes := t.TempDir()
	symlink(t, filepath.Join(outside, "secret.txt"), filepath.Join(notes, "en-US.txt"))
	if _, err := ReadReleaseNotes(notes, nil); err == nil {
		t.Error("ReadReleaseNotes read a linked file")
	}
	if err := CheckReleaseNotes(notes); err == nil {
		t.Error("CheckReleaseNotes accepted a linked file")
	}

	// A linked screenshot, and a linked screenshot directory.
	images := t.TempDir()
	symlink(t, filepath.Join(outside, "shot.png"), filepath.Join(images, "en-US", "images", "phoneScreenshots", "01.png"))
	if _, err := LocalImages(images, "en-US", "phoneScreenshots"); err == nil {
		t.Error("LocalImages read a linked screenshot")
	}
	if _, err := LocalImageHashes(images, "en-US", "phoneScreenshots"); err == nil {
		t.Error("LocalImageHashes read a linked screenshot")
	}
	symlink(t, outside, filepath.Join(images, "en-US", "images", "tenInchScreenshots"))
	if files, err := LocalImages(images, "en-US", "tenInchScreenshots"); err == nil {
		t.Errorf("LocalImages read through a linked directory: %v", names(files))
	}
}

// The images read are the bytes that were hashed.
func TestLocalImagesKeepTheirContent(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "en-US", "images", "icon.png"), string(pngA))
	files, err := LocalImages(dir, "en-US", "icon")
	if err != nil || len(files) != 1 || string(files[0].Data) != string(pngA) || files[0].SHA256 != sum(pngA) {
		t.Fatalf("files = %+v, err %v", files, err)
	}
}

// Pull writes into a directory that may hold links; nothing outside it may
// be overwritten or removed.
func TestWritingStaysInTheDirectory(t *testing.T) {
	outside := t.TempDir()
	victim := filepath.Join(outside, "keep.png")
	write(t, victim, string(pngB))
	note := filepath.Join(outside, "notes.txt")
	write(t, note, "mine")

	dir := t.TempDir()
	symlink(t, outside, filepath.Join(dir, "en-US", "images", "phoneScreenshots"))
	if _, err := WriteImages(dir, "en-US", "phoneScreenshots", [][]byte{pngA}); err == nil {
		t.Error("WriteImages wrote through a linked directory")
	}
	if data, err := os.ReadFile(victim); err != nil || string(data) != string(pngB) {
		t.Errorf("a file outside the directory was changed: %q, %v", data, err)
	}

	symlink(t, note, filepath.Join(dir, "de-DE", "title.txt"))
	if err := WriteListing(dir, Listing{Language: "de-DE", Fields: map[string]string{"title": "Titel"}}); err == nil {
		t.Error("WriteListing wrote through a link")
	}
	if data, _ := os.ReadFile(note); string(data) != "mine" {
		t.Errorf("a file outside the directory was overwritten: %q", data)
	}
}
