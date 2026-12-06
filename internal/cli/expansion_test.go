package cli

import (
	"strings"
	"testing"
)

const obbPath = editPath + "/apks/42/expansionFiles/main"

func TestExpansionFilesGet(t *testing.T) {
	f, srv := newFakePlay(t)
	f.on("GET "+obbPath, 200, `{"fileSize":"1048576"}`)
	f.on("GET "+editPath+"/apks/43/expansionFiles/patch", 200, `{"referencesVersion":42}`)

	res := run(t, srv, "expansion-files", "get", "--version-code", "42", "-o", "table")
	if res.code != ExitOK {
		t.Fatalf("exit %d: %s", res.code, res.stderr)
	}
	f.assertCalls("POST "+appPrefix+"/edits", "GET "+obbPath, "DELETE "+editPath)
	if !strings.Contains(res.stdout, "1.0 MiB") || !strings.Contains(res.stdout, "main") {
		t.Errorf("stdout = %s", res.stdout)
	}

	res = run(t, srv, "expansion-files", "get", "--version-code", "43", "--type", "patch", "-o", "table")
	if res.code != ExitOK || !strings.Contains(res.stdout, "patch") || !strings.Contains(res.stdout, "42") {
		t.Errorf("exit %d, stdout %s, stderr %s", res.code, res.stdout, res.stderr)
	}
}

func TestExpansionFilesUpload(t *testing.T) {
	f, srv := newFakePlay(t)
	f.on("POST /upload"+obbPath, 200, `{"expansionFile":{"fileSize":"3"}}`)
	obb := writeFile(t, "main.obb", "obb")

	res := run(t, srv, "expansion-files", "upload", "--version-code", "42", "--file", obb, "--confirm", "-o", "table")
	if res.code != ExitOK {
		t.Fatalf("exit %d: %s", res.code, res.stderr)
	}
	f.assertCalls("POST "+appPrefix+"/edits", "POST /upload"+obbPath+"?uploadType=media", "POST "+editPath+":commit")
	if got := f.bodies["POST /upload"+obbPath]; got != "obb" {
		t.Errorf("uploaded body = %q", got)
	}
	if !strings.Contains(res.stdout, "3 B") {
		t.Errorf("stdout = %s", res.stdout)
	}
}

func TestExpansionFilesReference(t *testing.T) {
	f, srv := newFakePlay(t)
	route := "PATCH " + editPath + "/apks/43/expansionFiles/patch"
	f.on(route, 200, `{"referencesVersion":42}`)

	// A dry run validates the edit and discards it.
	res := run(t, srv, "expansion-files", "reference", "--version-code", "43", "--type", "patch", "--from-version-code", "42", "--dry-run")
	if res.code != ExitOK {
		t.Fatalf("exit %d: %s", res.code, res.stderr)
	}
	f.assertCalls("POST "+appPrefix+"/edits", route, "POST "+editPath+":validate", "DELETE "+editPath)
	f.assertBody(route, `{"referencesVersion":42}`)
}

func TestExpansionFilesUsageErrorsMakeNoRequests(t *testing.T) {
	obb := writeFile(t, "main.obb", "obb")
	tests := map[string]struct {
		args []string
		want string
	}{
		"no version":         {[]string{"expansion-files", "get"}, "--version-code"},
		"bad type":           {[]string{"expansion-files", "get", "--version-code", "42", "--type", "extra"}, "not main or patch"},
		"no file":            {[]string{"expansion-files", "upload", "--version-code", "42", "--confirm"}, "--file is required"},
		"upload unconfirmed": {[]string{"expansion-files", "upload", "--version-code", "42", "--file", obb}, "pass --confirm"},
		"no source":          {[]string{"expansion-files", "reference", "--version-code", "43", "--confirm"}, "--from-version-code is required"},
		"same apk":           {[]string{"expansion-files", "reference", "--version-code", "43", "--from-version-code", "43", "--confirm"}, "same APK"},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			f, srv := newFakePlay(t)
			res := run(t, srv, tc.args...)
			if res.code != ExitUsage || !strings.Contains(res.stderr, tc.want) {
				t.Errorf("exit %d, stderr %q, want %q", res.code, res.stderr, tc.want)
			}
			f.assertCalls()
		})
	}
}
