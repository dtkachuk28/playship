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
	var versions, languages []string
	var flags lintFlags
	cmd := &cobra.Command{
		Use:   "lint-notes",
		Short: "Check release note files offline before uploading a build",
		Long: `Check the release note files that --notes-dir would supply, before any
inline --notes overrides. This command needs no credentials, package,
build or network. It never changes files or opens an edit.

Use files such as en-US.txt, whatsnew-en-US or en-US/changelogs/42.txt.
For numbered changelogs, pass --version-code in build order. The first
matching code wins for each language. If none matches, playship looks
for default.txt in that language's changelogs folder.

The report shows selected paths and character counts without draft text.
The limit is 500 Unicode characters per language. Invalid text, duplicate
languages and missing required translations are errors.

Use --require-language for translations that must be present and nonblank.
Every selected language is checked. Blank optional notes and languages
with only older or unrelated changelogs produce warnings. Use --strict to
fail on warnings too. If no files match, the check fails.

Exit 9 means the check found errors or strict warnings. Exit 2 means bad
flags or an inaccessible directory. Use --github-annotations to send
findings to GitHub Actions on stderr while keeping the report on stdout.`,
		Example: `  playship releases lint-notes --notes-dir notes --require-language en-US,fr-CA
  playship releases lint-notes --notes-dir fastlane/metadata/android --version-code 42 --strict
  playship releases lint-notes --notes-dir notes --github-annotations -o json`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if strings.TrimSpace(dir) == "" {
				return usagef("--notes-dir needs a directory path")
			}
			codes, err := nonBlankList("version-code", versions)
			if err != nil {
				return err
			}
			required, err := languageSelection("require-language", languages)
			if err != nil {
				return err
			}
			report, err := metadata.LintReleaseNotes(dir, codes, required...)
			if err != nil {
				return usagef("%v", err)
			}
			return flags.finish(a, dir, report, errNotesLint)
		},
	}
	cmd.Flags().StringVar(&dir, "notes-dir", "", "directory of release note files (required)")
	cmd.Flags().StringArrayVar(&versions, "version-code", nil, "version codes in build order (repeatable or comma-separated)")
	cmd.Flags().StringArrayVar(&languages, "require-language", nil, "require notes for each exact language tag (repeatable or comma-separated)")
	flags.register(cmd)
	return cmd
}
