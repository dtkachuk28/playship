package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"sort"

	"github.com/spf13/cobra"

	"github.com/dtkachuk28/playship/internal/output"
	"github.com/dtkachuk28/playship/internal/play"
)

const productWriteHelp = `
Changes to products are not staged in an edit: they take effect at once and
there is no dry run, so each one needs --confirm.

The resource is given as a JSON file in the API's own shape, which is what
the matching get command prints. A good way to change something is to save
that output, edit it and send it back:

  playship %[1]s get %[2]s > %[3]s
  playship %[1]s update %[2]s --file %[3]s --confirm

An update writes the fields that are in the file and leaves the others as
they are; --update-mask names the fields to write when that is not what
you want. Google requires the version of its list of regions with every
write. playship asks Google for the current one unless --regions-version
is given.`

// resourceFlags are the flags of commands that send a product resource.
type resourceFlags struct {
	file           string
	updateMask     string
	regionsVersion string
	allowMissing   bool
	confirm        bool
}

func (f *resourceFlags) register(cmd *cobra.Command, update bool) {
	fl := cmd.Flags()
	fl.StringVar(&f.file, "file", "", "JSON file with the resource, or - for standard input")
	fl.StringVar(&f.regionsVersion, "regions-version", "", "version of Google's list of regions, e.g. 2026/01 (default: ask Google for the current one)")
	fl.BoolVar(&f.confirm, "confirm", false, "apply the change")
	if update {
		fl.StringVar(&f.updateMask, "update-mask", "", "comma-separated fields to write (default: the fields present in the file)")
		fl.BoolVar(&f.allowMissing, "allow-missing", false, "create the resource if it does not exist")
	}
}

// read loads the resource and checks it against the IDs given as flags.
// ids maps a field of the resource to the flag that names it and the
// flag's value; a field that is empty in both places is an error, and so is
// a file that disagrees with a flag. The resolved IDs are written back
// into the resource and returned by field name.
func (f *resourceFlags) read(a *app, pkg string, ids ...resourceID) (play.Object, map[string]string, error) {
	if f.file == "" {
		return nil, nil, usagef("--file is required")
	}
	var data []byte
	var err error
	if f.file == "-" {
		data, err = io.ReadAll(a.In)
	} else {
		data, err = os.ReadFile(f.file)
	}
	if err != nil {
		return nil, nil, usagef("cannot read --file: %v", err)
	}
	obj, err := play.DecodeResource(data)
	if err != nil {
		return nil, nil, usagef("--file is not a JSON object: %v", err)
	}
	if in, _ := obj["packageName"].(string); in != "" && in != pkg {
		return nil, nil, usagef("the file is for package %s, but the selected package is %s", in, pkg)
	}
	obj["packageName"] = pkg
	resolved := map[string]string{}
	for _, id := range ids {
		in, _ := obj[id.field].(string)
		switch {
		case id.value == "" && in == "":
			return nil, nil, usagef("--%s is required (the file has no %s either)", id.flag, id.field)
		case id.value != "" && in != "" && in != id.value:
			return nil, nil, usagef("--%s is %s, but the file's %s is %s", id.flag, id.value, id.field, in)
		case id.value == "":
			resolved[id.field] = in
		default:
			resolved[id.field] = id.value
		}
		obj[id.field] = resolved[id.field]
	}
	return obj, resolved, nil
}

type resourceID struct{ field, flag, value string }

// query builds the parameters every product write needs.
func (f *resourceFlags) query(ctx context.Context, a *app, c *play.Client, pkg string, obj play.Object, update bool) (url.Values, error) {
	query := url.Values{}
	if update {
		mask := f.updateMask
		if mask == "" {
			mask = play.UpdateMask(obj)
		}
		if mask == "" {
			return nil, usagef("the file has no field to update")
		}
		query.Set("updateMask", mask)
		if f.allowMissing {
			query.Set("allowMissing", "true")
		}
	}
	version := f.regionsVersion
	if version == "" {
		var err error
		if version, err = c.CurrentRegionsVersion(ctx, pkg); err != nil {
			return nil, err
		}
		a.notef("Using regions version %s, the current one.", version)
	}
	query.Set("regionsVersion.version", version)
	return query, nil
}

// needConfirm is the gate of every product write.
func needConfirm(confirm bool, what string) error {
	if !confirm {
		return usagef("this %s at once, and there is no dry run; pass --confirm to do it", what)
	}
	return nil
}

func requireFlags(pairs ...string) error {
	for i := 0; i < len(pairs); i += 2 {
		if pairs[i+1] == "" {
			return usagef("--%s is required", pairs[i])
		}
	}
	return nil
}

// productAction builds a command that acts on a resource named by ID
// flags, with no body of its own: activate, deactivate, delete.
type productAction struct {
	use, short, long, example string
	// what completes "this ... at once" in the confirmation message.
	what string
	// ids are the ID flags, outermost first: product-id, base-plan-id, offer-id.
	ids []string
	// run sends the request. ids holds the flag values in order.
	run func(ctx context.Context, c *play.Client, pkg string, ids []string) (json.RawMessage, error)
}

var idFlagHelp = map[string]string{
	"product-id":   "product ID",
	"base-plan-id": "base plan ID",
	"offer-id":     "offer ID",
}

func (p productAction) command(a *app) *cobra.Command {
	values := make([]string, len(p.ids))
	var confirm bool
	cmd := &cobra.Command{
		Use: p.use, Short: p.short, Long: p.long + " Requires --confirm.", Example: p.example, Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			var pairs []string
			for i, name := range p.ids {
				pairs = append(pairs, name, values[i])
			}
			if err := requireFlags(pairs...); err != nil {
				return err
			}
			if err := needConfirm(confirm, p.what); err != nil {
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
			raw, err := p.run(cmd.Context(), c, pkg, values)
			if err != nil {
				return err
			}
			return a.print(nonEmpty(raw), nil)
		},
	}
	for i, name := range p.ids {
		cmd.Flags().StringVar(&values[i], name, "", idFlagHelp[name])
	}
	cmd.Flags().BoolVar(&confirm, "confirm", false, "apply the change")
	return cmd
}

func newPricingCmd(a *app) *cobra.Command {
	cmd := group("pricing", "Work out regional prices",
		`Helpers for pricing products.`)
	var price, currency, taxCategory string
	convert := &cobra.Command{
		Use:   "convert",
		Short: "Convert a price into a price for every region",
		Long: `Ask Google Play what a price is in every region it sells in, using today's
exchange rates and each country's pricing patterns. The price given is
before tax.

This only calculates; nothing is changed. The answer has the shape that
regional prices take in a subscription's base plan or a product's purchase
option, and it reports the current regions version.`,
		Example: `  playship pricing convert --price 4.99 --currency USD
  playship pricing convert --price 4.99 --currency USD --output table`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := requireFlags("price", price, "currency", currency); err != nil {
				return err
			}
			money, err := play.ParseMoney(price, currency)
			if err != nil {
				return usagef("%v", err)
			}
			body := play.Object{"price": money}
			if taxCategory != "" {
				body["productTaxCategoryCode"] = taxCategory
			}
			pkg, err := a.packageName()
			if err != nil {
				return err
			}
			c, err := a.api(cmd.Context())
			if err != nil {
				return err
			}
			raw, err := c.Do(cmd.Context(), http.MethodPost, play.ConvertPricesPath(pkg), nil, body)
			if err != nil {
				return err
			}
			return a.print(raw, convertedPricesTable)
		},
	}
	convert.Flags().StringVar(&price, "price", "", "price before tax, e.g. 4.99")
	convert.Flags().StringVar(&currency, "currency", "", "currency of --price, a three-letter code such as USD")
	convert.Flags().StringVar(&taxCategory, "tax-category", "", "product tax category code, if the product has one")
	cmd.AddCommand(convert)
	return cmd
}

func convertedPricesTable(obj play.Object) *output.TableData {
	t := &output.TableData{Headers: []string{"REGION", "PRICE", "TAX"}}
	regions, _ := obj["convertedRegionPrices"].(play.Object)
	codes := make([]string, 0, len(regions))
	for code := range regions {
		codes = append(codes, code)
	}
	sort.Strings(codes)
	for _, code := range codes {
		region, _ := regions[code].(play.Object)
		t.Rows = append(t.Rows, []string{code, moneyCell(region["price"]), moneyCell(region["taxAmount"])})
	}
	return t
}

// moneyCell formats a decoded google.type.Money.
func moneyCell(v any) string {
	obj, ok := v.(play.Object)
	if !ok {
		return ""
	}
	m := play.Money{CurrencyCode: play.String(obj, "currencyCode"), Units: play.String(obj, "units")}
	switch n := obj["nanos"].(type) {
	case float64:
		m.Nanos = int64(n)
	case json.Number:
		m.Nanos, _ = n.Int64()
	}
	return m.String()
}

// subscriptionWriteCommands are the commands that change subscriptions and
// their base plans.
func subscriptionWriteCommands(a *app) []*cobra.Command {
	var createID string
	var createFlags resourceFlags
	create := &cobra.Command{
		Use:   "create",
		Short: "Create a subscription from a JSON file",
		Long: `Create a subscription. The file is a Subscription resource with its
listings and, usually, its base plans. Base plans start as drafts; activate
them with ` + "`playship subscriptions base-plans activate`" + `. Requires --confirm.`,
		Example: `  playship subscriptions create --file premium.json --confirm
  playship subscriptions create --product-id premium --file premium.json --confirm`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			pkg, err := a.packageName()
			if err != nil {
				return err
			}
			obj, ids, err := createFlags.read(a, pkg, resourceID{"productId", "product-id", createID})
			if err != nil {
				return err
			}
			if err := needConfirm(createFlags.confirm, "creates a subscription"); err != nil {
				return err
			}
			c, err := a.api(cmd.Context())
			if err != nil {
				return err
			}
			query, err := createFlags.query(cmd.Context(), a, c, pkg, obj, false)
			if err != nil {
				return err
			}
			query.Set("productId", ids["productId"])
			raw, err := c.Do(cmd.Context(), http.MethodPost, play.AppPath(pkg, "subscriptions"), query, obj)
			if err != nil {
				return err
			}
			return a.print(raw, nil)
		},
	}
	create.Flags().StringVar(&createID, "product-id", "", "subscription product ID (default: the file's productId)")
	createFlags.register(create, false)

	var updateID string
	var updateFlags resourceFlags
	update := &cobra.Command{
		Use:   "update",
		Short: "Update a subscription from a JSON file",
		Long: `Update a subscription. The fields present in the file are written; other
fields keep their values. A list such as basePlans or listings is replaced
as a whole, so send every entry it should have. Requires --confirm.`,
		Example: `  playship subscriptions get --product-id premium > premium.json
  playship subscriptions update --product-id premium --file premium.json --confirm
  playship subscriptions update --file premium.json --update-mask listings --confirm`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			pkg, err := a.packageName()
			if err != nil {
				return err
			}
			obj, ids, err := updateFlags.read(a, pkg, resourceID{"productId", "product-id", updateID})
			if err != nil {
				return err
			}
			if err := needConfirm(updateFlags.confirm, "changes a subscription"); err != nil {
				return err
			}
			c, err := a.api(cmd.Context())
			if err != nil {
				return err
			}
			query, err := updateFlags.query(cmd.Context(), a, c, pkg, obj, true)
			if err != nil {
				return err
			}
			raw, err := c.Do(cmd.Context(), http.MethodPatch, play.AppPath(pkg, "subscriptions", ids["productId"]), query, obj)
			if err != nil {
				return err
			}
			return a.print(raw, nil)
		},
	}
	update.Flags().StringVar(&updateID, "product-id", "", "subscription product ID (default: the file's productId)")
	updateFlags.register(update, true)

	del := productAction{
		use: "delete", short: "Delete a subscription",
		long:    "Delete a subscription. Google Play only allows this for a subscription that never had a published base plan.",
		example: "  playship subscriptions delete --product-id premium --confirm",
		what:    "deletes the subscription", ids: []string{"product-id"},
		run: func(ctx context.Context, c *play.Client, pkg string, ids []string) (json.RawMessage, error) {
			return c.Do(ctx, http.MethodDelete, play.AppPath(pkg, "subscriptions", ids[0]), nil, nil)
		},
	}.command(a)

	basePlans := group("base-plans", "Activate, deactivate and delete base plans",
		`Change the state of a subscription's base plans. To add a base plan or
change its prices, update the subscription with
`+"`playship subscriptions update`"+`.

These take effect at once and have no dry run, so each needs --confirm.`)
	planPath := func(pkg string, ids []string) string {
		return play.AppPath(pkg, "subscriptions", ids[0], "basePlans", ids[1])
	}
	planBody := func(pkg string, ids []string) play.Object {
		return play.Object{"packageName": pkg, "productId": ids[0], "basePlanId": ids[1]}
	}
	planIDs := []string{"product-id", "base-plan-id"}
	basePlans.AddCommand(
		newMigratePricesCmd(a),
		productAction{
			use: "activate", short: "Make a base plan available to new subscribers",
			long:    "Activate a base plan. Once active it can be bought, and it can no longer be deleted.",
			example: "  playship subscriptions base-plans activate --product-id premium --base-plan-id monthly --confirm",
			what:    "makes the base plan available to buy", ids: planIDs,
			run: func(ctx context.Context, c *play.Client, pkg string, ids []string) (json.RawMessage, error) {
				return c.Do(ctx, http.MethodPost, planPath(pkg, ids)+":activate", nil, planBody(pkg, ids))
			},
		}.command(a),
		productAction{
			use: "deactivate", short: "Stop selling a base plan to new subscribers",
			long:    "Deactivate a base plan. New subscribers can no longer buy it; existing subscribers keep their subscription.",
			example: "  playship subscriptions base-plans deactivate --product-id premium --base-plan-id monthly --confirm",
			what:    "stops the base plan being sold", ids: planIDs,
			run: func(ctx context.Context, c *play.Client, pkg string, ids []string) (json.RawMessage, error) {
				return c.Do(ctx, http.MethodPost, planPath(pkg, ids)+":deactivate", nil, planBody(pkg, ids))
			},
		}.command(a),
		productAction{
			use: "delete", short: "Delete a draft base plan",
			long:    "Delete a base plan. Google Play only allows this for a draft, and it cannot be undone.",
			example: "  playship subscriptions base-plans delete --product-id premium --base-plan-id monthly --confirm",
			what:    "deletes the base plan", ids: planIDs,
			run: func(ctx context.Context, c *play.Client, pkg string, ids []string) (json.RawMessage, error) {
				return c.Do(ctx, http.MethodDelete, planPath(pkg, ids), nil, nil)
			},
		}.command(a),
	)
	return []*cobra.Command{create, update, del, basePlans}
}

// offerWriteCommands are the commands below `subscriptions offers`.
func offerWriteCommands(a *app) []*cobra.Command {
	offerIDs := []string{"product-id", "base-plan-id", "offer-id"}
	offerPath := func(pkg string, ids []string) string {
		return play.AppPath(pkg, "subscriptions", ids[0], "basePlans", ids[1], "offers", ids[2])
	}
	offerBody := func(pkg string, ids []string) play.Object {
		return play.Object{"packageName": pkg, "productId": ids[0], "basePlanId": ids[1], "offerId": ids[2]}
	}

	var getIDs [3]string
	get := &cobra.Command{
		Use:     "get",
		Short:   "Show one offer",
		Example: "  playship subscriptions offers get --product-id premium --base-plan-id monthly --offer-id trial",
		Args:    noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := requireFlags("product-id", getIDs[0], "base-plan-id", getIDs[1], "offer-id", getIDs[2]); err != nil {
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
			raw, err := c.Do(cmd.Context(), http.MethodGet, offerPath(pkg, getIDs[:]), nil, nil)
			if err != nil {
				return err
			}
			return a.print(raw, nil)
		},
	}
	for i, name := range offerIDs {
		get.Flags().StringVar(&getIDs[i], name, "", idFlagHelp[name])
	}

	// send is shared by create and update.
	send := func(use, short, long, example, what string, update bool) *cobra.Command {
		var ids [3]string
		var flags resourceFlags
		cmd := &cobra.Command{
			Use: use, Short: short, Long: long, Example: example, Args: noArgs,
			RunE: func(cmd *cobra.Command, _ []string) error {
				pkg, err := a.packageName()
				if err != nil {
					return err
				}
				obj, resolved, err := flags.read(a, pkg,
					resourceID{"productId", "product-id", ids[0]}, resourceID{"basePlanId", "base-plan-id", ids[1]}, resourceID{"offerId", "offer-id", ids[2]})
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
				query, err := flags.query(cmd.Context(), a, c, pkg, obj, update)
				if err != nil {
					return err
				}
				path := []string{resolved["productId"], resolved["basePlanId"], resolved["offerId"]}
				var raw json.RawMessage
				if update {
					raw, err = c.Do(cmd.Context(), http.MethodPatch, offerPath(pkg, path), query, obj)
				} else {
					query.Set("offerId", resolved["offerId"])
					raw, err = c.Do(cmd.Context(), http.MethodPost, play.AppPath(pkg, "subscriptions", path[0], "basePlans", path[1], "offers"), query, obj)
				}
				if err != nil {
					return err
				}
				return a.print(raw, nil)
			},
		}
		for i, name := range offerIDs {
			cmd.Flags().StringVar(&ids[i], name, "", idFlagHelp[name]+" (default: the file's)")
		}
		flags.register(cmd, update)
		return cmd
	}
	create := send("create", "Create an offer from a JSON file",
		`Create an offer on a base plan. The file is a SubscriptionOffer resource.
Only auto-renewing base plans can have offers. The offer starts as a
draft; activate it with `+"`playship subscriptions offers activate`"+`. Requires
--confirm.`,
		"  playship subscriptions offers create --file trial.json --confirm", "creates an offer", false)
	update := send("update", "Update an offer from a JSON file",
		`Update an offer. The fields present in the file are written; other fields
keep their values. Requires --confirm.`,
		`  playship subscriptions offers get --product-id premium --base-plan-id monthly --offer-id trial > trial.json
  playship subscriptions offers update --file trial.json --confirm`, "changes an offer", true)

	return []*cobra.Command{get, create, update,
		productAction{
			use: "activate", short: "Make an offer available to new subscribers",
			long:    "Activate an offer. It is only offered while its base plan is active too.",
			example: "  playship subscriptions offers activate --product-id premium --base-plan-id monthly --offer-id trial --confirm",
			what:    "makes the offer available", ids: offerIDs,
			run: func(ctx context.Context, c *play.Client, pkg string, ids []string) (json.RawMessage, error) {
				return c.Do(ctx, http.MethodPost, offerPath(pkg, ids)+":activate", nil, offerBody(pkg, ids))
			},
		}.command(a),
		productAction{
			use: "deactivate", short: "Stop offering an offer to new subscribers",
			long:    "Deactivate an offer. Existing subscribers keep their subscription.",
			example: "  playship subscriptions offers deactivate --product-id premium --base-plan-id monthly --offer-id trial --confirm",
			what:    "withdraws the offer", ids: offerIDs,
			run: func(ctx context.Context, c *play.Client, pkg string, ids []string) (json.RawMessage, error) {
				return c.Do(ctx, http.MethodPost, offerPath(pkg, ids)+":deactivate", nil, offerBody(pkg, ids))
			},
		}.command(a),
		productAction{
			use: "delete", short: "Delete a draft offer",
			long:    "Delete an offer. Google Play only allows this for a draft, and it cannot be undone.",
			example: "  playship subscriptions offers delete --product-id premium --base-plan-id monthly --offer-id trial --confirm",
			what:    "deletes the offer", ids: offerIDs,
			run: func(ctx context.Context, c *play.Client, pkg string, ids []string) (json.RawMessage, error) {
				return c.Do(ctx, http.MethodDelete, offerPath(pkg, ids), nil, nil)
			},
		}.command(a),
	}
}

// productWriteCommands are the commands that change one-time products.
func productWriteCommands(a *app) []*cobra.Command {
	// The API has one method for both: a patch that may create.
	send := func(use, short, long, example, what string, create bool) *cobra.Command {
		var id string
		var flags resourceFlags
		cmd := &cobra.Command{
			Use: use, Short: short, Long: long, Example: example, Args: noArgs,
			RunE: func(cmd *cobra.Command, _ []string) error {
				pkg, err := a.packageName()
				if err != nil {
					return err
				}
				obj, ids, err := flags.read(a, pkg, resourceID{"productId", "product-id", id})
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
				if create {
					flags.allowMissing = true
				}
				query, err := flags.query(cmd.Context(), a, c, pkg, obj, true)
				if err != nil {
					return err
				}
				// The discovery document spells this one path in lower case.
				raw, err := c.Do(cmd.Context(), http.MethodPatch, play.AppPath(pkg, "onetimeproducts", ids["productId"]), query, obj)
				if err != nil {
					return err
				}
				return a.print(raw, nil)
			},
		}
		cmd.Flags().StringVar(&id, "product-id", "", "one-time product ID (default: the file's productId)")
		flags.register(cmd, !create)
		return cmd
	}
	create := send("create", "Create a one-time product from a JSON file",
		`Create a one-time product. The file is a OneTimeProduct resource with its
listings and purchase options. If a product with this ID exists, it is
updated instead: the API has one method for both. Requires --confirm.`,
		"  playship products create --file coins.json --confirm", "creates a product", true)
	update := send("update", "Update a one-time product from a JSON file",
		`Update a one-time product. The fields present in the file are written;
other fields keep their values. A list such as purchaseOptions or listings
is replaced as a whole, so send every entry it should have. Requires
--confirm.`,
		`  playship products get --product-id coins > coins.json
  playship products update --file coins.json --confirm`, "changes a product", false)
	del := productAction{
		use: "delete", short: "Delete a one-time product",
		long:    "Delete a one-time product. It cannot be undone.",
		example: "  playship products delete --product-id coins --confirm",
		what:    "deletes the product", ids: []string{"product-id"},
		run: func(ctx context.Context, c *play.Client, pkg string, ids []string) (json.RawMessage, error) {
			return c.Do(ctx, http.MethodDelete, play.AppPath(pkg, "oneTimeProducts", ids[0]), nil, nil)
		},
	}.command(a)
	return []*cobra.Command{create, update, del}
}

func productWriteNote(command, idFlags, file string) string {
	return fmt.Sprintf(productWriteHelp, command, idFlags, file)
}
