package cli

import (
	"strings"
	"testing"
)

// `edits create` prints the edit ID, so the other edits commands take it as
// their argument as well as with --edit.
func TestEditsCommandsTakeTheEditIDAsArgument(t *testing.T) {
	tests := []struct {
		args []string
		call string
	}{
		{[]string{"edits", "get", "e1"}, "GET " + editPath},
		{[]string{"edits", "validate", "e1"}, "POST " + editPath + ":validate"},
		{[]string{"edits", "delete", "e1"}, "DELETE " + editPath},
		{[]string{"edits", "commit", "e1", "--confirm"}, "POST " + editPath + ":commit"},
		{[]string{"edits", "delete", "--edit", "e1"}, "DELETE " + editPath},
		{[]string{"edits", "delete", "e1", "--edit", "e1"}, "DELETE " + editPath},
	}
	for _, tt := range tests {
		t.Run(strings.Join(tt.args, " "), func(t *testing.T) {
			f, srv := newFakePlay(t)
			f.on("GET "+editPath, 200, `{"id":"e1"}`)
			res := run(t, srv, tt.args...)
			if res.code != ExitOK {
				t.Fatalf("exit %d: %s", res.code, res.stderr)
			}
			f.assertCalls(tt.call)
		})
	}
}

func TestEditsCommandsRejectAmbiguousEditIDs(t *testing.T) {
	tests := []struct {
		args []string
		want string
	}{
		{[]string{"edits", "delete"}, "pass it as an argument or with --edit"},
		{[]string{"edits", "delete", "e1", "--edit", "e2"}, "two edit IDs"},
		{[]string{"edits", "delete", "e1", "e2"}, "takes one edit ID, got 2 arguments"},
		{[]string{"edits", "commit", "e1"}, "pass --confirm"},
	}
	for _, tt := range tests {
		t.Run(strings.Join(tt.args, " "), func(t *testing.T) {
			f, srv := newFakePlay(t)
			res := run(t, srv, tt.args...)
			if res.code != ExitUsage {
				t.Errorf("exit = %d, want %d", res.code, ExitUsage)
			}
			if !strings.Contains(res.stderr, tt.want) {
				t.Errorf("stderr = %q, want %q", res.stderr, tt.want)
			}
			f.assertCalls()
		})
	}
}

// Opening, validating and deleting an edit change nothing on Google Play.
// The edits commands and `playship api` must agree on that: both send these
// requests without --confirm, and both accept it.
func TestEditsAndAPIAgreeOnConfirm(t *testing.T) {
	tests := []struct {
		args []string
		call string
	}{
		{[]string{"edits", "create"}, "POST " + appPrefix + "/edits"},
		{[]string{"edits", "create", "--confirm"}, "POST " + appPrefix + "/edits"},
		{[]string{"api", "POST", "applications/{package}/edits"}, "POST " + appPrefix + "/edits"},
		{[]string{"api", "POST", "applications/{package}/edits", "--confirm"}, "POST " + appPrefix + "/edits"},
		{[]string{"edits", "validate", "e1", "--confirm"}, "POST " + editPath + ":validate"},
		{[]string{"api", "POST", "applications/{package}/edits/e1:validate"}, "POST " + editPath + ":validate"},
		{[]string{"edits", "delete", "e1", "--confirm"}, "DELETE " + editPath},
		{[]string{"api", "DELETE", "applications/{package}/edits/e1"}, "DELETE " + editPath},
	}
	for _, tt := range tests {
		t.Run(strings.Join(tt.args, " "), func(t *testing.T) {
			f, srv := newFakePlay(t)
			res := run(t, srv, tt.args...)
			if res.code != ExitOK {
				t.Fatalf("exit %d: %s", res.code, res.stderr)
			}
			f.assertCalls(tt.call)
		})
	}
}

// The ignored --confirm is not advertised.
func TestIgnoredConfirmIsHidden(t *testing.T) {
	_, srv := newFakePlay(t)
	res := run(t, srv, "edits", "create", "--help")
	if res.code != ExitOK {
		t.Fatalf("exit %d: %s", res.code, res.stderr)
	}
	if strings.Contains(res.stdout, "--confirm") {
		t.Errorf("help shows --confirm:\n%s", res.stdout)
	}
}
