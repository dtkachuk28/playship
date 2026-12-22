package cli

import (
	"bytes"
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/dtkachuk28/playship/internal/auth"
	"github.com/dtkachuk28/playship/internal/keychain"
)

// runPolicy runs playship with PLAYSHIP_POLICY set.
func runPolicy(t *testing.T, srv *httptest.Server, policy string, args ...string) result {
	t.Helper()
	setTestEnv(t, srv, testPkg)
	t.Setenv(EnvPolicy, policy)
	var out, errOut bytes.Buffer
	code := Run(context.Background(), "test", Streams{In: strings.NewReader(""), Out: &out, Err: &errOut, Keychain: keychain.NewMemory()}, args)
	return result{code, out.String(), errOut.String()}
}

// Every way of changing Google Play, each with the flags that would
// normally let it through.
func writeAttempts(t *testing.T) map[string][]string {
	aab := writeFile(t, "app.aab", "bundle")
	apk := writeFile(t, "app.apk", "apk")
	shot := writeFile(t, "1.png", shotA)
	meta := t.TempDir()
	writeImages(t, meta, map[string]string{"en-US/title.txt": "T"})
	product := writeFile(t, "premium.json", `{"productId":"premium","listings":[]}`)
	offer := writeFile(t, "trial.json", `{"productId":"premium","basePlanId":"monthly","offerId":"trial","phases":[]}`)
	productOffer := writeFile(t, "launch.json", `{"productId":"coins","purchaseOptionId":"buy","offerId":"launch","discountedOffer":{}}`)
	return map[string][]string{
		"apks upload":                             {"apks", "upload", "--apk", apk, "--confirm"},
		"apks add-externally-hosted":              {"apks", "add-externally-hosted", "--file", writeFile(t, "hosted.json", `{"externallyHostedUrl":"https://example.com/app.apk","versionCode":42}`), "--confirm"},
		"expansion-files upload":                  {"expansion-files", "upload", "--version-code", "42", "--file", apk, "--confirm"},
		"expansion-files reference":               {"expansion-files", "reference", "--version-code", "43", "--from-version-code", "42", "--confirm"},
		"images delete":                           {"images", "delete", "--language", "en-US", "--type", "icon", "--all", "--confirm"},
		"metadata push":                           {"metadata", "push", "--dir", meta, "--confirm"},
		"releases complete":                       {"releases", "complete", "--track", "production", "--confirm"},
		"releases create":                         {"releases", "create", "--track", "internal", "--version-code", "42", "--confirm"},
		"releases resume":                         {"releases", "resume", "--track", "production", "--confirm"},
		"tracks create":                           {"tracks", "create", "--track", "qa-team", "--confirm"},
		"publish --confirm":                       {"publish", "--aab", aab, "--track", "internal", "--confirm"},
		"releases rollout":                        {"releases", "rollout", "--track", "production", "--fraction", "0.5", "--confirm"},
		"releases halt":                           {"releases", "halt", "--track", "production", "--confirm"},
		"releases watch":                          {"releases", "watch", "--track", "production", "--crash-rate-above", "1%", "--halt", "--confirm"},
		"releases promote":                        {"releases", "promote", "--from", "internal", "--to", "production", "--confirm"},
		"listings update":                         {"listings", "update", "--language", "en-US", "--title", "T", "--confirm"},
		"listings delete":                         {"listings", "delete", "--language", "en-US", "--confirm"},
		"images upload":                           {"images", "upload", "--language", "en-US", "--type", "phoneScreenshots", "--file", shot, "--confirm"},
		"details update":                          {"details", "update", "--contact-email", "a@example.com", "--confirm"},
		"testers update":                          {"testers", "update", "--track", "internal", "--google-group", "g@example.com", "--confirm"},
		"bundles upload":                          {"bundles", "upload", "--aab", aab, "--confirm"},
		"stage in an explicit edit":               {"listings", "update", "--language", "en-US", "--title", "T", "--edit", "e1"},
		"edits commit":                            {"edits", "commit", "--edit", "e1", "--confirm"},
		"reviews reply":                           {"reviews", "reply", "--review-id", "r1", "--text", "Thanks", "--confirm"},
		"internal-sharing upload":                 {"internal-sharing", "upload", "--aab", aab, "--confirm"},
		"app-recovery create":                     {"app-recovery", "create", "--version-code", "20", "--all-users", "--confirm"},
		"app-recovery add-targeting":              {"app-recovery", "add-targeting", "--recovery-id", "9", "--region", "MX", "--confirm"},
		"app-recovery deploy":                     {"app-recovery", "deploy", "--recovery-id", "9", "--confirm"},
		"app-recovery cancel":                     {"app-recovery", "cancel", "--recovery-id", "9", "--confirm"},
		"data-safety update":                      {"data-safety", "update", "--file", writeFile(t, "data_safety.csv", "a,b\n"), "--confirm"},
		"device-tier-configs create":              {"device-tier-configs", "create", "--file", product, "--confirm"},
		"system-apks create":                      {"system-apks", "create", "--version-code", "42", "--file", writeFile(t, "variant.json", variantJSON), "--confirm"},
		"subscriptions create":                    {"subscriptions", "create", "--file", product, "--regions-version", "2026/01", "--confirm"},
		"subscriptions update":                    {"subscriptions", "update", "--file", product, "--regions-version", "2026/01", "--confirm"},
		"subscriptions delete":                    {"subscriptions", "delete", "--product-id", "premium", "--confirm"},
		"subscriptions base-plans activate":       {"subscriptions", "base-plans", "activate", "--product-id", "premium", "--base-plan-id", "monthly", "--confirm"},
		"subscriptions base-plans deactivate":     {"subscriptions", "base-plans", "deactivate", "--product-id", "premium", "--base-plan-id", "monthly", "--confirm"},
		"subscriptions base-plans delete":         {"subscriptions", "base-plans", "delete", "--product-id", "premium", "--base-plan-id", "monthly", "--confirm"},
		"subscriptions offers create":             {"subscriptions", "offers", "create", "--file", offer, "--regions-version", "2026/01", "--confirm"},
		"subscriptions offers update":             {"subscriptions", "offers", "update", "--file", offer, "--regions-version", "2026/01", "--confirm"},
		"subscriptions offers activate":           {"subscriptions", "offers", "activate", "--product-id", "premium", "--base-plan-id", "monthly", "--offer-id", "trial", "--confirm"},
		"subscriptions offers deactivate":         {"subscriptions", "offers", "deactivate", "--product-id", "premium", "--base-plan-id", "monthly", "--offer-id", "trial", "--confirm"},
		"subscriptions offers delete":             {"subscriptions", "offers", "delete", "--product-id", "premium", "--base-plan-id", "monthly", "--offer-id", "trial", "--confirm"},
		"products create":                         {"products", "create", "--file", product, "--regions-version", "2026/01", "--confirm"},
		"catalog push":                            {"catalog", "push", "--dir", meta, "--confirm"},
		"products update":                         {"products", "update", "--file", product, "--regions-version", "2026/01", "--confirm"},
		"products delete":                         {"products", "delete", "--product-id", "premium", "--confirm"},
		"products purchase-options activate":      {"products", "purchase-options", "activate", "--product-id", "coins", "--purchase-option-id", "buy", "--confirm"},
		"products purchase-options deactivate":    {"products", "purchase-options", "deactivate", "--product-id", "coins", "--purchase-option-id", "buy", "--confirm"},
		"products purchase-options delete":        {"products", "purchase-options", "delete", "--product-id", "coins", "--purchase-option-id", "buy", "--force", "--confirm"},
		"products offers create":                  {"products", "offers", "create", "--file", productOffer, "--regions-version", "2026/01", "--confirm"},
		"products offers update":                  {"products", "offers", "update", "--file", productOffer, "--regions-version", "2026/01", "--confirm"},
		"products offers activate":                {"products", "offers", "activate", "--product-id", "coins", "--purchase-option-id", "buy", "--offer-id", "launch", "--confirm"},
		"products offers deactivate":              {"products", "offers", "deactivate", "--product-id", "coins", "--purchase-option-id", "buy", "--offer-id", "launch", "--confirm"},
		"products offers cancel":                  {"products", "offers", "cancel", "--product-id", "coins", "--purchase-option-id", "buy", "--offer-id", "launch", "--confirm"},
		"products offers delete":                  {"products", "offers", "delete", "--product-id", "coins", "--purchase-option-id", "buy", "--offer-id", "launch", "--confirm"},
		"subscriptions base-plans migrate-prices": {"subscriptions", "base-plans", "migrate-prices", "--product-id", "premium", "--base-plan-id", "monthly", "--region", "US", "--before", "2026-12-01T00:00:00Z", "--regions-version", "2026/01", "--confirm"},
		"users create":                            {"users", "create", "--developer", "123", "--email", "dev@example.com", "--confirm"},
		"users update":                            {"users", "update", "--developer", "123", "--email", "dev@example.com", "--permission", "CAN_REPLY_TO_REVIEWS_GLOBAL", "--confirm"},
		"users delete":                            {"users", "delete", "--developer", "123", "--email", "dev@example.com", "--confirm"},
		"grants create":                           {"grants", "create", "--developer", "123", "--email", "dev@example.com", "--permission", "CAN_REPLY_TO_REVIEWS", "--confirm"},
		"grants update":                           {"grants", "update", "--developer", "123", "--email", "dev@example.com", "--permission", "CAN_REPLY_TO_REVIEWS", "--confirm"},
		"grants delete":                           {"grants", "delete", "--developer", "123", "--email", "dev@example.com", "--confirm"},
		"external-transactions create": {"external-transactions", "create", "--transaction-id", "t1", "--pre-tax-amount", "1", "--tax-amount", "0", "--currency", "USD",
			"--region", "US", "--transaction-time", "2026-12-20T15:04:05Z", "--token", "tok", "--confirm"},
		"external-transactions refund":         {"external-transactions", "refund", "--transaction-id", "t1", "--full", "--refund-time", "2026-12-21T09:30:00Z", "--confirm"},
		"orders refund":                        {"orders", "refund", "--order-id", "GPA.1", "--confirm"},
		"purchases subscriptions cancel":       {"purchases", "subscriptions", "cancel", "--token", "tok", "--type", "USER_REQUESTED_STOP_RENEWALS", "--confirm"},
		"purchases subscriptions revoke":       {"purchases", "subscriptions", "revoke", "--token", "tok", "--refund", "full", "--confirm"},
		"purchases subscriptions acknowledge":  {"purchases", "subscriptions", "acknowledge", "--product-id", "premium", "--token", "tok", "--confirm"},
		"purchases subscriptions defer":        {"purchases", "subscriptions", "defer", "--token", "tok", "--by", "7d", "--etag", "e1", "--confirm"},
		"purchases plan-transition schedule":   {"purchases", "subscriptions", "plan-transition", "schedule", "--token", "tok", "--product-id", "premium", "--not-before", "2027-01-15T00:00:00Z", "--mode", "tentative", "--confirm"},
		"purchases plan-transition cancel":     {"purchases", "subscriptions", "plan-transition", "cancel", "--token", "tok", "--product-id", "premium", "--confirm"},
		"purchases offer-targeting activate":   {"purchases", "subscriptions", "offer-targeting", "activate", "--token", "tok", "--offer-id", "winback", "--confirm"},
		"purchases offer-targeting deactivate": {"purchases", "subscriptions", "offer-targeting", "deactivate", "--token", "tok", "--offer-id", "winback", "--confirm"},
		"purchases products acknowledge":       {"purchases", "products", "acknowledge", "--product-id", "coins", "--token", "tok", "--confirm"},
		"purchases products consume":           {"purchases", "products", "consume", "--product-id", "coins", "--token", "tok", "--confirm"},
		"orders review-refund":                 {"orders", "review-refund", "--order-id", "GPA.1", "--pending-refund-token", "prt", "--preference", "decline", "--sample-provided", "--confirm"},
		"api POST":                             {"api", "POST", "applications/{package}/subscriptions", "--body", "{}", "--confirm"},
		"api DELETE":                           {"api", "DELETE", "applications/{package}/oneTimeProducts/coins", "--confirm"},
	}
}

func TestPolicyRefusesEveryWrite(t *testing.T) {
	for _, policy := range []string{"dry-run", "read-only"} {
		for name, args := range writeAttempts(t) {
			t.Run(policy+"/"+name, func(t *testing.T) {
				f, srv := newFakePlay(t)
				res := runPolicy(t, srv, policy, args...)
				if res.code != ExitPolicy {
					t.Errorf("exit = %d, want %d (%s)", res.code, ExitPolicy, res.stderr)
				}
				if !strings.Contains(res.stderr, "refused by the "+policy+" policy") || !strings.Contains(res.stderr, EnvPolicy) {
					t.Errorf("stderr = %q", res.stderr)
				}
				// Nothing may reach Google Play: not even an edit is opened.
				if len(f.calls) != 0 {
					t.Errorf("made API calls: %v", f.calls)
				}
			})
		}
	}
}

func TestPolicyDryRunAllowsRehearsals(t *testing.T) {
	f, srv := newFakePlay(t)
	f.on("POST /upload"+editPath+"/bundles", 200, `{"versionCode":42}`)
	f.on("PUT "+editPath+"/tracks/internal", 200, `{"track":"internal"}`)
	aab := writeFile(t, "app.aab", "x")

	res := runPolicy(t, srv, "dry-run", "publish", "--aab", aab, "--track", "internal", "--dry-run")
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

	// Read-only does not allow even a rehearsal.
	f.calls = nil
	res = runPolicy(t, srv, "read-only", "publish", "--aab", aab, "--track", "internal", "--dry-run")
	if res.code != ExitPolicy || len(f.calls) != 0 {
		t.Errorf("read-only dry run: exit %d, calls %v", res.code, f.calls)
	}
}

func TestPolicyAllowsReading(t *testing.T) {
	for _, policy := range []string{"dry-run", "read-only"} {
		t.Run(policy, func(t *testing.T) {
			f, srv := newFakePlay(t)
			f.on("GET "+editPath+"/tracks", 200, `{"tracks":[]}`)
			f.on("GET "+appPrefix+"/reviews", 200, `{"reviews":[]}`)
			f.on(releasesRoute, 200, summaries(summary("2.1", "PUBLISHED", 42)))
			f.on("GET "+appPrefix+"/subscriptions", 200, `{"subscriptions":[]}`)

			for _, args := range [][]string{
				{"tracks", "list"},
				{"reviews", "list"},
				{"releases", "status"},
				{"subscriptions", "list"},
				{"api", "GET", "applications/{package}/subscriptions"},
			} {
				if res := runPolicy(t, srv, policy, args...); res.code != ExitOK {
					t.Errorf("%v: exit %d: %s", args, res.code, res.stderr)
				}
			}
			res := runPolicy(t, srv, policy, "auth", "status")
			if res.code != ExitOK || !strings.Contains(res.stdout, `"policy":"`+policy+`"`) {
				t.Errorf("auth status: exit %d, stdout %q", res.code, res.stdout)
			}
		})
	}
}

// A profile's policy and the environment's combine to the stricter one, so
// neither can be used to loosen the other.
func TestPolicyStricterOfProfileAndEnvironment(t *testing.T) {
	_, srv := newFakePlay(t)
	s := newSession(t, srv)
	key := writeServiceAccountKey(t, srv)
	aab := writeFile(t, "app.aab", "x")
	if res := s.run("auth", "login", "--service-account", key, "--package", testPkg, "--policy", "read-only", "--skip-validation"); res.code != ExitOK {
		t.Fatalf("login exit %d: %s", res.code, res.stderr)
	}
	if res := s.run("auth", "list"); !strings.Contains(res.stdout, `"policy":"read-only"`) {
		t.Errorf("auth list = %s", res.stdout)
	}

	dryRun := []string{"publish", "--aab", aab, "--track", "internal", "--dry-run"}
	if res := s.run(dryRun...); res.code != ExitPolicy {
		t.Errorf("profile policy alone: exit %d (%s)", res.code, res.stderr)
	}
	// The environment asking for more does not get it.
	run := func(env string) result {
		res := result{}
		func() {
			// session.run clears the variable, so set it through a wrapper.
			orig := s.extraEnv
			s.extraEnv = map[string]string{EnvPolicy: env}
			defer func() { s.extraEnv = orig }()
			res = s.run(dryRun...)
		}()
		return res
	}
	for _, env := range []string{"full", "dry-run"} {
		if res := run(env); res.code != ExitPolicy || !strings.Contains(res.stderr, "read-only policy") {
			t.Errorf("env %s over a read-only profile: exit %d (%s)", env, res.code, res.stderr)
		}
	}
}

// Losing the default profile must not silently grant full access to
// credentials from the environment. Local profile repair still works.
func TestMissingDefaultProfileFailsClosed(t *testing.T) {
	f, srv := newFakePlay(t)
	s := newSession(t, srv)
	s.cfg = writeFile(t, "config.json", `{"default_profile":"missing","profiles":{"ci":{"policy":"read-only"}}}`)
	s.extraEnv = map[string]string{EnvPackage: testPkg, auth.EnvAccessToken: "test-token"}
	args := []string{"reviews", "reply", "--review-id", "r1", "--text", "x", "--confirm"}
	if res := s.run(args...); res.code != ExitUsage || !strings.Contains(res.stderr, `profile "missing" not found`) {
		t.Errorf("missing profile: exit %d, stderr %q", res.code, res.stderr)
	}
	if res := s.run("auth", "use", "--name", "ci"); res.code != ExitOK {
		t.Fatalf("repair: %s", res.stderr)
	}
	if res := s.run(args...); res.code != ExitPolicy {
		t.Errorf("after repair: exit %d, stderr %q", res.code, res.stderr)
	}
	f.assertCalls()
}

// A policy that cannot be read stops everything, reads included. A typo
// must never turn into "no policy".
func TestPolicyInvalidValueFailsClosed(t *testing.T) {
	f, srv := newFakePlay(t)
	for _, args := range [][]string{{"tracks", "list"}, {"releases", "status"}, {"reviews", "reply", "--review-id", "r1", "--text", "x", "--confirm"}} {
		res := runPolicy(t, srv, "readonly", args...)
		if res.code != ExitUsage || !strings.Contains(res.stderr, "unknown policy") {
			t.Errorf("%v: exit %d, stderr %q", args, res.code, res.stderr)
		}
	}
	if len(f.calls) != 0 {
		t.Errorf("made API calls: %v", f.calls)
	}
	if res := run(t, srv, "auth", "login", "--service-account", "x.json", "--policy", "strict"); res.code != ExitUsage {
		t.Errorf("login --policy strict: exit %d", res.code)
	}
}

func TestPolicyCapsTheMCPServer(t *testing.T) {
	_, srv := newFakePlay(t)
	for _, policy := range []string{"dry-run", "read-only"} {
		res := runPolicy(t, srv, policy, "mcp", "--allow-apply")
		if res.code != ExitPolicy || !strings.Contains(res.stderr, "--allow-apply") {
			t.Errorf("%s: exit %d, stderr %q", policy, res.code, res.stderr)
		}
	}

	// Even a server built with applying allowed cannot get a change through:
	// each tool call runs the command, and the command is refused.
	f, srv2 := newFakePlay(t)
	cs := mcpClient(t, srv2, mcpOptions{allowApply: true})
	t.Setenv(EnvPolicy, "read-only")
	text, isError, _ := call(t, cs, "releases_rollout", map[string]any{"track": "production", "fraction": 0.5, "apply": true})
	if !isError || !strings.Contains(text, "read-only policy") || len(f.calls) != 0 {
		t.Errorf("isError %v, calls %v, text %q", isError, f.calls, text)
	}
}

// commandPath returns the command words of an argument list, up to the
// first flag.
func commandPath(args []string) string {
	var words []string
	for _, a := range args {
		if strings.HasPrefix(a, "-") {
			break
		}
		words = append(words, a)
	}
	return strings.Join(words, " ")
}

// Every command that can change Google Play must be in writeAttempts, so a
// command added later cannot slip past the policy tests.
func TestPolicyTestsCoverEveryWritingCommand(t *testing.T) {
	covered := map[string]bool{}
	for _, args := range writeAttempts(t) {
		path := commandPath(args)
		if strings.HasPrefix(path, "api ") {
			path = "api"
		}
		covered[path] = true
	}
	// These accept --confirm and ignore it, because they change nothing
	// on Google Play; `playship api` sends the same requests without it.
	for _, path := range []string{"edits create", "edits validate", "edits delete"} {
		covered[path] = true
	}
	var missing []string
	var walk func(cmd *cobra.Command)
	walk = func(cmd *cobra.Command) {
		for _, sub := range cmd.Commands() {
			walk(sub)
		}
		if !cmd.Runnable() || cmd.Flags().Lookup("confirm") == nil {
			return
		}
		path := strings.TrimPrefix(cmd.CommandPath(), "playship ")
		if !covered[path] {
			missing = append(missing, path)
		}
	}
	walk(NewRootCmd("test", Streams{}))
	if len(missing) > 0 {
		t.Errorf("commands with --confirm that the policy tests do not exercise: %s", strings.Join(missing, ", "))
	}
}

// no-production lets an agent ship to testing tracks and refuses the
// production track before anything is sent, a dry run included.
func TestPolicyNoProduction(t *testing.T) {
	aab := writeFile(t, "app.aab", "x")
	for _, args := range [][]string{
		{"publish", "--aab", aab, "--track", "production", "--confirm"},
		{"publish", "--aab", aab, "--track", "wear:production", "--dry-run"},
		{"releases", "create", "--track", "production", "--version-code", "42", "--confirm"},
		{"releases", "promote", "--from", "internal", "--to", "production", "--confirm"},
		{"releases", "rollout", "--track", "production", "--fraction", "0.5", "--confirm"},
		{"releases", "halt", "--track", "production", "--confirm"},
		{"releases", "watch", "--track", "production", "--crash-rate-above", "1%", "--halt", "--dry-run"},
		{"releases", "complete", "--track", "production", "--confirm"},
		{"api", "PUT", "applications/{package}/edits/e1/tracks/production", "--body", "{}", "--confirm"},
	} {
		f, srv := newFakePlay(t)
		res := runPolicy(t, srv, "no-production", args...)
		if res.code != ExitPolicy || !strings.Contains(res.stderr, "refused by the no-production policy") {
			t.Errorf("%v: exit %d, stderr %q", args, res.code, res.stderr)
		}
		if len(f.calls) != 0 {
			t.Errorf("%v: made API calls: %v", args, f.calls)
		}
	}

	f, srv := newFakePlay(t)
	f.on("POST /upload"+editPath+"/bundles", 200, `{"versionCode":42}`)
	f.on("PUT "+editPath+"/tracks/internal", 200, `{"track":"internal"}`)
	res := runPolicy(t, srv, "no-production", "publish", "--aab", aab, "--track", "internal", "--confirm")
	if res.code != ExitOK {
		t.Fatalf("testing track: exit %d: %s", res.code, res.stderr)
	}
	f.assertCalls("POST "+appPrefix+"/edits", "POST /upload"+editPath+"/bundles?uploadType=media", "PUT "+editPath+"/tracks/internal", "POST "+editPath+":commit")

	// The MCP server may apply changes under it.
	if res := runPolicy(t, srv, "no-production", "mcp", "--allow-apply"); res.code == ExitPolicy {
		t.Errorf("mcp --allow-apply refused: %s", res.stderr)
	}
}

// What the server receives is what counts: none of these may reach it.
func TestPolicyCoversUnusualAPIPaths(t *testing.T) {
	for _, tt := range []struct {
		policy, method, path string
		code                 int
	}{
		{"dry-run", "POST", "applications/{package}/edits/e1:commit#", ExitUsage},
		{"dry-run", "POST", "applications/{package}/edits/e1%3Acommit", ExitPolicy},
		{"no-production", "PUT", "applications/{package}/edits/e1/tracks/production#", ExitUsage},
		{"no-production", "PUT", "applications/{package}/edits/e1/tracks/%70roduction", ExitPolicy},
		{"no-production", "PUT", "applications/{package}/edits/e1/tracks/production/", ExitPolicy},
	} {
		f, srv := newFakePlay(t)
		res := runPolicy(t, srv, tt.policy, "api", tt.method, tt.path, "--confirm")
		if res.code != tt.code || len(f.calls) != 0 {
			t.Errorf("%s: %s %s: exit = %d, want %d; calls %v (%s)", tt.policy, tt.method, tt.path, res.code, tt.code, f.calls, res.stderr)
		}
	}
}
