package play

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type downloadWriter func([]byte) (int, error)

func (w downloadWriter) Write(p []byte) (int, error) { return w(p) }

func TestDownloadStreamsAfterRetry(t *testing.T) {
	var attempts atomic.Int32
	written := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.RequestURI() != "/file?alt=media" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL)
		}
		if attempts.Add(1) == 1 {
			http.Error(w, "retry this response", http.StatusServiceUnavailable)
			return
		}
		io.WriteString(w, "first")
		w.(http.Flusher).Flush()
		select {
		case <-written:
			io.WriteString(w, "second")
		case <-r.Context().Done():
			t.Error("request cancelled before first write")
		case <-time.After(5 * time.Second):
			t.Error("download buffered the response before writing")
		}
	}))
	defer srv.Close()
	var dst bytes.Buffer
	signal := sync.OnceFunc(func() { close(written) })
	c := newTestClient(srv)
	c.Policy = PolicyReadOnly
	n, err := c.Download(t.Context(), "/file", downloadWriter(func(p []byte) (int, error) {
		signal()
		return dst.Write(p)
	}))
	if err != nil || attempts.Load() != 2 || n != 11 || dst.String() != "firstsecond" {
		t.Fatalf("download = %q, %d bytes, %d requests, error %v", dst.String(), n, attempts.Load(), err)
	}
}

func TestDownloadStopsOnWriteFailure(t *testing.T) {
	var attempts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		attempts.Add(1)
		io.WriteString(w, "file")
	}))
	defer srv.Close()
	full := errors.New("disk full")
	n, err := newTestClient(srv).Download(t.Context(), "/file", downloadWriter(func([]byte) (int, error) {
		return 1, full
	}))
	if !errors.Is(err, full) || n != 1 || attempts.Load() != 1 {
		t.Errorf("wrote %d bytes in %d attempts, error %v", n, attempts.Load(), err)
	}
}

func TestDownloadDoesNotWriteErrorBodies(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		io.WriteString(w, `{"error":{"message":"permission denied"}}`)
	}))
	defer srv.Close()
	var dst strings.Builder
	n, err := newTestClient(srv).Download(context.Background(), "/file", &dst)
	var api *APIError
	if !errors.As(err, &api) || !api.PermissionDenied() || n != 0 || dst.Len() != 0 {
		t.Errorf("download = %q, n = %d, error %v", dst.String(), n, err)
	}
}
