package cli

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"unicode/utf8"

	"github.com/spf13/cobra"

	"github.com/dtkachuk28/playship/internal/metadata"
	"github.com/dtkachuk28/playship/internal/output"
	"github.com/dtkachuk28/playship/internal/play"
)

func newMetadataCmd(a *app) *cobra.Command {
	cmd := group("metadata", "Sync store listings with files in your repository",
		`Keep the store listing in version control as plain files, one directory
per language:

  <dir>/en-US/title.txt
  <dir>/en-US/short_description.txt
  <dir>/en-US/full_description.txt
  <dir>/en-US/video.txt

With --images, screenshots and graphics are synced too:

  <dir>/en-US/images/icon.png
  <dir>/en-US/images/featureGraphic.png
  <dir>/en-US/images/tvBanner.png
  <dir>/en-US/images/phoneScreenshots/01.png
  <dir>/en-US/images/phoneScreenshots/02.png
  <dir>/en-US/images/tenInchScreenshots/...

Screenshots are uploaded in file name order, with numbers sorted
numerically. This is the per-language layout fastlane supply uses, so an
existing fastlane/metadata/android directory works as --dir.`)
	cmd.AddCommand(newMetadataPullCmd(a), newMetadataDiffCmd(a), newMetadataPushCmd(a))
	return cmd
}

// Empty groups also matter. A successful pull removes stale images for them.
type remoteImageGroup struct {
	language, imageType string
	sources             []remoteImage
	files               [][]byte
}

type remoteImage struct {
	URL    string `json:"url"`
	SHA256 string `json:"sha256"`
}

// Both directions use the list to decide what to replace. Google may omit
// an empty array in {} or return only the listings response kind. An
// unrelated object is not evidence that a language or image is absent.
func readMetadataList[T any](ctx context.Context, c *play.Client, path, field string) ([]T, error) {
	raw, err := c.Do(ctx, http.MethodGet, path, nil, nil)
	if err != nil {
		return nil, err
	}
	if !utf8.Valid(raw) {
		return nil, fmt.Errorf("invalid UTF-8 in the %s response", field)
	}
	items, page, err := decodeList[T](raw, field)
	if err != nil {
		return nil, err
	}
	if rawKind, ok := page["kind"]; ok && field == "listings" {
		var kind string
		if json.Unmarshal(rawKind, &kind) != nil || kind != "androidpublisher#listingsListResponse" {
			return nil, fmt.Errorf("unexpected listings response kind")
		}
		if len(page) == 1 {
			return items, nil
		}
	}
	if _, present := page[field]; !present && len(page) != 0 {
		return nil, fmt.Errorf("expected %s in the API response", field)
	}
	return items, nil
}

func readRemoteListings(ctx context.Context, c *play.Client, pkg, editID string) ([]metadata.Listing, error) {
	remote, err := readMetadataList[play.Object](ctx, c, play.EditPath(pkg, editID, "listings"), "listings")
	if err != nil {
		return nil, err
	}
	listings := make([]metadata.Listing, 0, len(remote))
	seen := make(map[string]bool, len(remote))
	for _, l := range remote {
		lang, _ := l["language"].(string)
		if err := metadata.CheckLanguage(lang); err != nil {
			return nil, err
		}
		if seen[lang] {
			return nil, fmt.Errorf("Google Play returned more than one listing for %s", lang)
		}
		seen[lang] = true
		listing := metadata.Listing{Language: lang, Fields: map[string]string{}}
		for _, field := range metadata.ListingFiles {
			value, present := l[field]
			text, ok := value.(string)
			if present && !ok {
				return nil, fmt.Errorf("%s: expected listing field %s to be a string", lang, field)
			}
			listing.Fields[field] = text
		}
		listings = append(listings, listing)
	}
	return listings, nil
}

// Check every hash before a pull can replace local files or a push can
// decide that the remote images differ from the files on disk.
func readRemoteImages(ctx context.Context, c *play.Client, pkg, editID, lang, imageType string) ([]remoteImage, error) {
	path := play.EditPath(pkg, editID, "listings", lang, imageType)
	images, err := readMetadataList[remoteImage](ctx, c, path, "images")
	if err != nil {
		return nil, fmt.Errorf("%s %s: %w", lang, imageType, err)
	}
	if err := metadata.CheckImageCount(imageType, len(images)); err != nil {
		return nil, fmt.Errorf("%s %w", lang, err)
	}
	for i, image := range images {
		digest, err := hex.DecodeString(image.SHA256)
		if err != nil || len(digest) != sha256.Size {
			return nil, fmt.Errorf("%s %s: image %d has no valid SHA-256 hash", lang, imageType, i+1)
		}
	}
	return images, nil
}

func newMetadataPullCmd(a *app) *cobra.Command {
	var dir string
	var withImages bool
	flags := &editFlags{}
	cmd := &cobra.Command{
		Use:   "pull",
		Short: "Download all store listings into a directory",
		Long: `Download the listing text for every language into a directory.

With --images, also download every screenshot and graphic at its original
size. All downloads and image checks finish before any listing text or
images are replaced. A failed download or a missing, invalid or mismatched
SHA-256 hash leaves local files unchanged. On success, local images match
Google Play for each listed language and type.`,
		Example: `  playship metadata pull --dir metadata
  playship metadata pull --dir metadata --images`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			var listings []metadata.Listing
			var groups []remoteImageGroup
			_, err := a.withEdit(ctx, flags, func(ctx context.Context, c *play.Client, pkg, editID string) (json.RawMessage, error) {
				var err error
				listings, err = readRemoteListings(ctx, c, pkg, editID)
				if err != nil || !withImages {
					return nil, err
				}
				for _, l := range listings {
					lang := l.Language
					for _, imageType := range metadata.ImageTypes() {
						sources, err := readRemoteImages(ctx, c, pkg, editID, lang, imageType)
						if err != nil {
							return nil, err
						}
						groups = append(groups, remoteImageGroup{language: lang, imageType: imageType, sources: sources})
					}
				}
				return nil, nil
			})
			if err != nil {
				return err
			}

			// Finish downloading and validating every type before replacing
			// any local listing text or image, including earlier languages.
			count := 0
			for _, g := range groups {
				count += len(g.sources)
			}
			if count > 0 {
				a.notef("Downloading %d images...", count)
			}
			client := a.imageClient()
			for i := range groups {
				g := &groups[i]
				for _, img := range g.sources {
					data, err := play.DownloadImage(ctx, client, img.URL, img.SHA256)
					if err != nil {
						return fmt.Errorf("%s %s: %w", g.language, g.imageType, err)
					}
					g.files = append(g.files, data)
				}
				if err := metadata.CheckImages(g.language, g.imageType, g.files); err != nil {
					return fmt.Errorf("%s: %w", g.language, err)
				}
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			langs := []string{}
			for _, listing := range listings {
				if err := metadata.WriteListing(dir, listing); err != nil {
					return err
				}
				langs = append(langs, listing.Language)
			}
			result := map[string]any{"dir": dir, "languages": langs}
			if withImages {
				for _, g := range groups {
					if _, err := metadata.WriteImages(dir, g.language, g.imageType, g.files); err != nil {
						return err
					}
				}
				result["images"] = count
			}
			return a.printValue(result, nil)
		},
	}
	cmd.Flags().StringVar(&dir, "dir", "metadata", "directory to write")
	cmd.Flags().BoolVar(&withImages, "images", false, "also download screenshots and graphics")
	flags.register(cmd, false)
	return cmd
}

// imageClient downloads store images. It is a plain client on purpose: the
// image host is not the API and must never receive the API credentials.
func (a *app) imageClient() *http.Client {
	return &http.Client{}
}

func newMetadataPushCmd(a *app) *cobra.Command {
	var source metadataSource
	flags := &editFlags{}
	cmd := &cobra.Command{
		Use:   "push",
		Short: "Upload store listings from a directory",
		Long: `Upload the UTF-8 listing text found in a directory. Only fields that have
a file are sent. Languages on Google Play with no directory are left alone.
Use metadata diff to preview differences without staging changes.

With --images, also upload screenshots and graphics. For each language and
image type that has files on disk, the files are compared with what is on
Google Play by hash: if they are the same images in the same order nothing
is uploaded, otherwise the images of that type are replaced with the files
on disk. Image types with no files on disk are left alone.

The push stops if a remote image has a missing or invalid SHA-256 hash.
For a new language, playship creates the listing in the edit before
checking its images. If a push with --edit fails, inspect the staged
changes before committing.`,
		Example: `  playship metadata push --dir metadata --dry-run
  playship metadata push --dir metadata --images --confirm
  playship metadata push --dir metadata --language en-US --confirm`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			plan, err := source.read(metadata.LocalImages)
			if err != nil {
				return err
			}

			raw, err := a.withEdit(cmd.Context(), flags, func(ctx context.Context, c *play.Client, pkg, editID string) (json.RawMessage, error) {
				if err := plan.compare(ctx, c, pkg, editID); err != nil {
					return nil, err
				}

				results := make([]json.RawMessage, 0, len(plan.listings))
				for _, l := range plan.listings {
					body := play.Object{}
					for field, text := range l.Fields {
						body[field] = text
					}
					method := http.MethodPatch
					if plan.creating(l.Language) {
						method = http.MethodPut
						body["language"] = l.Language
					}
					res, err := c.Do(ctx, method, play.EditPath(pkg, editID, "listings", l.Language), nil, body)
					if err != nil {
						return nil, err
					}
					results = append(results, res)
				}
				// Check every newly created language before replacing any images.
				for i := range plan.groups {
					g := &plan.groups[i]
					if !plan.creating(g.language) {
						continue
					}
					if err := g.compare(ctx, c, pkg, editID); err != nil {
						return nil, err
					}
				}
				out := map[string]any{"listings": results}
				if !source.images {
					return json.Marshal(out)
				}

				imageResults := make([]any, 0, len(plan.groups))
				for _, g := range plan.groups {
					action := "unchanged"
					if g.difference != "" {
						action = "replaced"
						path := play.EditPath(pkg, editID, "listings", g.language, g.imageType)
						// The API cannot reorder or replace one image, so
						// clear the type and upload the files in order.
						if _, err := c.Do(ctx, http.MethodDelete, path, nil, nil); err != nil {
							return nil, err
						}
						for _, f := range g.files {
							// Upload the bytes that were read and hashed, not
							// whatever the path holds now.
							if _, err := a.upload(ctx, c, path, nil, f.ContentType, filepath.Base(f.Path), bytes.NewReader(f.Data), int64(len(f.Data))); err != nil {
								return nil, fmt.Errorf("%s %s: %w", g.language, g.imageType, err)
							}
						}
					}
					imageResults = append(imageResults, map[string]any{
						"language": g.language, "type": g.imageType, "action": action, "count": len(g.files),
					})
				}
				out["images"] = imageResults
				return json.Marshal(out)
			})
			if err != nil {
				return err
			}
			return a.print(raw, func(obj play.Object) *output.TableData {
				if !source.images {
					return listingsTable(obj)
				}
				t := &output.TableData{Headers: []string{"LANGUAGE", "ITEM", "RESULT", "COUNT"}}
				for _, l := range play.Objects(obj, "listings") {
					t.Rows = append(t.Rows, []string{play.String(l, "language"), "listing text", "updated", ""})
				}
				for _, img := range play.Objects(obj, "images") {
					t.Rows = append(t.Rows, []string{play.String(img, "language"), play.String(img, "type"), play.String(img, "action"), play.String(img, "count")})
				}
				return t
			})
		},
	}
	source.register(cmd)
	flags.register(cmd, true)
	return cmd
}
