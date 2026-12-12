package cli

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/dtkachuk28/playship/internal/metadata"
	"github.com/dtkachuk28/playship/internal/output"
	"github.com/dtkachuk28/playship/internal/play"
)

var errMetadataDifferences = errors.New("store listing differences found")

func newMetadataDiffCmd(a *app) *cobra.Command {
	var source metadataFlags
	var showText, check bool
	flags := &editFlags{}
	cmd := &cobra.Command{
		Use:   "diff",
		Short: "Preview store listing changes without staging them",
		Long: `Preview how metadata push would change the store listing. Only differences
are shown. Missing text files and image types with no local files leave
the corresponding items on Play alone. An empty text file clears a
populated field. Listing text must be UTF-8.

Each --language must match a local folder by exact tag and contain
listing text or, with --images, at least one image. A missing selection
stops the comparison before any request (exit 2).

With --images, compare SHA-256 hashes in upload order. A change in count,
content or order means push would replace the whole group. Images for a
new language are pending until push creates its listing.

JSON contains a changes array. Text values are omitted by default. Use
--show-text -o json for the full before and after text. Use --check to
exit with code 8 after reporting differences, or 0 for a match.

By default, the comparison opens and discards a temporary edit.
Pass --edit to read an existing edit and leave it open. Opening a new
edit invalidates the previous one for this account and app.

No files are written or uploaded. To validate against the live listing,
run metadata push --dry-run with the same files and languages when no
other edit needs to stay open.`,
		Example: `  playship metadata diff --dir metadata --images
  playship metadata diff --language fr-CA --show-text
  playship metadata diff --edit 12345 --images --check`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			plan, err := source.read(metadata.LocalImageHashes)
			if err != nil {
				return err
			}
			_, err = a.withEdit(cmd.Context(), flags, func(ctx context.Context, c *play.Client, pkg, editID string) (json.RawMessage, error) {
				return nil, plan.compare(ctx, c, pkg, editID)
			})
			if err != nil {
				return err
			}
			diff := plan.diff(showText)
			if err := a.printValue(diff, diff.table); err != nil {
				return err
			}
			if check && len(diff.Changes) > 0 {
				return errMetadataDifferences
			}
			return nil
		},
	}
	source.register(cmd)
	cmd.Flags().BoolVar(&check, "check", false, "exit with code 8 if differences are found")
	cmd.Flags().BoolVar(&showText, "show-text", false, "include current and proposed text in the output")
	flags.register(cmd, false)
	return cmd
}

type metadataDiff struct {
	Changes []metadataChange `json:"changes"`
}

// Before and After are counts for image groups and strings for --show-text.
// A missing value is distinct from a zero count or an explicitly empty file.
type metadataChange struct {
	Language string `json:"language"`
	Item     string `json:"item"`
	Action   string `json:"action"`
	Reason   string `json:"reason,omitempty"`
	Before   any    `json:"before,omitempty"`
	After    any    `json:"after,omitempty"`
}

func (p *metadataPlan) diff(showText bool) metadataDiff {
	changes := []metadataChange{}
	for _, l := range p.listings {
		for _, field := range sortedKeys(l.Fields) {
			before, after := p.current[l.Language][field], l.Fields[field]
			change := metadataChange{Language: l.Language, Item: field}
			switch {
			case p.creating(l.Language):
				change.Action = "create"
			case before == after:
				continue
			case after == "":
				change.Action = "clear"
			default:
				change.Action = "update"
			}
			if showText {
				if !p.creating(l.Language) {
					change.Before = before
				}
				change.After = after
			}
			changes = append(changes, change)
		}
	}
	for _, g := range p.groups {
		change := metadataChange{Language: g.language, Item: g.imageType, After: len(g.files)}
		switch {
		case p.creating(g.language):
			change.Action = "pending"
		case g.difference != "":
			change.Action = "replace"
			change.Reason = g.difference
			change.Before = g.remoteCount
		default:
			continue
		}
		changes = append(changes, change)
	}
	// Keep each language's text and images together in their original order.
	slices.SortStableFunc(changes, func(a, b metadataChange) int {
		return strings.Compare(a.Language, b.Language)
	})
	return metadataDiff{Changes: changes}
}

func (d metadataDiff) table(_ play.Object) *output.TableData {
	if len(d.Changes) == 0 {
		return &output.TableData{Headers: []string{"No changes."}}
	}
	t := &output.TableData{Headers: []string{"LANGUAGE", "ITEM", "ACTION"}}
	values := slices.ContainsFunc(d.Changes, func(c metadataChange) bool { return c.After != nil })
	if values {
		t.Headers = append(t.Headers, "BEFORE", "AFTER")
	}
	for _, c := range d.Changes {
		action := c.Action
		if c.Reason != "" {
			action += " (" + c.Reason + ")"
		}
		row := []string{c.Language, c.Item, action}
		if values {
			before, after := c.cells()
			row = append(row, before, after)
		}
		t.Rows = append(t.Rows, row)
	}
	return t
}

// The table renderer normally folds whitespace and cuts off long text at
// the end. Keep the first difference visible, even in a long description.
func (c metadataChange) cells() (string, string) {
	after, text := c.After.(string)
	if !text {
		return output.Cell(c.Before), output.Cell(c.After)
	}
	before, exists := c.Before.(string)
	visible := func(s string) []rune {
		quoted := strconv.Quote(s)
		return []rune(strings.ReplaceAll(quoted[1:len(quoted)-1], "  ", ` \x20`))
	}
	left, right := visible(before), visible(after)
	common := 0
	for common < min(len(left), len(right)) && left[common] == right[common] {
		common++
	}
	const width = 32
	start := max(0, min(common-width/3, max(len(left), len(right))-width))
	excerpt := func(s []rune) string {
		end := min(len(s), start+width)
		part := `"` + string(s[start:end]) + `"`
		if start > 0 {
			part = "…" + part
		}
		if end < len(s) {
			part += "…"
		}
		return part
	}
	if !exists {
		return "", excerpt(right)
	}
	return excerpt(left), excerpt(right)
}
