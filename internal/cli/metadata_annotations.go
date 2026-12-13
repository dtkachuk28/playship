package cli

import (
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/dtkachuk28/playship/internal/metadata"
)

// Command properties and messages use different escaping rules.
// https://github.com/actions/toolkit/blob/main/packages/core/src/command.ts
var (
	annotationData     = strings.NewReplacer("%", "%25", "\r", "%0D", "\n", "%0A")
	annotationProperty = strings.NewReplacer("%", "%25", "\r", "%0D", "\n", "%0A", ":", "%3A", ",", "%2C")
)

func writeLintAnnotations(w io.Writer, dir string, report metadata.LintReport) error {
	if len(report.Issues) == 0 {
		return nil
	}
	inline := make(map[string]bool)
	for _, note := range report.Notes {
		if note.Inline {
			inline[note.Location()] = true
		}
	}
	var base string
	var root *os.Root
	if dir != "" {
		base = annotationBase(dir)
		root, _ = os.OpenRoot(dir)
		if root != nil {
			defer root.Close()
		}
	}
	for _, issue := range report.Issues {
		name := path.Join(base, issue.Path)
		location, message := "", issue.Message
		if inline[issue.Path] {
			// An inline source is a flag, even if a file shares its label.
			message = lintPath(issue.Path) + " — " + message
		} else if base != "" && root != nil && annotationFile(root, name, issue) {
			location = "file=" + annotationProperty.Replace(name) + ","
			line := issue.Line
			if line == 0 && strings.HasSuffix(name, ".txt") {
				line = 1
			}
			if line > 0 {
				location += fmt.Sprintf("line=%d,", line)
			}
		} else {
			// No useful file link for missing translations, folders or
			// input outside the checkout. Never print the host path.
			message = lintPath(name) + " — " + message
		}
		if _, err := fmt.Fprintf(w, "::%s %stitle=playship (%s)::%s\n", issue.Severity, location, issue.Code, annotationData.Replace(message)); err != nil {
			return fmt.Errorf("write GitHub annotation: %w", err)
		}
	}
	return nil
}

func annotationFile(root *os.Root, name string, issue metadata.LintIssue) bool {
	// Missing fields can still stat successfully on a case-insensitive
	// file system. Image counts can refer to a stem shared by several files.
	switch issue.Code {
	case "missing_text", "missing_language", "image_count":
		return false
	}
	if !utf8.ValidString(name) || strings.IndexFunc(name, unicode.IsControl) >= 0 ||
		strings.Contains(name, "##[") || strings.Contains(name, "\\") {
		return false
	}
	info, err := root.Lstat(issue.Path)
	return err == nil && info.Mode().IsRegular()
}

// annotationBase is the slash-separated workspace path to the metadata
// directory. An empty result means it cannot be linked to the checkout.
func annotationBase(dir string) string {
	workspace := os.Getenv("GITHUB_WORKSPACE")
	if workspace == "" {
		workspace = "."
	}
	resolve := func(name string) (string, error) {
		if !filepath.IsAbs(name) {
			cwd, err := os.Getwd()
			if err != nil {
				return "", err
			}
			// Resolve symlinks before cleaning any ".." components.
			name = cwd + string(filepath.Separator) + name
		}
		return filepath.EvalSymlinks(name)
	}
	ws, err := resolve(workspace)
	if err != nil {
		return ""
	}
	target, err := resolve(dir)
	if err != nil {
		return ""
	}
	rel, err := filepath.Rel(ws, target)
	if err != nil || !filepath.IsLocal(rel) {
		return ""
	}
	return filepath.ToSlash(rel)
}
