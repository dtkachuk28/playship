package cli

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/dtkachuk28/playship/internal/keychain"
)

const (
	variantsPath = appPrefix + "/systemApks/42/variants"
	specJSON     = `{"supportedAbis":["arm64-v8a","armeabi-v7a"],"supportedLocales":["en-US","fr-CA"],"screenDensity":420}`
	variantJSON  = `{"variantId":7,"deviceSpec":` + specJSON + `,"options":{"rotated":true,"uncompressedDexFiles":false},"newField":"preserved"}`
	variantsJSON = `{"variants":[` + variantJSON + `],"extra":"kept"}`
)

func TestSystemAPKReads(t *testing.T) {
	f, srv := newFakePlay(t)
	f.on("GET "+variantsPath, 200, variantsJSON)
	f.on("GET "+variantsPath+"/7", 200, variantJSON)
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"list"}, variantsJSON},
		{[]string{"get", "--variant-id", "7"}, variantJSON},
	} {
		args := append([]string{"system-apks"}, tc.args...)
		args = append(args, "--version-code", "42")
		res := runPolicy(t, srv, "read-only", args...)
		if res.code != ExitOK || res.stdout != tc.want+"\n" {
			t.Errorf("%v: %+v", args, res)
		}
		res = run(t, srv, append(args, "--output", "table")...)
		for _, field := range []string{"7", "arm64-v8a", "fr-CA", "420", "rotated"} {
			if res.code != ExitOK || !strings.Contains(res.stdout, field) {
				t.Errorf("%v: missing %q in %+v", args, field, res)
			}
		}
	}
	f.assertCalls("GET "+variantsPath, "GET "+variantsPath, "GET "+variantsPath+"/7", "GET "+variantsPath+"/7")
}

func TestSystemAPKCreate(t *testing.T) {
	f, srv := newFakePlay(t)
	f.on("POST "+variantsPath, 200, variantJSON)
	// A previous get can be used as the input, including future fields.
	res := runStreams(t, srv, testPkg, Streams{In: strings.NewReader(variantJSON)}, "system-apks", "create", "--version-code", "42", "--file", "-", "--confirm")
	if res.code != ExitOK || res.stdout != variantJSON+"\n" {
		t.Fatalf("create: %+v", res)
	}
	f.assertCalls("POST " + variantsPath)
	f.assertBody("POST "+variantsPath, `{"deviceSpec":`+specJSON+`,"options":{"rotated":true,"uncompressedDexFiles":false},"newField":"preserved"}`)
}

func TestSystemAPKCreateChecksBeforeReadingStdin(t *testing.T) {
	f, srv := newFakePlay(t)
	for _, tc := range []struct {
		policy string
		pkg    string
		want   int
	}{
		{"read-only", testPkg, ExitPolicy},
		{"dry-run", testPkg, ExitPolicy},
		{"full", "", ExitUsage},
	} {
		setTestEnv(t, srv, tc.pkg)
		t.Setenv(EnvPolicy, tc.policy)
		in := strings.NewReader(variantJSON)
		var out, errOut strings.Builder
		streams := Streams{In: in, Out: &out, Err: &errOut, Keychain: keychain.NewMemory()}
		code := Run(t.Context(), "test", streams, []string{"system-apks", "create", "--version-code", "42", "--file", "-", "--confirm"})
		if code != tc.want || in.Len() != len(variantJSON) {
			t.Errorf("policy %s: exit %d, consumed %d bytes of input", tc.policy, code, len(variantJSON)-in.Len())
		}
	}
	f.assertCalls()
}

func TestSystemAPKDownload(t *testing.T) {
	f, srv := newFakePlay(t)
	const route = "GET " + variantsPath + "/7:download?alt=media"
	f.on(route, 200, "PK\x03\x04apk")
	dir := t.TempDir()
	out := filepath.Join(dir, "system.apk")
	args := []string{"system-apks", "download", "--version-code", "42", "--variant-id", "7", "--out", out}
	res := runPolicy(t, srv, "read-only", args...)
	if res.code != ExitOK || !strings.Contains(res.stdout, `"variantId":7`) || !strings.Contains(res.stdout, `"bytes":7`) {
		t.Fatalf("download: %+v", res)
	}
	f.on(route, 200, "<html>sign in</html>")
	if res := run(t, srv, args...); res.code == ExitOK {
		t.Error("unexpected success for a login page")
	}
	if got, err := os.ReadFile(out); err != nil || string(got) != "PK\x03\x04apk" {
		t.Errorf("saved APK = %q, %v", got, err)
	}
	if runtime.GOOS != "windows" {
		if info, err := os.Stat(out); err != nil || info.Mode().Perm() != 0o600 {
			t.Error("expected private output")
		}
	}
	if files, err := os.ReadDir(dir); err != nil || len(files) != 1 {
		t.Error("unexpected temporary files")
	}
	f.assertCalls(route, route)
}

func TestSystemAPKInvalidInputsMakeNoRequests(t *testing.T) {
	f, srv := newFakePlay(t)
	for _, args := range [][]string{
		{"list"}, {"list", "--version-code", "0"}, {"list", "--version-code", "012"},
		{"get", "--version-code", "42"}, {"get", "--version-code", "42", "--variant-id", "-1"},
		{"get", "--version-code", "42", "--variant-id", "4294967296"},
		{"download", "--version-code", "42", "--variant-id", "7"},
		{"download", "--version-code", "42", "--variant-id", "7", "--out", t.TempDir()},
		{"create", "--version-code", "42", "--confirm"},
	} {
		if got := run(t, srv, append([]string{"system-apks"}, args...)...); got.code != ExitUsage {
			t.Errorf("%v: expected usage error, got %+v", args, got)
		}
	}
	for _, data := range []string{
		`[]`, `{}`, `{"deviceSpec":null}`, `{"deviceSpec":{}}]`,
		`{"deviceSpec":{"supportedAbis":[42]}}`,
		`{"deviceSpec":{"supportedLocales":[""]}}`,
		`{"deviceSpec":{"screenDensity":-1}}`,
		`{"deviceSpec":{"screenDensity":4294967296}}`,
		`{"deviceSpec":{"screenDensity":"320"}}`,
		`{"deviceSpec":{},"options":"rotated"}`,
		`{"deviceSpec":{},"options":{"rotated":"false"}}`,
	} {
		if got := run(t, srv, "system-apks", "create", "--version-code", "42", "--confirm", "--file", writeFile(t, "variant.json", data)); got.code != ExitUsage {
			t.Errorf("invalid input %s: %+v", data, got)
		}
	}
	f.assertCalls()
}

func TestSystemAPKMCPReads(t *testing.T) {
	f, srv := newFakePlay(t)
	f.on("GET "+variantsPath, 200, variantsJSON)
	f.on("GET "+variantsPath+"/7", 200, variantJSON)
	cs := mcpClient(t, srv, mcpOptions{readOnly: true})
	args := map[string]any{"version_code": "42"}
	if body, failed, _ := call(t, cs, "system_apks_list", args); failed || body != variantsJSON {
		t.Errorf("list result: %s", body)
	}
	args["variant_id"] = "7"
	if body, failed, _ := call(t, cs, "system_apks_get", args); failed || body != variantJSON {
		t.Errorf("get result: %s", body)
	}
	f.assertCalls("GET "+variantsPath, "GET "+variantsPath+"/7")
}
