package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

const testPkg = "com.example.playshipsandbox"

// sandbox is a stand-in for Google Play that remembers what it was told
// and applies the rules its reference documents: IDs are used once, and
// only something that was never active can be deleted from a subscription.
type sandbox struct {
	mu         sync.Mutex
	tracks     string
	items      map[string]object // "subscriptions/a", "subscriptions/a/basePlans/b/offers/c", ...
	used       map[string]bool
	calls      int
	refuse     string // a path ending that is refused
	wentActive map[string]bool

	noPreOrders bool
}

func newSandbox(t *testing.T) *sandbox {
	t.Helper()
	settleWait = time.Millisecond
	s := &sandbox{
		tracks: `{"tracks":[{"track":"production"},{"track":"internal","releases":[{"status":"completed"}]}]}`,
		items:  map[string]object{}, used: map[string]bool{}, wentActive: map[string]bool{},
	}
	srv := httptest.NewServer(s)
	t.Cleanup(srv.Close)
	t.Setenv("PLAYSHIP_API_BASE_URL", srv.URL)
	t.Setenv("PLAYSHIP_ACCESS_TOKEN", "test-token")
	t.Setenv("PLAYSHIP_CONFIG", t.TempDir()+"/config.json")
	t.Setenv("HOME", t.TempDir())
	t.Setenv("PLAYSHIP_POLICY", "")
	t.Setenv("PLAYSHIP_PROFILE", "")
	return s
}

func (s *sandbox) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls++
	path := strings.TrimPrefix(r.URL.Path, "/androidpublisher/v3/applications/"+testPkg+"/")
	path = strings.Replace(path, "onetimeproducts", "oneTimeProducts", 1)
	var body object
	if r.Body != nil {
		_ = json.NewDecoder(r.Body).Decode(&body)
	}
	answer, err := s.serve(r.Method, path, r, body)
	w.Header().Set("Content-Type", "application/json")
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(object{"error": object{"code": 400, "message": err.Error(), "status": "FAILED_PRECONDITION"}})
		return
	}
	if text, ok := answer.(string); ok {
		fmt.Fprint(w, text)
		return
	}
	_ = json.NewEncoder(w).Encode(answer)
}

func (s *sandbox) serve(method, path string, r *http.Request, body object) (any, error) {
	path, verb, _ := strings.Cut(path, ":")
	if s.refuse != "" && strings.HasSuffix(path+":"+verb, s.refuse) {
		return nil, fmt.Errorf("refused for the test")
	}
	switch {
	case path == "edits":
		return object{"id": "e1"}, nil
	case path == "edits/e1/tracks":
		return s.tracks, nil
	case path == "edits/e1":
		return object{}, nil
	case path == "pricing":
		return object{"regionVersion": object{"version": "2026/01"}}, nil
	}
	parts := strings.Split(path, "/")
	kind := parts[len(parts)-1]
	switch {
	case strings.HasPrefix(verb, "batch"):
		var results []any
		requests, _ := body["requests"].([]any)
		if len(requests) == 0 {
			return nil, fmt.Errorf("no requests")
		}
		for _, raw := range requests {
			result, err := s.batchItem(path, verb, raw.(object))
			if err != nil {
				return nil, err
			}
			results = append(results, result)
		}
		return object{"oneTimeProductOffers": results}, nil
	case verb == "migratePrices":
		if s.items[path]["state"] != "ACTIVE" || len(body["regionalPriceMigrations"].([]any)) == 0 {
			return nil, fmt.Errorf("nothing to migrate on %s", path)
		}
		return object{}, nil
	case verb != "":
		return s.setState(path, map[string]string{"activate": "ACTIVE", "deactivate": "INACTIVE", "cancel": "CANCELLED"}[verb])
	case method == http.MethodPost:
		id, _ := body[idField(kind)].(string)
		if q := r.URL.Query().Get(idField(kind)); q != "" {
			id = q
		}
		if r.URL.Query().Get("regionsVersion.version") == "" {
			return nil, fmt.Errorf("regionsVersion is required")
		}
		return s.create(path+"/"+id, body)
	case method == http.MethodPatch:
		return s.patch(path, body, r.URL.Query().Get("updateMask"), r.URL.Query().Get("allowMissing") == "true")
	case method == http.MethodDelete:
		return object{}, s.remove(path)
	case idField(kind) != "":
		list := kind
		if kind == "offers" {
			list = map[string]string{"subscriptions": "subscriptionOffers", "oneTimeProducts": "oneTimeProductOffers"}[parts[0]]
		}
		// "-" stands for every parent.
		pattern := regexp.MustCompile("^" + strings.ReplaceAll(path, "-", "[^/]+") + "/[^/]+$")
		found := []any{}
		for key := range s.items {
			if pattern.MatchString(key) {
				found = append(found, s.view(key))
			}
		}
		return object{list: found}, nil
	}
	if s.items[path] == nil {
		return nil, fmt.Errorf("%s was not found", path)
	}
	return s.view(path), nil
}

func (s *sandbox) batchItem(path, verb string, req object) (any, error) {
	child := func(from object) string {
		for _, f := range []string{"offerId", "purchaseOptionId", "productId"} {
			if id, _ := from[f].(string); id != "" {
				return path + "/" + id
			}
		}
		return path + "/"
	}
	switch verb {
	case "batchGet":
		key := child(req)
		if s.items[key] == nil {
			return nil, fmt.Errorf("%s was not found", key)
		}
		return s.view(key), nil
	case "batchDelete":
		return object{}, s.remove(child(req))
	case "batchUpdateStates":
		for field, state := range map[string]string{"activatePurchaseOptionRequest": "ACTIVE", "deactivatePurchaseOptionRequest": "INACTIVE"} {
			if ref, ok := req[field].(object); ok {
				return s.setState(child(ref), state)
			}
		}
	case "batchUpdate":
		for _, field := range []string{"oneTimeProductOffer", "oneTimeProduct", "subscription"} {
			if obj, ok := req[field].(object); ok {
				mask, _ := req["updateMask"].(string)
				if mask == "" || req["regionsVersion"] == nil {
					return nil, fmt.Errorf("updateMask and regionsVersion are required")
				}
				return s.patch(child(obj), obj, mask, req["allowMissing"] == true)
			}
		}
	}
	return nil, fmt.Errorf("unexpected %s", verb)
}

func idField(kind string) string {
	return map[string]string{
		"subscriptions": "productId", "oneTimeProducts": "productId", "basePlans": "basePlanId",
		"purchaseOptions": "purchaseOptionId", "offers": "offerId",
	}[kind]
}

// split keeps base plans and purchase options as items of their own.
func (s *sandbox) split(key string, obj object) {
	for _, list := range []string{"basePlans", "purchaseOptions"} {
		children, ok := obj[list].([]any)
		if !ok {
			continue
		}
		delete(obj, list)
		for _, raw := range children {
			child := raw.(object)
			childKey := key + "/" + list + "/" + child[idField(list)].(string)
			child["state"] = "DRAFT"
			if old := s.items[childKey]; old != nil {
				child["state"] = old["state"]
			}
			s.items[childKey] = child
		}
	}
}

func (s *sandbox) view(key string) object {
	out := object{}
	for k, v := range s.items[key] {
		out[k] = v
	}
	for _, list := range []string{"basePlans", "purchaseOptions"} {
		var children []any
		for k, v := range s.items {
			if rest, ok := strings.CutPrefix(k, key+"/"+list+"/"); ok && !strings.Contains(rest, "/") {
				children = append(children, v)
			}
		}
		if children != nil {
			out[list] = children
		}
	}
	return out
}

func (s *sandbox) create(key string, obj object) (any, error) {
	if s.used[key] {
		return nil, fmt.Errorf("%s has been used before", key)
	}
	if obj["packageName"] != testPkg {
		return nil, fmt.Errorf("packageName is required")
	}
	if err := soldOneWay(obj); err != nil {
		return nil, err
	}
	s.used[key] = true
	if strings.Contains(key, "/offers/") {
		if err := s.offerAllowed(obj); err != nil {
			return nil, err
		}
		obj["state"] = "DRAFT"
	}
	s.split(key, obj)
	s.items[key] = obj
	return s.view(key), nil
}

// offerAllowed applies Google Play's rules for one-time product offers.
func (s *sandbox) offerAllowed(offer object) error {
	if s.noPreOrders && offer["preOrderOffer"] != nil {
		return fmt.Errorf("Pre-order offers are not enabled.") //nolint:staticcheck // Google's wording
	}
	for _, kind := range []string{"preOrderOffer", "discountedOffer"} {
		terms, _ := offer[kind].(object)
		for _, f := range []string{"startTime", "endTime", "releaseTime"} {
			if at, ok := terms[f].(string); ok && !strings.HasSuffix(at, ":00Z") {
				return fmt.Errorf("the offer %s %s is not aligned to the start of a minute", f, at)
			}
		}
	}
	return nil
}

// soldOneWay refuses, as Google Play does, a product that is on sale and
// open for pre-order in the same country.
func soldOneWay(product object) error {
	seen := map[any]any{}
	options, _ := product["purchaseOptions"].([]any)
	for _, option := range options {
		regions, _ := option.(object)["regionalPricingAndAvailabilityConfigs"].([]any)
		for _, r := range regions {
			region, availability := r.(object)["regionCode"], r.(object)["availability"]
			if before, ok := seen[region]; ok && before != availability {
				return fmt.Errorf("%v is both %v and %v", region, before, availability)
			}
			seen[region] = availability
		}
	}
	return nil
}

func (s *sandbox) patch(key string, obj object, mask string, allowMissing bool) (any, error) {
	if s.items[key] == nil {
		if !allowMissing {
			return nil, fmt.Errorf("%s was not found", key)
		}
		return s.create(key, obj)
	}
	fields := strings.Split(mask, ",")
	for k := range obj {
		if !slices.Contains(fields, k) {
			delete(obj, k)
		}
	}
	s.split(key, obj)
	for k, v := range obj {
		s.items[key][k] = v
	}
	return s.view(key), nil
}

func (s *sandbox) setState(key, state string) (any, error) {
	if s.items[key] == nil {
		return nil, fmt.Errorf("%s was not found", key)
	}
	if s.items[key]["preOrderOffer"] != nil && state == "INACTIVE" {
		return nil, fmt.Errorf("a pre-order can only be cancelled")
	}
	s.items[key]["state"] = state
	s.wentActive[key] = s.wentActive[key] || state == "ACTIVE"
	return object{}, nil
}

func (s *sandbox) remove(key string) error {
	if s.items[key] == nil {
		return fmt.Errorf("%s was not found", key)
	}
	if s.wentActive[key] && strings.Contains(key, "/offers/") {
		return fmt.Errorf("offer %s cannot be deleted", key)
	}
	if strings.HasPrefix(key, "subscriptions/") {
		for k := range s.wentActive {
			if s.wentActive[k] && strings.HasPrefix(k, key) {
				return fmt.Errorf("%s has been active", k)
			}
		}
	}
	for k := range s.items {
		if k == key || strings.HasPrefix(k, key+"/") {
			delete(s.items, k)
		}
	}
	return nil
}

func TestEveryStepAndNothingLeftBehind(t *testing.T) {
	s := newSandbox(t)
	now := time.Date(2026, 12, 23, 12, 0, 17, 0, time.UTC)
	var out bytes.Buffer
	// The second run finds the subscription that the first one kept.
	for run := range 2 {
		out.Reset()
		if err := check(context.Background(), &out, testPkg, true, now.Add(time.Duration(run)*time.Hour)); err != nil {
			t.Fatalf("run %d: %v\n%s", run+1, err, out.String())
		}
	}
	for key := range s.items {
		if !strings.HasPrefix(key, "subscriptions/"+permanentID) {
			t.Errorf("left behind: %s", key)
		}
		if state := s.items[key]["state"]; state == "ACTIVE" {
			t.Errorf("still active: %s", key)
		}
	}

	// A command added to these groups has to be tried here too.
	surface, err := os.ReadFile("../../../docs/surface.txt")
	if err != nil {
		t.Fatal(err)
	}
	_, accepted, _ := strings.Cut(out.String(), "Accepted by Google Play")
	_, accepted, _ = strings.Cut(strings.TrimSpace(accepted), ": ")
	tried := strings.Split(accepted, ", ")
	commands := regexp.MustCompile(`(?m)^(?:stable|experimental) ((?:products|subscriptions|catalog)(?: [a-z-]+)*)$`).
		FindAllStringSubmatch(string(surface), -1)
	if len(commands) < 30 {
		t.Fatalf("found only %d commands in surface.txt", len(commands))
	}
	for _, m := range commands {
		if !slices.Contains(tried, m[1]) {
			t.Errorf("%q is not tried", m[1])
		}
	}
}

func TestAnAppWithoutPreOrders(t *testing.T) {
	s := newSandbox(t)
	s.noPreOrders = true
	var out bytes.Buffer
	if err := check(context.Background(), &out, testPkg, true, time.Now()); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if !strings.Contains(out.String(), "skipped products offers create") {
		t.Errorf("the skipped step is not shown:\n%s", out.String())
	}
	if _, accepted, _ := strings.Cut(out.String(), "Accepted by"); strings.Contains(accepted, "products offers cancel") {
		t.Errorf("a command that never ran is called accepted: %s", accepted)
	}
}

func TestARefusalIsReported(t *testing.T) {
	s := newSandbox(t)
	s.refuse = "/offers/launch:activate"
	var out bytes.Buffer
	err := check(context.Background(), &out, testPkg, true, time.Now())
	if err == nil || !strings.Contains(err.Error(), "products offers activate") {
		t.Fatalf("error %v", err)
	}
	if !strings.Contains(out.String(), "refused for the test") {
		t.Errorf("Google Play's message is missing:\n%s", out.String())
	}
	if _, accepted, _ := strings.Cut(out.String(), "Accepted by"); strings.Contains(accepted, "products offers activate") {
		t.Errorf("a command that failed once is called accepted: %s", accepted)
	}
}

func TestOnlyASandboxIsTouched(t *testing.T) {
	for name, tc := range map[string]struct {
		pkg, tracks string
		confirm     bool
		want        string
		calls       bool
	}{
		"no package":        {confirm: true, want: "set PLAYSHIP_SANDBOX_PACKAGE"},
		"a real app":        {pkg: "com.example.app", confirm: true, want: "does not look like a sandbox"},
		"sandbox elsewhere": {pkg: "com.sandbox.app", confirm: true, want: "does not look like a sandbox"},
		"no --confirm":      {pkg: testPkg, want: "pass --confirm"},
		"in production": {pkg: testPkg, confirm: true, calls: true, want: "has a release in production",
			tracks: `{"tracks":[{"track":"production","releases":[{"status":"inProgress"}]}]}`},
		"no tracks": {pkg: testPkg, confirm: true, calls: true, want: "listed no tracks", tracks: `{}`},
	} {
		t.Run(name, func(t *testing.T) {
			s := newSandbox(t)
			s.tracks = tc.tracks
			err := check(context.Background(), &bytes.Buffer{}, tc.pkg, tc.confirm, time.Now())
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error %v, want %q", err, tc.want)
			}
			if !tc.calls && s.calls > 0 {
				t.Errorf("sent %d requests", s.calls)
			}
			if len(s.items) > 0 {
				t.Errorf("made %d items", len(s.items))
			}
		})
	}
}
