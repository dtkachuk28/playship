package cli

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

func TestPublishSeveralBuilds(t *testing.T) {
	f, srv := newFakePlay(t)
	route := "POST /upload" + editPath + "/apks"
	f.then(route, 200, `{"versionCode":42}`)
	f.then(route, 200, `{"versionCode":43}`)
	for _, code := range []string{"42", "43"} {
		f.on("POST /upload"+editPath+"/apks/"+code+"/deobfuscationFiles/proguard", 200, `{}`)
	}
	f.on("PUT "+editPath+"/tracks/internal", 200, `{"track":"internal","releases":[{"status":"completed","versionCodes":["42","43","30"]}]}`)
	phone, tablet := writeFile(t, "phone.apk", "p"), writeFile(t, "tablet.apk", "t")
	m1, m2 := writeFile(t, "phone.txt", "m1"), writeFile(t, "tablet.txt", "m2")

	res := run(t, srv, "publish", "--apk", phone, "--apk", tablet, "--mapping", m1, "--mapping", m2,
		"--retain-version-code", "30,42", "--track", "internal", "--confirm")
	if res.code != ExitOK {
		t.Fatalf("exit %d: %s", res.code, res.stderr)
	}
	f.assertCalls(
		"POST "+appPrefix+"/edits",
		route+"?uploadType=media",
		"POST /upload"+editPath+"/apks/42/deobfuscationFiles/proguard?uploadType=media",
		route+"?uploadType=media",
		"POST /upload"+editPath+"/apks/43/deobfuscationFiles/proguard?uploadType=media",
		"PUT "+editPath+"/tracks/internal",
		"POST "+editPath+":commit",
	)
	// Each mapping goes with its own build, and a retained code that was
	// also uploaded is listed once.
	if got := f.bodies["POST /upload"+editPath+"/apks/43/deobfuscationFiles/proguard"]; got != "m2" {
		t.Errorf("mapping for 43 = %q", got)
	}
	f.assertBody("PUT "+editPath+"/tracks/internal", `{"track":"internal","releases":[{"status":"completed","versionCodes":["42","43","30"]}]}`)

	var out struct {
		APKs  []struct{ VersionCode int } `json:"apks"`
		Track struct{ Track string }
	}
	if err := json.Unmarshal([]byte(res.stdout), &out); err != nil || len(out.APKs) != 2 || out.Track.Track != "internal" {
		t.Errorf("stdout = %s (%v)", res.stdout, err)
	}
}

func TestPublishSeveralBuildsUsageErrors(t *testing.T) {
	a1, a2 := writeFile(t, "a.aab", "a"), writeFile(t, "b.aab", "b")
	m := writeFile(t, "mapping.txt", "m")
	missing := t.TempDir()
	tests := map[string]struct {
		args []string
		want string
	}{
		"mappings short":     {[]string{"publish", "--aab", a1, "--aab", a2, "--mapping", m, "--track", "internal", "--confirm"}, "one --mapping per build: 1 for 2 builds"},
		"bad retain":         {[]string{"publish", "--aab", a1, "--retain-version-code", "v1", "--track", "internal", "--confirm"}, "not a version code"},
		"mixed kinds":        {[]string{"publish", "--aab", a1, "--apk", writeFile(t, "c.apk", "c"), "--track", "internal", "--confirm"}, "not both"},
		"wrong ext":          {[]string{"publish", "--aab", a1, "--aab", writeFile(t, "d.zip", "d"), "--track", "internal", "--confirm"}, ".aab"},
		"missing build":      {[]string{"publish", "--aab", a1, "--aab", filepath.Join(missing, "absent.aab"), "--track", "internal", "--confirm"}, "absent.aab"},
		"missing mapping":    {[]string{"publish", "--aab", a1, "--aab", a2, "--mapping", m, "--mapping", filepath.Join(missing, "absent.txt"), "--track", "internal", "--edit", "e1"}, "absent.txt"},
		"empty symbols":      {[]string{"publish", "--aab", a1, "--native-symbols", writeFile(t, "symbols.zip", ""), "--track", "internal", "--dry-run"}, "empty"},
		"directory":          {[]string{"publish", "--aab", a1, "--mapping", missing, "--track", "internal", "--confirm"}, "directory"},
		"empty mapping path": {[]string{"publish", "--aab", a1, "--mapping=", "--track", "internal", "--confirm"}, "--mapping"},
		"empty notes dir":    {[]string{"publish", "--aab", a1, "--notes-dir", missing, "--track", "internal", "--edit", "e1"}, "no release notes found"},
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

// An MCP client may still pass a single path as a string.
func TestMCPPublishTakesAPathOrAList(t *testing.T) {
	f, srv := newFakePlay(t)
	f.on("POST /upload"+editPath+"/bundles", 200, `{"versionCode":42}`)
	f.on("PUT "+editPath+"/tracks/internal", 200, `{"track":"internal"}`)
	aab := writeFile(t, "app.aab", "x")
	cs := mcpClient(t, srv, mcpOptions{})
	for _, arg := range []any{aab, []any{aab}} {
		if text, isError, _ := call(t, cs, "publish", map[string]any{"aab": arg, "track": "internal"}); isError {
			t.Errorf("aab %v: %s", arg, text)
		}
	}
}
