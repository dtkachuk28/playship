package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"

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
	cmd.AddCommand(newMetadataPullCmd(a), newMetadataPushCmd(a))
	return cmd
}

// remoteImage is what pull needs from an Image resource.
type remoteImage struct {
	language  string
	imageType string
	url       string
	sha256    string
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
size. Each download is checked against the hash Google Play reports, and
the image files on disk for each language and type are replaced so that
they match Google Play exactly.`,
		Example: `  playship metadata pull --dir metadata
  playship metadata pull --dir metadata --images`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			var images []remoteImage
			var imageGroups [][2]string // every language and type listed, including empty ones
			raw, err := a.withEdit(ctx, flags, func(ctx context.Context, c *play.Client, pkg, editID string) (json.RawMessage, error) {
				raw, err := c.Do(ctx, http.MethodGet, play.EditPath(pkg, editID, "listings"), nil, nil)
				if err != nil || !withImages {
					return raw, err
				}
				listings, err := play.DecodeObject(nonEmpty(raw))
				if err != nil {
					return nil, err
				}
				for _, l := range play.Objects(listings, "listings") {
					lang := play.String(l, "language")
					for _, imageType := range metadata.ImageTypes() {
						res, err := c.Do(ctx, http.MethodGet, play.EditPath(pkg, editID, "listings", lang, imageType), nil, nil)
						if err != nil {
							return nil, err
						}
						obj, err := play.DecodeObject(nonEmpty(res))
						if err != nil {
							return nil, err
						}
						imageGroups = append(imageGroups, [2]string{lang, imageType})
						for _, img := range play.Objects(obj, "images") {
							images = append(images, remoteImage{lang, imageType, play.String(img, "url"), play.String(img, "sha256")})
						}
					}
				}
				return raw, nil
			})
			if err != nil {
				return err
			}

			obj, err := play.DecodeObject(nonEmpty(raw))
			if err != nil {
				return err
			}
			langs := []string{}
			for _, l := range play.Objects(obj, "listings") {
				listing := metadata.Listing{Language: play.String(l, "language"), Fields: map[string]string{}}
				for _, field := range metadata.ListingFiles {
					listing.Fields[field] = play.String(l, field)
				}
				if err := metadata.WriteListing(dir, listing); err != nil {
					return err
				}
				langs = append(langs, listing.Language)
			}
			result := map[string]any{"dir": dir, "languages": langs}

			if withImages {
				// Download everything before writing anything, so a failed
				// download leaves the directory as it was.
				downloaded := map[[2]string][][]byte{}
				if len(images) > 0 {
					a.notef("Downloading %d images...", len(images))
				}
				for _, img := range images {
					data, err := play.DownloadImage(ctx, a.imageClient(), img.url, img.sha256)
					if err != nil {
						return fmt.Errorf("%s %s: %w", img.language, img.imageType, err)
					}
					key := [2]string{img.language, img.imageType}
					downloaded[key] = append(downloaded[key], data)
				}
				for _, group := range imageGroups {
					if _, err := metadata.WriteImages(dir, group[0], group[1], downloaded[group]); err != nil {
						return err
					}
				}
				result["images"] = len(images)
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
	var dir string
	var onlyLangs []string
	var withImages bool
	flags := &editFlags{}
	cmd := &cobra.Command{
		Use:   "push",
		Short: "Upload store listings from a directory",
		Long: `Upload the listing text found in a directory. Only fields that have a file
are changed; languages on Google Play with no directory are left alone.

With --images, also upload screenshots and graphics. For each language and
image type that has files on disk, the files are compared with what is on
Google Play by hash: if they are the same images in the same order nothing
is uploaded, otherwise the images of that type are replaced with the files
on disk. Image types with no files on disk are left alone.`,
		Example: `  playship metadata push --dir metadata --dry-run
  playship metadata push --dir metadata --images --confirm
  playship metadata push --dir metadata --language en-US --confirm`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			wanted := func(lang string) bool { return len(onlyLangs) == 0 || contains(onlyLangs, lang) }

			all, err := metadata.ReadListings(dir)
			if err != nil {
				return &usageError{msg: err.Error()}
			}
			var listings []metadata.Listing
			for _, l := range all {
				if wanted(l.Language) {
					listings = append(listings, l)
				}
			}

			// Read and hash the local images before any network call.
			type localGroup struct {
				language, imageType string
				files               []metadata.ImageFile
			}
			var groups []localGroup
			if withImages {
				langs, err := metadata.Languages(dir)
				if err != nil {
					return &usageError{msg: err.Error()}
				}
				for _, lang := range langs {
					if !wanted(lang) {
						continue
					}
					for _, imageType := range metadata.ImageTypes() {
						files, err := metadata.LocalImages(dir, lang, imageType)
						if err != nil {
							return &usageError{msg: err.Error()}
						}
						if len(files) > 0 {
							groups = append(groups, localGroup{lang, imageType, files})
						}
					}
				}
			}
			if len(listings) == 0 && len(groups) == 0 {
				if withImages {
					return usagef("no listing files or images found in %s", dir)
				}
				return usagef("no listing files found in %s", dir)
			}

			raw, err := a.withEdit(cmd.Context(), flags, func(ctx context.Context, c *play.Client, pkg, editID string) (json.RawMessage, error) {
				results := make([]json.RawMessage, 0, len(listings))
				if len(listings) > 0 {
					// PATCH needs an existing listing; a new language is created with PUT.
					current, err := c.Do(ctx, http.MethodGet, play.EditPath(pkg, editID, "listings"), nil, nil)
					if err != nil {
						return nil, err
					}
					obj, err := play.DecodeObject(nonEmpty(current))
					if err != nil {
						return nil, err
					}
					existing := map[string]bool{}
					for _, l := range play.Objects(obj, "listings") {
						existing[play.String(l, "language")] = true
					}
					for _, l := range listings {
						body := play.Object{}
						for field, text := range l.Fields {
							body[field] = text
						}
						method := http.MethodPatch
						if !existing[l.Language] {
							method = http.MethodPut
							body["language"] = l.Language
						}
						res, err := c.Do(ctx, method, play.EditPath(pkg, editID, "listings", l.Language), nil, body)
						if err != nil {
							return nil, err
						}
						results = append(results, res)
					}
				}
				out := map[string]any{"listings": results}
				if !withImages {
					return json.Marshal(out)
				}

				imageResults := make([]any, 0, len(groups))
				for _, g := range groups {
					path := play.EditPath(pkg, editID, "listings", g.language, g.imageType)
					res, err := c.Do(ctx, http.MethodGet, path, nil, nil)
					if err != nil {
						return nil, err
					}
					remote, err := play.DecodeObject(nonEmpty(res))
					if err != nil {
						return nil, err
					}
					action := "unchanged"
					if !sameImages(g.files, play.Objects(remote, "images")) {
						action = "replaced"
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
				if !withImages {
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
	cmd.Flags().StringVar(&dir, "dir", "metadata", "directory to read")
	cmd.Flags().StringSliceVar(&onlyLangs, "language", nil, "only push these languages (repeatable or comma-separated)")
	cmd.Flags().BoolVar(&withImages, "images", false, "also upload screenshots and graphics")
	flags.register(cmd, true)
	return cmd
}

// sameImages reports whether the local files are the same images, in the
// same order, as the Image resources on Google Play.
func sameImages(local []metadata.ImageFile, remote []play.Object) bool {
	if len(local) != len(remote) {
		return false
	}
	for i, f := range local {
		if f.SHA256 != play.String(remote[i], "sha256") {
			return false
		}
	}
	return true
}
