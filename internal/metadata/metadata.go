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
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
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

// Listing is the text of one localized store listing. Fields is keyed by
// Listing resource field name and holds only the fields present on disk.
type Listing struct {
	Language string
	Fields   map[string]string
}

// ReadListings loads every language directory below dir, sorted by language.
// Languages with no listing files are skipped.
func ReadListings(dir string) ([]Listing, error) {
	langs, err := Languages(dir)
	if err != nil {
		return nil, err
	}
	var out []Listing
	for _, lang := range langs {
		l := Listing{Language: lang, Fields: map[string]string{}}
		for file, field := range ListingFiles {
			text, ok, err := readText(filepath.Join(dir, lang, file))
			if err != nil {
				return nil, err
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

// WriteListing writes a listing's fields below dir/<language>.
func WriteListing(dir string, l Listing) error {
	// The language comes from an API response and becomes a directory name,
	// so it must be a plain language tag and nothing that can leave dir.
	if !languageDir.MatchString(l.Language) {
		return fmt.Errorf("refusing to write listing: %q is not a valid language tag", l.Language)
	}
	langDir := filepath.Join(dir, l.Language)
	if err := os.MkdirAll(langDir, 0o755); err != nil {
		return err
	}
	for file, field := range ListingFiles {
		text, ok := l.Fields[field]
		if !ok {
			continue
		}
		if err := os.WriteFile(filepath.Join(langDir, file), []byte(text+"\n"), 0o644); err != nil {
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
// The second is fastlane supply's: the highest matching version code wins,
// falling back to default.txt. The third is the one the
// r0adkll/upload-google-play action reads from its whatsNewDirectory.
func ReadReleaseNotes(dir string, versionCodes []string) ([]Note, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("read release notes: %w", err)
	}
	var notes []Note
	for _, e := range entries {
		name := e.Name()
		switch {
		case !e.IsDir() && strings.HasSuffix(name, ".txt") && languageDir.MatchString(strings.TrimSuffix(name, ".txt")):
			text, ok, err := readText(filepath.Join(dir, name))
			if err != nil {
				return nil, err
			}
			if ok {
				notes = append(notes, Note{Language: strings.TrimSuffix(name, ".txt"), Text: text})
			}
		case !e.IsDir() && strings.HasPrefix(name, whatsNewPrefix) && languageDir.MatchString(strings.TrimPrefix(name, whatsNewPrefix)):
			text, ok, err := readText(filepath.Join(dir, name))
			if err != nil {
				return nil, err
			}
			if ok {
				notes = append(notes, Note{Language: strings.TrimPrefix(name, whatsNewPrefix), Text: text})
			}
		case e.IsDir() && languageDir.MatchString(name):
			candidates := append(append([]string{}, versionCodes...), "default")
			for _, c := range candidates {
				text, ok, err := readText(filepath.Join(dir, name, "changelogs", c+".txt"))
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
	if len(notes) == 0 {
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

// readText reads a text file, trimming trailing line breaks. ok is false
// when the file does not exist.
func readText(path string) (text string, ok bool, err error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return strings.TrimRight(string(data), "\r\n"), true, nil
}
