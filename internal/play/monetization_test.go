package play

import (
	"encoding/json"
	"net/http"
	"testing"
)

func TestParseMoney(t *testing.T) {
	for amount, want := range map[string]string{
		"4.99":        `{"currencyCode":"USD","units":"4","nanos":990000000}`,
		"5":           `{"currencyCode":"USD","units":"5"}`,
		"0.5":         `{"currencyCode":"USD","nanos":500000000}`,
		"007.10":      `{"currencyCode":"USD","units":"7","nanos":100000000}`,
		"1.000000001": `{"currencyCode":"USD","units":"1","nanos":1}`,
		" 12.345 ":    `{"currencyCode":"USD","units":"12","nanos":345000000}`,
	} {
		m, err := ParseMoney(amount, "usd")
		got, _ := json.Marshal(m)
		if err != nil || string(got) != want {
			t.Errorf("ParseMoney(%q) = %s, %v; want %s", amount, got, err, want)
		}
	}
	for _, bad := range []string{"", "4,99", "-1", "$4.99", "1.0000000001", "1e3", "four"} {
		if _, err := ParseMoney(bad, "USD"); err == nil {
			t.Errorf("ParseMoney(%q) must fail", bad)
		}
	}
	for _, bad := range []string{"", "US", "DOLLAR"} {
		if _, err := ParseMoney("1", bad); err == nil {
			t.Errorf("currency %q must fail", bad)
		}
	}
	for want, m := range map[string]Money{
		"4.99 USD": {CurrencyCode: "USD", Units: "4", Nanos: 990000000},
		"8100 ARS": {CurrencyCode: "ARS", Units: "8100"},
		"0.50 EUR": {CurrencyCode: "EUR", Nanos: 500000000},
		"1.10 EUR": {CurrencyCode: "EUR", Units: "1", Nanos: 100000000},
	} {
		if got := m.String(); got != want {
			t.Errorf("String() = %q, want %q", got, want)
		}
	}
}

func TestUpdateMask(t *testing.T) {
	// A subscription as Google returns it: identifiers and output-only
	// fields are not written back.
	sub, err := DecodeResource([]byte(`{"packageName":"com.example.app","productId":"premium","archived":false,
		"listings":[{"languageCode":"en-US","title":"Premium"}],"basePlans":[],"taxAndComplianceSettings":{}}`))
	if err != nil {
		t.Fatal(err)
	}
	if got := UpdateMask(sub); got != "basePlans,listings,taxAndComplianceSettings" {
		t.Errorf("mask = %q", got)
	}
	offer, _ := DecodeResource([]byte(`{"offerId":"trial","basePlanId":"monthly","productId":"premium","state":"ACTIVE","phases":[],"offerTags":[]}`))
	if got := UpdateMask(offer); got != "offerTags,phases" {
		t.Errorf("mask = %q", got)
	}
}

func TestDecodeResourceKeepsNumbers(t *testing.T) {
	obj, err := DecodeResource([]byte(`{"price":{"units":"4","nanos":990000000},"big":12345678901234567890}`))
	if err != nil {
		t.Fatal(err)
	}
	got, _ := json.Marshal(obj)
	if string(got) != `{"big":12345678901234567890,"price":{"nanos":990000000,"units":"4"}}` {
		t.Errorf("round trip = %s", got)
	}
	for _, bad := range []string{``, `[]`, `null`, `{} {}`, `{"a":`, `{}]`, `{}}`} {
		if _, err := DecodeResource([]byte(bad)); err == nil {
			t.Errorf("DecodeResource(%q) must fail", bad)
		}
	}
}

// A price calculation is a POST that changes nothing; every other product
// request that is not a GET changes the product at once.
func TestPolicyAndProductRequests(t *testing.T) {
	convert := ConvertPricesPath("com.example.app")
	if convert != "/androidpublisher/v3/applications/com.example.app/pricing:convertRegionPrices" {
		t.Fatalf("path = %s", convert)
	}
	for _, p := range Policies {
		if err := p.Check(http.MethodPost, convert); err != nil {
			t.Errorf("%s refuses a price calculation: %v", p, err)
		}
	}
	for _, p := range []Policy{PolicyDryRun, PolicyReadOnly} {
		for method, path := range map[string]string{
			http.MethodPost:   AppPath("com.example.app", "subscriptions"),
			http.MethodPatch:  AppPath("com.example.app", "onetimeproducts", "coins"),
			http.MethodDelete: AppPath("com.example.app", "subscriptions", "premium", "basePlans", "monthly"),
		} {
			if err := p.Check(method, path); err == nil {
				t.Errorf("%s allows %s %s", p, method, path)
			}
		}
		if err := p.Check(http.MethodPost, AppPath("com.example.app", "subscriptions", "premium", "basePlans", "monthly")+":activate"); err == nil {
			t.Errorf("%s allows activating a base plan", p)
		}
		if err := p.Check(http.MethodPost, AppPath("com.example.app", "pricing")+":somethingElse"); err == nil {
			t.Errorf("%s allows an unknown pricing method", p)
		}
	}
}

func TestMoneyMicros(t *testing.T) {
	for amount, want := range map[string]string{
		"4.99": "4990000", "0": "0", "0.00": "0", "0.000001": "1", "007": "7000000", "1000000000000000": "1000000000000000000000",
	} {
		m, err := ParseMoney(amount, "USD")
		if err != nil {
			t.Fatal(err)
		}
		if got, ok := m.Micros(); got != want || !ok {
			t.Errorf("%s = %q, %v; want %q", amount, got, ok, want)
		}
	}
	m, _ := ParseMoney("0.0000019", "USD")
	if _, ok := m.Micros(); ok {
		t.Error("a part finer than a micro was accepted")
	}
}
