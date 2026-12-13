package metadata

import (
	"bytes"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io/fs"
	"path"
	"slices"
	"strings"
)

// Play listing assets have stricter requirements than the general image
// upload endpoint. These checks apply only to lint, never to pull or push.
// https://support.google.com/googleplay/android-developer/answer/9866151
func (l *linter) images(base string) bool {
	entries, err := fs.ReadDir(l.root.FS(), base)
	if err != nil {
		l.unreadable(base)
		return true
	}
	counts := map[string]int{}
	screenshots := 0
	for _, e := range entries {
		file := e.Name()
		if strings.HasPrefix(file, ".") {
			continue
		}
		name := path.Join(base, file)
		if slices.Contains(ScreenshotTypes, file) {
			if !e.IsDir() {
				l.unreadable(name)
				continue
			}
			screenshots += l.screenshots(name, file)
			continue
		}
		if kind := singleImageKind(file); kind != "" {
			counts[kind]++
			l.image(name, kind)
		} else if e.IsDir() || looksLikeImage(file) {
			l.fail(name, "unknown_image", "Check the image type, capitalization and folder layout.")
		}
	}
	for kind, n := range counts {
		if n > 1 {
			l.fail(path.Join(base, kind), "image_count", fmt.Sprintf("Found %d files. Keep only one %s.", n, kind))
		}
	}
	// The minimum spans device types. A partial update can leave
	// screenshots for other devices on Play, so this is a warning.
	if screenshots == 1 {
		l.warn(base, "image_count", "Only one local screenshot. Check the minimum of two across devices.")
	}
	return len(counts) > 0 || screenshots > 0
}

func singleImageKind(file string) string {
	ext := path.Ext(file)
	kind := strings.TrimSuffix(file, ext)
	if isSingleImageType(kind) && ext == strings.ToLower(ext) {
		return kind
	}
	return ""
}

// Ignore auxiliary files such as README and notes, but report artwork
// that a push would silently skip.
func looksLikeImage(name string) bool {
	switch strings.ToLower(path.Ext(name)) {
	case ".gif", ".bmp", ".svg", ".tif", ".tiff", ".avif", ".ico", ".heic", ".heif":
		return true
	}
	return isImageFile(name)
}

func (l *linter) screenshots(base, kind string) int {
	entries, err := fs.ReadDir(l.root.FS(), base)
	if err != nil {
		l.unreadable(base)
		return 0
	}
	count := 0
	for _, e := range entries {
		file := e.Name()
		if !screenshotCandidate(file, e.IsDir()) {
			continue
		}
		if isImageFile(file) {
			// Push includes hidden files with an image extension too.
			count++
		}
		l.image(path.Join(base, file), kind)
	}
	if count > 8 {
		l.fail(base, "image_count", fmt.Sprintf("Found %d screenshots. The maximum per device type is 8.", count))
	}
	return count
}

// Directories named like screenshots are malformed inputs. Ordinary
// nested directories and supporting files are outside the listing.
func screenshotCandidate(file string, directory bool) bool {
	if isImageFile(file) {
		return true
	}
	return !directory && !strings.HasPrefix(file, ".") && !strings.EqualFold(file, "README") &&
		!strings.EqualFold(path.Ext(file), ".txt") && !strings.EqualFold(path.Ext(file), ".md")
}

func (l *linter) image(name, kind string) {
	if l.namesOnly {
		return
	}
	ext := strings.ToLower(path.Ext(name))
	if ext == ".jpeg" {
		ext = ".jpg"
	}
	if ext != ".png" && ext != ".jpg" {
		l.fail(name, "image_format", "Use PNG for icons and JPEG or PNG for other assets.")
		return
	}
	limit := int64(MaxImageUploadBytes)
	switch kind {
	case "icon":
		limit = 1 << 20
	case "phoneScreenshots":
		limit = 8 << 20
	}
	data, ok := l.read(name, limit, "image_size")
	if !ok {
		return
	}
	invalid := func() { l.fail(name, "invalid_image", "Cannot decode the complete image. Export it again.") }
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || (format != "png" && format != "jpeg") {
		invalid()
		return
	}
	if (format == "png" && ext != ".png") || (format == "jpeg" && ext != ".jpg") {
		l.fail(name, "image_extension", "File extension does not match its content.")
		return
	}
	if !l.dimensions(name, kind, cfg.Width, cfg.Height) {
		return
	}
	// Inspect the PNG IHDR after DecodeConfig has validated it. A fully
	// opaque RGBA image still has an alpha channel.
	if kind == "icon" {
		if format != "png" || len(data) < 26 || data[24] != 8 || data[25] != 6 {
			l.fail(name, "image_format", "Use a 32-bit RGBA PNG for the icon.")
			return
		}
	} else if format == "png" && (len(data) < 26 || data[24] != 8 || data[25] != 2) {
		l.fail(name, "image_format", "Use JPEG or a 24-bit RGB PNG without alpha.")
		return
	}
	// Decode one image at a time, only after bounding its dimensions.
	// Header checks alone cannot catch a truncated pixel stream.
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		invalid()
		return
	}
	if _, alpha := img.(*image.NRGBA); alpha && format == "png" && kind != "icon" {
		// An RGB PNG can include a tRNS transparency key.
		l.fail(name, "image_format", "Remove PNG transparency before uploading.")
	}
}

func (l *linter) dimensions(name, kind string, w, h int) bool {
	short, long := min(w, h), max(w, h)
	var want string
	switch kind {
	case "icon":
		if w != 512 || h != 512 {
			want = "512 × 512"
		}
	case "featureGraphic":
		if w != 1024 || h != 500 {
			want = "1024 × 500"
		}
	case "tvBanner":
		if w != 1280 || h != 720 {
			want = "1280 × 720"
		}
	case "wearScreenshots":
		if w != h || short < 384 || long > 3840 {
			want = "a square of 384–3840"
		}
	default:
		// Large-screen guidance allows tablet assets up to 7680px.
		maxSide := 3840
		tablet := kind == "sevenInchScreenshots" || kind == "tenInchScreenshots"
		if tablet {
			maxSide = 7680
		}
		if short < 320 || long > maxSide {
			want = fmt.Sprintf("320–%d per side", maxSide)
		} else if (kind == "phoneScreenshots" || tablet) && 10*long > 23*short {
			l.fail(name, "aspect_ratio", fmt.Sprintf("%d × %d exceeds the 2.3:1 maximum aspect ratio.", w, h))
			return false
		}
	}
	if want != "" {
		l.fail(name, "dimensions", fmt.Sprintf("Found %d × %d. Expected %s pixels.", w, h, want))
		return false
	}
	return true
}
