package cli

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

const (
	catalogSubsRoute = "GET " + appPrefix + "/subscriptions"
	catalogOTPRoute  = "GET " + appPrefix + "/oneTimeProducts"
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
	f.on("POST "+appPrefix+"/subscriptions", 200, `{}`)
	f.on("PATCH "+appPrefix+"/subscriptions/premium", 200, `{}`)
	f.on("PATCH "+appPrefix+"/onetimeproducts/gems", 200, `{}`)

	res := runIt("catalog", "push", "--dir", dir, "--confirm")
	if res.code != ExitOK {
		t.Fatalf("exit %d: %s", res.code, res.stderr)
	}
	f.assertCalls(
		catalogSubsRoute+"?pageSize=100", catalogOTPRoute+"?pageSize=100",
		"POST "+appPrefix+"/pricing:convertRegionPrices",
		"POST "+appPrefix+"/subscriptions?productId=annual&regionsVersion.version=2026%2F02",
		// Only the field that changed is written.
		"PATCH "+appPrefix+"/subscriptions/premium?regionsVersion.version=2026%2F02&updateMask=listings",
		// One-time products are created by PATCH, which takes a mask.
		"PATCH "+appPrefix+"/onetimeproducts/gems?allowMissing=true&regionsVersion.version=2026%2F02&updateMask=listings%2CpurchaseOptions",
	)
	f.assertBody("POST "+appPrefix+"/subscriptions", `{"basePlans":[],"listings":[{"languageCode":"en-US","title":"Annual"}],"packageName":"`+testPkg+`","productId":"annual"}`)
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
		"no mode":       {[]string{"catalog", "push", "--dir", good}, "pass --dry-run"},
		"both modes":    {[]string{"catalog", "push", "--dir", good, "--dry-run", "--confirm"}, "mutually exclusive"},
		"no dir":        {[]string{"catalog", "push", "--confirm"}, "--dir is required"},
		"empty dir":     {[]string{"catalog", "push", "--dir", t.TempDir(), "--dry-run"}, "catalog pull"},
		"id mismatch":   {[]string{"catalog", "push", "--dir", mismatch, "--dry-run"}, "must match"},
		"bad file name": {[]string{"catalog", "push", "--dir", badName, "--dry-run"}, "not a product ID"},
		"other package": {[]string{"catalog", "push", "--dir", otherPkg, "--dry-run"}, "com.other"},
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
