package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/dtkachuk28/playship/internal/auth"
	"github.com/dtkachuk28/playship/internal/config"
	"github.com/dtkachuk28/playship/internal/keychain"
	"github.com/dtkachuk28/playship/internal/metadata"
)

func TestMetadataLintWorksWithoutConfigOrCredentials(t *testing.T) {
	f, srv := newFakePlay(t)
	setTestEnv(t, srv, "")
	t.Setenv(EnvPolicy, "read-only")
	t.Setenv(auth.EnvAccessToken, "")
	t.Setenv(config.EnvPath, writeFile(t, "config.json", "bad config"))
	dir := t.TempDir()
	writeImages(t, dir, map[string]string{
		"en-US/title.txt":                     "Private listing",
		"en-US/short_description.txt":         "Short",
		"en-US/full_description.txt":          "Long",
		"de-DE/changelogs/default.txt":        "Release notes only",
		"fr-CA/title.txt":                     "Secret " + strings.Repeat("é", 30),
		"fr-CA/images/phoneScreenshots/1.jpg": "not an image",
	})
	invoke := func(want int, args ...string) string {
		t.Helper()
		var out, notes bytes.Buffer
		code := Run(t.Context(), "test", Streams{Out: &out, Err: &notes, Keychain: keychain.NewMemory()}, append([]string{"metadata", "lint", "--dir", dir}, args...))
		if code != want {
			t.Fatalf("%v: exit %d, want %d, %s | %s", args, code, want, out.String(), notes.String())
		}
		for _, text := range []string{"Secret", "Private listing", "Release notes only", dir} {
			if strings.Contains(out.String()+notes.String(), text) {
				t.Errorf("lint disclosed %q", text)
			}
		}
		return out.String()
	}
	clean := invoke(ExitOK, "--language", "en-US", "--strict")
	if !strings.Contains(clean, `"issues":[]`) {
		t.Fatalf("expected empty issues: %s", clean)
	}
	all := invoke(ExitLint, "--images")
	if all != invoke(ExitLint, "--images") {
		t.Fatal("lint results are not deterministic")
	}
	var report metadata.LintReport
	if err := json.Unmarshal([]byte(all), &report); err != nil || report.Errors < 2 || report.Warnings < 2 || !reflect.DeepEqual(report.Languages, []string{"en-US", "fr-CA"}) {
		t.Fatalf("invalid report: %v %s", err, all)
	}
	if got := invoke(ExitLint, "--language=en-US", "--language=fr-CA", "-o", "table"); !strings.Contains(got, "fr-CA/title.txt") || strings.Contains(got, "1.jpg") {
		t.Errorf("unexpected text-only table: %s", got)
	}
	if got := invoke(ExitLint, "--language=en-US,fr-ca,de-DE"); !strings.Contains(got, "fr-ca") || !strings.Contains(got, "de-DE") {
		t.Errorf("missing languages: %s", got)
	}
	if b, err := os.ReadFile(filepath.Join(dir, "fr-CA", "title.txt")); err != nil || string(b) != "Secret "+strings.Repeat("é", 30) {
		t.Errorf("draft changed: %q, %v", b, err)
	}
	f.assertCalls()
}

func TestMetadataLintMissingTranslationsAndUsage(t *testing.T) {
	f, srv := newFakePlay(t)
	dir := t.TempDir()
	writeImages(t, dir, map[string]string{"en-US/title.txt": "Title"})
	args := []string{"metadata", "lint", "--dir", dir}
	partial := runPkg(t, srv, "", args...)
	strict := runPkg(t, srv, "", append(args, "--strict")...)
	if partial.code != ExitOK || strict.code != ExitLint || strict.stdout != partial.stdout || !strings.Contains(strict.stdout, `"warnings":2`) {
		t.Errorf("partial %+v, strict %+v", partial, strict)
	}
	for _, flags := range [][]string{
		{"--language="}, {"--language=en-US,"}, {"--language=../fr"}, {"--language=fr-CA,fr-ca"},
		{"--dir= "}, {"--dir", filepath.Join(dir, "missing")}, {"--edit=e1"}, {"--confirm"},
	} {
		if r := run(t, srv, append(args, flags...)...); r.code != ExitUsage || r.stdout != "" {
			t.Errorf("flags %v: %+v", flags, r)
		}
	}
	f.assertCalls()
}

func TestMCPMetadataLintReturnsFindingsOffline(t *testing.T) {
	f, srv := newFakePlay(t)
	cs := mcpClient(t, srv, mcpOptions{readOnly: true})
	t.Setenv(EnvPackage, "")
	t.Setenv(auth.EnvAccessToken, "")
	dir := t.TempDir()
	writeImages(t, dir, map[string]string{
		"en-US/title.txt":       "Unpublished " + strings.Repeat("x", 30),
		"en-US/images/icon.png": "invalid",
		"fr-CA/title.txt":       "Ignored",
	})
	tool := toolNames(t, cs)["metadata_lint"]
	if tool == nil || tool.Annotations == nil || !tool.Annotations.ReadOnlyHint {
		t.Fatal("read-only server must advertise metadata_lint as read-only")
	}
	args := map[string]any{"dir": dir, "languages": []string{"en-US"}, "images": true}
	text, failed, res := call(t, cs, "metadata_lint", args)
	if failed || !strings.Contains(text, "en-US/title.txt") || !strings.Contains(text, "icon.png") || strings.Contains(text, "Unpublished") || strings.Contains(text, "fr-CA") || res.StructuredContent == nil {
		t.Fatalf("bad findings: %s", text)
	}
	encoded, err := json.Marshal(res.StructuredContent)
	var report metadata.LintReport
	if err != nil || json.Unmarshal(encoded, &report) != nil || report.Errors != 2 || report.Warnings != 2 {
		t.Errorf("missing structured report: %s, %v", encoded, err)
	}
	for _, bad := range []map[string]any{
		{}, {"dir": filepath.Join(dir, "missing")}, {"dir": dir, "languages": []string{}},
		{"dir": dir, "languages": []string{" "}}, {"dir": dir, "apply": true}, {"dir": dir, "edit": "e1"},
	} {
		if text, failed, _ := call(t, cs, "metadata_lint", bad); !failed {
			t.Errorf("invalid arguments %v accepted: %s", bad, text)
		}
	}
	f.assertCalls()
}

func TestMetadataLintTableEscapesControlCharacters(t *testing.T) {
	table := lintTable(metadata.LintReport{Issues: []metadata.LintIssue{
		{Path: "en-US/images/\x1b[2J\nfile.png", Severity: "error", Message: "Invalid image."},
	}})
	var out bytes.Buffer
	if err := table.Write(&out); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "\x1b") || !strings.Contains(out.String(), `\x1b[2J\nfile.png`) {
		t.Fatalf("unsafe or ambiguous table path %q", out.String())
	}
}
