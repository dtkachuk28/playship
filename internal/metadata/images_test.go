package metadata

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// Minimal byte strings that are recognised as each image format.
var (
	pngA  = []byte("\x89PNG\r\n\x1a\nimage-a")
	pngB  = []byte("\x89PNG\r\n\x1a\nimage-b")
	jpegC = []byte("\xff\xd8\xffimage-c")
)

func sum(data []byte) string {
	h := sha256.Sum256(data)
	return hex.EncodeToString(h[:])
}

func names(files []ImageFile) []string {
	out := make([]string, len(files))
	for i, f := range files {
		out[i] = filepath.Base(f.Path)
	}
	return out
}

func TestImageTypesMatchTheAPI(t *testing.T) {
	want := []string{"phoneScreenshots", "sevenInchScreenshots", "tenInchScreenshots", "tvScreenshots", "wearScreenshots", "icon", "featureGraphic", "tvBanner"}
	if got := ImageTypes(); !reflect.DeepEqual(got, want) {
		t.Errorf("ImageTypes = %v", got)
	}
}

func TestLocalImagesOrderAndHashes(t *testing.T) {
	dir := t.TempDir()
	shots := filepath.Join(dir, "en-US", "images", "phoneScreenshots")
	for name, data := range map[string][]byte{"10.png": pngB, "2.png": pngA, "1_home.jpg": jpegC, "zz.png": pngA, "notes.txt": []byte("not an image")} {
		write(t, filepath.Join(shots, name), string(data))
	}
	if err := os.MkdirAll(filepath.Join(shots, "drafts"), 0o755); err != nil {
		t.Fatal(err)
	}

	files, err := LocalImages(dir, "en-US", "phoneScreenshots")
	if err != nil {
		t.Fatal(err)
	}
	// Numbers sort numerically, unnumbered names come last, non-images are ignored.
	if got := names(files); !reflect.DeepEqual(got, []string{"1_home.jpg", "2.png", "10.png", "zz.png"}) {
		t.Errorf("order = %v", got)
	}
	if files[0].ContentType != "image/jpeg" || files[0].SHA256 != sum(jpegC) || files[1].SHA256 != sum(pngA) {
		t.Errorf("files = %+v", files[:2])
	}
	hashes, err := LocalImageHashes(dir, "en-US", "phoneScreenshots")
	if err != nil {
		t.Fatal(err)
	}
	for i := range files {
		if sum(files[i].Data) != files[i].SHA256 {
			t.Fatalf("upload bytes do not match hash for %s", files[i].Path)
		}
		files[i].Data = nil
	}
	if !reflect.DeepEqual(hashes, files) {
		t.Fatal("preview must return the same hashes in upload order without retaining the image data")
	}
}

func TestLocalImageHashesRespectUploadLimits(t *testing.T) {
	dir := t.TempDir()
	icon := filepath.Join(dir, "en-US", "images", "icon.png")
	write(t, icon, "")
	if err := os.Truncate(icon, MaxImageUploadBytes+1); err != nil {
		t.Fatal(err)
	}
	for _, load := range []func(string, string, string) ([]ImageFile, error){LocalImageHashes, LocalImages} {
		if _, err := load(dir, "en-US", "icon"); err == nil || !strings.Contains(err.Error(), "upload limit") {
			t.Errorf("oversized image: %v", err)
		}
	}
}

func TestLocalImagesSingleTypes(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "en-US", "images", "icon.png"), string(pngA))

	files, err := LocalImages(dir, "en-US", "icon")
	if err != nil || len(files) != 1 || filepath.Base(files[0].Path) != "icon.png" {
		t.Fatalf("icon = %+v, %v", files, err)
	}
	// Nothing on disk is not an error.
	for _, imageType := range []string{"featureGraphic", "tvScreenshots"} {
		if files, err := LocalImages(dir, "en-US", imageType); err != nil || len(files) != 0 {
			t.Errorf("%s = %+v, %v", imageType, files, err)
		}
	}
	// Two candidates for a one-image type is ambiguous.
	write(t, filepath.Join(dir, "en-US", "images", "icon.jpg"), string(jpegC))
	if _, err := LocalImages(dir, "en-US", "icon"); err == nil || !strings.Contains(err.Error(), "takes one image") {
		t.Errorf("err = %v", err)
	}
}

func TestWriteImagesMirrorsExactly(t *testing.T) {
	dir := t.TempDir()
	shots := filepath.Join(dir, "en-US", "images", "phoneScreenshots")
	// Left over from an earlier pull, plus a file that is not ours to touch.
	for _, name := range []string{"01.png", "02.png", "03.png", "old-name.jpg"} {
		write(t, filepath.Join(shots, name), string(pngB))
	}
	write(t, filepath.Join(shots, "README.txt"), "keep me")

	paths, err := WriteImages(dir, "en-US", "phoneScreenshots", [][]byte{pngA, jpegC})
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) != 2 || filepath.Base(paths[0]) != "01.png" || filepath.Base(paths[1]) != "02.jpg" {
		t.Errorf("paths = %v", paths)
	}
	entries, _ := os.ReadDir(shots)
	var got []string
	for _, e := range entries {
		got = append(got, e.Name())
	}
	if !reflect.DeepEqual(got, []string{"01.png", "02.jpg", "README.txt"}) {
		t.Errorf("directory = %v", got)
	}
	files, err := LocalImages(dir, "en-US", "phoneScreenshots")
	if err != nil || len(files) != 2 || files[0].SHA256 != sum(pngA) || files[1].SHA256 != sum(jpegC) {
		t.Errorf("round trip = %+v, %v", files, err)
	}

	// No images on Google Play means none on disk.
	if _, err := WriteImages(dir, "en-US", "phoneScreenshots", nil); err != nil {
		t.Fatal(err)
	}
	if files, _ := LocalImages(dir, "en-US", "phoneScreenshots"); len(files) != 0 {
		t.Errorf("images left behind: %v", names(files))
	}
	if _, err := os.Stat(filepath.Join(shots, "README.txt")); err != nil {
		t.Error("a non-image file was removed")
	}
}

func TestWriteImagesSingleTypeReplacesOtherFormat(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "en-US", "images", "icon.jpg"), string(jpegC))
	if _, err := WriteImages(dir, "en-US", "icon", [][]byte{pngA}); err != nil {
		t.Fatal(err)
	}
	files, err := LocalImages(dir, "en-US", "icon")
	if err != nil || len(files) != 1 || filepath.Base(files[0].Path) != "icon.png" {
		t.Errorf("icon = %v, %v", names(files), err)
	}
}

func TestWriteImagesChecksWholeGroupBeforeRemoval(t *testing.T) {
	dir := t.TempDir()
	base := filepath.Join(dir, "en-US", "images")
	shots := filepath.Join(base, "phoneScreenshots")
	draft := filepath.Join(shots, "01.png")
	write(t, draft, string(pngA))
	for _, tc := range []struct{ kind, path string }{
		{"icon", filepath.Join(base, "icon.png")},
		{"phoneScreenshots", filepath.Join(shots, "02.png")},
	} {
		if err := os.Mkdir(tc.path, 0o755); err != nil {
			t.Fatal(err)
		}
		if _, err := WriteImages(dir, "en-US", tc.kind, nil); err == nil {
			t.Errorf("accepted directory at %s", tc.path)
		}
		if info, err := os.Stat(tc.path); err != nil || !info.IsDir() {
			t.Errorf("expected directory at %s: %v", tc.path, err)
		}
	}
	if got, err := os.ReadFile(draft); err != nil || string(got) != string(pngA) {
		t.Errorf("removed an earlier screenshot: %q, %v", got, err)
	}
}

func TestWriteImagesRejectsBadInput(t *testing.T) {
	dir := t.TempDir()
	tests := []struct {
		name, language, imageType string
		images                    [][]byte
	}{
		{"unsafe language", "../up", "icon", [][]byte{pngA}},
		{"unknown type", "en-US", "../../etc", [][]byte{pngA}},
		{"two icons", "en-US", "icon", [][]byte{pngA, pngB}},
		{"not an image", "en-US", "phoneScreenshots", [][]byte{[]byte("<html>")}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := WriteImages(dir, tt.language, tt.imageType, tt.images); err == nil {
				t.Error("expected an error")
			}
		})
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Errorf("nothing should have been written: %v", entries)
	}
}
