package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBlankStoreTargetsMakeNoRequests(t *testing.T) {
	dir := t.TempDir()
	writeImages(t, dir, map[string]string{"en-US/title.txt": "One", "fr-CA/title.txt": "Two"})
	t.Setenv(EnvDeveloper, testDeveloper)
	t.Setenv(EnvReportsBucket, testBucket)
	for _, args := range [][]string{
		{"metadata", "push", "--dir", dir, "--language=", "--confirm"},
		{"metadata", "push", "--dir", dir, "--language", "en-US, ", "--dry-run"},
		{"metadata", "push", "--dir", dir, "--language", "en-US", "--language=", "--edit", "e1"},
		{"testers", "update", "--track", "internal", "--google-group=", "--confirm"},
		{"testers", "update", "--track", "internal", "--google-group", "test@example.com, ", "--dry-run"},
		{"testers", "update", "--track", "internal", "--google-group=", "--google-group", "test@example.com", "--edit", "e1"},
		{"users", "list", "--developer="},
		{"grants", "delete", "--developer=", "--email", "dev@example.com", "--confirm"},
		{"reports", "list", "--bucket="},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			f, srv := newFakePlay(t)
			res := run(t, srv, args...)
			if res.code != ExitUsage || !strings.Contains(res.stderr, "blank") {
				t.Errorf("exit %d, stderr %q", res.code, res.stderr)
			}
			f.assertCalls()
		})
	}
}

func TestStoreTargetLists(t *testing.T) {
	dir := t.TempDir()
	for _, lang := range []string{"en-US", "fr-CA", "de-DE", "es-ES"} {
		writeImages(t, dir, map[string]string{filepath.Join(lang, "title.txt"): lang})
	}
	for _, tc := range []struct {
		name string
		args []string
		want []string
	}{
		{"omitted selects all", nil, []string{"de-DE", "en-US", "es-ES", "fr-CA"}},
		{"explicit subset", []string{"--language", "en-US, fr-CA", "--language", "de-DE"}, []string{"de-DE", "en-US", "fr-CA"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, srv := newFakePlay(t)
			path := editPath + "/listings"
			f.on("GET "+path, 200, `{}`)
			want := []string{"GET " + path}
			for _, lang := range tc.want {
				route := "PUT " + path + "/" + lang
				f.on(route, 200, `{}`)
				want = append(want, route)
			}
			res := run(t, srv, append([]string{"metadata", "push", "--dir", dir, "--edit", "e1"}, tc.args...)...)
			if res.code != ExitOK {
				t.Fatal(res.stderr)
			}
			f.assertCalls(want...)
		})
	}
	for _, tc := range []struct {
		name string
		args []string
		body string
	}{
		{"omitted clears groups", nil, `{"googleGroups":[]}`},
		{"explicit groups", []string{"--google-group", "a@example.com, b@example.com", "--google-group", "c@example.com"}, `{"googleGroups":["a@example.com","b@example.com","c@example.com"]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, srv := newFakePlay(t)
			route := "PUT " + editPath + "/testers/internal"
			f.on(route, 200, tc.body)
			res := run(t, srv, append([]string{"testers", "update", "--track", "internal", "--edit", "e1"}, tc.args...)...)
			if res.code != ExitOK {
				t.Fatal(res.stderr)
			}
			f.assertCalls(route)
			f.assertBody(route, tc.body)
		})
	}
}

// A quoted, unset shell variable is an explicit empty value. It must
// never fall back to a different app, credential, edit or release.
func TestExplicitEmptyTargetsFailBeforeRequests(t *testing.T) {
	build := writeFile(t, "app.aab", "build")
	for _, args := range [][]string{
		{"reviews", "reply", "--review-id", "r1", "--text", "ok", "--confirm", "--package="},
		{"tracks", "list", "-p", " "},
		{"tracks", "list", "--profile="},
		{"tracks", "list", "--service-account="},
		{"tracks", "list", "--edit="},
		{"releases", "create", "--track", "internal", "--version-code", "42", "--edit=", "--confirm"},
		{"releases", "create", "--track", "production", "--version-code", "42", "--status=", "--confirm"},
		{"publish", "--aab", build, "--track", "production", "--status=", "--confirm"},
		{"releases", "promote", "--from", "internal", "--to", "production", "--version-code=", "--confirm"},
		{"releases", "rollout", "--track", "production", "--fraction", "0.5", "--version-code=", "--confirm"},
		{"releases", "halt", "--track", "production", "--version-code=", "--confirm"},
		{"releases", "resume", "--track", "production", "--version-code=", "--confirm"},
		{"releases", "complete", "--track", "production", "--version-code=", "--confirm"},
		{"releases", "wait", "--version-code="},
		{"releases", "wait", "--track="},
		{"releases", "status", "--track="},
		{"releases", "create", "--track", "internal", "--version-code", "42,", "--confirm"},
		{"releases", "create", "--track", "internal", "--version-code", "42", "--version-code=", "--confirm"},
		{"publish", "--aab", build, "--track", "internal", "--retain-version-code=", "--confirm"},
		{"vitals", "crashes", "--version-code=", "--fail-above", "1%"},
		{"vitals", "issues", "--version-code="},
		{"vitals", "reports", "--version-code", "42", "--version-code="},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			f, srv := newFakePlay(t)
			f.on("GET "+editPath+"/tracks/internal", 200, `{"track":"internal","releases":[{"versionCodes":["42"],"status":"completed"}]}`)
			f.on("GET "+editPath+"/tracks/production", 200, `{"track":"production","releases":[{"versionCodes":["42"],"status":"inProgress","userFraction":0.1}]}`)
			f.on("PUT "+editPath+"/tracks/production", 200, `{"track":"production"}`)
			f.on(releasesRoute, 200, summaries(summary("2.0", "PUBLISHED", 42)))
			res := run(t, srv, args...)
			if res.code != ExitUsage {
				t.Errorf("exit %d, want usage: %s", res.code, res.stderr)
			}
			f.assertCalls()
		})
	}
}

func TestInvalidReleaseSelectorsMakeNoRequests(t *testing.T) {
	f, srv := newFakePlay(t)
	for _, args := range [][]string{
		{"releases", "halt", "--track", "production", "--confirm", "--version-code", "-1"},
		{"releases", "promote", "--from", "internal", "--to", "production", "--dry-run", "--version-code", "unknown"},
		{"releases", "wait", "--version-code", "0"},
		{"releases", "wait", "--version-code", "0042"},
		{"releases", "complete", "--track", "production", "--dry-run", "--version-code", "+42"},
		{"releases", "promote", "--from", " ", "--to", "production", "--confirm"},
	} {
		if res := run(t, srv, args...); res.code != ExitUsage {
			t.Errorf("%v: exit %d, stderr %q", args, res.code, res.stderr)
		}
	}
	f.assertCalls()
}

func TestMixedVersionCodeFlags(t *testing.T) {
	f, srv := newFakePlay(t)
	route := "GET " + vitalsPrefix + "/errorIssues:search"
	f.on(route, 200, `{}`)
	if res := run(t, srv, "vitals", "issues", "--version-code", "41, 42", "--version-code", "43"); res.code != ExitOK {
		t.Fatalf("exit %d: %s", res.code, res.stderr)
	}
	f.assertCalls(route + "?filter=versionCode+%3D+41+OR+versionCode+%3D+42+OR+versionCode+%3D+43")
}

func TestBlankProfileTargetsPreserveSavedDefaults(t *testing.T) {
	f, srv := newFakePlay(t)
	s := newSession(t, srv)
	const saved = `{"default_profile":"ci","profiles":{"ci":{"package":"com.example.app","policy":"read-only"}}}`
	s.cfg = writeFile(t, "config.json", saved)
	for _, args := range [][]string{
		{"auth", "update", "--name=", "--package", "com.example.other"},
		{"auth", "logout", "--name="},
		{"auth", "login", "--name=", "--key-command", "exit 1", "--skip-validation"},
		{"auth", "login", "--name", "ci", "--policy=", "--key-command", "exit 1", "--skip-validation"},
	} {
		if res := s.run(args...); res.code != ExitUsage {
			t.Errorf("%v: exit %d, stderr %q", args, res.code, res.stderr)
		}
		if got, err := os.ReadFile(s.cfg); err != nil || string(got) != saved {
			t.Fatalf("%v modified the saved profile", args)
		}
	}
	// Empty values intentionally clear defaults in auth update.
	if res := s.run("auth", "update", "--package="); res.code != ExitOK || !strings.Contains(res.stdout, `"package":""`) {
		t.Fatalf("clear package: %+v", res)
	}
	f.assertCalls()
}
