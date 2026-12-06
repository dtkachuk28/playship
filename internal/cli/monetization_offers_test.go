package cli

import (
	"strings"
	"testing"
)

const otpPrefix = appPrefix + "/oneTimeProducts"

func TestPurchaseOptionStates(t *testing.T) {
	route := "POST " + otpPrefix + "/coins/purchaseOptions:batchUpdateStates"
	for verb, field := range map[string]string{"activate": "activatePurchaseOptionRequest", "deactivate": "deactivatePurchaseOptionRequest"} {
		t.Run(verb, func(t *testing.T) {
			f, srv := newFakePlay(t)
			f.on(route, 200, `{"oneTimeProducts":[]}`)
			res := run(t, srv, "products", "purchase-options", verb, "--product-id", "coins", "--purchase-option-id", "buy", "--confirm")
			if res.code != ExitOK {
				t.Fatalf("exit %d: %s", res.code, res.stderr)
			}
			f.assertCalls(route)
			f.assertBody(route, `{"requests":[{"`+field+`":{"packageName":"`+testPkg+`","productId":"coins","purchaseOptionId":"buy"}}]}`)
		})
	}
}

func TestPurchaseOptionDelete(t *testing.T) {
	f, srv := newFakePlay(t)
	route := "POST " + otpPrefix + "/coins/purchaseOptions:batchDelete"
	f.on(route, 200, `{}`)
	res := run(t, srv, "products", "purchase-options", "delete", "--product-id", "coins", "--purchase-option-id", "rent", "--force", "--confirm")
	if res.code != ExitOK {
		t.Fatalf("exit %d: %s", res.code, res.stderr)
	}
	f.assertBody(route, `{"requests":[{"force":true,"packageName":"`+testPkg+`","productId":"coins","purchaseOptionId":"rent"}]}`)

	res = run(t, srv, "products", "purchase-options", "delete", "--product-id", "coins", "--purchase-option-id", "rent", "--confirm")
	if res.code != ExitOK {
		t.Fatalf("exit %d: %s", res.code, res.stderr)
	}
	f.assertBody(route, `{"requests":[{"packageName":"`+testPkg+`","productId":"coins","purchaseOptionId":"rent"}]}`)
}

func TestProductOffersList(t *testing.T) {
	f, srv := newFakePlay(t)
	list := `{"oneTimeProductOffers":[{"productId":"coins","purchaseOptionId":"buy","offerId":"launch","state":"ACTIVE","discountedOffer":{}},{"productId":"album","purchaseOptionId":"buy","offerId":"pre","state":"DRAFT","preOrderOffer":{}}]}`
	f.on("GET "+otpPrefix+"/-/purchaseOptions/-/offers", 200, list)
	f.on("GET "+otpPrefix+"/coins/purchaseOptions/buy/offers", 200, list)

	res := run(t, srv, "products", "offers", "list", "-o", "table")
	if res.code != ExitOK {
		t.Fatalf("exit %d: %s", res.code, res.stderr)
	}
	for _, want := range []string{"launch", "discounted", "active", "pre-order", "draft"} {
		if !strings.Contains(res.stdout, want) {
			t.Errorf("table lacks %q:\n%s", want, res.stdout)
		}
	}
	res = run(t, srv, "products", "offers", "list", "--product-id", "coins", "--purchase-option-id", "buy", "--page-size", "5")
	if res.code != ExitOK {
		t.Fatalf("exit %d: %s", res.code, res.stderr)
	}
	f.assertCalls(
		"GET "+otpPrefix+"/-/purchaseOptions/-/offers",
		"GET "+otpPrefix+"/coins/purchaseOptions/buy/offers?pageSize=5",
	)

	res = run(t, srv, "products", "offers", "list", "--purchase-option-id", "buy")
	if res.code != ExitUsage || !strings.Contains(res.stderr, "needs --product-id") {
		t.Errorf("exit %d, stderr %q", res.code, res.stderr)
	}
}

func TestProductOffersGet(t *testing.T) {
	f, srv := newFakePlay(t)
	route := "POST " + otpPrefix + "/coins/purchaseOptions/buy/offers:batchGet"
	f.on(route, 200, `{"oneTimeProductOffers":[{"offerId":"launch","state":"ACTIVE"}]}`)

	// Reading is allowed under the read-only policy, although it is a POST.
	res := runPolicy(t, srv, "read-only", "products", "offers", "get", "--product-id", "coins", "--purchase-option-id", "buy", "--offer-id", "launch")
	if res.code != ExitOK {
		t.Fatalf("exit %d: %s", res.code, res.stderr)
	}
	if strings.TrimSpace(res.stdout) != `{"offerId":"launch","state":"ACTIVE"}` {
		t.Errorf("stdout = %s", res.stdout)
	}
	f.assertBody(route, `{"requests":[{"offerId":"launch","packageName":"`+testPkg+`","productId":"coins","purchaseOptionId":"buy"}]}`)
}

func TestProductOffersWrite(t *testing.T) {
	f, srv := newFakePlay(t)
	route := "POST " + otpPrefix + "/coins/purchaseOptions/buy/offers:batchUpdate"
	f.on(route, 200, `{"oneTimeProductOffers":[{"offerId":"launch"}]}`)
	file := writeFile(t, "launch.json", `{"productId":"coins","purchaseOptionId":"buy","offerId":"launch","state":"ACTIVE","discountedOffer":{"redemptionLimit":"100"},"regionalPricingAndAvailabilityConfigs":[]}`)

	res := run(t, srv, "products", "offers", "create", "--file", file, "--regions-version", "2026/01", "--confirm")
	if res.code != ExitOK {
		t.Fatalf("exit %d: %s", res.code, res.stderr)
	}
	f.assertCalls(route)
	f.assertBody(route, `{"requests":[{"allowMissing":true,"oneTimeProductOffer":{"discountedOffer":{"redemptionLimit":"100"},"offerId":"launch","packageName":"`+testPkg+`","productId":"coins","purchaseOptionId":"buy","regionalPricingAndAvailabilityConfigs":[],"state":"ACTIVE"},"regionsVersion":{"version":"2026/01"},"updateMask":"discountedOffer,regionalPricingAndAvailabilityConfigs"}]}`)

	// update leaves out allowMissing, and flags name an offer the file
	// does not.
	file = writeFile(t, "partial.json", `{"discountedOffer":{}}`)
	res = run(t, srv, "products", "offers", "update", "--file", file, "--product-id", "coins", "--purchase-option-id", "buy", "--offer-id", "launch", "--update-mask", "discountedOffer", "--regions-version", "2026/01", "--confirm")
	if res.code != ExitOK {
		t.Fatalf("exit %d: %s", res.code, res.stderr)
	}
	f.assertBody(route, `{"requests":[{"oneTimeProductOffer":{"discountedOffer":{},"offerId":"launch","packageName":"`+testPkg+`","productId":"coins","purchaseOptionId":"buy"},"regionsVersion":{"version":"2026/01"},"updateMask":"discountedOffer"}]}`)

	res = run(t, srv, "products", "offers", "update", "--file", file, "--product-id", "coins", "--purchase-option-id", "buy", "--regions-version", "2026/01", "--confirm")
	if res.code != ExitUsage || !strings.Contains(res.stderr, "--offer-id is required") {
		t.Errorf("exit %d, stderr %q", res.code, res.stderr)
	}
}

func TestProductOfferStates(t *testing.T) {
	for _, verb := range []string{"activate", "deactivate", "cancel"} {
		t.Run(verb, func(t *testing.T) {
			f, srv := newFakePlay(t)
			route := "POST " + otpPrefix + "/coins/purchaseOptions/buy/offers/launch:" + verb
			f.on(route, 200, `{"offerId":"launch"}`)
			res := run(t, srv, "products", "offers", verb, "--product-id", "coins", "--purchase-option-id", "buy", "--offer-id", "launch", "--confirm")
			if res.code != ExitOK {
				t.Fatalf("exit %d: %s", res.code, res.stderr)
			}
			f.assertCalls(route)
			f.assertBody(route, `{"offerId":"launch","packageName":"`+testPkg+`","productId":"coins","purchaseOptionId":"buy"}`)
		})
	}

	f, srv := newFakePlay(t)
	route := "POST " + otpPrefix + "/coins/purchaseOptions/buy/offers:batchDelete"
	f.on(route, 200, ``)
	res := run(t, srv, "products", "offers", "delete", "--product-id", "coins", "--purchase-option-id", "buy", "--offer-id", "launch", "--confirm")
	if res.code != ExitOK {
		t.Fatalf("exit %d: %s", res.code, res.stderr)
	}
	f.assertBody(route, `{"requests":[{"offerId":"launch","packageName":"`+testPkg+`","productId":"coins","purchaseOptionId":"buy"}]}`)
}

func TestMigratePrices(t *testing.T) {
	f, srv := newFakePlay(t)
	route := "POST " + appPrefix + "/subscriptions/premium/basePlans/monthly:migratePrices"
	f.on(route, 200, `{}`)
	res := run(t, srv, "subscriptions", "base-plans", "migrate-prices", "--product-id", "premium", "--base-plan-id", "monthly",
		"--region", "us", "--region", "CA,US", "--before", "2026-12-01T00:00:00Z", "--increase-type", "opt-in", "--regions-version", "2026/01", "--confirm")
	if res.code != ExitOK {
		t.Fatalf("exit %d: %s", res.code, res.stderr)
	}
	f.assertCalls(route)
	f.assertBody(route, `{"basePlanId":"monthly","packageName":"`+testPkg+`","productId":"premium","regionalPriceMigrations":[`+
		`{"oldestAllowedPriceVersionTime":"2026-12-01T00:00:00Z","priceIncreaseType":"PRICE_INCREASE_TYPE_OPT_IN","regionCode":"US"},`+
		`{"oldestAllowedPriceVersionTime":"2026-12-01T00:00:00Z","priceIncreaseType":"PRICE_INCREASE_TYPE_OPT_IN","regionCode":"CA"}],`+
		`"regionsVersion":{"version":"2026/01"}}`)
}

func TestOfferAndMigrationUsageErrorsMakeNoRequests(t *testing.T) {
	migrate := []string{"subscriptions", "base-plans", "migrate-prices", "--product-id", "premium", "--base-plan-id", "monthly"}
	tests := map[string]struct {
		args []string
		want string
	}{
		"no confirm":         {[]string{"products", "purchase-options", "activate", "--product-id", "coins", "--purchase-option-id", "buy"}, "pass --confirm"},
		"no option":          {[]string{"products", "purchase-options", "delete", "--product-id", "coins", "--confirm"}, "--purchase-option-id is required"},
		"get without offer":  {[]string{"products", "offers", "get", "--product-id", "coins", "--purchase-option-id", "buy"}, "--offer-id is required"},
		"migrate no region":  {append(migrate, "--before", "2026-12-01T00:00:00Z", "--confirm"), "--region is required"},
		"migrate bad region": {append(migrate, "--region", "USA", "--before", "2026-12-01T00:00:00Z", "--confirm"), "two-letter"},
		"migrate no before":  {append(migrate, "--region", "US", "--confirm"), "--before is required"},
		"migrate bad time":   {append(migrate, "--region", "US", "--before", "2026-12-01", "--confirm"), "is not a time"},
		"migrate bad type":   {append(migrate, "--region", "US", "--before", "2026-12-01T00:00:00Z", "--increase-type", "maybe", "--confirm"), "opt-in or opt-out"},
		"migrate no confirm": {append(migrate, "--region", "US", "--before", "2026-12-01T00:00:00Z"), "pass --confirm"},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			f, srv := newFakePlay(t)
			res := run(t, srv, tc.args...)
			if res.code != ExitUsage || !strings.Contains(res.stderr, tc.want) {
				t.Errorf("exit %d, stderr %q, want %q", res.code, res.stderr, tc.want)
			}
			f.assertCalls()
		})
	}
}
