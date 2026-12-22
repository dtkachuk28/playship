package cli

import (
	"strings"
	"testing"
)

const (
	prodRoute = editPath + "/tracks/production"
	// A track that has a release, so that the next one can be staged.
	liveProduction = `{"track":"production","releases":[{"versionCodes":["41"],"status":"completed"}]}`
)

func TestReleaseLimitedToCountries(t *testing.T) {
	aab := writeFile(t, "app.aab", "bundle")
	for _, tt := range []struct {
		name string
		args []string
		want string // countryTargeting as sent
	}{
		{"create", []string{"releases", "create", "--track", "production", "--version-code", "42", "--country", "nz, AU", "--country", "NZ"}, `{"countries":["NZ","AU"]}`},
		{"promote", []string{"releases", "promote", "--from", "internal", "--to", "production", "--country", "NZ", "--rest-of-world"}, `{"countries":["NZ"],"includeRestOfWorld":true}`},
		{"only the rest of the world", []string{"releases", "create", "--track", "production", "--version-code", "42", "--rest-of-world"}, `{"includeRestOfWorld":true}`},
		{"publish", []string{"publish", "--aab", aab, "--track", "production", "--country", "NZ"}, `{"countries":["NZ"]}`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f, srv := newFakePlay(t)
			f.on("GET "+prodRoute, 200, liveProduction)
			f.on("GET "+editPath+"/tracks/internal", 200, `{"track":"internal","releases":[{"versionCodes":["42"],"status":"completed"}]}`)
			f.on("POST /upload"+editPath+"/bundles", 200, `{"versionCode":42}`)
			f.on("PUT "+prodRoute, 200, `{"track":"production"}`)
			res := run(t, srv, append(tt.args, "--rollout", "0.2", "--confirm")...)
			if res.code != ExitOK {
				t.Fatalf("exit = %d, stderr = %s", res.code, res.stderr)
			}
			f.assertBody("PUT "+prodRoute, `{"track":"production","releases":[{"versionCodes":["42"],"status":"inProgress","userFraction":0.2,"countryTargeting":`+tt.want+`}]}`)
		})
	}
}

// Google Play allows a country limit only on a staged rollout in the
// production track, so anything else is refused before a request is made.
func TestCountryLimitUsageErrors(t *testing.T) {
	aab := writeFile(t, "app.aab", "bundle")
	create := []string{"releases", "create", "--version-code", "42"}
	for _, tt := range []struct {
		args []string
		want string
	}{
		{append(create, "--track", "beta", "--rollout", "0.2", "--country", "NZ"), "only on the production track"},
		{append(create, "--track", "beta", "--rollout", "0.2", "--rest-of-world"), "only on the production track"},
		{append(create, "--track", "production", "--country", "NZ"), "need --rollout"},
		{append(create, "--track", "production", "--status", "draft", "--country", "NZ"), "need --rollout"},
		{append(create, "--track", "production", "--status", "halted", "--rollout", "0.2", "--country", "NZ"), "only a staged rollout"},
		{append(create, "--track", "production", "--rest-of-world"), "need --rollout"},
		{append(create, "--track", "production", "--rollout", "0.2", "--country", "NZL"), `"NZL" is not a two-letter country code`},
		{append(create, "--track", "production", "--rollout", "0.2", "--country", ""), "not a two-letter country code"},
		{[]string{"releases", "promote", "--from", "production", "--to", "beta", "--rollout", "0.2", "--country", "NZ"}, "only on the production track"},
		{[]string{"publish", "--aab", aab, "--track", "beta", "--rollout", "0.2", "--country", "NZ"}, "only on the production track"},
		{[]string{"publish", "--aab", aab, "--track", "production", "--country", "NZ"}, "need --rollout"},
		{[]string{"releases", "rollout", "--track", "production", "--add-country", "Ireland"}, "not a two-letter country code"},
		{[]string{"releases", "rollout", "--track", "production", "--add-country", "IE", "--fraction", "0"}, "--fraction must be"},
		{[]string{"releases", "rollout", "--track", "production"}, "--fraction must be"},
	} {
		f, srv := newFakePlay(t)
		res := run(t, srv, append(tt.args, "--confirm")...)
		if res.code != ExitUsage || !strings.Contains(res.stderr, tt.want) {
			t.Errorf("%v: exit %d, stderr %q, want %q", tt.args, res.code, res.stderr, tt.want)
		}
		f.assertCalls()
	}
}

func TestChangingARolloutLimitedToCountries(t *testing.T) {
	const limited = `"countryTargeting":{"countries":["NZ","AU"],"future":"kept"}`
	for _, tt := range []struct {
		name   string
		source string // the release on the track, after its version codes
		args   []string
		want   string // the release sent, after its version codes
		note   string
	}{
		{"add a country", `"status":"inProgress","userFraction":0.2,` + limited,
			[]string{"rollout", "--add-country", "gb,AU"},
			`"status":"inProgress","userFraction":0.2,"countryTargeting":{"countries":["NZ","AU","GB"],"future":"kept"}`, "Countries after this change: NZ, AU, GB."},
		{"add the rest and widen", `"status":"inProgress","userFraction":0.2,` + limited,
			[]string{"rollout", "--add-rest-of-world", "--fraction", "0.5"},
			`"status":"inProgress","userFraction":0.5,"countryTargeting":{"countries":["NZ","AU"],"future":"kept","includeRestOfWorld":true}`, "NZ, AU, rest of world."},
		{"widening keeps the countries", `"status":"inProgress","userFraction":0.2,` + limited,
			[]string{"rollout", "--fraction", "0.5"},
			`"status":"inProgress","userFraction":0.5,` + limited, ""},
		{"halting keeps them", `"status":"inProgress","userFraction":0.2,` + limited,
			[]string{"halt"}, `"status":"halted","userFraction":0.2,` + limited, ""},
		{"so resuming does not widen", `"status":"halted","userFraction":0.2,` + limited,
			[]string{"resume"}, `"status":"inProgress","userFraction":0.2,` + limited, ""},
		{"completing ends the limit", `"status":"inProgress","userFraction":0.2,` + limited,
			[]string{"complete"}, `"status":"completed"`, "was limited to NZ, AU. Completing it releases it in every country"},
		{"completing without a limit", `"status":"inProgress","userFraction":0.2`,
			[]string{"complete"}, `"status":"completed"`, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f, srv := newFakePlay(t)
			f.on("GET "+prodRoute, 200, `{"track":"production","releases":[{"versionCodes":["41"],"status":"completed"},{"versionCodes":["42"],`+tt.source+`}]}`)
			f.on("PUT "+prodRoute, 200, `{"track":"production"}`)
			args := append([]string{"releases"}, tt.args...)
			if tt.args[0] == "resume" || tt.args[0] == "halt" {
				args = append(args, "--version-code", "42")
			}
			res := run(t, srv, append(args, "--track", "production", "--confirm")...)
			if res.code != ExitOK || !strings.Contains(res.stderr, tt.note) {
				t.Errorf("exit = %d, stderr = %s", res.code, res.stderr)
			}
			if tt.note == "" && strings.Contains(res.stderr, "limited") {
				t.Errorf("unexpected note: %s", res.stderr)
			}
			f.assertBody("PUT "+prodRoute, `{"track":"production","releases":[{"versionCodes":["42"],`+tt.want+`}]}`)
		})
	}
}

// A rollout without a limit already reaches every country: adding one to it
// would narrow it instead.
func TestAddingACountryToAnUnlimitedRolloutIsRefused(t *testing.T) {
	f, srv := newFakePlay(t)
	f.on("GET "+prodRoute, 200, `{"track":"production","releases":[{"versionCodes":["42"],"status":"inProgress","userFraction":0.2}]}`)
	res := run(t, srv, "releases", "rollout", "--track", "production", "--add-country", "GB", "--confirm")
	if res.code == ExitOK || !strings.Contains(res.stderr, "not limited to countries") {
		t.Errorf("exit = %d, stderr = %s", res.code, res.stderr)
	}
	f.assertCalls("POST "+appPrefix+"/edits", "GET "+prodRoute, "DELETE "+editPath)
}

func TestTracksTableShowsCountries(t *testing.T) {
	f, srv := newFakePlay(t)
	f.on("GET "+prodRoute, 200, `{"track":"production","releases":[{"versionCodes":["42"],"status":"inProgress","userFraction":0.2,"countryTargeting":{"countries":["NZ","AU"],"includeRestOfWorld":true}}]}`)
	res := run(t, srv, "tracks", "get", "--track", "production", "-o", "table")
	if res.code != ExitOK || !strings.Contains(res.stdout, "COUNTRIES") || !strings.Contains(res.stdout, "NZ, AU, rest of world") {
		t.Errorf("exit = %d, stdout = %s", res.code, res.stdout)
	}
}
