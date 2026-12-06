package cli

import (
	"strings"
	"testing"
)

func TestBundleUploadNamesADeviceTierConfig(t *testing.T) {
	f, srv := newFakePlay(t)
	route := "POST /upload" + editPath + "/bundles"
	f.on(route, 200, `{"versionCode":42}`)
	aab := writeFile(t, "app.aab", "bundle")

	res := run(t, srv, "bundles", "upload", "--aab", aab, "--device-tier-config", "LATEST", "--confirm")
	if res.code != ExitOK {
		t.Fatalf("exit %d: %s", res.code, res.stderr)
	}
	f.assertCalls("POST "+appPrefix+"/edits", route+"?deviceTierConfigId=LATEST&uploadType=media", "POST "+editPath+":commit")
}

func TestPublishNamesADeviceTierConfig(t *testing.T) {
	f, srv := newFakePlay(t)
	f.on("POST /upload"+editPath+"/bundles", 200, `{"versionCode":42}`)
	f.on("PUT "+editPath+"/tracks/internal", 200, `{"track":"internal","releases":[{"status":"completed","versionCodes":["42"]}]}`)
	aab := writeFile(t, "app.aab", "bundle")

	res := run(t, srv, "publish", "--aab", aab, "--track", "internal", "--device-tier-config", "7", "--dry-run")
	if res.code != ExitOK {
		t.Fatalf("exit %d: %s", res.code, res.stderr)
	}
	if !strings.Contains(strings.Join(f.calls, "\n"), "/bundles?deviceTierConfigId=7&uploadType=media") {
		t.Errorf("calls = %v", f.calls)
	}

	// An APK has no device tier config.
	apk := writeFile(t, "app.apk", "apk")
	f2, srv2 := newFakePlay(t)
	res = run(t, srv2, "publish", "--apk", apk, "--track", "internal", "--device-tier-config", "7", "--confirm")
	if res.code != ExitUsage || !strings.Contains(res.stderr, "applies to app bundles") {
		t.Errorf("exit %d, stderr %q", res.code, res.stderr)
	}
	f2.assertCalls()
}
