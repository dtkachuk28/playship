package cli

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"golang.org/x/oauth2"

	"github.com/dtkachuk28/playship/internal/keychain"
)

// Keep the fake server and its response delay on the same virtual clock
// as the wait. A real socket would prevent synctest from advancing time.
type waitTransport struct {
	server *fakePlay
	delay  time.Duration
}

func (tr waitTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	r := req.Clone(req.Context())
	if r.Body == nil {
		r.Body = http.NoBody
	}
	defer r.Body.Close()
	rec := httptest.NewRecorder()
	tr.server.ServeHTTP(rec, r)
	if tr.delay > 0 {
		select {
		case <-r.Context().Done():
			return nil, r.Context().Err()
		case <-time.After(tr.delay):
		}
	}
	return rec.Result(), nil
}

func runTimedWait(ctx context.Context, tr waitTransport, args ...string) result {
	var out, errOut bytes.Buffer
	ctx = context.WithValue(ctx, oauth2.HTTPClient, &http.Client{Transport: tr})
	streams := Streams{Out: &out, Err: &errOut, Keychain: keychain.NewMemory()}
	code := Run(ctx, "test", streams, append([]string{"releases", "wait"}, args...))
	return result{code, out.String(), errOut.String()}
}

func TestReleasesWaitTimesOut(t *testing.T) {
	pending := summaries(summary("2.1", "IN_REVIEW", 42))
	published := summaries(summary("2.1", "PUBLISHED", 42))
	for _, tc := range []struct {
		name    string
		timeout time.Duration
		delay   time.Duration
		status  int
		body    string
		calls   int
	}{
		{"on a poll boundary", 3 * time.Minute, 0, 200, pending, 3},
		{"between polls", 90 * time.Second, 0, 200, pending, 2},
		{"time in each request counts", 150 * time.Second, 20 * time.Second, 200, pending, 2},
		{"late success", time.Second, 2 * time.Second, 200, published, 1},
		{"success at expiry", time.Second, time.Second, 200, published, 1},
		{"success just before expiry", time.Second, time.Second - time.Nanosecond, 200, published, 1},
		{"during HTTP retry", 100 * time.Millisecond, 0, 503, `{}`, 1},
		{"during quota backoff", 90 * time.Second, 0, 403, `{"error":{"message":"Listing releases quota exceeded."}}`, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, srv := newFakePlay(t)
			f.on(releasesRoute, tc.status, tc.body)
			setTestEnv(t, srv, testPkg)
			synctest.Test(t, func(t *testing.T) {
				start := time.Now()
				got := runTimedWait(t.Context(), waitTransport{f, tc.delay}, "--version-code", "42", "--interval", "1m", "--timeout", tc.timeout.String())
				if tc.body == published && tc.delay < tc.timeout {
					if got.code != ExitOK || got.stdout != summary("2.1", "PUBLISHED", 42)+"\n" || time.Since(start) != tc.delay {
						t.Errorf("expected immediate confirmed result, got %+v", got)
					}
					return
				}
				if elapsed := time.Since(start); elapsed != tc.timeout {
					t.Errorf("elapsed = %s, want %s", elapsed, tc.timeout)
				}
				if got.code != ExitTimeout || got.stdout != "" || !strings.Contains(got.stderr, "timed out after "+tc.timeout.String()+" waiting for version code 42") {
					t.Errorf("expected timeout for version 42, got %+v", got)
				}
			})
			var calls []string
			for range tc.calls {
				calls = append(calls, releasesRoute)
			}
			f.assertCalls(calls...)
		})
	}
}

func TestReleasesWaitDeadlineIncludesTokenRequest(t *testing.T) {
	f, srv := newFakePlay(t)
	key := writeServiceAccountKey(t, srv)
	setTestEnv(t, srv, testPkg)
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		got := runTimedWait(t.Context(), waitTransport{f, time.Minute}, "--service-account", key, "--timeout", "10s")
		if got.code != ExitTimeout || time.Since(start) != 10*time.Second || got.stdout != "" {
			t.Errorf("expected token request to time out at 10s, got exit %d at %v", got.code, time.Since(start))
		}
	})
	f.assertCalls("POST /token")
}

func TestReleasesWaitRespectsCallerCancellation(t *testing.T) {
	f, srv := newFakePlay(t)
	f.on(releasesRoute, 200, summaries(summary("2.1", "IN_REVIEW", 42)))
	setTestEnv(t, srv, testPkg)
	for _, timeout := range []string{"0", "30s", "1h"} {
		synctest.Test(t, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			time.AfterFunc(time.Second, cancel)
			start := time.Now()
			got := runTimedWait(ctx, waitTransport{f, 0}, "--timeout", timeout)
			if got.code != ExitError || time.Since(start) != time.Second || !strings.Contains(got.stderr, "context canceled") {
				t.Errorf("--timeout %s: expected cancellation after 1s, got %+v", timeout, got)
			}
		})
	}
	f.assertCalls(releasesRoute, releasesRoute, releasesRoute)
}
