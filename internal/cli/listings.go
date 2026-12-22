package cli

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/dtkachuk28/playship/internal/output"
	"github.com/dtkachuk28/playship/internal/play"
)

func requireLanguage(lang string) error {
	if strings.TrimSpace(lang) == "" {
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
		Long: `Update the given fields of a store listing. Fields that are not passed
keep their current value. If the app has no listing in that language yet,
one is created; Google Play then wants a title, a short and a full
description.`,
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
				path := play.EditPath(pkg, editID, "listings", updLang)
				raw, err := c.Do(ctx, http.MethodPatch, path, nil, body)
				var apiErr *play.APIError
				if !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusNotFound {
					return raw, err
				}
				// PATCH only changes a listing that exists; PUT creates one.
				// An edit that is gone also answers 404, to both.
				body["language"] = updLang
				if raw, err = c.Do(ctx, http.MethodPut, path, nil, body); err == nil {
					a.notef("The app had no listing in %s; this creates one.", updLang)
				}
				return raw, err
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

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
