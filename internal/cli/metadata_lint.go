package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"strconv"

	"github.com/spf13/cobra"

	"github.com/dtkachuk28/playship/internal/metadata"
	"github.com/dtkachuk28/playship/internal/output"
	"github.com/dtkachuk28/playship/internal/play"
)

var errMetadataLint = errors.New("store listing checks failed")

func newMetadataLintCmd(a *app) *cobra.Command {
	var source metadataFlags
	var strict, githubAnnotations bool
	cmd := &cobra.Command{
		Use:   "lint",
		Short: "Check local store listing files offline",
		Long: `Check listing files on this machine. No Play account, package or network
is needed. This command never opens an edit or changes files.

Check UTF-8, language folders, file names, YouTube links and the length
of titles (30 characters), short descriptions (80) and full descriptions
(4000). Missing or blank translations are warnings because a push can
update a single field. Video is optional. Release notes are ignored.

Use --images to check local screenshots and graphics. The checks cover
file size, image format, dimensions, screenshot counts and damaged files.
Only files on disk are checked. Play still validates the complete listing.

Repeat --language to check specific folders by exact tag. An explicitly
selected language without matching input is an error. For image-only
folders include --images.

Use --github-annotations to send errors and warnings to GitHub Actions
on stderr. File links are relative to GITHUB_WORKSPACE or, when unset,
the working directory. The usual report stays on stdout.

JSON includes languages, error and warning counts and an issues array.
Reports show paths relative to --dir and omit listing text. Exit 9 means
errors were found, or warnings with --strict. Exit 2 means invalid flags
or an inaccessible metadata directory.`,
		Example: `  playship metadata lint --dir metadata --images
  playship metadata lint --images --github-annotations --strict
  playship metadata lint --language en-US --language fr-CA --strict -o json`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			selected, err := source.selection()
			if err != nil {
				return err
			}
			report, err := metadata.Lint(source.dir, source.images, selected...)
			if err != nil {
				return usagef("%v", err)
			}
			if err := a.printLint(report); err != nil {
				return err
			}
			if githubAnnotations {
				if err := writeLintAnnotations(a.Err, source.dir, report.Issues); err != nil {
					return err
				}
			}
			if report.Errors > 0 || (strict && report.Warnings > 0) {
				return errMetadataLint
			}
			return nil
		},
	}
	source.register(cmd)
	cmd.Flags().BoolVar(&githubAnnotations, "github-annotations", false, "emit GitHub Actions errors and warnings on stderr")
	cmd.Flags().BoolVar(&strict, "strict", false, "also exit 9 for warnings, including incomplete translations")
	return cmd
}

// The runner also accepts legacy ##[commands] anywhere in a log line,
// including in an ordinary JSON or table report. Escape the prefix without
// changing the path a JSON consumer reads.
func (a *app) printLint(report metadata.LintReport) error {
	raw, err := json.Marshal(report)
	if err != nil {
		return err
	}
	raw = bytes.ReplaceAll(raw, []byte("##["), []byte(`#\u0023[`))
	return a.print(raw, func(play.Object) *output.TableData { return lintTable(report) })
}

func lintPath(name string) string {
	quoted := strconv.QuoteToGraphic(name)
	return logLineEscapes.Replace(quoted[1 : len(quoted)-1])
}

func lintTable(report metadata.LintReport) *output.TableData {
	if len(report.Issues) == 0 {
		return &output.TableData{Headers: []string{"No issues found."}}
	}
	table := &output.TableData{Headers: []string{"SEVERITY", "PATH", "ISSUE"}}
	for _, issue := range report.Issues {
		// File names may contain terminal controls.
		table.Rows = append(table.Rows, []string{issue.Severity, lintPath(issue.Path), issue.Message})
	}
	return table
}
