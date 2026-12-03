package cli

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/dtkachuk28/Google-Play-Console-CLI/internal/metadata"
	"github.com/dtkachuk28/Google-Play-Console-CLI/internal/output"
	"github.com/dtkachuk28/Google-Play-Console-CLI/internal/play"
)

func requireLanguage(lang string) error {
	if lang == "" {
		return usagef("--language is required (a BCP-47 tag such as en-US)")
	}
	return nil
}

func listingsTable(obj play.Object) *output.TableData {
	t := &output.TableData{Headers: []string{"LANGUAGE", "TITLE", "SHORT DESCRIPTION"}}
	for _, l := range play.Objects(obj, "listings") {
		t.Rows = append(t.Rows, []string{play.String(l, "language"), play.String(l, "title"), play.String(l, "shortDescription")})
	}
	return t
}

func newListingsCmd(a *app) *cobra.Command {
	cmd := group("listings", "Read and update localized store listings",
		`Read and update the localized store listing text: title, short
description, full description and promo video URL.

To manage every language as files in your repository, see
"playship metadata".`)

	listFlags := &editFlags{}
	list := &cobra.Command{
		Use:   "list",
		Short: "List store listings for all languages",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			raw, err := a.withEdit(cmd.Context(), listFlags, func(ctx context.Context, c *play.Client, pkg, editID string) (json.RawMessage, error) {
				return c.Do(ctx, http.MethodGet, play.EditPath(pkg, editID, "listings"), nil, nil)
			})
			if err != nil {
				return err
			}
			return a.print(raw, listingsTable)
		},
	}
	listFlags.register(list, false)

	var getLang string
	getFlags := &editFlags{}
	get := &cobra.Command{
		Use:   "get",
		Short: "Show the store listing for one language",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := requireLanguage(getLang); err != nil {
				return err
			}
			raw, err := a.withEdit(cmd.Context(), getFlags, func(ctx context.Context, c *play.Client, pkg, editID string) (json.RawMessage, error) {
				return c.Do(ctx, http.MethodGet, play.EditPath(pkg, editID, "listings", getLang), nil, nil)
			})
			if err != nil {
				return err
			}
			return a.print(raw, nil)
		},
	}
	get.Flags().StringVar(&getLang, "language", "", "language tag, e.g. en-US")
	getFlags.register(get, false)

	var (
		updLang, title, short, full, fullFile, video string
	)
	updFlags := &editFlags{}
	update := &cobra.Command{
		Use:   "update",
		Short: "Update fields of one language's store listing",
		Long:  "Update the given fields of a store listing. Fields that are not passed keep their current value.",
		Example: `  playship listings update --language en-US --title "My App" --confirm
  playship listings update --language de-DE --full-description-file de.txt --confirm`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := requireLanguage(updLang); err != nil {
				return err
			}
			body := play.Object{}
			changed := cmd.Flags().Changed
			if changed("title") {
				body["title"] = title
			}
			if changed("short-description") {
				body["shortDescription"] = short
			}
			if changed("full-description") && changed("full-description-file") {
				return usagef("pass either --full-description or --full-description-file, not both")
			}
			if changed("full-description") {
				body["fullDescription"] = full
			}
			if changed("full-description-file") {
				data, err := os.ReadFile(fullFile)
				if err != nil {
					return usagef("cannot read --full-description-file: %v", err)
				}
				body["fullDescription"] = strings.TrimRight(string(data), "\r\n")
			}
			if changed("video") {
				body["video"] = video
			}
			if len(body) == 0 {
				return usagef("nothing to update: pass --title, --short-description, --full-description, --full-description-file or --video")
			}
			raw, err := a.withEdit(cmd.Context(), updFlags, func(ctx context.Context, c *play.Client, pkg, editID string) (json.RawMessage, error) {
				return c.Do(ctx, http.MethodPatch, play.EditPath(pkg, editID, "listings", updLang), nil, body)
			})
			if err != nil {
				return err
			}
			return a.print(raw, nil)
		},
	}
	uf := update.Flags()
	uf.StringVar(&updLang, "language", "", "language tag, e.g. en-US")
	uf.StringVar(&title, "title", "", "app title")
	uf.StringVar(&short, "short-description", "", "short description")
	uf.StringVar(&full, "full-description", "", "full description")
	uf.StringVar(&fullFile, "full-description-file", "", "read the full description from a file")
	uf.StringVar(&video, "video", "", "promo YouTube video URL")
	updFlags.register(update, true)

	var delLang string
	delFlags := &editFlags{}
	del := &cobra.Command{
		Use:   "delete",
		Short: "Delete the store listing for one language",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := requireLanguage(delLang); err != nil {
				return err
			}
			_, err := a.withEdit(cmd.Context(), delFlags, func(ctx context.Context, c *play.Client, pkg, editID string) (json.RawMessage, error) {
				return c.Do(ctx, http.MethodDelete, play.EditPath(pkg, editID, "listings", delLang), nil, nil)
			})
			if err != nil {
				return err
			}
			return a.printValue(map[string]any{"language": delLang, "deleted": true}, nil)
		},
	}
	del.Flags().StringVar(&delLang, "language", "", "language tag, e.g. en-US")
	delFlags.register(del, true)

	cmd.AddCommand(list, get, update, del)
	return cmd
}

func newMetadataCmd(a *app) *cobra.Command {
	cmd := group("metadata", "Sync store listings with files in your repository",
		`Keep store listing text in version control as plain text files, one
directory per language:

  <dir>/en-US/title.txt
  <dir>/en-US/short_description.txt
  <dir>/en-US/full_description.txt
  <dir>/en-US/video.txt

This is the per-language layout fastlane supply uses, so an existing
fastlane/metadata/android directory works as --dir.`)

	var pullDir string
	pullFlags := &editFlags{}
	pull := &cobra.Command{
		Use:     "pull",
		Short:   "Download all store listings into a directory",
		Example: "  playship metadata pull --dir metadata",
		Args:    noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			raw, err := a.withEdit(cmd.Context(), pullFlags, func(ctx context.Context, c *play.Client, pkg, editID string) (json.RawMessage, error) {
				return c.Do(ctx, http.MethodGet, play.EditPath(pkg, editID, "listings"), nil, nil)
			})
			if err != nil {
				return err
			}
			obj, err := play.DecodeObject(nonEmpty(raw))
			if err != nil {
				return err
			}
			langs := []string{}
			for _, l := range play.Objects(obj, "listings") {
				listing := metadata.Listing{Language: play.String(l, "language"), Fields: map[string]string{}}
				for _, field := range metadata.ListingFiles {
					listing.Fields[field] = play.String(l, field)
				}
				if err := metadata.WriteListing(pullDir, listing); err != nil {
					return err
				}
				langs = append(langs, listing.Language)
			}
			return a.printValue(map[string]any{"dir": pullDir, "languages": langs}, nil)
		},
	}
	pull.Flags().StringVar(&pullDir, "dir", "metadata", "directory to write")
	pullFlags.register(pull, false)

	var pushDir string
	var onlyLangs []string
	pushFlags := &editFlags{}
	push := &cobra.Command{
		Use:   "push",
		Short: "Upload store listings from a directory",
		Long: `Upload the listing text found in a directory. Only fields that have a file
are changed; languages on Google Play with no directory are left alone.`,
		Example: `  playship metadata push --dir metadata --dry-run
  playship metadata push --dir metadata --language en-US --confirm`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			listings, err := metadata.ReadListings(pushDir)
			if err != nil {
				return &usageError{msg: err.Error()}
			}
			if len(onlyLangs) > 0 {
				var filtered []metadata.Listing
				for _, l := range listings {
					if contains(onlyLangs, l.Language) {
						filtered = append(filtered, l)
					}
				}
				listings = filtered
			}
			if len(listings) == 0 {
				return usagef("no listing files found in %s", pushDir)
			}
			raw, err := a.withEdit(cmd.Context(), pushFlags, func(ctx context.Context, c *play.Client, pkg, editID string) (json.RawMessage, error) {
				// PATCH needs an existing listing; a new language is created with PUT.
				current, err := c.Do(ctx, http.MethodGet, play.EditPath(pkg, editID, "listings"), nil, nil)
				if err != nil {
					return nil, err
				}
				obj, err := play.DecodeObject(nonEmpty(current))
				if err != nil {
					return nil, err
				}
				existing := map[string]bool{}
				for _, l := range play.Objects(obj, "listings") {
					existing[play.String(l, "language")] = true
				}
				results := make([]json.RawMessage, 0, len(listings))
				for _, l := range listings {
					body := play.Object{}
					for field, text := range l.Fields {
						body[field] = text
					}
					method := http.MethodPatch
					if !existing[l.Language] {
						method = http.MethodPut
						body["language"] = l.Language
					}
					res, err := c.Do(ctx, method, play.EditPath(pkg, editID, "listings", l.Language), nil, body)
					if err != nil {
						return nil, err
					}
					results = append(results, res)
				}
				return json.Marshal(map[string]any{"listings": results})
			})
			if err != nil {
				return err
			}
			return a.print(raw, listingsTable)
		},
	}
	push.Flags().StringVar(&pushDir, "dir", "metadata", "directory to read")
	push.Flags().StringSliceVar(&onlyLangs, "language", nil, "only push these languages (repeatable or comma-separated)")
	pushFlags.register(push, true)

	cmd.AddCommand(pull, push)
	return cmd
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
