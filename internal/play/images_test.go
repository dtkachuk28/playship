package play

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestOriginalImageURL(t *testing.T) {
	tests := map[string]string{
		"https://lh3.googleusercontent.com/abc_DEF-123":      "https://lh3.googleusercontent.com/abc_DEF-123=s0",
		"https://lh3.googleusercontent.com/abc=w720-h310":    "https://lh3.googleusercontent.com/abc=s0",
		"https://lh3.googleusercontent.com/abc=s0":           "https://lh3.googleusercontent.com/abc=s0",
		"https://example.invalid/path=with/equals/in/dir/id": "https://example.invalid/path=with/equals/in/dir/id=s0",
	}
	for in, want := range tests {
		if got := OriginalImageURL(in); got != want {
			t.Errorf("OriginalImageURL(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestDownloadImage(t *testing.T) {
	original := []byte("\x89PNG\r\n\x1a\noriginal-size-image")
	preview := []byte("\x89PNG\r\n\x1a\npreview")
	sum := sha256.Sum256(original)
	want := hex.EncodeToString(sum[:])

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			t.Errorf("image request carried credentials: %q", r.Header.Get("Authorization"))
		}
		switch r.URL.Path {
		case "/img/a=s0":
			w.Write(original)
		case "/img/a":
			w.Write(preview) // what the bare URL serves
		case "/img/gone=s0":
			w.WriteHeader(http.StatusNotFound)
		default:
			w.Write(preview)
		}
	}))
	defer srv.Close()
	ctx := context.Background()

	data, err := DownloadImage(ctx, srv.Client(), srv.URL+"/img/a", want)
	if err != nil || string(data) != string(original) {
		t.Fatalf("got %d bytes, err %v; want the original", len(data), err)
	}
	// A response that is not the original must never be accepted.
	if _, err := DownloadImage(ctx, srv.Client(), srv.URL+"/img/other", want); err == nil || !strings.Contains(err.Error(), "does not match the original") {
		t.Errorf("hash mismatch: err = %v", err)
	}
	if _, err := DownloadImage(ctx, srv.Client(), srv.URL+"/img/gone", want); err == nil || !strings.Contains(err.Error(), "status 404") {
		t.Errorf("missing image: err = %v", err)
	}
	for _, bad := range []string{"file:///etc/passwd", "ftp://example.invalid/x", "not a url", ""} {
		if _, err := DownloadImage(ctx, srv.Client(), bad, want); err == nil || !strings.Contains(err.Error(), "refusing") {
			t.Errorf("DownloadImage(%q): err = %v", bad, err)
		}
	}
}
