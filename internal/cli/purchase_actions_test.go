package cli

import (
	"strings"
	"testing"
)

func TestPurchasesProductAcknowledgeAndConsume(t *testing.T) {
	f, srv := newFakePlay(t)
	product := purchasesRoute + "/products/coins_100/tokens/tok"
	f.on("POST "+product+":acknowledge", 204, ``)
	f.on("POST "+product+":consume", 204, ``)

	res := run(t, srv, "purchases", "products", "acknowledge", "--product-id", "coins_100", "--token", "tok", "--confirm")
	if res.code != ExitOK || !strings.Contains(res.stderr, "Acknowledged the purchase of coins_100") || res.stdout != "{}\n" {
		t.Fatalf("acknowledge: exit %d, stdout %q, stderr %q", res.code, res.stdout, res.stderr)
	}
	f.assertBody("POST "+product+":acknowledge", `{}`)

	res = run(t, srv, "purchases", "products", "acknowledge", "--product-id", "coins_100", "--token", "tok", "--developer-payload", "order 7", "--confirm")
	if res.code != ExitOK {
		t.Fatalf("acknowledge with a payload: exit %d: %s", res.code, res.stderr)
	}
	f.assertBody("POST "+product+":acknowledge", `{"developerPayload":"order 7"}`)

	f.calls = nil
	res = run(t, srv, "purchases", "products", "consume", "--product-id", "coins_100", "--token", "tok", "--confirm")
	if res.code != ExitOK || !strings.Contains(res.stderr, "Consumed the purchase of coins_100") {
		t.Fatalf("consume: exit %d, stderr %q", res.code, res.stderr)
	}
	f.assertCalls("POST " + product + ":consume")
}

func TestPurchasesSubscriptionAcknowledge(t *testing.T) {
	f, srv := newFakePlay(t)
	// Acknowledging is a method of the older subscriptions resource, whose
	// path names the subscription.
	route := "POST " + purchasesRoute + "/subscriptions/premium/tokens/tok:acknowledge"
	f.on(route, 204, ``)

	res := run(t, srv, "purchases", "subscriptions", "acknowledge", "--product-id", "premium", "--token", "tok", "--confirm")
	if res.code != ExitOK || !strings.Contains(res.stderr, "Acknowledged the purchase of premium") {
		t.Fatalf("exit %d: %s", res.code, res.stderr)
	}
	f.assertBody(route, `{}`)

	res = run(t, srv, "purchases", "subscriptions", "acknowledge", "--product-id", "premium", "--token", "tok",
		"--developer-payload", "p", "--obfuscated-account-id", "acc", "--obfuscated-profile-id", "prof", "--confirm")
	if res.code != ExitOK {
		t.Fatalf("exit %d: %s", res.code, res.stderr)
	}
	f.assertBody(route, `{"developerPayload":"p","externalAccountIds":{"obfuscatedAccountId":"acc","obfuscatedProfileId":"prof"}}`)
}

func TestPurchasesSubscriptionDefer(t *testing.T) {
	f, srv := newFakePlay(t)
	route := "POST " + purchasesRoute + "/subscriptionsv2/tokens/tok:defer"
	answer := `{"itemExpiryTimeDetails":[{"productId":"premium","expiryTime":"2027-01-22T00:00:00Z"}]}`
	f.on(route, 200, answer)

	// Durations are sent as whole seconds.
	for by, seconds := range map[string]string{"7d": "604800s", "36h": "129600s", "90m": "5400s", "3600s": "3600s"} {
		res := run(t, srv, "purchases", "subscriptions", "defer", "--token", "tok", "--by", by, "--etag", "e1", "--confirm")
		if res.code != ExitOK || res.stdout != answer+"\n" {
			t.Fatalf("--by %s: exit %d, stdout %q, stderr %q", by, res.code, res.stdout, res.stderr)
		}
		f.assertBody(route, `{"deferralContext":{"deferDuration":"`+seconds+`","etag":"e1"}}`)
	}

	// A dry run is Google's own: the same request, marked validateOnly.
	res := run(t, srv, "purchases", "subscriptions", "defer", "--token", "tok", "--by", "7d", "--etag", "e1", "--dry-run")
	if res.code != ExitOK {
		t.Fatalf("--dry-run: exit %d: %s", res.code, res.stderr)
	}
	f.assertBody(route, `{"deferralContext":{"deferDuration":"604800s","etag":"e1","validateOnly":true}}`)
}

// The dry-run policy cannot tell a rehearsed deferral from a real one, so
// it refuses both.
func TestPolicyRefusesDeferDryRun(t *testing.T) {
	for _, policy := range []string{"dry-run", "read-only"} {
		f, srv := newFakePlay(t)
		res := runPolicy(t, srv, policy, "purchases", "subscriptions", "defer", "--token", "tok", "--by", "7d", "--etag", "e1", "--dry-run")
		if res.code != ExitPolicy || len(f.calls) != 0 {
			t.Errorf("%s: exit %d, calls %v, stderr %q", policy, res.code, f.calls, res.stderr)
		}
	}
}

func TestPurchasesSubscriptionPlanTransition(t *testing.T) {
	f, srv := newFakePlay(t)
	sub := "POST " + purchasesRoute + "/subscriptionsv2/tokens/tok"
	f.on(sub+":schedulePlanTransition", 200, `{"planTransitionDetails":{"productId":"premium","basePlanId":"yearly"}}`)
	f.on(sub+":cancelPlanTransition", 200, `{}`)

	schedule := []string{"purchases", "subscriptions", "plan-transition", "schedule", "--token", "tok", "--product-id", "premium", "--confirm"}
	// The time is sent in UTC.
	res := run(t, srv, append(schedule, "--not-before", "2027-01-15T02:00:00+02:00", "--mode", "tentative")...)
	if res.code != ExitOK || !strings.Contains(res.stdout, `"basePlanId":"yearly"`) {
		t.Fatalf("schedule: exit %d, stdout %q, stderr %q", res.code, res.stdout, res.stderr)
	}
	f.assertBody(sub+":schedulePlanTransition", `{"productId":"premium","earliestTransitionEffectiveTime":"2027-01-15T00:00:00Z","tentativeTransition":{}}`)

	res = run(t, srv, append(schedule, "--not-before", "2027-01-15T00:00:00Z", "--mode", "definite", "--etag", "e1")...)
	if res.code != ExitOK {
		t.Fatalf("schedule definite: exit %d: %s", res.code, res.stderr)
	}
	f.assertBody(sub+":schedulePlanTransition", `{"productId":"premium","earliestTransitionEffectiveTime":"2027-01-15T00:00:00Z","definiteTransition":{},"etag":"e1"}`)

	res = run(t, srv, "purchases", "subscriptions", "plan-transition", "cancel", "--token", "tok", "--product-id", "premium", "--etag", "e1", "--confirm")
	if res.code != ExitOK || !strings.Contains(res.stderr, "Cancelled the plan transition for premium") {
		t.Fatalf("cancel: exit %d: %s", res.code, res.stderr)
	}
	f.assertBody(sub+":cancelPlanTransition", `{"productId":"premium","etag":"e1"}`)
}

func TestPurchasesSubscriptionOfferTargeting(t *testing.T) {
	f, srv := newFakePlay(t)
	sub := "POST " + purchasesRoute + "/subscriptionsv2/tokens/tok"
	f.on(sub+":activateOfferTargeting", 200, `{}`)
	f.on(sub+":deactivateOfferTargeting", 200, `{}`)

	for verb, method := range map[string]string{"activate": ":activateOfferTargeting", "deactivate": ":deactivateOfferTargeting"} {
		res := run(t, srv, "purchases", "subscriptions", "offer-targeting", verb, "--token", "tok", "--offer-id", "winback", "--confirm")
		if res.code != ExitOK || !strings.Contains(res.stderr, "targeting of offer winback") {
			t.Fatalf("%s: exit %d: %s", verb, res.code, res.stderr)
		}
		f.assertBody(sub+method, `{"offerId":"winback"}`)
	}
}

func TestOrdersReviewRefund(t *testing.T) {
	f, srv := newFakePlay(t)
	route := "POST " + ordersRoute + "/GPA.1:reviewrefund"
	f.on(route, 204, ``)
	review := []string{"orders", "review-refund", "--order-id", "GPA.1", "--confirm"}

	res := run(t, srv, append(review, "--pending-refund-token", "prt", "--preference", "Decline", "--sample-provided")...)
	if res.code != ExitOK || !strings.Contains(res.stderr, "Sent the refund review for order GPA.1") {
		t.Fatalf("exit %d: %s", res.code, res.stderr)
	}
	f.assertBody(route, `{"pendingRefundToken":"prt","refundPreference":"DECLINE","sampleContentProvided":true}`)

	// "No sample" is an answer too, and has to reach Google Play as false.
	events := writeFile(t, "events.json", `[{"consumptionTime":"2026-12-01T10:00:00Z","location":{"regionCode":"CH"}},{"consumptionItemDescription":"level 3"}]`)
	res = run(t, srv, append(review, "--pending-refund-token-file", writeFile(t, "prt.txt", "prt\n"), "--preference", "approve",
		"--sample-provided=false", "--consumed-percent", "45.2", "--usage-events-file", events)...)
	if res.code != ExitOK {
		t.Fatalf("exit %d: %s", res.code, res.stderr)
	}
	f.assertBody(route, `{"pendingRefundToken":"prt","refundPreference":"APPROVE","sampleContentProvided":false,"consumptionPercentageMilliunits":45200,`+
		`"consumptionUsageEvents":[{"consumptionTime":"2026-12-01T10:00:00Z","location":{"regionCode":"CH"}},{"consumptionItemDescription":"level 3"}]}`)

	res = runStreams(t, srv, testPkg, Streams{In: strings.NewReader("prt-stdin\n")},
		append(review, "--pending-refund-token-file", "-", "--preference", "neutral", "--sample-provided", "--consumed-percent", "0")...)
	if res.code != ExitOK {
		t.Fatalf("exit %d: %s", res.code, res.stderr)
	}
	f.assertBody(route, `{"pendingRefundToken":"prt-stdin","refundPreference":"NEUTRAL","sampleContentProvided":true,"consumptionPercentageMilliunits":0}`)
}

func TestPercentMilliunits(t *testing.T) {
	for in, want := range map[string]int{"0": 0, "45.2": 45200, "45.25": 45250, "0.001": 1, "100": 100000, "100.000": 100000, "7.": 7000} {
		if got, err := percentMilliunits(in); err != nil || got != want {
			t.Errorf("percentMilliunits(%q) = %d, %v; want %d", in, got, err, want)
		}
	}
	for _, in := range []string{"", ".5", "100.001", "101", "-1", "+5", "1e2", "45.2001", "half", "4 5", "0x10"} {
		if got, err := percentMilliunits(in); err == nil {
			t.Errorf("percentMilliunits(%q) = %d, want an error", in, got)
		}
	}
}

func TestPurchaseActionsUsageErrorsMakeNoRequests(t *testing.T) {
	sub := []string{"purchases", "subscriptions"}
	deferral := append(sub[:2:2], "defer", "--token", "tok")
	schedule := append(sub[:2:2], "plan-transition", "schedule", "--token", "tok")
	review := []string{"orders", "review-refund", "--order-id", "GPA.1"}
	with := func(base []string, more ...string) []string { return append(base[:len(base):len(base)], more...) }
	manyEvents := "[" + strings.TrimSuffix(strings.Repeat("{},", 1001), ",") + "]"

	tests := map[string]struct {
		args []string
		want string
	}{
		"acknowledge without a product":              {[]string{"purchases", "products", "acknowledge", "--token", "tok", "--confirm"}, "--product-id is required"},
		"acknowledge without a token":                {[]string{"purchases", "products", "acknowledge", "--product-id", "p", "--confirm"}, "--token or --token-file is required"},
		"acknowledge without confirm":                {[]string{"purchases", "products", "acknowledge", "--product-id", "p", "--token", "tok"}, "--confirm"},
		"consume without a product":                  {[]string{"purchases", "products", "consume", "--token", "tok", "--confirm"}, "--product-id is required"},
		"consume without confirm":                    {[]string{"purchases", "products", "consume", "--product-id", "p", "--token", "tok"}, "--confirm"},
		"subscription acknowledge without a product": {with(sub, "acknowledge", "--token", "tok", "--confirm"), "--product-id is required"},
		"subscription acknowledge without confirm":   {with(sub, "acknowledge", "--token", "tok", "--product-id", "p"), "--confirm"},

		"defer without a duration":     {with(deferral, "--etag", "e", "--confirm"), "--by is required"},
		"defer by a word":              {with(deferral, "--by", "a week", "--etag", "e", "--confirm"), "not a duration"},
		"defer by nothing":             {with(deferral, "--by", "0d", "--etag", "e", "--confirm"), "positive"},
		"defer backwards":              {with(deferral, "--by", "-7d", "--etag", "e", "--confirm"), "positive"},
		"defer by part of a second":    {with(deferral, "--by", "1500ms", "--etag", "e", "--confirm"), "whole seconds"},
		"defer by too many days":       {with(deferral, "--by", "999999999999d", "--etag", "e", "--confirm"), "not a duration"},
		"defer without an etag":        {with(deferral, "--by", "7d", "--confirm"), "--etag is required"},
		"defer without confirm":        {with(deferral, "--by", "7d", "--etag", "e"), "--confirm"},
		"defer with confirm and a dry": {with(deferral, "--by", "7d", "--etag", "e", "--confirm", "--dry-run"), "mutually exclusive"},

		"schedule without a product":          {with(schedule, "--not-before", "2027-01-15T00:00:00Z", "--mode", "definite", "--confirm"), "--product-id is required"},
		"schedule without a time":             {with(schedule, "--product-id", "p", "--mode", "definite", "--confirm"), "--not-before is required"},
		"schedule at a bad time":              {with(schedule, "--product-id", "p", "--not-before", "next month", "--mode", "definite", "--confirm"), "RFC 3339"},
		"schedule without a mode":             {with(schedule, "--product-id", "p", "--not-before", "2027-01-15T00:00:00Z", "--confirm"), "--mode must be"},
		"schedule without confirm":            {with(schedule, "--product-id", "p", "--not-before", "2027-01-15T00:00:00Z", "--mode", "definite"), "--confirm"},
		"transition cancel without a product": {with(sub, "plan-transition", "cancel", "--token", "tok", "--confirm"), "--product-id is required"},
		"transition cancel without confirm":   {with(sub, "plan-transition", "cancel", "--token", "tok", "--product-id", "p"), "--confirm"},

		"targeting without an offer": {with(sub, "offer-targeting", "activate", "--token", "tok", "--confirm"), "--offer-id is required"},
		"targeting without confirm":  {with(sub, "offer-targeting", "deactivate", "--token", "tok", "--offer-id", "o"), "--confirm"},

		"review without an order":      {[]string{"orders", "review-refund", "--pending-refund-token", "prt", "--preference", "decline", "--sample-provided", "--confirm"}, "--order-id is required"},
		"review without a token":       {with(review, "--preference", "decline", "--sample-provided", "--confirm"), "--pending-refund-token or --pending-refund-token-file is required"},
		"review with two tokens":       {with(review, "--pending-refund-token", "prt", "--pending-refund-token-file", "f", "--preference", "decline", "--sample-provided", "--confirm"), "not both"},
		"review with an empty token":   {with(review, "--pending-refund-token-file", writeFile(t, "empty.txt", "\n"), "--preference", "decline", "--sample-provided", "--confirm"), "is empty"},
		"review without a preference":  {with(review, "--pending-refund-token", "prt", "--sample-provided", "--confirm"), "--preference must be"},
		"review with a bad preference": {with(review, "--pending-refund-token", "prt", "--preference", "refuse", "--sample-provided", "--confirm"), "--preference must be"},
		"review without the sample":    {with(review, "--pending-refund-token", "prt", "--preference", "decline", "--confirm"), "--sample-provided"},
		"review with a bad percentage": {with(review, "--pending-refund-token", "prt", "--preference", "decline", "--sample-provided", "--consumed-percent", "150", "--confirm"), "--consumed-percent must be"},
		"review with events that are not a list": {with(review, "--pending-refund-token", "prt", "--preference", "decline", "--sample-provided",
			"--usage-events-file", writeFile(t, "object.json", `{"consumptionTime":"2026-12-01T10:00:00Z"}`), "--confirm"), "not a JSON array"},
		"review with an event that is not an object": {with(review, "--pending-refund-token", "prt", "--preference", "decline", "--sample-provided",
			"--usage-events-file", writeFile(t, "strings.json", `[{}, "x"]`), "--confirm"), "event 2 is not a JSON object"},
		"review with too many events": {with(review, "--pending-refund-token", "prt", "--preference", "decline", "--sample-provided",
			"--usage-events-file", writeFile(t, "many.json", manyEvents), "--confirm"), "at most 1000"},
		"review with a missing events file": {with(review, "--pending-refund-token", "prt", "--preference", "decline", "--sample-provided",
			"--usage-events-file", "no-such-file.json", "--confirm"), "cannot read --usage-events-file"},
		"review without confirm": {with(review, "--pending-refund-token", "prt", "--preference", "decline", "--sample-provided"), "--confirm"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			f, srv := newFakePlay(t)
			res := run(t, srv, tt.args...)
			if res.code != ExitUsage || !strings.Contains(res.stderr, tt.want) {
				t.Errorf("exit %d, stderr %q, want %q", res.code, res.stderr, tt.want)
			}
			f.assertCalls()
		})
	}
}

// The older purchase paths carry the token too, and it stays out of debug
// output and refusals there as well.
func TestProductPurchaseTokenRedacted(t *testing.T) {
	const secret = "secret-token-value"
	f, srv := newFakePlay(t)
	f.on("POST "+purchasesRoute+"/products/coins/tokens/"+secret+":consume", 204, ``)
	res := run(t, srv, "purchases", "products", "consume", "--product-id", "coins", "--token", secret, "--confirm", "--debug")
	if res.code != ExitOK {
		t.Fatalf("exit %d: %s", res.code, res.stderr)
	}
	if !strings.Contains(res.stderr, "/tokens/REDACTED:consume") || strings.Contains(res.stderr, secret) {
		t.Errorf("debug output = %q", res.stderr)
	}

	_, srv = newFakePlay(t)
	res = runPolicy(t, srv, "read-only", "purchases", "subscriptions", "acknowledge", "--product-id", "premium", "--token", secret, "--confirm")
	if res.code != ExitPolicy || !strings.Contains(res.stderr, "/tokens/REDACTED:acknowledge") || strings.Contains(res.stderr, secret) {
		t.Errorf("policy refusal: exit %d, stderr %q", res.code, res.stderr)
	}
}
