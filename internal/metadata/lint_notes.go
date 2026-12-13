package metadata

import (
	"fmt"
	"io/fs"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

// https://support.google.com/googleplay/android-developer/answer/9859348
const releaseNoteLimit = 500

// LintNote identifies a selected source. Inline entries have no file
// path. Omit the count for unreadable text. Zero means an empty note.
type LintNote struct {
	Language   string `json:"language"`
	Path       string `json:"path,omitempty"`
	Inline     bool   `json:"inline,omitempty"`
	Characters *int   `json:"characters,omitempty"`
}

// Location identifies an input without including any of the supplied text.
func (n LintNote) Location() string {
	if n.Inline {
		return "--notes[" + n.Language + "]"
	}
	return n.Path
}

func validNoteCode(code string) bool {
	n, err := strconv.ParseInt(code, 10, 64)
	return err == nil && n > 0 && strconv.FormatInt(n, 10) == code
}

// LintReleaseNotes checks the notes --notes-dir and --notes would supply. Required
// languages add coverage checks without hiding other selected notes.
func LintReleaseNotes(dir string, versionCodes, required []string, inline map[string]string) (LintReport, error) {
	for _, code := range versionCodes {
		if !validNoteCode(code) {
			return LintReport{}, fmt.Errorf("--version-code must be a positive integer without signs or leading zeros")
		}
	}
	l := linter{report: LintReport{Languages: []string{}, Notes: []LintNote{}, Issues: []LintIssue{}}}
	var entries []fs.DirEntry
	if dir != "" {
		root, err := os.OpenRoot(dir)
		if err != nil {
			return LintReport{}, fmt.Errorf("cannot open --notes-dir. Check the path and permissions")
		}
		defer root.Close()
		l.root = root
		entries, err = fs.ReadDir(root.FS(), ".")
		if err != nil {
			return LintReport{}, fmt.Errorf("cannot read --notes-dir. Check the directory permissions")
		}
	}
	l.selectNotes(entries, changelogCandidates(versionCodes), required, inline)
	for i := range l.report.Notes {
		note := &l.report.Notes[i]
		l.checkNote(note, slices.Contains(required, note.Language), inline[note.Language])
	}
	return l.finish(), nil
}

func (l *linter) selectNotes(entries []fs.DirEntry, candidates, required []string, inline map[string]string) {
	// A more specific error, such as a missing build code, already
	// explains why that language has no selected file.
	accounted := make(map[string]bool)
	var unmatched []string
	for _, e := range entries {
		name := e.Name()
		lang := noteFileLanguage(name)
		switch {
		case strings.HasPrefix(name, "."):
			continue
		case lang != "":
			l.report.Notes = append(l.report.Notes, LintNote{Language: lang, Path: name})
		case strings.EqualFold(name, "changelogs"):
			l.fail(name, "unknown_file", "Place changelogs inside a language folder such as en-US.")
		case e.IsDir():
			before := l.report.Errors
			file, missing := l.changelog(name, candidates)
			if file != "" {
				l.report.Notes = append(l.report.Notes, LintNote{Language: name, Path: file})
			} else if l.report.Errors > before {
				accounted[name] = true
			} else if missing {
				unmatched = append(unmatched, name)
			}
		case e.Type()&fs.ModeSymlink != 0 && languageDir.MatchString(name):
			l.unreadable(name)
			accounted[name] = true
		case strings.HasPrefix(strings.ToLower(name), whatsNewPrefix) || noteTextFile(name):
			l.fail(name, "unknown_file", "Use <language>.txt or whatsnew-<language>, for example en-US.txt.")
		}
	}

	l.applyNoteOverrides(inline)
	slices.SortStableFunc(l.report.Notes, func(a, b LintNote) int {
		return strings.Compare(a.Language, b.Language)
	})
	seen := make(map[string]string)
	for i, note := range l.report.Notes {
		lang := note.Language
		key := strings.ToLower(lang)
		if first := seen[key]; first != "" {
			l.fail(note.Location(), "duplicate_language", "Another source supplies this language ("+first+"). Keep one source.")
		} else {
			seen[key] = note.Location()
		}
		if i == 0 || l.report.Notes[i-1].Language != lang {
			l.report.Languages = append(l.report.Languages, lang)
		}
		accounted[lang] = true
	}
	for _, lang := range required {
		if !accounted[lang] {
			l.fail(lang, "missing_language", "No matching release notes. Check the language tag and version code.")
			accounted[lang] = true
		}
	}
	for _, lang := range unmatched {
		// An app can keep old changelogs alongside a current flat file.
		if !accounted[lang] {
			l.warn(lang+"/changelogs", "missing_version", "No matching version or default.txt. This release omits this language.")
		}
	}
}

// Publish reads the directory before applying inline overrides. It
// still needs matching, readable files, even if every note is replaced.
func (l *linter) applyNoteOverrides(inline map[string]string) {
	if len(l.report.Notes) == 0 && l.report.Errors == 0 && (l.root != nil || len(inline) == 0) {
		l.fail(".", "no_input", "No matching release note files. Check --notes-dir and --version-code.")
	}
	if len(inline) == 0 {
		return
	}
	files := l.report.Notes
	l.report.Notes = nil
	for _, file := range files {
		if _, replaced := inline[file.Language]; replaced {
			l.read(file.Path, maxLintTextBytes, "too_long")
			continue
		}
		l.report.Notes = append(l.report.Notes, file)
	}
	for lang := range inline {
		l.report.Notes = append(l.report.Notes, LintNote{Language: lang, Inline: true})
	}
}

func (l *linter) checkNote(note *LintNote, required bool, text string) {
	var n int
	var ok bool
	if note.Inline {
		n, ok = l.checkTextValue(note.Location(), text, releaseNoteLimit)
	} else {
		text, n, ok = l.checkText(note.Path, releaseNoteLimit)
	}
	if !ok {
		return
	}
	note.Characters = &n
	// A BOM, directional marks and other format characters count toward
	// the upload limit, but cannot supply a translation on their own.
	if n <= releaseNoteLimit && strings.TrimFunc(text, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.Is(unicode.Cf, r)
	}) == "" {
		if required {
			l.fail(note.Location(), "empty_text", "Provide release notes for this required language.")
		} else {
			l.warn(note.Location(), "empty_text", "Blank release notes. Add a translation or omit this language.")
		}
	}
}

func noteTextFile(name string) bool {
	ext := path.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	return strings.EqualFold(ext, ".txt") && !strings.EqualFold(stem, "README") && !strings.EqualFold(stem, "LICENSE")
}

// Enumerate exact names so typos are visible even on a case-insensitive
// disk. Only the winning file's contents are read, never historic notes.
func (l *linter) changelog(lang string, candidates []string) (file string, unmatched bool) {
	base := lang + "/changelogs"
	if !languageDir.MatchString(lang) {
		if _, err := l.root.Lstat(base); err == nil {
			l.fail(lang, "invalid_language", "Use a language tag such as en-US for the folder name.")
		}
		return "", false
	}
	entries, err := fs.ReadDir(l.root.FS(), lang)
	if err != nil {
		l.unreadable(lang)
		return "", false
	}
	var found bool
	for _, e := range entries {
		name := e.Name()
		if name == "changelogs" && e.IsDir() {
			found = true
		} else if name == "changelogs" {
			l.unreadable(path.Join(lang, name))
		} else if strings.EqualFold(name, "changelogs") || strings.EqualFold(name, "changelog") ||
			versionedNote.MatchString(name) || name == "default.txt" {
			l.fail(path.Join(lang, name), "unknown_file", "Use <language>/changelogs/<versionCode>.txt or default.txt.")
		}
	}
	if !found {
		return "", false
	}
	files, err := fs.ReadDir(l.root.FS(), base)
	if err != nil {
		l.unreadable(base)
		return "", false
	}
	present := make(map[string]bool)
	numbered := false
	for _, e := range files {
		name := e.Name()
		if strings.HasPrefix(name, ".") {
			continue
		}
		code, txt := strings.CutSuffix(name, ".txt")
		stem := strings.TrimSuffix(name, path.Ext(name))
		switch {
		case name == "default.txt":
			present[name] = true
		case txt && validNoteCode(code):
			present[name] = true
			numbered = true
		case noteTextFile(name) || validNoteCode(stem) || strings.EqualFold(stem, "default"):
			l.fail(path.Join(base, name), "unknown_file", "Use a positive version code such as 42.txt or default.txt.")
		}
	}
	if numbered && len(candidates) == 1 {
		l.fail(base, "version_required", "Pass --version-code to choose the changelog for this release.")
		return "", false
	}
	for _, name := range candidates {
		if present[name] {
			return path.Join(base, name), false
		}
	}
	return "", numbered
}
