package cli

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/dtkachuk28/playship/internal/output"
	"github.com/dtkachuk28/playship/internal/play"
)

// External transactions are payments made outside Google Play's billing
// system. The developer reports each one, and Google charges its service
// fee on what was reported. Resource "externaltransactions" in the
// discovery document; rules for reporting:
// https://developer.android.com/google/play/billing/outside-gpb-backend

func newExternalTransactionsCmd(a *app) *cobra.Command {
	cmd := group("external-transactions", "Report payments made outside Google Play's billing system",
		`Report payments that customers made outside Google Play's billing system
(alternative billing, user choice billing, external offers), look them up,
and report refunds of them.

Google charges its service fee on what is reported. There is no dry run,
and a report cannot be edited or deleted, only refunded. Google asks for a
report within 24 hours of the payment. An app's backend normally sends
them; use these commands for one that it missed, or to try out the setup.
Payments started by a licence tester are marked as tests, and Google does
not charge for them.

The app has to be enrolled in one of Google's programs for this, and the
account needs "Manage orders and subscriptions" in Play Console.`)
	cmd.AddCommand(newExternalTransactionsCreateCmd(a), newExternalTransactionsGetCmd(a), newExternalTransactionsRefundCmd(a))
	return cmd
}

var externalTransactionID = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,63}$`)

func checkExternalTransactionID(flag, id string) error {
	if id == "" {
		return usagef("--%s is required", flag)
	}
	if !externalTransactionID.MatchString(id) {
		return usagef("--%s must be 1 to 63 letters, digits, hyphens or underscores", flag)
	}
	return nil
}

// externalPrice builds a Price from a decimal amount.
func externalPrice(flag, amount, currency string) (play.Object, error) {
	m, err := play.ParseMoney(amount, currency)
	if err != nil {
		return nil, usagef("--%s and --currency: %v", flag, err)
	}
	micros, ok := m.Micros()
	if !ok {
		return nil, usagef("--%s can have at most six decimals", flag)
	}
	return play.Object{"priceMicros": micros, "currency": m.CurrencyCode}, nil
}

// priceCell formats a decoded Price. It is empty for one that is missing or
// that is not a whole number of micros in a currency.
func priceCell(v any) string {
	price, ok := v.(play.Object)
	if !ok {
		return ""
	}
	micros, err := strconv.ParseInt(play.String(price, "priceMicros"), 10, 64)
	if err != nil || micros < 0 || len(play.String(price, "currency")) != 3 {
		return ""
	}
	return play.Money{
		CurrencyCode: play.String(price, "currency"),
		Units:        strconv.FormatInt(micros/1e6, 10),
		Nanos:        micros % 1e6 * 1000,
	}.String()
}

func parseEventTime(flag, value string) (time.Time, error) {
	if value == "" {
		return time.Time{}, usagef("--%s is required", flag)
	}
	t, err := time.Parse(time.RFC3339, value)
	if err != nil {
		return time.Time{}, usagef("--%s must be a time such as 2026-12-20T15:04:05Z", flag)
	}
	return t, nil
}

func externalTransactionTable(tx play.Object) *output.TableData {
	kind := "one-time"
	if r, ok := tx["recurringTransaction"].(play.Object); ok {
		kind = "recurring"
		if s, ok := r["externalSubscription"].(play.Object); ok {
			kind = strings.TrimSpace("subscription " + strings.ToLower(play.String(s, "subscriptionType")))
		}
	}
	test := ""
	if tx["testPurchase"] != nil {
		test = "yes"
	}
	return &output.TableData{
		Headers: []string{"TRANSACTION ID", "STATE", "KIND", "PRE-TAX", "TAX", "LEFT AFTER REFUNDS", "TIME", "TEST"},
		Rows: [][]string{{
			play.String(tx, "externalTransactionId"), play.String(tx, "transactionState"), kind,
			priceCell(tx["originalPreTaxAmount"]), priceCell(tx["originalTaxAmount"]), priceCell(tx["currentPreTaxAmount"]),
			play.String(tx, "transactionTime"), test,
		}},
	}
}

// sendExternalTransaction posts a report or a refund. When it is not known
// whether Google Play recorded it, the error says how to find out: sending
// it again blindly could count a payment or a refund twice.
func (a *app) sendExternalTransaction(cmd *cobra.Command, id, what, suffix string, query url.Values, body play.Object) (play.Object, json.RawMessage, error) {
	pkg, err := a.packageName()
	if err != nil {
		return nil, nil, err
	}
	c, err := a.api(cmd.Context())
	if err != nil {
		return nil, nil, err
	}
	raw, err := c.Do(cmd.Context(), http.MethodPost, play.AppPath(pkg, "externalTransactions")+suffix, query, body)
	if play.OutcomeUnknown(err) {
		return nil, nil, fmt.Errorf("%w. The %s was sent, so Google Play may have recorded it. Before sending it again, check with `playship external-transactions get --transaction-id %s`", err, what, id)
	}
	if err != nil {
		return nil, nil, err
	}
	tx, err := play.DecodeObject(raw)
	return tx, raw, err
}

func newExternalTransactionsGetCmd(a *app) *cobra.Command {
	var id string
	cmd := &cobra.Command{
		Use:   "get",
		Short: "Show a reported external transaction",
		Long: `Show an external transaction that was reported to Google Play: the amounts
as reported and after refunds, its state, and whether it is a test.

A transaction is TRANSACTION_REPORTED until it is refunded in full, and
then TRANSACTION_CANCELED.`,
		Example: "  playship external-transactions get --transaction-id order-1001",
		Args:    noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := checkExternalTransactionID("transaction-id", id); err != nil {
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
			raw, err := c.Do(cmd.Context(), http.MethodGet, play.AppPath(pkg, "externalTransactions", id), nil, nil)
			if err != nil {
				return err
			}
			return a.print(raw, externalTransactionTable)
		},
	}
	cmd.Flags().StringVar(&id, "transaction-id", "", "ID the transaction was reported with")
	return cmd
}

// externalTransactionFlags describe a payment on the command line.
type externalTransactionFlags struct {
	preTax, tax, currency, at string
	region, area              string
	subscription, initialID   string
	token, tokenFile          string
}

// register adds the flags and returns their names: --file replaces them all.
func (f *externalTransactionFlags) register(cmd *cobra.Command) (names []string) {
	add := func(p *string, name, usage string) {
		cmd.Flags().StringVar(p, name, "", usage)
		names = append(names, name)
	}
	add(&f.preTax, "pre-tax-amount", "what the customer paid before tax, as a decimal, e.g. 4.99; 0 for the start of a free trial")
	add(&f.tax, "tax-amount", "the tax on it, as a decimal; 0 if there was none")
	add(&f.currency, "currency", "three-letter currency code of both amounts, e.g. USD")
	add(&f.at, "transaction-time", "when the payment was completed, e.g. 2026-12-20T15:04:05Z")
	add(&f.region, "region", "the customer's country for tax, as a two-letter code, e.g. US")
	add(&f.area, "administrative-area", "the customer's state or territory, e.g. KERALA; needed for India only")
	add(&f.subscription, "subscription", "the payment is for a subscription: recurring or prepaid (default: a one-time payment)")
	add(&f.initialID, "initial-transaction-id", "for a later payment of a subscription: the ID its first payment was reported with")
	add(&f.token, "token", "external transaction token from the Play Billing Library; needed except for a later payment of a subscription")
	add(&f.tokenFile, "token-file", "read that token from this file, or from standard input with -")
	return names
}

func (f *externalTransactionFlags) build(a *app) (play.Object, error) {
	if err := requireFlags("pre-tax-amount", f.preTax, "tax-amount", f.tax, "currency", f.currency, "region", f.region); err != nil {
		return nil, err
	}
	preTax, err := externalPrice("pre-tax-amount", f.preTax, f.currency)
	if err != nil {
		return nil, err
	}
	tax, err := externalPrice("tax-amount", f.tax, f.currency)
	if err != nil {
		return nil, err
	}
	at, err := parseEventTime("transaction-time", f.at)
	if err != nil {
		return nil, err
	}
	region := strings.ToUpper(strings.TrimSpace(f.region))
	if !regionCode.MatchString(region) {
		return nil, usagef("--region %q is not a two-letter region code such as US", f.region)
	}
	address := play.Object{"regionCode": region}
	if area := strings.ToUpper(strings.TrimSpace(f.area)); area != "" {
		address["administrativeArea"] = area
	}
	tx := play.Object{
		"originalPreTaxAmount": preTax,
		"originalTaxAmount":    tax,
		"transactionTime":      at.UTC().Format(time.RFC3339Nano),
		"userTaxAddress":       address,
	}

	payment := play.Object{}
	if f.initialID == "" {
		token, err := readBodyToken(a, "token", f.token, f.tokenFile)
		if err != nil {
			return nil, err
		}
		payment["externalTransactionToken"] = token
	} else {
		if err := checkExternalTransactionID("initial-transaction-id", f.initialID); err != nil {
			return nil, err
		}
		if f.token != "" || f.tokenFile != "" {
			return nil, usagef("a later payment is identified by --initial-transaction-id alone; leave out the token")
		}
		if f.subscription == "" {
			return nil, usagef("--initial-transaction-id needs --subscription recurring or --subscription prepaid")
		}
		payment["initialExternalTransactionId"] = f.initialID
	}
	switch kind := strings.ToUpper(f.subscription); kind {
	case "":
		tx["oneTimeTransaction"] = payment
	case "RECURRING", "PREPAID":
		payment["externalSubscription"] = play.Object{"subscriptionType": kind}
		tx["recurringTransaction"] = payment
	default:
		return nil, usagef("--subscription must be recurring or prepaid, not %q", f.subscription)
	}
	return tx, nil
}

// checkExternalTransaction checks a report, from flags or a file, for what
// Google Play requires in each one.
func checkExternalTransaction(tx play.Object) error {
	for _, field := range []string{"originalPreTaxAmount", "originalTaxAmount"} {
		if priceCell(tx[field]) == "" {
			return usagef(`the file needs %s, such as {"priceMicros": "4990000", "currency": "USD"}`, field)
		}
	}
	if _, err := time.Parse(time.RFC3339, play.String(tx, "transactionTime")); err != nil {
		return usagef("the file needs transactionTime, a time such as 2026-12-20T15:04:05Z")
	}
	address, _ := tx["userTaxAddress"].(play.Object)
	switch region := play.String(address, "regionCode"); {
	case !regionCode.MatchString(region):
		return usagef("the file needs userTaxAddress.regionCode, a two-letter region code such as US")
	case region == "IN" && play.String(address, "administrativeArea") == "":
		return usagef("a payment from India needs the customer's state: --administrative-area, or userTaxAddress.administrativeArea in the file")
	}
	if (tx["oneTimeTransaction"] == nil) == (tx["recurringTransaction"] == nil) {
		return usagef("the file needs either oneTimeTransaction or recurringTransaction")
	}
	return nil
}

func newExternalTransactionsCreateCmd(a *app) *cobra.Command {
	var id, file string
	var confirm bool
	flags := &externalTransactionFlags{}
	var described []string
	cmd := &cobra.Command{
		Use:   "create",
		Short: "Report a payment made outside Google Play's billing system",
		Long: `Report one payment to Google Play. Google charges its service fee on it,
and the report cannot be edited or deleted afterwards, only refunded.
Requires --confirm.

--transaction-id is an ID of your own, unique among all of the app's
external transactions. Do not put personal details in it.

A one-time payment and the first payment of a subscription need the token
that the Play Billing Library gave the app before the customer left it.
Later payments of the subscription name the first one with
--initial-transaction-id instead.

For anything the flags do not cover, such as external offers, app
downloads, other recurring products or partner programs, use --file with
an ExternalTransaction as JSON:
https://developers.google.com/android-publisher/api-ref/rest/v3/externaltransactions`,
		Example: `  # A one-time payment of $4.99 plus $0.45 tax
  playship external-transactions create --transaction-id order-1001 \
      --pre-tax-amount 4.99 --tax-amount 0.45 --currency USD --region US \
      --transaction-time 2026-12-20T15:04:05Z --token-file token.txt --confirm

  # The next month of a subscription
  playship external-transactions create --transaction-id sub-7-month-2 \
      --initial-transaction-id sub-7 --subscription recurring \
      --pre-tax-amount 9.99 --tax-amount 0 --currency USD --region US \
      --transaction-time 2026-12-20T15:04:05Z --confirm

  # From a file
  playship external-transactions create --transaction-id order-1002 --file payment.json --confirm`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := checkExternalTransactionID("transaction-id", id); err != nil {
				return err
			}
			var tx play.Object
			var err error
			if cmd.Flags().Changed("file") {
				for _, name := range described {
					if cmd.Flags().Changed(name) {
						return usagef("--file describes the whole payment; leave out --%s", name)
					}
				}
				tx, err = readJSONFile(a, file)
				if err != nil {
					return err
				}
				if in := play.String(tx, "externalTransactionId"); in != "" && in != id {
					return usagef("--transaction-id is %s, but the file's externalTransactionId is %s", id, in)
				}
			} else if tx, err = flags.build(a); err != nil {
				return err
			}
			if err := checkExternalTransaction(tx); err != nil {
				return err
			}
			amount := fmt.Sprintf("%s plus %s tax", priceCell(tx["originalPreTaxAmount"]), priceCell(tx["originalTaxAmount"]))
			if !confirm {
				return usagef("this reports a payment of %s to Google Play, which charges its service fee on it. There is no dry run, and a report cannot be edited or deleted; pass --confirm to send it", amount)
			}
			if at, err := time.Parse(time.RFC3339, play.String(tx, "transactionTime")); err == nil && a.now().Sub(at) > 24*time.Hour {
				a.notef("Google asks for a report within 24 hours of the payment; this one is older.")
			}
			created, raw, err := a.sendExternalTransaction(cmd, id, "report", "", url.Values{"externalTransactionId": {id}}, tx)
			if err != nil {
				return err
			}
			if created["testPurchase"] != nil {
				a.notef("Reported %s as %s. It is a test: Google does not charge for it.", amount, id)
			} else {
				a.notef("Reported %s as %s.", amount, id)
			}
			return a.print(raw, externalTransactionTable)
		},
	}
	fl := cmd.Flags()
	fl.StringVar(&id, "transaction-id", "", "your own ID for the payment: 1 to 63 letters, digits, hyphens or underscores")
	described = flags.register(cmd)
	fl.StringVar(&file, "file", "", "JSON file with an ExternalTransaction, or - for standard input, instead of the flags above")
	fl.BoolVar(&confirm, "confirm", false, "send the report")
	return cmd
}

func newExternalTransactionsRefundCmd(a *app) *cobra.Command {
	var id, amount, currency, refundID, at string
	var full, confirm bool
	cmd := &cobra.Command{
		Use:   "refund",
		Short: "Report a refund of an external transaction",
		Long: `Tell Google Play that a payment reported earlier was refunded, in full or
in part. This does not send the customer any money: do that where they
paid. It cannot be undone. Requires --confirm.

--full refunds whatever is left of the payment. --pre-tax-amount refunds
part of it and needs a --refund-id of your own, different for each partial
refund of the payment; Google Play refuses an ID that was used before, so
the same refund is not counted twice.

Each payment of a subscription is refunded on its own.`,
		Example: `  playship external-transactions refund --transaction-id order-1001 --full \
      --refund-time 2026-12-21T09:30:00Z --confirm
  playship external-transactions refund --transaction-id order-1001 --pre-tax-amount 1.50 --currency USD \
      --refund-id order-1001-r1 --refund-time 2026-12-21T09:30:00Z --confirm`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := checkExternalTransactionID("transaction-id", id); err != nil {
				return err
			}
			body, what := play.Object{}, "all that is left of "+id
			switch {
			case full && (amount != "" || currency != "" || refundID != ""):
				return usagef("--full refunds all that is left; leave out --pre-tax-amount, --currency and --refund-id")
			case full:
				body["fullRefund"] = play.Object{}
			case amount == "":
				return usagef("pass --full, or --pre-tax-amount for a partial refund")
			default:
				if err := requireFlags("currency", currency, "refund-id", refundID); err != nil {
					return err
				}
				price, err := externalPrice("pre-tax-amount", amount, currency)
				if err != nil {
					return err
				}
				if price["priceMicros"] == "0" {
					return usagef("--pre-tax-amount must be more than 0")
				}
				body["partialRefund"] = play.Object{"refundId": refundID, "refundPreTaxAmount": price}
				what = priceCell(price) + " of " + id
			}
			t, err := parseEventTime("refund-time", at)
			if err != nil {
				return err
			}
			body["refundTime"] = t.UTC().Format(time.RFC3339Nano)
			if !confirm {
				return usagef("this reports a refund of %s to Google Play and cannot be undone; pass --confirm to send it", what)
			}
			_, raw, err := a.sendExternalTransaction(cmd, id, "refund", "/"+url.PathEscape(id)+":refund", nil, body)
			if err != nil {
				return err
			}
			a.notef("Reported a refund of %s.", what)
			return a.print(raw, externalTransactionTable)
		},
	}
	fl := cmd.Flags()
	fl.StringVar(&id, "transaction-id", "", "ID the payment was reported with")
	fl.BoolVar(&full, "full", false, "refund all that is left of the payment")
	fl.StringVar(&amount, "pre-tax-amount", "", "refund this much, before tax, as a decimal, e.g. 1.50")
	fl.StringVar(&currency, "currency", "", "three-letter currency code of the amount")
	fl.StringVar(&refundID, "refund-id", "", "your own ID for a partial refund, unique for this payment")
	fl.StringVar(&at, "refund-time", "", "when the payment was refunded, e.g. 2026-12-21T09:30:00Z")
	fl.BoolVar(&confirm, "confirm", false, "send the refund")
	return cmd
}
