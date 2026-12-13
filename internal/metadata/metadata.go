// Package metadata reads and writes store listings and release notes as
// plain text files.
//
// The layout is one directory per language, the same per-language layout
// fastlane supply uses, so existing metadata directories work unchanged:
//
//	<dir>/<language>/title.txt
//	<dir>/<language>/short_description.txt
//	<dir>/<language>/full_description.txt
//	<dir>/<language>/video.txt
//	<dir>/<language>/changelogs/<versionCode>.txt
//	<dir>/<language>/changelogs/default.txt
package metadata

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"
)

// ListingFiles maps file names to Listing resource field names.
var ListingFiles = map[string]string{
	"title.txt":             "title",
	"short_description.txt": "shortDescription",
	"full_description.txt":  "fullDescription",
	"video.txt":             "video",
}

// whatsNewPrefix starts the release notes file names of the
// r0adkll/upload-google-play action, e.g. whatsnew-en-US.
const whatsNewPrefix = "whatsnew-"

// languageDir matches BCP-47 style directory names such as en-US or sr-Latn.
var languageDir = regexp.MustCompile(`^[A-Za-z]{2,3}(-[A-Za-z0-9]{2,8})*$`)

var versionedNote = regexp.MustCompile(`^[1-9][0-9]*\.txt$`)

// Listing is the text of one localized store listing. Fields is keyed by
// Listing resource field name and holds only the fields present on disk.
type Listing struct {
	Language string
	Fields   map[string]string
}

// ReadListings loads the selected language directories below dir in order.
// An empty selection includes every language. Directories with no listing
// files are skipped.
func ReadListings(dir string, only ...string) ([]Listing, error) {
	langs, err := Languages(dir)
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, fmt.Errorf("read metadata directory: %w", err)
	}
	defer root.Close()
	var out []Listing
	for _, lang := range langs {
		if len(only) > 0 && !slices.Contains(only, lang) {
			continue
		}
		l := Listing{Language: lang, Fields: map[string]string{}}
		for file, field := range ListingFiles {
			path := filepath.Join(lang, file)
			text, ok, err := readText(root, path)
			if err != nil {
				return nil, err
			}
			// JSON would silently replace invalid bytes with U+FFFD.
			if !utf8.ValidString(text) {
				return nil, fmt.Errorf("%s is not valid UTF-8", filepath.Join(dir, path))
			}
			if ok {
				l.Fields[field] = text
			}
		}
		if len(l.Fields) > 0 {
			out = append(out, l)
		}
	}
	return out, nil
}

// CheckLanguage checks an API language tag before using it as a directory name.
func CheckLanguage(language string) error {
	if !languageDir.MatchString(language) {
		return fmt.Errorf("%q is not a valid language tag", language)
	}
	return nil
}

// WriteListing writes a listing's fields below dir/<language>.
func WriteListing(dir string, l Listing) error {
	if err := CheckLanguage(l.Language); err != nil {
		return fmt.Errorf("refusing to write listing: %w", err)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	// Everything below dir is written through a Root, so a symbolic link
	// in the directory cannot send a write outside it.
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	if err := checkPullDir(root, l.Language); err != nil {
		return err
	}
	if err := root.MkdirAll(l.Language, 0o755); err != nil {
		return err
	}
	for file, field := range ListingFiles {
		text, ok := l.Fields[field]
		if !ok {
			continue
		}
		if err := writeListingText(root, filepath.Join(l.Language, file), text); err != nil {
			return err
		}
	}
	return nil
}

// Note is release-notes text for one language.
type Note struct {
	Language string
	Text     string
}

// ReadReleaseNotes loads release notes for a release from dir. It accepts
// three layouts:
//
//	<dir>/<language>.txt
//	<dir>/<language>/changelogs/<versionCode>.txt (or default.txt)
//	<dir>/whatsnew-<language>
//
// The second is fastlane supply's: the first matching version code in
// the supplied order wins, falling back to default.txt. The third is the
// r0adkll/upload-google-play action reads from its whatsNewDirectory.
func ReadReleaseNotes(dir string, versionCodes []string) ([]Note, error) {
	return readReleaseNotes(dir, versionCodes, false)
}

// CheckReleaseNotes checks the directory and version-independent notes
// before the upload or source-track lookup reveals the version codes.
func CheckReleaseNotes(dir string) error {
	_, err := readReleaseNotes(dir, nil, true)
	return err
}

// Sharing the exact file names and precedence keeps offline checks in
// sync with publish, including releases with more than one build.
func noteFileLanguage(name string) string {
	if lang, ok := strings.CutSuffix(name, ".txt"); ok && languageDir.MatchString(lang) {
		return lang
	}
	if lang, ok := strings.CutPrefix(name, whatsNewPrefix); ok && languageDir.MatchString(lang) {
		return lang
	}
	return ""
}

func changelogCandidates(versionCodes []string) []string {
	files := make([]string, 0, len(versionCodes)+1)
	for _, code := range versionCodes {
		files = append(files, code+".txt")
	}
	return append(files, "default.txt")
}

func readReleaseNotes(dir string, versionCodes []string, preflight bool) ([]Note, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, fmt.Errorf("read release notes: %w", err)
	}
	defer root.Close()
	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return nil, fmt.Errorf("read release notes: %w", err)
	}
	var notes []Note
	var hasVersionedNotes bool
	candidates := changelogCandidates(versionCodes)
	for _, e := range entries {
		name := e.Name()
		lang := noteFileLanguage(name)
		switch {
		case !e.IsDir() && lang != "":
			text, ok, err := readText(root, name)
			if err != nil {
				return nil, err
			}
			if ok {
				notes = append(notes, Note{Language: lang, Text: text})
			}
		case e.IsDir() && languageDir.MatchString(name):
			if preflight {
				files, err := fs.ReadDir(root.FS(), name+"/changelogs")
				if err != nil && !errors.Is(err, fs.ErrNotExist) {
					return nil, err
				}
				if slices.ContainsFunc(files, func(f fs.DirEntry) bool {
					return f.Type().IsRegular() && versionedNote.MatchString(f.Name())
				}) {
					// Only the selected version or its fallback should be read.
					hasVersionedNotes = true
					continue
				}
			}
			for _, file := range candidates {
				text, ok, err := readText(root, filepath.Join(name, "changelogs", file))
				if err != nil {
					return nil, err
				}
				if ok {
					notes = append(notes, Note{Language: name, Text: text})
					break
				}
			}
		}
	}
	if len(notes) == 0 && !hasVersionedNotes {
		return nil, fmt.Errorf("no release notes found in %s (expected <language>.txt, <language>/changelogs/<versionCode>.txt or whatsnew-<language>)", dir)
	}
	sort.Slice(notes, func(i, j int) bool { return notes[i].Language < notes[j].Language })
	return notes, nil
}

// Languages returns the language directories below dir, sorted.
func Languages(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("read metadata directory: %w", err)
	}
	var langs []string
	for _, e := range entries {
		if e.IsDir() && languageDir.MatchString(e.Name()) {
			langs = append(langs, e.Name())
		}
	}
	sort.Strings(langs)
	return langs, nil
}

// readText reads a text file below root, trimming trailing line breaks. ok
// is false when the file does not exist.
func readText(root *os.Root, name string) (text string, ok bool, err error) {
	var data strings.Builder
	_, ok, err = copyRegular(&data, root, name, 0)
	return strings.TrimRight(data.String(), "\r\n"), ok, err
}

// copyRegular copies a file below root to dst. ok is false for a missing
// file. A positive limit bounds the read, even if the file grows.
//
// What is read is sent to Google Play, so it must be the file it appears to
// be: a symbolic link or a device is refused, and the Root refuses any path
// that leads outside it, through a linked directory or otherwise.
func copyRegular(dst io.Writer, root *os.Root, name string, limit int64) (n int64, ok bool, err error) {
	shown := filepath.Join(root.Name(), name)
	info, err := root.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	if !info.Mode().IsRegular() {
		return 0, false, fmt.Errorf("%s is not a regular file; symbolic links and special files are not read", shown)
	}
	f, err := root.OpenFile(name, os.O_RDONLY, 0)
	if err != nil {
		return 0, false, err
	}
	defer f.Close()
	// Check again what was opened, in case the file was swapped meanwhile.
	if info, err := f.Stat(); err != nil {
		return 0, false, err
	} else if !info.Mode().IsRegular() {
		return 0, false, fmt.Errorf("%s is not a regular file; symbolic links and special files are not read", shown)
	} else if limit > 0 && info.Size() > limit {
		return 0, false, fmt.Errorf("%s exceeds the upload limit of %d bytes", shown, limit)
	}
	var r io.Reader = f
	if limit > 0 {
		r = io.LimitReader(f, limit+1)
	}
	n, err = io.Copy(dst, r)
	if err != nil {
		return 0, false, err
	}
	if limit > 0 && n > limit {
		return 0, false, fmt.Errorf("%s exceeds the upload limit of %d bytes", shown, limit)
	}
	return n, true, nil
}
