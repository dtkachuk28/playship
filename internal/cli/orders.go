package cli

import (
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/dtkachuk28/playship/internal/output"
	"github.com/dtkachuk28/playship/internal/play"
)

const financialHelp = `
The account needs "View financial data" in Play Console to read orders and
purchases, and "Manage orders and subscriptions" to change them.`

func newOrdersCmd(a *app) *cobra.Command {
	cmd := group("orders", "Look up and refund orders, answer chargeback reviews",
		`Look up orders by their ID (the GPA.1234-5678-9012-34567 number on a
customer's receipt), refund them, and answer Google Play's review of a
chargeback request.
`+financialHelp)

	var ids []string
	get := &cobra.Command{
		Use:   "get",
		Short: "Show one or more orders",
		Long: `Show orders: what was bought, the amounts, the state and the history of
each. With several --order-id flags all of them are read in one request,
which fails as a whole if any ID is unknown or belongs to another app.`,
		Example: `  playship orders get --order-id GPA.1234-5678-9012-34567
  playship orders get --order-id GPA.1111-1111-1111-11111 --order-id GPA.2222-2222-2222-22222`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ids = cleanList(ids)
			if len(ids) == 0 {
				return usagef("--order-id is required")
			}
			pkg, err := a.packageName()
			if err != nil {
				return err
			}
			c, err := a.api(cmd.Context())
			if err != nil {
				return err
			}
			if len(ids) == 1 {
				raw, err := c.Do(cmd.Context(), http.MethodGet, play.AppPath(pkg, "orders", ids[0]), nil, nil)
				if err != nil {
					return err
				}
				return a.print(raw, func(obj play.Object) *output.TableData {
					return ordersTable(play.Object{"orders": []any{obj}})
				})
			}
			raw, err := c.Do(cmd.Context(), http.MethodGet, play.AppPath(pkg, "orders")+":batchGet", url.Values{"orderIds": ids}, nil)
			if err != nil {
				return err
			}
			return a.print(raw, ordersTable)
		},
	}
	get.Flags().StringSliceVar(&ids, "order-id", nil, "order ID (repeatable)")

	var refundID string
	var revoke, confirm bool
	refund := &cobra.Command{
		Use:   "refund",
		Short: "Refund an order",
		Long: `Refund a customer's order in full. The money goes back to the customer and
this cannot be undone. Orders older than three years cannot be refunded.

By default the customer keeps what they bought. With --revoke, access to
the item or subscription ends at once, and a subscription's future
payments stop. Requires --confirm.`,
		Example: `  playship orders refund --order-id GPA.1234-5678-9012-34567 --confirm
  playship orders refund --order-id GPA.1234-5678-9012-34567 --revoke --confirm`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if refundID == "" {
				return usagef("--order-id is required")
			}
			if !confirm {
				return usagef("this refunds order %s to the customer at once and cannot be undone; pass --confirm to do it", refundID)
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
			if revoke {
				query.Set("revoke", "true")
			}
			if _, err := c.Do(cmd.Context(), http.MethodPost, play.AppPath(pkg, "orders", refundID)+":refund", query, nil); err != nil {
				return err
			}
			a.notef("Refunded order %s.", refundID)
			return a.print(json.RawMessage(`{}`), nil)
		},
	}
	refund.Flags().StringVar(&refundID, "order-id", "", "order ID")
	refund.Flags().BoolVar(&revoke, "revoke", false, "also end the customer's access to what they bought")
	refund.Flags().BoolVar(&confirm, "confirm", false, "send the refund")

	cmd.AddCommand(get, refund, newOrdersReviewRefundCmd(a))
	return cmd
}

// cleanList drops empty entries.
func cleanList(values []string) []string {
	var out []string
	for _, v := range values {
		if v = strings.TrimSpace(v); v != "" {
			out = append(out, v)
		}
	}
	return out
}

func ordersTable(obj play.Object) *output.TableData {
	t := &output.TableData{Headers: []string{"ORDER ID", "STATE", "TOTAL", "CREATED", "LAST EVENT"}}
	for _, o := range play.Objects(obj, "orders") {
		t.Rows = append(t.Rows, []string{
			play.String(o, "orderId"), play.String(o, "state"), moneyCell(o["total"]),
			play.String(o, "createTime"), play.String(o, "lastEventTime"),
		})
	}
	return t
}

func newPurchasesCmd(a *app) *cobra.Command {
	cmd := group("purchases", "Look up and change customers' purchases, list voided purchases",
		`Look up a purchase by its purchase token, the long string the Play Billing
Library gives your app (and that `+"`playship orders get`"+` shows as
purchaseToken), change a customer's subscription (cancel or revoke it,
defer its renewal, schedule a change of plan), and list the purchases
that were refunded, cancelled or charged back.

Google Play answers "Invalid Value" for a token it does not recognise, for
example one that was cut short when it was copied.

Acknowledging and consuming purchases is the work of your app's backend.
The acknowledge and consume commands here are for settling one purchase
by hand when the backend missed it.
`+financialHelp)
	cmd.AddCommand(newPurchasesProductCmd(a), newPurchasesSubscriptionCmd(a), newPurchasesVoidedCmd(a))
	return cmd
}

// purchaseToken is a purchase token given on the command line or, so that
// it stays out of the process list and shell history, read from a file or
// standard input.
type purchaseToken struct{ value, file string }

func (t *purchaseToken) register(cmd *cobra.Command) {
	cmd.Flags().StringVar(&t.value, "token", "", "purchase token")
	cmd.Flags().StringVar(&t.file, "token-file", "", "read the purchase token from this file, or from standard input with -")
}

// read returns the token, checked before any network call.
func (t *purchaseToken) read(a *app) (string, error) {
	switch {
	case t.value != "" && t.file != "":
		return "", usagef("pass either --token or --token-file, not both")
	case t.value != "":
		return t.value, nil
	case t.file == "":
		return "", usagef("--token or --token-file is required")
	}
	var data []byte
	var err error
	if t.file == "-" {
		data, err = io.ReadAll(io.LimitReader(a.In, maxTokenFile))
	} else {
		data, err = readLimited(t.file, maxTokenFile)
	}
	if err != nil {
		return "", usagef("cannot read --token-file: %v", err)
	}
	token := strings.TrimSpace(string(data))
	switch {
	case token == "":
		return "", usagef("--token-file is empty")
	case strings.ContainsAny(token, " \t\r\n/?#"):
		return "", usagef("--token-file must hold one purchase token and nothing else")
	}
	return token, nil
}

// maxTokenFile bounds what --token-file reads. Purchase tokens are a few
// hundred characters.
const maxTokenFile = 64 << 10

func readLimited(name string, limit int64) ([]byte, error) {
	f, err := os.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, limit))
}

func newPurchasesProductCmd(a *app) *cobra.Command {
	cmd := group("products", "Look up, acknowledge or consume one-time product purchases",
		`Look up a customer's purchase of a one-time product, and acknowledge or
consume it by hand.`)
	var token purchaseToken
	get := &cobra.Command{
		Use:   "get",
		Short: "Show a one-time product purchase",
		Example: `  playship purchases products get --token <purchase token>
  playship purchases products get --token-file token.txt`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			token, err := token.read(a)
			if err != nil {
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
			raw, err := c.Do(cmd.Context(), http.MethodGet, play.AppPath(pkg, "purchases", "productsv2", "tokens", token), nil, nil)
			if err != nil {
				return err
			}
			return a.print(raw, nil)
		},
	}
	token.register(get)
	cmd.AddCommand(get)
	cmd.AddCommand(newProductPurchaseActions(a)...)
	return cmd
}

// Cancellation types, in Google's spelling, with what each does.
var cancellationTypes = map[string]string{
	"USER_REQUESTED_STOP_RENEWALS":      "the customer asked: only the next renewal stops, and the subscription can be restored",
	"DEVELOPER_REQUESTED_STOP_PAYMENTS": "you decided: the next payment stops, and the subscription cannot be restored",
}

func newPurchasesSubscriptionCmd(a *app) *cobra.Command {
	cmd := group("subscriptions", "Look up and change a customer's subscription",
		`Look up a customer's subscription purchase and change it.

  cancel            stops future payments; the customer keeps access until
                    the period they paid for ends
  revoke            ends access at once and refunds the customer
  defer             pushes the next renewal back; the customer keeps access
                    and is charged later
  plan-transition   schedules a change of plan for a renewal, or cancels one
  offer-targeting   turns the targeting of a discounted offer on or off
  acknowledge       marks a purchase as delivered, when your backend did not`)
	subscriptionPath := subscriptionV2Path

	var getToken purchaseToken
	get := &cobra.Command{
		Use:   "get",
		Short: "Show a subscription purchase",
		Example: `  playship purchases subscriptions get --token <purchase token>
  playship purchases subscriptions get --token-file - < token.txt`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			token, err := getToken.read(a)
			if err != nil {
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
			raw, err := c.Do(cmd.Context(), http.MethodGet, subscriptionPath(pkg, token), nil, nil)
			if err != nil {
				return err
			}
			return a.print(raw, nil)
		},
	}
	getToken.register(get)

	var cancelToken purchaseToken
	var cancelType, cancelEtag string
	var cancelConfirm bool
	cancel := &cobra.Command{
		Use:   "cancel",
		Short: "Stop a subscription's future payments",
		Long: `Cancel a customer's subscription. They keep access until the period they
paid for ends. --type says who asked, in Google's terms:

  USER_REQUESTED_STOP_RENEWALS       ` + cancellationTypes["USER_REQUESTED_STOP_RENEWALS"] + `
  DEVELOPER_REQUESTED_STOP_PAYMENTS  ` + cancellationTypes["DEVELOPER_REQUESTED_STOP_PAYMENTS"] + `

With --etag, Google Play cancels only if the subscription is still in the
state you looked at: pass the etag that purchases subscriptions get
showed, and a subscription that changed since then is left alone.

Requires --confirm.`,
		Example: `  playship purchases subscriptions cancel --token <purchase token> --type USER_REQUESTED_STOP_RENEWALS --confirm`,
		Args:    noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			token, err := cancelToken.read(a)
			if err != nil {
				return err
			}
			kind := strings.ToUpper(strings.TrimSpace(cancelType))
			if _, ok := cancellationTypes[kind]; !ok {
				return usagef("--type must be USER_REQUESTED_STOP_RENEWALS or DEVELOPER_REQUESTED_STOP_PAYMENTS")
			}
			if !cancelConfirm {
				return usagef("this cancels the customer's subscription at once; pass --confirm to do it")
			}
			pkg, err := a.packageName()
			if err != nil {
				return err
			}
			c, err := a.api(cmd.Context())
			if err != nil {
				return err
			}
			context := play.Object{"cancellationType": kind}
			if cancelEtag != "" {
				context["etag"] = cancelEtag
			}
			raw, err := c.Do(cmd.Context(), http.MethodPost, subscriptionPath(pkg, token)+":cancel", nil,
				play.Object{"cancellationContext": context})
			if err != nil {
				return err
			}
			return a.print(nonEmpty(raw), nil)
		},
	}
	cancelToken.register(cancel)
	cancel.Flags().StringVar(&cancelType, "type", "", "USER_REQUESTED_STOP_RENEWALS or DEVELOPER_REQUESTED_STOP_PAYMENTS")
	cancel.Flags().StringVar(&cancelEtag, "etag", "", "cancel only if the subscription still has this etag, as purchases subscriptions get shows it")
	cancel.Flags().BoolVar(&cancelConfirm, "confirm", false, "cancel the subscription")

	var revokeToken purchaseToken
	var refundKind, itemProduct, revokeEtag string
	var revokeConfirm bool
	revoke := &cobra.Command{
		Use:   "revoke",
		Short: "End a subscription at once and refund the customer",
		Long: `Revoke a customer's subscription: access ends at once and the customer is
refunded. This cannot be undone. --refund chooses how much:

  full       the whole of the latest charge
  prorated   the part of the latest charge for the time that was left

For a subscription with add-ons, --item-product-id revokes one item
instead.

With --etag, Google Play revokes only if the subscription is still in the
state you looked at: pass the etag that purchases subscriptions get
showed, and a subscription that changed since then is left alone.

Requires --confirm.`,
		Example: `  playship purchases subscriptions revoke --token <purchase token> --refund prorated --confirm`,
		Args:    noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			token, err := revokeToken.read(a)
			if err != nil {
				return err
			}
			var context play.Object
			switch {
			case itemProduct != "" && refundKind != "":
				return usagef("pass either --refund or --item-product-id, not both")
			case itemProduct != "":
				context = play.Object{"itemBasedRefund": play.Object{"productId": itemProduct}}
			case refundKind == "full":
				context = play.Object{"fullRefund": play.Object{}}
			case refundKind == "prorated":
				context = play.Object{"proratedRefund": play.Object{}}
			default:
				return usagef("--refund must be full or prorated (or pass --item-product-id for one item of a subscription with add-ons)")
			}
			if revokeEtag != "" {
				context["etag"] = revokeEtag
			}
			if !revokeConfirm {
				return usagef("this ends the customer's subscription and refunds them at once, and cannot be undone; pass --confirm to do it")
			}
			pkg, err := a.packageName()
			if err != nil {
				return err
			}
			c, err := a.api(cmd.Context())
			if err != nil {
				return err
			}
			raw, err := c.Do(cmd.Context(), http.MethodPost, subscriptionPath(pkg, token)+":revoke", nil,
				play.Object{"revocationContext": context})
			if err != nil {
				return err
			}
			return a.print(nonEmpty(raw), nil)
		},
	}
	revokeToken.register(revoke)
	revoke.Flags().StringVar(&refundKind, "refund", "", "how much to refund: full or prorated")
	revoke.Flags().StringVar(&itemProduct, "item-product-id", "", "revoke only this item of a subscription with add-ons")
	revoke.Flags().StringVar(&revokeEtag, "etag", "", "revoke only if the subscription still has this etag, as purchases subscriptions get shows it")
	revoke.Flags().BoolVar(&revokeConfirm, "confirm", false, "revoke the subscription")

	cmd.AddCommand(get, cancel, revoke)
	cmd.AddCommand(newSubscriptionPurchaseActions(a)...)
	return cmd
}

func newPurchasesVoidedCmd(a *app) *cobra.Command {
	var since, until, token string
	var subscriptions, partial, paginate bool
	var maxResults int
	cmd := &cobra.Command{
		Use:   "voided",
		Short: "List purchases that were refunded, cancelled or charged back",
		Long: `List voided purchases: those that were cancelled, refunded or charged back,
by the customer, by you or by Google. Use it to take away what was bought.

Google keeps 30 days of them, and that is the default window. Without
--subscriptions only one-time product purchases are listed.`,
		Example: `  playship purchases voided --subscriptions --paginate
  playship purchases voided --since 2026-11-20T00:00:00Z`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			query := url.Values{}
			for flag, value := range map[string]string{"since": since, "until": until} {
				if value == "" {
					continue
				}
				t, err := time.Parse(time.RFC3339, value)
				if err != nil {
					return usagef("--%s %q is not a time; want RFC 3339, e.g. 2026-11-20T00:00:00Z", flag, value)
				}
				query.Set(map[string]string{"since": "startTime", "until": "endTime"}[flag], strconv.FormatInt(t.UnixMilli(), 10))
			}
			if cmd.Flags().Changed("max-results") {
				if maxResults < 1 {
					return usagef("--max-results must be at least 1")
				}
				query.Set("maxResults", strconv.Itoa(maxResults))
			}
			if paginate && token != "" {
				return usagef("--paginate starts from the first page, so it cannot be combined with --token")
			}
			if subscriptions {
				query.Set("type", "1")
			}
			if partial {
				query.Set("includeQuantityBasedPartialRefund", "true")
			}
			if token != "" {
				query.Set("token", token)
			}
			pkg, err := a.packageName()
			if err != nil {
				return err
			}
			c, err := a.api(cmd.Context())
			if err != nil {
				return err
			}
			path := play.AppPath(pkg, "purchases", "voidedpurchases")
			raw, err := getList(cmd.Context(), c, path, query, "voidedPurchases", "token", paginate)
			if err != nil {
				return err
			}
			return a.print(raw, voidedTable)
		},
	}
	fl := cmd.Flags()
	fl.StringVar(&since, "since", "", "oldest voided purchase to list, RFC 3339 (default and limit: 30 days ago)")
	fl.StringVar(&until, "until", "", "newest voided purchase to list, RFC 3339 (default: now)")
	fl.BoolVar(&subscriptions, "subscriptions", false, "include subscription purchases as well as one-time products")
	fl.BoolVar(&partial, "include-partial-refunds", false, "include partial refunds of purchases of several items")
	fl.IntVar(&maxResults, "max-results", 0, "purchases per page")
	fl.StringVar(&token, "token", "", "page token from a previous response's tokenPagination.nextPageToken")
	fl.BoolVar(&paginate, "paginate", false, "fetch all pages and merge them")
	return cmd
}

// Google sends who voided a purchase, and why, as numbers.
var (
	voidedSources = []string{"user", "developer", "Google"}
	voidedReasons = []string{"other", "remorse", "not received", "defective", "accidental purchase", "fraud", "friendly fraud", "chargeback", "unacknowledged purchase"}
)

func voidedTable(obj play.Object) *output.TableData {
	t := &output.TableData{Headers: []string{"ORDER ID", "VOIDED", "BY", "REASON", "PURCHASED"}}
	name := func(names []string, v any) string {
		n, ok := v.(json.Number)
		if !ok {
			return output.Cell(v)
		}
		if i, err := n.Int64(); err == nil && i >= 0 && int(i) < len(names) {
			return names[i]
		}
		return n.String()
	}
	millis := func(v string) string {
		ms, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			return v
		}
		return time.UnixMilli(ms).UTC().Format("2006-01-02 15:04")
	}
	for _, p := range play.Objects(obj, "voidedPurchases") {
		t.Rows = append(t.Rows, []string{
			play.String(p, "orderId"), millis(play.String(p, "voidedTimeMillis")),
			name(voidedSources, p["voidedSource"]), name(voidedReasons, p["voidedReason"]),
			millis(play.String(p, "purchaseTimeMillis")),
		})
	}
	return t
}
