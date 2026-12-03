package play

import (
	"errors"
	"strings"
	"testing"
)

func TestWaitDecision(t *testing.T) {
	tests := []struct {
		state       string
		until       string
		wantDone    bool
		wantBlocked string // substring of the error; "" means keep waiting or done
	}{
		{LifecyclePublished, UntilPublished, true, ""},
		{LifecyclePublished, UntilApproved, true, ""},
		{LifecycleApprovedNotPublished, UntilApproved, true, ""},
		{LifecycleApprovedNotPublished, UntilPublished, false, "published manually"},
		{LifecycleInReview, UntilPublished, false, ""},
		{LifecycleInReview, UntilApproved, false, ""},
		{LifecycleNotApproved, UntilPublished, false, "rejected"},
		{LifecycleNotApproved, UntilApproved, false, "rejected"},
		{LifecycleDraft, UntilPublished, false, "still a draft"},
		{LifecycleNotSentForReview, UntilApproved, false, "not been sent for review"},
		// A state this version does not know must not end the wait.
		{"RELEASE_LIFECYCLE_STATE_SOMETHING_NEW", UntilPublished, false, ""},
		{"", UntilPublished, false, ""},
	}
	for _, tt := range tests {
		t.Run(ShortLifecycle(tt.state)+"/"+tt.until, func(t *testing.T) {
			done, err := WaitDecision(tt.state, tt.until)
			if done != tt.wantDone {
				t.Errorf("done = %v, want %v", done, tt.wantDone)
			}
			switch {
			case tt.wantBlocked == "" && err != nil:
				t.Errorf("unexpected error: %v", err)
			case tt.wantBlocked != "" && (!errors.Is(err, ErrReleaseBlocked) || !strings.Contains(err.Error(), tt.wantBlocked)):
				t.Errorf("err = %v, want ErrReleaseBlocked containing %q", err, tt.wantBlocked)
			}
		})
	}
}

func TestShortLifecycle(t *testing.T) {
	if got := ShortLifecycle(LifecycleInReview); got != "IN_REVIEW" {
		t.Errorf("ShortLifecycle = %q", got)
	}
	if got := ShortLifecycle("OTHER"); got != "OTHER" {
		t.Errorf("ShortLifecycle of an unprefixed value = %q", got)
	}
}

func TestSelectSummary(t *testing.T) {
	response := mustTrack(t, `{"releases":[
		{"releaseName":"2.0","track":"production","releaseLifecycleState":"RELEASE_LIFECYCLE_STATE_PUBLISHED","activeArtifacts":[{"versionCode":41}]},
		{"releaseName":"2.1","track":"production","releaseLifecycleState":"RELEASE_LIFECYCLE_STATE_IN_REVIEW","activeArtifacts":[{"versionCode":42},{"versionCode":43}]}
	]}`)

	latest, ok := SelectSummary(response, "")
	if !ok || String(latest, "releaseName") != "2.1" {
		t.Errorf("latest = %v, %v", latest, ok)
	}
	if got := strings.Join(SummaryVersionCodes(latest), ","); got != "42,43" {
		t.Errorf("version codes = %q", got)
	}
	byCode, ok := SelectSummary(response, "41")
	if !ok || String(byCode, "releaseName") != "2.0" {
		t.Errorf("by version code = %v, %v", byCode, ok)
	}
	if _, ok := SelectSummary(response, "99"); ok {
		t.Error("a version code on no release should not match")
	}
	if _, ok := SelectSummary(mustTrack(t, `{}`), ""); ok {
		t.Error("an empty response should not match")
	}
	// A release with no artifacts is still a release.
	only, ok := SelectSummary(mustTrack(t, `{"releases":[{"releaseName":"empty"}]}`), "")
	if !ok || String(only, "releaseName") != "empty" {
		t.Errorf("release without artifacts = %v, %v", only, ok)
	}
}
