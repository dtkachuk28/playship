package play

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// drop ends a request without an answer, as a lost connection does.
func drop(t *testing.T, w http.ResponseWriter) {
	t.Helper()
	conn, _, err := w.(http.Hijacker).Hijack()
	if err != nil {
		t.Error(err)
		return
	}
	conn.Close()
}

func TestDroppedConnectionIsRetriedWhenSafe(t *testing.T) {
	for method, wantCalls := range map[string]int32{
		http.MethodGet: 3, http.MethodPut: 3, http.MethodDelete: 1, http.MethodPost: 1, http.MethodPatch: 1,
	} {
		t.Run(method, func(t *testing.T) {
			var calls atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				switch calls.Add(1) {
				case 1:
					drop(t, w)
				case 2: // cut off in the middle of the answer
					w.Header().Set("Content-Length", "100")
					w.Write([]byte(`{"a":`))
				default:
					w.Write([]byte(`{}`))
				}
			}))
			defer srv.Close()
			raw, err := newTestClient(srv).Do(t.Context(), method, "/x", nil, nil)
			if got := calls.Load(); got != wantCalls || (err == nil) != (wantCalls == 3) {
				t.Errorf("calls = %d, want %d; %s, %v", got, wantCalls, raw, err)
			}
		})
	}
}

func TestDroppedConnectionRetriesEnd(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		drop(t, w)
	}))
	defer srv.Close()
	if _, err := newTestClient(srv).Do(t.Context(), http.MethodGet, "/x", nil, nil); err == nil || calls.Load() != maxRetries+1 {
		t.Errorf("calls = %d, want %d; err = %v", calls.Load(), maxRetries+1, err)
	}
	// The caller of ListReleases schedules its own checks.
	calls.Store(0)
	if _, err := newTestClient(srv).ListReleases(t.Context(), "com.example", "beta"); err == nil || calls.Load() != 1 {
		t.Errorf("ListReleases: calls = %d, want 1; err = %v", calls.Load(), err)
	}
}

func TestUnreachableServerIsNotRetried(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	c := newTestClient(srv)
	srv.Close()
	c.sleep = func(context.Context, time.Duration) error {
		t.Error("slept before a retry")
		return errors.New("stop")
	}
	if _, err := c.Do(t.Context(), http.MethodGet, "/x", nil, nil); err == nil {
		t.Error("want an error")
	}
	_, err := c.CommitEdit(t.Context(), "com.example", "e1", CommitOptions{})
	var unknown *CommitUnknownError
	if err == nil || errors.As(err, &unknown) {
		t.Errorf("err = %v, want a plain failure: the commit was never sent", err)
	}
}

func TestRetryHonoursRetryAfter(t *testing.T) {
	small := bytes.Repeat([]byte("x"), 10)
	large := make([]byte, SimpleUploadLimit+1)
	requests := map[string]func(*Client) error{
		"get": func(c *Client) error {
			_, err := c.Do(context.Background(), http.MethodGet, "/x", nil, nil)
			return err
		},
		"simple upload": func(c *Client) error {
			_, err := c.Upload(context.Background(), "/x", nil, "", bytes.NewReader(small), int64(len(small)), nil)
			return err
		},
		"upload session": func(c *Client) error {
			_, err := c.Upload(context.Background(), "/x", nil, "", bytes.NewReader(large), int64(len(large)), nil)
			return err
		},
	}
	for name, request := range requests {
		for after, wantSleeps := range map[string]int{"30": maxRetries, "3600": 0} {
			t.Run(name+" "+after, func(t *testing.T) {
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					w.Header().Set("Retry-After", after)
					w.WriteHeader(http.StatusServiceUnavailable)
				}))
				defer srv.Close()
				c := newTestClient(srv)
				var slept []time.Duration
				c.sleep = func(_ context.Context, d time.Duration) error {
					slept = append(slept, d)
					return nil
				}
				var apiErr *APIError
				if err := request(c); !errors.As(err, &apiErr) || apiErr.RetryAfter == 0 {
					t.Errorf("err = %v, want an APIError with RetryAfter", err)
				}
				if len(slept) != wantSleeps {
					t.Errorf("slept %v, want %d waits", slept, wantSleeps)
				}
				for _, d := range slept {
					if d < 30*time.Second {
						t.Errorf("waited %v, less than the 30s asked for", d)
					}
				}
			})
		}
	}
}

func TestUploadsAfterADroppedConnection(t *testing.T) {
	var mu sync.Mutex
	var paths []string
	sent := func() []string {
		mu.Lock()
		defer mu.Unlock()
		return paths
	}
	srv := httptest.NewUnstartedServer(nil)
	srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		paths = append(paths, r.Method+" "+r.URL.Path)
		first := len(paths) == 1
		mu.Unlock()
		switch {
		case first:
			drop(t, w)
		case r.Method == http.MethodPost:
			w.Header().Set("Location", srv.URL+"/session")
		default:
			w.Write([]byte(`{}`))
		}
	})
	srv.Start()
	defer srv.Close()
	c := newTestClient(srv)
	large := make([]byte, SimpleUploadLimit+1)
	if _, err := c.Upload(t.Context(), "/x", nil, "", bytes.NewReader(large), int64(len(large)), nil); err != nil {
		t.Errorf("large upload: %v (%v)", err, sent())
	}
	// Sending a small file twice could store it twice.
	mu.Lock()
	paths = nil
	mu.Unlock()
	if _, err := c.Upload(t.Context(), "/x", nil, "", strings.NewReader("img"), 3, nil); err == nil || len(sent()) != 1 {
		t.Errorf("small upload: %v, requests %v, want one", err, sent())
	}
}

func TestCommitWithoutAClearAnswer(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	for name, tt := range map[string]struct {
		answer  http.HandlerFunc
		unknown bool
	}{
		"dropped":      {func(w http.ResponseWriter, _ *http.Request) { drop(t, w) }, true},
		"server error": {func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusGatewayTimeout) }, true},
		"refused":      {func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusBadRequest) }, false},
		"cancelled": {func(_ http.ResponseWriter, r *http.Request) {
			cancel()
			<-r.Context().Done()
		}, true},
	} {
		t.Run(name, func(t *testing.T) {
			var calls atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				tt.answer(w, r)
			}))
			defer srv.Close()
			use := t.Context()
			if name == "cancelled" {
				use = ctx
			}
			_, err := newTestClient(srv).CommitEdit(use, "com.example", "e1", CommitOptions{})
			var unknown *CommitUnknownError
			if err == nil || errors.As(err, &unknown) != tt.unknown {
				t.Errorf("err = %v, want unknown %v", err, tt.unknown)
			}
			if calls.Load() != 1 {
				t.Errorf("the commit was sent %d times", calls.Load())
			}
		})
	}
}
