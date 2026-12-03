package play

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
)

// Edits are Google Play's transaction mechanism: insert an edit, change it,
// then commit. See https://developers.google.com/android-publisher/edits.

// InsertEdit opens a new edit and returns its ID.
//
// Opening an edit invalidates any edit the same account already has open.
func (c *Client) InsertEdit(ctx context.Context, pkg string) (string, json.RawMessage, error) {
	raw, err := c.Do(ctx, http.MethodPost, AppPath(pkg, "edits"), nil, nil)
	if err != nil {
		return "", nil, err
	}
	var edit struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(raw, &edit); err != nil || edit.ID == "" {
		return "", raw, errors.New("edits.insert response has no edit id")
	}
	return edit.ID, raw, nil
}

// GetEdit returns an edit.
func (c *Client) GetEdit(ctx context.Context, pkg, editID string) (json.RawMessage, error) {
	return c.Do(ctx, http.MethodGet, EditPath(pkg, editID), nil, nil)
}

// ValidateEdit checks that an edit could be committed, without committing.
func (c *Client) ValidateEdit(ctx context.Context, pkg, editID string) (json.RawMessage, error) {
	return c.Do(ctx, http.MethodPost, EditPath(pkg, editID)+":validate", nil, nil)
}

// DeleteEdit abandons an edit.
func (c *Client) DeleteEdit(ctx context.Context, pkg, editID string) error {
	_, err := c.Do(ctx, http.MethodDelete, EditPath(pkg, editID), nil, nil)
	return err
}

// Values for CommitOptions.ChangesInReviewBehavior.
const (
	CancelInReviewAndSubmit = "CANCEL_IN_REVIEW_AND_SUBMIT"
	ErrorIfInReview         = "ERROR_IF_IN_REVIEW"
)

// CommitOptions are the optional parameters of edits.commit.
type CommitOptions struct {
	// ChangesNotSentForReview keeps the changes out of review until they are
	// sent from Play Console.
	ChangesNotSentForReview bool
	// ChangesInReviewBehavior is "", CancelInReviewAndSubmit or
	// ErrorIfInReview. Empty lets the API apply its default.
	ChangesInReviewBehavior string
}

// CommitEdit publishes an edit's changes.
func (c *Client) CommitEdit(ctx context.Context, pkg, editID string, opts CommitOptions) (json.RawMessage, error) {
	q := url.Values{}
	if opts.ChangesNotSentForReview {
		q.Set("changesNotSentForReview", "true")
	}
	if opts.ChangesInReviewBehavior != "" {
		q.Set("changesInReviewBehavior", opts.ChangesInReviewBehavior)
	}
	return c.Do(ctx, http.MethodPost, EditPath(pkg, editID)+":commit", q, nil)
}
