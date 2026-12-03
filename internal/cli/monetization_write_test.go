package cli

import (
	"net/http/httptest"
	"strings"
	"testing"
)

const (
	subsRoute    = appPrefix + "/subscriptions"
	convertRoute = "POST " + appPrefix + "/pricing:convertRegionPrices"
	convertJSON  = `{"convertedRegionPrices":{"US":{"regionCode":"US","price":{"currencyCode":"USD","units":"4","nanos":990000000},"taxAmount":{"currencyCode":"USD"}},` +
		`"AT":{"regionCode":"AT","price":{"currencyCode":"EUR","units":"5","nanos":490000000},"taxAmount":{"currencyCode":"EUR","nanos":915000000}}},` +
		`"convertedOtherRegionsPrice":{"usdPrice":{"currencyCode":"USD","units":"4","nanos":990000000}},"regionVersion":{"version":"2026/01"}}`
	subscriptionJSON = `{"packageName":"com.example.app","productId":"premium","listings":[{"languageCode":"en-US","title":"Premium"}],` +
		`"basePlans":[{"basePlanId":"monthly","state":"DRAFT","regionalConfigs":[{"regionCode":"US","price":{"currencyCode":"USD","units":"4","nanos":990000000}}]}]}`
)

// productServer answers the regions version lookup.
func productServer(t *testing.T) (*fakePlay, *httptest.Server) {
	t.Helper()
	f, srv := newFakePlay(t)
	f.on(convertRoute, 200, convertJSON)
	return f, srv
}

func TestPricingConvert(t *testing.T) {
	f, srv := newFakePlay(t)
	f.on(convertRoute, 200, convertJSON)

	res := run(t, srv, "pricing", "convert", "--price", "4.99", "--currency", "usd")
	if res.code != ExitOK || res.stdout != convertJSON+"\n" {
		t.Fatalf("exit %d, stdout %q, stderr %q", res.code, res.stdout, res.stderr)
	}
	f.assertBody(convertRoute, `{"price":{"currencyCode":"USD","units":"4","nanos":990000000}}`)

	res = run(t, srv, "pricing", "convert", "--price", "4.99", "--currency", "USD", "--tax-category", "eBooks", "-o", "table")
	if want := "REGION  PRICE     TAX\nAT      5.49 EUR  0.915 EUR\nUS      4.99 USD  0 USD\n"; res.stdout != want {
		t.Errorf("table:\n%s\nwant:\n%s", res.stdout, want)
	}
	f.assertBody(convertRoute, `{"price":{"currencyCode":"USD","units":"4","nanos":990000000},"productTaxCategoryCode":"eBooks"}`)

	// It calculates and changes nothing, so the read-only policy allows it.
	if res := runPolicy(t, srv, "read-only", "pricing", "convert", "--price", "1", "--currency", "EUR"); res.code != ExitOK {
		t.Errorf("read-only: exit %d: %s", res.code, res.stderr)
	}
	for _, args := range [][]string{
		{"pricing", "convert", "--currency", "USD"},
		{"pricing", "convert", "--price", "4,99", "--currency", "USD"},
		{"pricing", "convert", "--price", "4.99", "--currency", "dollars"},
	} {
		if res := run(t, srv, args...); res.code != ExitUsage {
			t.Errorf("%v: exit %d", args, res.code)
		}
	}
}

// Google requires the regions version with every product write, and it
// changes over time. When it is not given, it is looked up.
func TestSubscriptionCreateLooksUpTheRegionsVersion(t *testing.T) {
	f, srv := productServer(t)
	f.on("POST "+subsRoute, 200, subscriptionJSON)
	file := writeFile(t, "premium.json", subscriptionJSON)

	res := run(t, srv, "subscriptions", "create", "--file", file, "--confirm")
	if res.code != ExitOK || res.stdout != subscriptionJSON+"\n" {
		t.Fatalf("exit %d, stdout %q, stderr %q", res.code, res.stdout, res.stderr)
	}
	f.assertCalls(convertRoute, "POST "+subsRoute+"?productId=premium&regionsVersion.version=2026%2F01")
	f.assertBody("POST "+subsRoute, subscriptionJSON)
	if !strings.Contains(res.stderr, "Using regions version 2026/01") {
		t.Errorf("stderr = %q", res.stderr)
	}

	// Given explicitly, nothing is looked up.
	f.calls = nil
	res = run(t, srv, "subscriptions", "create", "--file", file, "--regions-version", "2022/02", "--confirm")
	if res.code != ExitOK {
		t.Fatalf("exit %d: %s", res.code, res.stderr)
	}
	f.assertCalls("POST " + subsRoute + "?productId=premium&regionsVersion.version=2022%2F02")
}

func TestSubscriptionUpdate(t *testing.T) {
	f, srv := productServer(t)
	f.on("PATCH "+subsRoute+"/premium", 200, subscriptionJSON)
	file := writeFile(t, "premium.json", subscriptionJSON)

	// The mask is the fields in the file, without identifiers.
	res := run(t, srv, "subscriptions", "update", "--file", file, "--confirm")
	if res.code != ExitOK {
		t.Fatalf("exit %d: %s", res.code, res.stderr)
	}
	f.assertCalls(convertRoute, "PATCH "+subsRoute+"/premium?regionsVersion.version=2026%2F01&updateMask=basePlans%2Clistings")
	f.assertBody("PATCH "+subsRoute+"/premium", subscriptionJSON)

	// A file without IDs gets them from the flags; the mask can be chosen.
	f.calls = nil
	listings := writeFile(t, "listings.json", `{"listings":[{"languageCode":"en-US","title":"Premium"}],"basePlans":[]}`)
	res = run(t, srv, "subscriptions", "update", "--product-id", "premium", "--file", listings,
		"--update-mask", "listings", "--allow-missing", "--regions-version", "2026/01", "--confirm")
	if res.code != ExitOK {
		t.Fatalf("exit %d: %s", res.code, res.stderr)
	}
	f.assertCalls("PATCH " + subsRoute + "/premium?allowMissing=true&regionsVersion.version=2026%2F01&updateMask=listings")
	f.assertBody("PATCH "+subsRoute+"/premium", `{"packageName":"com.example.app","productId":"premium","listings":[{"languageCode":"en-US","title":"Premium"}],"basePlans":[]}`)
}

func TestSubscriptionFileFromStandardInput(t *testing.T) {
	f, srv := productServer(t)
	f.on("PATCH "+subsRoute+"/premium", 200, `{}`)
	setTestEnv(t, srv, testPkg)
	var out, errOut strings.Builder
	code := Run(t.Context(), "test", Streams{In: strings.NewReader(`{"productId":"premium","listings":[]}`), Out: &out, Err: &errOut},
		[]string{"subscriptions", "update", "--file", "-", "--regions-version", "2026/01", "--confirm"})
	if code != ExitOK {
		t.Fatalf("exit %d: %s", code, errOut.String())
	}
	f.assertCalls("PATCH " + subsRoute + "/premium?regionsVersion.version=2026%2F01&updateMask=listings")
}

func TestSubscriptionStateCommands(t *testing.T) {
	f, srv := newFakePlay(t)
	plan := subsRoute + "/premium/basePlans/monthly"
	offer := plan + "/offers/trial"
	for _, route := range []string{"POST " + plan + ":activate", "POST " + plan + ":deactivate", "POST " + offer + ":activate", "POST " + offer + ":deactivate"} {
		f.on(route, 200, `{"productId":"premium"}`)
	}
	for _, route := range []string{"DELETE " + plan, "DELETE " + offer, "DELETE " + subsRoute + "/premium"} {
		f.on(route, 204, ``)
	}
	f.on("GET "+offer, 200, `{"offerId":"trial"}`)

	planIDs := []string{"--product-id", "premium", "--base-plan-id", "monthly", "--confirm"}
	offerIDs := append([]string{"--offer-id", "trial"}, planIDs...)
	steps := []struct {
		args  []string
		route string
		body  string
	}{
		{append([]string{"subscriptions", "base-plans", "activate"}, planIDs...), "POST " + plan + ":activate", `{"packageName":"com.example.app","productId":"premium","basePlanId":"monthly"}`},
		{append([]string{"subscriptions", "base-plans", "deactivate"}, planIDs...), "POST " + plan + ":deactivate", `{"packageName":"com.example.app","productId":"premium","basePlanId":"monthly"}`},
		{append([]string{"subscriptions", "offers", "activate"}, offerIDs...), "POST " + offer + ":activate", `{"packageName":"com.example.app","productId":"premium","basePlanId":"monthly","offerId":"trial"}`},
		{append([]string{"subscriptions", "offers", "deactivate"}, offerIDs...), "POST " + offer + ":deactivate", `{"packageName":"com.example.app","productId":"premium","basePlanId":"monthly","offerId":"trial"}`},
		{append([]string{"subscriptions", "offers", "delete"}, offerIDs...), "DELETE " + offer, ""},
		{append([]string{"subscriptions", "base-plans", "delete"}, planIDs...), "DELETE " + plan, ""},
		{[]string{"subscriptions", "delete", "--product-id", "premium", "--confirm"}, "DELETE " + subsRoute + "/premium", ""},
		{[]string{"subscriptions", "offers", "get", "--product-id", "premium", "--base-plan-id", "monthly", "--offer-id", "trial"}, "GET " + offer, ""},
	}
	var want []string
	for _, step := range steps {
		res := run(t, srv, step.args...)
		if res.code != ExitOK {
			t.Fatalf("%v: exit %d: %s", step.args[:3], res.code, res.stderr)
		}
		if step.body != "" {
			f.assertBody(step.route, step.body)
		}
		want = append(want, step.route)
	}
	f.assertCalls(want...)
}

// `subscriptions offers` still lists, as it did before it had commands
// below it, and a mistyped command below it is an error, not a listing.
func TestSubscriptionOffersStillLists(t *testing.T) {
	f, srv := newFakePlay(t)
	f.on("GET "+subsRoute+"/-/basePlans/-/offers", 200, `{"subscriptionOffers":[]}`)
	if res := run(t, srv, "subscriptions", "offers"); res.code != ExitOK {
		t.Fatalf("exit %d: %s", res.code, res.stderr)
	}
	f.assertCalls("GET " + subsRoute + "/-/basePlans/-/offers")
	f.calls = nil
	if res := run(t, srv, "subscriptions", "offers", "creat"); res.code != ExitUsage {
		t.Errorf("exit %d, stderr %q", res.code, res.stderr)
	}
	f.assertCalls()
}

func TestOfferCreateAndUpdate(t *testing.T) {
	f, srv := productServer(t)
	offers := subsRoute + "/premium/basePlans/monthly/offers"
	f.on("POST "+offers, 200, `{"offerId":"trial"}`)
	f.on("PATCH "+offers+"/trial", 200, `{"offerId":"trial"}`)
	offerJSON := `{"productId":"premium","basePlanId":"monthly","offerId":"trial","state":"DRAFT","phases":[{"recurrenceCount":1,"duration":"P1W"}],"regionalConfigs":[{"regionCode":"US"}]}`
	file := writeFile(t, "trial.json", offerJSON)

	res := run(t, srv, "subscriptions", "offers", "create", "--file", file, "--confirm")
	if res.code != ExitOK {
		t.Fatalf("create: exit %d: %s", res.code, res.stderr)
	}
	res = run(t, srv, "subscriptions", "offers", "update", "--file", file, "--regions-version", "2026/01", "--confirm")
	if res.code != ExitOK {
		t.Fatalf("update: exit %d: %s", res.code, res.stderr)
	}
	f.assertCalls(convertRoute, "POST "+offers+"?offerId=trial&regionsVersion.version=2026%2F01",
		"PATCH "+offers+"/trial?regionsVersion.version=2026%2F01&updateMask=phases%2CregionalConfigs")
}

func TestOneTimeProductWrites(t *testing.T) {
	f, srv := productServer(t)
	// The discovery document spells the patch path in lower case.
	patch := "PATCH " + appPrefix + "/onetimeproducts/coins"
	f.on(patch, 200, `{"productId":"coins"}`)
	f.on("DELETE "+appPrefix+"/oneTimeProducts/coins", 204, ``)
	file := writeFile(t, "coins.json", `{"productId":"coins","listings":[{"languageCode":"en-US","title":"Coins"}],"purchaseOptions":[],"regionsVersion":{"version":"2025/03"}}`)

	if res := run(t, srv, "products", "create", "--file", file, "--confirm"); res.code != ExitOK {
		t.Fatalf("create: exit %d: %s", res.code, res.stderr)
	}
	if res := run(t, srv, "products", "update", "--file", file, "--regions-version", "2026/01", "--confirm"); res.code != ExitOK {
		t.Fatalf("update: exit %d: %s", res.code, res.stderr)
	}
	if res := run(t, srv, "products", "delete", "--product-id", "coins", "--confirm"); res.code != ExitOK {
		t.Fatalf("delete: exit %d: %s", res.code, res.stderr)
	}
	f.assertCalls(convertRoute,
		patch+"?allowMissing=true&regionsVersion.version=2026%2F01&updateMask=listings%2CpurchaseOptions",
		patch+"?regionsVersion.version=2026%2F01&updateMask=listings%2CpurchaseOptions",
		"DELETE "+appPrefix+"/oneTimeProducts/coins")
}

func TestProductWriteUsageErrorsMakeNoRequests(t *testing.T) {
	good := writeFile(t, "premium.json", subscriptionJSON)
	other := writeFile(t, "other.json", `{"packageName":"com.other.app","productId":"premium","listings":[]}`)
	noID := writeFile(t, "noid.json", `{"listings":[]}`)
	onlyIDs := writeFile(t, "ids.json", `{"productId":"premium"}`)
	notJSON := writeFile(t, "bad.json", `{"listings":`)
	tests := map[string]struct {
		args []string
		want string
	}{
		"create without confirm":    {[]string{"subscriptions", "create", "--file", good}, "--confirm"},
		"update without confirm":    {[]string{"subscriptions", "update", "--file", good}, "--confirm"},
		"delete without confirm":    {[]string{"subscriptions", "delete", "--product-id", "premium"}, "--confirm"},
		"activate without confirm":  {[]string{"subscriptions", "base-plans", "activate", "--product-id", "premium", "--base-plan-id", "monthly"}, "--confirm"},
		"offer without confirm":     {[]string{"subscriptions", "offers", "delete", "--product-id", "premium", "--base-plan-id", "monthly", "--offer-id", "trial"}, "--confirm"},
		"product without confirm":   {[]string{"products", "create", "--file", good}, "--confirm"},
		"no file":                   {[]string{"subscriptions", "create", "--confirm"}, "--file is required"},
		"missing file":              {[]string{"subscriptions", "create", "--file", "nope.json", "--confirm"}, "cannot read --file"},
		"file is not JSON":          {[]string{"subscriptions", "create", "--file", notJSON, "--confirm"}, "not a JSON object"},
		"file for another package":  {[]string{"subscriptions", "create", "--file", other, "--confirm"}, "com.other.app"},
		"no product ID anywhere":    {[]string{"subscriptions", "create", "--file", noID, "--confirm"}, "--product-id is required"},
		"flag disagrees with file":  {[]string{"subscriptions", "update", "--product-id", "basic", "--file", good, "--confirm"}, "the file's productId is premium"},
		"nothing to update":         {[]string{"subscriptions", "update", "--file", onlyIDs, "--regions-version", "2026/01", "--confirm"}, "no field to update"},
		"base plan without plan ID": {[]string{"subscriptions", "base-plans", "activate", "--product-id", "premium", "--confirm"}, "--base-plan-id is required"},
		"offer without offer ID":    {[]string{"subscriptions", "offers", "activate", "--product-id", "premium", "--base-plan-id", "monthly", "--confirm"}, "--offer-id is required"},
		"offer file without plan":   {[]string{"subscriptions", "offers", "create", "--file", good, "--confirm"}, "--base-plan-id is required"},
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
