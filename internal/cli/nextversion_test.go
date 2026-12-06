package cli

import (
	"strings"
	"testing"
)

func TestReleasesNextVersionCode(t *testing.T) {
	f, srv := newFakePlay(t)
	f.on("GET "+editPath+"/tracks", 200, `{"tracks":[{"track":"production","releases":[{"versionCodes":["40"]}]},{"track":"internal","releases":[{"versionCodes":["41","39"]}]},{"track":"beta"}]}`)
	f.on("GET "+editPath+"/bundles", 200, `{"bundles":[{"versionCode":38},{"versionCode":43}]}`)
	f.on("GET "+editPath+"/apks", 200, `{}`)

	res := run(t, srv, "releases", "next-version-code")
	if res.code != ExitOK {
		t.Fatalf("exit %d: %s", res.code, res.stderr)
	}
	// An uploaded bundle that is on no track still uses its version code.
	if strings.TrimSpace(res.stdout) != `{"foundIn":"uploaded app bundle","highestVersionCode":43,"nextVersionCode":44}` {
		t.Errorf("stdout = %s", res.stdout)
	}
	f.assertCalls("POST "+appPrefix+"/edits", "GET "+editPath+"/tracks", "GET "+editPath+"/bundles", "GET "+editPath+"/apks", "DELETE "+editPath)

	// Reading is allowed under the read-only policy.
	res = runPolicy(t, srv, "read-only", "releases", "next-version-code", "-o", "table")
	if res.code != ExitOK || !strings.Contains(res.stdout, "44") {
		t.Errorf("exit %d, stdout %s, stderr %s", res.code, res.stdout, res.stderr)
	}
}

func TestReleasesNextVersionCodeForAnAppWithNoBuilds(t *testing.T) {
	f, srv := newFakePlay(t)
	f.on("GET "+editPath+"/tracks", 200, `{"tracks":[{"track":"production"}]}`)
	f.on("GET "+editPath+"/bundles", 200, `{}`)
	f.on("GET "+editPath+"/apks", 200, ``)

	res := run(t, srv, "releases", "next-version-code")
	if res.code != ExitOK || !strings.Contains(res.stdout, `"nextVersionCode":1`) || !strings.Contains(res.stderr, "no version codes") {
		t.Errorf("exit %d, stdout %s, stderr %s", res.code, res.stdout, res.stderr)
	}
}
