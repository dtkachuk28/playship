package main

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRun(t *testing.T) {
	const before = `{"resources":{"edits":{"methods":{
		"commit":{"id":"p.edits.commit","httpMethod":"POST","path":"v3/{+x}:commit","flatPath":"v3/edits/{editId}:commit",
			"parameters":{"editId":{"location":"path"},"b":{"location":"query"},"a":{"location":"query"}}},
		"get":{"id":"p.edits.get","httpMethod":"GET","path":"v3/edits/{editId}"}},
		"resources":{"tracks":{"methods":{"list":{"id":"p.edits.tracks.list","httpMethod":"GET","path":"v3/tracks"}}}}}}}`
	body := before
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte(body))
	}))
	defer srv.Close()
	file := filepath.Join(t.TempDir(), "methods.txt")
	check := func(update bool) (string, error) {
		var out bytes.Buffer
		err := run(&out, []string{srv.URL}, file, update)
		return out.String(), err
	}

	if _, err := check(true); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	want := "p.edits.commit POST v3/edits/{editId}:commit ?a,b\np.edits.get GET v3/edits/{editId}\np.edits.tracks.list GET v3/tracks\n"
	if string(data) != want {
		t.Errorf("file:\n%s\nwant:\n%s", data, want)
	}
	if out, err := check(false); err != nil || out != "No changes in 3 methods.\n" {
		t.Errorf("unchanged: %q, %v", out, err)
	}

	// A new parameter and a removed method are both reported.
	body = strings.NewReplacer(`"a":{"location":"query"}`, `"a":{"location":"query"},"c":{"location":"query"}`,
		`"list":{"id":"p.edits.tracks.list","httpMethod":"GET","path":"v3/tracks"}`, ``).Replace(before)
	out, err := check(false)
	if err == nil || !strings.Contains(out, "+ p.edits.commit POST v3/edits/{editId}:commit ?a,b,c\n") || !strings.Contains(out, "- p.edits.tracks.list GET v3/tracks\n") {
		t.Errorf("changed: %q, %v", out, err)
	}

	// An answer that is not a discovery document is not "everything removed".
	for _, body = range []string{`{}`, `<html>`} {
		if out, err := check(false); err == nil || out != "" {
			t.Errorf("%s: %q, %v", body, out, err)
		}
	}
}
