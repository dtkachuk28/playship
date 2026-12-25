package play

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"sort"
	"strings"
)

// Subscriptions, base plans, offers and one-time products. Unlike releases
// and listings, these are not staged in an edit: every change takes effect
// at once. Paths and parameters follow the discovery document (resource
// "monetization").

// Money is google.type.Money: an amount as whole units plus nanos.
type Money struct {
	CurrencyCode string `json:"currencyCode"`
	Units        string `json:"units,omitempty"`
	Nanos        int64  `json:"nanos,omitempty"`
}

var decimalAmount = regexp.MustCompile(`^([0-9]+)(?:\.([0-9]{1,9}))?$`)

// ParseMoney reads a plain decimal amount, such as 4.99, in a currency.
func ParseMoney(amount, currency string) (Money, error) {
	m := decimalAmount.FindStringSubmatch(strings.TrimSpace(amount))
	if m == nil {
		return Money{}, fmt.Errorf("%q is not an amount; want a number such as 4.99", amount)
	}
	currency = strings.ToUpper(strings.TrimSpace(currency))
	if len(currency) != 3 {
		return Money{}, fmt.Errorf("%q is not a currency; want a three-letter ISO 4217 code such as USD", currency)
	}
	var nanos int64
	for _, digit := range (m[2] + "000000000")[:9] {
		nanos = nanos*10 + int64(digit-'0')
	}
	units := strings.TrimLeft(m[1], "0")
	return Money{CurrencyCode: currency, Units: units, Nanos: nanos}, nil
}

// String formats the amount as a decimal with its currency.
func (m Money) String() string {
	units := m.Units
	if units == "" {
		units = "0"
	}
	if m.Nanos == 0 {
		return units + " " + m.CurrencyCode
	}
	frac := strings.TrimRight(fmt.Sprintf("%09d", m.Nanos), "0")
	if len(frac) < 2 {
		frac += "0"
	}
	return units + "." + frac + " " + m.CurrencyCode
}

// Micros returns the amount in millionths of the currency's base unit, the
// form the Price type takes. ok is false if it has a finer part than that.
func (m Money) Micros() (micros string, ok bool) {
	micros = strings.TrimLeft(m.Units+fmt.Sprintf("%06d", m.Nanos/1000), "0")
	if micros == "" {
		micros = "0"
	}
	return micros, m.Nanos%1000 == 0
}

// ConvertPricesPath is the method that turns one price into a price for
// every region. It calculates and changes nothing.
func ConvertPricesPath(pkg string) string {
	return AppPath(pkg, "pricing") + ":convertRegionPrices"
}

var convertPrices = regexp.MustCompile(`^` + regexp.QuoteMeta(APIPrefix) + `/applications/[^/]+/pricing:convertRegionPrices$`)

// offersBatchGet reads one-time product offers; the API makes it a POST.
var offersBatchGet = regexp.MustCompile(`^` + regexp.QuoteMeta(APIPrefix) + `/applications/[^/]+/oneTimeProducts/[^/]+/purchaseOptions/[^/]+/offers:batchGet$`)

// IsReadOnlyPost reports whether a request is one of the POSTs that only
// read: a vitals metric query, a regional price calculation, or reading
// one-time product offers.
func IsReadOnlyPost(method, path string) bool {
	return catalogReadPost(method, path) || method == http.MethodPost && metricQuery.MatchString(path)
}

// catalogReadPost reports whether a request is a POST that only reads
// prices or offers.
func catalogReadPost(method, path string) bool {
	return method == http.MethodPost && (convertPrices.MatchString(path) || offersBatchGet.MatchString(path))
}

// CurrentRegionsVersion asks Google Play which version of its list of
// regions is current. Product writes must name it, and it changes whenever
// the supported locations do, so a value written into a tool goes stale.
// The price calculation reports the version it used; one US dollar is
// converted to find out.
func (c *Client) CurrentRegionsVersion(ctx context.Context, pkg string) (string, error) {
	raw, err := c.Do(ctx, http.MethodPost, ConvertPricesPath(pkg), nil,
		map[string]any{"price": Money{CurrencyCode: "USD", Units: "1"}})
	if err != nil {
		return "", fmt.Errorf("look up the current regions version: %w", err)
	}
	var resp struct {
		RegionVersion struct {
			Version string `json:"version"`
		} `json:"regionVersion"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil || resp.RegionVersion.Version == "" {
		return "", fmt.Errorf("Google Play did not report a regions version; pass --regions-version")
	}
	return resp.RegionVersion.Version, nil
}

// DecodeResource reads a product resource from JSON, keeping numbers
// exactly as written.
func DecodeResource(data []byte) (Object, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var obj Object
	if err := dec.Decode(&obj); err != nil {
		return nil, err
	}
	if obj == nil {
		return nil, fmt.Errorf("want a JSON object")
	}
	// More reports false at a closing bracket even at the top level.
	// Only whitespace may follow a complete input resource.
	if err := dec.Decode(new(json.RawMessage)); err != io.EOF {
		return nil, fmt.Errorf("unexpected data after the JSON object")
	}
	return obj, nil
}

// notUpdatable are fields that identify a resource or that only Google
// sets. They never belong in an update mask.
var notUpdatable = map[string]bool{
	"packageName": true, "productId": true, "basePlanId": true, "offerId": true, "purchaseOptionId": true,
	"state": true, "archived": true, "regionsVersion": true,
}

// UpdateMask lists the top-level fields of a resource that an update
// should write: every field present, except identifiers and output-only
// fields. So a resource that was read, edited and sent back updates what
// it contains and nothing else.
func UpdateMask(resource Object) string {
	var fields []string
	for name := range resource {
		if !notUpdatable[name] {
			fields = append(fields, name)
		}
	}
	sort.Strings(fields)
	return strings.Join(fields, ",")
}
