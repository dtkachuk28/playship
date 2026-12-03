package play

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

// maxImageBytes bounds an image download. edits.images.upload accepts at
// most 15 MB, so nothing the API lists can be larger.
const maxImageBytes = 16 << 20

// OriginalImageURL turns the url of an Image resource into one that serves
// the image as it was uploaded.
//
// The API documents url only as "a URL that will serve a preview of the
// image", and the bare URL does return a scaled-down preview. The image is
// served by Google's image service, where the "=s0" option asks for the
// original size; with it the bytes match the Image's sha256.
func OriginalImageURL(imageURL string) string {
	if i := strings.LastIndex(imageURL, "="); i > strings.LastIndex(imageURL, "/") {
		imageURL = imageURL[:i] // drop any size option already present
	}
	return imageURL + "=s0"
}

// DownloadImage fetches a store image and checks it against the sha256 the
// API reported for it, so a preview or a corrupted download is never
// mistaken for the original.
//
// httpClient must not attach API credentials: the image host is not the
// API.
func DownloadImage(ctx context.Context, httpClient *http.Client, imageURL, wantSHA256 string) ([]byte, error) {
	u, err := url.Parse(imageURL)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return nil, fmt.Errorf("refusing to download image from %q", imageURL)
	}
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, OriginalImageURL(imageURL), nil)
	if err != nil {
		return nil, err
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("download image: %w", unwrapURLError(err))
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("download image: unexpected status %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxImageBytes+1))
	if err != nil {
		return nil, fmt.Errorf("download image: %w", err)
	}
	if len(data) > maxImageBytes {
		return nil, fmt.Errorf("download image: larger than %d bytes", maxImageBytes)
	}
	if wantSHA256 != "" {
		sum := sha256.Sum256(data)
		if got := hex.EncodeToString(sum[:]); !strings.EqualFold(got, wantSHA256) {
			return nil, fmt.Errorf("downloaded image does not match the original: sha256 %s, expected %s", got, wantSHA256)
		}
	}
	return data, nil
}
