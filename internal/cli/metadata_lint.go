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

type lintFlags struct {
	strict, githubAnnotations bool
}

func (f *lintFlags) register(cmd *cobra.Command) {
	cmd.Flags().BoolVar(&f.githubAnnotations, "github-annotations", false, "emit GitHub Actions errors and warnings on stderr")
	cmd.Flags().BoolVar(&f.strict, "strict", false, "also exit 9 for warnings, including incomplete translations")
}

func (f lintFlags) finish(a *app, dir string, report metadata.LintReport, failure error) error {
	if err := a.printLint(report, func() *output.TableData { return lintTable(report) }); err != nil {
		return err
	}
	if f.githubAnnotations {
		if err := writeLintAnnotations(a.Err, dir, report); err != nil {
			return err
		}
	}
	return f.result(report.Errors, report.Warnings, failure)
}

// result is the failure when the findings should stop a script.
func (f lintFlags) result(errors, warnings int, failure error) error {
	if errors > 0 || (f.strict && warnings > 0) {
		return failure
	}
	return nil
}

func newMetadataLintCmd(a *app) *cobra.Command {
	var source metadataFlags
	var flags lintFlags
	var changedSince string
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

Use --changed-since REF to check the current files in languages touched
by committed listing changes since the common ancestor of REF and HEAD.
Git and both commits must be available locally. Uncommitted edits alone
do not select languages. With no relevant changes the check succeeds
with an empty report. Use --changed-since or --language, never both.

Use --github-annotations to send errors and warnings to GitHub Actions
on stderr. File links are relative to GITHUB_WORKSPACE or, when unset,
the working directory. The usual report stays on stdout.

JSON includes languages, error and warning counts and an issues array.
Reports show paths relative to --dir and omit listing text. Exit 9 means
errors were found, or warnings with --strict. Exit 2 means invalid flags
or an inaccessible metadata directory.`,
		Example: `  playship metadata lint --dir metadata --images
  playship metadata lint --changed-since origin/main --images --strict
  playship metadata lint --images --github-annotations --strict
  playship metadata lint --language en-US --language fr-CA --strict -o json`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			selected, err := source.selection()
			if err != nil {
				return err
			}
			var report metadata.LintReport
			if cmd.Flags().Changed("changed-since") {
				if len(selected) > 0 {
					return usagef("--changed-since and --language cannot be combined")
				}
				report, err = metadata.LintChanged(cmd.Context(), source.dir, source.images, changedSince)
			} else {
				report, err = metadata.Lint(source.dir, source.images, selected...)
			}
			if err != nil {
				return usagef("%v", err)
			}
			return flags.finish(a, source.dir, report, errMetadataLint)
		},
	}
	source.register(cmd)
	cmd.Flags().StringVar(&changedSince, "changed-since", "", "check languages with committed listing changes since the Git merge base with this ref")
	flags.register(cmd)
	return cmd
}

// The runner also accepts legacy ##[commands] anywhere in a log line,
// including in an ordinary JSON or table report. Escape the prefix without
// changing the path a JSON consumer reads.
func (a *app) printLint(report any, table func() *output.TableData) error {
	raw, err := json.Marshal(report)
	if err != nil {
		return err
	}
	raw = bytes.ReplaceAll(raw, []byte("##["), []byte(`#\u0023[`))
	return a.print(raw, func(play.Object) *output.TableData { return table() })
}

func lintPath(name string) string {
	quoted := strconv.QuoteToGraphic(name)
	return logLineEscapes.Replace(quoted[1 : len(quoted)-1])
}

func lintTable(report metadata.LintReport) *output.TableData {
	if report.Notes == nil && len(report.Issues) == 0 {
		if len(report.Languages) == 0 {
			return &output.TableData{Headers: []string{"No changed listings to check."}}
		}
		return &output.TableData{Headers: []string{"No issues found."}}
	}
	table := &output.TableData{Headers: []string{"SEVERITY", "PATH", "ISSUE"}}
	if report.Notes != nil {
		table.Headers = []string{"STATUS", "SOURCE", "DETAILS"}
		for _, note := range report.Notes {
			detail := note.Language
			if note.Characters != nil {
				unit := " characters"
				if *note.Characters == 1 {
					unit = " character"
				}
				detail += " (" + strconv.Itoa(*note.Characters) + unit + ")"
			}
			table.Rows = append(table.Rows, []string{"selected", lintPath(note.Location()), detail})
		}
	}
	for _, issue := range report.Issues {
		// File names may contain terminal controls.
		table.Rows = append(table.Rows, []string{issue.Severity, lintPath(issue.Path), issue.Message})
	}
	return table
}
