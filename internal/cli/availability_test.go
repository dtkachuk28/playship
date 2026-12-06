package cli

import (
	"strings"
	"testing"
)

func TestTracksAvailability(t *testing.T) {
	f, srv := newFakePlay(t)
	route := "GET " + editPath + "/countryAvailability/beta"
	f.on(route, 200, `{"syncWithProduction":true,"restOfWorld":false,"countries":[{"countryCode":"US"},{"countryCode":"CA"}]}`)

	res := run(t, srv, "tracks", "availability", "--track", "beta", "-o", "table")
	if res.code != ExitOK {
		t.Fatalf("exit %d: %s", res.code, res.stderr)
	}
	// A read opens a temporary edit and deletes it.
	f.assertCalls("POST "+appPrefix+"/edits", route, "DELETE "+editPath)
	for _, want := range []string{"beta", "yes", "no", "2: US, CA"} {
		if !strings.Contains(res.stdout, want) {
			t.Errorf("table lacks %q:\n%s", want, res.stdout)
		}
	}

	res = run(t, srv, "tracks", "availability")
	if res.code != ExitUsage || !strings.Contains(res.stderr, "--track is required") {
		t.Errorf("exit %d, stderr %q", res.code, res.stderr)
	}
}
