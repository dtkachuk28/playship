package play

import (
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
)

// Policy limits what a client may send to Google Play. It is enforced here,
// in the one place every request passes through, so it holds for every
// command, including the raw api command and any command added later that
// forgets its own check.
type Policy string

const (
	// PolicyFull allows everything. It is the default.
	PolicyFull Policy = "full"
	// PolicyNoProduction allows everything except changing the production
	// track: releasing, promoting, rolling out, halting or completing on
	// production. Changes staged in an edit count too, since an edit
	// staged now can be committed later.
	PolicyNoProduction Policy = "no-production"
	// PolicyDryRun allows reading and rehearsing changes inside an edit,
	// and refuses anything that would take effect: committing an edit, and
	// every write that is not staged in an edit.
	PolicyDryRun Policy = "dry-run"
	// PolicyReadOnly allows reading only.
	PolicyReadOnly Policy = "read-only"
)

// Policies lists the valid policy names, least to most restrictive.
var Policies = []Policy{PolicyFull, PolicyNoProduction, PolicyDryRun, PolicyReadOnly}

// ParsePolicy reads a policy name. An empty string is PolicyFull. Unknown
// names are an error, never a silent fallback to allowing everything.
func ParsePolicy(s string) (Policy, error) {
	switch p := Policy(strings.ToLower(strings.TrimSpace(s))); p {
	case "":
		return PolicyFull, nil
	case PolicyFull, PolicyNoProduction, PolicyDryRun, PolicyReadOnly:
		return p, nil
	}
	return "", fmt.Errorf("unknown policy %q (want full, no-production, dry-run or read-only)", s)
}

func (p Policy) rank() int {
	// dry-run ranks above no-production: it applies nothing, so a
	// production change it rehearses never takes effect.
	switch p {
	case PolicyReadOnly:
		return 3
	case PolicyDryRun:
		return 2
	case PolicyNoProduction:
		return 1
	}
	return 0
}

// Stricter returns the more restrictive of two policies.
func Stricter(a, b Policy) Policy {
	if b.rank() > a.rank() {
		return b
	}
	return a
}

// AllowsApply reports whether changes may take effect under the policy.
func (p Policy) AllowsApply() bool { return p.rank() <= 1 }

// AllowsDryRun reports whether changes may be rehearsed under the policy.
func (p Policy) AllowsDryRun() bool { return p.rank() <= 2 }

// PolicyError is a request refused by the policy before it was sent.
type PolicyError struct {
	Policy Policy
	// Action says what was refused, in words.
	Action string
}

func (e *PolicyError) Error() string {
	return fmt.Sprintf("refused by the %s policy: %s", e.Policy, e.Action)
}

var (
	// editRoot matches the edits collection of an app: .../applications/{package}/edits
	editRoot = regexp.MustCompile(`^` + regexp.QuoteMeta(APIPrefix) + `/applications/[^/]+/edits$`)
	// editItem matches one edit and anything inside it.
	editItem = regexp.MustCompile(`^` + regexp.QuoteMeta(APIPrefix) + `/applications/[^/]+/edits/[^/:]+`)
	// productionTrack matches the production track inside an edit,
	// including a form factor's, such as wear:production.
	productionTrack = regexp.MustCompile(`^` + regexp.QuoteMeta(APIPrefix) + `/applications/[^/]+/edits/[^/:]+/tracks/(?:[^/]+:)?production$`)
	// metricQuery matches a vitals metric set's query method. The
	// Reporting API has no method that changes anything; its queries are
	// POSTs only because they carry a body.
	metricQuery = regexp.MustCompile(`^` + regexp.QuoteMeta(ReportingPrefix) + `/apps/[^/]+/[A-Za-z]+MetricSet:query$`)
)

// readings returns the ways a server may read a request path: as written,
// and with its percent-encoding decoded. A rule has to hold for both, so
// that edits/e1%3Acommit is not mistaken for an edit with an odd name.
//
// ok is false for a path that has no single clear reading: one with a
// fragment or a query, which are cut off or split before sending, or with
// empty, "." or ".." segments, which a server may collapse. No path that
// playship builds itself looks like that.
func readings(path string) (forms []string, ok bool) {
	decoded, err := url.PathUnescape(path)
	if err != nil || strings.ContainsAny(path, "?#") {
		return nil, false
	}
	for _, seg := range strings.Split(strings.TrimPrefix(decoded, "/"), "/") {
		if seg == "" || seg == "." || seg == ".." {
			return nil, false
		}
	}
	return []string{path, decoded}, true
}

// ChangesNothing reports whether a request leaves the app as it is on
// Google Play: a read-only POST, or opening, validating or deleting an edit.
// Opening an edit only invalidates another open edit, which is not live.
func ChangesNothing(method, path string) bool {
	if method == http.MethodGet {
		return true
	}
	forms, ok := readings(path)
	if !ok {
		return false
	}
	for _, form := range forms {
		if !changesNothing(method, form) {
			return false
		}
	}
	return true
}

func changesNothing(method, path string) bool {
	if IsReadOnlyPost(method, path) {
		return true
	}
	if method == http.MethodPost && editRoot.MatchString(path) {
		return true
	}
	rest := editItem.ReplaceAllString(path, "")
	if rest == path {
		return false
	}
	return (method == http.MethodDelete && rest == "") || (method == http.MethodPost && rest == ":validate")
}

// IsProductionTrack reports whether a track name is a production track,
// such as production or wear:production.
func IsProductionTrack(track string) bool {
	return track == "production" || strings.HasSuffix(track, ":production")
}

// CheckTrack refuses, before any request, a change to a track that the
// policy would refuse once the change is sent, so a refused release does
// not upload its build first.
func (p Policy) CheckTrack(track string) error {
	if p == PolicyNoProduction && IsProductionTrack(track) {
		return &PolicyError{Policy: p, Action: fmt.Sprintf("changing the %s track would reach production users", track)}
	}
	return nil
}

// Check decides whether a request may be sent. path is the API path, as
// passed to Do or Upload, without the upload prefix.
//
// Changes made inside an edit are not live until the edit is committed, so
// the dry-run policy allows them and refuses the commit. Opening and
// deleting an edit change nothing, and reading needs both, so every policy
// allows them.
func (p Policy) Check(method, path string) error {
	if p.rank() == 0 || method == http.MethodGet {
		return nil
	}
	forms, ok := readings(path)
	if !ok {
		return &PolicyError{Policy: p, Action: fmt.Sprintf("the path %s has more than one reading, so what it changes is not clear", RedactPath(path))}
	}
	for _, form := range forms {
		if err := p.check(method, form); err != nil {
			return err
		}
	}
	return nil
}

func (p Policy) check(method, path string) error {
	if p == PolicyNoProduction {
		if productionTrack.MatchString(path) {
			return &PolicyError{Policy: p, Action: "changing the production track would reach production users"}
		}
		return nil
	}
	rest := editItem.ReplaceAllString(path, "")
	inEdit := rest != path
	switch {
	case method == http.MethodPost && editRoot.MatchString(path):
		return nil // open an edit
	case IsReadOnlyPost(method, path):
		return nil // a query or a calculation
	case method == http.MethodDelete && inEdit && rest == "":
		return nil // discard an edit
	case method == http.MethodPost && inEdit && rest == ":commit":
		return &PolicyError{Policy: p, Action: "committing an edit would apply its changes to Google Play"}
	case inEdit && p == PolicyDryRun:
		return nil // a staged change or a validation, discarded with the edit
	case inEdit:
		return &PolicyError{Policy: p, Action: "changing an edit is not reading"}
	}
	return &PolicyError{Policy: p, Action: fmt.Sprintf("%s %s takes effect on Google Play at once", method, RedactPath(path))}
}
