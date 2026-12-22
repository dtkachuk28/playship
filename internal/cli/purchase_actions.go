package cli

import (
	"encoding/json"
	"io"
	"math"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/dtkachuk28/playship/internal/play"
)

// The commands here act on one purchase or order by hand. An app's backend
// normally does most of them; they exist for the cases a person has to
// settle: a purchase that was never acknowledged, a renewal to push back,
// a chargeback to answer.

// purchaseAction is a change to one purchase: a POST on a path that holds
// its purchase token.
type purchaseAction struct {
	// path builds the request path from the package and the token.
	path func(pkg, token string) string
	// body is the request body.
	body any
	// done is the note printed after Google Play accepted the change, for
	// methods that answer with nothing.
	done string
}

// send posts the action and prints Google Play's answer.
func (a *app) sendPurchaseAction(cmd *cobra.Command, token string, act purchaseAction) error {
	pkg, err := a.packageName()
	if err != nil {
		return err
	}
	c, err := a.api(cmd.Context())
	if err != nil {
		return err
	}
	raw, err := c.Do(cmd.Context(), http.MethodPost, act.path(pkg, token), nil, act.body)
	if err != nil {
		return err
	}
	if act.done != "" {
		a.notef("%s", act.done)
	}
	return a.print(nonEmpty(raw), nil)
}

func subscriptionV2Path(pkg, token string) string {
	return play.AppPath(pkg, "purchases", "subscriptionsv2", "tokens", token)
}

// newProductPurchaseActions returns acknowledge and consume for one-time
// product purchases.
func newProductPurchaseActions(a *app) []*cobra.Command {
	var ackToken purchaseToken
	var ackProduct, ackPayload string
	var ackConfirm bool
	acknowledge := &cobra.Command{
		Use:   "acknowledge",
		Short: "Acknowledge a one-time product purchase",
		Long: `Acknowledge a customer's purchase of a one-time product: tell Google Play
that the customer was given what they bought. Google Play refunds a
purchase that is not acknowledged within three days.

An app's backend normally does this. Use the command for a purchase the
backend missed, after checking with ` + "`playship purchases products get`" + ` that
it is still unacknowledged. It cannot be undone. Requires --confirm.`,
		Example: `  playship purchases products acknowledge --product-id coins_100 --token <purchase token> --confirm`,
		Args:    noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			token, err := ackToken.read(a)
			if err != nil {
				return err
			}
			if ackProduct == "" {
				return usagef("--product-id is required")
			}
			if !ackConfirm {
				return usagef("this marks the purchase as delivered on Google Play and cannot be undone; pass --confirm to do it")
			}
			body := play.Object{}
			if ackPayload != "" {
				body["developerPayload"] = ackPayload
			}
			return a.sendPurchaseAction(cmd, token, purchaseAction{
				path: func(pkg, token string) string {
					return play.AppPath(pkg, "purchases", "products", ackProduct, "tokens", token) + ":acknowledge"
				},
				body: body,
				done: "Acknowledged the purchase of " + ackProduct + ".",
			})
		},
	}
	ackToken.register(acknowledge)
	acknowledge.Flags().StringVar(&ackProduct, "product-id", "", "ID of the product that was bought")
	acknowledge.Flags().StringVar(&ackPayload, "developer-payload", "", "text to attach to the purchase")
	acknowledge.Flags().BoolVar(&ackConfirm, "confirm", false, "acknowledge the purchase")

	var consumeToken purchaseToken
	var consumeProduct string
	var consumeConfirm bool
	consume := &cobra.Command{
		Use:   "consume",
		Short: "Consume a one-time product purchase",
		Long: `Consume a customer's purchase of a one-time product. Google Play then no
longer counts the customer as owning the product, so they can buy it
again; whether they keep what it gave them is up to your app.

An app normally consumes its own purchases. Use the command for one that
is stuck, for example a test purchase that blocks buying the product
again. It cannot be undone. Requires --confirm.`,
		Example: `  playship purchases products consume --product-id coins_100 --token <purchase token> --confirm`,
		Args:    noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			token, err := consumeToken.read(a)
			if err != nil {
				return err
			}
			if consumeProduct == "" {
				return usagef("--product-id is required")
			}
			if !consumeConfirm {
				return usagef("this consumes the customer's purchase on Google Play and cannot be undone; pass --confirm to do it")
			}
			return a.sendPurchaseAction(cmd, token, purchaseAction{
				path: func(pkg, token string) string {
					return play.AppPath(pkg, "purchases", "products", consumeProduct, "tokens", token) + ":consume"
				},
				done: "Consumed the purchase of " + consumeProduct + ".",
			})
		},
	}
	consumeToken.register(consume)
	consume.Flags().StringVar(&consumeProduct, "product-id", "", "ID of the product that was bought")
	consume.Flags().BoolVar(&consumeConfirm, "confirm", false, "consume the purchase")

	return []*cobra.Command{acknowledge, consume}
}

// newSubscriptionPurchaseActions returns the changes to a customer's
// subscription other than cancel and revoke.
func newSubscriptionPurchaseActions(a *app) []*cobra.Command {
	return []*cobra.Command{
		newSubscriptionAcknowledgeCmd(a),
		newSubscriptionDeferCmd(a),
		newPlanTransitionCmd(a),
		newOfferTargetingCmd(a),
	}
}

func newSubscriptionAcknowledgeCmd(a *app) *cobra.Command {
	var token purchaseToken
	var product, payload, account, profile string
	var confirm bool
	cmd := &cobra.Command{
		Use:   "acknowledge",
		Short: "Acknowledge a subscription purchase",
		Long: `Acknowledge a customer's subscription purchase: tell Google Play that the
customer was given access. Google Play refunds a purchase that is not
acknowledged within three days.

An app's backend normally does this. Use the command for a purchase the
backend missed, after checking with ` + "`playship purchases subscriptions get`" + `
that acknowledgementState is still pending. It cannot be undone.

--obfuscated-account-id and --obfuscated-profile-id attach your app's own
identifiers for the customer. Never put an email address or other personal
data in them: Google Play blocks purchases that carry it.

Google's reference says the subscription ID is no longer needed and is not
recommended for a subscription with add-ons, but it is still part of the
request's address, so --product-id is required here. Requires --confirm.`,
		Example: `  playship purchases subscriptions acknowledge --product-id premium --token <purchase token> --confirm`,
		Args:    noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			token, err := token.read(a)
			if err != nil {
				return err
			}
			if product == "" {
				return usagef("--product-id is required")
			}
			if !confirm {
				return usagef("this marks the subscription purchase as delivered on Google Play and cannot be undone; pass --confirm to do it")
			}
			body := play.Object{}
			if payload != "" {
				body["developerPayload"] = payload
			}
			ids := play.Object{}
			if account != "" {
				ids["obfuscatedAccountId"] = account
			}
			if profile != "" {
				ids["obfuscatedProfileId"] = profile
			}
			if len(ids) > 0 {
				body["externalAccountIds"] = ids
			}
			return a.sendPurchaseAction(cmd, token, purchaseAction{
				path: func(pkg, token string) string {
					return play.AppPath(pkg, "purchases", "subscriptions", product, "tokens", token) + ":acknowledge"
				},
				body: body,
				done: "Acknowledged the purchase of " + product + ".",
			})
		},
	}
	token.register(cmd)
	fl := cmd.Flags()
	fl.StringVar(&product, "product-id", "", "ID of the subscription that was bought")
	fl.StringVar(&payload, "developer-payload", "", "text to attach to the purchase")
	fl.StringVar(&account, "obfuscated-account-id", "", "your app's obfuscated ID for the customer's account")
	fl.StringVar(&profile, "obfuscated-profile-id", "", "your app's obfuscated ID for the customer's profile")
	fl.BoolVar(&confirm, "confirm", false, "acknowledge the purchase")
	return cmd
}

func newSubscriptionDeferCmd(a *app) *cobra.Command {
	var token purchaseToken
	var by, etag string
	var confirm, dryRun bool
	cmd := &cobra.Command{
		Use:   "defer",
		Short: "Push back a subscription's next renewal",
		Long: `Defer the renewal of a customer's subscription: every item in it expires,
and is next charged, later by --by. The customer keeps access in the
meantime and is not charged for it. Google Play answers with the new
expiry time of each item.

--by takes days, hours, minutes or seconds: 7d, 36h, 90m, 3600s.

--etag is the subscription's state as you last read it, the etag field of
` + "`playship purchases subscriptions get`" + `. Google Play refuses the deferral
if the subscription has changed since.

With --dry-run Google Play checks the deferral and answers as if it had
happened, without changing the subscription. The dry-run and read-only
policies refuse this command either way, since a rehearsal and a real
deferral are the same request to them. Requires --confirm or --dry-run.`,
		Example: `  playship purchases subscriptions defer --token <purchase token> --by 7d --etag <etag> --dry-run
  playship purchases subscriptions defer --token <purchase token> --by 7d --etag <etag> --confirm`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			token, err := token.read(a)
			if err != nil {
				return err
			}
			duration, err := parseDeferDuration(by)
			if err != nil {
				return err
			}
			if etag == "" {
				return usagef("--etag is required; read it with `playship purchases subscriptions get`")
			}
			switch {
			case confirm && dryRun:
				return usagef("--confirm and --dry-run are mutually exclusive")
			case !confirm && !dryRun:
				return usagef("this moves the customer's next renewal; pass --confirm to do it, or --dry-run to have Google Play check it without changing anything")
			}
			context := play.Object{"deferDuration": duration, "etag": etag}
			if dryRun {
				context["validateOnly"] = true
			}
			return a.sendPurchaseAction(cmd, token, purchaseAction{
				path: func(pkg, token string) string { return subscriptionV2Path(pkg, token) + ":defer" },
				body: play.Object{"deferralContext": context},
			})
		},
	}
	token.register(cmd)
	fl := cmd.Flags()
	fl.StringVar(&by, "by", "", "how long to defer the renewal, e.g. 7d or 36h")
	fl.StringVar(&etag, "etag", "", "the subscription's etag, as purchases subscriptions get shows it")
	fl.BoolVar(&confirm, "confirm", false, "defer the renewal")
	fl.BoolVar(&dryRun, "dry-run", false, "have Google Play check the deferral without changing the subscription")
	return cmd
}

// parseDeferDuration reads --by and returns it the way the API takes a
// duration: whole seconds followed by "s".
func parseDeferDuration(value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", usagef("--by is required, e.g. 7d or 36h")
	}
	var d time.Duration
	if days, ok := strings.CutSuffix(value, "d"); ok {
		n, err := strconv.ParseInt(days, 10, 64)
		if err != nil || n > math.MaxInt64/int64(24*time.Hour) {
			return "", usagef("--by %q is not a duration; want days, hours, minutes or seconds, e.g. 7d or 36h", value)
		}
		d = time.Duration(n) * 24 * time.Hour
	} else {
		var err error
		if d, err = time.ParseDuration(value); err != nil {
			return "", usagef("--by %q is not a duration; want days, hours, minutes or seconds, e.g. 7d or 36h", value)
		}
	}
	if d <= 0 || d%time.Second != 0 {
		return "", usagef("--by must be a positive number of whole seconds, got %q", value)
	}
	return strconv.FormatInt(int64(d/time.Second), 10) + "s", nil
}

func newPlanTransitionCmd(a *app) *cobra.Command {
	cmd := group("plan-transition", "Schedule or cancel a subscription's change of plan",
		`Schedule a plan transition for a customer's subscription, or cancel one
that is in progress. A scheduled transition takes place when the
subscription renews.

`+"`playship purchases subscriptions get`"+` shows a transition that is
scheduled, as planTransitionDetails on the subscription's item.`)

	var schedToken purchaseToken
	var schedProduct, notBefore, mode, schedEtag string
	var schedConfirm bool
	schedule := &cobra.Command{
		Use:   "schedule",
		Short: "Schedule a plan transition",
		Long: `Schedule a plan transition for one subscription product of a customer's
purchase. The transition takes place at the renewal on or after
--not-before. --mode says whether it can be taken back:

  tentative   the transition can be cancelled before it happens
  definite    the transition cannot be cancelled

Google Play answers with the plan the item will move to. With --etag,
Google Play refuses if the subscription has changed since you read it.
Requires --confirm.`,
		Example: `  playship purchases subscriptions plan-transition schedule --token <purchase token> --product-id premium --not-before 2027-01-15T00:00:00Z --mode tentative --confirm`,
		Args:    noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			token, err := schedToken.read(a)
			if err != nil {
				return err
			}
			if schedProduct == "" {
				return usagef("--product-id is required")
			}
			if notBefore == "" {
				return usagef("--not-before is required, e.g. 2027-01-15T00:00:00Z")
			}
			at, err := time.Parse(time.RFC3339, notBefore)
			if err != nil {
				return usagef("--not-before %q is not a time; want RFC 3339, e.g. 2027-01-15T00:00:00Z", notBefore)
			}
			body := play.Object{
				"productId":                       schedProduct,
				"earliestTransitionEffectiveTime": at.UTC().Format(time.RFC3339),
			}
			switch strings.ToLower(strings.TrimSpace(mode)) {
			case "tentative":
				body["tentativeTransition"] = play.Object{}
			case "definite":
				body["definiteTransition"] = play.Object{}
			default:
				return usagef("--mode must be tentative (can be cancelled) or definite (cannot)")
			}
			if schedEtag != "" {
				body["etag"] = schedEtag
			}
			if !schedConfirm {
				return usagef("this schedules a change of plan for the customer's subscription; pass --confirm to do it")
			}
			return a.sendPurchaseAction(cmd, token, purchaseAction{
				path: func(pkg, token string) string { return subscriptionV2Path(pkg, token) + ":schedulePlanTransition" },
				body: body,
			})
		},
	}
	schedToken.register(schedule)
	fl := schedule.Flags()
	fl.StringVar(&schedProduct, "product-id", "", "subscription product to schedule the transition for")
	fl.StringVar(&notBefore, "not-before", "", "earliest time the transition may take effect, RFC 3339")
	fl.StringVar(&mode, "mode", "", "tentative or definite")
	fl.StringVar(&schedEtag, "etag", "", "refuse unless the subscription still has this etag")
	fl.BoolVar(&schedConfirm, "confirm", false, "schedule the transition")

	var cancelToken purchaseToken
	var cancelProduct, cancelEtag string
	var cancelConfirm bool
	cancel := &cobra.Command{
		Use:   "cancel",
		Short: "Cancel a plan transition that is in progress",
		Long: `Cancel the plan transition that is in progress for one subscription
product of a customer's purchase. With --etag, Google Play refuses if the
subscription has changed since you read it. Requires --confirm.`,
		Example: `  playship purchases subscriptions plan-transition cancel --token <purchase token> --product-id premium --confirm`,
		Args:    noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			token, err := cancelToken.read(a)
			if err != nil {
				return err
			}
			if cancelProduct == "" {
				return usagef("--product-id is required")
			}
			if !cancelConfirm {
				return usagef("this cancels the change of plan scheduled for the customer's subscription; pass --confirm to do it")
			}
			body := play.Object{"productId": cancelProduct}
			if cancelEtag != "" {
				body["etag"] = cancelEtag
			}
			return a.sendPurchaseAction(cmd, token, purchaseAction{
				path: func(pkg, token string) string { return subscriptionV2Path(pkg, token) + ":cancelPlanTransition" },
				body: body,
				done: "Cancelled the plan transition for " + cancelProduct + ".",
			})
		},
	}
	cancelToken.register(cancel)
	cancel.Flags().StringVar(&cancelProduct, "product-id", "", "subscription product whose transition to cancel")
	cancel.Flags().StringVar(&cancelEtag, "etag", "", "refuse unless the subscription still has this etag")
	cancel.Flags().BoolVar(&cancelConfirm, "confirm", false, "cancel the transition")

	cmd.AddCommand(schedule, cancel)
	return cmd
}

func newOfferTargetingCmd(a *app) *cobra.Command {
	cmd := group("offer-targeting", "Turn the targeting of an offer on or off for one subscription",
		`Activate or deactivate the targeting of a discounted offer for a customer's
subscription purchase.`)
	for _, verb := range []struct{ use, method, short, gate, done string }{
		{"activate", ":activateOfferTargeting", "Activate targeting of an offer for a subscription purchase",
			"this targets the offer at the customer's subscription", "Activated targeting of offer %s."},
		{"deactivate", ":deactivateOfferTargeting", "Deactivate targeting of an offer for a subscription purchase",
			"this stops targeting the offer at the customer's subscription", "Deactivated targeting of offer %s."},
	} {
		var token purchaseToken
		var offer string
		var confirm bool
		sub := &cobra.Command{
			Use:     verb.use,
			Short:   verb.short,
			Long:    verb.short + `. --offer-id is the discounted offer's ID. Requires --confirm.`,
			Example: `  playship purchases subscriptions offer-targeting ` + verb.use + ` --token <purchase token> --offer-id winback --confirm`,
			Args:    noArgs,
			RunE: func(cmd *cobra.Command, _ []string) error {
				token, err := token.read(a)
				if err != nil {
					return err
				}
				if offer == "" {
					return usagef("--offer-id is required")
				}
				if !confirm {
					return usagef("%s; pass --confirm to do it", verb.gate)
				}
				return a.sendPurchaseAction(cmd, token, purchaseAction{
					path: func(pkg, token string) string { return subscriptionV2Path(pkg, token) + verb.method },
					body: play.Object{"offerId": offer},
					done: strings.Replace(verb.done, "%s", offer, 1),
				})
			},
		}
		token.register(sub)
		sub.Flags().StringVar(&offer, "offer-id", "", "ID of the discounted offer")
		sub.Flags().BoolVar(&confirm, "confirm", false, verb.use+" the targeting")
		cmd.AddCommand(sub)
	}
	return cmd
}

// Refund preferences for a chargeback review, by the word the command
// takes, with what each tells Google Play.
var refundPreferences = map[string]struct{ value, meaning string }{
	"approve": {"APPROVE", "you prefer that Google Play grants the refund in full"},
	"decline": {"DECLINE", "you prefer that Google Play declines the refund"},
	"neutral": {"NEUTRAL", "you have no preference"},
}

// maxUsageEvents is the most consumption events one review may carry.
const maxUsageEvents = 1000

// maxUsageEventsFile bounds what --usage-events-file reads.
const maxUsageEventsFile = 16 << 20

func newOrdersReviewRefundCmd(a *app) *cobra.Command {
	var orderID, refundToken, refundTokenFile, preference, percent, eventsFile string
	var sample, confirm bool
	cmd := &cobra.Command{
		Use:   "review-refund",
		Short: "Answer a chargeback review with your refund preference",
		Long: `Tell Google Play, for a chargeback request on an order, whether you would
refund it and how much of the purchase the customer used.

--pending-refund-token is the token in the pending refund review
notification Google Play sent you. --preference is your wish; the decision
stays with Google Play:

  approve   ` + refundPreferences["approve"].meaning + `
  decline   ` + refundPreferences["decline"].meaning + `
  neutral   ` + refundPreferences["neutral"].meaning + `

--sample-provided says whether the customer was given a free sample, a
trial or information about what they were buying before the purchase. It
must be given, as --sample-provided or --sample-provided=false.

--consumed-percent is how much of an in-app purchase the customer used,
from 0 to 100 with up to three decimals; leave it out for a paid app.
--usage-events-file is a JSON array of up to 1000 consumptionUsageEvents,
each an instance of the customer using what they bought, in the form
Google's reference gives for orders.reviewrefund. Requires --confirm.`,
		Example: `  playship orders review-refund --order-id GPA.1234-5678-9012-34567 --pending-refund-token <token> --preference decline --sample-provided --consumed-percent 45.2 --confirm`,
		Args:    noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if orderID == "" {
				return usagef("--order-id is required")
			}
			token, err := readRefundToken(a, refundToken, refundTokenFile)
			if err != nil {
				return err
			}
			pref, ok := refundPreferences[strings.ToLower(strings.TrimSpace(preference))]
			if !ok {
				return usagef("--preference must be approve, decline or neutral")
			}
			if !cmd.Flags().Changed("sample-provided") {
				return usagef("say whether the customer had a sample or trial before buying: --sample-provided or --sample-provided=false")
			}
			body := play.Object{
				"pendingRefundToken":    token,
				"refundPreference":      pref.value,
				"sampleContentProvided": sample,
			}
			if cmd.Flags().Changed("consumed-percent") {
				milli, err := percentMilliunits(percent)
				if err != nil {
					return err
				}
				body["consumptionPercentageMilliunits"] = milli
			}
			if eventsFile != "" {
				events, err := readUsageEvents(a, eventsFile)
				if err != nil {
					return err
				}
				body["consumptionUsageEvents"] = events
			}
			if !confirm {
				return usagef("this sends your answer on order %s to Google Play; pass --confirm to do it", orderID)
			}
			pkg, err := a.packageName()
			if err != nil {
				return err
			}
			c, err := a.api(cmd.Context())
			if err != nil {
				return err
			}
			raw, err := c.Do(cmd.Context(), http.MethodPost, play.AppPath(pkg, "orders", orderID)+":reviewrefund", nil, body)
			if err != nil {
				return err
			}
			a.notef("Sent the refund review for order %s.", orderID)
			return a.print(nonEmpty(raw), nil)
		},
	}
	fl := cmd.Flags()
	fl.StringVar(&orderID, "order-id", "", "order ID")
	fl.StringVar(&refundToken, "pending-refund-token", "", "token from the pending refund review notification")
	fl.StringVar(&refundTokenFile, "pending-refund-token-file", "", "read that token from this file, or from standard input with -")
	fl.StringVar(&preference, "preference", "", "approve, decline or neutral")
	fl.BoolVar(&sample, "sample-provided", false, "the customer had a free sample, trial or description before buying")
	fl.StringVar(&percent, "consumed-percent", "", "how much of the purchase the customer used, 0 to 100")
	fl.StringVar(&eventsFile, "usage-events-file", "", "JSON array of consumption events")
	fl.BoolVar(&confirm, "confirm", false, "send the review")
	return cmd
}

// readRefundToken returns the pending refund token from the flag or, to
// keep it out of the process list and shell history, from a file or
// standard input.
func readRefundToken(a *app, value, file string) (string, error) {
	return readBodyToken(a, "pending-refund-token", value, file)
}

// readBodyToken reads a token that is sent in a request body, so that any
// character but white space may be part of it. flag names the flag for the
// value; the one for the file is the same with "-file" added.
func readBodyToken(a *app, flag, value, file string) (string, error) {
	switch {
	case value != "" && file != "":
		return "", usagef("pass either --%s or --%s-file, not both", flag, flag)
	case value != "":
		return value, nil
	case file == "":
		return "", usagef("--%s or --%s-file is required", flag, flag)
	}
	var data []byte
	var err error
	if file == "-" {
		data, err = io.ReadAll(io.LimitReader(a.In, maxTokenFile))
	} else {
		data, err = readLimited(file, maxTokenFile)
	}
	if err != nil {
		return "", usagef("cannot read --%s-file: %v", flag, err)
	}
	token := strings.TrimSpace(string(data))
	switch {
	case token == "":
		return "", usagef("--%s-file is empty", flag)
	case strings.ContainsAny(token, " \t\r\n"):
		return "", usagef("--%s-file must hold one token and nothing else", flag)
	}
	return token, nil
}

// percentMilliunits turns a percentage with up to three decimals into
// thousandths of a percent, the unit the API takes: 45.2 becomes 45200.
func percentMilliunits(value string) (int, error) {
	bad := usagef("--consumed-percent must be a number from 0 to 100 with at most three decimals, got %q", value)
	value = strings.TrimSpace(value)
	whole, frac, _ := strings.Cut(value, ".")
	if whole == "" || len(frac) > 3 || strings.ContainsAny(value, "+-eE") {
		return 0, bad
	}
	n, err := strconv.Atoi(whole + (frac + "000")[:3])
	if err != nil || n > 100000 {
		return 0, bad
	}
	return n, nil
}

// readUsageEvents reads the consumption events of a refund review: a JSON
// array of objects, passed on as they are.
func readUsageEvents(a *app, file string) ([]any, error) {
	var data []byte
	var err error
	if file == "-" {
		data, err = io.ReadAll(io.LimitReader(a.In, maxUsageEventsFile))
	} else {
		var f *os.File
		if f, err = os.Open(file); err == nil {
			data, err = io.ReadAll(io.LimitReader(f, maxUsageEventsFile))
			f.Close()
		}
	}
	if err != nil {
		return nil, usagef("cannot read --usage-events-file: %v", err)
	}
	dec := json.NewDecoder(strings.NewReader(string(data)))
	dec.UseNumber()
	var events []any
	if err := dec.Decode(&events); err != nil {
		return nil, usagef("--usage-events-file is not a JSON array: %v", err)
	}
	if dec.More() {
		return nil, usagef("--usage-events-file must hold one JSON array and nothing else")
	}
	if len(events) > maxUsageEvents {
		return nil, usagef("--usage-events-file has %d events; Google Play takes at most %d", len(events), maxUsageEvents)
	}
	for i, e := range events {
		if _, ok := e.(map[string]any); !ok {
			return nil, usagef("--usage-events-file: event %d is not a JSON object", i+1)
		}
	}
	return events, nil
}
