package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"

	"github.com/dtkachuk28/playship/internal/play"
)

// decodeList distinguishes an empty list (often just {}) from an error
// returned with HTTP 200. A malformed page must not silently end a query
// or cause a metadata pull to remove local images.
func decodeList[T any](raw json.RawMessage, field string) ([]T, map[string]json.RawMessage, error) {
	var page map[string]json.RawMessage
	if err := json.Unmarshal(raw, &page); err != nil {
		return nil, nil, fmt.Errorf("decode %s: %w", field, err)
	}
	if page == nil || page["error"] != nil {
		return nil, nil, fmt.Errorf("cannot read %s from an invalid API response", field)
	}
	var entries []T
	if data, ok := page[field]; ok {
		if err := json.Unmarshal(data, &entries); err != nil || entries == nil {
			return nil, nil, fmt.Errorf("expected an array for %s in the API response", field)
		}
	}
	return entries, page, nil
}

// Reviews and voided purchases use tokenPagination.nextPageToken and the
// token query parameter. Other lists use a top-level nextPageToken.
func nextPageToken(page map[string]json.RawMessage, tokenParam string) (string, error) {
	if tokenParam == "token" {
		data, ok := page["tokenPagination"]
		if !ok {
			return "", nil
		}
		var nested map[string]json.RawMessage
		if err := json.Unmarshal(data, &nested); err != nil || nested == nil {
			return "", fmt.Errorf("invalid tokenPagination in API response")
		}
		page = nested
	}
	data, ok := page["nextPageToken"]
	if !ok {
		return "", nil
	}
	var next *string
	if err := json.Unmarshal(data, &next); err != nil || next == nil {
		return "", fmt.Errorf("invalid nextPageToken in API response")
	}
	return *next, nil
}

// emptyPage stands in for a first page that came with no body. Google Play
// answers some lists that have nothing in them, such as the one-time
// products of an app that sells none, with 204 No Content. Only a first
// page can be that: a later page with no body is a broken continuation,
// and must not end the list as if it were complete.
func emptyPage(raw json.RawMessage, token string) json.RawMessage {
	if token == "" && len(bytes.TrimSpace(raw)) == 0 {
		return json.RawMessage(`{}`)
	}
	return raw
}

// collectPages keeps the original response for a single page. Only a
// rollout watch uses partial results on error, to act on a known breach.
func collectPages[T any](field, tokenParam, token string, fetch func(string) (json.RawMessage, error)) ([]T, json.RawMessage, error) {
	all := []T{}
	seen := map[string]bool{}
	for {
		if seen[token] {
			return all, nil, fmt.Errorf("API returned a repeated page token, stopping pagination")
		}
		seen[token] = true
		raw, err := fetch(token)
		if err != nil {
			return all, nil, err
		}
		raw = emptyPage(raw, token)
		entries, page, err := decodeList[T](raw, field)
		if err != nil {
			return all, nil, err
		}
		all = append(all, entries...)
		token, err = nextPageToken(page, tokenParam)
		if err != nil {
			return all, nil, err
		}
		if token == "" {
			if len(seen) == 1 {
				return all, raw, nil
			}
			return all, nil, nil
		}
	}
}

// getList leaves single-page requests untouched. When collecting all
// pages, preserve each item's JSON and never print a partial list.
func getList(ctx context.Context, c *play.Client, path string, query url.Values, items, tokenParam string, paginate bool) (json.RawMessage, error) {
	if !paginate {
		return c.Do(ctx, http.MethodGet, path, query, nil)
	}
	all, _, err := collectPages[json.RawMessage](items, tokenParam, query.Get(tokenParam), func(token string) (json.RawMessage, error) {
		if token != "" {
			query.Set(tokenParam, token)
		}
		return c.Do(ctx, http.MethodGet, path, query, nil)
	})
	if err != nil {
		return nil, err
	}
	return json.Marshal(map[string]any{items: all})
}
