package cli

import (
	"strings"
	"testing"
)

const hostedRoute = "POST " + editPath + "/apks/externallyHosted"

// The checksums of the three bytes "apk", from openssl dgst -binary | base64.
const (
	hostedSha1   = "9fzh06CSkZf4u/lCPuUHZXQgxMA="
	hostedSha256 = "3TfC1ydPfqmCy4M5DDaRj+6c6IiQc8RLaM3AC9uMPgQ="
)

func TestApksAddExternallyHosted(t *testing.T) {
	f, srv := newFakePlay(t)
	f.on(hostedRoute, 200, `{"externallyHostedApk":{"versionCode":42}}`)
	desc := writeFile(t, "hosted.json", `{"externallyHostedUrl":"https://example.com/app.apk","versionCode":42,"versionName":"1.0","minimumSdk":24}`)
	apk := writeFile(t, "app.apk", "apk")

	// The description is wrapped as Google's request, with the app's
	// package and the local copy's size and checksums added.
	res := run(t, srv, "apks", "add-externally-hosted", "--file", desc, "--apk", apk, "--confirm")
	if res.code != ExitOK || !strings.Contains(res.stdout, `"versionCode":42`) {
		t.Fatalf("exit %d: %+v", res.code, res)
	}
	f.assertCalls("POST "+appPrefix+"/edits", hostedRoute, "POST "+editPath+":commit")
	f.assertBody(hostedRoute, `{"externallyHostedApk":{"externallyHostedUrl":"https://example.com/app.apk","versionCode":42,"versionName":"1.0","minimumSdk":24,
		"packageName":"`+testPkg+`","fileSize":"3","fileSha1Base64":"`+hostedSha1+`","fileSha256Base64":"`+hostedSha256+`"}}`)

	// A dry run validates and discards; a file already in Google's
	// wrapper, with matching checksums, is sent as it is.
	f, srv = newFakePlay(t)
	f.on(hostedRoute, 200, `{}`)
	wrapped := writeFile(t, "wrapped.json", `{"externallyHostedApk":{"externallyHostedUrl":"https://example.com/app.apk","versionCode":42,"packageName":"`+testPkg+`","fileSize":3,"fileSha256Base64":"`+hostedSha256+`"}}`)
	if res := run(t, srv, "apks", "add-externally-hosted", "--file", wrapped, "--apk", apk, "--dry-run"); res.code != ExitOK {
		t.Fatalf("dry run: exit %d: %s", res.code, res.stderr)
	}
	f.assertCalls("POST "+appPrefix+"/edits", hostedRoute, "POST "+editPath+":validate", "DELETE "+editPath)

	// Without --apk nothing is computed or added but the package.
	f, srv = newFakePlay(t)
	f.on(hostedRoute, 200, `{}`)
	if res := run(t, srv, "apks", "add-externally-hosted", "--file", desc, "--edit", "e1"); res.code != ExitOK {
		t.Fatalf("--edit: exit %d: %s", res.code, res.stderr)
	}
	f.assertCalls(hostedRoute)
	f.assertBody(hostedRoute, `{"externallyHostedApk":{"externallyHostedUrl":"https://example.com/app.apk","versionCode":42,"versionName":"1.0","minimumSdk":24,"packageName":"`+testPkg+`"}}`)
}

func TestApksAddExternallyHostedUsageErrorsMakeNoRequests(t *testing.T) {
	apk := writeFile(t, "app.apk", "apk")
	good := `"externallyHostedUrl":"https://example.com/app.apk","versionCode":42`
	for name, tc := range map[string]struct {
		args []string
		want string
	}{
		"no file":        {[]string{"--confirm"}, "--file is required"},
		"not an object":  {[]string{"--file", writeFile(t, "a.json", `[]`), "--confirm"}, "not a JSON object"},
		"no address":     {[]string{"--file", writeFile(t, "a.json", `{"versionCode":42}`), "--confirm"}, "https://"},
		"plain http":     {[]string{"--file", writeFile(t, "a.json", `{"externallyHostedUrl":"http://example.com/app.apk","versionCode":42}`), "--confirm"}, "https://"},
		"no version":     {[]string{"--file", writeFile(t, "a.json", `{"externallyHostedUrl":"https://example.com/app.apk"}`), "--confirm"}, "versionCode"},
		"other package":  {[]string{"--file", writeFile(t, "a.json", `{`+good+`,"packageName":"com.other"}`), "--confirm"}, "com.other"},
		"not an apk":     {[]string{"--file", writeFile(t, "a.json", `{`+good+`}`), "--apk", writeFile(t, "app.aab", "x"), "--confirm"}, ".apk"},
		"missing apk":    {[]string{"--file", writeFile(t, "a.json", `{`+good+`}`), "--apk", "missing.apk", "--confirm"}, "cannot read --apk"},
		"other checksum": {[]string{"--file", writeFile(t, "a.json", `{`+good+`,"fileSha256Base64":"AAAA"}`), "--apk", apk, "--confirm"}, "the description is for another file"},
		"other size":     {[]string{"--file", writeFile(t, "a.json", `{`+good+`,"fileSize":"4"}`), "--apk", apk, "--confirm"}, "fileSize 4, but --apk has 3"},
		"no mode":        {[]string{"--file", writeFile(t, "a.json", `{`+good+`}`)}, "--confirm"},
	} {
		t.Run(name, func(t *testing.T) {
			f, srv := newFakePlay(t)
			res := run(t, srv, append([]string{"apks", "add-externally-hosted"}, tc.args...)...)
			if res.code != ExitUsage || !strings.Contains(res.stderr, tc.want) {
				t.Errorf("exit %d, stderr %q, want %q", res.code, res.stderr, tc.want)
			}
			f.assertCalls()
		})
	}
}
