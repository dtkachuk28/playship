package play

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestParsePolicyAndStricter(t *testing.T) {
	for in, want := range map[string]Policy{"": PolicyFull, "full": PolicyFull, " Dry-Run ": PolicyDryRun, "READ-ONLY": PolicyReadOnly} {
		got, err := ParsePolicy(in)
		if err != nil || got != want {
			t.Errorf("ParsePolicy(%q) = %q, %v", in, got, err)
		}
	}
	// A typo must never be read as "allow everything".
	for _, bad := range []string{"readonly", "read_only", "dryrun", "none", "true", "1"} {
		if p, err := ParsePolicy(bad); err == nil {
			t.Errorf("ParsePolicy(%q) = %q, want an error", bad, p)
		}
	}
	tests := []struct{ a, b, want Policy }{
		{PolicyFull, PolicyFull, PolicyFull},
		{PolicyFull, PolicyDryRun, PolicyDryRun},
		{PolicyReadOnly, PolicyDryRun, PolicyReadOnly},
		{PolicyDryRun, PolicyReadOnly, PolicyReadOnly},
		{"", PolicyDryRun, PolicyDryRun},
	}
	for _, tt := range tests {
		if got := Stricter(tt.a, tt.b); got != tt.want {
			t.Errorf("Stricter(%q, %q) = %q, want %q", tt.a, tt.b, got, tt.want)
		}
	}
}

func TestPolicyCheck(t *testing.T) {
	const app = APIPrefix + "/applications/com.example"
	requests := []struct {
		name         string
		method, path string
		dryRun       bool // allowed under dry-run
		readOnly     bool // allowed under read-only
	}{
		{"read a track", http.MethodGet, app + "/edits/e1/tracks/production", true, true},
		{"read reviews", http.MethodGet, app + "/reviews", true, true},
		{"read release summaries", http.MethodGet, app + "/tracks/production/releases", true, true},
		{"open an edit", http.MethodPost, app + "/edits", true, true},
		{"discard an edit", http.MethodDelete, app + "/edits/e1", true, true},
		{"validate an edit", http.MethodPost, app + "/edits/e1:validate", true, false},
		{"change a track in an edit", http.MethodPut, app + "/edits/e1/tracks/production", true, false},
		{"patch a listing in an edit", http.MethodPatch, app + "/edits/e1/listings/en-US", true, false},
		{"upload a bundle into an edit", http.MethodPost, app + "/edits/e1/bundles", true, false},
		{"delete images in an edit", http.MethodDelete, app + "/edits/e1/listings/en-US/icon", true, false},
		{"commit an edit", http.MethodPost, app + "/edits/e1:commit", false, false},
		{"reply to a review", http.MethodPost, app + "/reviews/r1:reply", false, false},
		{"internal app sharing upload", http.MethodPost, APIPrefix + "/applications/internalappsharing/com.example/artifacts/bundle", false, false},
		{"create a subscription", http.MethodPost, app + "/subscriptions", false, false},
		{"delete a product", http.MethodDelete, app + "/oneTimeProducts/coins", false, false},
		{"a package named like the collection", http.MethodPost, APIPrefix + "/applications/edits/reviews/r1:reply", false, false},
		{"commit, with a look-alike suffix", http.MethodPost, app + "/edits/e1:commit/x", true, false},
	}
	for _, r := range requests {
		t.Run(r.name, func(t *testing.T) {
			if err := PolicyFull.Check(r.method, r.path); err != nil {
				t.Errorf("full: %v", err)
			}
			if err := Policy("").Check(r.method, r.path); err != nil {
				t.Errorf("zero value: %v", err)
			}
			for policy, allowed := range map[Policy]bool{PolicyDryRun: r.dryRun, PolicyReadOnly: r.readOnly} {
				err := policy.Check(r.method, r.path)
				var pe *PolicyError
				switch {
				case allowed && err != nil:
					t.Errorf("%s: refused: %v", policy, err)
				case !allowed && !errors.As(err, &pe):
					t.Errorf("%s: allowed, want a PolicyError", policy)
				}
			}
		})
	}
}

// ChangesNothing decides which requests `playship api` sends without
// --confirm: the same ones the edits commands send without it.
func TestChangesNothing(t *testing.T) {
	const app = APIPrefix + "/applications/com.example"
	requests := []struct {
		method, path string
		want         bool
	}{
		{http.MethodGet, app + "/reviews", true},
		{http.MethodPost, app + "/edits", true},
		{http.MethodPost, app + "/edits/e1:validate", true},
		{http.MethodDelete, app + "/edits/e1", true},
		{http.MethodPost, ReportingPrefix + "/apps/com.example/crashRateMetricSet:query", true},
		{http.MethodPost, app + "/edits/e1:commit", false},
		{http.MethodPost, app + "/edits/e1:validate/x", false},
		{http.MethodPut, app + "/edits/e1/tracks/beta", false},
		{http.MethodDelete, app + "/edits/e1/listings/en-US", false},
		{http.MethodPut, app + "/edits", false},
		{http.MethodDelete, app + "/edits", false},
		{http.MethodPost, app + "/reviews/r1:reply", false},
		{http.MethodPost, APIPrefix + "/applications/edits/reviews/r1:reply", false},
	}
	for _, r := range requests {
		if got := ChangesNothing(r.method, r.path); got != r.want {
			t.Errorf("ChangesNothing(%s %s) = %v, want %v", r.method, r.path, got, r.want)
		}
	}
}

// The policy is enforced where requests are made, so nothing reaches the
// network: not through Do and not through an upload.
func TestClientRefusesBeforeSending(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls++
		w.Write([]byte(`{}`))
	}))
	defer srv.Close()
	c := newTestClient(srv)
	c.Policy = PolicyDryRun
	ctx := context.Background()
	const app = APIPrefix + "/applications/com.example"

	if _, err := c.CommitEdit(ctx, "com.example", "e1", CommitOptions{}); err == nil || !strings.Contains(err.Error(), "dry-run policy") {
		t.Errorf("commit: err = %v", err)
	}
	if _, err := c.Do(ctx, http.MethodPost, app+"/reviews/r1:reply", nil, map[string]string{"replyText": "x"}); err == nil {
		t.Error("review reply was allowed")
	}
	small := []byte("artifact")
	if _, err := c.Upload(ctx, APIPrefix+"/applications/internalappsharing/com.example/artifacts/bundle", nil, "", bytes.NewReader(small), int64(len(small)), nil); err == nil {
		t.Error("internal sharing upload was allowed")
	}
	large := make([]byte, SimpleUploadLimit+1)
	c.Policy = PolicyReadOnly
	if _, err := c.Upload(ctx, app+"/edits/e1/bundles", nil, "", bytes.NewReader(large), int64(len(large)), nil); err == nil {
		t.Error("an upload into an edit was allowed under read-only")
	}
	if calls != 0 {
		t.Errorf("%d requests reached the server", calls)
	}

	// What the policy allows still works.
	c.Policy = PolicyDryRun
	if _, err := c.Upload(ctx, app+"/edits/e1/bundles", nil, "", bytes.NewReader(small), int64(len(small)), nil); err != nil {
		t.Errorf("upload into an edit under dry-run: %v", err)
	}
	if _, err := c.ValidateEdit(ctx, "com.example", "e1"); err != nil {
		t.Errorf("validate under dry-run: %v", err)
	}
	if calls != 2 {
		t.Errorf("calls = %d, want 2", calls)
	}
}

func TestNoProductionPolicy(t *testing.T) {
	edit := APIPrefix + "/applications/com.example.app/edits/e1"
	refused := []struct{ method, path string }{
		{http.MethodPut, edit + "/tracks/production"},
		{http.MethodPatch, edit + "/tracks/production"},
		{http.MethodPut, edit + "/tracks/wear:production"},
		{http.MethodPut, edit + "/tracks/wear%3Aproduction"},
	}
	for _, r := range refused {
		var pe *PolicyError
		if err := PolicyNoProduction.Check(r.method, r.path); !errors.As(err, &pe) {
			t.Errorf("%s %s: %v, want a PolicyError", r.method, r.path, err)
		}
	}
	allowed := []struct{ method, path string }{
		{http.MethodGet, edit + "/tracks/production"},
		{http.MethodPut, edit + "/tracks/internal"},
		{http.MethodPut, edit + "/tracks/production-candidates"},
		{http.MethodPost, edit + ":commit"},
		{http.MethodPut, edit + "/listings/en-US"},
		{http.MethodPost, APIPrefix + "/applications/com.example.app/reviews/r1:reply"},
	}
	for _, r := range allowed {
		if err := PolicyNoProduction.Check(r.method, r.path); err != nil {
			t.Errorf("%s %s: %v", r.method, r.path, err)
		}
	}
	if !PolicyNoProduction.AllowsApply() || Stricter(PolicyNoProduction, PolicyDryRun) != PolicyDryRun || Stricter(PolicyFull, PolicyNoProduction) != PolicyNoProduction {
		t.Error("no-production ranks between full and dry-run")
	}
}

// A path can be written so that it does not look like what it does. The
// policies and the --confirm check must see through that, or refuse.
func TestPolicySeesThroughUnusualPaths(t *testing.T) {
	const app = APIPrefix + "/applications/com.example"
	const edit = app + "/edits/e1"
	refused := []struct {
		policy       Policy
		method, path string
	}{
		{PolicyDryRun, http.MethodPost, edit + ":commit#"},
		{PolicyDryRun, http.MethodPost, edit + ":commit?x"},
		{PolicyDryRun, http.MethodPost, edit + ":commit/"},
		{PolicyDryRun, http.MethodPost, edit + "%3Acommit"},
		{PolicyDryRun, http.MethodPost, edit + "%3acommi%74"},
		{PolicyDryRun, http.MethodPost, edit + "/x/../../e1:commit"},
		{PolicyDryRun, http.MethodPost, edit + "/x/%2E%2E/%2e%2e/e1:commit"},
		{PolicyDryRun, http.MethodPost, edit + "/bad%zz"},
		{PolicyNoProduction, http.MethodPut, edit + "/tracks/production#"},
		{PolicyNoProduction, http.MethodPut, edit + "/tracks/production/"},
		{PolicyNoProduction, http.MethodPut, edit + "/tracks//production"},
		{PolicyNoProduction, http.MethodPut, edit + "/tracks/./production"},
		{PolicyNoProduction, http.MethodPut, edit + "/tracks/%70roduction"},
		{PolicyNoProduction, http.MethodPut, edit + "/tracks%2Fproduction"},
		{PolicyNoProduction, http.MethodPut, edit + "/tracks/wear%3a%70roduction"},
		{PolicyReadOnly, http.MethodPost, APIPrefix + "/applications/com.example%2Forders%2FX:refund#/edits"},
		{PolicyReadOnly, http.MethodPost, APIPrefix + "/applications/com.example%2Forders%2FX:refund/edits"},
	}
	for _, r := range refused {
		var pe *PolicyError
		if err := r.policy.Check(r.method, r.path); !errors.As(err, &pe) {
			t.Errorf("%s: %s %s: %v, want a PolicyError", r.policy, r.method, r.path, err)
		}
		if ChangesNothing(r.method, r.path) {
			t.Errorf("ChangesNothing(%s %s) = true", r.method, r.path)
		}
	}
	// Names that need encoding are still accepted.
	for _, path := range []string{edit + "/tracks/qa%20team", edit + "/tracks/a%2Fb", edit + "/tracks/wear:beta"} {
		for _, p := range []Policy{PolicyNoProduction, PolicyDryRun} {
			if err := p.Check(http.MethodPut, path); err != nil {
				t.Errorf("%s: %s: %v", p, path, err)
			}
		}
	}
}
