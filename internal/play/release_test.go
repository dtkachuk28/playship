package play

import (
	"encoding/json"
	"math"
	"strings"
	"testing"
)

func intPtr(n int) *int { return &n }

func TestReleaseSpecValidate(t *testing.T) {
	tests := []struct {
		name    string
		spec    ReleaseSpec
		wantErr string
	}{
		{"completed", ReleaseSpec{VersionCodes: []string{"42"}}, ""},
		{"staged rollout", ReleaseSpec{VersionCodes: []string{"42"}, UserFraction: 0.1}, ""},
		{"draft", ReleaseSpec{VersionCodes: []string{"42"}, Status: StatusDraft}, ""},
		{"halted with fraction", ReleaseSpec{VersionCodes: []string{"42"}, Status: StatusHalted, UserFraction: 0.5}, ""},
		{"priority", ReleaseSpec{VersionCodes: []string{"42"}, InAppUpdatePriority: intPtr(5)}, ""},
		{"no version codes", ReleaseSpec{}, "at least one version code"},
		{"bad version code", ReleaseSpec{VersionCodes: []string{"v42"}}, "invalid version code"},
		{"unknown status", ReleaseSpec{VersionCodes: []string{"42"}, Status: "live"}, "invalid status"},
		{"inProgress without fraction", ReleaseSpec{VersionCodes: []string{"42"}, Status: StatusInProgress}, "needs a rollout fraction"},
		{"fraction of 1", ReleaseSpec{VersionCodes: []string{"42"}, UserFraction: 1}, "less than 1"},
		{"NaN fraction", ReleaseSpec{VersionCodes: []string{"42"}, UserFraction: math.NaN()}, "less than 1"},
		{"negative fraction", ReleaseSpec{VersionCodes: []string{"42"}, UserFraction: -0.1}, "greater than 0"},
		{"fraction on completed", ReleaseSpec{VersionCodes: []string{"42"}, Status: StatusCompleted, UserFraction: 0.5}, "only be set on an inProgress or halted"},
		{"fraction on draft", ReleaseSpec{VersionCodes: []string{"42"}, Status: StatusDraft, UserFraction: 0.5}, "only be set on an inProgress or halted"},
		{"priority too high", ReleaseSpec{VersionCodes: []string{"42"}, InAppUpdatePriority: intPtr(6)}, "between 0 and 5"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.spec.Normalize()
			err := tt.spec.Validate()
			switch {
			case tt.wantErr == "" && err != nil:
				t.Errorf("unexpected error: %v", err)
			case tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)):
				t.Errorf("err = %v, want it to contain %q", err, tt.wantErr)
			}
		})
	}
}

func TestReleaseSpecObject(t *testing.T) {
	spec := ReleaseSpec{
		Name:                "2.1.0",
		VersionCodes:        []string{"42"},
		UserFraction:        0.25,
		ReleaseNotes:        []LocalizedText{{Language: "en-US", Text: "Fixes"}},
		InAppUpdatePriority: intPtr(3),
	}
	spec.Normalize()
	got, err := json.Marshal(TrackUpdate("production", spec.Object()))
	if err != nil {
		t.Fatal(err)
	}
	want := `{"releases":[{"inAppUpdatePriority":3,"name":"2.1.0","releaseNotes":[{"language":"en-US","text":"Fixes"}],"status":"inProgress","userFraction":0.25,"versionCodes":["42"]}],"track":"production"}`
	if string(got) != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}

	minimal := ReleaseSpec{VersionCodes: []string{"7"}}
	minimal.Normalize()
	got, _ = json.Marshal(minimal.Object())
	if want := `{"status":"completed","versionCodes":["7"]}`; string(got) != want {
		t.Errorf("minimal = %s, want %s", got, want)
	}
}

func mustTrack(t *testing.T, raw string) Object {
	t.Helper()
	obj, err := DecodeObject([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	return obj
}

const stagedTrack = `{"track":"production","releases":[
  {"name":"2.0","versionCodes":["41"],"status":"completed"},
  {"name":"2.1","versionCodes":["42"],"status":"inProgress","userFraction":0.1,"futureField":{"keep":true}}
]}`

func TestSelectRelease(t *testing.T) {
	track := mustTrack(t, stagedTrack)

	rel, err := SelectRelease(track, "", StatusInProgress)
	if err != nil || String(rel, "name") != "2.1" {
		t.Errorf("by status: %v, %v", rel, err)
	}
	rel, err = SelectRelease(track, "41")
	if err != nil || String(rel, "name") != "2.0" {
		t.Errorf("by version code: %v, %v", rel, err)
	}
	if _, err := SelectRelease(track, "", StatusHalted); err == nil || !strings.Contains(err.Error(), "no halted release") {
		t.Errorf("missing status: err = %v", err)
	}
	if _, err := SelectRelease(track, "99"); err == nil || !strings.Contains(err.Error(), "version code 99") {
		t.Errorf("missing version code: err = %v", err)
	}
	if _, err := SelectRelease(track, ""); err == nil || !strings.Contains(err.Error(), "--version-code") {
		t.Errorf("ambiguous: err = %v", err)
	}

	latest, err := LatestRelease(track)
	if err != nil || String(latest, "name") != "2.1" {
		t.Errorf("LatestRelease = %v, %v", latest, err)
	}
	if _, err := LatestRelease(mustTrack(t, `{"track":"beta"}`)); err == nil {
		t.Error("LatestRelease on an empty track should fail")
	}
}

func TestRolloutTransitions(t *testing.T) {
	inProgress := func() Object {
		rel, _ := SelectRelease(mustTrack(t, stagedTrack), "", StatusInProgress)
		return rel
	}

	t.Run("set rollout keeps unknown fields", func(t *testing.T) {
		rel := inProgress()
		if err := SetRollout(rel, 0.5); err != nil {
			t.Fatal(err)
		}
		got, _ := json.Marshal(rel)
		want := `{"futureField":{"keep":true},"name":"2.1","status":"inProgress","userFraction":0.5,"versionCodes":["42"]}`
		if string(got) != want {
			t.Errorf("got  %s\nwant %s", got, want)
		}
	})
	t.Run("set rollout rejects full rollout", func(t *testing.T) {
		if err := SetRollout(inProgress(), 1); err == nil {
			t.Error("expected an error")
		}
	})
	t.Run("set rollout needs inProgress", func(t *testing.T) {
		if err := SetRollout(Object{"status": StatusCompleted}, 0.5); err == nil {
			t.Error("expected an error")
		}
	})
	t.Run("halt then resume keeps the fraction", func(t *testing.T) {
		rel := inProgress()
		if err := Halt(rel); err != nil {
			t.Fatal(err)
		}
		if f, ok := UserFraction(rel); String(rel, "status") != StatusHalted || !ok || f != 0.1 {
			t.Errorf("after halt: %v", rel)
		}
		if err := Resume(rel, 0); err != nil {
			t.Fatal(err)
		}
		if f, _ := UserFraction(rel); String(rel, "status") != StatusInProgress || f != 0.1 {
			t.Errorf("after resume: %v", rel)
		}
	})
	t.Run("resume with a new fraction", func(t *testing.T) {
		rel := Object{"status": StatusHalted, "userFraction": json.Number("0.1")}
		if err := Resume(rel, 0.3); err != nil {
			t.Fatal(err)
		}
		if f, _ := UserFraction(rel); f != 0.3 {
			t.Errorf("fraction = %v", f)
		}
	})
	t.Run("resume a release halted after full rollout", func(t *testing.T) {
		rel := Object{"status": StatusHalted}
		if err := Resume(rel, 0); err != nil {
			t.Fatal(err)
		}
		if String(rel, "status") != StatusCompleted {
			t.Errorf("status = %s", String(rel, "status"))
		}
	})
	t.Run("resume needs halted", func(t *testing.T) {
		if err := Resume(inProgress(), 0); err == nil {
			t.Error("expected an error")
		}
	})
	t.Run("halt rejects a draft", func(t *testing.T) {
		if err := Halt(Object{"status": StatusDraft}); err == nil {
			t.Error("expected an error")
		}
	})
	t.Run("complete removes the fraction", func(t *testing.T) {
		rel := inProgress()
		if err := Complete(rel); err != nil {
			t.Fatal(err)
		}
		if _, ok := rel["userFraction"]; ok || String(rel, "status") != StatusCompleted {
			t.Errorf("after complete: %v", rel)
		}
		if err := Complete(rel); err == nil {
			t.Error("completing a completed release should fail")
		}
	})
}
