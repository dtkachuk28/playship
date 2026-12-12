package metadata

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// Store images live next to the listing text, in the layout fastlane supply
// uses:
//
//	<dir>/<language>/images/icon.png
//	<dir>/<language>/images/featureGraphic.png
//	<dir>/<language>/images/tvBanner.png
//	<dir>/<language>/images/phoneScreenshots/01.png
//	<dir>/<language>/images/phoneScreenshots/02.png
//	<dir>/<language>/images/tenInchScreenshots/...
//
// Types that hold one image are a single file named after the type; types
// that hold several are a directory whose files are uploaded in name order.

// MaxImageUploadBytes is the limit for edits.images.upload.
const MaxImageUploadBytes = 15 << 20

// ScreenshotTypes are the image types that hold several images.
var ScreenshotTypes = []string{"phoneScreenshots", "sevenInchScreenshots", "tenInchScreenshots", "tvScreenshots", "wearScreenshots"}

// SingleImageTypes are the image types that hold exactly one image.
var SingleImageTypes = []string{"icon", "featureGraphic", "tvBanner"}

// ImageTypes returns every AppImageType accepted by edits.images, in the
// API's order.
func ImageTypes() []string {
	return append(append([]string{}, ScreenshotTypes...), SingleImageTypes...)
}

func isSingleImageType(imageType string) bool {
	for _, t := range SingleImageTypes {
		if t == imageType {
			return true
		}
	}
	return false
}

func validImageType(imageType string) bool {
	for _, t := range ImageTypes() {
		if t == imageType {
			return true
		}
	}
	return false
}

// ImageContentTypes maps the file extensions playship reads to their media
// types.
var ImageContentTypes = map[string]string{
	".png":  "image/png",
	".jpg":  "image/jpeg",
	".jpeg": "image/jpeg",
	".webp": "image/webp",
}

// extensionFor picks a file extension from image bytes.
func extensionFor(data []byte) (string, error) {
	switch ct := http.DetectContentType(data); ct {
	case "image/png":
		return ".png", nil
	case "image/jpeg":
		return ".jpg", nil
	case "image/webp":
		return ".webp", nil
	default:
		return "", fmt.Errorf("unsupported image format %s", ct)
	}
}

func isImageFile(name string) bool {
	_, ok := ImageContentTypes[strings.ToLower(filepath.Ext(name))]
	return ok
}

// ImageFile is one image on disk.
type ImageFile struct {
	Path        string
	ContentType string
	// SHA256 is the hex digest of the file, comparable with the sha256
	// field of the API's Image resource.
	SHA256 string
	// Data is the file's content, as read and hashed. Upload this rather
	// than opening Path again, so that what is sent is what was checked.
	Data []byte
}

// LocalImages returns the images on disk for one language and image type,
// in upload order. An empty result means there is nothing on disk for that
// type. Symbolic links and other files that are not regular files are
// refused, and nothing outside dir is ever read.
func LocalImages(dir, language, imageType string) ([]ImageFile, error) {
	return localImages(dir, language, imageType, true)
}

// LocalImageHashes makes the same checks in the same order as LocalImages,
// but streams the bytes into the hash and leaves Data nil.
func LocalImageHashes(dir, language, imageType string) ([]ImageFile, error) {
	return localImages(dir, language, imageType, false)
}

func localImages(dir, language, imageType string, keepData bool) ([]ImageFile, error) {
	if !languageDir.MatchString(language) {
		return nil, fmt.Errorf("%q is not a valid language tag", language)
	}
	if !validImageType(imageType) {
		return nil, fmt.Errorf("unknown image type %q", imageType)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	base := filepath.Join(language, "images")
	var names []string // relative to dir
	if isSingleImageType(imageType) {
		for ext := range ImageContentTypes {
			p := filepath.Join(base, imageType+ext)
			if _, err := root.Lstat(p); err == nil {
				names = append(names, p)
			} else if !errors.Is(err, fs.ErrNotExist) {
				return nil, err
			}
		}
		if len(names) > 1 {
			sort.Strings(names)
			shown := make([]string, len(names))
			for i, n := range names {
				shown[i] = filepath.Join(dir, n)
			}
			return nil, fmt.Errorf("%s takes one image, but found %d: %s", imageType, len(names), strings.Join(shown, ", "))
		}
	} else {
		entries, err := fs.ReadDir(root.FS(), filepath.ToSlash(filepath.Join(base, imageType)))
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		var files []string
		for _, e := range entries {
			if !e.IsDir() && isImageFile(e.Name()) {
				files = append(files, e.Name())
			}
		}
		sortNatural(files)
		for _, n := range files {
			names = append(names, filepath.Join(base, imageType, n))
		}
	}

	files := make([]ImageFile, 0, len(names))
	for _, n := range names {
		digest := sha256.New()
		var data bytes.Buffer
		var dst io.Writer = digest
		if keepData {
			dst = io.MultiWriter(digest, &data)
		}
		size, _, err := copyRegular(dst, root, n, MaxImageUploadBytes)
		if err != nil {
			return nil, err
		}
		if size == 0 {
			return nil, fmt.Errorf("%s is empty or missing", filepath.Join(dir, n))
		}
		files = append(files, ImageFile{
			Path:        filepath.Join(dir, n),
			ContentType: ImageContentTypes[strings.ToLower(filepath.Ext(n))],
			SHA256:      hex.EncodeToString(digest.Sum(nil)),
			Data:        data.Bytes(),
		})
	}
	return files, nil
}

// CheckImageCount rejects groups that cannot be represented by the local
// layout. The count is available before any image needs to be downloaded.
func CheckImageCount(imageType string, count int) error {
	if !validImageType(imageType) {
		return fmt.Errorf("unknown image type %q", imageType)
	}
	if isSingleImageType(imageType) && count > 1 {
		return fmt.Errorf("%s takes one image, got %d", imageType, count)
	}
	return nil
}

// CheckImages validates a whole group before a pull starts replacing files.
func CheckImages(language, imageType string, images [][]byte) error {
	_, err := imageNames(language, imageType, images)
	return err
}

func imageNames(language, imageType string, images [][]byte) ([]string, error) {
	if err := CheckLanguage(language); err != nil {
		return nil, fmt.Errorf("refusing to write images: %w", err)
	}
	if err := CheckImageCount(imageType, len(images)); err != nil {
		return nil, err
	}
	base := filepath.Join(language, "images") // relative to dir
	single := isSingleImageType(imageType)

	target := filepath.Join(base, imageType)
	names := make([]string, len(images))
	for i, data := range images {
		ext, err := extensionFor(data)
		if err != nil {
			return nil, fmt.Errorf("%s image %d: %w", imageType, i+1, err)
		}
		if single {
			names[i] = filepath.Join(base, imageType+ext)
		} else {
			names[i] = filepath.Join(target, fmt.Sprintf("%02d%s", i+1, ext))
		}
	}

	return names, nil
}

// WriteImages makes the files on disk for one language and image type
// match images exactly: it writes them in order and removes image files
// left over from before. Only image files in that type's own location are
// ever removed, and nothing outside dir is touched, whatever symbolic
// links the directory holds. It returns the paths written.
func WriteImages(dir, language, imageType string, images [][]byte) ([]string, error) {
	names, err := imageNames(language, imageType, images)
	if err != nil {
		return nil, err
	}
	base := filepath.Join(language, "images")
	target := filepath.Join(base, imageType)
	single := isSingleImageType(imageType)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()

	// Remove what was there.
	if single {
		for ext := range ImageContentTypes {
			if err := root.Remove(filepath.Join(base, imageType+ext)); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return nil, err
			}
		}
	} else if entries, err := fs.ReadDir(root.FS(), filepath.ToSlash(target)); err == nil {
		for _, e := range entries {
			if !e.IsDir() && isImageFile(e.Name()) {
				if err := root.Remove(filepath.Join(target, e.Name())); err != nil {
					return nil, err
				}
			}
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}

	if len(images) == 0 {
		return nil, nil
	}
	dirToMake := base
	if !single {
		dirToMake = target
	}
	if err := root.MkdirAll(dirToMake, 0o755); err != nil {
		return nil, err
	}
	paths := make([]string, len(images))
	for i, data := range images {
		if err := root.WriteFile(names[i], data, 0o644); err != nil {
			return nil, err
		}
		paths[i] = filepath.Join(dir, names[i])
	}
	return paths, nil
}

// sortNatural orders names so that numbered files sort by number: 2.png
// comes before 10.png. Names without a leading number sort after, by name.
func sortNatural(names []string) {
	leading := func(s string) (int, bool) {
		i := 0
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
		}
		if i == 0 {
			return 0, false
		}
		n, err := strconv.Atoi(s[:i])
		return n, err == nil
	}
	sort.SliceStable(names, func(a, b int) bool {
		na, oka := leading(names[a])
		nb, okb := leading(names[b])
		switch {
		case oka && okb && na != nb:
			return na < nb
		case oka != okb:
			return oka
		}
		return names[a] < names[b]
	})
}
