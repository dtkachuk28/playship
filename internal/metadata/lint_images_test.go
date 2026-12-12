package metadata

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"image"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

// Encode real pixels so truncating a file after its header tests the
// complete decode. A transparent pixel keeps PNG's alpha channel.
func lintImageBytes(t *testing.T, format string, w, h int) []byte {
	t.Helper()
	var b bytes.Buffer
	var err error
	if format == "jpg" {
		err = jpeg.Encode(&b, image.NewGray(image.Rect(0, 0, w, h)), nil)
	} else {
		img := image.NewNRGBA(image.Rect(0, 0, w, h))
		if format == "rgb" {
			for i := 3; i < len(img.Pix); i += 4 {
				img.Pix[i] = 255
			}
		}
		err = png.Encode(&b, img)
	}
	if err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestLintValidImageGroups(t *testing.T) {
	dir := t.TempDir()
	for path, data := range map[string][]byte{
		"icon.png":                 lintImageBytes(t, "rgba", 512, 512),
		"featureGraphic.jpg":       lintImageBytes(t, "jpg", 1024, 500),
		"tvBanner.png":             lintImageBytes(t, "rgb", 1280, 720),
		"phoneScreenshots/01.png":  lintImageBytes(t, "rgb", 320, 736),
		"phoneScreenshots/02.JPEG": lintImageBytes(t, "jpg", 736, 320),
		"wearScreenshots/1.png":    lintImageBytes(t, "rgb", 384, 384),
	} {
		write(t, filepath.Join(dir, "fr-CA", "images", path), string(data))
	}
	if r := lintFiles(t, dir, true, "fr-CA"); r.Errors != 0 || len(r.Languages) != 1 {
		t.Errorf("image-only listing rejected: %+v", r)
	}
	requireIssue(t, lintFiles(t, dir, false, "fr-CA"), "fr-CA", "missing_language", "error")
}

func TestLintImageFormatsAndDimensions(t *testing.T) {
	dir := t.TempDir()
	const base = "en-US/images/"
	upload := func(name string, data []byte) {
		write(t, filepath.Join(dir, base, name), string(data))
	}
	rgb := lintImageBytes(t, "rgb", 320, 640)
	upload("icon.png", lintImageBytes(t, "rgb", 512, 512))
	upload("featureGraphic.jpg", lintImageBytes(t, "jpg", 1024, 499))
	upload("tvBanner.png", lintImageBytes(t, "rgba", 1280, 720))
	upload("wearScreenshots/01.png", lintImageBytes(t, "rgb", 384, 385))
	upload("wearScreenshots/02.png", lintImageBytes(t, "rgb", 383, 383))
	upload("phoneScreenshots/01.png", lintImageBytes(t, "rgb", 320, 737))
	upload("phoneScreenshots/02.png", lintImageBytes(t, "rgb", 319, 420))
	upload("phoneScreenshots/03.jpg", rgb)
	upload("phoneScreenshots/04.png", rgb[:len(rgb)-25])
	upload("phoneScreenshots/05.png", []byte("private"))
	upload("phoneScreenshots/06.png", lintImageBytes(t, "rgba", 320, 640))
	upload("phoneScreenshots/07.gif", []byte("GIF89a"))
	// A valid header with absurd dimensions must fail before allocating pixels.
	huge := bytes.Clone(rgb)
	binary.BigEndian.PutUint32(huge[16:20], 1<<20)
	binary.BigEndian.PutUint32(huge[20:24], 1<<20)
	binary.BigEndian.PutUint32(huge[29:33], crc32.ChecksumIEEE(huge[12:29]))
	upload("phoneScreenshots/08.png", huge)
	upload("phoneScreenshots/09.webp", []byte("RIFF0000WEBPVP8 "))
	r := lintFiles(t, dir, true)
	for file, code := range map[string]string{
		"icon.png": "image_format", "featureGraphic.jpg": "dimensions", "tvBanner.png": "image_format",
		"wearScreenshots/01.png": "dimensions", "wearScreenshots/02.png": "dimensions",
		"phoneScreenshots/01.png": "aspect_ratio", "phoneScreenshots/02.png": "dimensions",
		"phoneScreenshots/03.jpg": "image_extension", "phoneScreenshots/04.png": "invalid_image",
		"phoneScreenshots/05.png": "invalid_image", "phoneScreenshots/06.png": "image_format",
		"phoneScreenshots/07.gif": "image_format", "phoneScreenshots/08.png": "dimensions",
		"phoneScreenshots/09.webp": "image_format",
	} {
		requireIssue(t, r, base+file, code, "error")
	}
}

func TestLintImageCountsAndSizes(t *testing.T) {
	dir := t.TempDir()
	const base = "en-US/images/"
	jpg := lintImageBytes(t, "jpg", 320, 640)
	for i := 1; i <= 9; i++ {
		write(t, filepath.Join(dir, base, "phoneScreenshots", fmt.Sprintf("%d.jpg", i)), string(jpg))
	}
	write(t, filepath.Join(dir, base, "icon.png"), string(lintImageBytes(t, "rgba", 512, 512)))
	write(t, filepath.Join(dir, base, "icon.jpg"), string(jpg))
	write(t, filepath.Join(dir, base, "phoneScreenshot", "example.png"), string(jpg))
	write(t, filepath.Join(dir, base, "video.png"), string(jpg))
	r := lintFiles(t, dir, true)
	requireIssue(t, r, base+"phoneScreenshots", "image_count", "error")
	requireIssue(t, r, base+"icon", "image_count", "error")
	requireIssue(t, r, base+"phoneScreenshot", "unknown_image", "error")
	requireIssue(t, r, base+"video.png", "unknown_image", "error")
}

func TestLintRejectsOversizedFilesBeforeDecoding(t *testing.T) {
	dir := t.TempDir()
	for file, limit := range map[string]int64{"icon.png": 1 << 20, "phoneScreenshots/1.jpg": 8 << 20, "featureGraphic.png": MaxImageUploadBytes} {
		name := "en-US/images/" + file
		dest := filepath.Join(dir, name)
		write(t, dest, "")
		if err := os.Truncate(dest, limit+1); err != nil {
			t.Fatal(err)
		}
		requireIssue(t, lintFiles(t, dir, true), name, "image_size", "error")
	}
}

func TestLintRejectsTransparencyInRGBPNG(t *testing.T) {
	// A tRNS chunk can make one color transparent without an alpha channel.
	rgb := lintImageBytes(t, "rgb", 1024, 500)
	chunk := []byte("\x00\x00\x00\x06tRNS\x00\x00\x00\x00\x00\x00")
	chunk = binary.BigEndian.AppendUint32(chunk, crc32.ChecksumIEEE(chunk[4:]))
	data := bytes.Join([][]byte{rgb[:33], chunk, rgb[33:]}, nil)
	dir := t.TempDir()
	const name = "en-US/images/featureGraphic.png"
	write(t, filepath.Join(dir, name), string(data))
	requireIssue(t, lintFiles(t, dir, true), name, "image_format", "error")
}

func TestLintChecksEveryScreenshotPushWouldRead(t *testing.T) {
	dir := t.TempDir()
	const prefix = "en-US/images/phoneScreenshots/"
	for _, name := range []string{".hidden.png", "01.jpgg", "notes.txt", ".DS_Store"} {
		write(t, filepath.Join(dir, prefix, name), "not image bytes")
	}
	files, err := LocalImageHashes(dir, "en-US", "phoneScreenshots")
	if err != nil || len(files) != 1 || filepath.Base(files[0].Path) != ".hidden.png" {
		t.Fatalf("push selection: %+v, %v", files, err)
	}
	report := lintFiles(t, dir, true)
	requireIssue(t, report, prefix+".hidden.png", "invalid_image", "error")
	requireIssue(t, report, prefix+"01.jpgg", "image_format", "error")
	requireIssue(t, report, "en-US/images", "image_count", "warning")
	if report.Errors != 2 {
		t.Errorf("unexpected file selection: %+v", report)
	}
}

func TestLintScreenshotMinimumAcrossDeviceTypes(t *testing.T) {
	dir := t.TempDir()
	image := string(lintImageBytes(t, "jpg", 1920, 1080))
	write(t, filepath.Join(dir, "en-US/images/phoneScreenshots/1.jpg"), image)
	write(t, filepath.Join(dir, "en-US/images/tenInchScreenshots/1.jpg"), image)
	write(t, filepath.Join(dir, "fr-CA/images/sevenInchScreenshots/1.jpg"), image)
	write(t, filepath.Join(dir, "fr-CA/images/featureGraphic.jpg"), string(lintImageBytes(t, "jpg", 1024, 500)))
	r := lintFiles(t, dir, true)
	requireIssue(t, r, "fr-CA/images", "image_count", "warning")
	if len(r.Issues) != 1 {
		t.Errorf("expected a warning only for the language with one screenshot: %+v", r)
	}
}
