package play

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// newTestClient returns a client for srv whose retries do not sleep.
func newTestClient(srv *httptest.Server) *Client {
	c := New(srv.Client(), srv.URL, "playship/test")
	c.sleep = func(context.Context, time.Duration) error { return nil }
	return c
}

func TestPaths(t *testing.T) {
	if got, want := AppPath("com.example", "reviews", "a/b"), "/androidpublisher/v3/applications/com.example/reviews/a%2Fb"; got != want {
		t.Errorf("AppPath = %q, want %q", got, want)
	}
	if got, want := EditPath("com.example", "e1", "tracks", "wear:production"), "/androidpublisher/v3/applications/com.example/edits/e1/tracks/wear:production"; got != want {
		t.Errorf("EditPath = %q, want %q", got, want)
	}
}

func TestRetryAfter(t *testing.T) {
	now := time.Date(2026, 12, 12, 18, 0, 0, 0, time.UTC)
	for header, want := range map[string]time.Duration{
		"": 0, "0": 0, " 0012 ": 12 * time.Second,
		"+5": 0, "-5": 0, "1.5": 0, "2s": 0, "invalid": 0,
		"9223372037": math.MaxInt64, "18446744073709551616": math.MaxInt64,
		now.Add(3 * time.Minute).Format(http.TimeFormat): 3 * time.Minute,
		now.Add(-time.Minute).Format(http.TimeFormat):    0,
	} {
		if got := retryAfter(header, now); got != want {
			t.Errorf("retryAfter(%q) = %v, want %v", header, got, want)
		}
	}
}

func TestDoSendsJSONAndReturnsBody(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if r.Method != http.MethodPut || r.URL.Path != "/androidpublisher/v3/x" || r.URL.Query().Get("k") != "v" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL)
		}
		if ct := r.Header.Get("Content-Type"); ct != "application/json" {
			t.Errorf("Content-Type = %q", ct)
		}
		if ua := r.Header.Get("User-Agent"); ua != "playship/test" {
			t.Errorf("User-Agent = %q", ua)
		}
		if string(body) != `{"a":1}` {
			t.Errorf("body = %s", body)
		}
		fmt.Fprint(w, `{"ok":true}`)
	}))
	defer srv.Close()

	raw, err := newTestClient(srv).Do(context.Background(), http.MethodPut, "/androidpublisher/v3/x", map[string][]string{"k": {"v"}}, map[string]int{"a": 1})
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != `{"ok":true}` {
		t.Errorf("raw = %s", raw)
	}
}

func TestDoParsesAPIError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		fmt.Fprint(w, `{"error":{"code":403,"message":"The caller does not have permission","status":"PERMISSION_DENIED"}}`)
	}))
	defer srv.Close()

	_, err := newTestClient(srv).Do(context.Background(), http.MethodGet, AppPath("com.example", "reviews"), nil, nil)
	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		t.Fatalf("err = %v, want *APIError", err)
	}
	if apiErr.StatusCode != 403 || apiErr.Status != "PERMISSION_DENIED" || apiErr.Message != "The caller does not have permission" {
		t.Errorf("apiErr = %+v", apiErr)
	}
	if !strings.Contains(apiErr.Hint(), "Users and permissions") {
		t.Errorf("Hint = %q", apiErr.Hint())
	}
}

// Google Play uses 403 PERMISSION_DENIED both for callers without access
// and for rejected content; these are real response bodies.
func TestPermissionDeniedDependsOnTheMessage(t *testing.T) {
	tests := []struct {
		name       string
		status     int
		body       string
		wantDenied bool
		wantHint   string
	}{
		{"caller lacks permission", 403, `{"error":{"code":403,"message":"The caller does not have permission","status":"PERMISSION_DENIED"}}`, true, "Users and permissions"},
		{"version code reused", 403, `{"error":{"code":403,"message":"Version code 19 has already been used.","status":"PERMISSION_DENIED"}}`, false, "version code higher"},
		{"other 403", 403, `{"error":{"code":403,"message":"Something else was refused.","status":"PERMISSION_DENIED"}}`, false, ""},
		{"unauthenticated", 401, `{"error":{"code":401,"message":"Invalid Credentials","status":"UNAUTHENTICATED"}}`, true, "auth status --validate"},
		{"server error", 500, `{"error":{"code":500,"message":"Internal error encountered.","status":"INTERNAL"}}`, false, "server error"},
		{"bad request", 400, `{"error":{"code":400,"message":"Invalid value","status":"INVALID_ARGUMENT"}}`, false, ""},
		{"listing quota", 403, `{"error":{"code":403,"message":"Listing releases quota exceeded.","status":"PERMISSION_DENIED"}}`, false, "small quota of its own"},
		{"rate limited", 429, `{"error":{"code":429,"message":"Quota exceeded","status":"RESOURCE_EXHAUSTED"}}`, false, "limits how often"},
		{"unknown track", 404, `{"error":{"code":404,"message":"Track not found: nonexistent.","status":"NOT_FOUND"}}`, false, "tracks list"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newAPIError(http.MethodPost, "/x", tt.status, []byte(tt.body))
			if got := e.PermissionDenied(); got != tt.wantDenied {
				t.Errorf("PermissionDenied = %v, want %v", got, tt.wantDenied)
			}
			hint := e.Hint()
			if (tt.wantHint == "") != (hint == "") || !strings.Contains(hint, tt.wantHint) {
				t.Errorf("Hint = %q, want it to contain %q", hint, tt.wantHint)
			}
		})
	}
}

func TestDoRetriesIdempotentRequestsOnly(t *testing.T) {
	tests := []struct {
		method    string
		path      string
		wantCalls int
		wantErr   bool
	}{
		{http.MethodGet, "/x", 3, false},
		{http.MethodDelete, "/x", 3, false},
		{http.MethodPost, "/x", 1, true},
		// A price calculation is a POST that changes nothing.
		{http.MethodPost, ConvertPricesPath("com.example"), 3, false},
	}
	for _, tt := range tests {
		t.Run(tt.method+" "+tt.path, func(t *testing.T) {
			calls := 0
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				calls++
				if calls < 3 {
					w.WriteHeader(http.StatusServiceUnavailable)
					return
				}
				fmt.Fprint(w, `{}`)
			}))
			defer srv.Close()

			_, err := newTestClient(srv).Do(context.Background(), tt.method, tt.path, nil, nil)
			if (err != nil) != tt.wantErr {
				t.Errorf("err = %v, wantErr %v", err, tt.wantErr)
			}
			if calls != tt.wantCalls {
				t.Errorf("calls = %d, want %d", calls, tt.wantCalls)
			}
		})
	}
}

func TestEditLifecycle(t *testing.T) {
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = append(got, r.Method+" "+r.URL.RequestURI())
		fmt.Fprint(w, `{"id":"e1","expiryTimeSeconds":"1"}`)
	}))
	defer srv.Close()
	c := newTestClient(srv)
	ctx := context.Background()

	id, _, err := c.InsertEdit(ctx, "com.example")
	if err != nil || id != "e1" {
		t.Fatalf("InsertEdit = %q, %v", id, err)
	}
	if _, err := c.ValidateEdit(ctx, "com.example", id); err != nil {
		t.Fatal(err)
	}
	if _, err := c.CommitEdit(ctx, "com.example", id, CommitOptions{ChangesNotSentForReview: true, ChangesInReviewBehavior: ErrorIfInReview}); err != nil {
		t.Fatal(err)
	}
	if err := c.DeleteEdit(ctx, "com.example", id); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"POST /androidpublisher/v3/applications/com.example/edits",
		"POST /androidpublisher/v3/applications/com.example/edits/e1:validate",
		"POST /androidpublisher/v3/applications/com.example/edits/e1:commit?changesInReviewBehavior=ERROR_IF_IN_REVIEW&changesNotSentForReview=true",
		"DELETE /androidpublisher/v3/applications/com.example/edits/e1",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("requests:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestUploadSimple(t *testing.T) {
	payload := []byte("small image bytes")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/upload/androidpublisher/v3/x" || r.URL.Query().Get("uploadType") != "media" || r.URL.Query().Get("extra") != "1" {
			t.Errorf("unexpected request %s", r.URL)
		}
		if ct := r.Header.Get("Content-Type"); ct != "image/png" {
			t.Errorf("Content-Type = %q", ct)
		}
		body, _ := io.ReadAll(r.Body)
		if !bytes.Equal(body, payload) {
			t.Errorf("body = %q", body)
		}
		fmt.Fprint(w, `{"image":{"id":"1"}}`)
	}))
	defer srv.Close()

	raw, err := newTestClient(srv).Upload(context.Background(), "/androidpublisher/v3/x", map[string][]string{"extra": {"1"}}, "image/png", bytes.NewReader(payload), int64(len(payload)), nil)
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != `{"image":{"id":"1"}}` {
		t.Errorf("raw = %s", raw)
	}
}

// resumableServer implements Google's resumable upload protocol in memory.
type resumableServer struct {
	t  *testing.T
	mu sync.Mutex
	// received is what the "server" has stored.
	received []byte
	total    int
	// failChunk makes the chunk with this index (0-based) fail once: the
	// bytes are stored but the client sees a 503, as when a response is lost.
	failChunk int
	chunks    int
	queries   int
	started   bool
	startHdrs http.Header
}

func (s *resumableServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/resumable/upload/"):
		if r.URL.Query().Get("uploadType") != "resumable" {
			s.t.Errorf("uploadType = %q", r.URL.Query().Get("uploadType"))
		}
		s.started, s.startHdrs = true, r.Header.Clone()
		w.Header().Set("Location", "http://"+r.Host+"/session?upload_id=abc")
	case r.Method == http.MethodPut && r.URL.Path == "/session":
		cr := r.Header.Get("Content-Range")
		if strings.HasPrefix(cr, "bytes */") {
			s.queries++
			s.reply(w)
			return
		}
		var start, end, total int
		if _, err := fmt.Sscanf(cr, "bytes %d-%d/%d", &start, &end, &total); err != nil {
			s.t.Errorf("bad Content-Range %q", cr)
		}
		body, _ := io.ReadAll(r.Body)
		if start != len(s.received) || len(body) != end-start+1 || total != s.total {
			s.t.Errorf("chunk %q does not continue from %d (body %d bytes)", cr, len(s.received), len(body))
		}
		s.received = append(s.received, body...)
		idx := s.chunks
		s.chunks++
		if idx == s.failChunk {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		s.reply(w)
	default:
		s.t.Errorf("unexpected request %s %s", r.Method, r.URL)
	}
}

func (s *resumableServer) reply(w http.ResponseWriter) {
	if len(s.received) == s.total {
		fmt.Fprint(w, `{"versionCode":42}`)
		return
	}
	if len(s.received) > 0 {
		w.Header().Set("Range", fmt.Sprintf("bytes=0-%d", len(s.received)-1))
	}
	w.WriteHeader(http.StatusPermanentRedirect)
}

func TestUploadResumable(t *testing.T) {
	payload := make([]byte, SimpleUploadLimit+3*chunkMultiple+123)
	for i := range payload {
		payload[i] = byte(i % 251)
	}
	for _, failChunk := range []int{-1, 2} {
		t.Run(fmt.Sprintf("failChunk=%d", failChunk), func(t *testing.T) {
			rs := &resumableServer{t: t, total: len(payload), failChunk: failChunk}
			srv := httptest.NewServer(rs)
			defer srv.Close()
			c := newTestClient(srv)
			c.ChunkSize = 4 * chunkMultiple

			var last int64
			raw, err := c.Upload(context.Background(), "/androidpublisher/v3/x", nil, "", bytes.NewReader(payload), int64(len(payload)), func(sent, _ int64) { last = sent })
			if err != nil {
				t.Fatal(err)
			}
			if string(raw) != `{"versionCode":42}` {
				t.Errorf("raw = %s", raw)
			}
			if !bytes.Equal(rs.received, payload) {
				t.Errorf("server received %d bytes, want %d identical bytes", len(rs.received), len(payload))
			}
			if last != int64(len(payload)) {
				t.Errorf("final progress = %d", last)
			}
			if got := rs.startHdrs.Get("X-Upload-Content-Length"); got != fmt.Sprint(len(payload)) {
				t.Errorf("X-Upload-Content-Length = %q", got)
			}
			if got := rs.startHdrs.Get("X-Upload-Content-Type"); got != "application/octet-stream" {
				t.Errorf("X-Upload-Content-Type = %q", got)
			}
			if wantQueries := map[int]int{-1: 0, 2: 1}[failChunk]; rs.queries != wantQueries {
				t.Errorf("status queries = %d, want %d", rs.queries, wantQueries)
			}
		})
	}
}

func TestUploadResumableRejectsBadChunkSize(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	c := newTestClient(srv)
	c.ChunkSize = 1000
	payload := make([]byte, SimpleUploadLimit+1)
	if _, err := c.Upload(context.Background(), "/x", nil, "", bytes.NewReader(payload), int64(len(payload)), nil); err == nil {
		t.Fatal("expected an error for a chunk size that is not a multiple of 256 KiB")
	}
}

func TestUploadResumableSessionExpired(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			w.Header().Set("Location", "http://"+r.Host+"/session")
			return
		}
		w.WriteHeader(http.StatusGone)
	}))
	defer srv.Close()
	payload := make([]byte, SimpleUploadLimit+1)
	_, err := newTestClient(srv).Upload(context.Background(), "/x", nil, "", bytes.NewReader(payload), int64(len(payload)), nil)
	if err == nil || !strings.Contains(err.Error(), "expired") {
		t.Fatalf("err = %v, want session expired", err)
	}
}

// A server that keeps answering 308 without storing anything must not make
// the client resend the same chunk forever.
func TestUploadResumableStopsWhenNoProgress(t *testing.T) {
	puts := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			w.Header().Set("Location", "http://"+r.Host+"/session")
			return
		}
		io.Copy(io.Discard, r.Body)
		puts++
		w.WriteHeader(http.StatusPermanentRedirect) // no Range header: nothing stored
	}))
	defer srv.Close()
	payload := make([]byte, SimpleUploadLimit+1)
	_, err := newTestClient(srv).Upload(context.Background(), "/x", nil, "", bytes.NewReader(payload), int64(len(payload)), nil)
	if err == nil || !strings.Contains(err.Error(), "accepted no new data") {
		t.Fatalf("err = %v, want a no-progress error", err)
	}
	if puts > 4*maxRetries {
		t.Errorf("made %d PUT requests; the retry limit did not apply", puts)
	}
}
