package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dtkachuk28/playship/internal/auth"
	"github.com/dtkachuk28/playship/internal/config"
	"github.com/dtkachuk28/playship/internal/keychain"
	"github.com/dtkachuk28/playship/internal/metadata"
)

func TestReleasesLintNotesMatchesReleasePayload(t *testing.T) {
	f, srv := newFakePlay(t)
	dir := t.TempDir()
	writeImages(t, dir, map[string]string{
		"de/changelogs/default.txt":    "Fallback",
		"en-US/changelogs/42.txt":      "First build\r\n",
		"en-US/changelogs/43.txt":      "Later build",
		"en-US/changelogs/default.txt": strings.Repeat("x", 501),
		"fr-CA.txt":                    "Flat",
		"whatsnew-ja":                  "改善",
		"it/changelogs/43.txt":         "Second",
		"it/title.txt":                 "Listing",
	})
	flags := []string{"--notes-dir", dir, "--version-code", "42,43", "--version-code", "30"}
	lint := runPkg(t, srv, "", append([]string{"releases", "lint-notes", "--strict", "--require-language", "en-US,fr-CA", "--require-language=it"}, flags...)...)
	var report metadata.LintReport
	if err := json.Unmarshal([]byte(lint.stdout), &report); err != nil || lint.code != ExitOK || lint.stderr != "" || len(report.Notes) != 5 {
		t.Fatalf("lint: %+v, %v", lint, err)
	}
	for i, want := range []struct {
		path  string
		count int
	}{{"de/changelogs/default.txt", 8}, {"en-US/changelogs/42.txt", 11}, {"fr-CA.txt", 4}, {"it/changelogs/43.txt", 6}, {"whatsnew-ja", 2}} {
		if note := report.Notes[i]; note.Path != want.path || note.Characters == nil || *note.Characters != want.count {
			t.Errorf("unexpected selection: %+v, want %+v", note, want)
		}
	}
	f.assertCalls()
	const track = "PUT " + editPath + "/tracks/internal"
	f.on(track, 200, `{"track":"internal"}`)
	r := run(t, srv, append([]string{"releases", "create", "--edit", "e1", "--track", "internal"}, flags...)...)
	if r.code != ExitOK {
		t.Fatal(r)
	}
	f.assertCalls(track)
	f.assertBody(track, `{"track":"internal","releases":[{"status":"completed","versionCodes":["42","43","30"],
		"releaseNotes":[{"language":"de","text":"Fallback"},{"language":"en-US","text":"First build"},
			{"language":"fr-CA","text":"Flat"},{"language":"it","text":"Second"},{"language":"ja","text":"改善"}]}]}`)
}

func TestReleasesLintNotesOfflineAndAnnotations(t *testing.T) {
	f, srv := newFakePlay(t)
	setTestEnv(t, srv, "")
	t.Setenv(EnvPolicy, "read-only")
	t.Setenv(auth.EnvAccessToken, "")
	t.Setenv(config.EnvPath, writeFile(t, "config.json", "bad config"))
	workspace := t.TempDir()
	t.Setenv("GITHUB_WORKSPACE", workspace)
	dir := filepath.Join(workspace, "notes, 100%")
	draft := strings.Repeat("福", 499) + "\nX\n"
	writeImages(t, dir, map[string]string{"en-US.txt": "Private draft", "whatsnew-ja": draft, "##[warning]extra.txt": "ignore me"})
	invoke := func(flags ...string) string {
		t.Helper()
		var out, notes bytes.Buffer
		args := []string{"releases", "lint-notes", "--notes-dir", dir, "--require-language", "en-US,fr-CA", "--debug"}
		code := Run(t.Context(), "test", Streams{Out: &out, Err: &notes, Keychain: keychain.NewMemory()}, append(args, flags...))
		if code != ExitLint || !strings.Contains(notes.String(), "release note checks failed") {
			t.Fatalf("exit %d: %s %s", code, out.String(), notes.String())
		}
		for _, secret := range []string{"Private draft", "福", "##[", workspace, "ignore me"} {
			if strings.Contains(out.String()+notes.String(), secret) {
				t.Errorf("unexpected output: %q", secret)
			}
		}
		if strings.Contains(strings.Join(flags, " "), "--github-annotations") {
			if strings.Count(notes.String(), "::error ") != 3 ||
				!strings.Contains(notes.String(), "file=notes%2C 100%25/whatsnew-ja,line=2,") ||
				!strings.Contains(notes.String(), "(missing_language)::notes, 100%25/fr-CA") {
				t.Fatalf("unexpected annotations: %s", notes.String())
			}
		}
		return out.String()
	}
	plain := invoke("--pretty")
	if plain != invoke("--pretty", "--github-annotations") || !json.Valid([]byte(plain)) {
		t.Fatal("annotations changed the report")
	}
	table := invoke("-o", "table", "--github-annotations")
	if !strings.Contains(table, "whatsnew-ja") || !strings.Contains(table, "501 characters") || !strings.Contains(table, "en-US.txt") {
		t.Errorf("unexpected table: %s", table)
	}
	if data, err := os.ReadFile(filepath.Join(dir, "whatsnew-ja")); err != nil || string(data) != draft {
		t.Errorf("modified input: %v", err)
	}
	f.assertCalls()
}

func TestReleasesLintNotesInlineOverridesMatchRelease(t *testing.T) {
	f, srv := newFakePlay(t)
	dir := t.TempDir()
	writeImages(t, dir, map[string]string{
		"en-US.txt": strings.Repeat("x", 501),
		"fr-CA.txt": "Fichier\r\n",
	})
	flags := []string{"--notes-dir", dir, "--version-code", "42", "--notes", "en-US=" + strings.Repeat("y", 501),
		"--notes", " en-US =Private=value\n", "--notes=ja=追加"}
	r := runPkg(t, srv, "", append([]string{"releases", "lint-notes", "--strict", "--require-language", "ja,en-US,fr-CA"}, flags...)...)
	if r.code != ExitOK || r.stderr != "" || strings.Contains(r.stdout, "Private") || strings.Contains(r.stdout, "en-US.txt") ||
		!strings.Contains(r.stdout, `"language":"en-US","inline":true,"characters":14`) ||
		!strings.Contains(r.stdout, `"path":"fr-CA.txt","characters":7`) {
		t.Fatalf("wrong source or count: %+v", r)
	}
	f.assertCalls()
	const track = "PUT " + editPath + "/tracks/internal"
	f.on(track, 200, `{"track":"internal"}`)
	if got := run(t, srv, append([]string{"releases", "create", "--edit", "e1", "--track", "internal"}, flags...)...); got.code != ExitOK {
		t.Fatal(got)
	}
	f.assertCalls(track)
	f.assertBody(track, `{"track":"internal","releases":[{"status":"completed","versionCodes":["42"],
		"releaseNotes":[{"language":"en-US","text":"Private=value\n"},{"language":"fr-CA","text":"Fichier"},
			{"language":"ja","text":"追加"}]}]}`)
}

func TestReleasesLintNotesInlineOnly(t *testing.T) {
	f, srv := newFakePlay(t)
	const draft = "Private ##[warning]\n::error::"
	args := []string{"releases", "lint-notes", "--github-annotations", "--require-language=en-US"}
	check := func(code int, flags ...string) result {
		t.Helper()
		r := runPkg(t, srv, "", append(args, flags...)...)
		if r.code != code || strings.Contains(r.stdout+r.stderr, "Private") || strings.Contains(r.stdout+r.stderr, "##[") {
			t.Errorf("unexpected result: %+v", r)
		}
		return r
	}
	if r := check(ExitOK, "--notes", "en-US="+draft); !strings.Contains(r.stdout, `"inline":true`) || r.stderr != "" {
		t.Errorf("inline note missing: %+v", r)
	}
	check(ExitUsage, "--notes", draft)
	check(ExitUsage, "--notes", draft+"=text")
	check(ExitUsage, "--notes", "en-US=Valid", "--notes-dir=")
	check(ExitLint, "--notes=en-US=\ufeff")
	check(ExitOK, "--notes=en-US="+strings.Repeat("🍁", 500))
	tooLong := "--notes=en-US=" + strings.Repeat("🍁", 500) + "\n"
	if r := check(ExitLint, tooLong, "-o", "table"); !strings.Contains(r.stdout, "501 characters") || !strings.Contains(r.stderr, "--notes[en-US]") {
		t.Errorf("lost trailing line break: %+v", r)
	}
	dir := t.TempDir()
	t.Setenv("GITHUB_WORKSPACE", dir)
	if r := check(ExitLint, "--notes-dir", dir, "--notes=en-US=Valid"); !strings.Contains(r.stdout, "no_input") {
		t.Errorf("an explicitly empty directory would fail to publish: %+v", r)
	}
	writeImages(t, dir, map[string]string{"en-US.txt": "Short", "--notes[en-US]": "Unrelated"})
	if r := check(ExitLint, "--notes-dir", dir, tooLong); strings.Contains(r.stderr, "file=") || !strings.Contains(r.stderr, "too_long") {
		t.Errorf("inline error annotated a local file: %+v", r)
	}
	if r := check(ExitLint, "--notes-dir", dir, "--notes=en-us=Correction"); !strings.Contains(r.stdout, "duplicate_language") {
		t.Errorf("language overrides must match exactly: %+v", r)
	}
	// The release command shares the parser and must also redact invalid input.
	r := run(t, srv, "releases", "create", "--edit=e1", "--track=internal", "--version-code=42", "--notes", draft)
	if r.code != ExitUsage || strings.Contains(r.stderr, "Private") || !strings.Contains(r.stderr, "--notes") {
		t.Errorf("malformed note: %+v", r)
	}
	f.assertCalls()
}

func TestReleaseNotesUnquotedText(t *testing.T) {
	f, srv := newFakePlay(t)
	for _, cmd := range [][]string{{"releases", "lint-notes"}, {"releases", "create"}, {"releases", "promote"}, {"publish"}} {
		// The shell splits an unquoted draft into extra positional arguments.
		r := run(t, srv, append(cmd, "--notes", "en-US=First", "Private", "words")...)
		if r.code != ExitUsage || r.stdout != "" || strings.Contains(r.stderr, "Private") || !strings.Contains(r.stderr, "--notes") {
			t.Errorf("%v: expected a usage hint without draft text, got %+v", cmd, r)
		}
	}
	f.assertCalls()
}

func TestReleasesLintNotesWarningsAndUsage(t *testing.T) {
	f, srv := newFakePlay(t)
	dir := t.TempDir()
	writeImages(t, dir, map[string]string{"en-US.txt": "Good", "fr/changelogs/41.txt": "Old"})
	args := []string{"releases", "lint-notes", "--notes-dir", dir, "--version-code=42"}
	r := run(t, srv, args...)
	strict := run(t, srv, append(args, "--strict")...)
	if r.code != ExitOK || strict.code != ExitLint || strict.stdout != r.stdout || !strings.Contains(r.stdout, `"warnings":1`) {
		t.Fatalf("unexpected strict behavior: %+v, %+v", r, strict)
	}
	for _, flags := range [][]string{
		{"--version-code="}, {"--version-code=1,"}, {"--version-code=-1"}, {"--version-code=0"},
		{"--version-code=042"}, {"--version-code=+42"}, {"--version-code=9223372036854775808"},
		{"--version-code=../42"}, {"--require-language="}, {"--require-language=fr,FR"},
		{"--require-language=pt_BR"}, {"--require-language=en-US,"}, {"--notes-dir= "},
		{"--notes-dir", filepath.Join(dir, "absent")}, {"--confirm"}, {"--edit=e1"}, {"--dry-run"},
	} {
		if got := run(t, srv, append(args, flags...)...); got.code != ExitUsage || got.stdout != "" {
			t.Errorf("flags %v: %+v", flags, got)
		}
	}
	if got := run(t, srv, "releases", "lint-notes"); got.code != ExitUsage || !strings.Contains(got.stderr, "--notes-dir") {
		t.Errorf("missing directory: %+v", got)
	}
	f.assertCalls()
}

func TestMCPReleasesLintNotes(t *testing.T) {
	f, srv := newFakePlay(t)
	cs := mcpClient(t, srv, mcpOptions{readOnly: true})
	t.Setenv(EnvPackage, "")
	t.Setenv(auth.EnvAccessToken, "")
	dir := t.TempDir()
	writeImages(t, dir, map[string]string{"fr/changelogs/42.txt": "Private draft", "fr/changelogs/41.txt": "\xff"})
	const name = "releases_lint_notes"
	tool := toolNames(t, cs)[name]
	if tool == nil || tool.Annotations == nil || !tool.Annotations.ReadOnlyHint {
		t.Fatal("read-only server should offer release note lint")
	}
	args := map[string]any{"notes_dir": dir, "version_codes": []string{"42"}, "required_languages": []string{"en-US"}}
	text, failed, result := call(t, cs, name, args)
	data, err := json.Marshal(result.StructuredContent)
	var report metadata.LintReport
	if err != nil || json.Unmarshal(data, &report) != nil || failed || report.Errors != 1 || len(report.Notes) != 1 ||
		report.Notes[0].Path != "fr/changelogs/42.txt" || !strings.Contains(text, "missing_language") || strings.Contains(text, "Private draft") {
		t.Errorf("unexpected findings: %s, %v", text, err)
	}
	args["notes"] = []string{"en-US=Private", "fr=Private replacement"}
	text, failed, result = call(t, cs, name, args)
	if failed || result.StructuredContent == nil || strings.Contains(text, "Private") || strings.Contains(text, "42.txt") ||
		!strings.Contains(text, `"inline":true`) || !strings.Contains(text, `"errors":0`) {
		t.Errorf("unexpected overrides: %s", text)
	}
	if text, failed, _ := call(t, cs, name, map[string]any{"notes": []string{"Private draft"}}); !failed || strings.Contains(text, "Private") {
		t.Errorf("malformed inline input: %s", text)
	}
	for _, bad := range []map[string]any{
		{}, {"notes_dir": dir, "apply": true}, {"notes_dir": dir, "edit": "e1"}, {"notes_dir": dir, "version_codes": []string{}},
		{"notes_dir": dir, "required_languages": []string{}}, {"notes_dir": dir, "version_codes": []string{"0"}},
	} {
		if text, failed, _ := call(t, cs, name, bad); !failed {
			t.Errorf("accepted %v: %s", bad, text)
		}
	}
	f.assertCalls()
}
