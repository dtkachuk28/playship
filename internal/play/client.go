// Package play is a thin client for the Google Play Developer API
// (androidpublisher v3).
//
// It deliberately returns API responses as raw JSON so that callers can print
// exactly what Google returned. Paths and parameters follow the API's
// discovery document:
// https://androidpublisher.googleapis.com/$discovery/rest?version=v3
package play

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"math/rand/v2"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

const (
	// DefaultBaseURL is the API root from the discovery document.
	DefaultBaseURL = "https://androidpublisher.googleapis.com"
	// APIPrefix is the versioned service path.
	APIPrefix = "/androidpublisher/v3"

	// maxRetries follows Google's guidance: exponential backoff, stop at n=5.
	maxRetries = 5

	// requestTimeout bounds one ordinary API call, and uploadTimeout one
	// upload request (a whole small file, or one chunk of a large one), so
	// a stalled connection fails instead of hanging forever.
	requestTimeout = 2 * time.Minute
	uploadTimeout  = 10 * time.Minute

	// maxRetryAfter is the longest delay Google Play can ask for before a
	// retry. When it asks for more, the error is returned at once.
	maxRetryAfter = time.Minute
)

// Client talks to the Play Developer API.
type Client struct {
	// HTTP must attach credentials to outgoing requests.
	HTTP *http.Client
	// BaseURL is the API root, without a trailing slash.
	BaseURL string
	// UserAgent is sent with every request.
	UserAgent string
	// Debug, when set, receives one line per HTTP exchange. Credentials are
	// never written to it.
	Debug io.Writer
	// ChunkSize is the resumable upload chunk size. It must be a multiple of
	// 256 KiB. Zero means DefaultChunkSize.
	ChunkSize int64
	// Policy limits what may be sent. The zero value allows everything.
	Policy Policy

	// sleep waits between retries; tests replace it.
	sleep func(context.Context, time.Duration) error
}

// New returns a client. httpClient must authenticate requests.
func New(httpClient *http.Client, baseURL, userAgent string) *Client {
	if baseURL == "" {
		baseURL = DefaultBaseURL
	}
	// Resumable uploads answer 308 "Resume Incomplete", which is not a
	// redirect; never let net/http treat any response as one.
	hc := *httpClient
	hc.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &Client{
		HTTP:      &hc,
		BaseURL:   strings.TrimRight(baseURL, "/"),
		UserAgent: userAgent,
		sleep:     sleepContext,
	}
}

func sleepContext(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// backoff returns the wait before retry n (0-based): 2^n seconds plus up to
// one second of jitter, as recommended by Google's upload guide.
func backoff(n int) time.Duration {
	return time.Duration(1<<n)*time.Second + time.Duration(rand.Int64N(int64(time.Second)))
}

// retryDelay returns the wait before retry n of a refused request: the
// usual backoff, or the server's Retry-After if that is longer. ok is false
// if the server asks for more than maxRetryAfter.
func retryDelay(n int, after time.Duration) (delay time.Duration, ok bool) {
	return max(backoff(n), after), after <= maxRetryAfter
}

func retryableStatus(code int) bool {
	switch code {
	case http.StatusTooManyRequests, http.StatusInternalServerError, http.StatusBadGateway,
		http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return true
	}
	return false
}

// AppPath builds /androidpublisher/v3/applications/{package}/seg/seg...
func AppPath(pkg string, segs ...string) string {
	var b strings.Builder
	b.WriteString(APIPrefix + "/applications/" + url.PathEscape(pkg))
	for _, s := range segs {
		b.WriteString("/" + url.PathEscape(s))
	}
	return b.String()
}

// CheckAppAccess confirms the credentials can read the app, without opening
// an edit and without spending the small quota for listing releases. It
// lists device tier configs, a read that counts against the general
// publishing quota.
func (c *Client) CheckAppAccess(ctx context.Context, pkg string) error {
	raw, err := c.Do(ctx, http.MethodGet, AppPath(pkg, "deviceTierConfigs"), url.Values{"pageSize": {"1"}}, nil)
	if err != nil {
		return err
	}
	// A successful empty list can have no body. Interpret it like the
	// empty object used for a list with no device tier configurations.
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil
	}
	return validateAccessResponse(raw)
}

// CheckVitalsAccess reads metric set metadata without querying any rows.
func (c *Client) CheckVitalsAccess(ctx context.Context, pkg string) error {
	raw, err := c.Do(ctx, http.MethodGet, ReportingAppPath(pkg, CrashRate.Resource), nil, nil)
	if err != nil {
		return err
	}
	return validateAccessResponse(raw)
}

func validateAccessResponse(raw json.RawMessage) error {
	// An empty object is normal. A proxy's HTML login page or an error
	// envelope with a 200 status is not evidence of access.
	var obj map[string]json.RawMessage
	if json.Unmarshal(raw, &obj) != nil || obj == nil || obj["error"] != nil {
		return errors.New("unexpected response to access check: expected a Google Play JSON object")
	}
	return nil
}

// EditPath builds a path below an edit.
func EditPath(pkg, editID string, segs ...string) string {
	return AppPath(pkg, append([]string{"edits", editID}, segs...)...)
}

// Do performs a JSON request and returns the response body.
//
// body may be nil, a []byte or json.RawMessage (sent as-is), or any value
// that marshals to JSON. Idempotent requests (GET, PUT, DELETE, and the
// POSTs that only read prices or offers) are retried on 429 and 5xx
// responses, and all of them but DELETE also when the connection drops.
// Metric queries are not: `releases watch` schedules its own.
func (c *Client) Do(ctx context.Context, method, path string, query url.Values, body any) (json.RawMessage, error) {
	return c.do(ctx, method, path, query, body, nil, maxRetries)
}

// ListReleases checks review state once. The listing quota is small and
// shared across tracks, so only the caller schedules another check.
func (c *Client) ListReleases(ctx context.Context, pkg, track string) (json.RawMessage, error) {
	return c.do(ctx, http.MethodGet, AppPath(pkg, "tracks", track, "releases"), nil, nil, nil, 0)
}

type download struct {
	dst io.Writer
	n   int64
}

// Download streams a complete media response to dst. Only failures before
// the response starts are retried. Discard the file on any error.
func (c *Client) Download(ctx context.Context, path string, dst io.Writer) (int64, error) {
	d := &download{dst: dst}
	_, err := c.do(ctx, http.MethodGet, path, url.Values{"alt": {"media"}}, nil, d, maxRetries)
	return d.n, err
}

func (c *Client) do(ctx context.Context, method, path string, query url.Values, body any, media *download, retries int) (json.RawMessage, error) {
	if err := c.Policy.Check(method, path); err != nil {
		return nil, err
	}
	var payload []byte
	switch v := body.(type) {
	case nil:
	case []byte:
		payload = v
	case json.RawMessage:
		payload = v
	default:
		var err error
		if payload, err = json.Marshal(v); err != nil {
			return nil, fmt.Errorf("encode request body: %w", err)
		}
	}
	target := c.BaseURL + path
	if len(query) > 0 {
		target += "?" + query.Encode()
	}
	// Not DELETE: if the lost request did its work, a second one would
	// report "not found" for something that was just deleted.
	resend := method == http.MethodGet || method == http.MethodPut || catalogReadPost(method, path)
	idempotent := resend || method == http.MethodDelete

	for attempt := 0; ; attempt++ {
		var reader io.Reader
		if payload != nil {
			reader = bytes.NewReader(payload)
		}
		req, err := http.NewRequestWithContext(ctx, method, target, reader)
		if err != nil {
			return nil, err
		}
		if payload != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		resp, respBody, readErr := c.send(req, media)
		if resend && attempt < retries && connectionDropped(readErr) && (resp == nil || resp.StatusCode < 300) {
			if err := c.sleep(ctx, backoff(attempt)); err != nil {
				return nil, err
			}
			continue
		}
		if resp == nil {
			return nil, readErr
		}
		status := resp.StatusCode
		if status >= 200 && status < 300 {
			return respBody, readErr
		}
		after := retryAfter(resp.Header.Get("Retry-After"), time.Now())
		if readErr == nil && idempotent && retryableStatus(status) && attempt < retries {
			if delay, ok := retryDelay(attempt, after); ok {
				if err := c.sleep(ctx, delay); err != nil {
					return nil, err
				}
				continue
			}
		}
		apiErr := newAPIError(method, path, status, respBody)
		apiErr.RetryAfter = after
		if readErr != nil {
			return nil, fmt.Errorf("%w: %w", apiErr, readErr)
		}
		return nil, apiErr
	}
}

// Retry-After can be a delay in seconds or an HTTP date. Saturate large
// delays so a conversion overflow can never cause an immediate retry.
func retryAfter(header string, now time.Time) time.Duration {
	value := strings.TrimSpace(header)
	if value == "" {
		return 0
	}
	if when, err := http.ParseTime(value); err == nil {
		return max(0, when.Sub(now))
	}
	if strings.Trim(value, "0123456789") != "" {
		return 0
	}
	seconds, err := strconv.ParseUint(value, 10, 64)
	if err != nil || seconds > uint64(math.MaxInt64/time.Second) {
		return math.MaxInt64
	}
	return time.Duration(seconds) * time.Second
}

// send buffers JSON and error responses, and streams successful downloads.
// The response body is closed before return. On a truncated response
// keep the status and headers (including Retry-After), never partial JSON.
func (c *Client) send(req *http.Request, media *download) (*http.Response, []byte, error) {
	if c.UserAgent != "" {
		req.Header.Set("User-Agent", c.UserAgent)
	}
	req.Header.Set("Accept", "application/json")
	if media != nil {
		req.Header.Set("Accept", "*/*")
	}
	timeout := requestTimeout
	if req.Body != nil && req.Body != http.NoBody && req.Header.Get("Content-Type") != "application/json" {
		timeout = uploadTimeout // a simple media upload
	}
	if req.URL.Query().Get("alt") == "media" {
		timeout = uploadTimeout // a file download, such as an APK or a report
	}
	ctx, cancel := context.WithTimeout(req.Context(), timeout)
	defer cancel()
	resp, err := c.roundTrip(req.WithContext(ctx))
	if err != nil {
		return nil, nil, fmt.Errorf("%s %s: %w", req.Method, RedactPath(req.URL.Path), err)
	}
	defer resp.Body.Close()
	if media != nil && resp.StatusCode >= 200 && resp.StatusCode < 300 {
		// A full download never asks for a range. A partial response
		// must not replace a previously complete file.
		if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Range") != "" {
			return nil, nil, fmt.Errorf("expected a complete download, got HTTP %d", resp.StatusCode)
		}
		media.n, err = io.Copy(media.dst, resp.Body)
		c.debugf("%s %s -> %d (%d bytes)", req.Method, RedactPath(req.URL.Path), resp.StatusCode, media.n)
		if err != nil {
			return nil, nil, fmt.Errorf("download: %w", err)
		}
		return resp, nil, ctx.Err()
	}
	var src io.Reader = resp.Body
	if media != nil {
		// Keep a failed download's diagnostic bounded too.
		src = io.LimitReader(src, 1<<20)
	}
	body, err := io.ReadAll(src)
	c.debugf("%s %s -> %d (%d bytes)", req.Method, RedactPath(req.URL.Path), resp.StatusCode, len(body))
	if err != nil {
		return resp, nil, fmt.Errorf("read response: %w", newExchangeError(ctx, err))
	}
	return resp, body, nil
}

// exchangeError is a request that got a connection but no complete answer.
// The server may have acted on it.
type exchangeError struct {
	err error
	// dropped is false if the request was cancelled or timed out.
	dropped bool
}

func (e *exchangeError) Error() string { return e.err.Error() }
func (e *exchangeError) Unwrap() error { return e.err }

func newExchangeError(ctx context.Context, err error) *exchangeError {
	var ne net.Error
	timeout := errors.As(err, &ne) && ne.Timeout()
	return &exchangeError{err: err, dropped: ctx.Err() == nil && !timeout}
}

// connectionDropped reports whether err is a connection lost while a
// request was under way. An unreachable host, a refused certificate and a
// failed token request are not: they fail before the request is sent, and
// trying again rarely helps.
func connectionDropped(err error) bool {
	var ee *exchangeError
	return errors.As(err, &ee) && ee.dropped
}

// roundTrip sends one request. The error of a request that may have
// reached the server is an *exchangeError.
func (c *Client) roundTrip(req *http.Request) (*http.Response, error) {
	ctx := req.Context()
	var connected atomic.Bool
	trace := &httptrace.ClientTrace{GotConn: func(httptrace.GotConnInfo) { connected.Store(true) }}
	resp, err := c.HTTP.Do(req.WithContext(httptrace.WithClientTrace(ctx, trace)))
	if err == nil {
		return resp, nil
	}
	err = unwrapURLError(err)
	c.debugf("%s %s -> error: %v", req.Method, RedactPath(req.URL.Path), err)
	if connected.Load() {
		return nil, newExchangeError(ctx, err)
	}
	return nil, err
}

func (c *Client) debugf(format string, args ...any) {
	if c.Debug != nil {
		fmt.Fprintf(c.Debug, "[debug] "+format+"\n", args...)
	}
}

// tokenSegment matches a purchase token in a request path, as in
// .../purchases/subscriptionsv2/tokens/{token}:revoke.
var tokenSegment = regexp.MustCompile(`/tokens/[^/:?]+`)

// RedactPath hides the purchase tokens in an API path. A purchase token
// identifies a customer's purchase, so it is kept out of debug output and
// error messages, which end up in terminals, CI logs and agent transcripts.
func RedactPath(path string) string {
	return tokenSegment.ReplaceAllString(path, "/tokens/REDACTED")
}

// unwrapURLError drops the *url.Error wrapper, which repeats the full URL
// (and for upload sessions, the session identifier).
func unwrapURLError(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return ue.Err
	}
	return err
}

// APIError is a non-2xx response from the API.
type APIError struct {
	Method     string
	Path       string
	StatusCode int
	// Status is Google's canonical status, e.g. PERMISSION_DENIED.
	Status string
	// Message is Google's error message.
	Message string
	// RetryAfter is the server's requested delay, if supplied.
	RetryAfter time.Duration
	// Body is the raw response body.
	Body []byte
}

func newAPIError(method, path string, status int, body []byte) *APIError {
	e := &APIError{Method: method, Path: path, StatusCode: status, Body: body}
	var envelope struct {
		Error struct {
			Message string `json:"message"`
			Status  string `json:"status"`
		} `json:"error"`
	}
	if json.Unmarshal(body, &envelope) == nil {
		e.Message, e.Status = envelope.Error.Message, envelope.Error.Status
	}
	if e.Message == "" {
		e.Message = strings.TrimSpace(string(body))
	}
	if e.Message == "" {
		e.Message = http.StatusText(status)
	}
	return e
}

func (e *APIError) Error() string {
	if e.Status != "" {
		return fmt.Sprintf("Google Play API error %d %s: %s", e.StatusCode, e.Status, e.Message)
	}
	return fmt.Sprintf("Google Play API error %d: %s", e.StatusCode, e.Message)
}

// PermissionDenied reports whether the request failed because of who is
// calling, as opposed to what was asked for.
//
// A 403 alone does not say that: Google Play also answers 403 with status
// PERMISSION_DENIED for rejected content, for example "Version code 19 has
// already been used." Only the message tells the two apart.
func (e *APIError) PermissionDenied() bool {
	switch e.StatusCode {
	case http.StatusUnauthorized:
		return true
	case http.StatusForbidden:
		// A recognised message says for itself whether it is about access.
		// Several that are not mention permissions: "You must let us know
		// whether your app uses any Foreground Service permissions."
		if known, ok := e.Known(); ok {
			return known.Access
		}
		msg := strings.ToLower(e.Message)
		return strings.Contains(msg, "permission") || strings.Contains(msg, "not authorized") ||
			strings.Contains(msg, "has not been used in project") || strings.Contains(msg, "is disabled")
	}
	return false
}

// QuotaExceeded reports whether the request was refused because of a rate
// or quota limit. Google Play reports its own limits, such as the one on
// listing releases, as 403 PERMISSION_DENIED with a message naming the
// quota, as well as with the usual 429.
func (e *APIError) QuotaExceeded() bool {
	if e.StatusCode == http.StatusTooManyRequests {
		return true
	}
	return e.StatusCode == http.StatusForbidden && strings.Contains(strings.ToLower(e.Message), "quota")
}

// Hint suggests a likely cause for common failures, or returns "".
//
// A message Google Play is known to send is explained from the catalog in
// known_errors.go. Only when the message is not recognised does the status
// code decide, because Google uses the same status for unrelated refusals.
func (e *APIError) Hint() string {
	if known, ok := e.Known(); ok {
		return known.Hint()
	}
	switch {
	case e.QuotaExceeded():
		return "Google Play limits how often this can be called. Wait a few minutes and try again."
	case e.StatusCode >= 500:
		return "Google Play returned a server error. It may be temporary, but Google Play also answers this way for some changes it does not allow, such as halting a release when no earlier release can take over."
	}
	switch e.StatusCode {
	case http.StatusUnauthorized:
		return "The credentials were rejected. Run `playship auth status --validate` to check them."
	case http.StatusForbidden:
		if !e.PermissionDenied() {
			return ""
		}
		return "The account lacks the permission this action needs. In Play Console open Users and permissions, find the service account's email, and check that it has access to this app and the permission for this kind of change (releases, store presence and reviews are granted separately). If the account was never invited, invite it there, and confirm the Google Play Android Developer API is enabled in its Google Cloud project."
	case http.StatusNotFound:
		if strings.Contains(e.Path, "/edits/") {
			return "Check the track, language or ID in the command. If those are right, the edit may have expired or been invalidated: creating another edit, committing one, or changing the app in Play Console discards open edits."
		}
		return "Check the package name. The app must already exist in Play Console, and its first build must be uploaded there before the API can manage it."
	}
	return ""
}
