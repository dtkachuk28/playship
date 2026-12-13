package cli

import (
	"path/filepath"
	"strings"
	"testing"
)

const (
	ordersRoute    = appPrefix + "/orders"
	purchasesRoute = appPrefix + "/purchases"
	orderJSON      = `{"orderId":"GPA.1111-1111-1111-11111","state":"PROCESSED","total":{"currencyCode":"USD","units":"4","nanos":990000000},` +
		`"createTime":"2026-11-30T10:00:00Z","lastEventTime":"2026-11-30T10:00:05Z","purchaseToken":"tok"}`
)

func TestOrdersGet(t *testing.T) {
	f, srv := newFakePlay(t)
	f.on("GET "+ordersRoute+"/GPA.1111-1111-1111-11111", 200, orderJSON)
	f.on("GET "+ordersRoute+":batchGet", 200, `{"orders":[`+orderJSON+`]}`)

	res := run(t, srv, "orders", "get", "--order-id", "GPA.1111-1111-1111-11111")
	if res.code != ExitOK || res.stdout != orderJSON+"\n" {
		t.Fatalf("exit %d, stdout %q, stderr %q", res.code, res.stdout, res.stderr)
	}
	res = run(t, srv, "orders", "get", "--order-id", "GPA.1111-1111-1111-11111", "-o", "table")
	want := "ORDER ID                  STATE      TOTAL     CREATED               LAST EVENT\n" +
		"GPA.1111-1111-1111-11111  PROCESSED  4.99 USD  2026-11-30T10:00:00Z  2026-11-30T10:00:05Z\n"
	if res.stdout != want {
		t.Errorf("table:\n%s\nwant:\n%s", res.stdout, want)
	}

	// Several IDs are read in one request.
	f.calls = nil
	res = run(t, srv, "orders", "get", "--order-id", "GPA.1111-1111-1111-11111,GPA.2222-2222-2222-22222")
	if res.code != ExitOK {
		t.Fatalf("exit %d: %s", res.code, res.stderr)
	}
	f.assertCalls("GET " + ordersRoute + ":batchGet?orderIds=GPA.1111-1111-1111-11111&orderIds=GPA.2222-2222-2222-22222")
}

func TestOrdersRefund(t *testing.T) {
	f, srv := newFakePlay(t)
	f.on("POST "+ordersRoute+"/GPA.1:refund", 204, ``)

	res := run(t, srv, "orders", "refund", "--order-id", "GPA.1", "--confirm")
	if res.code != ExitOK || !strings.Contains(res.stderr, "Refunded order GPA.1") {
		t.Fatalf("exit %d: %s", res.code, res.stderr)
	}
	res = run(t, srv, "orders", "refund", "--order-id", "GPA.1", "--revoke", "--confirm")
	if res.code != ExitOK {
		t.Fatalf("exit %d: %s", res.code, res.stderr)
	}
	f.assertCalls("POST "+ordersRoute+"/GPA.1:refund", "POST "+ordersRoute+"/GPA.1:refund?revoke=true")
}

func TestPurchasesGet(t *testing.T) {
	f, srv := newFakePlay(t)
	f.on("GET "+purchasesRoute+"/productsv2/tokens/tok.en-1", 200, `{"orderId":"GPA.1"}`)
	f.on("GET "+purchasesRoute+"/subscriptionsv2/tokens/tok.en-1", 200, `{"subscriptionState":"SUBSCRIPTION_STATE_ACTIVE"}`)

	if res := run(t, srv, "purchases", "products", "get", "--token", "tok.en-1"); res.code != ExitOK || res.stdout != `{"orderId":"GPA.1"}`+"\n" {
		t.Errorf("product: exit %d, stdout %q, stderr %q", res.code, res.stdout, res.stderr)
	}
	if res := run(t, srv, "purchases", "subscriptions", "get", "--token", "tok.en-1"); res.code != ExitOK || !strings.Contains(res.stdout, "SUBSCRIPTION_STATE_ACTIVE") {
		t.Errorf("subscription: exit %d, stdout %q, stderr %q", res.code, res.stdout, res.stderr)
	}
}

func TestPurchasesSubscriptionCancelAndRevoke(t *testing.T) {
	f, srv := newFakePlay(t)
	sub := purchasesRoute + "/subscriptionsv2/tokens/tok"
	f.on("POST "+sub+":cancel", 200, `{}`)
	f.on("POST "+sub+":revoke", 200, `{}`)

	res := run(t, srv, "purchases", "subscriptions", "cancel", "--token", "tok", "--type", "user_requested_stop_renewals", "--confirm")
	if res.code != ExitOK {
		t.Fatalf("cancel: exit %d: %s", res.code, res.stderr)
	}
	f.assertBody("POST "+sub+":cancel", `{"cancellationContext":{"cancellationType":"USER_REQUESTED_STOP_RENEWALS"}}`)

	// With --etag, Google Play acts only on the state that was read.
	res = run(t, srv, "purchases", "subscriptions", "cancel", "--token", "tok", "--type", "DEVELOPER_REQUESTED_STOP_PAYMENTS", "--etag", "e1", "--confirm")
	if res.code != ExitOK {
		t.Fatalf("cancel --etag: exit %d: %s", res.code, res.stderr)
	}
	f.assertBody("POST "+sub+":cancel", `{"cancellationContext":{"cancellationType":"DEVELOPER_REQUESTED_STOP_PAYMENTS","etag":"e1"}}`)

	for args, body := range map[string]string{
		"--refund full":                       `{"revocationContext":{"fullRefund":{}}}`,
		"--refund prorated":                   `{"revocationContext":{"proratedRefund":{}}}`,
		"--item-product-id premium":           `{"revocationContext":{"itemBasedRefund":{"productId":"premium"}}}`,
		"--refund full --etag e1":             `{"revocationContext":{"fullRefund":{},"etag":"e1"}}`,
		"--item-product-id premium --etag e1": `{"revocationContext":{"itemBasedRefund":{"productId":"premium"},"etag":"e1"}}`,
	} {
		res := run(t, srv, append([]string{"purchases", "subscriptions", "revoke", "--token", "tok", "--confirm"}, strings.Fields(args)...)...)
		if res.code != ExitOK {
			t.Fatalf("revoke %s: exit %d: %s", args, res.code, res.stderr)
		}
		f.assertBody("POST "+sub+":revoke", body)
	}
}

func TestPurchasesVoided(t *testing.T) {
	f, srv := newFakePlay(t)
	route := "GET " + purchasesRoute + "/voidedpurchases"
	page1 := `{"voidedPurchases":[{"orderId":"GPA.1","voidedTimeMillis":"1764500000000","purchaseTimeMillis":"1764400000000","voidedSource":1,"voidedReason":7}],"tokenPagination":{"nextPageToken":"p2"}}`
	f.on(route+"?type=1", 200, page1)
	f.on(route+"?token=p2&type=1", 200, `{"voidedPurchases":[{"orderId":"GPA.2","voidedTimeMillis":"1764600000000","purchaseTimeMillis":"1764300000000","voidedSource":0,"voidedReason":1}]}`)

	res := run(t, srv, "purchases", "voided", "--subscriptions", "--paginate", "-o", "table")
	if res.code != ExitOK {
		t.Fatalf("exit %d: %s", res.code, res.stderr)
	}
	want := "ORDER ID  VOIDED            BY         REASON      PURCHASED\n" +
		"GPA.1     2025-11-30 10:53  developer  chargeback  2025-11-29 07:06\n" +
		"GPA.2     2025-12-01 14:40  user       remorse     2025-11-28 03:20\n"
	if res.stdout != want {
		t.Errorf("table:\n%s\nwant:\n%s", res.stdout, want)
	}

	// Times are sent as milliseconds since 1970.
	f.calls = nil
	f.on(route, 200, `{}`)
	res = run(t, srv, "purchases", "voided", "--since", "2026-11-20T00:00:00Z", "--until", "2026-12-01T00:00:00Z", "--include-partial-refunds", "--max-results", "50")
	if res.code != ExitOK {
		t.Fatalf("exit %d: %s", res.code, res.stderr)
	}
	f.assertCalls(route + "?endTime=1796083200000&includeQuantityBasedPartialRefund=true&maxResults=50&startTime=1795132800000")
}

func TestOrdersAndPurchasesUsageErrorsMakeNoRequests(t *testing.T) {
	tests := map[string]struct {
		args []string
		want string
	}{
		"no order id":             {[]string{"orders", "get"}, "--order-id is required"},
		"refund without confirm":  {[]string{"orders", "refund", "--order-id", "GPA.1"}, "--confirm"},
		"refund without an order": {[]string{"orders", "refund", "--confirm"}, "--order-id is required"},
		"product without a token": {[]string{"purchases", "products", "get"}, "--token or --token-file is required"},
		"cancel without a type":   {[]string{"purchases", "subscriptions", "cancel", "--token", "tok", "--confirm"}, "--type must be"},
		"cancel with a bad type":  {[]string{"purchases", "subscriptions", "cancel", "--token", "tok", "--type", "now", "--confirm"}, "--type must be"},
		"cancel without confirm":  {[]string{"purchases", "subscriptions", "cancel", "--token", "tok", "--type", "USER_REQUESTED_STOP_RENEWALS"}, "--confirm"},
		"revoke without a refund": {[]string{"purchases", "subscriptions", "revoke", "--token", "tok", "--confirm"}, "--refund must be"},
		"revoke with both":        {[]string{"purchases", "subscriptions", "revoke", "--token", "tok", "--refund", "full", "--item-product-id", "p", "--confirm"}, "not both"},
		"revoke without confirm":  {[]string{"purchases", "subscriptions", "revoke", "--token", "tok", "--refund", "full"}, "--confirm"},
		"voided: bad time":        {[]string{"purchases", "voided", "--since", "last week"}, "RFC 3339"},
		"voided: paginate+token":  {[]string{"purchases", "voided", "--paginate", "--token", "p2"}, "--paginate"},
		"voided: zero results":    {[]string{"purchases", "voided", "--max-results", "0"}, "at least 1"},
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

// A token can come from a file or standard input instead of the command
// line, where other users' process lists and the shell history would see it.
func TestPurchaseTokenFile(t *testing.T) {
	f, srv := newFakePlay(t)
	f.on("GET "+purchasesRoute+"/productsv2/tokens/tok.en-1", 200, `{"orderId":"GPA.1"}`)
	f.on("POST "+purchasesRoute+"/subscriptionsv2/tokens/tok.en-1:cancel", 200, `{}`)

	file := writeFile(t, "token.txt", "tok.en-1\n")
	if res := run(t, srv, "purchases", "products", "get", "--token-file", file); res.code != ExitOK {
		t.Errorf("--token-file: exit %d, stderr %q", res.code, res.stderr)
	}
	res := runStreams(t, srv, testPkg, Streams{In: strings.NewReader("tok.en-1\n")},
		"purchases", "subscriptions", "cancel", "--token-file", "-", "--type", "USER_REQUESTED_STOP_RENEWALS", "--confirm")
	if res.code != ExitOK {
		t.Errorf("--token-file -: exit %d, stderr %q", res.code, res.stderr)
	}
	f.assertCalls("GET "+purchasesRoute+"/productsv2/tokens/tok.en-1", "POST "+purchasesRoute+"/subscriptionsv2/tokens/tok.en-1:cancel")

	for name, args := range map[string][]string{
		"both":       {"--token", "tok", "--token-file", file},
		"neither":    {},
		"empty file": {"--token-file", writeFile(t, "empty.txt", "\n")},
		"two lines":  {"--token-file", writeFile(t, "two.txt", "a\nb\n")},
		"missing":    {"--token-file", filepath.Join(t.TempDir(), "nope.txt")},
	} {
		f, srv := newFakePlay(t)
		res := run(t, srv, append([]string{"purchases", "subscriptions", "get"}, args...)...)
		if res.code != ExitUsage || len(f.calls) != 0 {
			t.Errorf("%s: exit %d, calls %v, stderr %q", name, res.code, f.calls, res.stderr)
		}
	}
}

// Debug output and errors name the request without its purchase token.
func TestPurchaseTokenRedacted(t *testing.T) {
	const secret = "secret-token-value"
	f, srv := newFakePlay(t)
	f.on("GET "+purchasesRoute+"/subscriptionsv2/tokens/"+secret, 200, `{}`)
	res := run(t, srv, "purchases", "subscriptions", "get", "--token", secret, "--debug")
	if res.code != ExitOK {
		t.Fatalf("exit %d: %s", res.code, res.stderr)
	}
	if !strings.Contains(res.stderr, "/tokens/REDACTED") || strings.Contains(res.stderr, secret) {
		t.Errorf("debug output = %q", res.stderr)
	}

	_, srv = newFakePlay(t)
	res = runPolicy(t, srv, "read-only", "api", "POST", "applications/{package}/purchases/subscriptionsv2/tokens/"+secret+":revoke", "--body", "{}", "--confirm")
	if res.code == ExitOK || !strings.Contains(res.stderr, "/tokens/REDACTED:revoke") || strings.Contains(res.stderr, secret) {
		t.Errorf("policy refusal: exit %d, stderr %q", res.code, res.stderr)
	}
}
