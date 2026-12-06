package cli

import (
	"strings"
	"testing"
)

func TestDeviceTierConfigs(t *testing.T) {
	f, srv := newFakePlay(t)
	route := "GET " + appPrefix + "/deviceTierConfigs"
	f.on(route, 200, `{"deviceTierConfigs":[{"deviceTierConfigId":"77","deviceGroups":[{"name":"high"},{"name":"low"}],"deviceTierSet":{"deviceTiers":[{"deviceGroupNames":["low"],"level":0},{"deviceGroupNames":["high"],"level":1}]},"userCountrySets":[{"name":"latam","countryCodes":["AR","BR"]}]}]}`)

	res := run(t, srv, "device-tier-configs", "list", "-o", "table")
	if res.code != ExitOK {
		t.Fatalf("exit %d: %s", res.code, res.stderr)
	}
	f.assertCalls(route)
	for _, want := range []string{"77", "high, low", "2", "latam"} {
		if !strings.Contains(res.stdout, want) {
			t.Errorf("table lacks %q:\n%s", want, res.stdout)
		}
	}

	f.calls = nil
	f.on("GET "+appPrefix+"/deviceTierConfigs/77", 200, `{"deviceTierConfigId":"77"}`)
	res = run(t, srv, "device-tier-configs", "get", "--config-id", "77")
	if res.code != ExitOK || strings.TrimSpace(res.stdout) != `{"deviceTierConfigId":"77"}` {
		t.Errorf("exit %d, stdout %q, stderr %q", res.code, res.stdout, res.stderr)
	}
	f.assertCalls("GET " + appPrefix + "/deviceTierConfigs/77")
}

func TestDeviceTierConfigsCreate(t *testing.T) {
	f, srv := newFakePlay(t)
	route := "POST " + appPrefix + "/deviceTierConfigs"
	f.on(route, 200, `{"deviceTierConfigId":"78"}`)
	// A file saved from "get" keeps its ID, which Google Play assigns anew;
	// numbers are sent exactly as written.
	file := writeFile(t, "tiers.json", `{"deviceTierConfigId":"77","deviceGroups":[{"name":"high","deviceSelectors":[{"deviceRam":{"minBytes":"8000000000"}}]}],"deviceTierSet":{"deviceTiers":[{"deviceGroupNames":["high"],"level":1}]}}`)

	res := run(t, srv, "device-tier-configs", "create", "--file", file, "--allow-unknown-devices", "--confirm")
	if res.code != ExitOK {
		t.Fatalf("exit %d: %s", res.code, res.stderr)
	}
	f.assertCalls(route + "?allowUnknownDevices=true")
	f.assertBody(route, `{"deviceGroups":[{"deviceSelectors":[{"deviceRam":{"minBytes":"8000000000"}}],"name":"high"}],"deviceTierSet":{"deviceTiers":[{"deviceGroupNames":["high"],"level":1}]}}`)
	if !strings.Contains(res.stdout, `"78"`) {
		t.Errorf("stdout = %s", res.stdout)
	}
}

func TestDeviceTierConfigsUsageErrorsMakeNoRequests(t *testing.T) {
	tests := map[string]struct {
		args []string
		want string
	}{
		"get without id":      {[]string{"device-tier-configs", "get"}, "--config-id is required"},
		"create without file": {[]string{"device-tier-configs", "create", "--confirm"}, "--file is required"},
		"create not json":     {[]string{"device-tier-configs", "create", "--file", writeFile(t, "x.json", "[1]"), "--confirm"}, "not a JSON object"},
		"bad page size":       {[]string{"device-tier-configs", "list", "--page-size", "0"}, "--page-size"},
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
