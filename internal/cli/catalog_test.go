package cli

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

const (
	catalogSubsRoute = "GET " + appPrefix + "/subscriptions"
	catalogOTPRoute  = "GET " + appPrefix + "/oneTimeProducts"
	catalogSubsBatch = "POST " + appPrefix + "/subscriptions:batchUpdate"
	catalogOTPBatch  = "POST " + appPrefix + "/oneTimeProducts:batchUpdate"
)

func TestCatalogPull(t *testing.T) {
	f, srv := newFakePlay(t)
	f.on(catalogSubsRoute, 200, `{"subscriptions":[{"packageName":"`+testPkg+`","productId":"premium","listings":[{"languageCode":"en-US","title":"Premium"}]}]}`)
	f.on(catalogOTPRoute, 200, `{"oneTimeProducts":[{"packageName":"`+testPkg+`","productId":"coins","purchaseOptions":[]}]}`)
	dir := t.TempDir()
	writeImages(t, dir, map[string]string{"products/old.json": "{}"})

	res := run(t, srv, "catalog", "pull", "--dir", dir)
	if res.code != ExitOK {
		t.Fatalf("exit %d: %s", res.code, res.stderr)
	}
	f.assertCalls(catalogSubsRoute+"?pageSize=100", catalogOTPRoute+"?pageSize=100")
	data, err := os.ReadFile(filepath.Join(dir, "subscriptions", "premium.json"))
	if err != nil || !strings.Contains(string(data), `"title": "Premium"`) {
		t.Fatalf("premium.json = %s (%v)", data, err)
	}
	info, err := os.Stat(filepath.Join(dir, "products", "coins.json"))
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Errorf("coins.json mode = %v", info.Mode())
	}
	// A file for an item no longer on Google Play is kept, and named.
	if _, err := os.Stat(filepath.Join(dir, "products", "old.json")); err != nil || !strings.Contains(res.stderr, "products/old.json: not on Google Play") {
		t.Errorf("old.json: %v, stderr %q", err, res.stderr)
	}
}

// catalogFixture is a folder with one unchanged, one changed and one new
// item, against a remote that also has an item with no file.
func catalogFixture(t *testing.T) (*fakePlay, string, func(args ...string) result) {
	t.Helper()
	f, srv := newFakePlay(t)
	f.on(catalogSubsRoute, 200, `{"subscriptions":[
		{"packageName":"`+testPkg+`","productId":"premium","listings":[{"languageCode":"en-US","title":"Premium"}],"basePlans":[{"basePlanId":"monthly","state":"ACTIVE"}]},
		{"packageName":"`+testPkg+`","productId":"legacy","listings":[]}]}`)
	f.on(catalogOTPRoute, 200, `{"oneTimeProducts":[{"packageName":"`+testPkg+`","productId":"coins","listings":[{"languageCode":"en-US","title":"Coins"}]}]}`)
	dir := t.TempDir()
	writeImages(t, dir, map[string]string{
		// listings changed; basePlans as on Google Play
		"subscriptions/premium.json": `{"productId":"premium","listings":[{"languageCode":"en-US","title":"Premium+"}],"basePlans":[{"basePlanId":"monthly","state":"ACTIVE"}]}`,
		"subscriptions/annual.json":  `{"listings":[{"languageCode":"en-US","title":"Annual"}],"basePlans":[]}`,
		"products/coins.json":        `{"listings":[{"languageCode":"en-US","title":"Coins"}]}`,
	})
	return f, dir, func(args ...string) result { return run(t, srv, args...) }
}

func TestCatalogPushDryRun(t *testing.T) {
	f, dir, runIt := catalogFixture(t)
	res := runIt("catalog", "push", "--dir", dir, "--dry-run", "-o", "table")
	if res.code != ExitOK {
		t.Fatalf("exit %d: %s", res.code, res.stderr)
	}
	// Reads only.
	f.assertCalls(catalogSubsRoute+"?pageSize=100", catalogOTPRoute+"?pageSize=100")
	for _, want := range []string{"annual  create", "premium  update  listings", "coins  unchanged"} {
		if !strings.Contains(strings.Join(strings.Fields(res.stdout), "  "), strings.Join(strings.Fields(want), "  ")) {
			t.Errorf("table lacks %q:\n%s", want, res.stdout)
		}
	}
	if !strings.Contains(res.stderr, "legacy is on Google Play but has no file") || !strings.Contains(res.stderr, "2 of 3 items would change") {
		t.Errorf("stderr = %q", res.stderr)
	}
}

func TestCatalogPushConfirm(t *testing.T) {
	f, dir, runIt := catalogFixture(t)
	writeImages(t, dir, map[string]string{"products/gems.json": `{"listings":[],"purchaseOptions":[]}`})
	f.on("POST "+appPrefix+"/pricing:convertRegionPrices", 200, `{"regionVersion":{"version":"2026/02"}}`)
	f.on(catalogSubsBatch, 200, `{"subscriptions":[{},{}]}`)
	f.on(catalogOTPBatch, 200, `{"oneTimeProducts":[{}]}`)

	res := runIt("catalog", "push", "--dir", dir, "--confirm")
	if res.code != ExitOK {
		t.Fatalf("exit %d: %s", res.code, res.stderr)
	}
	// One request for each kind, whatever the number of items.
	f.assertCalls(
		catalogSubsRoute+"?pageSize=100", catalogOTPRoute+"?pageSize=100",
		"POST "+appPrefix+"/pricing:convertRegionPrices",
		catalogSubsBatch, catalogOTPBatch,
	)
	version := `"regionsVersion":{"version":"2026/02"}`
	f.assertBody(catalogSubsBatch, `{"requests":[`+
		// A new item is created by allowMissing, with a mask of all it has.
		`{"allowMissing":true,`+version+`,"subscription":{"basePlans":[],"listings":[{"languageCode":"en-US","title":"Annual"}],"packageName":"`+testPkg+`","productId":"annual"},"updateMask":"basePlans,listings"},`+
		// Only the field that changed is written.
		`{`+version+`,"subscription":{"basePlans":[{"basePlanId":"monthly","state":"ACTIVE"}],"listings":[{"languageCode":"en-US","title":"Premium+"}],"packageName":"`+testPkg+`","productId":"premium"},"updateMask":"listings"}]}`)
	f.assertBody(catalogOTPBatch, `{"requests":[`+
		`{"allowMissing":true,"oneTimeProduct":{"listings":[],"packageName":"`+testPkg+`","productId":"gems","purchaseOptions":[]},`+version+`,"updateMask":"listings,purchaseOptions"}]}`)
	for _, want := range []string{"subscription annual: created.", "subscription premium: updated.", "one-time product gems: created."} {
		if !strings.Contains(res.stderr, want) {
			t.Errorf("stderr lacks %q: %s", want, res.stderr)
		}
	}
}

// Google Play takes at most 100 items in a batch, and a batch that fails
// may have been applied in part.
func TestCatalogPushSplitsAndReportsBatches(t *testing.T) {
	newFixture := func(t *testing.T) (*fakePlay, *httptest.Server, string) {
		f, srv := newFakePlay(t)
		f.on(catalogSubsRoute, 200, `{}`)
		f.on(catalogOTPRoute, 204, ``)
		f.on("POST "+appPrefix+"/pricing:convertRegionPrices", 200, `{"regionVersion":{"version":"2026/02"}}`)
		files := map[string]string{"subscriptions/premium.json": `{"basePlans":[]}`}
		for i := 0; i < 101; i++ {
			files[fmt.Sprintf("products/coins%03d.json", i)] = `{"listings":[]}`
		}
		dir := t.TempDir()
		writeImages(t, dir, files)
		return f, srv, dir
	}

	f, srv, dir := newFixture(t)
	f.on(catalogSubsBatch, 200, `{}`)
	f.on(catalogOTPBatch, 200, `{}`)
	if res := run(t, srv, "catalog", "push", "--dir", dir, "--confirm"); res.code != ExitOK {
		t.Fatalf("exit %d: %s", res.code, res.stderr)
	}
	f.assertCalls(catalogSubsRoute+"?pageSize=100", catalogOTPRoute+"?pageSize=100", "POST "+appPrefix+"/pricing:convertRegionPrices",
		catalogSubsBatch, catalogOTPBatch, catalogOTPBatch)
	var last struct {
		Requests []struct {
			OneTimeProduct struct {
				ProductID string `json:"productId"`
			} `json:"oneTimeProduct"`
		} `json:"requests"`
	}
	if err := json.Unmarshal([]byte(f.bodies[catalogOTPBatch]), &last); err != nil || len(last.Requests) != 1 || last.Requests[0].OneTimeProduct.ProductID != "coins100" {
		t.Errorf("second batch = %+v (%v)", last, err)
	}

	// The first batch of products is refused: the subscription stays
	// changed, the second batch is not sent, and the error says so.
	f, srv, dir = newFixture(t)
	f.on(catalogSubsBatch, 200, `{}`)
	f.on(catalogOTPBatch, 400, `{"error":{"code":400,"message":"Invalid purchase option","status":"INVALID_ARGUMENT"}}`)
	res := run(t, srv, "catalog", "push", "--dir", dir, "--confirm")
	if res.code != ExitAPI || res.stdout != "" {
		t.Fatalf("exit %d: %+v", res.code, res)
	}
	for _, want := range []string{"sending 100 one-time products (coins000, coins001, coins002, coins003, coins004 and 95 more)", "Invalid purchase option",
		"1 changes before them were applied", "catalog push --dry-run", "subscription premium: created."} {
		if !strings.Contains(res.stderr, want) {
			t.Errorf("stderr lacks %q: %s", want, res.stderr)
		}
	}
	f.assertCalls(catalogSubsRoute+"?pageSize=100", catalogOTPRoute+"?pageSize=100", "POST "+appPrefix+"/pricing:convertRegionPrices",
		catalogSubsBatch, catalogOTPBatch)
}

func TestCatalogPushUsageErrorsMakeNoRequests(t *testing.T) {
	good := t.TempDir()
	writeImages(t, good, map[string]string{"products/coins.json": `{}`})
	mismatch := t.TempDir()
	writeImages(t, mismatch, map[string]string{"products/coins.json": `{"productId":"gems"}`})
	badName := t.TempDir()
	writeImages(t, badName, map[string]string{"products/Coins!.json": `{}`})
	otherPkg := t.TempDir()
	writeImages(t, otherPkg, map[string]string{"products/coins.json": `{"packageName":"com.other"}`})
	tests := map[string]struct {
		args []string
		want string
	}{
		"no mode":        {[]string{"catalog", "push", "--dir", good}, "pass --dry-run"},
		"both modes":     {[]string{"catalog", "push", "--dir", good, "--dry-run", "--confirm"}, "mutually exclusive"},
		"no dir":         {[]string{"catalog", "push", "--confirm"}, "--dir is required"},
		"blank push dir": {[]string{"catalog", "push", "--dir", " ", "--dry-run"}, "--dir is required"},
		"blank pull dir": {[]string{"catalog", "pull", "--dir", " "}, "--dir is required"},
		"empty dir":      {[]string{"catalog", "push", "--dir", t.TempDir(), "--dry-run"}, "catalog pull"},
		"id mismatch":    {[]string{"catalog", "push", "--dir", mismatch, "--dry-run"}, "must match"},
		"bad file name":  {[]string{"catalog", "push", "--dir", badName, "--dry-run"}, "not a product ID"},
		"other package":  {[]string{"catalog", "push", "--dir", otherPkg, "--dry-run"}, "com.other"},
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

func TestCatalogInvalidPagesCannotChangeFilesOrProducts(t *testing.T) {
	const sub = `{"packageName":"` + testPkg + `","productId":"premium","basePlans":[]}`
	const item = `{"packageName":"` + testPkg + `","productId":"coins","purchaseOptions":[]}`
	const first = `{"oneTimeProducts":[` + item + `],"nextPageToken":"more"}`
	const product = `{"productId":"gems","packageName":"` + testPkg + `"`
	for name, page := range map[string]string{
		"unrelated object": `{"message":"unavailable"}`,
		"missing array":    `{"products":[]}`,
		"null entry":       `{"oneTimeProducts":[null]}`,
		"string entry":     `{"oneTimeProducts":["coins"]}`,
		"missing ID":       `{"oneTimeProducts":[{"packageName":"` + testPkg + `"}]}`,
		"numeric ID":       `{"oneTimeProducts":[{"packageName":"` + testPkg + `","productId":123}]}`,
		"unsafe ID":        `{"oneTimeProducts":[{"packageName":"` + testPkg + `","productId":"../coins"}]}`,
		"duplicate":        `{"oneTimeProducts":[` + item + `]}`,
		"missing package":  `{"oneTimeProducts":[{"productId":"gems"}]}`,
		"wrong package":    `{"oneTimeProducts":[{"productId":"gems","packageName":"com.example.wrong"}]}`,
		"item error":       `{"oneTimeProducts":[` + product + `,"error":{"code":500}}]}`,
		"invalid UTF-8":    `{"oneTimeProducts":[` + product + `,"title":"` + "\xff" + `"}]}`,
	} {
		t.Run(name, func(t *testing.T) {
			for _, args := range [][]string{{"pull"}, {"push", "--dry-run"}, {"push", "--confirm"}} {
				f, srv := newFakePlay(t)
				f.on(catalogSubsRoute, 200, `{"subscriptions":[`+sub+`]}`)
				f.on(catalogOTPRoute+"?pageSize=100", 200, first)
				f.on(catalogOTPRoute+"?pageSize=100&pageToken=more", 200, page)
				dir := t.TempDir()
				writeImages(t, dir, map[string]string{"subscriptions/premium.json": `{"basePlans":[{}]}`})
				res := run(t, srv, append([]string{"catalog", args[0], "--dir", dir}, args[1:]...)...)
				if res.code != ExitError || res.stdout != "" {
					t.Errorf("%v: %+v", args, res)
				}
				f.assertCalls(catalogSubsRoute+"?pageSize=100", catalogOTPRoute+"?pageSize=100", catalogOTPRoute+"?pageSize=100&pageToken=more")
				if got := listDir(t, dir); len(got) != 1 {
					t.Errorf("%v: wrote files %v", args, got)
				}
				if b, err := os.ReadFile(filepath.Join(dir, "subscriptions", "premium.json")); err != nil || string(b) != `{"basePlans":[{}]}` {
					t.Errorf("local draft changed: %q, %v", b, err)
				}
			}
		})
	}
}

func TestCatalogAcceptsEmptyPagesAndPreservesNumbers(t *testing.T) {
	f, srv := newFakePlay(t)
	f.on(catalogSubsRoute, 200, `{}`)
	f.on(catalogOTPRoute+"?pageSize=100", 200, `{"nextPageToken":"next"}`)
	f.on(catalogOTPRoute+"?pageSize=100&pageToken=next", 200, `{"future":true,"oneTimeProducts":[{"packageName":"`+testPkg+`","productId":"coins","future":999999999999999999}]}`)
	dir := t.TempDir()
	res := run(t, srv, "catalog", "pull", "--dir", dir)
	if res.code != ExitOK {
		t.Fatal(res.stderr)
	}
	f.assertCalls(catalogSubsRoute+"?pageSize=100", catalogOTPRoute+"?pageSize=100", catalogOTPRoute+"?pageSize=100&pageToken=next")
	if b, err := os.ReadFile(filepath.Join(dir, "products", "coins.json")); err != nil || !strings.Contains(string(b), "999999999999999999") {
		t.Fatalf("lost exact field: %s, %v", b, err)
	}
}

// Google Play answers the list of an app that sells no one-time products
// with 204 and no body. That is an empty list, not a broken answer.
func TestCatalogAcceptsAListWithNoBody(t *testing.T) {
	const sub = `{"packageName":"` + testPkg + `","productId":"premium","basePlans":[]}`
	for _, args := range [][]string{{"pull"}, {"push", "--dry-run"}} {
		f, srv := newFakePlay(t)
		f.on(catalogSubsRoute, 200, `{"subscriptions":[`+sub+`]}`)
		f.on(catalogOTPRoute, 204, ``)
		dir := t.TempDir()
		writeImages(t, dir, map[string]string{"subscriptions/premium.json": `{"basePlans":[]}`})
		res := run(t, srv, append([]string{"catalog", args[0], "--dir", dir}, args[1:]...)...)
		if res.code != ExitOK {
			t.Fatalf("%v: exit %d: %s", args, res.code, res.stderr)
		}
		f.assertCalls(catalogSubsRoute+"?pageSize=100", catalogOTPRoute+"?pageSize=100")
		if _, err := os.Stat(filepath.Join(dir, "subscriptions", "premium.json")); err != nil {
			t.Errorf("%v: %v", args, err)
		}
	}

	// A later page with no body is still a broken continuation.
	f, srv := newFakePlay(t)
	f.on(catalogSubsRoute, 200, `{}`)
	f.on(catalogOTPRoute+"?pageSize=100", 200, `{"oneTimeProducts":[{"packageName":"`+testPkg+`","productId":"coins"}],"nextPageToken":"more"}`)
	f.on(catalogOTPRoute+"?pageSize=100&pageToken=more", 204, ``)
	dir := t.TempDir()
	if res := run(t, srv, "catalog", "pull", "--dir", dir); res.code != ExitError || len(listDir(t, dir)) != 0 {
		t.Errorf("blank continuation: exit %d, files %v, stderr %q", res.code, listDir(t, dir), res.stderr)
	}
}

func TestCatalogValidatesSubscriptionIDsBeforeWriting(t *testing.T) {
	id := strings.Repeat("a", 41)
	f, srv := newFakePlay(t)
	f.on(catalogSubsRoute, 200, `{"subscriptions":[{"packageName":"`+testPkg+`","productId":"`+id+`"}]}`)
	dir := t.TempDir()
	if got := run(t, srv, "catalog", "pull", "--dir", dir); got.code != ExitError || !strings.Contains(got.stderr, "productId") {
		t.Errorf("accepted invalid remote subscription ID: %+v", got)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) > 0 {
		t.Fatalf("unexpected destination: %v, %v", entries, err)
	}
	writeImages(t, dir, map[string]string{"subscriptions/" + id + ".json": `{}`})
	if got := run(t, srv, "catalog", "push", "--dir", dir, "--dry-run"); got.code != ExitUsage {
		t.Errorf("accepted invalid local subscription ID: %+v", got)
	}
	f.assertCalls(catalogSubsRoute + "?pageSize=100")
	if !validCatalogID("products", id) || !validCatalogID("subscriptions", id[:40]) {
		t.Error("rejected valid catalog IDs")
	}
}

func TestCatalogPullChecksBothFoldersBeforeWriting(t *testing.T) {
	for _, invalid := range []string{"subscriptions/" + strings.Repeat("a", 41) + ".json", "products/INVALID.json"} {
		f, srv := newFakePlay(t)
		f.on(catalogSubsRoute, 200, `{"subscriptions":[{"packageName":"`+testPkg+`","productId":"premium"}]}`)
		f.on(catalogOTPRoute, 200, `{}`)
		dir := t.TempDir()
		writeImages(t, dir, map[string]string{"subscriptions/premium.json": "draft", invalid: "{}"})
		got := run(t, srv, "catalog", "pull", "--dir", dir)
		if got.code != ExitUsage || got.stdout != "" {
			t.Errorf("invalid %s: %+v", invalid, got)
		}
		if b, err := os.ReadFile(filepath.Join(dir, "subscriptions", "premium.json")); err != nil || string(b) != "draft" {
			t.Errorf("invalid %s: draft changed to %q, %v", invalid, b, err)
		}
		f.assertCalls(catalogSubsRoute+"?pageSize=100", catalogOTPRoute+"?pageSize=100")
	}
}

func TestCatalogRejectsInvalidLocalIdentityBeforeReadingPlay(t *testing.T) {
	for name, body := range map[string]string{
		"wrong ID type":      `{"productId":123}`,
		"empty ID":           `{"productId":""}`,
		"missing package":    `{"packageName":null}`,
		"wrong package type": `{"packageName":{}}`,
		"invalid UTF-8":      `{"listings":[{"title":"` + "\xff" + `"}]}`,
	} {
		t.Run(name, func(t *testing.T) {
			f, srv := newFakePlay(t)
			dir := t.TempDir()
			writeImages(t, dir, map[string]string{"subscriptions/premium.json": body})
			res := run(t, srv, "catalog", "push", "--dir", dir, "--confirm")
			if res.code != ExitUsage || !strings.Contains(res.stderr, "premium.json") {
				t.Errorf("unexpected result: %+v", res)
			}
			f.assertCalls()
		})
	}
}
