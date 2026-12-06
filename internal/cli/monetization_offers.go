package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/dtkachuk28/playship/internal/output"
	"github.com/dtkachuk28/playship/internal/play"
)

func init() {
	idFlagHelp["purchase-option-id"] = "purchase option ID"
}

// purchaseOptionCommands manage the purchase options of a one-time product.
// Their contents (prices, availability) are part of the product and are
// changed with "products update"; these change their state.
// https://developers.google.com/android-publisher/api-ref/rest/v3/monetization.onetimeproducts.purchaseOptions
func purchaseOptionCommands(a *app) *cobra.Command {
	cmd := group("purchase-options", "Activate, deactivate and delete purchase options",
		`Change the state of a one-time product's purchase options. A purchase
option is one way to buy the product (buy, or rent, with its prices and
availability). To add one or change its prices, update the product with
`+"`playship products update`"+`.

These take effect at once and have no dry run, so each needs --confirm.`)
	ids := []string{"product-id", "purchase-option-id"}
	optionsPath := func(pkg string, v []string) string {
		return play.AppPath(pkg, "oneTimeProducts", v[0], "purchaseOptions")
	}
	ref := func(pkg string, v []string) play.Object {
		return play.Object{"packageName": pkg, "productId": v[0], "purchaseOptionId": v[1]}
	}
	state := func(field string) func(ctx context.Context, c *play.Client, pkg string, v []string) (json.RawMessage, error) {
		return func(ctx context.Context, c *play.Client, pkg string, v []string) (json.RawMessage, error) {
			body := play.Object{"requests": []play.Object{{field: ref(pkg, v)}}}
			return c.Do(ctx, http.MethodPost, optionsPath(pkg, v)+":batchUpdateStates", nil, body)
		}
	}
	activate := productAction{
		use: "activate", short: "Make a purchase option available to buy",
		long:    "Activate a purchase option of a one-time product, so users can buy the product with it.",
		example: "  playship products purchase-options activate --product-id coins --purchase-option-id buy --confirm",
		what:    "makes the purchase option available to buy", ids: ids,
		run: state("activatePurchaseOptionRequest"),
	}.command(a)
	deactivate := productAction{
		use: "deactivate", short: "Stop selling a purchase option",
		long:    "Deactivate a purchase option of a one-time product. Users can no longer buy the product with it; past purchases are not affected.",
		example: "  playship products purchase-options deactivate --product-id coins --purchase-option-id buy --confirm",
		what:    "stops the purchase option being sold", ids: ids,
		run: state("deactivatePurchaseOptionRequest"),
	}.command(a)

	var force bool
	del := productAction{
		use: "delete", short: "Delete a purchase option",
		long: `Delete a purchase option of a one-time product. It cannot be undone. If
the purchase option has offers, Google Play refuses unless --force is
given, which deletes the offers too.`,
		example: "  playship products purchase-options delete --product-id coins --purchase-option-id rent --confirm",
		what:    "deletes the purchase option", ids: ids,
		run: func(ctx context.Context, c *play.Client, pkg string, v []string) (json.RawMessage, error) {
			req := ref(pkg, v)
			if force {
				req["force"] = true
			}
			return c.Do(ctx, http.MethodPost, optionsPath(pkg, v)+":batchDelete", nil, play.Object{"requests": []play.Object{req}})
		},
	}.command(a)
	del.Flags().BoolVar(&force, "force", false, "also delete the purchase option's offers")

	cmd.AddCommand(activate, deactivate, del)
	return cmd
}

// productOfferCommands manage the offers of a one-time product's purchase
// options: discounts, pre-orders and game rewards.
// https://developers.google.com/android-publisher/api-ref/rest/v3/monetization.onetimeproducts.purchaseOptions.offers
func productOfferCommands(a *app) *cobra.Command {
	cmd := group("offers", "Manage the offers of one-time products",
		`List, read, create and change the offers of a one-time product's purchase
options: discounted offers, pre-orders and game reward offers.

Every change takes effect at once and has no dry run, so each needs
--confirm. Offers are created in the draft state; activate them with
`+"`playship products offers activate`"+`.`)

	offerPath := func(pkg, product, option string) string {
		return play.AppPath(pkg, "oneTimeProducts", product, "purchaseOptions", option, "offers")
	}

	pages := &pageFlags{}
	var listProduct, listOption string
	list := &cobra.Command{
		Use:   "list",
		Short: "List offers of one-time products",
		Long: `List offers. Without flags it lists every offer of the app; --product-id
narrows it to one product, and --purchase-option-id to one of its
purchase options.`,
		Example: `  playship products offers list --paginate
  playship products offers list --product-id coins --purchase-option-id buy`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := pages.check(cmd); err != nil {
				return err
			}
			product, option := listProduct, listOption
			if product == "" {
				product = "-"
			}
			if option == "" {
				option = "-"
			}
			if product == "-" && option != "-" {
				return usagef("--purchase-option-id needs --product-id")
			}
			pkg, err := a.packageName()
			if err != nil {
				return err
			}
			c, err := a.api(cmd.Context())
			if err != nil {
				return err
			}
			raw, err := pages.list(cmd.Context(), c, offerPath(pkg, product, option), "oneTimeProductOffers")
			if err != nil {
				return err
			}
			return a.print(raw, func(obj play.Object) *output.TableData {
				t := &output.TableData{Headers: []string{"PRODUCT ID", "PURCHASE OPTION", "OFFER ID", "KIND", "STATE"}}
				for _, o := range play.Objects(obj, "oneTimeProductOffers") {
					t.Rows = append(t.Rows, []string{
						play.String(o, "productId"), play.String(o, "purchaseOptionId"), play.String(o, "offerId"),
						offerKind(o), strings.ToLower(play.String(o, "state")),
					})
				}
				return t
			})
		},
	}
	list.Flags().StringVar(&listProduct, "product-id", "", "only this one-time product's offers")
	list.Flags().StringVar(&listOption, "purchase-option-id", "", "only this purchase option's offers (needs --product-id)")
	pages.register(list)

	var getIDs [3]string
	get := &cobra.Command{
		Use:   "get",
		Short: "Show one offer of a one-time product",
		Long: `Show one offer. The output is the OneTimeProductOffer resource, so it can
be edited and sent back with "playship products offers update".`,
		Example: "  playship products offers get --product-id coins --purchase-option-id buy --offer-id launch > launch.json",
		Args:    noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := requireFlags("product-id", getIDs[0], "purchase-option-id", getIDs[1], "offer-id", getIDs[2]); err != nil {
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
			req := play.Object{"packageName": pkg, "productId": getIDs[0], "purchaseOptionId": getIDs[1], "offerId": getIDs[2]}
			raw, err := c.Do(cmd.Context(), http.MethodPost, offerPath(pkg, getIDs[0], getIDs[1])+":batchGet", nil, play.Object{"requests": []play.Object{req}})
			if err != nil {
				return err
			}
			offer, err := onlyItem(raw, "oneTimeProductOffers")
			if err != nil {
				return err
			}
			return a.print(offer, nil)
		},
	}
	get.Flags().StringVar(&getIDs[0], "product-id", "", "one-time product ID")
	get.Flags().StringVar(&getIDs[1], "purchase-option-id", "", "purchase option ID")
	get.Flags().StringVar(&getIDs[2], "offer-id", "", "offer ID")

	write := func(use, short, long, example, what string, create bool) *cobra.Command {
		var flags resourceFlags
		var ids [3]string
		cmd := &cobra.Command{
			Use: use, Short: short, Long: long, Example: example, Args: noArgs,
			RunE: func(cmd *cobra.Command, _ []string) error {
				pkg, err := a.packageName()
				if err != nil {
					return err
				}
				obj, resolved, err := flags.read(a, pkg,
					resourceID{"productId", "product-id", ids[0]},
					resourceID{"purchaseOptionId", "purchase-option-id", ids[1]},
					resourceID{"offerId", "offer-id", ids[2]})
				if err != nil {
					return err
				}
				if err := needConfirm(flags.confirm, what); err != nil {
					return err
				}
				c, err := a.api(cmd.Context())
				if err != nil {
					return err
				}
				query, err := flags.query(cmd.Context(), a, c, pkg, obj, true)
				if err != nil {
					return err
				}
				// The batch method takes these in each request, not in the URL.
				req := play.Object{
					"oneTimeProductOffer": obj,
					"updateMask":          query.Get("updateMask"),
					"regionsVersion":      play.Object{"version": query.Get("regionsVersion.version")},
				}
				if create || flags.allowMissing {
					req["allowMissing"] = true
				}
				raw, err := c.Do(cmd.Context(), http.MethodPost,
					offerPath(pkg, resolved["productId"], resolved["purchaseOptionId"])+":batchUpdate", nil,
					play.Object{"requests": []play.Object{req}})
				if err != nil {
					return err
				}
				return a.print(raw, nil)
			},
		}
		cmd.Flags().StringVar(&ids[0], "product-id", "", "one-time product ID (default: the file's productId)")
		cmd.Flags().StringVar(&ids[1], "purchase-option-id", "", "purchase option ID (default: the file's purchaseOptionId)")
		cmd.Flags().StringVar(&ids[2], "offer-id", "", "offer ID (default: the file's offerId)")
		flags.register(cmd, true)
		if create {
			// Creating always allows a missing offer; the flag means nothing.
			_ = cmd.Flags().MarkHidden("allow-missing")
		}
		return cmd
	}
	create := write("create", "Create an offer from a JSON file",
		`Create an offer of a one-time product's purchase option. The file is a
OneTimeProductOffer resource: one of discountedOffer, preOrderOffer or
gameRewardOffer, and regionalPricingAndAvailabilityConfigs. It is created
as a draft. If the offer already exists it is updated instead: the API has
one method for both. Requires --confirm.`,
		"  playship products offers create --file launch.json --confirm", "creates an offer", true)
	update := write("update", "Update an offer from a JSON file",
		`Update an offer of a one-time product's purchase option. Only the fields
in the file are written, or those named by --update-mask. Requires
--confirm.`,
		`  playship products offers get --product-id coins --purchase-option-id buy --offer-id launch > launch.json
  playship products offers update --file launch.json --confirm`, "changes an offer", false)

	ids := []string{"product-id", "purchase-option-id", "offer-id"}
	ref := func(pkg string, v []string) play.Object {
		return play.Object{"packageName": pkg, "productId": v[0], "purchaseOptionId": v[1], "offerId": v[2]}
	}
	action := func(verb string) func(ctx context.Context, c *play.Client, pkg string, v []string) (json.RawMessage, error) {
		return func(ctx context.Context, c *play.Client, pkg string, v []string) (json.RawMessage, error) {
			return c.Do(ctx, http.MethodPost, offerPath(pkg, v[0], v[1])+"/"+v[2]+":"+verb, nil, ref(pkg, v))
		}
	}
	cmd.AddCommand(list, get, create, update,
		productAction{
			use: "activate", short: "Make an offer available",
			long:    "Activate an offer of a one-time product, so eligible users get it.",
			example: "  playship products offers activate --product-id coins --purchase-option-id buy --offer-id launch --confirm",
			what:    "makes the offer available", ids: ids, run: action("activate"),
		}.command(a),
		productAction{
			use: "deactivate", short: "Stop an offer",
			long:    "Deactivate a discounted or game reward offer of a one-time product. Users no longer get it.",
			example: "  playship products offers deactivate --product-id coins --purchase-option-id buy --offer-id launch --confirm",
			what:    "stops the offer", ids: ids, run: action("deactivate"),
		}.command(a),
		productAction{
			use: "cancel", short: "Cancel a pre-order offer",
			long: `Cancel a pre-order offer. Its pending pre-orders are cancelled too, and
the offer cannot be made available again.`,
			example: "  playship products offers cancel --product-id album --purchase-option-id buy --offer-id preorder --confirm",
			what:    "cancels the offer and its pending pre-orders", ids: ids, run: action("cancel"),
		}.command(a),
		productAction{
			use: "delete", short: "Delete an offer",
			long:    "Delete an offer of a one-time product. It cannot be undone.",
			example: "  playship products offers delete --product-id coins --purchase-option-id buy --offer-id launch --confirm",
			what:    "deletes the offer", ids: ids,
			run: func(ctx context.Context, c *play.Client, pkg string, v []string) (json.RawMessage, error) {
				return c.Do(ctx, http.MethodPost, offerPath(pkg, v[0], v[1])+":batchDelete", nil, play.Object{"requests": []play.Object{ref(pkg, v)}})
			},
		}.command(a),
	)
	return cmd
}

// offerKind names which kind of one-time product offer o is.
func offerKind(o play.Object) string {
	for _, k := range []struct{ field, name string }{
		{"discountedOffer", "discounted"}, {"preOrderOffer", "pre-order"}, {"gameRewardOffer", "game reward"},
	} {
		if _, ok := o[k.field]; ok {
			return k.name
		}
	}
	return ""
}

// onlyItem returns the single element of a batch response's list, as the
// API sent it.
func onlyItem(raw json.RawMessage, field string) (json.RawMessage, error) {
	var resp map[string][]json.RawMessage
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, fmt.Errorf("unexpected response: %w", err)
	}
	if len(resp[field]) != 1 {
		return nil, fmt.Errorf("Google Play returned %d results for one request", len(resp[field]))
	}
	return resp[field][0], nil
}

var regionCode = regexp.MustCompile(`^[A-Z]{2}$`)

// newMigratePricesCmd moves subscribers on old prices of a base plan to its
// current price.
// https://developers.google.com/android-publisher/api-ref/rest/v3/monetization.subscriptions.basePlans/migratePrices
func newMigratePricesCmd(a *app) *cobra.Command {
	var (
		product, plan, before, increase, regionsVersion string
		regions                                         []string
		confirm                                         bool
	)
	cmd := &cobra.Command{
		Use:   "migrate-prices",
		Short: "Move subscribers on older prices to a base plan's current price",
		Long: `Move the subscribers of a base plan who pay an older price (a legacy
price cohort) to its current price, in the given regions. Change the
price first with "playship subscriptions update"; this then applies it
to existing subscribers.

Subscribers who joined before --before are moved; newer ones already pay
the current price. Google Play notifies them. A price decrease applies at
their next billing date; an increase after a notice period that depends
on the region and on --increase-type: opt-in (they must accept it, or the
subscription is cancelled) or opt-out (they are notified but need not
accept it). An opt-out increase beyond Google Play's regional, frequency
or amount limits proceeds as opt-in, and an app's first opt-out increase
must be started in Play Console.

It takes effect at once and cannot be undone, so it needs --confirm.`,
		Example: `  playship subscriptions base-plans migrate-prices --product-id premium --base-plan-id monthly \
    --region US --region CA --before 2026-12-01T00:00:00Z --confirm`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := requireFlags("product-id", product, "base-plan-id", plan, "before", before); err != nil {
				return err
			}
			if len(regions) == 0 {
				return usagef("--region is required: the regions to migrate, e.g. --region US --region CA")
			}
			if _, err := time.Parse(time.RFC3339, before); err != nil {
				return usagef("--before %q is not a time like 2026-12-01T00:00:00Z", before)
			}
			var increaseType string
			switch increase {
			case "":
			case "opt-in":
				increaseType = "PRICE_INCREASE_TYPE_OPT_IN"
			case "opt-out":
				increaseType = "PRICE_INCREASE_TYPE_OPT_OUT"
			default:
				return usagef("--increase-type must be opt-in or opt-out, not %q", increase)
			}
			var migrations []play.Object
			seen := map[string]bool{}
			for _, r := range regions {
				r = strings.ToUpper(strings.TrimSpace(r))
				if !regionCode.MatchString(r) {
					return usagef("--region %q is not a two-letter region code such as US", r)
				}
				if seen[r] {
					continue
				}
				seen[r] = true
				m := play.Object{"regionCode": r, "oldestAllowedPriceVersionTime": before}
				if increaseType != "" {
					m["priceIncreaseType"] = increaseType
				}
				migrations = append(migrations, m)
			}
			if err := needConfirm(confirm, "moves subscribers to the current price and notifies them"); err != nil {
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
			version := regionsVersion
			if version == "" {
				if version, err = c.CurrentRegionsVersion(cmd.Context(), pkg); err != nil {
					return err
				}
				a.notef("Using regions version %s, the current one.", version)
			}
			body := play.Object{
				"packageName":             pkg,
				"productId":               product,
				"basePlanId":              plan,
				"regionsVersion":          play.Object{"version": version},
				"regionalPriceMigrations": migrations,
			}
			raw, err := c.Do(cmd.Context(), http.MethodPost,
				play.AppPath(pkg, "subscriptions", product, "basePlans", plan)+":migratePrices", nil, body)
			if err != nil {
				return err
			}
			return a.print(nonEmpty(raw), nil)
		},
	}
	fl := cmd.Flags()
	fl.StringVar(&product, "product-id", "", "subscription product ID")
	fl.StringVar(&plan, "base-plan-id", "", "base plan ID")
	fl.StringSliceVar(&regions, "region", nil, "region code to migrate, e.g. US (repeatable)")
	fl.StringVar(&before, "before", "", "move subscribers whose price is older than this time (RFC 3339)")
	fl.StringVar(&increase, "increase-type", "", "for a price increase: opt-in or opt-out (default: Google Play's)")
	fl.StringVar(&regionsVersion, "regions-version", "", "version of Google's list of regions, e.g. 2026/01 (default: ask Google for the current one)")
	fl.BoolVar(&confirm, "confirm", false, "apply the change")
	return cmd
}
