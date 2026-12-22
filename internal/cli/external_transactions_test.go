package cli

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const (
	externalPath   = appPrefix + "/externalTransactions"
	reportedJSON   = `{"externalTransactionId":"order-1","transactionState":"TRANSACTION_REPORTED","originalPreTaxAmount":{"priceMicros":"4990000","currency":"USD"},"originalTaxAmount":{"priceMicros":"450000","currency":"USD"},"currentPreTaxAmount":{"priceMicros":"3490000","currency":"USD"},"transactionTime":"2026-12-20T15:04:05Z","recurringTransaction":{"externalSubscription":{"subscriptionType":"RECURRING"}}}`
	paymentFields  = `"originalPreTaxAmount":{"priceMicros":"4990000","currency":"USD"},"originalTaxAmount":{"priceMicros":"450000","currency":"USD"},"transactionTime":"2026-12-20T15:04:05Z"`
	oneTimePayment = `{` + paymentFields + `,"userTaxAddress":{"regionCode":"US"},"oneTimeTransaction":{"externalTransactionToken":"tok/+="}}`
)

// payment returns the flags for a payment; later flags override earlier ones.
func payment(extra ...string) []string {
	return append([]string{"external-transactions", "create", "--transaction-id", "order-1", "--pre-tax-amount", "4.99", "--tax-amount", "0.45",
		"--currency", "usd", "--region", "us", "--transaction-time", "2026-12-20T16:04:05+01:00"}, extra...)
}

func reportedAt(t time.Time) Streams { return Streams{Now: func() time.Time { return t }} }

func TestExternalTransactionCreate(t *testing.T) {
	token := writeFile(t, "token.txt", "tok/+=\n")
	for _, tt := range []struct {
		name string
		args []string
		want string
	}{
		{"one-time", payment("--token-file", token), oneTimePayment},
		{"first payment of a subscription", payment("--token", "tok", "--subscription", "recurring"),
			`{` + paymentFields + `,"userTaxAddress":{"regionCode":"US"},"recurringTransaction":{"externalTransactionToken":"tok","externalSubscription":{"subscriptionType":"RECURRING"}}}`},
		{"later payment", payment("--initial-transaction-id", "sub-1", "--subscription", "PREPAID"),
			`{` + paymentFields + `,"userTaxAddress":{"regionCode":"US"},"recurringTransaction":{"initialExternalTransactionId":"sub-1","externalSubscription":{"subscriptionType":"PREPAID"}}}`},
		{"free trial in India", payment("--token", "tok", "--subscription", "recurring", "--pre-tax-amount", "0", "--tax-amount", "0.00", "--currency", "INR", "--region", "IN", "--administrative-area", "Kerala"),
			`{"originalPreTaxAmount":{"priceMicros":"0","currency":"INR"},"originalTaxAmount":{"priceMicros":"0","currency":"INR"},"transactionTime":"2026-12-20T15:04:05Z","userTaxAddress":{"regionCode":"IN","administrativeArea":"KERALA"},"recurringTransaction":{"externalTransactionToken":"tok","externalSubscription":{"subscriptionType":"RECURRING"}}}`},
		{"file", []string{"external-transactions", "create", "--transaction-id", "order-1", "--file", writeFile(t, "payment.json", oneTimePayment)}, oneTimePayment},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f, srv := newFakePlay(t)
			f.on("POST "+externalPath, 200, reportedJSON)
			res := runStreams(t, srv, testPkg, reportedAt(time.Date(2026, 12, 20, 18, 0, 0, 0, time.UTC)), append(tt.args, "--confirm", "--debug")...)
			if res.code != ExitOK || strings.Contains(res.stderr, "24 hours") || strings.Contains(res.stderr, "It is a test") {
				t.Fatalf("exit = %d, stderr = %s", res.code, res.stderr)
			}
			if strings.Contains(res.stderr+res.stdout, "tok") {
				t.Errorf("the token was printed: %s", res.stderr)
			}
			if strings.TrimSpace(res.stdout) != reportedJSON {
				t.Errorf("stdout = %s", res.stdout)
			}
			f.assertCalls("POST " + externalPath + "?externalTransactionId=order-1")
			f.assertBody("POST "+externalPath, tt.want)
		})
	}
}

func TestExternalTransactionCreateNotes(t *testing.T) {
	f, srv := newFakePlay(t)
	f.on("POST "+externalPath, 200, `{"externalTransactionId":"order-1","testPurchase":{}}`)
	res := runStreams(t, srv, testPkg, reportedAt(time.Date(2026, 12, 21, 15, 4, 6, 0, time.UTC)), payment("--token", "tok", "--confirm")...)
	for _, want := range []string{"within 24 hours", "Reported 4.99 USD plus 0.45 USD tax as order-1. It is a test"} {
		if res.code != ExitOK || !strings.Contains(res.stderr, want) {
			t.Errorf("exit = %d, stderr %q lacks %q", res.code, res.stderr, want)
		}
	}
}

func TestExternalTransactionRefund(t *testing.T) {
	refund := []string{"external-transactions", "refund", "--transaction-id", "order-1", "--refund-time", "2026-12-21T09:30:00Z", "--confirm"}
	for _, tt := range []struct {
		args []string
		want string
		note string
	}{
		{[]string{"--full"}, `{"fullRefund":{},"refundTime":"2026-12-21T09:30:00Z"}`, "Reported a refund of all that is left of order-1."},
		{[]string{"--pre-tax-amount", "1.5", "--currency", "USD", "--refund-id", "r1"},
			`{"partialRefund":{"refundId":"r1","refundPreTaxAmount":{"priceMicros":"1500000","currency":"USD"}},"refundTime":"2026-12-21T09:30:00Z"}`, "Reported a refund of 1.50 USD of order-1."},
	} {
		f, srv := newFakePlay(t)
		route := "POST " + externalPath + "/order-1:refund"
		f.on(route, 200, reportedJSON)
		res := run(t, srv, append(refund, tt.args...)...)
		if res.code != ExitOK || !strings.Contains(res.stderr, tt.note) {
			t.Errorf("%v: exit = %d, stderr = %s", tt.args, res.code, res.stderr)
		}
		f.assertCalls(route)
		f.assertBody(route, tt.want)
	}
}

func TestExternalTransactionGet(t *testing.T) {
	f, srv := newFakePlay(t)
	f.on("GET "+externalPath+"/order-1", 200, reportedJSON)
	res := run(t, srv, "external-transactions", "get", "--transaction-id", "order-1", "-o", "table")
	for _, want := range []string{"TRANSACTION_REPORTED", "subscription recurring", "4.99 USD", "0.45 USD", "3.49 USD"} {
		if res.code != ExitOK || !strings.Contains(res.stdout, want) {
			t.Errorf("exit = %d, stdout lacks %q: %s", res.code, want, res.stdout)
		}
	}
	f.assertCalls("GET " + externalPath + "/order-1")
}

func TestExternalTransactionUsageErrors(t *testing.T) {
	file := func(content string) []string {
		return []string{"external-transactions", "create", "--transaction-id", "order-1", "--file", writeFile(t, "p.json", content)}
	}
	refund := func(args ...string) []string {
		return append([]string{"external-transactions", "refund", "--transaction-id", "order-1", "--refund-time", "2026-12-21T09:30:00Z"}, args...)
	}
	for name, tt := range map[string]struct {
		args []string
		want string
	}{
		"no ID":                    {[]string{"external-transactions", "get"}, "--transaction-id is required"},
		"ID with a slash":          {[]string{"external-transactions", "get", "--transaction-id", "a/b"}, "1 to 63"},
		"ID too long":              {payment("--token", "tok", "--transaction-id", strings.Repeat("a", 64)), "1 to 63"},
		"no token":                 {payment(), "--token or --token-file is required"},
		"negative amount":          {payment("--token", "tok", "--pre-tax-amount", "-1"), "is not an amount"},
		"too many decimals":        {payment("--token", "tok", "--tax-amount", "0.0000001"), "at most six decimals"},
		"time without a zone":      {payment("--token", "tok", "--transaction-time", "2026-12-20"), "--transaction-time must be a time"},
		"region":                   {payment("--token", "tok", "--region", "USA"), "two-letter region code"},
		"India without a state":    {payment("--token", "tok", "--region", "IN"), "--administrative-area"},
		"subscription type":        {payment("--token", "tok", "--subscription", "monthly"), "recurring or prepaid"},
		"token on a later payment": {payment("--token", "tok", "--subscription", "recurring", "--initial-transaction-id", "s1"), "leave out the token"},
		"later payment of nothing": {payment("--initial-transaction-id", "s1"), "needs --subscription"},
		"file and flags":           {append(file(oneTimePayment), "--region", "US"), "leave out --region"},
		"file for another ID":      {file(`{"externalTransactionId":"other"}`), "the file's externalTransactionId is other"},
		"file without amounts":     {file(`{}`), "originalPreTaxAmount"},
		"file with a bare price":   {file(`{"originalPreTaxAmount":{"priceMicros":"4.99","currency":"USD"}}`), "originalPreTaxAmount"},
		"file without a kind":      {file(`{` + paymentFields + `,"userTaxAddress":{"regionCode":"US"}}`), "either oneTimeTransaction or recurringTransaction"},
		"refund of what":           {refund(), "pass --full, or --pre-tax-amount"},
		"full and partial":         {refund("--full", "--pre-tax-amount", "1"), "leave out --pre-tax-amount"},
		"partial without an ID":    {refund("--pre-tax-amount", "1", "--currency", "USD"), "--refund-id is required"},
		"refund of nothing":        {refund("--pre-tax-amount", "0", "--currency", "USD", "--refund-id", "r1"), "more than 0"},
	} {
		t.Run(name, func(t *testing.T) {
			f, srv := newFakePlay(t)
			res := run(t, srv, append(tt.args, confirmUnlessGet(tt.args)...)...)
			if res.code != ExitUsage || !strings.Contains(res.stderr, tt.want) {
				t.Errorf("exit %d, stderr %q, want %q", res.code, res.stderr, tt.want)
			}
			f.assertCalls()
		})
	}

	// Without --confirm the error says what would be sent.
	_, srv := newFakePlay(t)
	res := run(t, srv, payment("--token", "tok")...)
	if res.code != ExitUsage || !strings.Contains(res.stderr, "a payment of 4.99 USD plus 0.45 USD tax") {
		t.Errorf("exit %d, stderr %q", res.code, res.stderr)
	}
}

func confirmUnlessGet(args []string) []string {
	if args[1] == "get" {
		return nil
	}
	return []string{"--confirm"}
}

// A report whose answer is lost may have been recorded. It is sent once,
// and the error says how to find out.
func TestExternalTransactionWithoutAnAnswer(t *testing.T) {
	const check = "check with `playship external-transactions get --transaction-id order-1`"
	refund := []string{"external-transactions", "refund", "--transaction-id", "order-1", "--full", "--refund-time", "2026-12-21T09:30:00Z", "--confirm"}
	for _, args := range [][]string{payment("--token", "tok", "--confirm"), refund} {
		sent := 0
		srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
			sent++
			panic(http.ErrAbortHandler) // drop the connection
		}))
		res := run(t, srv, args...)
		srv.Close()
		if res.code == ExitOK || !strings.Contains(res.stderr, check) || sent != 1 {
			t.Errorf("%v: sent %d times, exit %d, stderr %q", args[:2], sent, res.code, res.stderr)
		}
	}

	f, srv := newFakePlay(t)
	f.on("POST "+externalPath, 503, `{"error":{"code":503,"message":"The service is unavailable.","status":"UNAVAILABLE"}}`)
	if res := run(t, srv, payment("--token", "tok", "--confirm")...); res.code != ExitAPI || !strings.Contains(res.stderr, check) {
		t.Errorf("503: exit %d, stderr %q", res.code, res.stderr)
	}
	f.assertCalls("POST " + externalPath + "?externalTransactionId=order-1")

	// A refused report was not recorded.
	f, srv = newFakePlay(t)
	f.on("POST "+externalPath, 400, `{"error":{"code":400,"message":"Invalid token","status":"INVALID_ARGUMENT"}}`)
	if res := run(t, srv, payment("--token", "tok", "--confirm")...); res.code != ExitAPI || strings.Contains(res.stderr, "may have recorded") {
		t.Errorf("400: exit %d, stderr %q", res.code, res.stderr)
	}
}
