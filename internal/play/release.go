package play

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// Release statuses, from the TrackRelease schema.
const (
	StatusDraft      = "draft"
	StatusInProgress = "inProgress"
	StatusHalted     = "halted"
	StatusCompleted  = "completed"
)

// Statuses lists the valid release statuses.
var Statuses = []string{StatusDraft, StatusInProgress, StatusHalted, StatusCompleted}

// Object is a decoded JSON object. Tracks and releases are handled as
// generic objects so that fields this tool does not know about survive a
// read-modify-write round trip.
type Object = map[string]any

// DecodeObject decodes a JSON object, keeping numbers exact.
func DecodeObject(raw []byte) (Object, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var obj Object
	if err := dec.Decode(&obj); err != nil {
		return nil, fmt.Errorf("decode API response: %w", err)
	}
	return obj, nil
}

// Objects returns the JSON objects stored in an array field.
func Objects(parent Object, field string) []Object {
	items, _ := parent[field].([]any)
	out := make([]Object, 0, len(items))
	for _, it := range items {
		if obj, ok := it.(Object); ok {
			out = append(out, obj)
		}
	}
	return out
}

// Strings returns the string elements of an array field.
func Strings(parent Object, field string) []string {
	items, _ := parent[field].([]any)
	out := make([]string, 0, len(items))
	for _, it := range items {
		out = append(out, fmt.Sprint(it))
	}
	return out
}

// String returns a field rendered as text, or "" when absent.
func String(obj Object, field string) string {
	v, ok := obj[field]
	if !ok || v == nil {
		return ""
	}
	return fmt.Sprint(v)
}

// LocalizedText is release-notes text in one language (a BCP-47 tag).
type LocalizedText struct {
	Language string `json:"language"`
	Text     string `json:"text"`
}

// ReleaseSpec describes a release to put on a track.
type ReleaseSpec struct {
	Name         string
	VersionCodes []string
	// Status is one of Statuses. Empty means inProgress when UserFraction
	// is set and completed otherwise.
	Status string
	// UserFraction is the staged rollout fraction; 0 means unset.
	UserFraction float64
	ReleaseNotes []LocalizedText
	// InAppUpdatePriority is 0-5; nil leaves it unset.
	InAppUpdatePriority *int
	// Countries and RestOfWorld limit a staged rollout to these two-letter
	// country codes, and to the countries that Play Console groups as
	// "rest of world". With neither, the rollout is not limited.
	Countries   []string
	RestOfWorld bool
}

// Normalize fills in the default status.
func (s *ReleaseSpec) Normalize() {
	if s.Status == "" {
		if s.UserFraction != 0 {
			s.Status = StatusInProgress
		} else {
			s.Status = StatusCompleted
		}
	}
}

// Validate applies the rules documented on the TrackRelease resource.
func (s ReleaseSpec) Validate() error {
	if !validStatus(s.Status) {
		return fmt.Errorf("invalid status %q (want one of %s)", s.Status, strings.Join(Statuses, ", "))
	}
	if len(s.VersionCodes) == 0 {
		return errors.New("a release needs at least one version code")
	}
	for _, vc := range s.VersionCodes {
		if n, err := strconv.ParseInt(vc, 10, 64); err != nil || n <= 0 {
			return fmt.Errorf("invalid version code %q", vc)
		}
	}
	if err := checkFraction(s.Status, s.UserFraction); err != nil {
		return err
	}
	if p := s.InAppUpdatePriority; p != nil && (*p < 0 || *p > 5) {
		return fmt.Errorf("in-app update priority must be between 0 and 5, got %d", *p)
	}
	if s.limited() && s.Status != StatusInProgress {
		return fmt.Errorf("only a staged rollout can be limited to countries, not a release that is %s", s.Status)
	}
	return nil
}

func (s ReleaseSpec) limited() bool { return len(s.Countries) > 0 || s.RestOfWorld }

func validStatus(s string) bool {
	for _, v := range Statuses {
		if s == v {
			return true
		}
	}
	return false
}

// ValidRolloutFraction tests the open interval required by TrackRelease.
// Both comparisons must hold, which also rejects NaN.
func ValidRolloutFraction(fraction float64) bool {
	return fraction > 0 && fraction < 1
}

// checkFraction enforces: 0 < fraction < 1, only for inProgress or halted
// releases, and required for inProgress.
func checkFraction(status string, fraction float64) error {
	if fraction == 0 {
		if status == StatusInProgress {
			return errors.New("an inProgress release needs a rollout fraction between 0 and 1")
		}
		return nil
	}
	if !ValidRolloutFraction(fraction) {
		return fmt.Errorf("rollout fraction must be greater than 0 and less than 1, got %v (use status completed for a full rollout)", fraction)
	}
	if status != StatusInProgress && status != StatusHalted {
		return fmt.Errorf("a rollout fraction can only be set on an inProgress or halted release, not %s", status)
	}
	return nil
}

// Object returns the release as an API request object.
func (s ReleaseSpec) Object() Object {
	rel := Object{"status": s.Status, "versionCodes": toAny(s.VersionCodes)}
	if s.Name != "" {
		rel["name"] = s.Name
	}
	if s.UserFraction != 0 {
		rel["userFraction"] = s.UserFraction
	}
	if len(s.ReleaseNotes) > 0 {
		notes := make([]any, 0, len(s.ReleaseNotes))
		for _, n := range s.ReleaseNotes {
			notes = append(notes, Object{"language": n.Language, "text": n.Text})
		}
		rel["releaseNotes"] = notes
	}
	if s.InAppUpdatePriority != nil {
		rel["inAppUpdatePriority"] = *s.InAppUpdatePriority
	}
	if s.limited() {
		targeting := Object{}
		if len(s.Countries) > 0 {
			targeting["countries"] = toAny(s.Countries)
		}
		if s.RestOfWorld {
			targeting["includeRestOfWorld"] = true
		}
		rel["countryTargeting"] = targeting
	}
	return rel
}

func toAny(in []string) []any {
	out := make([]any, len(in))
	for i, s := range in {
		out[i] = s
	}
	return out
}

// TrackUpdate builds the body for edits.tracks.update. In an update request
// the releases array "represents desired changes", so only the releases
// being created or changed are sent.
func TrackUpdate(track string, releases ...Object) Object {
	items := make([]any, len(releases))
	for i, r := range releases {
		items[i] = r
	}
	return Object{"track": track, "releases": items}
}

// MaxVersionCode returns the highest version code in a release, or 0.
func MaxVersionCode(rel Object) int64 {
	var max int64
	for _, vc := range Strings(rel, "versionCodes") {
		if n, err := strconv.ParseInt(vc, 10, 64); err == nil && n > max {
			max = n
		}
	}
	return max
}

// HasVersionCode reports whether a release contains the version code.
func HasVersionCode(rel Object, versionCode string) bool {
	for _, vc := range Strings(rel, "versionCodes") {
		if vc == versionCode {
			return true
		}
	}
	return false
}

// UserFraction returns a release's staged rollout fraction, if set.
func UserFraction(rel Object) (float64, bool) {
	switch v := rel["userFraction"].(type) {
	case json.Number:
		f, err := v.Float64()
		return f, err == nil
	case float64:
		return v, true
	}
	return 0, false
}

// Countries returns the countries a release is limited to, and whether the
// rest of the world is included. limited is false for a release that goes
// to every country its track is available in.
func Countries(rel Object) (countries []string, restOfWorld, limited bool) {
	targeting, _ := rel["countryTargeting"].(Object)
	restOfWorld, _ = targeting["includeRestOfWorld"].(bool)
	countries = Strings(targeting, "countries")
	return countries, restOfWorld, len(countries) > 0 || restOfWorld
}

// SelectRelease picks one release from a track.
//
// With versionCode set, it returns the release containing that version code.
// Otherwise it returns the only release whose status is in statuses (any
// status when statuses is empty), and fails if that is ambiguous.
func SelectRelease(track Object, versionCode string, statuses ...string) (Object, error) {
	name := String(track, "track")
	var matches []Object
	for _, rel := range Objects(track, "releases") {
		if versionCode != "" {
			if HasVersionCode(rel, versionCode) {
				matches = append(matches, rel)
			}
			continue
		}
		if len(statuses) == 0 || contains(statuses, String(rel, "status")) {
			matches = append(matches, rel)
		}
	}
	switch {
	case len(matches) == 1:
		return matches[0], nil
	case len(matches) > 1:
		return nil, fmt.Errorf("track %q has %d matching releases; pick one with --version-code", name, len(matches))
	case versionCode != "":
		return nil, fmt.Errorf("track %q has no release with version code %s", name, versionCode)
	case len(statuses) > 0:
		return nil, fmt.Errorf("track %q has no %s release", name, strings.Join(statuses, " or "))
	}
	return nil, fmt.Errorf("track %q has no releases", name)
}

// LatestRelease returns the release with the highest version code.
func LatestRelease(track Object) (Object, error) {
	var best Object
	for _, rel := range Objects(track, "releases") {
		if best == nil || MaxVersionCode(rel) > MaxVersionCode(best) {
			best = rel
		}
	}
	if best == nil {
		return nil, fmt.Errorf("track %q has no releases", String(track, "track"))
	}
	return best, nil
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// The functions below change a release in place, following the staged
// rollout rules in https://developers.google.com/android-publisher/tracks.

// SetRollout changes the fraction of an in-progress staged rollout.
func SetRollout(rel Object, fraction float64) error {
	if status := String(rel, "status"); status != StatusInProgress {
		return fmt.Errorf("only an inProgress release can change its rollout fraction; this release is %s", status)
	}
	if err := checkFraction(StatusInProgress, fraction); err != nil {
		return err
	}
	rel["userFraction"] = fraction
	return nil
}

// AddCountries widens a staged rollout that is limited to countries. Google
// Play does not let a country be removed once a rollout has started, so
// there is no opposite.
func AddCountries(rel Object, countries []string, restOfWorld bool) error {
	if status := String(rel, "status"); status != StatusInProgress {
		return fmt.Errorf("only an inProgress release can be given more countries; this release is %s", status)
	}
	current, _, limited := Countries(rel)
	if !limited {
		return errors.New("this release is not limited to countries: it already goes to every country the track is available in")
	}
	for _, c := range countries {
		if !contains(current, c) {
			current = append(current, c)
		}
	}
	targeting := rel["countryTargeting"].(Object)
	if len(current) > 0 {
		targeting["countries"] = toAny(current)
	}
	if restOfWorld {
		targeting["includeRestOfWorld"] = true
	}
	return nil
}

// Halt stops serving a release to new users.
func Halt(rel Object) error {
	switch status := String(rel, "status"); status {
	case StatusInProgress, StatusCompleted:
		rel["status"] = StatusHalted
		return nil
	default:
		return fmt.Errorf("only an inProgress or completed release can be halted; this release is %s", status)
	}
}

// setCompleted makes a release a full rollout. Neither a fraction nor a list
// of countries is allowed on one.
func setCompleted(rel Object) {
	rel["status"] = StatusCompleted
	delete(rel, "userFraction")
	delete(rel, "countryTargeting")
}

// Resume restarts a halted release. A release halted during a staged
// rollout resumes at its previous fraction (or at fraction, when non-zero);
// a release halted after full rollout resumes as completed.
func Resume(rel Object, fraction float64) error {
	if status := String(rel, "status"); status != StatusHalted {
		return fmt.Errorf("only a halted release can be resumed; this release is %s", status)
	}
	if fraction == 0 {
		fraction, _ = UserFraction(rel)
	}
	if fraction == 0 {
		setCompleted(rel)
		return nil
	}
	if err := checkFraction(StatusInProgress, fraction); err != nil {
		return err
	}
	rel["status"] = StatusInProgress
	rel["userFraction"] = fraction
	return nil
}

// Complete rolls a release out to all users.
func Complete(rel Object) error {
	switch status := String(rel, "status"); status {
	case StatusInProgress, StatusHalted, StatusDraft:
		setCompleted(rel)
		return nil
	default:
		return fmt.Errorf("release is already %s", status)
	}
}
