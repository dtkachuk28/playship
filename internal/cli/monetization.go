package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/dtkachuk28/playship/internal/output"
	"github.com/dtkachuk28/playship/internal/play"
)

// pageFlags are the flags of list methods that page with pageSize and
// pageToken (the monetization resources).
type pageFlags struct {
	size     int
	token    string
	paginate bool
}

func (f *pageFlags) register(cmd *cobra.Command) {
	fl := cmd.Flags()
	fl.IntVar(&f.size, "page-size", 0, "items per page (API default: 50)")
	fl.StringVar(&f.token, "page-token", "", "page token from a previous response's nextPageToken")
	fl.BoolVar(&f.paginate, "paginate", false, "fetch all pages and merge them")
}

func (f *pageFlags) check(cmd *cobra.Command) error {
	if cmd.Flags().Changed("page-size") && f.size < 1 {
		return usagef("--page-size must be at least 1")
	}
	if f.paginate && f.token != "" {
		return usagef("--paginate starts from the first page, so it cannot be combined with --page-token")
	}
	return nil
}

// list fetches one page, or with --paginate every page, of a list method.
// items is the response field that holds the results. A single page is
// returned exactly as the API sent it; merged pages keep each item's JSON
// unmodified.
func (f *pageFlags) list(ctx context.Context, c *play.Client, path, items string) (json.RawMessage, error) {
	return f.listQuery(ctx, c, path, items, url.Values{})
}

// listQuery is list with extra query parameters, which are sent with every
// page.
func (f *pageFlags) listQuery(ctx context.Context, c *play.Client, path, items string, query url.Values) (json.RawMessage, error) {
	if f.size > 0 {
		query.Set("pageSize", strconv.Itoa(f.size))
	}
	if f.token != "" {
		query.Set("pageToken", f.token)
	}
	raw, err := c.Do(ctx, http.MethodGet, path, query, nil)
	if err != nil || !f.paginate {
		return raw, err
	}
	all := []json.RawMessage{}
	for {
		var page map[string]json.RawMessage
		if err := json.Unmarshal(nonEmpty(raw), &page); err != nil {
			return nil, fmt.Errorf("decode API response: %w", err)
		}
		var pageItems []json.RawMessage
		if data, ok := page[items]; ok {
			if err := json.Unmarshal(data, &pageItems); err != nil {
				return nil, fmt.Errorf("decode API response: %w", err)
			}
		}
		all = append(all, pageItems...)
		var next string
		if data, ok := page["nextPageToken"]; ok {
			_ = json.Unmarshal(data, &next)
		}
		if next == "" {
			break
		}
		query.Set("pageToken", next)
		if raw, err = c.Do(ctx, http.MethodGet, path, query, nil); err != nil {
			return nil, err
		}
	}
	return json.Marshal(map[string]any{items: all})
}

// languages lists the languageCode of each entry in a listings array.
func listingLanguages(obj play.Object) string {
	var langs []string
	for _, l := range play.Objects(obj, "listings") {
		langs = append(langs, play.String(l, "languageCode"))
	}
	return strings.Join(langs, ", ")
}

func newSubscriptionsCmd(a *app) *cobra.Command {
	cmd := group("subscriptions", "Manage subscriptions, base plans and offers",
		`Read an app's subscriptions with their base plans and offers, and create
or change them.
`+productWriteNote("subscriptions", "--product-id premium", "premium.json"))

	listPages := &pageFlags{}
	list := &cobra.Command{
		Use:     "list",
		Short:   "List subscriptions and their base plans",
		Example: "  playship subscriptions list --paginate",
		Args:    noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := listPages.check(cmd); err != nil {
				return err
			}
			pkg, err := a.packageName()
			if err != nil {
				return err
			}
			c, err := a.api(cmd.Context())
			if err != nil {
				return err
			}
			raw, err := listPages.list(cmd.Context(), c, play.AppPath(pkg, "subscriptions"), "subscriptions")
			if err != nil {
				return err
			}
			return a.print(raw, func(obj play.Object) *output.TableData {
				t := &output.TableData{Headers: []string{"PRODUCT ID", "BASE PLANS", "LISTINGS"}}
				for _, sub := range play.Objects(obj, "subscriptions") {
					var plans []string
					for _, bp := range play.Objects(sub, "basePlans") {
						plans = append(plans, play.String(bp, "basePlanId")+" ("+strings.ToLower(play.String(bp, "state"))+")")
					}
					t.Rows = append(t.Rows, []string{play.String(sub, "productId"), strings.Join(plans, ", "), listingLanguages(sub)})
				}
				return t
			})
		},
	}
	listPages.register(list)

	var getID string
	get := &cobra.Command{
		Use:   "get",
		Short: "Show one subscription",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if getID == "" {
				return usagef("--product-id is required")
			}
			pkg, err := a.packageName()
			if err != nil {
				return err
			}
			c, err := a.api(cmd.Context())
			if err != nil {
				return err
			}
			raw, err := c.Do(cmd.Context(), http.MethodGet, play.AppPath(pkg, "subscriptions", getID), nil, nil)
			if err != nil {
				return err
			}
			return a.print(raw, nil)
		},
	}
	get.Flags().StringVar(&getID, "product-id", "", "subscription product ID")

	var offersProduct, offersPlan string
	offersPages := &pageFlags{}
	offers := &cobra.Command{
		Use:   "offers",
		Short: "List subscription offers, or change one",
		Long: `List the offers on a subscription's base plans. With no flags, every offer
in the app is listed; --product-id narrows to one subscription and
--base-plan-id to one of its base plans.

The commands below it show, create and change single offers.`,
		Example: `  playship subscriptions offers
  playship subscriptions offers --product-id premium --base-plan-id monthly`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := offersPages.check(cmd); err != nil {
				return err
			}
			// "-" is the API's wildcard; a base plan can only be named
			// together with its subscription.
			if offersProduct == "" && offersPlan != "" {
				return usagef("--base-plan-id needs --product-id")
			}
			product, plan := offersProduct, offersPlan
			if product == "" {
				product = "-"
			}
			if plan == "" {
				plan = "-"
			}
			pkg, err := a.packageName()
			if err != nil {
				return err
			}
			c, err := a.api(cmd.Context())
			if err != nil {
				return err
			}
			path := play.AppPath(pkg, "subscriptions", product, "basePlans", plan, "offers")
			raw, err := offersPages.list(cmd.Context(), c, path, "subscriptionOffers")
			if err != nil {
				return err
			}
			return a.print(raw, func(obj play.Object) *output.TableData {
				t := &output.TableData{Headers: []string{"PRODUCT ID", "BASE PLAN", "OFFER ID", "STATE"}}
				for _, o := range play.Objects(obj, "subscriptionOffers") {
					t.Rows = append(t.Rows, []string{play.String(o, "productId"), play.String(o, "basePlanId"), play.String(o, "offerId"), strings.ToLower(play.String(o, "state"))})
				}
				return t
			})
		},
	}
	offers.Flags().StringVar(&offersProduct, "product-id", "", "only offers of this subscription")
	offers.Flags().StringVar(&offersPlan, "base-plan-id", "", "only offers of this base plan (needs --product-id)")
	offersPages.register(offers)

	offers.AddCommand(offerWriteCommands(a)...)
	cmd.AddCommand(list, get, offers)
	cmd.AddCommand(subscriptionWriteCommands(a)...)
	return cmd
}

func newProductsCmd(a *app) *cobra.Command {
	cmd := group("products", "Manage one-time products",
		`Read an app's one-time products (in-app purchases that are not
subscriptions) with their purchase options, and create or change them.
`+productWriteNote("products", "--product-id coins", "coins.json"))

	listPages := &pageFlags{}
	list := &cobra.Command{
		Use:     "list",
		Short:   "List one-time products",
		Example: "  playship products list --paginate",
		Args:    noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := listPages.check(cmd); err != nil {
				return err
			}
			pkg, err := a.packageName()
			if err != nil {
				return err
			}
			c, err := a.api(cmd.Context())
			if err != nil {
				return err
			}
			raw, err := listPages.list(cmd.Context(), c, play.AppPath(pkg, "oneTimeProducts"), "oneTimeProducts")
			if err != nil {
				return err
			}
			return a.print(raw, func(obj play.Object) *output.TableData {
				t := &output.TableData{Headers: []string{"PRODUCT ID", "PURCHASE OPTIONS", "LISTINGS"}}
				for _, p := range play.Objects(obj, "oneTimeProducts") {
					var options []string
					for _, o := range play.Objects(p, "purchaseOptions") {
						options = append(options, play.String(o, "purchaseOptionId")+" ("+strings.ToLower(play.String(o, "state"))+")")
					}
					t.Rows = append(t.Rows, []string{play.String(p, "productId"), strings.Join(options, ", "), listingLanguages(p)})
				}
				return t
			})
		},
	}
	listPages.register(list)

	var getID string
	get := &cobra.Command{
		Use:   "get",
		Short: "Show one one-time product",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if getID == "" {
				return usagef("--product-id is required")
			}
			pkg, err := a.packageName()
			if err != nil {
				return err
			}
			c, err := a.api(cmd.Context())
			if err != nil {
				return err
			}
			raw, err := c.Do(cmd.Context(), http.MethodGet, play.AppPath(pkg, "oneTimeProducts", getID), nil, nil)
			if err != nil {
				return err
			}
			return a.print(raw, nil)
		},
	}
	get.Flags().StringVar(&getID, "product-id", "", "one-time product ID")

	cmd.AddCommand(list, get)
	cmd.AddCommand(productWriteCommands(a)...)
	cmd.AddCommand(purchaseOptionCommands(a), productOfferCommands(a))
	return cmd
}
