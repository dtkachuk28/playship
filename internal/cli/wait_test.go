package cli

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/iotest"
	"testing/synctest"
	"time"

	"golang.org/x/oauth2"

	"github.com/dtkachuk28/playship/internal/keychain"
)

// Keep the fake server and its response delay on the same virtual clock
// as the wait. A real socket would prevent synctest from advancing time.
type waitTransport struct {
	server     *fakePlay
	delay      time.Duration
	retryAfter string
	truncate   bool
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
	resp := rec.Result()
	if tr.truncate {
		resp.Body.Close()
		resp.Body = io.NopCloser(iotest.ErrReader(io.ErrUnexpectedEOF))
	}
	if resp.StatusCode >= 400 && tr.retryAfter != "" {
		resp.Header.Set("Retry-After", tr.retryAfter)
	}
	return resp, nil
}

func runTimedWait(ctx context.Context, tr waitTransport, args ...string) result {
	return runTimedRelease(ctx, tr, "wait", args...)
}

func runTimedRelease(ctx context.Context, tr waitTransport, command string, args ...string) result {
	var out, errOut bytes.Buffer
	ctx = context.WithValue(ctx, oauth2.HTTPClient, &http.Client{Transport: tr})
	streams := Streams{Out: &out, Err: &errOut, Keychain: keychain.NewMemory()}
	code := Run(ctx, "test", streams, append([]string{"releases", command}, args...))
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
		{"during a transient failure", 10 * time.Second, 0, 503, `{}`, 1},
		{"during rate limiting", 90 * time.Second, 0, 429, `{}`, 1},
		{"during quota backoff", 90 * time.Second, 0, 403, `{"error":{"message":"Listing releases quota exceeded."}}`, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, srv := newFakePlay(t)
			f.on(releasesRoute, tc.status, tc.body)
			setTestEnv(t, srv, testPkg)
			synctest.Test(t, func(t *testing.T) {
				start := time.Now()
				got := runTimedWait(t.Context(), waitTransport{server: f, delay: tc.delay}, "--version-code", "42", "--interval", "1m", "--timeout", tc.timeout.String())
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
		got := runTimedWait(t.Context(), waitTransport{server: f, delay: time.Minute}, "--service-account", key, "--timeout", "10s")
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
			got := runTimedWait(ctx, waitTransport{server: f}, "--timeout", timeout)
			if got.code != ExitError || time.Since(start) != time.Second || !strings.Contains(got.stderr, "context canceled") {
				t.Errorf("--timeout %s: expected cancellation after 1s, got %+v", timeout, got)
			}
		})
	}
	f.assertCalls(releasesRoute, releasesRoute, releasesRoute)
}

func TestReleasesWaitSchedulesEachRequest(t *testing.T) {
	for _, tc := range []struct {
		name       string
		status     int
		retryAfter string
		wantPause  time.Duration
	}{
		{"quota backoff", 429, "", 2 * time.Minute},
		{"short server delay", 429, "60", 2 * time.Minute},
		{"server delay beyond local cap", 429, "1200", 20 * time.Minute},
		{"quota with HTTP date", 403, "date", 6 * time.Minute},
		{"temporary failure", 503, "", time.Minute},
		{"temporary failure with delay", 503, "100", 100 * time.Second},
		{"invalid delay", 429, "-1", 2 * time.Minute},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, srv := newFakePlay(t)
			f.then(releasesRoute, tc.status, `{"error":{"message":"Listing releases quota exceeded."}}`)
			f.then(releasesRoute, 200, summaries(summary("2.1", "IN_REVIEW", 42)))
			f.then(releasesRoute, 200, summaries(summary("2.1", "PUBLISHED", 42)))
			setTestEnv(t, srv, testPkg)
			synctest.Test(t, func(t *testing.T) {
				start := time.Now()
				header := tc.retryAfter
				if header == "date" {
					header = start.Add(tc.wantPause).UTC().Format(http.TimeFormat)
				}
				got := runTimedWait(t.Context(), waitTransport{server: f, retryAfter: header}, "--interval", "1m")
				// The successful second poll resets the interval.
				if elapsed := time.Since(start); elapsed != tc.wantPause+time.Minute || got.code != ExitOK {
					t.Errorf("elapsed = %v, want %v, got %+v", elapsed, tc.wantPause+time.Minute, got)
				}
			})
			f.assertCalls(releasesRoute, releasesRoute, releasesRoute)
		})
	}
}

func TestReleasesWaitTimesOutBeforeRetryAfter(t *testing.T) {
	f, srv := newFakePlay(t)
	f.then(releasesRoute, 429, `{}`)
	f.then(releasesRoute, 200, summaries(summary("2.1", "PUBLISHED", 42)))
	setTestEnv(t, srv, testPkg)
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		got := runTimedWait(t.Context(), waitTransport{server: f, retryAfter: "1200"}, "--interval", "1m", "--timeout", "5m")
		if got.code != ExitTimeout || time.Since(start) != 5*time.Minute || got.stdout != "" {
			t.Errorf("expected timeout after five minutes, got %+v after %v", got, time.Since(start))
		}
	})
	f.assertCalls(releasesRoute)
}

func TestReleasesWaitRetainsRetryAfterOnTruncatedError(t *testing.T) {
	f, srv := newFakePlay(t)
	f.on(releasesRoute, 429, `{}`)
	setTestEnv(t, srv, testPkg)
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		got := runTimedWait(t.Context(), waitTransport{server: f, retryAfter: "1200", truncate: true}, "--interval", "1m", "--timeout", "5m")
		if got.code != ExitTimeout || time.Since(start) != 5*time.Minute || !strings.Contains(got.stderr, "20m0s") {
			t.Errorf("expected timeout during quota pause, got %+v after %v", got, time.Since(start))
		}
	})
	f.assertCalls(releasesRoute)
}

func TestReleasesStatusRejectsTruncatedSuccess(t *testing.T) {
	f, srv := newFakePlay(t)
	f.on(releasesRoute, 200, summaries(summary("2.1", "PUBLISHED", 42)))
	setTestEnv(t, srv, testPkg)
	got := runTimedRelease(t.Context(), waitTransport{server: f, truncate: true}, "status")
	if got.code != ExitError || got.stdout != "" || !strings.Contains(got.stderr, "unexpected EOF") {
		t.Errorf("expected read failure, got %+v", got)
	}
	f.assertCalls(releasesRoute)
}

func TestReleasesStatusDoesNotRetryQuota(t *testing.T) {
	f, srv := newFakePlay(t)
	f.then(releasesRoute, 429, `{"error":{"message":"Too many requests"}}`)
	f.then(releasesRoute, 200, summaries(summary("2.1", "PUBLISHED", 42)))
	setTestEnv(t, srv, testPkg)
	got := runTimedRelease(t.Context(), waitTransport{server: f, retryAfter: "1200"}, "status")
	if got.code != ExitAPI || got.stdout != "" || !strings.Contains(got.stderr, "429") || !strings.Contains(got.stderr, "20m0s") {
		t.Errorf("expected quota error, got %+v", got)
	}
	f.assertCalls(releasesRoute)
}

func TestReleasesRejectMalformedResponses(t *testing.T) {
	for _, body := range []string{
		`{"error":{"message":"unavailable"}}`, `{"message":"unavailable"}`, `null`, `{"releases":null}`,
		summaries(`null`), summaries(`{}`), summaries(`{"releaseLifecycleState":42}`),
		summaries(`{"releaseLifecycleState":"RELEASE_LIFECYCLE_STATE_PUBLISHED","releaseName":{}}`),
		summaries(`{"releaseLifecycleState":"RELEASE_LIFECYCLE_STATE_PUBLISHED","track":"beta"}`),
		summaries(`{"releaseLifecycleState":"RELEASE_LIFECYCLE_STATE_PUBLISHED","activeArtifacts":[null]}`),
		summaries(`{"releaseLifecycleState":"RELEASE_LIFECYCLE_STATE_PUBLISHED","activeArtifacts":[{"versionCode":-1}]}`),
		summaries(`{"releaseLifecycleState":"RELEASE_LIFECYCLE_STATE_PUBLISHED","releaseName":"` + "\xff" + `"}`),
		summaries(`{"releaseLifecycleState":"RELEASE_LIFECYCLE_STATE_PUBLISHED","activeArtifacts":{}}`),
		summaries(summary("2.1", "PUBLISHED", 42), `{"releaseLifecycleState":"IN_REVIEW","activeArtifacts":[{}]}`),
	} {
		for _, cmd := range []string{"status", "wait"} {
			f, srv := newFakePlay(t)
			f.then(releasesRoute, 200, body)
			f.then(releasesRoute, 200, summaries(summary("2.1", "PUBLISHED", 42)))
			var got result
			if cmd == "wait" {
				got, _ = wait(t, srv)
			} else {
				got = run(t, srv, "releases", cmd)
			}
			if got.code != ExitError || got.stdout != "" || strings.Contains(got.stderr, "no releases") {
				t.Errorf("releases %s accepted %q: %+v", cmd, body, got)
			}
			f.assertCalls(releasesRoute)
		}
	}
}

func TestReleasesAllowNewStatesAndFields(t *testing.T) {
	const pending = `{"releaseLifecycleState":"SOMETHING_NEW","future":true}`
	const published = `{"releaseLifecycleState":"RELEASE_LIFECYCLE_STATE_PUBLISHED","future":9007199254740993}`
	const list = `{"future":true,"releases":[` + pending + `]}`
	f, srv := newFakePlay(t)
	f.then(releasesRoute, 200, list)
	f.then(releasesRoute, 200, list)
	f.then(releasesRoute, 200, summaries(published))
	if got := run(t, srv, "releases", "status"); got.code != ExitOK || got.stdout != list+"\n" {
		t.Errorf("status: %+v", got)
	}
	if got, sleeps := wait(t, srv); got.code != ExitOK || got.stdout != published+"\n" || len(sleeps) != 1 {
		t.Errorf("wait: %+v, sleeps %v", got, sleeps)
	}
	f.assertCalls(releasesRoute, releasesRoute, releasesRoute)
}
