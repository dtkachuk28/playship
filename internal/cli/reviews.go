package cli

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/spf13/cobra"

	"github.com/dtkachuk28/Google-Play-Console-CLI/internal/output"
	"github.com/dtkachuk28/Google-Play-Console-CLI/internal/play"
)

func newReviewsCmd(a *app) *cobra.Command {
	cmd := group("reviews", "Read and reply to user reviews",
		`Read and reply to user reviews.

Google Play only returns reviews that have a comment, were written for the
production version, and were created or modified within the last week. The
account needs the "Reply to reviews" permission in Play Console.`)
	cmd.AddCommand(newReviewsListCmd(a), newReviewsGetCmd(a), newReviewsReplyCmd(a))
	return cmd
}

func newReviewsListCmd(a *app) *cobra.Command {
	var maxResults int
	var translation, token string
	var paginate bool
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List recent reviews",
		Long: `List reviews from the last week. One page is returned by default; pass
--paginate to fetch every page, or --token to continue from a
tokenPagination.nextPageToken value.`,
		Example: `  playship reviews list --paginate
  playship reviews list --translation-language en`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if cmd.Flags().Changed("max-results") && (maxResults < 1 || maxResults > 100) {
				return usagef("--max-results must be between 1 and 100")
			}
			pkg, err := a.packageName()
			if err != nil {
				return err
			}
			c, err := a.api(cmd.Context())
			if err != nil {
				return err
			}
			query := url.Values{}
			if cmd.Flags().Changed("max-results") {
				query.Set("maxResults", strconv.Itoa(maxResults))
			}
			if translation != "" {
				query.Set("translationLanguage", translation)
			}
			if token != "" {
				query.Set("token", token)
			}
			raw, err := c.Do(cmd.Context(), http.MethodGet, play.AppPath(pkg, "reviews"), query, nil)
			if err != nil {
				return err
			}
			if paginate {
				all := []any{}
				for {
					page, err := play.DecodeObject(nonEmpty(raw))
					if err != nil {
						return err
					}
					if items, ok := page["reviews"].([]any); ok {
						all = append(all, items...)
					}
					next := ""
					if tp, ok := page["tokenPagination"].(play.Object); ok {
						next = play.String(tp, "nextPageToken")
					}
					if next == "" {
						break
					}
					query.Set("token", next)
					if raw, err = c.Do(cmd.Context(), http.MethodGet, play.AppPath(pkg, "reviews"), query, nil); err != nil {
						return err
					}
				}
				if raw, err = json.Marshal(map[string]any{"reviews": all}); err != nil {
					return err
				}
			}
			return a.print(raw, reviewsTable)
		},
	}
	fl := cmd.Flags()
	fl.IntVar(&maxResults, "max-results", 0, "reviews per page, 1 to 100 (API default: 10)")
	fl.StringVar(&translation, "translation-language", "", "translate review text into this language, e.g. en")
	fl.StringVar(&token, "token", "", "page token from a previous response")
	fl.BoolVar(&paginate, "paginate", false, "fetch all pages and merge them")
	return cmd
}

func reviewsTable(obj play.Object) *output.TableData {
	t := &output.TableData{Headers: []string{"REVIEW ID", "STARS", "AUTHOR", "DATE", "REPLIED", "TEXT"}}
	for _, r := range play.Objects(obj, "reviews") {
		var stars, date, text string
		replied := "no"
		for _, comment := range play.Objects(r, "comments") {
			if uc, ok := comment["userComment"].(play.Object); ok && text == "" {
				stars, text = play.String(uc, "starRating"), play.String(uc, "text")
				if lm, ok := uc["lastModified"].(play.Object); ok {
					if secs, err := strconv.ParseInt(play.String(lm, "seconds"), 10, 64); err == nil {
						date = time.Unix(secs, 0).UTC().Format("2006-01-02")
					}
				}
			}
			if _, ok := comment["developerComment"].(play.Object); ok {
				replied = "yes"
			}
		}
		t.Rows = append(t.Rows, []string{play.String(r, "reviewId"), stars, play.String(r, "authorName"), date, replied, text})
	}
	return t
}

func newReviewsGetCmd(a *app) *cobra.Command {
	var reviewID, translation string
	cmd := &cobra.Command{
		Use:   "get",
		Short: "Show one review",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if reviewID == "" {
				return usagef("--review-id is required")
			}
			pkg, err := a.packageName()
			if err != nil {
				return err
			}
			c, err := a.api(cmd.Context())
			if err != nil {
				return err
			}
			query := url.Values{}
			if translation != "" {
				query.Set("translationLanguage", translation)
			}
			raw, err := c.Do(cmd.Context(), http.MethodGet, play.AppPath(pkg, "reviews", reviewID), query, nil)
			if err != nil {
				return err
			}
			return a.print(raw, nil)
		},
	}
	cmd.Flags().StringVar(&reviewID, "review-id", "", "review ID")
	cmd.Flags().StringVar(&translation, "translation-language", "", "translate review text into this language, e.g. en")
	return cmd
}

func newReviewsReplyCmd(a *app) *cobra.Command {
	var reviewID, text string
	var confirm bool
	cmd := &cobra.Command{
		Use:   "reply",
		Short: "Reply to a review, or replace an existing reply",
		Long: `Post a public reply to a review, or replace the reply already there.
Google Play rejects replies longer than about 350 characters. The reviewer
is notified of the first reply only. Requires --confirm.`,
		Example: `  playship reviews reply --review-id <id> --text "Thanks, fixed in 2.1!" --confirm`,
		Args:    noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if reviewID == "" {
				return usagef("--review-id is required")
			}
			if text == "" {
				return usagef("--text is required")
			}
			if !confirm {
				return usagef("replies are public on Google Play; pass --confirm to post")
			}
			pkg, err := a.packageName()
			if err != nil {
				return err
			}
			c, err := a.api(cmd.Context())
			if err != nil {
				return err
			}
			raw, err := c.Do(cmd.Context(), http.MethodPost, play.AppPath(pkg, "reviews", reviewID)+":reply", nil, play.Object{"replyText": text})
			if err != nil {
				return err
			}
			return a.print(raw, nil)
		},
	}
	cmd.Flags().StringVar(&reviewID, "review-id", "", "review ID")
	cmd.Flags().StringVar(&text, "text", "", "reply text")
	cmd.Flags().BoolVar(&confirm, "confirm", false, "post the reply")
	return cmd
}
