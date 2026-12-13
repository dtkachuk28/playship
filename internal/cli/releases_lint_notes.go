package cli

import (
	"errors"
	"strings"

	"github.com/spf13/cobra"

	"github.com/dtkachuk28/playship/internal/metadata"
)

var errNotesLint = errors.New("release note checks failed")

func newReleasesLintNotesCmd(a *app) *cobra.Command {
	var dir string
	var versions, languages, inline []string
	var flags lintFlags
	cmd := &cobra.Command{
		Use:   "lint-notes",
		Short: "Check release notes offline before uploading a build",
		Long: `Check the release notes from --notes-dir, --notes or both. The last
inline note for an exact language tag replaces that language's file.
This command needs no credentials, package, build or network. It never
changes files or opens an edit.

Use files such as en-US.txt, whatsnew-en-US or en-US/changelogs/42.txt.
For numbered changelogs, pass --version-code in build order. The first
matching code wins for each language. If none matches, playship looks
for default.txt in that language's changelogs folder.

The report shows selected sources and character counts without draft text.
Trailing line breaks are removed from files and kept for inline notes.
The limit is 500 Unicode characters per language. Invalid text, duplicate
languages and missing required translations are errors.

Use --require-language for translations that must be present and nonblank.
Every selected language is checked. Blank optional notes and languages
with only older or unrelated changelogs produce warnings. Use --strict to
fail on warnings too. An explicit --notes-dir must still contain matching,
readable files, even when you override their text.

Exit 9 means the check found errors or strict warnings. Exit 2 means bad
flags or an inaccessible directory. Use --github-annotations to send
findings to GitHub Actions on stderr while keeping the report on stdout.`,
		Example: `  playship releases lint-notes --notes "en-US=Faster search"
  playship releases lint-notes --notes-dir notes --require-language en-US,fr-CA
  playship releases lint-notes --notes-dir fastlane/metadata/android --version-code 42 --strict
  playship releases lint-notes --notes-dir notes --github-annotations -o json`,
		Args: noReleaseArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if cmd.Flags().Changed("notes-dir") && strings.TrimSpace(dir) == "" {
				return usagef("--notes-dir needs a directory path")
			}
			if dir == "" && len(inline) == 0 {
				return usagef("provide --notes-dir, --notes or both")
			}
			overrides := make(map[string]string, len(inline))
			for i, entry := range inline {
				note, err := parseInlineNote(entry, i+1)
				if err != nil {
					return err
				}
				if metadata.CheckLanguage(note.Language) != nil {
					return usagef("invalid language tag in --notes entry %d", i+1)
				}
				overrides[note.Language] = note.Text
			}
			codes, err := nonBlankList("version-code", versions)
			if err != nil {
				return err
			}
			required, err := languageSelection("require-language", languages)
			if err != nil {
				return err
			}
			report, err := metadata.LintReleaseNotes(dir, codes, required, overrides)
			if err != nil {
				return usagef("%v", err)
			}
			return flags.finish(a, dir, report, errNotesLint)
		},
	}
	cmd.Flags().StringVar(&dir, "notes-dir", "", "directory of release note files")
	cmd.Flags().StringArrayVar(&inline, "notes", nil, "release notes as language=text (repeatable, overrides files for the same language)")
	cmd.Flags().StringArrayVar(&versions, "version-code", nil, "version codes in build order (repeatable or comma-separated)")
	cmd.Flags().StringArrayVar(&languages, "require-language", nil, "require notes for each exact language tag (repeatable or comma-separated)")
	flags.register(cmd)
	return cmd
}
