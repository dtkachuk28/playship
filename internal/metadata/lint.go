package metadata

import (
	"bytes"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// LintReport contains relative paths and diagnostics, never draft text or
// image bytes. Errors prevent a clean check. Warnings allow partial updates.
type LintReport struct {
	Languages []string    `json:"languages"`
	Notes     []LintNote  `json:"notes,omitzero"`
	Errors    int         `json:"errors"`
	Warnings  int         `json:"warnings"`
	Issues    []LintIssue `json:"issues"`
}

// LintIssue identifies a single check at a path relative to the metadata directory.
type LintIssue struct {
	Path     string `json:"path"`
	Severity string `json:"severity"`
	Code     string `json:"code"`
	Message  string `json:"message"`
	// Line is the first offending text line for annotations, when known.
	// Keep the JSON report independent of how it is presented.
	Line int `json:"-"`
}

type linter struct {
	root      *os.Root
	report    LintReport
	namesOnly bool
}

// Lint checks local files without resolving a Play account. Enumerate names
// instead of probing paths so a case-insensitive disk cannot hide a typo
// that would cause a file to be skipped on a Linux runner.
func Lint(dir string, images bool, only ...string) (LintReport, error) {
	return lint(dir, images, only, nil)
}

// Explicit languages are required. A non-nil change set is a filter on
// the files still present, and can legitimately select nothing.
func lint(dir string, images bool, only []string, changed map[string]bool) (LintReport, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return LintReport{}, fmt.Errorf("open metadata directory: %w", err)
	}
	defer root.Close()
	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return LintReport{}, fmt.Errorf("read metadata directory: %w", err)
	}
	l := linter{root: root, report: LintReport{Languages: []string{}, Issues: []LintIssue{}}}
	matched := make(map[string]bool)
	seen := make(map[string]string)
	if len(changed) > 0 {
		l.recordUnchangedAliases(entries, images, changed, seen)
	}
	for _, e := range entries {
		lang := e.Name()
		if strings.HasPrefix(lang, ".") || (len(only) > 0 && !slices.Contains(only, lang)) || (changed != nil && !changed[lang]) {
			continue
		}
		if !languageDir.MatchString(lang) {
			if _, ok := ListingFiles[lang]; ok {
				l.fail(lang, "unknown_file", "Place this file in a language folder such as en-US.")
			} else if e.IsDir() && l.looksLikeListing(lang, images) {
				l.fail(lang, "invalid_language", "Use a language tag such as en-US for the folder name.")
			}
			continue
		}
		if !e.IsDir() && e.Type()&fs.ModeSymlink == 0 {
			continue
		}
		matched[lang] = true
		if !e.IsDir() {
			l.unreadable(lang)
			continue
		}
		if !l.language(lang, images) {
			delete(matched, lang)
			continue
		}
		key := strings.ToLower(lang)
		if other := seen[key]; other != "" {
			l.fail(lang, "duplicate_language", "Folder name differs from "+other+" only in capitalization.")
		}
		seen[key] = lang
		l.report.Languages = append(l.report.Languages, lang)
	}
	for _, lang := range only {
		if !matched[lang] {
			l.fail(lang, "missing_language", "No matching input. Check capitalization and --images.")
		}
	}
	if changed == nil && len(l.report.Languages) == 0 && len(l.report.Issues) == 0 {
		l.fail(".", "no_input", "No matching local files. Check the directory and --images.")
	}
	return l.finish(), nil
}

func (l *linter) finish() LintReport {
	slices.SortStableFunc(l.report.Issues, func(a, b LintIssue) int {
		if a.Path != b.Path {
			return strings.Compare(a.Path, b.Path)
		}
		return strings.Compare(a.Code, b.Code)
	})
	return l.report
}

// A new folder may collide with an unchanged language. Check for
// listing input in its counterpart without linting unrelated files.
func (l *linter) recordUnchangedAliases(entries []fs.DirEntry, images bool, changed map[string]bool, seen map[string]string) {
	folded := make(map[string]bool)
	for lang := range changed {
		folded[strings.ToLower(lang)] = true
	}
	for _, e := range entries {
		name := e.Name()
		key := strings.ToLower(name)
		if !e.IsDir() || changed[name] || !folded[key] || !languageDir.MatchString(name) {
			continue
		}
		// Use the full listing walk so an empty images directory or
		// a README doesn't count. Discard diagnostics for this alias.
		probe := linter{root: l.root, namesOnly: true}
		if probe.language(name, images) {
			seen[key] = name
		}
	}
}

func (l *linter) fail(name, code, message string) {
	l.failAt(name, 0, code, message)
}

func (l *linter) failAt(name string, line int, code, message string) {
	l.report.Errors++
	l.report.Issues = append(l.report.Issues, LintIssue{Path: name, Severity: "error", Code: code, Message: message, Line: line})
}

func (l *linter) warn(name, code, message string) {
	l.report.Warnings++
	l.report.Issues = append(l.report.Issues, LintIssue{Path: name, Severity: "warning", Code: code, Message: message})
}

func (l *linter) unreadable(name string) {
	l.fail(name, "unreadable", "Check the file type, permissions and symbolic links.")
}

// Ignore unrelated directories and release notes in shared fastlane trees.
func (l *linter) looksLikeListing(name string, images bool) bool {
	entries, _ := fs.ReadDir(l.root.FS(), name)
	for _, e := range entries {
		if _, ok := ListingFiles[e.Name()]; ok || (images && e.Name() == "images") {
			return true
		}
	}
	return false
}

// Google Play listing limits, including full-width characters:
// https://support.google.com/googleplay/android-developer/answer/9859152
var listingLimits = map[string]int{"title.txt": 30, "short_description.txt": 80, "full_description.txt": 4000}

func (l *linter) language(lang string, images bool) bool {
	entries, err := fs.ReadDir(l.root.FS(), lang)
	if err != nil {
		l.unreadable(lang)
		return true
	}
	hasImages := false
	present := map[string]bool{}
	for _, e := range entries {
		file := e.Name()
		name := path.Join(lang, file)
		if strings.HasPrefix(file, ".") {
			continue
		}
		switch {
		case ListingFiles[file] != "":
			present[file] = true
			l.text(name, file)
		case file == "images" && images:
			if !e.IsDir() {
				l.unreadable(name)
				hasImages = true
				continue
			}
			hasImages = l.images(name)
		case listingCandidate(file, images):
			l.fail(name, "unknown_file", "Check the file name, capitalization and listing layout.")
		}
	}
	if len(present) > 0 {
		for file := range listingLimits {
			if !present[file] {
				l.warn(path.Join(lang, file), "missing_text", "Missing translation. A push leaves this field alone.")
			}
		}
	}
	return len(present) > 0 || hasImages
}

func listingCandidate(file string, images bool) bool {
	return strings.EqualFold(path.Ext(file), ".txt") || (images && (isImageFile(file) || strings.EqualFold(file, "images")))
}

// Keep each read bounded even when a file grows during lint. The text cap
// leaves room for the longest full description and trailing line breaks.
const maxLintTextBytes = 64 << 10

func (l *linter) read(name string, limit int64, sizeCode string) ([]byte, bool) {
	if info, err := l.root.Lstat(name); err == nil && info.Mode().IsRegular() && info.Size() > limit {
		l.fail(name, sizeCode, fmt.Sprintf("File exceeds the check limit of %d bytes.", limit))
		return nil, false
	}
	var b bytes.Buffer
	if _, ok, err := copyRegular(&b, l.root, name, limit); err != nil || !ok {
		l.unreadable(name)
		return nil, false
	}
	return b.Bytes(), true
}

func (l *linter) text(name, file string) {
	if l.namesOnly {
		return
	}
	limit := listingLimits[file]
	text, n, ok := l.checkText(name, limit)
	if !ok {
		return
	}
	if file == "video.txt" {
		if text != "" && !videoURL(text) {
			l.fail(name, "invalid_video", "Use a direct YouTube video link without extra parameters.")
		}
	} else if n <= limit && strings.TrimSpace(text) == "" {
		l.warn(name, "empty_text", "Blank translation. An empty file clears the field on Play.")
	}
}

// Count the same text the uploader reads. Report the first offending
// line and retain the count even if the file is over the character limit.
func (l *linter) checkText(name string, limit int) (string, int, bool) {
	b, ok := l.read(name, maxLintTextBytes, "too_long")
	if !ok {
		return "", 0, false
	}
	text := strings.TrimRight(string(b), "\r\n")
	n, ok := l.checkTextValue(name, text, limit)
	return text, n, ok
}

func (l *linter) checkTextValue(name, text string, limit int) (int, bool) {
	// Find the first offending line while counting code points. Invalid
	// encoding takes precedence over other checks anywhere in the file.
	line := 1
	var n, controlLine, excessLine int
	for rest := text; len(rest) > 0; {
		r, size := utf8.DecodeRuneInString(rest)
		if r == utf8.RuneError && size == 1 {
			l.failAt(name, line, "invalid_utf8", "Save this file as UTF-8.")
			return 0, false
		}
		rest = rest[size:]
		n++
		if n == limit+1 {
			excessLine = line
		}
		if r == '\n' {
			line++
		} else if controlLine == 0 && r != '\r' && r != '\t' && unicode.IsControl(r) {
			controlLine = line
		}
	}
	if controlLine != 0 {
		l.failAt(name, controlLine, "invalid_text", "Remove embedded control characters.")
		return 0, false
	}
	if limit > 0 && n > limit {
		l.failAt(name, excessLine, "too_long", fmt.Sprintf("%d characters. Maximum %d.", n, limit))
	}
	return n, true
}

// https://developers.google.com/youtube/iframe_api_reference#onError
var videoID = regexp.MustCompile(`^[a-zA-Z0-9_-]{11}$`)

// Check the link shape only. Ownership, visibility and playback need a
// live check. https://support.google.com/googleplay/android-developer/answer/9866151
func videoURL(text string) bool {
	u, err := url.Parse(text)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.User != nil || u.Fragment != "" || u.ForceQuery {
		return false
	}
	switch strings.ToLower(u.Host) {
	case "youtu.be":
		return u.RawQuery == "" && videoID.MatchString(strings.TrimPrefix(u.Path, "/"))
	case "www.youtube.com", "youtube.com", "m.youtube.com":
		if u.Path == "/watch" {
			return strings.HasPrefix(u.RawQuery, "v=") && videoID.MatchString(u.RawQuery[2:])
		}
		for _, prefix := range []string{"/shorts/", "/embed/", "/live/"} {
			if id, ok := strings.CutPrefix(u.Path, prefix); ok {
				return u.RawQuery == "" && videoID.MatchString(id)
			}
		}
	}
	return false
}
