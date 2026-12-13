package cli

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/dtkachuk28/playship/internal/metadata"
)

// Use an isolated local repository. Never inherit a signing key, a hook
// directory or a Git worktree from the process that launched the tests.
func lintRepo(t *testing.T) (string, func(...string) string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is required to exercise --changed-since")
	}
	root := t.TempDir()
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(t.TempDir(), "gitconfig"))
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_COUNT", "0")
	t.Setenv("GIT_ALLOW_PROTOCOL", "")
	t.Setenv("GIT_TERMINAL_PROMPT", "0")
	t.Setenv("GITHUB_WORKSPACE", root)
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=Test", "-c", "user.email=test@example.invalid"}, args...)...)
		cmd.Dir = root
		cmd.Env = slices.DeleteFunc(cmd.Environ(), func(v string) bool {
			key, _, _ := strings.Cut(v, "=")
			switch key {
			case "GIT_CONFIG_GLOBAL", "GIT_CONFIG_NOSYSTEM", "GIT_ALLOW_PROTOCOL", "GIT_TERMINAL_PROMPT":
				return false
			}
			return strings.HasPrefix(strings.ToUpper(key), "GIT_")
		})
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %q: %v, %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "--quiet", "--initial-branch=main")
	return root, git
}

func TestMetadataLintChangedSince(t *testing.T) {
	f, srv := newFakePlay(t)
	root, git := lintRepo(t)
	dir := filepath.Join(root, "app", "store, 100%")
	writeImages(t, dir, map[string]string{
		"en-US/title.txt":             "Original",
		"en-US/short_description.txt": "Short",
		"en-US/full_description.txt":  "Description",
		"fr-CA/title.txt":             "Unrelated incomplete translation",
		"de-DE/title.txt":             strings.Repeat("x", 31),
	})
	git("add", ".")
	git("commit", "-qm", "Base")
	git("switch", "-qc", "topic")
	writeImages(t, dir, map[string]string{
		"en-US/title.txt":                      "Revised",
		"fr-CA/changelogs/default.txt":         "Release notes",
		"de-DE/images/phoneScreenshots/01.png": "broken",
	})
	writeImages(t, root, map[string]string{"another/fr-CA/title.txt": "Outside this listing"})
	git("add", ".")
	git("commit", "-qm", "Change listing and notes")
	git("switch", "-q", "main")
	writeImages(t, dir, map[string]string{"fr-CA/title.txt": "Base advanced"})
	git("add", ".")
	git("commit", "-qm", "Advance base separately")
	git("switch", "-q", "topic")
	t.Chdir(filepath.Join(root, "app"))
	// A hook may export these for another checkout.
	t.Setenv("GIT_DIR", t.TempDir())
	t.Setenv("GIT_WORK_TREE", t.TempDir())
	args := []string{"metadata", "lint", "--dir", "store, 100%", "--changed-since", "main", "--strict", "--github-annotations"}
	invoke := func(code int, langs []string, extra ...string) result {
		t.Helper()
		r := runPkg(t, srv, "", append(args, extra...)...)
		var report metadata.LintReport
		if err := json.Unmarshal([]byte(r.stdout), &report); err != nil || r.code != code || !slices.Equal(report.Languages, langs) {
			t.Fatalf("expected exit %d, languages %v, got %+v", code, langs, r)
		}
		if strings.Contains(r.stdout+r.stderr, "Unrelated") || strings.Contains(r.stdout+r.stderr, "fr-CA") {
			t.Fatalf("checked an unrelated language: %+v", r)
		}
		return r
	}
	invoke(ExitOK, []string{"en-US"})
	withImages := invoke(ExitLint, []string{"de-DE", "en-US"}, "--images")
	if !strings.Contains(withImages.stderr, "file=app/store%2C 100%25/de-DE/images/phoneScreenshots/01.png") ||
		!strings.Contains(withImages.stdout, "de-DE/title.txt") {
		t.Errorf("missing image annotation or unchanged field in the affected language: %+v", withImages)
	}
	// Selection comes from commits, but reads use the same local drafts
	// as a full lint. A dirty unrelated language must stay out of scope.
	writeImages(t, dir, map[string]string{
		"en-US/full_description.txt": strings.Repeat("d", 4001),
		"fr-CA/title.txt":            "Local only",
	})
	if got := invoke(ExitLint, []string{"en-US"}); !strings.Contains(got.stdout, "en-US/full_description.txt") {
		t.Errorf("did not check the whole local language: %+v", got)
	}
	f.assertCalls()
}

func TestMetadataLintChangedSinceNoRelevantChanges(t *testing.T) {
	f, srv := newFakePlay(t)
	root, git := lintRepo(t)
	dir := filepath.Join(root, "metadata")
	writeImages(t, dir, map[string]string{"en-US/title.txt": "Partial", "es-ES/title.txt": "Removed"})
	git("add", ".")
	git("commit", "-qm", "Base")
	if err := os.Remove(filepath.Join(dir, "es-ES", "title.txt")); err != nil {
		t.Fatal(err)
	}
	writeImages(t, dir, map[string]string{
		"en-US/changelogs/42.txt":                 "Notes",
		"en-US/images/phoneScreenshots/README.md": "Guide",
		"en-US/images/README.md":                  "Artwork",
		"en-US/.draft.txt":                        "Hidden",
		"README.md":                               "Instructions",
	})
	git("add", ".")
	git("commit", "-qm", "Remove a language and change only ancillary files")
	for _, ref := range []string{"HEAD", "HEAD^", git("rev-parse", "HEAD^")} {
		r := run(t, srv, "metadata", "lint", "--dir", dir, "--changed-since", ref, "--images", "--strict", "--github-annotations")
		if r.code != ExitOK || strings.TrimSpace(r.stdout) != `{"languages":[],"errors":0,"warnings":0,"issues":[]}` || r.stderr != "" {
			t.Errorf("unexpected no-change result for %q: %+v", ref, r)
		}
	}
	if got := run(t, srv, "metadata", "lint", "--dir", dir, "--strict"); got.code != ExitLint || !strings.Contains(got.stdout, "en-US") {
		t.Errorf("ordinary lint should still check all listings: %+v", got)
	}
	f.assertCalls()
}

func TestMetadataLintChangedSinceRenameAndInvalidLayout(t *testing.T) {
	f, srv := newFakePlay(t)
	root, git := lintRepo(t)
	dir := filepath.Join(root, "metadata")
	writeImages(t, dir, map[string]string{"en-US/title.txt": "Name", "en-US/short_description.txt": "Short", "de-DE/title.txt": "Skip"})
	git("add", ".")
	git("commit", "-qm", "Base")
	writeImages(t, dir, map[string]string{
		"fr-CA/title.txt": "Nom",
		"pt_BR/title.txt": "Invalid folder",
		"title.txt":       "Misplaced",
	})
	git("mv", "metadata/en-US/short_description.txt", "metadata/fr-CA/short_description.txt")
	git("add", ".")
	git("commit", "-qm", "Move a field across languages")
	r := run(t, srv, "metadata", "lint", "--dir", dir, "--changed-since=HEAD^")
	for _, want := range []string{`"languages":["en-US","fr-CA"]`, "en-US/short_description.txt", "fr-CA/full_description.txt", "invalid_language", "unknown_file"} {
		if r.code != ExitLint || !strings.Contains(r.stdout, want) || strings.Contains(r.stdout, "de-DE") {
			t.Errorf("missing %q or unrelated language included: %+v", want, r)
		}
	}
	f.assertCalls()
}

func TestMetadataLintChangedSinceUsage(t *testing.T) {
	f, srv := newFakePlay(t)
	root, git := lintRepo(t)
	dir := filepath.Join(root, "metadata")
	writeImages(t, dir, map[string]string{"en-US/title.txt": "Name"})
	git("add", ".")
	git("commit", "-qm", "Base")
	unrelated := git("commit-tree", git("rev-parse", "HEAD^{tree}"), "-m", "No common history")
	for _, bad := range [][]string{
		{"--changed-since="}, {"--changed-since", " "}, {"--changed-since=--help"},
		{"--changed-since=HEAD..HEAD"}, {"--changed-since=missing-ref"},
		{"--changed-since=HEAD", "--language", "en-US"},
		{"--changed-since=HEAD", "--dir", t.TempDir()},
		{"--changed-since=HEAD", "--dir", filepath.Join(root, "absent")},
		{"--changed-since", unrelated},
	} {
		r := run(t, srv, append([]string{"metadata", "lint", "--dir", dir}, bad...)...)
		if r.code != ExitUsage || r.stdout != "" || !strings.Contains(r.stderr, "--changed-since") {
			t.Errorf("expected usage error for %q: %+v", bad, r)
		}
	}
	t.Setenv("PATH", t.TempDir())
	r := run(t, srv, "metadata", "lint", "--dir", dir, "--changed-since", "HEAD")
	if r.code != ExitUsage || r.stdout != "" || !strings.Contains(r.stderr, "Git on PATH") {
		t.Errorf("missing Git: %+v", r)
	}
	if r := run(t, srv, "metadata", "lint", "--dir", dir); r.code != ExitOK {
		t.Errorf("full lint must work without Git: %+v", r)
	}
	f.assertCalls()
}
