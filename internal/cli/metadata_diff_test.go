package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func checkMetadataDiff(t *testing.T, res result, want string) {
	t.Helper()
	if res.code != ExitOK {
		t.Fatalf("exit %d: %s", res.code, res.stderr)
	}
	var got, expected any
	if err := json.Unmarshal([]byte(res.stdout), &got); err != nil {
		t.Fatalf("invalid JSON: %v: %s", err, res.stdout)
	}
	if err := json.Unmarshal([]byte(want), &expected); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, expected) {
		t.Errorf("got %s\nwant %s", res.stdout, want)
	}
}

func TestMetadataDiffReadOnly(t *testing.T) {
	f, srv := newFakePlay(t)
	dir := t.TempDir()
	writeImages(t, dir, map[string]string{
		"en-US/title.txt":                      "Unpublished title\r\n",
		"en-US/short_description.txt":          "Matches\n",
		"en-US/video.txt":                      "\n",
		"en-US/images/phoneScreenshots/10.png": shotA,
		"en-US/images/phoneScreenshots/2.png":  shotB,
		"en-US/images/icon.jpg":                iconC,
		"fr-CA/title.txt":                      "Titre",
		"fr-CA/images/icon.jpg":                iconC,
		"it-IT/title.txt":                      "Excluded",
	})
	path := editPath + "/listings"
	f.on("GET "+path, 200, `{"listings":[
		{"language":"de-DE","title":"Only on Play"},
		{"language":"en-US","title":"Old","shortDescription":"Matches","fullDescription":"Kept","video":"Old video"}
	]}`)
	f.on("GET "+path+"/en-US/phoneScreenshots", 200, imageList(srv, [2]string{"a", shotA}, [2]string{"b", shotB}))
	f.on("GET "+path+"/en-US/icon", 200, `{"images":[{"sha256":"`+strings.ToUpper(sha(iconC))+`"}]}`)

	res := runPolicy(t, srv, "read-only", "metadata", "diff", "--dir", dir, "--images",
		"--language", "en-US, fr-CA", "--language", "en-US")
	checkMetadataDiff(t, res, `{"changes":[
		{"language":"en-US","item":"title","action":"update"},
		{"language":"en-US","item":"video","action":"clear"},
		{"language":"en-US","item":"phoneScreenshots","action":"replace","reason":"order","before":2,"after":2},
		{"language":"fr-CA","item":"title","action":"create"},
		{"language":"fr-CA","item":"icon","action":"pending","after":1}
	]}`)
	f.assertCalls("POST "+appPrefix+"/edits", "GET "+path,
		"GET "+path+"/en-US/phoneScreenshots", "GET "+path+"/en-US/icon", "DELETE "+editPath)
	if data, err := os.ReadFile(filepath.Join(dir, "en-US", "title.txt")); err != nil || string(data) != "Unpublished title\r\n" {
		t.Errorf("local draft changed: %q, %v", data, err)
	}
}

func TestMetadataDiffShowsTextOnlyOnRequest(t *testing.T) {
	f, srv := newFakePlay(t)
	dir := t.TempDir()
	writeImages(t, dir, map[string]string{
		"en-US/full_description.txt": "First\nSecond\n",
		"en-US/video.txt":            "",
		"en-US/images/icon.jpg":      iconC,
		"fr-CA/title.txt":            "Titre",
	})
	path := appPrefix + "/edits/staged/listings"
	f.on("GET "+path, 200, `{"listings":[{"language":"en-US","video":"Old video"}]}`)
	res := run(t, srv, "metadata", "diff", "--dir", dir, "--edit", "staged", "--show-text", "--pretty")
	checkMetadataDiff(t, res, `{"changes":[
		{"language":"en-US","item":"fullDescription","action":"update","before":"","after":"First\nSecond"},
		{"language":"en-US","item":"video","action":"clear","before":"Old video","after":""},
		{"language":"fr-CA","item":"title","action":"create","after":"Titre"}
	]}`)
	f.assertCalls("GET " + path)
}

func TestMetadataDiffImagesOnly(t *testing.T) {
	dir := t.TempDir()
	writeImages(t, dir, map[string]string{"en-US/images/icon.jpg": iconC})
	for _, tc := range []struct{ name, reply, want string }{
		{"same", `{"images":[{"sha256":"` + sha(iconC) + `"}]}`, `{"changes":[]}`},
		{"first upload", `{}`, `{"changes":[{"language":"en-US","item":"icon","action":"replace","reason":"count","before":0,"after":1}]}`},
		{"different file", `{"images":[{"sha256":"` + sha(shotA) + `"}]}`, `{"changes":[{"language":"en-US","item":"icon","action":"replace","reason":"content","before":1,"after":1}]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, srv := newFakePlay(t)
			path := editPath + "/listings/en-US/icon"
			f.on("GET "+path, 200, tc.reply)
			res := run(t, srv, "metadata", "diff", "--dir", dir, "--images", "--edit", "e1")
			checkMetadataDiff(t, res, tc.want)
			f.assertCalls("GET " + path)
		})
	}
}

func TestMetadataDiffCheck(t *testing.T) {
	dir := t.TempDir()
	writeImages(t, dir, map[string]string{"en-US/title.txt": "Draft"})
	for _, tc := range []struct {
		name, reply, want string
		code              int
	}{
		{"same", `{"listings":[{"language":"en-US","title":"Draft"}]}`, `{"changes":[]}`, ExitOK},
		{"different", `{"listings":[{"language":"en-US","title":"Old"}]}`, `{"changes":[{"language":"en-US","item":"title","action":"update"}]}`, ExitDifferences},
		{"failed comparison", `{"listings":null}`, "", ExitError},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, srv := newFakePlay(t)
			path := editPath + "/listings"
			f.on("GET "+path, 200, tc.reply)
			res := runPolicy(t, srv, "read-only", "metadata", "diff", "--dir", dir, "--check")
			if res.code != tc.code || strings.TrimSpace(res.stdout) != tc.want {
				t.Errorf("unexpected result: %+v", res)
			}
			f.assertCalls("POST "+appPrefix+"/edits", "GET "+path, "DELETE "+editPath)
		})
	}
}

func TestMetadataDiffCountsRepeatedScreenshots(t *testing.T) {
	f, srv := newFakePlay(t)
	dir := t.TempDir()
	writeImages(t, dir, map[string]string{
		"en-US/images/phoneScreenshots/1.png": shotA,
		"en-US/images/phoneScreenshots/2.png": shotA,
		"en-US/images/phoneScreenshots/3.png": shotB,
	})
	path := editPath + "/listings/en-US/phoneScreenshots"
	f.on("GET "+path, 200, imageList(srv, [2]string{"a", shotA}, [2]string{"b", shotB}, [2]string{"c", shotB}))
	res := run(t, srv, "metadata", "diff", "--dir", dir, "--images", "--edit", "e1", "-o", "table")
	if res.code != ExitOK || !strings.Contains(res.stdout, "replace (content)") {
		t.Errorf("different multiplicities are not a reorder: %+v", res)
	}
	f.assertCalls("GET " + path)
}

func TestMetadataDiffTable(t *testing.T) {
	dir := t.TempDir()
	writeImages(t, dir, map[string]string{"en-US/title.txt": "Draft\nTitle"})
	for _, tc := range []struct {
		name, title, want string
		showText          bool
	}{
		{"same", `Draft\nTitle`, "No changes.", false},
		{"summary", "Live", "LANGUAGE ITEM ACTION en-US title update", false},
		{"quoted", "Live", `LANGUAGE ITEM ACTION BEFORE AFTER en-US title update "Live" "Draft\nTitle"`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, srv := newFakePlay(t)
			path := editPath + "/listings"
			f.on("GET "+path, 200, `{"listings":[{"language":"en-US","title":"`+tc.title+`"}]}`)
			args := []string{"metadata", "diff", "--dir", dir, "--edit", "e1", "-o", "table"}
			if tc.showText {
				args = append(args, "--show-text")
			}
			res := run(t, srv, args...)
			if res.code != ExitOK || strings.Join(strings.Fields(res.stdout), " ") != tc.want {
				t.Errorf("unexpected table: %+v", res)
			}
			f.assertCalls("GET " + path)
		})
	}
}

func TestMetadataDiffKeepsTextDifferencesVisible(t *testing.T) {
	dir := t.TempDir()
	prefix := strings.Repeat("長い説明 ", 50)
	writeImages(t, dir, map[string]string{
		"en-US/title.txt":            "My  App",
		"en-US/full_description.txt": prefix + "New ending",
	})
	f, srv := newFakePlay(t)
	path := editPath + "/listings"
	f.on("GET "+path, 200, `{"listings":[{"language":"en-US","title":"My App","fullDescription":"`+prefix+`Old ending"}]}`)
	res := run(t, srv, "metadata", "diff", "--dir", dir, "--edit", "e1", "--show-text", "-o", "table")
	for _, part := range []string{"Old ending", "New ending", `"My App"`, `"My \x20App"`} {
		if res.code != ExitOK || !strings.Contains(res.stdout, part) {
			t.Errorf("missing %q: %+v", part, res)
		}
	}
	f.assertCalls("GET " + path)
}

func TestMetadataDiffNoPartialResults(t *testing.T) {
	dir := t.TempDir()
	writeImages(t, dir, map[string]string{
		"en-US/title.txt":       "Draft",
		"en-US/images/icon.jpg": iconC,
	})
	path := editPath + "/listings"
	for _, tc := range []struct {
		name, listings, images string
	}{
		{"error envelope", `{"error":{"code":503}}`, ""},
		{"invalid text field", `{"listings":[{"language":"en-US","title":null}]}`, ""},
		{"invalid encoding", `{"listings":[{"language":"en-US","title":"` + "\xff" + `"}]}`, ""},
		{"duplicate language", `{"listings":[{"language":"en-US","title":"Old"},{"language":"en-US","title":"Draft"}]}`, ""},
		{"invalid image hash", `{"listings":[{"language":"en-US","title":"Old"}]}`, `{"images":[{"sha256":"bad"}]}`},
		{"two icons", `{"listings":[{"language":"en-US"}]}`, `{"images":[{"sha256":"` + sha(shotA) + `"},{"sha256":"` + sha(shotB) + `"}]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, srv := newFakePlay(t)
			f.on("GET "+path, 200, tc.listings)
			want := []string{"POST " + appPrefix + "/edits", "GET " + path}
			if tc.images != "" {
				f.on("GET "+path+"/en-US/icon", 200, tc.images)
				want = append(want, "GET "+path+"/en-US/icon")
			}
			res := run(t, srv, "metadata", "diff", "--dir", dir, "--images", "--show-text")
			if res.code != ExitError || res.stdout != "" {
				t.Errorf("unexpected result: %+v", res)
			}
			f.assertCalls(append(want, "DELETE "+editPath)...)
		})
	}
}

func TestMetadataDiffAndPushRejectInvalidListingEncoding(t *testing.T) {
	dir := t.TempDir()
	writeImages(t, dir, map[string]string{"en-US/title.txt": "Private draft\xff"})
	for _, command := range []string{"diff", "push"} {
		f, srv := newFakePlay(t)
		res := run(t, srv, "metadata", command, "--dir", dir, "--edit", "e1")
		if res.code != ExitUsage || res.stdout != "" || !strings.Contains(res.stderr, "title.txt") ||
			!strings.Contains(res.stderr, "UTF-8") || strings.Contains(res.stderr, "Private draft") {
			t.Errorf("unexpected %s result: %+v", command, res)
		}
		f.assertCalls()
	}
}

func TestMetadataDiffRejectsBadInputsBeforeOpeningEdit(t *testing.T) {
	dir := t.TempDir()
	writeImages(t, dir, map[string]string{"en-US/title.txt": "Draft", "en-US/images/icon.jpg": ""})
	for _, flags := range [][]string{
		{"--confirm"}, {"--dry-run"}, {"--edit="}, {"--dir="}, {"--language=en-US,"},
		{"--language=en-US,../fr"}, {"--language=fr-CA"}, {"--images"},
	} {
		t.Run(strings.Join(flags, " "), func(t *testing.T) {
			f, srv := newFakePlay(t)
			res := run(t, srv, append([]string{"metadata", "diff", "--dir", dir}, flags...)...)
			if res.code != ExitUsage || res.stdout != "" {
				t.Errorf("unexpected result: %+v", res)
			}
			f.assertCalls()
		})
	}
}

func TestMetadataDiffAndPushSkipUnselectedFiles(t *testing.T) {
	dir := t.TempDir()
	writeImages(t, dir, map[string]string{
		"en-US/title.txt":          "Draft",
		"fr-CA/title.txt/not-text": "Invalid listing",
		"fr-CA/images/icon.jpg":    "",
	})
	f, srv := newFakePlay(t)
	serveListing(f)
	path := editPath + "/listings"
	f.on("PATCH "+path+"/en-US", 200, `{"language":"en-US","title":"Draft"}`)
	for _, command := range []string{"diff", "push"} {
		res := run(t, srv, "metadata", command, "--dir", dir, "--edit", "e1", "--language", "en-US", "--images")
		if res.code != ExitOK {
			t.Fatalf("%s: %s", command, res.stderr)
		}
	}
	f.assertCalls("GET "+path, "GET "+path, "PATCH "+path+"/en-US")
	f.assertBody("PATCH "+path+"/en-US", `{"title":"Draft"}`)
}

func TestMetadataRequiresInputForEachSelectedLanguage(t *testing.T) {
	dir := t.TempDir()
	writeImages(t, dir, map[string]string{
		"en-US/title.txt":         "Same",
		"fr-CA/title.txt":         "Changed",
		"es-ES/changelogs/42.txt": "Notes only",
		"de-DE/images/icon.jpg":   iconC,
	})
	for _, missing := range []string{"fr-ca", "it-IT", "es-ES", "de-DE"} {
		t.Run(missing, func(t *testing.T) {
			f, srv := newFakePlay(t)
			for _, args := range [][]string{{"diff", "--check"}, {"push", "--dry-run"}, {"push", "--edit=e1"}} {
				res := run(t, srv, "metadata", args[0], args[1], "--dir", dir, "--language=en-US,"+missing)
				if res.code != ExitUsage || res.stdout != "" || !strings.Contains(res.stderr, missing) {
					t.Errorf("%s accepted a partial selection: %+v", args[0], res)
				}
			}
			f.assertCalls()
		})
	}
	f, srv := newFakePlay(t)
	cs := mcpClient(t, srv, mcpOptions{})
	for _, tool := range []string{"metadata_diff", "metadata_push"} {
		msg, failed, _ := call(t, cs, tool, map[string]any{"dir": dir, "languages": []string{"en-US", "fr-ca"}, "images": true})
		if !failed || !strings.Contains(msg, "fr-ca") {
			t.Errorf("%s accepted a partial selection: %s", tool, msg)
		}
	}
	f.assertCalls()
	// With --images a language can supply just an image.
	path := editPath + "/listings"
	f.on("GET "+path, 200, `{"listings":[{"language":"en-US","title":"Same"}]}`)
	f.on("GET "+path+"/de-DE/icon", 200, `{"images":[{"sha256":"`+sha(iconC)+`"}]}`)
	res := run(t, srv, "metadata", "diff", "--check", "--edit=e1", "--dir", dir, "--images", "--language=en-US,de-DE", "--language=de-DE")
	checkMetadataDiff(t, res, `{"changes":[]}`)
	f.assertCalls("GET "+path, "GET "+path+"/de-DE/icon")
}

func TestMCPMetadataDiff(t *testing.T) {
	f, srv := newFakePlay(t)
	dir := t.TempDir()
	writeImages(t, dir, map[string]string{
		"en-US/title.txt":       "Private draft",
		"en-US/images/icon.jpg": iconC,
		"fr-CA/title.txt":       "Excluded",
	})
	serveListing(f)
	cs := mcpClient(t, srv, mcpOptions{readOnly: true})
	t.Setenv(EnvPolicy, "read-only")
	tool := toolNames(t, cs)["metadata_diff"]
	if tool == nil || tool.Annotations == nil || !tool.Annotations.ReadOnlyHint {
		t.Fatal("missing read-only metadata_diff")
	}
	props := schemaProps(t, tool)
	if props["apply"] != nil || props["show_text"] != nil || props["edit"] == nil {
		t.Fatalf("unexpected schema: %v", props)
	}
	for _, args := range []map[string]any{
		{"dir": dir, "languages": []string{}}, {"dir": dir, "languages": []string{" "}},
		{"dir": dir, "apply": true}, {"dir": dir, "show_text": true}, {"dir": dir, "edit": ""},
	} {
		if text, isError, _ := call(t, cs, "metadata_diff", args); !isError {
			t.Errorf("accepted %v: %s", args, text)
		}
	}
	f.assertCalls()
	text, isError, res := call(t, cs, "metadata_diff", map[string]any{
		"dir": dir, "languages": []string{"en-US"}, "images": true, "edit": "e1",
	})
	if isError || res.StructuredContent == nil {
		t.Fatalf("unexpected tool response: %s", text)
	}
	checkMetadataDiff(t, result{stdout: text}, `{"changes":[
		{"language":"en-US","item":"title","action":"update"},
		{"language":"en-US","item":"icon","action":"replace","reason":"count","before":0,"after":1}
	]}`)
	f.assertCalls("GET "+editPath+"/listings", "GET "+editPath+"/listings/en-US/icon")
}
