// Command sandboxcheck makes real changes to the products and subscriptions
// of a throwaway app, to find out whether Google Play accepts what playship
// sends. Tests against a fake server cannot answer that.
//
//	PLAYSHIP_SANDBOX_PACKAGE=com.example.playshipsandbox \
//	  go run ./internal/tools/sandboxcheck --confirm
//
// It refuses any app that is not clearly a sandbox: the last part of the
// package name has to contain "sandbox", and the app must have nothing on
// its production track. Set the app up as docs/RELEASING.md describes.
//
// Google Play never lets a product ID be used twice, so each run makes
// products under new IDs and deletes them. A subscription whose base plan
// has been active cannot be deleted, so one, "sandbox_permanent", is kept
// and used again by every run.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dtkachuk28/playship/internal/cli"
)

const (
	envPackage  = "PLAYSHIP_SANDBOX_PACKAGE"
	permanentID = "sandbox_permanent"
	planID      = "monthly"
	trialID     = "trial"

	// Google Play's answer when an app may not offer pre-orders.
	preOrdersOff = "Pre-order offers are not enabled"
)

// settleWait is the pause between two reads that wait for a change to show.
var settleWait = time.Second

func main() {
	confirm := flag.Bool("confirm", false, "make the changes in the sandbox app")
	flag.Parse()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := check(ctx, os.Stdout, os.Getenv(envPackage), *confirm, time.Now()); err != nil {
		fmt.Fprintln(os.Stderr, "sandboxcheck:", err)
		os.Exit(1)
	}
}

type object = map[string]any

// check runs every group of steps and reports what Google Play accepted.
func check(ctx context.Context, out io.Writer, pkg string, confirm bool, now time.Time) error {
	if err := sandboxName(pkg); err != nil {
		return err
	}
	if !confirm {
		return errors.New("this changes products and subscriptions of " + pkg + "; pass --confirm to do it")
	}
	if err := notInProduction(ctx, pkg); err != nil {
		return err
	}
	run := strconv.FormatInt(now.Unix(), 36)
	newGroup := func(title string) *group {
		return &group{ctx: ctx, title: title, pkg: pkg, run: run, now: now, results: map[string]bool{}}
	}

	// These touch different products, so they can run side by side.
	groups := []*group{newGroup("One-time products"), newGroup("Pre-order"), newGroup("Draft subscription"), newGroup("Active subscription")}
	var wg sync.WaitGroup
	for i, steps := range []func(*group){oneTimeProducts, preOrder, draftSubscription, activeSubscription} {
		wg.Go(func() { steps(groups[i]) })
	}
	wg.Wait()
	// The catalog reads every item, so it waits until the rest are done.
	catalogGroup := newGroup("Catalog")
	catalog(catalogGroup)
	groups = append(groups, catalogGroup)

	results := map[string]bool{}
	for _, g := range groups {
		fmt.Fprintf(out, "%s\n%s\n", g.title, g.log.String())
		for command, ok := range g.results {
			before, seen := results[command]
			results[command] = ok && (before || !seen)
		}
	}
	var accepted, failed []string
	for command, ok := range results {
		if ok {
			accepted = append(accepted, command)
		} else {
			failed = append(failed, command)
		}
	}
	slices.Sort(accepted)
	slices.Sort(failed)
	fmt.Fprintf(out, "Accepted by Google Play (%d): %s\n", len(accepted), strings.Join(accepted, ", "))
	if len(failed) > 0 {
		return fmt.Errorf("%d commands failed: %s", len(failed), strings.Join(failed, ", "))
	}
	return nil
}

// sandboxName keeps the check away from an app that matters.
func sandboxName(pkg string) error {
	if pkg == "" {
		return errors.New("set " + envPackage + " to the package name of the sandbox app")
	}
	last := pkg[strings.LastIndex(pkg, ".")+1:]
	if !strings.Contains(strings.ToLower(last), "sandbox") {
		return fmt.Errorf("%s does not look like a sandbox: the last part of its name has to contain \"sandbox\"", pkg)
	}
	return nil
}

func notInProduction(ctx context.Context, pkg string) error {
	stdout, stderr, code := playship(ctx, pkg, nil, "tracks", "list")
	if code != 0 {
		return fmt.Errorf("cannot read the app's tracks, so it is not known to be a sandbox: %s", lastLines(stderr))
	}
	var list struct {
		Tracks []struct {
			Track    string `json:"track"`
			Releases []struct {
				Status string `json:"status"`
			} `json:"releases"`
		} `json:"tracks"`
	}
	if err := json.Unmarshal([]byte(stdout), &list); err != nil {
		return fmt.Errorf("cannot read the app's tracks: %w", err)
	}
	if len(list.Tracks) == 0 {
		return errors.New("Google Play listed no tracks, so the app is not known to be a sandbox")
	}
	for _, t := range list.Tracks {
		for _, r := range t.Releases {
			if t.Track == "production" && r.Status != "draft" {
				return fmt.Errorf("%s has a release in production, so it is not a sandbox", pkg)
			}
		}
	}
	return nil
}

// playship runs one command in this process, as the program itself would.
func playship(ctx context.Context, pkg string, in any, args ...string) (stdout, stderr string, code int) {
	var input []byte
	if in != nil {
		var err error
		if input, err = json.Marshal(in); err != nil {
			return "", err.Error(), 1
		}
	}
	var o, e bytes.Buffer
	streams := cli.Streams{In: bytes.NewReader(input), Out: &o, Err: &e}
	code = cli.Run(ctx, "sandboxcheck", streams, append(args, "--package", pkg, "--output", "json"))
	return o.String(), e.String(), code
}

// group is a series of steps on the same product.
type group struct {
	ctx     context.Context
	title   string
	pkg     string
	run     string
	now     time.Time
	log     bytes.Buffer
	results map[string]bool // by command: whether every use of it worked
}

func (g *group) record(command, detail string, err error) bool {
	before, seen := g.results[command]
	g.results[command] = err == nil && (before || !seen)
	if err != nil {
		fmt.Fprintf(&g.log, "  FAILED  %s %s\n          %s\n", command, detail, strings.ReplaceAll(err.Error(), "\n", "\n          "))
		return false
	}
	fmt.Fprintf(&g.log, "  ok      %s %s\n", command, detail)
	return true
}

// do runs a command, with in as the file it reads from standard input, and
// checks its answer.
func (g *group) do(command string, in any, want func(object) error, flags ...string) (object, bool) {
	args := append(strings.Fields(command), flags...)
	if in != nil {
		args = append(args, "--file", "-")
	}
	stdout, stderr, code := playship(g.ctx, g.pkg, in, args...)
	detail := strings.Join(slices.DeleteFunc(slices.Clone(flags), func(s string) bool { return s == "--confirm" }), " ")
	if code != 0 && strings.Contains(stderr, preOrdersOff) {
		// This says something about the app and nothing about the command.
		fmt.Fprintf(&g.log, "  skipped %s %s\n          %s\n", command, detail, preOrdersOff)
		return nil, false
	}
	if code != 0 {
		return nil, g.record(command, detail, fmt.Errorf("exit %d: %s", code, lastLines(stderr)))
	}
	var obj object
	if err := json.Unmarshal([]byte(stdout), &obj); err != nil {
		return nil, g.record(command, detail, fmt.Errorf("the answer is not a JSON object: %w", err))
	}
	if want != nil {
		if err := want(obj); err != nil {
			return obj, g.record(command, detail, err)
		}
	}
	return obj, g.record(command, detail, nil)
}

// settle reads until want is satisfied: Google Play may take a moment to
// show a change it has accepted. The result counts for the command that
// made the change.
func (g *group) settle(changedBy string, want func(object) error, args ...string) {
	var err error
	for try := range 5 {
		if try > 0 {
			select {
			case <-g.ctx.Done():
				g.record(changedBy, "(read back)", g.ctx.Err())
				return
			case <-time.After(settleWait):
			}
		}
		stdout, stderr, code := playship(g.ctx, g.pkg, nil, args...)
		if code != 0 {
			err = fmt.Errorf("exit %d: %s", code, lastLines(stderr))
			continue
		}
		var obj object
		if err = json.Unmarshal([]byte(stdout), &obj); err == nil {
			err = want(obj)
		}
		if err == nil {
			break
		}
	}
	g.record(changedBy, "(read back)", err)
}

func lastLines(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	return strings.Join(lines[max(0, len(lines)-3):], "\n")
}

// field wants the value at a path such as "listings.0.title".
func field(path, want string) func(object) error {
	return func(obj object) error {
		var v any = obj
		for part := range strings.SplitSeq(path, ".") {
			switch t := v.(type) {
			case object:
				v = t[part]
			case []any:
				i, err := strconv.Atoi(part)
				if err != nil || i >= len(t) {
					return fmt.Errorf("%s: there is no item %s", path, part)
				}
				v = t[i]
			default:
				return fmt.Errorf("%s is missing", path)
			}
		}
		if got := fmt.Sprint(v); got != want {
			return fmt.Errorf("%s is %q, want %q", path, got, want)
		}
		return nil
	}
}

// item finds the entry of a list whose key field has the given value.
func item(obj object, list, key, value string) object {
	items, _ := obj[list].([]any)
	for _, it := range items {
		if o, ok := it.(object); ok && o[key] == value {
			return o
		}
	}
	return nil
}

// state wants an entry of a list to be in one of the given states.
func state(list, key, value string, states ...string) func(object) error {
	return func(obj object) error {
		it := item(obj, list, key, value)
		if it == nil {
			return fmt.Errorf("%s has no %s", list, value)
		}
		if got, _ := it["state"].(string); !slices.Contains(states, got) {
			return fmt.Errorf("%s is %s, want %s", value, got, strings.Join(states, " or "))
		}
		return nil
	}
}

func listed(list, key, value string, want bool) func(object) error {
	return func(obj object) error {
		if got := item(obj, list, key, value) != nil; got != want {
			return fmt.Errorf("%s listed: %t, want %t", value, got, want)
		}
		return nil
	}
}

func usd(units string) object {
	return object{"currencyCode": "USD", "units": units, "nanos": 990000000}
}

func listings(title string) []object {
	return []object{{"languageCode": "en-US", "title": title, "description": "Made by playship's sandbox check."}}
}

func purchaseOption(id, availability string) object {
	return object{
		"purchaseOptionId": id,
		"buyOption":        object{},
		"regionalPricingAndAvailabilityConfigs": []object{
			{"regionCode": "US", "price": usd("1"), "availability": availability},
		},
	}
}

func basePlan(id, period string) object {
	return object{
		"basePlanId":               id,
		"autoRenewingBasePlanType": object{"billingPeriodDuration": period},
		"regionalConfigs":          []object{{"regionCode": "US", "newSubscriberAvailability": true, "price": usd("4")}},
	}
}

func oneTimeProducts(g *group) {
	id := "sb_" + g.run + "_coins"
	product := []string{"--product-id", id}
	inOption := func(option string, more ...string) []string {
		return append([]string{"--product-id", id, "--purchase-option-id", option}, more...)
	}
	const day = 24 * time.Hour

	if _, ok := g.do("products create", object{
		"productId": id,
		"listings":  listings("Coins"),
		"purchaseOptions": []object{
			purchaseOption("buy", "AVAILABLE"),
			purchaseOption("spare", "AVAILABLE"),
		},
	}, field("productId", id), "--confirm"); !ok {
		return
	}
	g.do("products get", nil, field("listings.0.title", "Coins"), product...)
	g.do("products list", nil, listed("oneTimeProducts", "productId", id, true), "--paginate")
	g.do("products update", object{"productId": id, "listings": listings("More coins")},
		field("listings.0.title", "More coins"), "--confirm")

	g.do("products purchase-options delete", nil, nil, inOption("spare", "--confirm")...)
	g.settle("products purchase-options delete", listed("purchaseOptions", "purchaseOptionId", "spare", false),
		append([]string{"products", "get"}, product...)...)
	g.do("products purchase-options activate", nil, nil, inOption("buy", "--confirm")...)
	g.settle("products purchase-options activate", state("purchaseOptions", "purchaseOptionId", "buy", "ACTIVE"),
		append([]string{"products", "get"}, product...)...)

	// A discount can be stopped. Once active, it cannot be deleted, so
	// another one is made for that.
	offerState := func(changedBy, option, offer, want string) {
		g.settle(changedBy, field("state", want),
			append([]string{"products", "offers", "get"}, inOption(option, "--offer-id", offer)...)...)
	}
	discount := func(offer string, fraction float64) object {
		return object{
			"productId": id, "purchaseOptionId": "buy", "offerId": offer,
			"discountedOffer": object{"startTime": g.at(time.Hour), "endTime": g.at(30 * day)},
			"regionalPricingAndAvailabilityConfigs": []object{
				{"regionCode": "US", "availability": "AVAILABLE", "relativeDiscount": fraction},
			},
		}
	}
	launch := inOption("buy", "--offer-id", "launch")
	if _, ok := g.do("products offers create", discount("launch", 0.25), nil, "--confirm"); ok {
		g.do("products offers get", nil, field("offerId", "launch"), launch...)
		g.do("products offers list", nil, listed("oneTimeProductOffers", "offerId", "launch", true),
			append(slices.Clone(product), "--paginate")...)
		g.do("products offers update", discount("launch", 0.5), nil, "--confirm")
		g.settle("products offers update", field("regionalPricingAndAvailabilityConfigs.0.relativeDiscount", "0.5"),
			append([]string{"products", "offers", "get"}, launch...)...)
		g.do("products offers activate", nil, nil, append(slices.Clone(launch), "--confirm")...)
		offerState("products offers activate", "buy", "launch", "ACTIVE")
		g.do("products offers deactivate", nil, nil, append(slices.Clone(launch), "--confirm")...)
		offerState("products offers deactivate", "buy", "launch", "INACTIVE")
	}
	if _, ok := g.do("products offers create", discount("unused", 0.1), nil, "--confirm"); ok {
		g.do("products offers delete", nil, nil, inOption("buy", "--offer-id", "unused", "--confirm")...)
		g.settle("products offers delete", listed("oneTimeProductOffers", "offerId", "unused", false),
			append([]string{"products", "offers", "list", "--paginate"}, product...)...)
	}

	g.retire(id, "buy")
}

// preOrder has a product of its own: Google Play does not let one product
// be on sale and open for pre-order in the same country.
func preOrder(g *group) {
	id := "sb_" + g.run + "_early"
	product := []string{"--product-id", id}
	option := append(slices.Clone(product), "--purchase-option-id", "early")
	const day = 24 * time.Hour

	if _, ok := g.do("products create", object{
		"productId":       id,
		"listings":        listings("Early access"),
		"purchaseOptions": []object{purchaseOption("early", "AVAILABLE_IF_RELEASED")},
	}, field("productId", id), "--confirm"); !ok {
		return
	}
	g.do("products purchase-options activate", nil, nil, append(slices.Clone(option), "--confirm")...)
	g.settle("products purchase-options activate", state("purchaseOptions", "purchaseOptionId", "early", "ACTIVE"),
		append([]string{"products", "get"}, product...)...)

	// It can be cancelled, but not stopped as a discount can.
	if _, ok := g.do("products offers create", object{
		"productId": id, "purchaseOptionId": "early", "offerId": "preorder",
		"preOrderOffer": object{
			"startTime": g.at(time.Hour), "endTime": g.at(20 * day), "releaseTime": g.at(21 * day),
			"priceChangeBehavior": "PRE_ORDER_PRICE_CHANGE_BEHAVIOR_TWO_POINT_LOWEST",
		},
		"regionalPricingAndAvailabilityConfigs": []object{{"regionCode": "US", "availability": "AVAILABLE", "noOverride": object{}}},
	}, nil, "--confirm"); ok {
		offer := append(slices.Clone(option), "--offer-id", "preorder")
		get := append([]string{"products", "offers", "get"}, offer...)
		g.do("products offers activate", nil, nil, append(slices.Clone(offer), "--confirm")...)
		g.settle("products offers activate", field("state", "ACTIVE"), get...)
		g.do("products offers cancel", nil, nil, append(slices.Clone(offer), "--confirm")...)
		g.settle("products offers cancel", field("state", "CANCELLED"), get...)
	}
	g.retire(id, "early")
}

// at is a time from now. Google Play wants an offer to start and end on a
// whole minute.
func (g *group) at(d time.Duration) string {
	return g.now.Add(d).UTC().Truncate(time.Minute).Format(time.RFC3339)
}

// retire takes a one-time product off sale and deletes it.
func (g *group) retire(id, option string) {
	product := []string{"--product-id", id}
	g.do("products purchase-options deactivate", nil, nil,
		append(slices.Clone(product), "--purchase-option-id", option, "--confirm")...)
	g.settle("products purchase-options deactivate",
		state("purchaseOptions", "purchaseOptionId", option, "INACTIVE", "INACTIVE_PUBLISHED"),
		append([]string{"products", "get"}, product...)...)
	g.do("products delete", nil, nil, append(slices.Clone(product), "--confirm")...)
	g.settle("products delete", listed("oneTimeProducts", "productId", id, false), "products", "list", "--paginate")
}

// draftSubscription covers what only works before a base plan is active.
func draftSubscription(g *group) {
	id := "sb_" + g.run + "_draft"
	if _, ok := g.do("subscriptions create", object{
		"productId": id,
		"listings":  listings("Draft"),
		"basePlans": []object{basePlan(planID, "P1M"), basePlan("yearly", "P1Y")},
	}, state("basePlans", "basePlanId", planID, "DRAFT"), "--confirm"); !ok {
		return
	}
	g.do("subscriptions get", nil, field("productId", id), "--product-id", id)
	g.do("subscriptions update", object{"productId": id, "listings": listings("Still a draft")},
		field("listings.0.title", "Still a draft"), "--confirm")
	g.do("subscriptions base-plans delete", nil, nil, "--product-id", id, "--base-plan-id", "yearly", "--confirm")
	g.settle("subscriptions base-plans delete", listed("basePlans", "basePlanId", "yearly", false),
		"subscriptions", "get", "--product-id", id)
	g.do("subscriptions delete", nil, nil, "--product-id", id, "--confirm")
	g.settle("subscriptions delete", listed("subscriptions", "productId", id, false), "subscriptions", "list", "--paginate")
}

// activeSubscription uses the one subscription that stays, because an
// active base plan and its offers can be stopped but never deleted.
func activeSubscription(g *group) {
	plan := []string{"--product-id", permanentID, "--base-plan-id", planID}
	inPlan := func(more ...string) []string { return append(slices.Clone(plan), more...) }
	get := []string{"subscriptions", "get", "--product-id", permanentID}

	all, ok := g.do("subscriptions list", nil, nil, "--paginate")
	if !ok {
		return
	}
	if item(all, "subscriptions", "productId", permanentID) == nil {
		if _, ok := g.do("subscriptions create", object{
			"productId": permanentID,
			"listings":  listings("Sandbox"),
			"basePlans": []object{basePlan(planID, "P1M")},
		}, nil, "--confirm"); !ok {
			return
		}
	}
	if _, ok := g.do("subscriptions base-plans activate", nil, nil, inPlan("--confirm")...); !ok {
		return
	}
	g.settle("subscriptions base-plans activate", state("basePlans", "basePlanId", planID, "ACTIVE"), get...)

	offer := func(id, duration string) object {
		return object{
			"productId": permanentID, "basePlanId": planID, "offerId": id,
			"regionalConfigs": []object{{"regionCode": "US", "newSubscriberAvailability": true}},
			"phases": []object{{
				"duration": duration, "recurrenceCount": 1,
				"regionalConfigs": []object{{"regionCode": "US", "free": object{}}},
			}},
		}
	}
	// An offer that stays a draft can be deleted.
	draft := "d" + g.run
	if _, ok := g.do("subscriptions offers create", offer(draft, "P7D"), field("state", "DRAFT"), "--confirm"); ok {
		g.do("subscriptions offers get", nil, field("offerId", draft), inPlan("--offer-id", draft)...)
		g.do("subscriptions offers update", offer(draft, "P14D"), nil, "--confirm")
		g.settle("subscriptions offers update", field("phases.0.duration", "P14D"),
			append([]string{"subscriptions", "offers", "get"}, inPlan("--offer-id", draft)...)...)
		g.do("subscriptions offers delete", nil, nil, inPlan("--offer-id", draft, "--confirm")...)
		g.settle("subscriptions offers delete", listed("subscriptionOffers", "offerId", draft, false),
			append([]string{"subscriptions", "offers", "--paginate"}, plan...)...)
	}
	// One that has been active stays.
	offers, ok := g.do("subscriptions offers", nil, nil, inPlan("--paginate")...)
	if ok && item(offers, "subscriptionOffers", "offerId", trialID) == nil {
		_, ok = g.do("subscriptions offers create", offer(trialID, "P7D"), nil, "--confirm")
	}
	if ok {
		for _, change := range []struct{ command, state string }{
			{"subscriptions offers activate", "ACTIVE"}, {"subscriptions offers deactivate", "INACTIVE"},
		} {
			g.do(change.command, nil, nil, inPlan("--offer-id", trialID, "--confirm")...)
			g.settle(change.command, field("state", change.state),
				append([]string{"subscriptions", "offers", "get"}, inPlan("--offer-id", trialID)...)...)
		}
	}

	// A new price, then moving older subscribers to it. The sandbox has
	// none, so this only shows that Google Play accepts the request.
	if sub, ok := g.do("subscriptions get", nil, nil, "--product-id", permanentID); ok {
		units := "5"
		if field("basePlans.0.regionalConfigs.0.price.units", "5")(sub) == nil {
			units = "4"
		}
		changed := basePlan(planID, "P1M")
		changed["regionalConfigs"] = []object{{"regionCode": "US", "newSubscriberAvailability": true, "price": usd(units)}}
		if _, ok := g.do("subscriptions update", object{"productId": permanentID, "basePlans": []object{changed}},
			field("basePlans.0.regionalConfigs.0.price.units", units), "--confirm"); ok {
			g.do("subscriptions base-plans migrate-prices", nil, nil,
				inPlan("--region", "US", "--before", g.now.UTC().Format(time.RFC3339), "--confirm")...)
		}
	}
	g.do("subscriptions base-plans deactivate", nil, nil, inPlan("--confirm")...)
	g.settle("subscriptions base-plans deactivate", state("basePlans", "basePlanId", planID, "INACTIVE"), get...)
}

func catalog(g *group) {
	dir, err := os.MkdirTemp("", "playship-sandbox-")
	if err != nil {
		g.record("catalog pull", "", err)
		return
	}
	defer os.RemoveAll(dir)
	id := "sb_" + g.run + "_catalog"
	push := func(title string) bool {
		data, err := json.Marshal(object{
			"packageName": g.pkg, "productId": id, "listings": listings(title),
			"purchaseOptions": []object{purchaseOption("buy", "AVAILABLE")},
		})
		if err == nil {
			err = os.MkdirAll(filepath.Join(dir, "products"), 0o755)
		}
		if err == nil {
			err = os.WriteFile(filepath.Join(dir, "products", id+".json"), data, 0o600)
		}
		if err != nil {
			return g.record("catalog push", "", err)
		}
		_, ok := g.do("catalog push", nil, nil, "--dir", dir, "--confirm")
		if ok {
			g.settle("catalog push", field("listings.0.title", title), "products", "get", "--product-id", id)
		}
		return ok
	}

	if _, ok := g.do("catalog pull", nil, nil, "--dir", dir); !ok {
		return
	}
	// Nothing was edited, so nothing may be found to change.
	g.do("catalog push", nil, func(obj object) error {
		for _, list := range obj {
			items, _ := list.([]any)
			for _, it := range items {
				if o, ok := it.(object); ok && o["action"] != nil && o["action"] != "unchanged" {
					return fmt.Errorf("an unedited catalog has something to %v: %v", o["action"], o["productId"])
				}
			}
		}
		return nil
	}, "--dir", dir, "--dry-run")
	if push("Catalog") {
		push("Catalog, changed")
	}
	g.do("products delete", nil, nil, "--product-id", id, "--confirm")
}
