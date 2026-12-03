package play

import (
	"net/http"
	"strings"
	"testing"
)

// Every entry must recognise its own example, and only one entry may claim
// a given example, or the order of the list would silently decide.
func TestKnownErrorsMatchTheirExamples(t *testing.T) {
	seen := map[string]bool{}
	for i, k := range KnownErrors {
		if k.Title == "" || k.Example == "" || k.Cause == "" || k.Fix == "" || k.Source == "" || len(k.Match) == 0 {
			t.Errorf("entry %d (%q) has an empty field", i, k.Title)
			continue
		}
		if seen[k.Title] {
			t.Errorf("duplicate title %q", k.Title)
		}
		seen[k.Title] = true
		if k.Source != sourceLive && !strings.HasPrefix(k.Source, "https://") {
			t.Errorf("%q: source %q is neither live nor a link", k.Title, k.Source)
		}
		for _, fragment := range k.Match {
			if fragment != strings.ToLower(fragment) || len(fragment) < 8 {
				t.Errorf("%q: fragment %q must be lowercase and specific", k.Title, fragment)
			}
		}
		e := &APIError{StatusCode: http.StatusForbidden, Message: k.Example}
		got, ok := e.Known()
		if !ok || got.Title != k.Title {
			t.Errorf("%q: its example matched %q (found: %v)", k.Title, got.Title, ok)
		}
		// The text is shown to people: full sentences, and no blame on
		// permissions unless that is the cause.
		for _, text := range []string{k.Cause, k.Fix} {
			if !strings.HasSuffix(text, ".") {
				t.Errorf("%q: %q should end with a full stop", k.Title, text)
			}
		}
	}
}

// The catalog exists because Google reports unrelated refusals with the
// same status. None of these may be explained as a missing permission.
func TestKnownErrorsAreNotBlamedOnPermissions(t *testing.T) {
	for _, k := range KnownErrors {
		e := newAPIError(http.MethodPost, "/x", http.StatusForbidden,
			[]byte(`{"error":{"code":403,"status":"PERMISSION_DENIED","message":"`+strings.ReplaceAll(k.Example, `"`, `\"`)+`"}}`))
		if e.Message != k.Example {
			t.Fatalf("%q: example did not survive the round trip: %q", k.Title, e.Message)
		}
		hint := e.Hint()
		if hint != k.Hint() {
			t.Errorf("%q: Hint() = %q", k.Title, hint)
		}
		if strings.Contains(hint, "Users and permissions") && !strings.Contains(strings.ToLower(k.Example), "permission") {
			t.Errorf("%q: hint blames permissions", k.Title)
		}
	}
}

func TestUnknownErrorsFallBackToTheStatus(t *testing.T) {
	tests := []struct {
		status int
		msg    string
		path   string
		want   string
	}{
		{403, "The caller does not have permission", "/x", "Users and permissions"},
		{403, "Something new that this version has never seen.", "/x", ""},
		{401, "Invalid Credentials", "/x", "auth status --validate"},
		{404, "Not found.", APIPrefix + "/applications/com.example/edits/e1/listings/de-DE", "edit may have expired"},
		{404, "Package not found: com.example.", APIPrefix + "/applications/com.example/reviews", "Check the package name"},
		{429, "Too many requests.", "/x", "limits how often"},
		{500, "Internal error encountered.", "/x", "server error"},
	}
	for _, tt := range tests {
		e := &APIError{StatusCode: tt.status, Message: tt.msg, Path: tt.path}
		hint := e.Hint()
		if (tt.want == "") != (hint == "") || !strings.Contains(hint, tt.want) {
			t.Errorf("%d %q: Hint = %q, want it to contain %q", tt.status, tt.msg, hint, tt.want)
		}
	}
}
