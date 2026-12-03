package play

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// Release lifecycle states, from the ReleaseSummary resource returned by
// applications.tracks.releases.list. Unlike a track's release status, the
// lifecycle state says where a release is in review.
const (
	lifecyclePrefix = "RELEASE_LIFECYCLE_STATE_"

	LifecycleDraft                = lifecyclePrefix + "DRAFT"
	LifecycleNotSentForReview     = lifecyclePrefix + "NOT_SENT_FOR_REVIEW"
	LifecycleInReview             = lifecyclePrefix + "IN_REVIEW"
	LifecycleApprovedNotPublished = lifecyclePrefix + "APPROVED_NOT_PUBLISHED"
	LifecycleNotApproved          = lifecyclePrefix + "NOT_APPROVED"
	LifecyclePublished            = lifecyclePrefix + "PUBLISHED"
)

// Targets for WaitDecision.
const (
	// UntilPublished waits for the release to be available to users.
	UntilPublished = "published"
	// UntilApproved waits for review to pass; a published release has
	// necessarily passed it.
	UntilApproved = "approved"
)

// WaitTargets lists the valid targets.
var WaitTargets = []string{UntilPublished, UntilApproved}

// ShortLifecycle strips the enum prefix for display, e.g. "IN_REVIEW".
func ShortLifecycle(state string) string {
	return strings.TrimPrefix(state, lifecyclePrefix)
}

// ErrReleaseBlocked means the release cannot reach the target by waiting:
// it was rejected, or it needs an action from the developer first.
var ErrReleaseBlocked = errors.New("release cannot progress by waiting")

// WaitDecision says whether a release in the given lifecycle state has
// reached the target. It returns an error wrapping ErrReleaseBlocked for
// states that waiting will not change.
func WaitDecision(state, until string) (done bool, err error) {
	switch state {
	case LifecyclePublished:
		return true, nil
	case LifecycleApprovedNotPublished:
		if until == UntilApproved {
			return true, nil
		}
		return false, fmt.Errorf("%w: it passed review but is waiting to be published manually; publish it in Play Console", ErrReleaseBlocked)
	case LifecycleNotApproved:
		return false, fmt.Errorf("%w: it was rejected in review; see Play Console for the reason", ErrReleaseBlocked)
	case LifecycleDraft:
		return false, fmt.Errorf("%w: it is still a draft; roll it out with `playship releases complete` or in Play Console", ErrReleaseBlocked)
	case LifecycleNotSentForReview:
		return false, fmt.Errorf("%w: it has not been sent for review; send the changes for review in Play Console", ErrReleaseBlocked)
	}
	// IN_REVIEW, and any state added to the API later: keep waiting.
	return false, nil
}

// SummaryVersionCodes returns the version codes of a release summary's
// active artifacts.
func SummaryVersionCodes(summary Object) []string {
	var codes []string
	for _, artifact := range Objects(summary, "activeArtifacts") {
		if code := String(artifact, "versionCode"); code != "" {
			codes = append(codes, code)
		}
	}
	return codes
}

// SelectSummary picks a release from a tracks.releases.list response: the
// one containing versionCode, or, when versionCode is empty, the one with
// the highest version code. ok is false when there is no such release.
func SelectSummary(response Object, versionCode string) (summary Object, ok bool) {
	summaries := Objects(response, "releases")
	if i := SelectSummaryIndex(summaries, versionCode); i >= 0 {
		return summaries[i], true
	}
	return nil, false
}

// SelectSummaryIndex is SelectSummary over a list of release summaries. It
// returns the position of the chosen release, or -1.
func SelectSummaryIndex(summaries []Object, versionCode string) int {
	best := -1
	var bestCode int64 = -1
	for i, rel := range summaries {
		codes := SummaryVersionCodes(rel)
		if versionCode != "" {
			if contains(codes, versionCode) {
				return i
			}
			continue
		}
		var highest int64
		for _, c := range codes {
			if n, err := strconv.ParseInt(c, 10, 64); err == nil && n > highest {
				highest = n
			}
		}
		if highest > bestCode {
			best, bestCode = i, highest
		}
	}
	return best
}
