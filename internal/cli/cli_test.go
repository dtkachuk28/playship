package cli

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/dtkachuk28/playship/internal/auth"
	"github.com/dtkachuk28/playship/internal/config"
	"github.com/dtkachuk28/playship/internal/keychain"
)

const (
	testPkg   = "com.example.app"
	appPrefix = "/androidpublisher/v3/applications/" + testPkg
	editPath  = appPrefix + "/edits/e1"
)

// fakePlay is an in-memory stand-in for the Play Developer API. Routes map
// "METHOD /path" to a response; every request is recorded.
type fakePlay struct {
	t      *testing.T
	mu     sync.Mutex
	routes map[string]fakeResponse
	// queued holds responses served once each, in order, before the
	// route's fixed response; the last one repeats if there is none.
	queued map[string][]fakeResponse
	calls  []string
	bodies map[string]string
}

type fakeResponse struct {
	status int
	body   string
}

func newFakePlay(t *testing.T) (*fakePlay, *httptest.Server) {
	t.Helper()
	f := &fakePlay{t: t, bodies: map[string]string{}, routes: map[string]fakeResponse{
		"POST " + appPrefix + "/edits":   {200, `{"id":"e1","expiryTimeSeconds":"1893456000"}`},
		"POST " + editPath + ":commit":   {200, `{"id":"e1"}`},
		"POST " + editPath + ":validate": {200, `{"id":"e1"}`},
		"DELETE " + editPath:             {204, ``},
		"POST /token":                    {200, `{"access_token":"test-token","token_type":"Bearer","expires_in":3600}`},
	}}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	return f, srv
}

func (f *fakePlay) on(route string, status int, body string) {
	f.routes[route] = fakeResponse{status, body}
}

// then queues a response for route, to be served once before any later one.
func (f *fakePlay) then(route string, status int, body string) {
	if f.queued == nil {
		f.queued = map[string][]fakeResponse{}
	}
	f.queued[route] = append(f.queued[route], fakeResponse{status, body})
}

func (f *fakePlay) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	// "/token" stands in for Google's OAuth endpoint and "/img/" for the
	// image host, which must never be sent the API credentials; everything
	// else is the API and must carry the token.
	got := r.Header.Get("Authorization")
	switch {
	case strings.HasPrefix(r.URL.Path, "/img/"):
		if got != "" {
			f.t.Errorf("image host was sent credentials: %q", got)
		}
	case r.URL.Path != "/token" && got != "Bearer test-token":
		f.t.Errorf("Authorization = %q", got)
	}
	key := r.Method + " " + r.URL.Path
	call := key
	if r.URL.RawQuery != "" {
		call += "?" + r.URL.RawQuery
	}
	f.calls = append(f.calls, call)
	body, _ := io.ReadAll(r.Body)
	f.bodies[key] = string(body)
	resp, ok := f.routes[call]
	if !ok {
		resp, ok = f.routes[key]
	}
	if q := f.queued[key]; len(q) > 0 {
		resp, ok = q[0], true
		if len(q) > 1 || f.routes[key] != (fakeResponse{}) {
			f.queued[key] = q[1:]
		}
	}
	if !ok {
		w.WriteHeader(http.StatusNotFound)
		fmt.Fprintf(w, `{"error":{"code":404,"message":"no route for %s","status":"NOT_FOUND"}}`, key)
		return
	}
	w.WriteHeader(resp.status)
	io.WriteString(w, resp.body)
}

func (f *fakePlay) assertCalls(want ...string) {
	f.t.Helper()
	if got := strings.Join(f.calls, "\n"); got != strings.Join(want, "\n") {
		f.t.Errorf("API calls:\n%s\n\nwant:\n%s", got, strings.Join(want, "\n"))
	}
}

func (f *fakePlay) assertBody(route, want string) {
	f.t.Helper()
	got, ok := f.bodies[route]
	if !ok {
		f.t.Errorf("no request to %s", route)
		return
	}
	var g, w any
	if err := json.Unmarshal([]byte(got), &g); err != nil {
		f.t.Errorf("body of %s is not JSON: %q", route, got)
		return
	}
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		f.t.Fatalf("bad want JSON: %v", err)
	}
	gb, _ := json.Marshal(g)
	wb, _ := json.Marshal(w)
	if !bytes.Equal(gb, wb) {
		f.t.Errorf("body of %s:\n%s\nwant:\n%s", route, gb, wb)
	}
}

type result struct {
	code   int
	stdout string
	stderr string
}

// run executes playship against srv with an isolated environment.
func run(t *testing.T, srv *httptest.Server, args ...string) result {
	t.Helper()
	return runPkg(t, srv, testPkg, args...)
}

// runPkg is run with a chosen default package ("" for none).
func runPkg(t *testing.T, srv *httptest.Server, pkg string, args ...string) result {
	t.Helper()
	return runStreams(t, srv, pkg, Streams{}, args...)
}

// runStreams is runPkg with extra injected dependencies, such as Sleep.
func runStreams(t *testing.T, srv *httptest.Server, pkg string, streams Streams, args ...string) result {
	t.Helper()
	setTestEnv(t, srv, pkg)
	var out, errOut bytes.Buffer
	if streams.In == nil {
		streams.In = strings.NewReader("")
	}
	streams.Out, streams.Err = &out, &errOut
	// An in-memory keychain: no test may touch the real one.
	streams.Keychain = keychain.NewMemory()
	code := Run(context.Background(), "test", streams, args)
	return result{code, out.String(), errOut.String()}
}

// setTestEnv isolates a test from the machine: its own config file, a fixed
// access token, and the fake server as the only API.
func setTestEnv(t *testing.T, srv *httptest.Server, pkg string) {
	t.Helper()
	t.Setenv(config.EnvPath, filepath.Join(t.TempDir(), "config.json"))
	t.Setenv(auth.EnvAccessToken, "test-token")
	t.Setenv(auth.EnvServiceAccountJSON, "")
	t.Setenv(auth.EnvServiceAccountPath, "")
	t.Setenv(auth.EnvKeyCommand, "")
	t.Setenv(EnvPackage, pkg)
	t.Setenv(EnvPolicy, "")
	t.Setenv(EnvOutput, "")
	t.Setenv(EnvProfile, "")
	t.Setenv(EnvDebug, "")
	if srv != nil {
		t.Setenv(EnvBaseURL, srv.URL)
		t.Setenv(EnvReportingBaseURL, srv.URL)
		t.Setenv(EnvStorageBaseURL, srv.URL)
	} else {
		// No test may reach the real API.
		t.Setenv(EnvBaseURL, "http://127.0.0.1:1")
		t.Setenv(EnvReportingBaseURL, "http://127.0.0.1:1")
		t.Setenv(EnvStorageBaseURL, "http://127.0.0.1:1")
	}
}

func writeFile(t *testing.T, name, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestPublishCommitsUploadAndRelease(t *testing.T) {
	f, srv := newFakePlay(t)
	f.on("POST /upload"+editPath+"/bundles", 200, `{"versionCode":42,"sha256":"abc"}`)
	f.on("GET "+editPath+"/tracks/production", 200, `{"track":"production","releases":[{"status":"completed","versionCodes":["41"]}]}`)
	f.on("PUT "+editPath+"/tracks/production", 200, `{"track":"production","releases":[{"status":"inProgress","userFraction":0.1,"versionCodes":["42"]}]}`)
	aab := writeFile(t, "app.aab", "bundle-bytes")

	res := run(t, srv, "publish", "--aab", aab, "--track", "production", "--rollout", "0.1",
		"--notes", "en-US=Bug fixes", "--name", "2.1.0", "--confirm")
	if res.code != ExitOK {
		t.Fatalf("exit %d: %s", res.code, res.stderr)
	}
	// A staged rollout reads the track first: the first release on a
	// track cannot be staged.
	f.assertCalls(
		"POST "+appPrefix+"/edits",
		"GET "+editPath+"/tracks/production",
		"POST /upload"+editPath+"/bundles?uploadType=media",
		"PUT "+editPath+"/tracks/production",
		"POST "+editPath+":commit",
	)
	if got := f.bodies["POST /upload"+editPath+"/bundles"]; got != "bundle-bytes" {
		t.Errorf("uploaded body = %q", got)
	}
	f.assertBody("PUT "+editPath+"/tracks/production", `{"track":"production","releases":[{
		"name":"2.1.0","status":"inProgress","userFraction":0.1,"versionCodes":["42"],
		"releaseNotes":[{"language":"en-US","text":"Bug fixes"}]}]}`)

	var out struct {
		Bundle struct{ VersionCode int }
		Track  struct{ Track string }
	}
	if err := json.Unmarshal([]byte(res.stdout), &out); err != nil {
		t.Fatalf("stdout is not JSON: %q", res.stdout)
	}
	if out.Bundle.VersionCode != 42 || out.Track.Track != "production" {
		t.Errorf("stdout = %s", res.stdout)
	}
	if !strings.Contains(res.stderr, "Committed edit e1") {
		t.Errorf("stderr = %q", res.stderr)
	}
	// Committed is not live: the release may be in review, and the track's
	// own status does not say so. The command has to say where to look.
	if !strings.Contains(res.stderr, "playship releases status --track production") {
		t.Errorf("stderr does not say how to check the review state: %q", res.stderr)
	}
}

func TestPublishDryRunValidatesAndDiscards(t *testing.T) {
	f, srv := newFakePlay(t)
	f.on("POST /upload"+editPath+"/bundles", 200, `{"versionCode":42}`)
	f.on("PUT "+editPath+"/tracks/internal", 200, `{"track":"internal"}`)
	aab := writeFile(t, "app.aab", "x")

	res := run(t, srv, "publish", "--aab", aab, "--track", "internal", "--dry-run")
	if res.code != ExitOK {
		t.Fatalf("exit %d: %s", res.code, res.stderr)
	}
	f.assertCalls(
		"POST "+appPrefix+"/edits",
		"POST /upload"+editPath+"/bundles?uploadType=media",
		"PUT "+editPath+"/tracks/internal",
		"POST "+editPath+":validate",
		"DELETE "+editPath,
	)
	f.assertBody("PUT "+editPath+"/tracks/internal", `{"track":"internal","releases":[{"status":"completed","versionCodes":["42"]}]}`)
	if strings.Contains(res.stderr, "releases status") {
		t.Errorf("a dry run released nothing, so there is no review to check: %q", res.stderr)
	}
}

func TestMutationsNeedConfirmation(t *testing.T) {
	aab := writeFile(t, "app.aab", "x")
	tests := [][]string{
		{"publish", "--aab", aab, "--track", "internal"},
		{"publish", "--aab", aab, "--track", "internal", "--confirm", "--dry-run"},
		{"publish", "--aab", aab, "--track", "internal", "--edit", "e1", "--confirm"},
		{"releases", "rollout", "--track", "production", "--fraction", "0.5"},
		{"releases", "halt", "--track", "production"},
		{"releases", "watch", "--track", "production", "--crash-rate-above", "1%", "--halt"},
		{"releases", "create", "--track", "internal", "--version-code", "1"},
		{"listings", "update", "--language", "en-US", "--title", "T"},
		{"images", "delete", "--language", "en-US", "--type", "icon", "--all"},
		{"edits", "commit", "--edit", "e1"},
		{"reviews", "reply", "--review-id", "r1", "--text", "Thanks"},
		{"orders", "refund", "--order-id", "GPA.1"},
		{"external-transactions", "create", "--transaction-id", "t1", "--pre-tax-amount", "1", "--tax-amount", "0", "--currency", "USD", "--region", "US", "--transaction-time", "2026-12-20T15:04:05Z", "--token", "tok"},
		{"external-transactions", "refund", "--transaction-id", "t1", "--full", "--refund-time", "2026-12-21T09:30:00Z"},
		{"purchases", "subscriptions", "revoke", "--token", "tok", "--refund", "full"},
		{"purchases", "subscriptions", "acknowledge", "--product-id", "premium", "--token", "tok"},
		{"purchases", "subscriptions", "defer", "--token", "tok", "--by", "7d", "--etag", "e1"},
		{"purchases", "subscriptions", "plan-transition", "schedule", "--token", "tok", "--product-id", "premium", "--not-before", "2027-01-15T00:00:00Z", "--mode", "definite"},
		{"purchases", "subscriptions", "plan-transition", "cancel", "--token", "tok", "--product-id", "premium"},
		{"purchases", "subscriptions", "offer-targeting", "activate", "--token", "tok", "--offer-id", "winback"},
		{"purchases", "subscriptions", "offer-targeting", "deactivate", "--token", "tok", "--offer-id", "winback"},
		{"purchases", "products", "acknowledge", "--product-id", "coins", "--token", "tok"},
		{"purchases", "products", "consume", "--product-id", "coins", "--token", "tok"},
		{"orders", "review-refund", "--order-id", "GPA.1", "--pending-refund-token", "prt", "--preference", "decline", "--sample-provided"},
		{"users", "create", "--developer", "123", "--email", "dev@example.com"},
		{"users", "delete", "--developer", "123", "--email", "dev@example.com"},
		{"grants", "create", "--developer", "123", "--email", "dev@example.com", "--permission", "CAN_REPLY_TO_REVIEWS"},
		{"grants", "delete", "--developer", "123", "--email", "dev@example.com"},
		{"subscriptions", "delete", "--product-id", "premium"},
		{"subscriptions", "base-plans", "activate", "--product-id", "premium", "--base-plan-id", "monthly"},
		{"products", "delete", "--product-id", "coins"},
		{"internal-sharing", "upload", "--aab", aab},
		{"expansion-files", "upload", "--version-code", "42", "--file", aab},
		{"expansion-files", "reference", "--version-code", "43", "--from-version-code", "42"},
		{"apks", "add-externally-hosted", "--file", writeFile(t, "hosted.json", `{"externallyHostedUrl":"https://example.com/app.apk","versionCode":42}`)},
		{"device-tier-configs", "create", "--file", writeFile(t, "tiers.json", "{}")},
		{"system-apks", "create", "--version-code", "42", "--file", writeFile(t, "variant.json", variantJSON)},
		{"app-recovery", "deploy", "--recovery-id", "9"},
		{"data-safety", "update", "--file", writeFile(t, "data_safety.csv", "a,b\n")},
		{"catalog", "push", "--dir", t.TempDir()},
		{"api", "POST", "applications/{package}/edits/e1:commit"},
		{"api", "PUT", "applications/{package}/edits/e1/tracks/internal", "--body", "{}"},
	}
	for _, args := range tests {
		t.Run(strings.Join(args[:2], " "), func(t *testing.T) {
			f, srv := newFakePlay(t)
			res := run(t, srv, args...)
			if res.code != ExitUsage {
				t.Errorf("exit = %d, want %d (stderr %q)", res.code, ExitUsage, res.stderr)
			}
			if len(f.calls) != 0 {
				t.Errorf("made API calls without confirmation: %v", f.calls)
			}
		})
	}
}

func TestUsageErrorsMakeNoRequests(t *testing.T) {
	aab := writeFile(t, "app.aab", "x")
	tests := []struct {
		name string
		args []string
		want string
	}{
		{"wrong extension", []string{"publish", "--aab", "app.zip", "--track", "internal", "--confirm"}, ".aab"},
		{"both artifacts", []string{"publish", "--aab", aab, "--apk", "a.apk", "--track", "internal", "--confirm"}, "not both"},
		{"missing track", []string{"publish", "--aab", aab, "--confirm"}, "--track is required"},
		{"zero rollout on publish", []string{"publish", "--aab", aab, "--track", "production", "--rollout", "0", "--confirm"}, "--rollout"},
		{"zero rollout on create", []string{"releases", "create", "--track", "production", "--version-code", "42", "--rollout=0", "--confirm"}, "--rollout"},
		{"zero rollout on promote", []string{"releases", "promote", "--from", "internal", "--to", "production", "--rollout", "-0", "--dry-run"}, "--rollout"},
		{"NaN rollout", []string{"publish", "--aab", aab, "--track", "production", "--rollout", "NaN", "--confirm"}, "less than 1"},
		{"rollout too high", []string{"publish", "--aab", aab, "--track", "production", "--rollout", "1", "--confirm"}, "less than 1"},
		{"fraction with completed", []string{"publish", "--aab", aab, "--track", "production", "--rollout", "0.5", "--status", "completed", "--confirm"}, "inProgress or halted"},
		{"bad notes", []string{"publish", "--aab", aab, "--track", "internal", "--notes", "no-separator", "--confirm"}, "language=text"},
		{"bad image type", []string{"images", "list", "--language", "en-US", "--type", "banner"}, "--type must be one of"},
		{"unknown flag", []string{"tracks", "list", "--nope"}, "unknown flag"},
		{"unknown subcommand", []string{"tracks", "lst"}, "unknown command"},
		{"positional argument", []string{"tracks", "list", "extra"}, "takes no positional arguments"},
		{"bad output format", []string{"version", "--output", "yaml"}, "unknown output format"},
		{"bad output on publish", []string{"publish", "--aab", aab, "--track", "production", "--confirm", "--output", "yaml"}, "unknown output format"},
		{"empty output on commit", []string{"edits", "commit", "e1", "--confirm", "--output="}, "unknown output format"},
		{"bad output on immediate change", []string{"-o", "yaml", "reviews", "reply", "--review-id", "r1", "--text", "Thanks", "--confirm"}, "unknown output format"},
		{"same tracks", []string{"releases", "promote", "--from", "beta", "--to", "beta", "--confirm"}, "different tracks"},
		{"NaN fraction", []string{"releases", "rollout", "--track", "production", "--fraction", "NaN", "--confirm"}, "less than 1"},
		{"NaN resume", []string{"releases", "resume", "--track", "production", "--fraction", "NaN", "--confirm"}, "less than 1"},
		{"resume fraction out of range", []string{"releases", "resume", "--track", "production", "--fraction", "1.5", "--confirm"}, "less than 1"},
		{"missing notes dir", []string{"publish", "--aab", aab, "--track", "internal", "--notes-dir", "does-not-exist", "--confirm"}, "--notes-dir"},
		{"empty notes path", []string{"publish", "--aab", aab, "--track", "internal", "--notes-dir=", "--confirm"}, "--notes-dir"},
		{"query in api path", []string{"api", "GET", "applications/{package}/reviews?maxResults=5"}, "--query"},
		{"unknown profile", []string{"tracks", "list", "--profile", "wrok"}, `profile "wrok" not found`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, srv := newFakePlay(t)
			res := run(t, srv, tt.args...)
			if res.code != ExitUsage {
				t.Errorf("exit = %d, want %d", res.code, ExitUsage)
			}
			if !strings.Contains(res.stderr, tt.want) {
				t.Errorf("stderr = %q, want it to contain %q", res.stderr, tt.want)
			}
			if len(f.calls) != 0 {
				t.Errorf("made API calls: %v", f.calls)
			}
		})
	}
}

func TestOutputFormatValidatedBeforeCommit(t *testing.T) {
	f, srv := newFakePlay(t)
	s := newSession(t, srv)
	s.extraEnv = map[string]string{EnvOutput: "yaml", EnvPackage: testPkg, auth.EnvAccessToken: "test-token"}
	args := []string{"edits", "commit", "e1", "--confirm"}
	if res := s.run(args...); res.code != ExitUsage || !strings.Contains(res.stderr, "unknown output format") {
		t.Errorf("invalid environment format: exit %d, stderr %q", res.code, res.stderr)
	}
	f.assertCalls()

	// An explicit format still overrides the environment.
	if res := s.run(append(args, "-o", "JSON")...); res.code != ExitOK || res.stdout != "{\"id\":\"e1\"}\n" {
		t.Errorf("valid override: exit %d, stdout %q, stderr %q", res.code, res.stdout, res.stderr)
	}
	f.assertCalls("POST " + editPath + ":commit")
}

func TestReadCommandsUseATemporaryEdit(t *testing.T) {
	f, srv := newFakePlay(t)
	f.on("GET "+editPath+"/tracks", 200, `{"kind":"androidpublisher#tracksListResponse","tracks":[{"track":"production","releases":[{"name":"2.0","versionCodes":["41"],"status":"completed"}]},{"track":"beta"}]}`)

	res := run(t, srv, "tracks", "list")
	if res.code != ExitOK {
		t.Fatalf("exit %d: %s", res.code, res.stderr)
	}
	f.assertCalls("POST "+appPrefix+"/edits", "GET "+editPath+"/tracks", "DELETE "+editPath)
	// JSON output is the API response, compacted, with field order kept.
	want := `{"kind":"androidpublisher#tracksListResponse","tracks":[{"track":"production","releases":[{"name":"2.0","versionCodes":["41"],"status":"completed"}]},{"track":"beta"}]}` + "\n"
	if res.stdout != want {
		t.Errorf("stdout = %q\nwant     %q", res.stdout, want)
	}

	table := run(t, srv, "tracks", "list", "--output", "table")
	for _, want := range []string{"TRACK", "production", "completed", "41", "100%", "2.0", "beta"} {
		if !strings.Contains(table.stdout, want) {
			t.Errorf("table output missing %q:\n%s", want, table.stdout)
		}
	}
}

func TestExplicitEditIsLeftOpen(t *testing.T) {
	f, srv := newFakePlay(t)
	f.on("PATCH "+appPrefix+"/edits/mine/listings/en-US", 200, `{"language":"en-US","title":"New"}`)

	res := run(t, srv, "listings", "update", "--language", "en-US", "--title", "New", "--edit", "mine")
	if res.code != ExitOK {
		t.Fatalf("exit %d: %s", res.code, res.stderr)
	}
	f.assertCalls("PATCH " + appPrefix + "/edits/mine/listings/en-US")
	f.assertBody("PATCH "+appPrefix+"/edits/mine/listings/en-US", `{"title":"New"}`)
}

func TestListingUpdateCreatesALanguage(t *testing.T) {
	const missing = `{"error":{"code":404,"message":"Listing for language 'fr-CA' not found.","status":"NOT_FOUND"}}`
	path := appPrefix + "/edits/mine/listings/fr-CA"
	args := []string{"listings", "update", "--language", "fr-CA", "--title", "Essai", "--edit", "mine"}

	f, srv := newFakePlay(t)
	f.on("PATCH "+path, 404, missing)
	f.on("PUT "+path, 200, `{"language":"fr-CA","title":"Essai"}`)
	res := run(t, srv, args...)
	if res.code != ExitOK || !strings.Contains(res.stderr, "no listing in fr-CA") {
		t.Fatalf("%+v", res)
	}
	f.assertCalls("PATCH "+path, "PUT "+path)
	f.assertBody("PUT "+path, `{"language":"fr-CA","title":"Essai"}`)

	// An edit that is gone answers 404 to both.
	f, srv = newFakePlay(t)
	f.on("PATCH "+path, 404, `{"error":{"code":404,"message":"Edit not found.","status":"NOT_FOUND"}}`)
	f.on("PUT "+path, 404, `{"error":{"code":404,"message":"Edit not found.","status":"NOT_FOUND"}}`)
	if res := run(t, srv, args...); res.code != ExitAPI || !strings.Contains(res.stderr, "Edit not found") || strings.Contains(res.stderr, "no listing") {
		t.Errorf("edit gone: %+v", res)
	}

	// Any other error must not turn into a create.
	f, srv = newFakePlay(t)
	f.on("PATCH "+path, 400, `{"error":{"code":400,"message":"Bad.","status":"INVALID_ARGUMENT"}}`)
	if res := run(t, srv, args...); res.code != ExitAPI {
		t.Errorf("bad request: %+v", res)
	}
	f.assertCalls("PATCH " + path)
}

func TestTracksCreateChecksTheFormFactorPrefix(t *testing.T) {
	for _, tc := range []struct {
		track, formFactor string
		ok                bool
	}{
		{"qa-team", "default", true},
		{"wear:qa", "wear", true},
		{"automotive:qa", "AUTOMOTIVE", true},
		{"qa", "wear", false},
		{"wear:qa", "default", false},
		{"wear:qa", "automotive", false},
	} {
		f, srv := newFakePlay(t)
		path := appPrefix + "/edits/mine/tracks"
		f.on("POST "+path, 200, `{"track":"`+tc.track+`"}`)
		res := run(t, srv, "tracks", "create", "--track", tc.track, "--form-factor", tc.formFactor, "--edit", "mine")
		if tc.ok {
			if res.code != ExitOK {
				t.Errorf("%+v: %+v", tc, res)
			}
			f.assertCalls("POST " + path)
			continue
		}
		if res.code != ExitUsage {
			t.Errorf("%+v: %+v", tc, res)
		}
		f.assertCalls()
	}
}

func TestFailedChangeDiscardsTheEdit(t *testing.T) {
	f, srv := newFakePlay(t)
	f.on("PUT "+editPath+"/tracks/production", 400, `{"error":{"code":400,"message":"Version code 9 has already been used.","status":"INVALID_ARGUMENT"}}`)

	res := run(t, srv, "releases", "create", "--track", "production", "--version-code", "9", "--confirm")
	if res.code != ExitAPI {
		t.Errorf("exit = %d, want %d", res.code, ExitAPI)
	}
	if !strings.Contains(res.stderr, "Version code 9 has already been used.") {
		t.Errorf("stderr = %q", res.stderr)
	}
	f.assertCalls("POST "+appPrefix+"/edits", "PUT "+editPath+"/tracks/production", "DELETE "+editPath)
}

func TestPermissionErrorsExitWithAuthCodeAndHint(t *testing.T) {
	f, srv := newFakePlay(t)
	f.on("POST "+appPrefix+"/edits", 403, `{"error":{"code":403,"message":"The caller does not have permission","status":"PERMISSION_DENIED"}}`)

	res := run(t, srv, "tracks", "list")
	if res.code != ExitAuth {
		t.Errorf("exit = %d, want %d", res.code, ExitAuth)
	}
	if !strings.Contains(res.stderr, "Hint:") || !strings.Contains(res.stderr, "Users and permissions") {
		t.Errorf("stderr = %q", res.stderr)
	}
}

func TestRolloutCommandsSendOnlyTheChangedRelease(t *testing.T) {
	const track = `{"track":"production","releases":[
		{"name":"2.0","versionCodes":["41"],"status":"completed"},
		{"name":"2.1","versionCodes":["42"],"status":"inProgress","userFraction":0.1,"releaseNotes":[{"language":"en-US","text":"Fixes"}]}]}`
	const halted = `{"track":"production","releases":[
		{"name":"2.1","versionCodes":["42"],"status":"halted","userFraction":0.1}]}`
	tests := []struct {
		name    string
		args    []string
		current string
		want    string
	}{
		{"rollout", []string{"releases", "rollout", "--track", "production", "--fraction", "0.5"}, track,
			`{"track":"production","releases":[{"name":"2.1","versionCodes":["42"],"status":"inProgress","userFraction":0.5,"releaseNotes":[{"language":"en-US","text":"Fixes"}]}]}`},
		{"halt", []string{"releases", "halt", "--track", "production"}, track,
			`{"track":"production","releases":[{"name":"2.1","versionCodes":["42"],"status":"halted","userFraction":0.1,"releaseNotes":[{"language":"en-US","text":"Fixes"}]}]}`},
		{"complete", []string{"releases", "complete", "--track", "production"}, track,
			`{"track":"production","releases":[{"name":"2.1","versionCodes":["42"],"status":"completed","releaseNotes":[{"language":"en-US","text":"Fixes"}]}]}`},
		{"resume", []string{"releases", "resume", "--track", "production"}, halted,
			`{"track":"production","releases":[{"name":"2.1","versionCodes":["42"],"status":"inProgress","userFraction":0.1}]}`},
		{"halt a completed release by version code", []string{"releases", "halt", "--track", "production", "--version-code", "41"}, track,
			`{"track":"production","releases":[{"name":"2.0","versionCodes":["41"],"status":"halted"}]}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, srv := newFakePlay(t)
			f.on("GET "+editPath+"/tracks/production", 200, tt.current)
			f.on("PUT "+editPath+"/tracks/production", 200, `{"track":"production"}`)
			res := run(t, srv, append(tt.args, "--confirm")...)
			if res.code != ExitOK {
				t.Fatalf("exit %d: %s", res.code, res.stderr)
			}
			f.assertBody("PUT "+editPath+"/tracks/production", tt.want)
			f.assertCalls("POST "+appPrefix+"/edits", "GET "+editPath+"/tracks/production", "PUT "+editPath+"/tracks/production", "POST "+editPath+":commit")
		})
	}
}

func TestRolloutWithoutStagedReleaseFails(t *testing.T) {
	f, srv := newFakePlay(t)
	f.on("GET "+editPath+"/tracks/production", 200, `{"track":"production","releases":[{"versionCodes":["41"],"status":"completed"}]}`)
	res := run(t, srv, "releases", "rollout", "--track", "production", "--fraction", "0.5", "--confirm")
	if res.code != ExitError || !strings.Contains(res.stderr, "no inProgress release") {
		t.Errorf("exit %d, stderr %q", res.code, res.stderr)
	}
	f.assertCalls("POST "+appPrefix+"/edits", "GET "+editPath+"/tracks/production", "DELETE "+editPath)
}

func TestPromoteCarriesNotesAndName(t *testing.T) {
	f, srv := newFakePlay(t)
	f.on("GET "+editPath+"/tracks/internal", 200, `{"track":"internal","releases":[
		{"name":"2.0","versionCodes":["41"],"status":"completed"},
		{"name":"2.1","versionCodes":["42"],"status":"completed","releaseNotes":[{"language":"en-US","text":"Fixes"}]}]}`)
	f.on("PUT "+editPath+"/tracks/production", 200, `{"track":"production"}`)

	res := run(t, srv, "releases", "promote", "--from", "internal", "--to", "production", "--rollout", "0.05", "--confirm")
	if res.code != ExitOK {
		t.Fatalf("exit %d: %s", res.code, res.stderr)
	}
	f.assertBody("PUT "+editPath+"/tracks/production", `{"track":"production","releases":[{
		"name":"2.1","versionCodes":["42"],"status":"inProgress","userFraction":0.05,
		"releaseNotes":[{"language":"en-US","text":"Fixes"}]}]}`)
	// The review to watch is the destination track's.
	if !strings.Contains(res.stderr, "playship releases status --track production") {
		t.Errorf("stderr = %q", res.stderr)
	}
}

func TestCommitOptions(t *testing.T) {
	f, srv := newFakePlay(t)
	f.on("PUT "+editPath+"/tracks/internal", 200, `{}`)
	res := run(t, srv, "releases", "create", "--track", "internal", "--version-code", "7,8",
		"--changes-not-sent-for-review", "--error-if-in-review", "--confirm")
	if res.code != ExitOK {
		t.Fatalf("exit %d: %s", res.code, res.stderr)
	}
	f.assertBody("PUT "+editPath+"/tracks/internal", `{"track":"internal","releases":[{"status":"completed","versionCodes":["7","8"]}]}`)
	if last := f.calls[len(f.calls)-1]; last != "POST "+editPath+":commit?changesInReviewBehavior=ERROR_IF_IN_REVIEW&changesNotSentForReview=true" {
		t.Errorf("commit call = %s", last)
	}
}

func TestReleasesStatusDoesNotOpenAnEdit(t *testing.T) {
	f, srv := newFakePlay(t)
	f.on("GET "+appPrefix+"/tracks/production/releases", 200, `{"releases":[{"releaseName":"2.1","track":"production","releaseLifecycleState":"RELEASE_LIFECYCLE_STATE_IN_REVIEW","activeArtifacts":[{"versionCode":42}]}]}`)
	res := run(t, srv, "releases", "status", "--output", "table")
	if res.code != ExitOK {
		t.Fatalf("exit %d: %s", res.code, res.stderr)
	}
	f.assertCalls("GET " + appPrefix + "/tracks/production/releases")
	if !strings.Contains(res.stdout, "IN_REVIEW") || !strings.Contains(res.stdout, "42") {
		t.Errorf("stdout = %s", res.stdout)
	}
}

// Google Play has returned an empty release list for a track that had a
// completed release, so an empty list is explained rather than shown bare.
func TestReleasesStatusExplainsAnEmptyList(t *testing.T) {
	for _, body := range []string{`{}`, `{"releases":[]}`, ``} {
		f, srv := newFakePlay(t)
		f.on("GET "+appPrefix+"/tracks/beta/releases", 200, body)
		res := run(t, srv, "releases", "status", "--track", "beta")
		if res.code != ExitOK {
			t.Fatalf("body %q: exit %d: %s", body, res.code, res.stderr)
		}
		if !strings.Contains(res.stderr, `no releases on track "beta"`) || !strings.Contains(res.stderr, "playship tracks list") {
			t.Errorf("body %q: stderr = %q", body, res.stderr)
		}
	}

	f, srv := newFakePlay(t)
	f.on("GET "+appPrefix+"/tracks/production/releases", 200, `{"releases":[{"releaseName":"2.1","releaseLifecycleState":"RELEASE_LIFECYCLE_STATE_PUBLISHED"}]}`)
	if res := run(t, srv, "releases", "status"); res.stderr != "" {
		t.Errorf("a track with releases gets no note: stderr = %q", res.stderr)
	}
}

func TestMetadataPullAndPush(t *testing.T) {
	f, srv := newFakePlay(t)
	f.on("GET "+editPath+"/listings", 200, `{"listings":[{"language":"en-US","title":"My App","shortDescription":"Short","fullDescription":"Full\ntext","video":""}]}`)
	dir := t.TempDir()

	res := run(t, srv, "metadata", "pull", "--dir", dir)
	if res.code != ExitOK {
		t.Fatalf("pull exit %d: %s", res.code, res.stderr)
	}
	got, err := os.ReadFile(filepath.Join(dir, "en-US", "full_description.txt"))
	if err != nil || string(got) != "Full\ntext\n" {
		t.Errorf("full_description.txt = %q, %v", got, err)
	}

	// Change one field, add a new language, and push.
	if err := os.WriteFile(filepath.Join(dir, "en-US", "title.txt"), []byte("Renamed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, file := range []string{"short_description.txt", "full_description.txt", "video.txt"} {
		os.Remove(filepath.Join(dir, "en-US", file))
	}
	if err := os.MkdirAll(filepath.Join(dir, "de-DE"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "de-DE", "title.txt"), []byte("Meine App"), 0o644); err != nil {
		t.Fatal(err)
	}
	f.calls = nil
	f.on("PATCH "+editPath+"/listings/en-US", 200, `{"language":"en-US","title":"Renamed"}`)
	f.on("PUT "+editPath+"/listings/de-DE", 200, `{"language":"de-DE","title":"Meine App"}`)

	res = run(t, srv, "metadata", "push", "--dir", dir, "--confirm")
	if res.code != ExitOK {
		t.Fatalf("push exit %d: %s", res.code, res.stderr)
	}
	f.assertCalls(
		"POST "+appPrefix+"/edits",
		"GET "+editPath+"/listings",
		"PUT "+editPath+"/listings/de-DE",
		"PATCH "+editPath+"/listings/en-US",
		"POST "+editPath+":commit",
	)
	f.assertBody("PATCH "+editPath+"/listings/en-US", `{"title":"Renamed"}`)
	f.assertBody("PUT "+editPath+"/listings/de-DE", `{"language":"de-DE","title":"Meine App"}`)
}

func TestImagesUploadReplace(t *testing.T) {
	f, srv := newFakePlay(t)
	base := editPath + "/listings/en-US/phoneScreenshots"
	f.on("DELETE "+base, 200, `{"deleted":[]}`)
	f.on("POST /upload"+base, 200, `{"image":{"id":"img1","sha256":"s","url":"https://example.invalid/1"}}`)
	shot := writeFile(t, "1.png", "png-bytes")

	res := run(t, srv, "images", "upload", "--language", "en-US", "--type", "phoneScreenshots", "--file", shot, "--replace", "--ai-generated=false", "--confirm")
	if res.code != ExitOK {
		t.Fatalf("exit %d: %s", res.code, res.stderr)
	}
	f.assertCalls(
		"POST "+appPrefix+"/edits",
		"DELETE "+base,
		"POST /upload"+base+"?aiGeneratedState=aiGeneratedStateNotAiGenerated&uploadType=media",
		"POST "+editPath+":commit",
	)
	if !strings.Contains(res.stdout, `"id":"img1"`) {
		t.Errorf("stdout = %s", res.stdout)
	}
}

func TestReviewsPaginate(t *testing.T) {
	f, srv := newFakePlay(t)
	f.on("GET "+appPrefix+"/reviews", 200, `{"reviews":[{"reviewId":"r1"}],"tokenPagination":{"nextPageToken":"p2"}}`)
	f.on("GET "+appPrefix+"/reviews?token=p2", 200, `{"reviews":[{"reviewId":"r2"}]}`)

	res := run(t, srv, "reviews", "list", "--paginate")
	if res.code != ExitOK {
		t.Fatalf("exit %d: %s", res.code, res.stderr)
	}
	if want := `{"reviews":[{"reviewId":"r1"},{"reviewId":"r2"}]}` + "\n"; res.stdout != want {
		t.Errorf("stdout = %q, want %q", res.stdout, want)
	}
	f.assertCalls("GET "+appPrefix+"/reviews", "GET "+appPrefix+"/reviews?token=p2")
}

func TestReviewsReply(t *testing.T) {
	f, srv := newFakePlay(t)
	f.on("POST "+appPrefix+"/reviews/r1:reply", 200, `{"result":{"replyText":"Thanks"}}`)
	res := run(t, srv, "reviews", "reply", "--review-id", "r1", "--text", "Thanks", "--confirm")
	if res.code != ExitOK {
		t.Fatalf("exit %d: %s", res.code, res.stderr)
	}
	f.assertBody("POST "+appPrefix+"/reviews/r1:reply", `{"replyText":"Thanks"}`)
}

func TestInternalSharingUpload(t *testing.T) {
	f, srv := newFakePlay(t)
	route := "/upload/androidpublisher/v3/applications/internalappsharing/" + testPkg + "/artifacts/apk"
	f.on("POST "+route, 200, `{"downloadUrl":"https://play.google.com/apps/test/x"}`)
	apk := writeFile(t, "app.apk", "apk")
	res := run(t, srv, "internal-sharing", "upload", "--apk", apk, "--confirm")
	if res.code != ExitOK {
		t.Fatalf("exit %d: %s", res.code, res.stderr)
	}
	f.assertCalls("POST " + route + "?uploadType=media")
}

// Internal sharing has no dry run, and says so instead of cobra's
// "unknown flag".
func TestInternalSharingExplainsThereIsNoDryRun(t *testing.T) {
	f, srv := newFakePlay(t)
	aab := writeFile(t, "app.aab", "x")
	for _, args := range [][]string{
		{"internal-sharing", "upload", "--aab", aab, "--dry-run"},
		{"internal-sharing", "upload", "--aab", aab, "--dry-run", "--confirm"},
	} {
		res := run(t, srv, args...)
		if res.code != ExitUsage {
			t.Errorf("%v: exit = %d, want %d", args, res.code, ExitUsage)
		}
		if !strings.Contains(res.stderr, "internal sharing has no dry run") || !strings.Contains(res.stderr, "pass --confirm") {
			t.Errorf("%v: stderr = %q", args, res.stderr)
		}
	}
	f.assertCalls()
}

func TestInternalSharingExplainsTermsNotAccepted(t *testing.T) {
	f, srv := newFakePlay(t)
	route := "/upload/androidpublisher/v3/applications/internalappsharing/" + testPkg + "/artifacts/bundle"
	f.on("POST "+route, 400, `{"error":{"code":400,"message":"UploadException: TOS_NOT_ACCEPTED [[]] (`+testPkg+`)","status":"FAILED_PRECONDITION"}}`)
	aab := writeFile(t, "app.aab", "x")
	res := run(t, srv, "internal-sharing", "upload", "--aab", aab, "--confirm")
	if res.code != ExitAPI {
		t.Errorf("exit = %d, want %d", res.code, ExitAPI)
	}
	for _, want := range []string{"TOS_NOT_ACCEPTED", "Hint:", "Internal app sharing in Play Console", "accepts the terms"} {
		if !strings.Contains(res.stderr, want) {
			t.Errorf("stderr lacks %q: %q", want, res.stderr)
		}
	}
}

// Google Play refuses a staged rollout as the first release on a track, but
// only once the change has been sent; playship reads the track first and
// stops before uploading anything.
func TestStagedFirstReleaseIsRefusedEarly(t *testing.T) {
	aab := writeFile(t, "app.aab", "x")
	tests := []struct {
		name  string
		args  []string
		calls []string
	}{
		{"releases create", []string{"releases", "create", "--track", "beta", "--version-code", "21", "--rollout", "0.2", "--dry-run"},
			[]string{"POST " + appPrefix + "/edits", "GET " + editPath + "/tracks/beta", "DELETE " + editPath}},
		{"publish", []string{"publish", "--aab", aab, "--track", "beta", "--rollout", "0.2", "--confirm"},
			[]string{"POST " + appPrefix + "/edits", "GET " + editPath + "/tracks/beta", "DELETE " + editPath}},
		{"releases promote", []string{"releases", "promote", "--from", "internal", "--to", "beta", "--rollout", "0.2", "--confirm"},
			[]string{"POST " + appPrefix + "/edits", "GET " + editPath + "/tracks/internal", "GET " + editPath + "/tracks/beta", "DELETE " + editPath}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, srv := newFakePlay(t)
			f.on("GET "+editPath+"/tracks/beta", 200, `{"track":"beta"}`)
			f.on("GET "+editPath+"/tracks/internal", 200, `{"track":"internal","releases":[{"status":"completed","versionCodes":["21"]}]}`)
			res := run(t, srv, tt.args...)
			if res.code != ExitUsage {
				t.Errorf("exit = %d, want %d (%s)", res.code, ExitUsage, res.stderr)
			}
			if !strings.Contains(res.stderr, `the first release on track "beta" cannot be staged`) {
				t.Errorf("stderr = %q", res.stderr)
			}
			f.assertCalls(tt.calls...)
		})
	}
}

// Only a staged rollout reads the track, and one that has releases goes ahead.
func TestStagedReleaseOnATrackWithReleases(t *testing.T) {
	f, srv := newFakePlay(t)
	f.on("GET "+editPath+"/tracks/beta", 200, `{"track":"beta","releases":[{"status":"completed","versionCodes":["20"]}]}`)
	f.on("PUT "+editPath+"/tracks/beta", 200, `{"track":"beta"}`)
	res := run(t, srv, "releases", "create", "--track", "beta", "--version-code", "21", "--rollout", "0.2", "--confirm")
	if res.code != ExitOK {
		t.Fatalf("exit %d: %s", res.code, res.stderr)
	}
	f.assertCalls("POST "+appPrefix+"/edits", "GET "+editPath+"/tracks/beta", "PUT "+editPath+"/tracks/beta", "POST "+editPath+":commit")

	f.calls = nil
	res = run(t, srv, "releases", "create", "--track", "beta", "--version-code", "21", "--confirm")
	if res.code != ExitOK {
		t.Fatalf("exit %d: %s", res.code, res.stderr)
	}
	f.assertCalls("POST "+appPrefix+"/edits", "PUT "+editPath+"/tracks/beta", "POST "+editPath+":commit")
}

func TestAPICommand(t *testing.T) {
	f, srv := newFakePlay(t)
	f.on("GET "+appPrefix+"/subscriptions", 200, `{"subscriptions":[]}`)
	res := run(t, srv, "api", "get", "applications/{package}/subscriptions", "--query", "pageSize=5", "--pretty")
	if res.code != ExitOK {
		t.Fatalf("exit %d: %s", res.code, res.stderr)
	}
	f.assertCalls("GET " + appPrefix + "/subscriptions?pageSize=5")
	if want := "{\n  \"subscriptions\": []\n}\n"; res.stdout != want {
		t.Errorf("stdout = %q, want %q", res.stdout, want)
	}
}

func TestMissingPackageIsAUsageError(t *testing.T) {
	_, srv := newFakePlay(t)
	t.Setenv(EnvPackage, "")
	// run() sets EnvPackage, so call Run directly with it cleared.
	t.Setenv(config.EnvPath, filepath.Join(t.TempDir(), "config.json"))
	t.Setenv(auth.EnvAccessToken, "test-token")
	t.Setenv(EnvBaseURL, srv.URL)
	var out, errOut bytes.Buffer
	code := Run(context.Background(), "test", Streams{Out: &out, Err: &errOut, Keychain: keychain.NewMemory()}, []string{"tracks", "list"})
	if code != ExitUsage || !strings.Contains(errOut.String(), "no package name") {
		t.Errorf("exit %d, stderr %q", code, errOut.String())
	}
}

func TestAuthLoginSavesProfileWithoutKeyMaterial(t *testing.T) {
	key := writeFile(t, "key.json", `{"type":"service_account","client_email":"ci@example.iam.gserviceaccount.com","project_id":"proj","private_key":"SECRET"}`)
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	env := func() {
		t.Setenv(config.EnvPath, cfgPath)
		t.Setenv(auth.EnvAccessToken, "")
		t.Setenv(auth.EnvServiceAccountJSON, "")
		t.Setenv(auth.EnvServiceAccountPath, "")
		t.Setenv(auth.EnvKeyCommand, "")
		t.Setenv(EnvPackage, "")
		t.Setenv(EnvProfile, "")
		t.Setenv(EnvOutput, "")
		t.Setenv(EnvBaseURL, "http://127.0.0.1:1")
	}
	exec := func(args ...string) result {
		env()
		var out, errOut bytes.Buffer
		code := Run(context.Background(), "test", Streams{Out: &out, Err: &errOut, Keychain: keychain.NewMemory()}, args)
		return result{code, out.String(), errOut.String()}
	}

	res := exec("auth", "login", "--service-account", key, "--package", testPkg, "--name", "ci", "--skip-validation")
	if res.code != ExitOK {
		t.Fatalf("login exit %d: %s", res.code, res.stderr)
	}
	saved, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(saved), "SECRET") {
		t.Errorf("config contains key material: %s", saved)
	}
	var stored config.Config
	if err := json.Unmarshal(saved, &stored); err != nil {
		t.Fatal(err)
	}
	if p := stored.Profiles["ci"]; p.ServiceAccount != key || p.Package != testPkg || stored.DefaultProfile != "ci" {
		t.Errorf("config = %s", saved)
	}

	res = exec("auth", "status")
	if res.code != ExitOK {
		t.Fatalf("status exit %d: %s", res.code, res.stderr)
	}
	for _, want := range []string{`"source":"profile"`, `"profile":"ci"`, `"client_email":"ci@example.iam.gserviceaccount.com"`, `"package":"` + testPkg + `"`} {
		if !strings.Contains(res.stdout, want) {
			t.Errorf("status output missing %s: %s", want, res.stdout)
		}
	}
	if strings.Contains(res.stdout, "SECRET") {
		t.Errorf("status leaked key material: %s", res.stdout)
	}

	res = exec("auth", "logout", "--name", "ci")
	if res.code != ExitOK {
		t.Fatalf("logout exit %d: %s", res.code, res.stderr)
	}
	// Check the saved config, not `auth status`: with no profile, status
	// falls back to whatever Google credentials the machine has installed.
	res = exec("auth", "list")
	if res.code != ExitOK || strings.TrimSpace(res.stdout) != `{"profiles":[]}` {
		t.Errorf("list after logout: exit %d, stdout %q", res.code, res.stdout)
	}
}

func TestAuthLoginRejectsNonCredentialFile(t *testing.T) {
	notKey := writeFile(t, "key.json", `{"hello":"world"}`)
	res := run(t, nil, "auth", "login", "--service-account", notKey, "--skip-validation")
	if res.code != ExitUsage {
		t.Errorf("exit = %d, want %d (%s)", res.code, ExitUsage, res.stderr)
	}
}

// The version code is only known after the upload, so release notes stored
// per version code must be looked up then, not during flag validation.
func TestPublishReadsNotesForTheUploadedVersionCode(t *testing.T) {
	f, srv := newFakePlay(t)
	f.on("POST /upload"+editPath+"/bundles", 200, `{"versionCode":42}`)
	f.on("PUT "+editPath+"/tracks/internal", 200, `{"track":"internal"}`)
	aab := writeFile(t, "app.aab", "x")
	notes := t.TempDir()
	for name, text := range map[string]string{"42.txt": "Notes for 42", "41.txt": "Old notes"} {
		path := filepath.Join(notes, "en-US", "changelogs", name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	res := run(t, srv, "publish", "--aab", aab, "--track", "internal", "--notes-dir", notes, "--confirm")
	if res.code != ExitOK {
		t.Fatalf("exit %d: %s", res.code, res.stderr)
	}
	f.assertBody("PUT "+editPath+"/tracks/internal", `{"track":"internal","releases":[{"status":"completed","versionCodes":["42"],
		"releaseNotes":[{"language":"en-US","text":"Notes for 42"}]}]}`)
}

func TestAuthStatusValidate(t *testing.T) {
	t.Run("an access token cannot be vouched for without an app", func(t *testing.T) {
		f, srv := newFakePlay(t)
		res := runPkg(t, srv, "", "auth", "status", "--validate")
		if res.code != ExitUsage || strings.Contains(res.stdout, "token_valid") {
			t.Errorf("exit %d, stdout %q, stderr %q", res.code, res.stdout, res.stderr)
		}
		if len(f.calls) != 0 {
			t.Errorf("made API calls: %v", f.calls)
		}
	})
	t.Run("validity comes from a real API call", func(t *testing.T) {
		f, srv := newFakePlay(t)
		f.on("GET "+appPrefix+"/deviceTierConfigs", 200, `{}`)
		res := run(t, srv, "auth", "status", "--validate")
		if res.code != ExitOK || !strings.Contains(res.stdout, `"token_valid":true`) || !strings.Contains(res.stdout, `"app_access":true`) {
			t.Errorf("exit %d, stdout %q, stderr %q", res.code, res.stdout, res.stderr)
		}
		// Validation must not spend the small quota for listing releases.
		f.assertCalls("GET " + appPrefix + "/deviceTierConfigs?pageSize=1")
	})
	t.Run("a proxy error in a successful response does not validate a token", func(t *testing.T) {
		f, srv := newFakePlay(t)
		f.on("GET "+appPrefix+"/deviceTierConfigs", 200, `{"error":"sensitive-value"}`)
		res := run(t, srv, "auth", "status", "--validate")
		if res.code != ExitError || strings.Contains(res.stdout, "token_valid") || strings.Contains(res.stderr, "sensitive-value") {
			t.Errorf("unexpected response: %+v", res)
		}
		f.assertCalls("GET " + appPrefix + "/deviceTierConfigs?pageSize=1")
	})
	t.Run("a rejected token is an auth error", func(t *testing.T) {
		f, srv := newFakePlay(t)
		f.on("GET "+appPrefix+"/deviceTierConfigs", 401, `{"error":{"code":401,"message":"Invalid Credentials","status":"UNAUTHENTICATED"}}`)
		res := run(t, srv, "auth", "status", "--validate")
		if res.code != ExitAuth || strings.Contains(res.stdout, "token_valid") {
			t.Errorf("exit %d, stdout %q", res.code, res.stdout)
		}
	})
}

func TestMetadataPullRejectsUnsafeLanguage(t *testing.T) {
	f, srv := newFakePlay(t)
	f.on("GET "+editPath+"/listings", 200, `{"listings":[{"language":"en-US","title":"First"},{"language":"../escape","title":"x"}]}`)
	parent := t.TempDir()
	dir := filepath.Join(parent, "metadata")

	res := run(t, srv, "metadata", "pull", "--dir", dir)
	if res.code == ExitOK || !strings.Contains(res.stderr, "not a valid language tag") {
		t.Errorf("exit %d, stderr %q", res.code, res.stderr)
	}
	if _, err := os.Stat(filepath.Join(parent, "escape")); err == nil {
		t.Error("wrote outside the metadata directory")
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Error("wrote earlier languages before validating the whole response")
	}
}

// A missing declaration in Play Console is answered with 403, and its
// message mentions permissions. Other tools reported it as a problem with
// the service account, which cost their users hours. It is a rejected
// change: exit code 4, and a hint that points at the declaration.
func TestMissingDeclarationIsNotReportedAsAPermissionProblem(t *testing.T) {
	f, srv := newFakePlay(t)
	f.on("POST "+editPath+":validate", 403, `{"error":{"code":403,"message":"You must let us know whether your app uses any Foreground Service permissions.","status":"PERMISSION_DENIED"}}`)
	f.on("GET "+editPath+"/tracks/production", 200, `{"track":"production","releases":[]}`)
	f.on("PUT "+editPath+"/tracks/production", 200, `{"track":"production"}`)

	res := run(t, srv, "releases", "create", "--track", "production", "--version-code", "9", "--dry-run")
	if res.code != ExitAPI {
		t.Errorf("exit = %d, want %d", res.code, ExitAPI)
	}
	if !strings.Contains(res.stderr, "Foreground Service permissions") || !strings.Contains(res.stderr, "Policy > App content") {
		t.Errorf("stderr = %q", res.stderr)
	}
	if strings.Contains(res.stderr, "Users and permissions") {
		t.Errorf("stderr blames the account: %q", res.stderr)
	}
}

// Seen against the real API: re-uploading a build is answered with 403
// PERMISSION_DENIED. That is a rejected upload, not an access problem.
func TestRejectedUploadIsNotReportedAsAPermissionProblem(t *testing.T) {
	f, srv := newFakePlay(t)
	f.on("POST /upload"+editPath+"/bundles", 403, `{"error":{"code":403,"message":"Version code 19 has already been used.","status":"PERMISSION_DENIED"}}`)
	aab := writeFile(t, "app.aab", "x")

	res := run(t, srv, "publish", "--aab", aab, "--track", "internal", "--dry-run")
	if res.code != ExitAPI {
		t.Errorf("exit = %d, want %d", res.code, ExitAPI)
	}
	if !strings.Contains(res.stderr, "Version code 19 has already been used.") || !strings.Contains(res.stderr, "version code higher") {
		t.Errorf("stderr = %q", res.stderr)
	}
	if strings.Contains(res.stderr, "Users and permissions") {
		t.Errorf("stderr blames permissions: %q", res.stderr)
	}
	f.assertCalls("POST "+appPrefix+"/edits", "POST /upload"+editPath+"/bundles?uploadType=media", "DELETE "+editPath)
}

// session runs several commands against one config file and one keychain,
// authenticating as a service account whose token endpoint is the fake
// server, so the whole credential path is exercised without Google.
type session struct {
	t   *testing.T
	srv *httptest.Server
	cfg string
	kc  keychain.Store
	// extraEnv is set after the environment has been cleared.
	extraEnv map[string]string
}

func newSession(t *testing.T, srv *httptest.Server) *session {
	t.Helper()
	return &session{t: t, srv: srv, cfg: filepath.Join(t.TempDir(), "config.json"), kc: keychain.NewMemory()}
}

func (s *session) run(args ...string) result {
	s.t.Helper()
	for _, name := range []string{auth.EnvAccessToken, auth.EnvServiceAccountJSON, auth.EnvServiceAccountPath, auth.EnvKeyCommand,
		EnvPackage, EnvOutput, EnvProfile, EnvDebug, EnvPolicy, EnvReportsBucket, "GOOGLE_APPLICATION_CREDENTIALS"} {
		s.t.Setenv(name, "")
	}
	s.t.Setenv(config.EnvPath, s.cfg)
	s.t.Setenv(EnvBaseURL, s.srv.URL)
	s.t.Setenv(EnvReportingBaseURL, s.srv.URL)
	s.t.Setenv(EnvStorageBaseURL, s.srv.URL)
	for name, value := range s.extraEnv {
		s.t.Setenv(name, value)
	}
	var out, errOut bytes.Buffer
	code := Run(context.Background(), "test", Streams{In: strings.NewReader(""), Out: &out, Err: &errOut, Keychain: s.kc}, args)
	return result{code, out.String(), errOut.String()}
}

// writeServiceAccountKey writes a working key file whose tokens come from
// the fake server. The key is generated for the test.
func writeServiceAccountKey(t *testing.T, srv *httptest.Server) string {
	t.Helper()
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.MarshalIndent(map[string]string{
		"type":         "service_account",
		"project_id":   "test-project",
		"client_email": "ci@test-project.iam.gserviceaccount.com",
		"private_key":  string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})),
		"token_uri":    srv.URL + "/token",
	}, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	return writeFile(t, "key.json", string(data))
}

func TestKeychainProfile(t *testing.T) {
	f, srv := newFakePlay(t)
	f.on("GET "+appPrefix+"/deviceTierConfigs", 200, `{}`)
	f.on("GET "+editPath+"/tracks", 200, `{"tracks":[]}`)
	s := newSession(t, srv)
	kc := s.kc.(*keychain.Memory)
	key := writeServiceAccountKey(t, srv)

	res := s.run("auth", "login", "--service-account", key, "--keychain", "--package", testPkg)
	if res.code != ExitOK {
		t.Fatalf("login exit %d: %s", res.code, res.stderr)
	}
	for _, want := range []string{`"storage":"keychain"`, `"validated":true`, `"client_email":"ci@test-project.iam.gserviceaccount.com"`} {
		if !strings.Contains(res.stdout, want) {
			t.Errorf("login output missing %s: %s", want, res.stdout)
		}
	}
	if strings.Contains(res.stdout, "service_account") {
		t.Errorf("a keychain profile must not record a file path: %s", res.stdout)
	}

	// The config points at the keychain and holds no path and no key.
	saved, err := os.ReadFile(s.cfg)
	if err != nil {
		t.Fatal(err)
	}
	var stored config.Config
	if err := json.Unmarshal(saved, &stored); err != nil {
		t.Fatal(err)
	}
	if p := stored.Profiles["default"]; !p.Keychain || p.ServiceAccount != "" || p.Package != testPkg {
		t.Errorf("config = %s", saved)
	}
	if strings.Contains(string(saved), "PRIVATE KEY") {
		t.Errorf("config contains key material: %s", saved)
	}
	item, err := kc.Get("default")
	if err != nil || !json.Valid(item) || !strings.Contains(string(item), "PRIVATE KEY") {
		t.Fatalf("keychain item: %d bytes, err %v", len(item), err)
	}

	// The key file is no longer needed.
	if err := os.Remove(key); err != nil {
		t.Fatal(err)
	}
	f.calls = nil
	res = s.run("tracks", "list")
	if res.code != ExitOK {
		t.Fatalf("tracks list exit %d: %s", res.code, res.stderr)
	}
	f.assertCalls("POST /token", "POST "+appPrefix+"/edits", "GET "+editPath+"/tracks", "DELETE "+editPath)

	res = s.run("auth", "status")
	if res.code != ExitOK || !strings.Contains(res.stdout, `"storage":"keychain"`) || strings.Contains(res.stdout, "PRIVATE KEY") {
		t.Errorf("status exit %d: %s", res.code, res.stdout)
	}
	res = s.run("auth", "list", "--output", "table")
	if !strings.Contains(res.stdout, "keychain") {
		t.Errorf("list output: %s", res.stdout)
	}

	// Logging out removes the key from the keychain.
	if res = s.run("auth", "logout"); res.code != ExitOK {
		t.Fatalf("logout exit %d: %s", res.code, res.stderr)
	}
	if kc.Accounts() != 0 {
		t.Error("logout left the key in the keychain")
	}
}

func TestKeychainLoginStoresNothingWhenTheKeyDoesNotWork(t *testing.T) {
	f, srv := newFakePlay(t)
	f.on("POST /token", 401, `{"error":"invalid_grant","error_description":"Invalid JWT Signature."}`)
	s := newSession(t, srv)
	key := writeServiceAccountKey(t, srv)

	res := s.run("auth", "login", "--service-account", key, "--keychain")
	if res.code != ExitAuth {
		t.Errorf("exit = %d, want %d (%s)", res.code, ExitAuth, res.stderr)
	}
	if s.kc.(*keychain.Memory).Accounts() != 0 {
		t.Error("a key that failed validation was stored in the keychain")
	}
	if _, err := os.Stat(s.cfg); err == nil {
		t.Error("a profile was saved for a key that failed validation")
	}
}

func TestSwitchingAProfileAwayFromTheKeychainRemovesTheItem(t *testing.T) {
	_, srv := newFakePlay(t)
	s := newSession(t, srv)
	key := writeServiceAccountKey(t, srv)
	if res := s.run("auth", "login", "--service-account", key, "--keychain", "--skip-validation"); res.code != ExitOK {
		t.Fatalf("exit %d: %s", res.code, res.stderr)
	}
	if res := s.run("auth", "login", "--service-account", key, "--skip-validation"); res.code != ExitOK {
		t.Fatalf("exit %d: %s", res.code, res.stderr)
	}
	if s.kc.(*keychain.Memory).Accounts() != 0 {
		t.Error("the old keychain item was left behind")
	}
}

type unsupportedKeychain struct{}

func (unsupportedKeychain) Set(string, []byte) error   { return keychain.ErrUnsupported }
func (unsupportedKeychain) Get(string) ([]byte, error) { return nil, keychain.ErrUnsupported }
func (unsupportedKeychain) Delete(string) error        { return keychain.ErrUnsupported }

func TestKeychainLoginUsageErrors(t *testing.T) {
	_, srv := newFakePlay(t)
	key := writeServiceAccountKey(t, srv)
	tests := []struct {
		name string
		kc   keychain.Store
		args []string
		want string
	}{
		{"unsafe profile name", keychain.NewMemory(), []string{"auth", "login", "--service-account", key, "--keychain", "--name", "my profile", "--skip-validation"}, "cannot be used with the keychain"},
		{"platform without a keychain", unsupportedKeychain{}, []string{"auth", "login", "--service-account", key, "--keychain", "--skip-validation"}, "--keychain cannot be used here"},
		{"key command with a file", keychain.NewMemory(), []string{"auth", "login", "--service-account", key, "--key-command", "cat x"}, "cannot be combined"},
		{"key command with keychain", keychain.NewMemory(), []string{"auth", "login", "--keychain", "--key-command", "cat x"}, "cannot be combined"},
		{"nothing given", keychain.NewMemory(), []string{"auth", "login"}, "--service-account is required"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newSession(t, srv)
			s.kc = tt.kc
			res := s.run(tt.args...)
			if res.code != ExitUsage || !strings.Contains(res.stderr, tt.want) {
				t.Errorf("exit %d, stderr %q; want exit %d containing %q", res.code, res.stderr, ExitUsage, tt.want)
			}
			if _, err := os.Stat(s.cfg); !errors.Is(err, os.ErrNotExist) {
				t.Error("a profile was saved despite the error")
			}
		})
	}
}

func TestKeyCommandProfile(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the test command is written for a POSIX shell")
	}
	f, srv := newFakePlay(t)
	f.on("GET "+appPrefix+"/deviceTierConfigs", 200, `{}`)
	f.on("GET "+editPath+"/tracks", 200, `{"tracks":[]}`)
	s := newSession(t, srv)
	key := writeServiceAccountKey(t, srv)
	command := "cat '" + key + "'"

	res := s.run("auth", "login", "--key-command", command, "--package", testPkg)
	if res.code != ExitOK {
		t.Fatalf("login exit %d: %s", res.code, res.stderr)
	}
	if !strings.Contains(res.stdout, `"storage":"command"`) || !strings.Contains(res.stdout, "ci@test-project.iam.gserviceaccount.com") {
		t.Errorf("login output: %s", res.stdout)
	}
	if res = s.run("tracks", "list"); res.code != ExitOK {
		t.Fatalf("tracks list exit %d: %s", res.code, res.stderr)
	}
	res = s.run("auth", "status")
	if !strings.Contains(res.stdout, `"storage":"command"`) {
		t.Errorf("status output: %s", res.stdout)
	}

	// A command that stops working is an auth error that names the profile
	// and shows the command's own message.
	if err := os.Remove(key); err != nil {
		t.Fatal(err)
	}
	res = s.run("tracks", "list")
	if res.code != ExitAuth || !strings.Contains(res.stderr, `profile "default"`) || !strings.Contains(res.stderr, "No such file") {
		t.Errorf("exit %d, stderr %q", res.code, res.stderr)
	}
}

// wait runs `releases wait` with a sleep that returns at once and records
// how long the command asked to pause.
func wait(t *testing.T, srv *httptest.Server, args ...string) (result, []time.Duration) {
	t.Helper()
	var sleeps []time.Duration
	streams := Streams{Sleep: func(_ context.Context, d time.Duration) error {
		sleeps = append(sleeps, d)
		return nil
	}}
	res := runStreams(t, srv, testPkg, streams, append([]string{"releases", "wait"}, args...)...)
	return res, sleeps
}

func summaries(releases ...string) string {
	return `{"releases":[` + strings.Join(releases, ",") + `]}`
}

func summary(name, state string, versionCode int) string {
	return fmt.Sprintf(`{"releaseName":%q,"track":"production","releaseLifecycleState":"RELEASE_LIFECYCLE_STATE_%s","activeArtifacts":[{"versionCode":%d}]}`, name, state, versionCode)
}

const releasesRoute = "GET " + appPrefix + "/tracks/production/releases"

func TestReleasesWaitUntilPublished(t *testing.T) {
	f, srv := newFakePlay(t)
	f.then(releasesRoute, 200, summaries(summary("2.1", "IN_REVIEW", 42)))
	f.then(releasesRoute, 200, summaries(summary("2.1", "IN_REVIEW", 42)))
	f.then(releasesRoute, 200, summaries(summary("2.1", "PUBLISHED", 42)))

	res, sleeps := wait(t, srv)
	if res.code != ExitOK {
		t.Fatalf("exit %d: %s", res.code, res.stderr)
	}
	if want := summary("2.1", "PUBLISHED", 42) + "\n"; res.stdout != want {
		t.Errorf("stdout = %q\nwant     %q", res.stdout, want)
	}
	if len(f.calls) != 3 || len(sleeps) != 2 || sleeps[0] != 5*time.Minute {
		t.Errorf("calls = %d, sleeps = %v; want 3 checks five minutes apart", len(f.calls), sleeps)
	}
	// The state is reported when it changes, not on every check.
	if n := strings.Count(res.stderr, "IN_REVIEW"); n != 1 {
		t.Errorf("IN_REVIEW was reported %d times: %q", n, res.stderr)
	}
	// It never opens an edit.
	f.assertCalls(releasesRoute, releasesRoute, releasesRoute)
}

func TestReleasesWaitOutcomes(t *testing.T) {
	tests := []struct {
		name     string
		releases string
		args     []string
		wantCode int
		wantErr  string
	}{
		{"already published", summaries(summary("2.1", "PUBLISHED", 42)), nil, ExitOK, ""},
		{"approved is enough when asked", summaries(summary("2.1", "APPROVED_NOT_PUBLISHED", 42)), []string{"--until", "approved"}, ExitOK, ""},
		{"approved but not published", summaries(summary("2.1", "APPROVED_NOT_PUBLISHED", 42)), nil, ExitError, "published manually"},
		{"rejected", summaries(summary("2.1", "NOT_APPROVED", 42)), nil, ExitError, "rejected in review"},
		{"draft", summaries(summary("2.1", "DRAFT", 42)), nil, ExitError, "still a draft"},
		{"not sent for review", summaries(summary("2.1", "NOT_SENT_FOR_REVIEW", 42)), nil, ExitError, "not been sent for review"},
		{"watches the highest version code", summaries(summary("2.0", "PUBLISHED", 41), summary("2.1", "NOT_APPROVED", 42)), nil, ExitError, `release "2.1"`},
		{"version code selects another release", summaries(summary("2.0", "PUBLISHED", 41), summary("2.1", "NOT_APPROVED", 42)), []string{"--version-code", "41"}, ExitOK, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, srv := newFakePlay(t)
			f.on(releasesRoute, 200, tt.releases)
			res, sleeps := wait(t, srv, tt.args...)
			if res.code != tt.wantCode {
				t.Errorf("exit = %d, want %d (%s)", res.code, tt.wantCode, res.stderr)
			}
			if !strings.Contains(res.stderr, tt.wantErr) {
				t.Errorf("stderr = %q, want it to contain %q", res.stderr, tt.wantErr)
			}
			if len(f.calls) != 1 || len(sleeps) != 0 {
				t.Errorf("a decided state should end the wait at once: %d calls, sleeps %v", len(f.calls), sleeps)
			}
		})
	}
}

func TestReleasesWaitForAReleaseThatAppearsLater(t *testing.T) {
	f, srv := newFakePlay(t)
	f.then(releasesRoute, 200, summaries(summary("2.0", "PUBLISHED", 41)))
	f.then(releasesRoute, 200, summaries(summary("2.0", "PUBLISHED", 41), summary("2.1", "PUBLISHED", 42)))

	res, _ := wait(t, srv, "--version-code", "42")
	if res.code != ExitOK || !strings.Contains(res.stdout, `"releaseName":"2.1"`) {
		t.Errorf("exit %d, stdout %q, stderr %q", res.code, res.stdout, res.stderr)
	}
	if !strings.Contains(res.stderr, "No release with version code 42 on production yet") {
		t.Errorf("stderr = %q", res.stderr)
	}
}

func TestReleasesWaitExplainsAnEmptyList(t *testing.T) {
	f, srv := newFakePlay(t)
	f.then(releasesRoute, 200, `{}`)
	f.then(releasesRoute, 200, summaries(summary("2.1", "PUBLISHED", 42)))

	res, _ := wait(t, srv)
	if res.code != ExitOK {
		t.Fatalf("exit %d: %s", res.code, res.stderr)
	}
	if !strings.Contains(res.stderr, `no releases on track "production"`) || !strings.Contains(res.stderr, "playship tracks list. Waiting.") {
		t.Errorf("stderr = %q", res.stderr)
	}
}

func TestReleasesWaitToleratesFailedChecks(t *testing.T) {
	const conflict = `{"error":{"code":409,"message":"Try again.","status":"ABORTED"}}`
	t.Run("a few failures do not end the wait", func(t *testing.T) {
		f, srv := newFakePlay(t)
		f.then(releasesRoute, 409, conflict)
		f.then(releasesRoute, 409, conflict)
		f.then(releasesRoute, 200, summaries(summary("2.1", "PUBLISHED", 42)))
		res, _ := wait(t, srv)
		if res.code != ExitOK || len(f.calls) != 3 {
			t.Errorf("exit %d after %d calls: %s", res.code, len(f.calls), res.stderr)
		}
	})
	t.Run("repeated failures do", func(t *testing.T) {
		f, srv := newFakePlay(t)
		f.on(releasesRoute, 409, conflict)
		res, _ := wait(t, srv, "--timeout", "0")
		if res.code != ExitAPI || len(f.calls) != maxWaitFailures || !strings.Contains(res.stderr, "failed checks in a row") {
			t.Errorf("exit %d after %d calls: %s", res.code, len(f.calls), res.stderr)
		}
	})
	t.Run("a missing track fails at once", func(t *testing.T) {
		f, srv := newFakePlay(t)
		f.on(releasesRoute, 404, `{"error":{"code":404,"message":"Track not found: production.","status":"NOT_FOUND"}}`)
		res, sleeps := wait(t, srv)
		if res.code != ExitAPI || len(f.calls) != 1 || len(sleeps) != 0 {
			t.Errorf("exit %d after %d calls, sleeps %v: %s", res.code, len(f.calls), sleeps, res.stderr)
		}
	})
}

func TestReleasesWaitUsageErrors(t *testing.T) {
	tests := []struct {
		args []string
		want string
	}{
		{[]string{"--until", "live"}, "--until must be one of"},
		{[]string{"--interval", "30s"}, "--interval must be at least 1m"},
		{[]string{"--timeout", "-5m"}, "cannot be negative"},
		{[]string{"--timeout", "soon"}, "invalid argument"},
	}
	for _, tt := range tests {
		t.Run(strings.Join(tt.args, " "), func(t *testing.T) {
			f, srv := newFakePlay(t)
			res, _ := wait(t, srv, tt.args...)
			if res.code != ExitUsage || !strings.Contains(res.stderr, tt.want) {
				t.Errorf("exit %d, stderr %q", res.code, res.stderr)
			}
			if len(f.calls) != 0 {
				t.Errorf("made API calls: %v", f.calls)
			}
		})
	}
}

// Byte strings recognised as images, and their hashes.
var (
	shotA = "\x89PNG\r\n\x1a\nscreenshot-a"
	shotB = "\x89PNG\r\n\x1a\nscreenshot-b"
	iconC = "\xff\xd8\xfficon-c"
)

func sha(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

// imageList builds an images.list response whose URLs point at the fake
// server's image host.
func imageList(srv *httptest.Server, images ...[2]string) string {
	items := make([]string, len(images))
	for i, img := range images {
		items[i] = fmt.Sprintf(`{"id":"%d","url":"%s/img/%s","sha256":"%s"}`, i+1, srv.URL, img[0], sha(img[1]))
	}
	return `{"images":[` + strings.Join(items, ",") + `]}`
}

// serveListing registers one en-US listing whose image types are all empty
// unless set afterwards.
func serveListing(f *fakePlay) {
	f.on("GET "+editPath+"/listings", 200, `{"listings":[{"language":"en-US","title":"My App"}]}`)
	for _, imageType := range imageTypes {
		f.on("GET "+editPath+"/listings/en-US/"+imageType, 200, `{}`)
	}
}

func listDir(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			rel, _ := filepath.Rel(dir, path)
			out = append(out, filepath.ToSlash(rel))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestMetadataPullImages(t *testing.T) {
	f, srv := newFakePlay(t)
	serveListing(f)
	f.on("GET "+editPath+"/listings/en-US/phoneScreenshots", 200, imageList(srv, [2]string{"a", shotA}, [2]string{"b", shotB}))
	f.on("GET "+editPath+"/listings/en-US/icon", 200, imageList(srv, [2]string{"c", iconC}))
	// The bare URL is a preview; only "=s0" serves the original.
	for name, data := range map[string]string{"a": shotA, "b": shotB, "c": iconC} {
		f.on("GET /img/"+name, 200, "preview")
		f.on("GET /img/"+name+"=s0", 200, data)
	}
	dir := t.TempDir()
	// Left over from an earlier pull, and a file that is not an image.
	for _, name := range []string{"en-US/images/phoneScreenshots/03.png", "en-US/images/phoneScreenshots/notes.txt", "en-US/images/tvBanner.png"} {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(shotB), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	res := run(t, srv, "metadata", "pull", "--dir", dir, "--images")
	if res.code != ExitOK {
		t.Fatalf("exit %d: %s", res.code, res.stderr)
	}
	if !strings.Contains(res.stdout, `"images":3`) {
		t.Errorf("stdout = %s", res.stdout)
	}
	want := []string{
		"en-US/full_description.txt", "en-US/images/icon.jpg",
		"en-US/images/phoneScreenshots/01.png", "en-US/images/phoneScreenshots/02.png", "en-US/images/phoneScreenshots/notes.txt",
		"en-US/short_description.txt", "en-US/title.txt", "en-US/video.txt",
	}
	if got := listDir(t, dir); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("files:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "en-US", "images", "phoneScreenshots", "02.png")); string(got) != shotB {
		t.Errorf("02.png is not the original image")
	}
	// Text only by default: no image calls at all.
	f.calls = nil
	if res := run(t, srv, "metadata", "pull", "--dir", t.TempDir()); res.code != ExitOK || len(f.calls) != 3 {
		t.Errorf("pull without --images: exit %d, calls %v", res.code, f.calls)
	}
}

func TestMetadataPullImagesLeavesTheDirectoryAloneOnAFailedDownload(t *testing.T) {
	for _, tc := range []struct {
		name, original, served, want string
	}{
		{"hash mismatch", iconC, "something else entirely", "does not match the original"},
		{"unsupported format", "not an image", "not an image", "unsupported image format"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, srv := newFakePlay(t)
			serveListing(f)
			// A later icon fails after a valid screenshot was downloaded.
			f.on("GET "+editPath+"/listings/en-US/phoneScreenshots", 200, imageList(srv, [2]string{"a", shotA}))
			f.on("GET "+editPath+"/listings/en-US/icon", 200, imageList(srv, [2]string{"b", tc.original}))
			f.on("GET /img/a=s0", 200, shotA)
			f.on("GET /img/b=s0", 200, tc.served)
			dir := t.TempDir()
			existing := map[string]string{
				"en-US/title.txt":                      "local draft",
				"en-US/images/phoneScreenshots/01.png": "my current screenshot",
			}
			writeImages(t, dir, existing)

			res := run(t, srv, "metadata", "pull", "--dir", dir, "--images")
			if res.code == ExitOK || !strings.Contains(res.stderr, tc.want) {
				t.Errorf("exit %d, stderr %q", res.code, res.stderr)
			}
			if files := listDir(t, dir); len(files) != len(existing) {
				t.Errorf("unexpected files after failed pull: %v", files)
			}
			for name, want := range existing {
				if got, err := os.ReadFile(filepath.Join(dir, name)); err != nil || string(got) != want {
					t.Errorf("%s after failed pull: %q, %v", name, got, err)
				}
			}
		})
	}
}

func TestMetadataPullRejectsMalformedListingsBeforeWriting(t *testing.T) {
	for _, reply := range []string{
		`{"error":{"code":502}}`, `{"message":"not a list"}`, `{"listings":null}`, `{"listings":[{"language":"en-US","title":42}]}`, "",
		`{"listings":[{"language":"en-US"}]}`,
		`{"listings":[{"language":"en-US","text":"Release notes"}]}`,
		`{"listings":[{"language":"en-US","title":"One"},{"language":"en-US","title":"Two"}]}`,
	} {
		f, srv := newFakePlay(t)
		f.on("GET "+editPath+"/listings", 200, reply)
		dir := t.TempDir()
		writeImages(t, dir, map[string]string{"en-US/title.txt": "draft"})
		res := run(t, srv, "metadata", "pull", "--dir", dir)
		if res.code != ExitError || res.stdout != "" {
			t.Errorf("malformed listings %q: %+v", reply, res)
		}
		if got, err := os.ReadFile(filepath.Join(dir, "en-US", "title.txt")); err != nil || string(got) != "draft" {
			t.Errorf("title after malformed listings %q: %q, %v", reply, got, err)
		}
	}
}

func TestMetadataPullCannotReplaceFilesWithUnverifiedImages(t *testing.T) {
	f, srv := newFakePlay(t)
	serveListing(f)
	f.on("GET "+editPath+"/listings/en-US/icon", 200, `{"images":[{"url":"`+srv.URL+`/img/no-hash"}]}`)
	f.on("GET /img/no-hash=s0", 200, iconC)
	dir := t.TempDir()
	writeImages(t, dir, map[string]string{"en-US/images/icon.png": "draft"})

	res := run(t, srv, "metadata", "pull", "--dir", dir, "--images")
	if res.code != ExitError || res.stdout != "" || !strings.Contains(res.stderr, "SHA-256") {
		t.Errorf("unexpected result: %+v", res)
	}
	if got := listDir(t, dir); len(got) != 1 || got[0] != "en-US/images/icon.png" {
		t.Errorf("files changed after missing hash: %v", got)
	}
}

func TestMetadataPullInvalidImageListCannotClearFiles(t *testing.T) {
	for _, reply := range []string{`null`, `{"error":{"message":"failed"}}`, `{"message":"not a list"}`, `{"images":"invalid"}`, `{"images":null}`} {
		f, srv := newFakePlay(t)
		serveListing(f)
		f.on("GET "+editPath+"/listings/en-US/icon", 200, reply)
		dir := t.TempDir()
		writeImages(t, dir, map[string]string{"en-US/images/icon.png": "draft"})
		res := run(t, srv, "metadata", "pull", "--dir", dir, "--images")
		if res.code == ExitOK || res.stdout != "" {
			t.Fatalf("invalid image list %s: %+v", reply, res)
		}
		if files := listDir(t, dir); len(files) != 1 || files[0] != "en-US/images/icon.png" {
			t.Errorf("files after invalid image list %s: %v", reply, files)
		}
	}
}

func writeImages(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, data := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestMetadataPushImages(t *testing.T) {
	shots := editPath + "/listings/en-US/phoneScreenshots"
	icon := editPath + "/listings/en-US/icon"

	t.Run("images that already match are not uploaded", func(t *testing.T) {
		f, srv := newFakePlay(t)
		f.on("GET "+shots, 200, imageList(srv, [2]string{"a", shotA}, [2]string{"b", shotB}))
		dir := t.TempDir()
		writeImages(t, dir, map[string]string{"en-US/images/phoneScreenshots/1.png": shotA, "en-US/images/phoneScreenshots/2.png": shotB})

		res := run(t, srv, "metadata", "push", "--dir", dir, "--images", "--confirm")
		if res.code != ExitOK {
			t.Fatalf("exit %d: %s", res.code, res.stderr)
		}
		// Only phoneScreenshots has files, so only it is looked at.
		f.assertCalls("POST "+appPrefix+"/edits", "GET "+shots, "POST "+editPath+":commit")
		if !strings.Contains(res.stdout, `"action":"unchanged"`) {
			t.Errorf("stdout = %s", res.stdout)
		}
	})

	t.Run("a different order or image replaces the whole type, in file order", func(t *testing.T) {
		f, srv := newFakePlay(t)
		f.on("GET "+shots, 200, imageList(srv, [2]string{"a", shotA}, [2]string{"b", shotB}))
		f.on("DELETE "+shots, 200, `{"deleted":[]}`)
		f.on("POST /upload"+shots, 200, `{"image":{"id":"new"}}`)
		f.on("GET "+icon, 200, `{}`)
		f.on("DELETE "+icon, 200, `{}`)
		f.on("POST /upload"+icon, 200, `{"image":{"id":"icon"}}`)
		dir := t.TempDir()
		// 2 sorts before 10, so B is uploaded first: the reverse of Google Play.
		writeImages(t, dir, map[string]string{
			"en-US/images/phoneScreenshots/10.png": shotA,
			"en-US/images/phoneScreenshots/2.png":  shotB,
			"en-US/images/icon.jpg":                iconC,
		})

		res := run(t, srv, "metadata", "push", "--dir", dir, "--images", "--dry-run")
		if res.code != ExitOK {
			t.Fatalf("exit %d: %s", res.code, res.stderr)
		}
		f.assertCalls(
			"POST "+appPrefix+"/edits",
			"GET "+shots, "GET "+icon,
			"DELETE "+shots, "POST /upload"+shots+"?uploadType=media", "POST /upload"+shots+"?uploadType=media",
			"DELETE "+icon, "POST /upload"+icon+"?uploadType=media",
			"POST "+editPath+":validate", "DELETE "+editPath,
		)
		if got := f.bodies["POST /upload"+shots]; got != shotA {
			t.Errorf("the last screenshot uploaded should be 10.png")
		}
		if !strings.Contains(res.stdout, `"action":"replaced"`) {
			t.Errorf("stdout = %s", res.stdout)
		}
	})

	t.Run("without --images the image files are ignored", func(t *testing.T) {
		f, srv := newFakePlay(t)
		f.on("GET "+editPath+"/listings", 200, `{"listings":[{"language":"en-US"}]}`)
		f.on("PATCH "+editPath+"/listings/en-US", 200, `{"language":"en-US","title":"T"}`)
		dir := t.TempDir()
		writeImages(t, dir, map[string]string{"en-US/title.txt": "T", "en-US/images/icon.png": shotA})
		res := run(t, srv, "metadata", "push", "--dir", dir, "--confirm")
		if res.code != ExitOK {
			t.Fatalf("exit %d: %s", res.code, res.stderr)
		}
		f.assertCalls("POST "+appPrefix+"/edits", "GET "+editPath+"/listings", "PATCH "+editPath+"/listings/en-US", "POST "+editPath+":commit")
	})

	t.Run("problems on disk are caught before any request", func(t *testing.T) {
		f, srv := newFakePlay(t)
		dir := t.TempDir()
		writeImages(t, dir, map[string]string{"en-US/images/icon.png": shotA, "en-US/images/icon.jpg": iconC})
		res := run(t, srv, "metadata", "push", "--dir", dir, "--images", "--confirm")
		if res.code != ExitUsage || !strings.Contains(res.stderr, "takes one image") || len(f.calls) != 0 {
			t.Errorf("exit %d, calls %v, stderr %q", res.code, f.calls, res.stderr)
		}
		empty := t.TempDir()
		res = run(t, srv, "metadata", "push", "--dir", empty, "--images", "--confirm")
		if res.code != ExitUsage || !strings.Contains(res.stderr, "no listing files or images") {
			t.Errorf("exit %d, stderr %q", res.code, res.stderr)
		}
	})
}

func TestSubscriptionsAndProductsRead(t *testing.T) {
	subs := "GET " + appPrefix + "/subscriptions"
	tests := []struct {
		name  string
		args  []string
		route string
		body  string
		call  string
		table []string
	}{
		{"subscriptions list", []string{"subscriptions", "list", "--page-size", "5"}, subs,
			`{"subscriptions":[{"productId":"premium","basePlans":[{"basePlanId":"monthly","state":"ACTIVE"},{"basePlanId":"yearly","state":"DRAFT"}],"listings":[{"languageCode":"en-US","title":"Premium"}]}]}`,
			subs + "?pageSize=5", []string{"premium", "monthly (active), yearly (draft)", "en-US"}},
		{"subscriptions get", []string{"subscriptions", "get", "--product-id", "premium"}, subs + "/premium",
			`{"productId":"premium","packageName":"com.example.app"}`, subs + "/premium", []string{"productId", "premium"}},
		{"every offer in the app", []string{"subscriptions", "offers"}, subs + "/-/basePlans/-/offers",
			`{"subscriptionOffers":[{"productId":"premium","basePlanId":"monthly","offerId":"trial","state":"ACTIVE"}]}`,
			subs + "/-/basePlans/-/offers", []string{"premium", "monthly", "trial", "active"}},
		{"offers of one base plan", []string{"subscriptions", "offers", "--product-id", "premium", "--base-plan-id", "monthly"}, subs + "/premium/basePlans/monthly/offers",
			`{"subscriptionOffers":[]}`, subs + "/premium/basePlans/monthly/offers", []string{"OFFER ID"}},
		{"products list", []string{"products", "list"}, "GET " + appPrefix + "/oneTimeProducts",
			`{"oneTimeProducts":[{"productId":"coins","purchaseOptions":[{"purchaseOptionId":"buy","state":"ACTIVE"}],"listings":[{"languageCode":"en-US"},{"languageCode":"de-DE"}]}]}`,
			"GET " + appPrefix + "/oneTimeProducts", []string{"coins", "buy (active)", "en-US, de-DE"}},
		{"products get", []string{"products", "get", "--product-id", "coins"}, "GET " + appPrefix + "/oneTimeProducts/coins",
			`{"productId":"coins"}`, "GET " + appPrefix + "/oneTimeProducts/coins", []string{"coins"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, srv := newFakePlay(t)
			f.on(tt.route, 200, tt.body)

			res := run(t, srv, tt.args...)
			if res.code != ExitOK {
				t.Fatalf("exit %d: %s", res.code, res.stderr)
			}
			// JSON is the API response, unmodified; reading never opens an edit.
			if res.stdout != tt.body+"\n" {
				t.Errorf("stdout = %q\nwant     %q", res.stdout, tt.body+"\n")
			}
			f.assertCalls(tt.call)

			table := run(t, srv, append(tt.args, "--output", "table")...)
			for _, want := range tt.table {
				if !strings.Contains(table.stdout, want) {
					t.Errorf("table output missing %q:\n%s", want, table.stdout)
				}
			}
		})
	}
}

func TestMonetizationPaginate(t *testing.T) {
	f, srv := newFakePlay(t)
	route := "GET " + appPrefix + "/subscriptions"
	f.on(route, 200, `{"subscriptions":[{"productId":"a","z":1}],"nextPageToken":"p2"}`)
	f.on(route+"?pageToken=p2", 200, `{"subscriptions":[{"productId":"b","z":2}],"nextPageToken":"p3"}`)
	f.on(route+"?pageToken=p3", 200, `{"subscriptions":[{"productId":"c","z":3}]}`)

	res := run(t, srv, "subscriptions", "list", "--paginate")
	if res.code != ExitOK {
		t.Fatalf("exit %d: %s", res.code, res.stderr)
	}
	// Items from every page, each exactly as the API sent it.
	if want := `{"subscriptions":[{"productId":"a","z":1},{"productId":"b","z":2},{"productId":"c","z":3}]}` + "\n"; res.stdout != want {
		t.Errorf("stdout = %q\nwant     %q", res.stdout, want)
	}
	f.assertCalls(route, route+"?pageToken=p2", route+"?pageToken=p3")
}

func TestMonetizationUsageErrors(t *testing.T) {
	tests := []struct {
		args []string
		want string
	}{
		{[]string{"subscriptions", "get"}, "--product-id is required"},
		{[]string{"products", "get"}, "--product-id is required"},
		{[]string{"subscriptions", "offers", "--base-plan-id", "monthly"}, "--base-plan-id needs --product-id"},
		{[]string{"subscriptions", "list", "--page-size", "0"}, "--page-size must be at least 1"},
		{[]string{"products", "list", "--paginate", "--page-token", "p2"}, "cannot be combined"},
	}
	for _, tt := range tests {
		t.Run(strings.Join(tt.args, " "), func(t *testing.T) {
			f, srv := newFakePlay(t)
			res := run(t, srv, tt.args...)
			if res.code != ExitUsage || !strings.Contains(res.stderr, tt.want) {
				t.Errorf("exit %d, stderr %q", res.code, res.stderr)
			}
			if len(f.calls) != 0 {
				t.Errorf("made API calls: %v", f.calls)
			}
		})
	}
}

// Seen against the real API: listing releases has a small quota of its own,
// reported as 403 PERMISSION_DENIED. It must not end a wait or be mistaken
// for a permission problem.
func TestReleasesWaitKeepsWaitingThroughTheListingQuota(t *testing.T) {
	const quota = `{"error":{"code":403,"message":"Listing releases quota exceeded.","status":"PERMISSION_DENIED"}}`
	f, srv := newFakePlay(t)
	for i := 0; i < maxWaitFailures+2; i++ { // more than a real failure streak would survive
		f.then(releasesRoute, 403, quota)
	}
	f.then(releasesRoute, 200, summaries(summary("2.1", "PUBLISHED", 42)))

	res, sleeps := wait(t, srv, "--timeout", "0", "--interval", "2m")
	if res.code != ExitOK {
		t.Fatalf("exit %d: %s", res.code, res.stderr)
	}
	// Checks are spaced further apart each time, up to the cap.
	want := []time.Duration{4 * time.Minute, 8 * time.Minute, 15 * time.Minute, 15 * time.Minute, 15 * time.Minute, 15 * time.Minute, 15 * time.Minute}
	if len(sleeps) != len(want) {
		t.Fatalf("sleeps = %v, want %v", sleeps, want)
	}
	for i := range want {
		if sleeps[i] != want[i] {
			t.Errorf("sleeps = %v, want %v", sleeps, want)
			break
		}
	}
	if !strings.Contains(res.stderr, "limit on listing releases was reached") {
		t.Errorf("stderr = %q", res.stderr)
	}
}

func TestListingQuotaIsNotAPermissionError(t *testing.T) {
	f, srv := newFakePlay(t)
	f.on(releasesRoute, 403, `{"error":{"code":403,"message":"Listing releases quota exceeded.","status":"PERMISSION_DENIED"}}`)
	res := run(t, srv, "releases", "status")
	if res.code != ExitAPI {
		t.Errorf("exit = %d, want %d", res.code, ExitAPI)
	}
	if !strings.Contains(res.stderr, "small quota of its own") || strings.Contains(res.stderr, "Users and permissions") {
		t.Errorf("stderr = %q", res.stderr)
	}
}

// pflag reads a back-quoted word in a flag's description as the name of the
// flag's value, so `playship reports --help` in a description printed as
// "--type playship reports --help". No description may contain a back quote.
func TestFlagDescriptionsHaveNoBackQuotes(t *testing.T) {
	var walk func(cmd *cobra.Command)
	walk = func(cmd *cobra.Command) {
		for _, sub := range cmd.Commands() {
			walk(sub)
		}
		check := func(f *pflag.Flag) {
			if strings.Contains(f.Usage, "`") {
				t.Errorf("%s --%s: description contains a back quote: %s", cmd.CommandPath(), f.Name, f.Usage)
			}
		}
		cmd.Flags().VisitAll(check)
		cmd.PersistentFlags().VisitAll(check)
	}
	walk(NewRootCmd("test", Streams{}))
}

func TestPromoteCarriesTheUpdatePriority(t *testing.T) {
	for _, tt := range []struct {
		source string
		flags  []string
		want   string // the priority sent
		note   bool
	}{
		{`,"inAppUpdatePriority":5`, nil, `,"inAppUpdatePriority":5`, true},
		{`,"inAppUpdatePriority":5`, []string{"--priority", "0"}, `,"inAppUpdatePriority":0`, false},
		{`,"inAppUpdatePriority":5`, []string{"--priority", "2"}, `,"inAppUpdatePriority":2`, false},
		{`,"inAppUpdatePriority":0`, nil, ``, false},
		{``, nil, ``, false},
	} {
		f, srv := newFakePlay(t)
		f.on("GET "+editPath+"/tracks/internal", 200, `{"track":"internal","releases":[{"versionCodes":["42"],"status":"completed"`+tt.source+`}]}`)
		f.on("PUT "+editPath+"/tracks/beta", 200, `{"track":"beta"}`)
		args := append([]string{"releases", "promote", "--from", "internal", "--to", "beta", "--confirm"}, tt.flags...)
		res := run(t, srv, args...)
		if res.code != ExitOK || strings.Contains(res.stderr, "in-app update priority of 5") != tt.note {
			t.Errorf("%q %v: exit %d: %s", tt.source, tt.flags, res.code, res.stderr)
		}
		f.assertBody("PUT "+editPath+"/tracks/beta", `{"track":"beta","releases":[{"versionCodes":["42"],"status":"completed"`+tt.want+`}]}`)
	}
}

// Progress is drawn on stderr, so stderr decides whether to draw it.
func TestUploadProgressFollowsStderr(t *testing.T) {
	aab := writeFile(t, "app.aab", "bundle")
	for _, streams := range []Streams{{IsTerminal: true}, {ErrIsTerminal: true}} {
		f, srv := newFakePlay(t)
		f.on("POST /upload"+editPath+"/bundles", 200, `{"versionCode":42}`)
		res := runStreams(t, srv, testPkg, streams, "bundles", "upload", "--aab", aab, "--dry-run")
		if res.code != ExitOK || strings.Contains(res.stderr, "100%") != streams.ErrIsTerminal {
			t.Errorf("stdout terminal %v, stderr terminal %v: exit %d, stderr %q", streams.IsTerminal, streams.ErrIsTerminal, res.code, res.stderr)
		}
	}
}

// A commit whose answer is lost may have been applied, so the error says so
// and the edit is not deleted behind Google Play's back.
func TestCommitWithoutAnAnswerSaysItMayBeLive(t *testing.T) {
	const listing = "PATCH " + editPath + "/listings/en-US"
	args := []string{"listings", "update", "--language", "en-US", "--title", "New", "--confirm"}

	f, srv := newFakePlay(t)
	f.on(listing, 200, `{"language":"en-US"}`)
	f.on("POST "+editPath+":commit", 503, `{"error":{"code":503,"message":"The service is unavailable.","status":"UNAVAILABLE"}}`)
	res := run(t, srv, args...)
	if res.code != ExitAPI || !strings.Contains(res.stderr, "may have applied the changes") {
		t.Errorf("exit = %d, stderr = %s", res.code, res.stderr)
	}
	f.assertCalls("POST "+appPrefix+"/edits", listing, "POST "+editPath+":commit")

	// A refused commit applied nothing: the edit is deleted as before.
	f, srv = newFakePlay(t)
	f.on(listing, 200, `{"language":"en-US"}`)
	f.on("POST "+editPath+":commit", 400, `{"error":{"code":400,"message":"Invalid value","status":"INVALID_ARGUMENT"}}`)
	res = run(t, srv, args...)
	if res.code != ExitAPI || strings.Contains(res.stderr, "may have applied") {
		t.Errorf("exit = %d, stderr = %s", res.code, res.stderr)
	}
	f.assertCalls("POST "+appPrefix+"/edits", listing, "POST "+editPath+":commit", "DELETE "+editPath)
}
