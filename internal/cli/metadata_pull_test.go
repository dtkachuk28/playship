package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestMetadataPullSelectedLanguages(t *testing.T) {
	f, srv := newFakePlay(t)
	dir := t.TempDir()
	writeImages(t, dir, map[string]string{
		"de-DE/title.txt":        "Local draft",
		"fr-CA/images/icon.jpg":  "Existing icon",
		"fr-CA/changelogs/1.txt": "Release notes",
	})
	path := editPath + "/listings/"
	f.on("GET "+path+"fr-CA", 200, `{"language":"fr-CA","title":"Titre","descriptionFuture":"extra"}`)
	f.on("GET "+path+"en-US", 200, `{"language":"en-US","title":"Title"}`)
	res := runPolicy(t, srv, "read-only", "metadata", "pull", "--dir", dir,
		"--language", "fr-CA, en-US", "--language", "fr-CA")
	var out struct {
		Languages []string `json:"languages"`
	}
	if res.code != ExitOK || json.Unmarshal([]byte(res.stdout), &out) != nil ||
		!slices.Equal(out.Languages, []string{"fr-CA", "en-US"}) {
		t.Fatalf("unexpected result: %+v", res)
	}
	f.assertCalls("POST "+appPrefix+"/edits", "GET "+path+"fr-CA", "GET "+path+"en-US", "DELETE "+editPath)
	for name, want := range map[string]string{
		"fr-CA/title.txt":        "Titre\n",
		"en-US/title.txt":        "Title\n",
		"de-DE/title.txt":        "Local draft",
		"fr-CA/images/icon.jpg":  "Existing icon",
		"fr-CA/changelogs/1.txt": "Release notes",
	} {
		if data, err := os.ReadFile(filepath.Join(dir, name)); err != nil || string(data) != want {
			t.Errorf("%s: got %q, %v", name, data, err)
		}
	}
}

func TestMetadataPullScopedImages(t *testing.T) {
	f, srv := newFakePlay(t)
	dir := t.TempDir()
	writeImages(t, dir, map[string]string{
		"en-US/images/icon.png": "old",
		"fr-CA/images/icon.png": "draft",
	})
	serveListing(f)
	path := editPath + "/listings/en-US"
	f.on("GET "+path, 200, `{"language":"en-US","title":"Title"}`)
	f.on("GET "+path+"/icon", 200, imageList(srv, [2]string{"icon", iconC}))
	f.on("GET /img/icon=s0", 200, iconC)
	res := run(t, srv, "metadata", "pull", "--dir", dir, "--images", "--edit", "e1", "--language", "en-US")
	if res.code != ExitOK || !strings.Contains(res.stdout, `"images":1`) {
		t.Fatalf("unexpected result: %+v", res)
	}
	want := []string{"GET " + path}
	for _, imageType := range imageTypes {
		want = append(want, "GET "+path+"/"+imageType)
	}
	f.assertCalls(append(want, "GET /img/icon=s0")...)
	if data, err := os.ReadFile(filepath.Join(dir, "en-US/images/icon.jpg")); err != nil || string(data) != iconC {
		t.Errorf("selected language icon: %q, %v", data, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "en-US/images/icon.png")); !os.IsNotExist(err) {
		t.Error("old selected icon still present")
	}
	if data, err := os.ReadFile(filepath.Join(dir, "fr-CA/images/icon.png")); err != nil || string(data) != "draft" {
		t.Errorf("unselected language icon changed: %q, %v", data, err)
	}
}

func TestMetadataPullIncompleteSelectionPreservesDrafts(t *testing.T) {
	for _, tc := range []struct {
		name, body   string
		status, code int
	}{
		{"missing", `{"error":{"code":404,"message":"not found"}}`, 404, ExitAPI},
		{"wrong language", `{"language":"de-DE","title":"Wrong"}`, 200, ExitError},
		{"missing language", `{"title":"Unknown"}`, 200, ExitError},
		{"no listing fields", `{"language":"fr-CA"}`, 200, ExitError},
		{"different resource", `{"language":"fr-CA","text":"Release notes"}`, 200, ExitError},
		{"error object", `{"language":"fr-CA","error":{"code":404}}`, 200, ExitError},
		{"invalid text", `{"language":"fr-CA","title":null}`, 200, ExitError},
		{"invalid encoding", `{"language":"fr-CA","title":"` + "\xff" + `"}`, 200, ExitError},
		{"trailing data", `{"language":"fr-CA"} {}`, 200, ExitError},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, srv := newFakePlay(t)
			dir := t.TempDir()
			writeImages(t, dir, map[string]string{"en-US/title.txt": "Draft"})
			path := editPath + "/listings/"
			f.on("GET "+path+"en-US", 200, `{"language":"en-US","title":"Changed"}`)
			f.on("GET "+path+"fr-CA", tc.status, tc.body)
			res := run(t, srv, "metadata", "pull", "--dir", dir, "--images", "--language", "en-US", "--language", "fr-CA")
			if res.code != tc.code || res.stdout != "" || !strings.Contains(res.stderr, "fr-CA") {
				t.Fatalf("unexpected result: %+v", res)
			}
			f.assertCalls("POST "+appPrefix+"/edits", "GET "+path+"en-US", "GET "+path+"fr-CA", "DELETE "+editPath)
			if got := listDir(t, dir); !slices.Equal(got, []string{"en-US/title.txt"}) {
				t.Errorf("files changed on disk: %v", got)
			}
			if data, err := os.ReadFile(filepath.Join(dir, "en-US/title.txt")); err != nil || string(data) != "Draft" {
				t.Errorf("draft changed: %q, %v", data, err)
			}
		})
	}
}

func TestMetadataPullAcceptsAnExplicitlyEmptyField(t *testing.T) {
	f, srv := newFakePlay(t)
	dir := t.TempDir()
	writeImages(t, dir, map[string]string{"fr-CA/title.txt": "Old", "fr-CA/video.txt": "Stale"})
	path := editPath + "/listings/fr-CA"
	f.on("GET "+path, 200, `{"language":"fr-CA","title":"","futureField":true}`)
	res := run(t, srv, "metadata", "pull", "--dir", dir, "--language=fr-CA", "--edit=e1")
	if res.code != ExitOK {
		t.Fatalf("unexpected result: %+v", res)
	}
	f.assertCalls("GET " + path)
	for _, file := range []string{"title.txt", "short_description.txt", "full_description.txt", "video.txt"} {
		if got, err := os.ReadFile(filepath.Join(dir, "fr-CA", file)); err != nil || string(got) != "\n" {
			t.Errorf("%s: got %q, %v", file, got, err)
		}
	}
}

func TestMetadataPullChecksEverySelectedDestinationBeforeOpeningEdit(t *testing.T) {
	f, srv := newFakePlay(t)
	dir := t.TempDir()
	writeImages(t, dir, map[string]string{
		"en-US/title.txt":          "Draft",
		"fr-CA/title.txt/conflict": "Keep this directory",
	})
	res := run(t, srv, "metadata", "pull", "--dir", dir, "--images", "--language=en-US,fr-CA")
	if res.code != ExitError || res.stdout != "" || !strings.Contains(res.stderr, "title.txt") {
		t.Fatalf("unexpected result: %+v", res)
	}
	f.assertCalls()
	if got := listDir(t, dir); !slices.Equal(got, []string{"en-US/title.txt", "fr-CA/title.txt/conflict"}) {
		t.Errorf("files changed on disk: %v", got)
	}
	if data, err := os.ReadFile(filepath.Join(dir, "en-US/title.txt")); err != nil || string(data) != "Draft" {
		t.Errorf("draft changed: %q, %v", data, err)
	}
}

func TestMetadataCommandsRefuseMismatchedLanguageCasing(t *testing.T) {
	for _, command := range []string{"pull", "diff", "push"} {
		t.Run(command, func(t *testing.T) {
			f, srv := newFakePlay(t)
			dir := t.TempDir()
			writeImages(t, dir, map[string]string{"en-us/title.txt": "Draft"})
			path := editPath + "/listings"
			f.on("GET "+path, 200, `{"listings":[{"language":"en-US","title":"Live"}]}`)
			if command == "pull" {
				res := run(t, srv, "metadata", "pull", "--dir", dir, "--language=en-US")
				if res.code != ExitError || !strings.Contains(res.stderr, "en-us") {
					t.Fatalf("selected pull: %+v", res)
				}
				f.assertCalls()
			}
			res := run(t, srv, "metadata", command, "--dir", dir, "--edit=e1", "--images")
			if res.code != ExitError || res.stdout != "" || !strings.Contains(res.stderr, "en-us") || !strings.Contains(res.stderr, "en-US") {
				t.Fatalf("unexpected result: %+v", res)
			}
			f.assertCalls("GET " + path)
			if got := listDir(t, dir); !slices.Equal(got, []string{"en-us/title.txt"}) {
				t.Errorf("unexpected files: %v", got)
			}
			if data, err := os.ReadFile(filepath.Join(dir, "en-us/title.txt")); err != nil || string(data) != "Draft" {
				t.Errorf("draft changed: %q, %v", data, err)
			}
		})
	}
}

func TestMetadataPullRejectsInvalidSelectors(t *testing.T) {
	for _, flag := range []string{"--language=", "--language= ", "--language=en-US,", "--language=en-us", "--language=fr-CA,../en", "--dir= ", "--edit="} {
		t.Run(flag, func(t *testing.T) {
			f, srv := newFakePlay(t)
			dir := t.TempDir()
			res := run(t, srv, "metadata", "pull", "--dir", dir, "--language=en-US", flag)
			if res.code != ExitUsage || res.stdout != "" || len(listDir(t, dir)) != 0 {
				t.Errorf("unexpected result: %+v", res)
			}
			f.assertCalls()
		})
	}
}

func TestMCPMetadataPullSelection(t *testing.T) {
	f, srv := newFakePlay(t)
	dir := t.TempDir()
	writeImages(t, dir, map[string]string{"de-DE/title.txt": "Draft"})
	path := appPrefix + "/edits/staged/listings/fr-CA"
	f.on("GET "+path, 200, `{"language":"fr-CA","title":"Titre"}`)
	cs := mcpClient(t, srv, mcpOptions{})
	for _, languages := range []any{nil, []string{}, []string{"fr-CA", " "}, []string{"fr-CA,"}} {
		if text, isError, _ := call(t, cs, "metadata_pull", map[string]any{"dir": dir, "languages": languages}); !isError {
			t.Errorf("accepted invalid languages %v: %s", languages, text)
		}
	}
	f.assertCalls()
	text, isError, _ := call(t, cs, "metadata_pull", map[string]any{
		"dir": dir, "languages": []string{"fr-CA"}, "edit": "staged",
	})
	if isError || !strings.Contains(text, `"languages":["fr-CA"]`) {
		t.Fatalf("unexpected tool response: %s", text)
	}
	f.assertCalls("GET " + path)
	if data, err := os.ReadFile(filepath.Join(dir, "fr-CA/title.txt")); err != nil || string(data) != "Titre\n" {
		t.Errorf("selected listing: %q, %v", data, err)
	}
	if data, err := os.ReadFile(filepath.Join(dir, "de-DE/title.txt")); err != nil || string(data) != "Draft" {
		t.Errorf("draft outside selection: %q, %v", data, err)
	}
}
