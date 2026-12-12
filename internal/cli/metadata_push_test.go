package cli

import (
	"strings"
	"testing"
)

func TestMetadataPushCannotInferANewLanguageFromAnInvalidResponse(t *testing.T) {
	dir := t.TempDir()
	writeImages(t, dir, map[string]string{"en-US/title.txt": "Local title"})
	for _, reply := range []string{
		`{"error":{"code":502}}`, `null`, ``, `{"listings":null}`, `{"listings":"invalid"}`,
		`{"message":"not a list"}`, `{"kind":"wrong"}`,
		`{"kind":"wrong","listings":[]}`,
		`{"kind":"androidpublisher#listingsListResponse","listing":[{"language":"en-US"}]}`,
		`{"listings":[null]}`, `{"listings":[{"title":"Remote title"}]}`,
		`{"listings":[{"language":"en-US"},{"language":42}]}`,
		`{"listings":[{"language":"en-US","title":"One"},{"language":"en-US","title":"Two"}]}`,
		`{"listings":[{"language":"en-US"},{"language":"en-us"}]}`,
	} {
		f, srv := newFakePlay(t)
		path := editPath + "/listings"
		f.on("GET "+path, 200, reply)
		res := run(t, srv, "metadata", "push", "--dir", dir, "--confirm")
		if res.code != ExitError || res.stdout != "" {
			t.Errorf("response %q: %+v", reply, res)
		}
		f.assertCalls("POST "+appPrefix+"/edits", "GET "+path, "DELETE "+editPath)
	}
}

func TestMetadataPushChecksEveryExistingImageGroupBeforeWriting(t *testing.T) {
	dir := t.TempDir()
	writeImages(t, dir, map[string]string{
		"en-US/title.txt":                      "Local title",
		"en-US/images/phoneScreenshots/01.png": shotA,
		"en-US/images/icon.jpg":                iconC,
	})
	path := editPath + "/listings"
	for _, reply := range []string{
		`{"error":{"code":502}}`, `null`, ``, `{"images":null}`, `{"images":"invalid"}`,
		`{"message":"not a list"}`,
		`{"images":[null]}`, `{"images":[{"id":"1"}]}`, `{"images":[{"sha256":"bad"}]}`,
		`{"images":[{"sha256":"` + sha(shotB) + `"},{"sha256":"` + strings.Repeat("x", 64) + `"}]}`,
		`{"images":[{"sha256":"` + sha(shotA) + `"},{"sha256":"` + sha(shotB) + `"}]}`,
	} {
		f, srv := newFakePlay(t)
		serveListing(f)
		f.on("GET "+path+"/en-US/icon", 200, reply)
		res := run(t, srv, "metadata", "push", "--dir", dir, "--images", "--edit", "e1")
		if res.code != ExitError || res.stdout != "" || !strings.Contains(res.stderr, "en-US icon") {
			t.Errorf("response %q: %+v", reply, res)
		}
		f.assertCalls("GET "+path, "GET "+path+"/en-US/phoneScreenshots", "GET "+path+"/en-US/icon")
	}
}

func TestMetadataPushNewLanguageChecksImagesAfterCreatingListing(t *testing.T) {
	path := editPath + "/listings"
	dir := t.TempDir()
	writeImages(t, dir, map[string]string{"fr-CA/title.txt": "Titre", "fr-CA/images/icon.jpg": iconC})
	for _, tc := range []struct {
		name, reply string
		code        int
	}{
		{"same image with uppercase hash", `{"images":[{"sha256":"` + strings.ToUpper(sha(iconC)) + `"}]}`, ExitOK},
		{"failed lookup discards temporary edit", `{"error":{"code":502}}`, ExitError},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, srv := newFakePlay(t)
			f.on("GET "+path, 200, `{"kind":"androidpublisher#listingsListResponse"}`)
			f.on("PUT "+path+"/fr-CA", 200, `{"language":"fr-CA","title":"Titre"}`)
			f.on("GET "+path+"/fr-CA/icon", 200, tc.reply)
			res := run(t, srv, "metadata", "push", "--dir", dir, "--images", "--dry-run")
			if res.code != tc.code {
				t.Errorf("exit %d: %s", res.code, res.stderr)
			}
			want := []string{"POST " + appPrefix + "/edits", "GET " + path, "PUT " + path + "/fr-CA", "GET " + path + "/fr-CA/icon"}
			if tc.code == ExitOK {
				want = append(want, "POST "+editPath+":validate")
				if !strings.Contains(res.stdout, `"action":"unchanged"`) {
					t.Errorf("unexpected action: %s", res.stdout)
				}
			} else if res.stdout != "" {
				t.Errorf("unexpected output: %s", res.stdout)
			}
			f.assertCalls(append(want, "DELETE "+editPath)...)
			f.assertBody("PUT "+path+"/fr-CA", `{"language":"fr-CA","title":"Titre"}`)
		})
	}
}

func TestMetadataPushMixedLanguagesChecksImagesBeforeReplacingAny(t *testing.T) {
	f, srv := newFakePlay(t)
	dir := t.TempDir()
	writeImages(t, dir, map[string]string{
		"en-US/title.txt":       "Changed",
		"en-US/images/icon.jpg": iconC,
		"fr-CA/title.txt":       "Nouveau",
		"fr-CA/images/icon.jpg": iconC,
	})
	path := editPath + "/listings"
	serveListing(f)
	f.on("PATCH "+path+"/en-US", 200, `{"language":"en-US","title":"Changed"}`)
	f.on("PUT "+path+"/fr-CA", 200, `{"language":"fr-CA","title":"Nouveau"}`)
	f.on("GET "+path+"/fr-CA/icon", 200, `{"images":null}`)

	res := run(t, srv, "metadata", "push", "--dir", dir, "--images", "--confirm")
	if res.code != ExitError || res.stdout != "" || !strings.Contains(res.stderr, "fr-CA icon") {
		t.Fatalf("unexpected result: %+v", res)
	}
	f.assertCalls("POST "+appPrefix+"/edits", "GET "+path,
		"GET "+path+"/en-US/icon", "PATCH "+path+"/en-US",
		"PUT "+path+"/fr-CA", "GET "+path+"/fr-CA/icon",
		"DELETE "+editPath)
}
