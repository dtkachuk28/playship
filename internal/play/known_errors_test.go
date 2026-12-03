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
		{403, "You are not authorized to do that, for a reason this version has never seen.", "/x", "Users and permissions"},
		{403, "Something new that this version has never seen.", "/x", ""},
		{401, "Invalid Credentials", "/x", "auth status --validate"},
		{404, "Not found.", APIPrefix + "/applications/com.example/edits/e1/listings/de-DE", "edit may have expired"},
		{404, "Package not found: com.example.", APIPrefix + "/applications/com.example/reviews", "Check the package name"},
		{404, "Requested entity was not found.", APIPrefix + "/applications/com.example/reviews", "Check the package name"},
		{429, "Too many requests.", "/x", "limits how often"},
		{500, "Internal error encountered.", "/x", "server error"},
		{503, "The service is currently unavailable.", "/x", "server error"},
	}
	for _, tt := range tests {
		e := &APIError{StatusCode: tt.status, Message: tt.msg, Path: tt.path}
		hint := e.Hint()
		if (tt.want == "") != (hint == "") || !strings.Contains(hint, tt.want) {
			t.Errorf("%d %q: Hint = %q, want it to contain %q", tt.status, tt.msg, hint, tt.want)
		}
	}
}

// Google answers 403 both for "you may not" and for "this content is not
// acceptable", and some content refusals even mention permissions. Only
// entries marked Access may be treated as a permission problem, which
// decides the exit code.
func TestOnlyAccessEntriesArePermissionErrors(t *testing.T) {
	access := 0
	for _, k := range KnownErrors {
		e := &APIError{StatusCode: http.StatusForbidden, Status: "PERMISSION_DENIED", Message: k.Example}
		if got := e.PermissionDenied(); got != k.Access {
			t.Errorf("%q: PermissionDenied() = %v, want %v", k.Title, got, k.Access)
		}
		if k.Access {
			access++
		}
	}
	if access == 0 {
		t.Error("no entry is marked Access")
	}
	// The messages that sent users of other tools the wrong way.
	for _, msg := range []string{
		"You must let us know whether your app uses any Foreground Service permissions.",
		"Release artifacts require permissions that are missing from permission declaration.",
		"All uploaded bundles must be signed. Please sign the bundle using jarsigner.",
		"Version code 7 has already been used.",
	} {
		e := &APIError{StatusCode: http.StatusForbidden, Status: "PERMISSION_DENIED", Message: msg}
		if e.PermissionDenied() {
			t.Errorf("%q is treated as a permission error", msg)
		}
		if hint := e.Hint(); hint == "" || strings.Contains(hint, "Users and permissions") {
			t.Errorf("%q: hint = %q", msg, hint)
		}
	}
}

// One entry may list several fragments; each must select that entry.
func TestKnownErrorVariants(t *testing.T) {
	for msg, title := range map[string]string{
		"APK specifies a version code that has already been used.":                                     "Version code already used",
		"HALTED release must have fraction":                                                            "Staged rollout without a fraction",
		"DRAFT release must not have fraction":                                                         "Rollout fraction on a release that cannot have one",
		"Staged rollout is not permitted on draft app.":                                                "App never published",
		"APK has not been signed with the upload certificate.":                                         "Signed with the wrong key",
		"APK has been signed with a different certificate to previous APKs.":                           "Signed with the wrong key",
		"No application was found for the given package name.":                                         "Package not found",
		"You must let us know whether your app includes any health features.":                          "Declaration missing in Play Console",
		"User fraction must be lower than one.":                                                        "Rollout fraction out of range",
		"Google Play Developer Reporting API has not been used in project 1 before or it is disabled.": "API not enabled in the Google Cloud project",
	} {
		got, ok := (&APIError{StatusCode: http.StatusBadRequest, Message: msg}).Known()
		if !ok || got.Title != title {
			t.Errorf("%q matched %q, want %q", msg, got.Title, title)
		}
	}
}
