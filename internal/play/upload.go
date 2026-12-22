package play

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	// SimpleUploadLimit is the largest payload sent with a single
	// uploadType=media request. Google recommends simple uploads for files
	// of 5 MB or less; anything larger uses the resumable protocol.
	SimpleUploadLimit = 5 << 20
	// DefaultChunkSize is the resumable upload chunk size. Chunks must be a
	// multiple of 256 KiB.
	DefaultChunkSize = 8 << 20

	chunkMultiple = 256 << 10
)

// ProgressFunc is called as upload bytes are acknowledged by the server.
type ProgressFunc func(sent, total int64)

// Upload sends a media payload to an upload-enabled method.
//
// path is the method's regular path (for example the result of EditPath with
// "bundles"); Upload adds the /upload or /resumable/upload prefix itself.
// See https://developers.google.com/android-publisher/upload.
func (c *Client) Upload(ctx context.Context, path string, query url.Values, contentType string, r io.ReaderAt, size int64, progress ProgressFunc) (json.RawMessage, error) {
	if err := c.Policy.Check(http.MethodPost, path); err != nil {
		return nil, err
	}
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	if progress == nil {
		progress = func(int64, int64) {}
	}
	if size <= SimpleUploadLimit {
		return c.uploadSimple(ctx, path, query, contentType, r, size, progress)
	}
	return c.uploadResumable(ctx, path, query, contentType, r, size, progress)
}

func withUploadType(query url.Values, uploadType string) url.Values {
	q := url.Values{}
	for k, v := range query {
		q[k] = v
	}
	q.Set("uploadType", uploadType)
	return q
}

func (c *Client) uploadSimple(ctx context.Context, path string, query url.Values, contentType string, r io.ReaderAt, size int64, progress ProgressFunc) (json.RawMessage, error) {
	target := c.BaseURL + "/upload" + path + "?" + withUploadType(query, "media").Encode()
	for attempt := 0; ; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, io.NewSectionReader(r, 0, size))
		if err != nil {
			return nil, err
		}
		req.ContentLength = size
		req.Header.Set("Content-Type", contentType)
		resp, body, err := c.send(req, nil)
		if err != nil {
			return nil, err
		}
		status := resp.StatusCode
		if status >= 200 && status < 300 {
			progress(size, size)
			return body, nil
		}
		// A dropped connection is not retried here, unlike a refusal: the
		// file may have been stored, and a second copy of an image would
		// be added next to the first.
		after := retryAfter(resp.Header.Get("Retry-After"), time.Now())
		if retryableStatus(status) && attempt < maxRetries {
			if delay, ok := retryDelay(attempt, after); ok {
				if err := c.sleep(ctx, delay); err != nil {
					return nil, err
				}
				continue
			}
		}
		apiErr := newAPIError(http.MethodPost, path, status, body)
		apiErr.RetryAfter = after
		return nil, apiErr
	}
}

func (c *Client) uploadResumable(ctx context.Context, path string, query url.Values, contentType string, r io.ReaderAt, size int64, progress ProgressFunc) (json.RawMessage, error) {
	chunk := c.ChunkSize
	if chunk <= 0 {
		chunk = DefaultChunkSize
	}
	if chunk%chunkMultiple != 0 {
		return nil, fmt.Errorf("upload chunk size %d is not a multiple of %d", chunk, chunkMultiple)
	}

	session, err := c.startSession(ctx, path, query, contentType, size)
	if err != nil {
		return nil, err
	}

	var offset int64
	failures := 0
	for {
		n := min(chunk, size-offset)
		req, err := http.NewRequestWithContext(ctx, http.MethodPut, session, io.NewSectionReader(r, offset, n))
		if err != nil {
			return nil, err
		}
		req.ContentLength = n
		req.Header.Set("Content-Type", contentType)
		req.Header.Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", offset, offset+n-1, size))

		status, header, body, err := c.sendUpload(req)
		switch {
		case err == nil && (status == http.StatusOK || status == http.StatusCreated):
			progress(size, size)
			return body, nil
		case err == nil && status == http.StatusPermanentRedirect:
			// 308 Resume Incomplete: the Range header says what was stored.
			if next := nextOffset(header); next > offset {
				offset, failures = next, 0
				progress(offset, size)
				continue
			}
			// Nothing new was stored. Count it as a failed attempt so a
			// stalled session ends instead of resending forever.
			err = errors.New("the server accepted no new data")
		case err == nil && (status == http.StatusNotFound || status == http.StatusGone):
			return nil, errors.New("upload session expired or was cancelled; run the command again to restart the upload")
		case err == nil && !retryableStatus(status):
			return nil, newAPIError(http.MethodPut, path, status, body)
		}

		// Network error or retryable status: back off, then ask the server
		// how much it has before sending more.
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if failures >= maxRetries {
			if err != nil {
				return nil, fmt.Errorf("upload interrupted after %d retries: %w", failures, err)
			}
			return nil, newAPIError(http.MethodPut, path, status, body)
		}
		if err := c.sleep(ctx, backoff(failures)); err != nil {
			return nil, err
		}
		failures++
		done, resumeAt, result, qerr := c.querySession(ctx, session, path, size)
		if qerr != nil {
			var apiErr *APIError
			if errors.As(qerr, &apiErr) && !retryableStatus(apiErr.StatusCode) {
				return nil, qerr
			}
			continue // retry the same chunk; the next failure counts again
		}
		if done {
			progress(size, size)
			return result, nil
		}
		offset = resumeAt
		progress(offset, size)
	}
}

// startSession opens a resumable upload session and returns its URI.
func (c *Client) startSession(ctx context.Context, path string, query url.Values, contentType string, size int64) (string, error) {
	target := c.BaseURL + "/resumable/upload" + path + "?" + withUploadType(query, "resumable").Encode()
	for attempt := 0; ; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, http.NoBody)
		if err != nil {
			return "", err
		}
		req.Header.Set("X-Upload-Content-Type", contentType)
		req.Header.Set("X-Upload-Content-Length", strconv.FormatInt(size, 10))
		status, header, body, err := c.sendUpload(req)
		// Asking again is safe: a session that is never used stores nothing.
		if connectionDropped(err) && attempt < maxRetries {
			if err := c.sleep(ctx, backoff(attempt)); err != nil {
				return "", err
			}
			continue
		}
		if err != nil {
			return "", err
		}
		if status == http.StatusOK {
			loc := header.Get("Location")
			if loc == "" {
				return "", errors.New("upload session response has no Location header")
			}
			return loc, nil
		}
		after := retryAfter(header.Get("Retry-After"), time.Now())
		if retryableStatus(status) && attempt < maxRetries {
			if delay, ok := retryDelay(attempt, after); ok {
				if err := c.sleep(ctx, delay); err != nil {
					return "", err
				}
				continue
			}
		}
		apiErr := newAPIError(http.MethodPost, path, status, body)
		apiErr.RetryAfter = after
		return "", apiErr
	}
}

// querySession asks how many bytes the server has stored for a session.
func (c *Client) querySession(ctx context.Context, session, path string, size int64) (done bool, offset int64, result json.RawMessage, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, session, http.NoBody)
	if err != nil {
		return false, 0, nil, err
	}
	req.Header.Set("Content-Range", fmt.Sprintf("bytes */%d", size))
	status, header, body, err := c.sendUpload(req)
	if err != nil {
		return false, 0, nil, err
	}
	switch status {
	case http.StatusOK, http.StatusCreated:
		return true, size, body, nil
	case http.StatusPermanentRedirect:
		return false, nextOffset(header), nil, nil
	case http.StatusNotFound, http.StatusGone:
		return false, 0, nil, &APIError{Method: http.MethodPut, Path: path, StatusCode: status,
			Message: "upload session expired or was cancelled; run the command again to restart the upload"}
	}
	return false, 0, nil, newAPIError(http.MethodPut, path, status, body)
}

func (c *Client) sendUpload(req *http.Request) (int, http.Header, []byte, error) {
	if c.UserAgent != "" {
		req.Header.Set("User-Agent", c.UserAgent)
	}
	ctx, cancel := context.WithTimeout(req.Context(), uploadTimeout)
	defer cancel()
	resp, err := c.roundTrip(req.WithContext(ctx))
	if err != nil {
		return 0, nil, nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	c.debugf("%s %s [%s] -> %d", req.Method, RedactPath(req.URL.Path), req.Header.Get("Content-Range"), resp.StatusCode)
	if err != nil {
		return 0, nil, nil, err
	}
	return resp.StatusCode, resp.Header, body, nil
}

// nextOffset reads a "Range: bytes=0-N" header and returns N+1. A missing
// header means the server has stored nothing yet.
func nextOffset(h http.Header) int64 {
	rng := h.Get("Range")
	_, last, ok := strings.Cut(rng, "-")
	if !ok {
		return 0
	}
	n, err := strconv.ParseInt(strings.TrimSpace(last), 10, 64)
	if err != nil {
		return 0
	}
	return n + 1
}
