package cli

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/dtkachuk28/Google-Play-Console-CLI/internal/output"
	"github.com/dtkachuk28/Google-Play-Console-CLI/internal/play"
)

// imageTypes are the AppImageType values accepted by edits.images.
var imageTypes = []string{
	"phoneScreenshots", "sevenInchScreenshots", "tenInchScreenshots", "tvScreenshots",
	"wearScreenshots", "icon", "featureGraphic", "tvBanner",
}

var imageContentTypes = map[string]string{
	".png":  "image/png",
	".jpg":  "image/jpeg",
	".jpeg": "image/jpeg",
	".webp": "image/webp",
}

type imageTarget struct {
	language string
	kind     string
}

func (t *imageTarget) register(cmd *cobra.Command) {
	cmd.Flags().StringVar(&t.language, "language", "", "language tag, e.g. en-US")
	cmd.Flags().StringVar(&t.kind, "type", "", "image type: "+strings.Join(imageTypes, ", "))
}

func (t *imageTarget) check() error {
	if err := requireLanguage(t.language); err != nil {
		return err
	}
	if !contains(imageTypes, t.kind) {
		return usagef("--type must be one of: %s", strings.Join(imageTypes, ", "))
	}
	return nil
}

func (t *imageTarget) path(pkg, editID string, extra ...string) string {
	return play.EditPath(pkg, editID, append([]string{"listings", t.language, t.kind}, extra...)...)
}

func imagesTable(field string) tableFunc {
	return func(obj play.Object) *output.TableData {
		t := &output.TableData{Headers: []string{"ID", "SHA256", "URL"}}
		for _, img := range play.Objects(obj, field) {
			t.Rows = append(t.Rows, []string{play.String(img, "id"), play.String(img, "sha256"), play.String(img, "url")})
		}
		return t
	}
}

func newImagesCmd(a *app) *cobra.Command {
	cmd := group("images", "Manage screenshots and store graphics",
		"List, upload and delete a store listing's screenshots, icon, feature graphic and TV banner.\n\nImage types: "+strings.Join(imageTypes, ", ")+".")

	listTarget := &imageTarget{}
	listFlags := &editFlags{}
	list := &cobra.Command{
		Use:     "list",
		Short:   "List images of one type for a language",
		Example: "  playship images list --language en-US --type phoneScreenshots",
		Args:    noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := listTarget.check(); err != nil {
				return err
			}
			raw, err := a.withEdit(cmd.Context(), listFlags, func(ctx context.Context, c *play.Client, pkg, editID string) (json.RawMessage, error) {
				return c.Do(ctx, http.MethodGet, listTarget.path(pkg, editID), nil, nil)
			})
			if err != nil {
				return err
			}
			return a.print(raw, imagesTable("images"))
		},
	}
	listTarget.register(list)
	listFlags.register(list, false)

	var files []string
	var replace, aiGenerated bool
	upTarget := &imageTarget{}
	upFlags := &editFlags{}
	upload := &cobra.Command{
		Use:   "upload",
		Short: "Upload one or more images",
		Long: `Upload images in the order given. With --replace, the existing images of
that type and language are deleted first, so the listing ends up with
exactly the files passed.`,
		Example: `  playship images upload --language en-US --type phoneScreenshots \
      --file shots/1.png --file shots/2.png --replace --confirm`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := upTarget.check(); err != nil {
				return err
			}
			if len(files) == 0 {
				return usagef("--file is required")
			}
			types := make([]string, len(files))
			for i, f := range files {
				ct, ok := imageContentTypes[strings.ToLower(filepath.Ext(f))]
				if !ok {
					return usagef("unsupported image file %q (want .png, .jpg, .jpeg or .webp)", filepath.Base(f))
				}
				types[i] = ct
			}
			query := url.Values{}
			if cmd.Flags().Changed("ai-generated") {
				state := "aiGeneratedStateNotAiGenerated"
				if aiGenerated {
					state = "aiGeneratedStateAiGeneratedDeveloperAttested"
				}
				query.Set("aiGeneratedState", state)
			}
			raw, err := a.withEdit(cmd.Context(), upFlags, func(ctx context.Context, c *play.Client, pkg, editID string) (json.RawMessage, error) {
				if replace {
					if _, err := c.Do(ctx, http.MethodDelete, upTarget.path(pkg, editID), nil, nil); err != nil {
						return nil, err
					}
				}
				uploaded := make([]any, 0, len(files))
				for i, f := range files {
					res, err := a.uploadFile(ctx, c, upTarget.path(pkg, editID), query, types[i], f)
					if err != nil {
						return nil, err
					}
					obj, err := play.DecodeObject(nonEmpty(res))
					if err != nil {
						return nil, err
					}
					uploaded = append(uploaded, obj["image"])
				}
				return json.Marshal(map[string]any{"images": uploaded})
			})
			if err != nil {
				return err
			}
			return a.print(raw, imagesTable("images"))
		},
	}
	upTarget.register(upload)
	upload.Flags().StringArrayVar(&files, "file", nil, "image file to upload (repeatable)")
	upload.Flags().BoolVar(&replace, "replace", false, "delete the existing images of this type first")
	upload.Flags().BoolVar(&aiGenerated, "ai-generated", false, "declare whether the images were generated by AI (--ai-generated=false declares they were not)")
	upFlags.register(upload, true)

	var imageID string
	var all bool
	delTarget := &imageTarget{}
	delFlags := &editFlags{}
	del := &cobra.Command{
		Use:   "delete",
		Short: "Delete one image, or all images of a type",
		Example: `  playship images delete --language en-US --type phoneScreenshots --id <image-id> --confirm
  playship images delete --language en-US --type phoneScreenshots --all --confirm`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := delTarget.check(); err != nil {
				return err
			}
			if (imageID == "") == !all {
				return usagef("pass exactly one of --id or --all")
			}
			raw, err := a.withEdit(cmd.Context(), delFlags, func(ctx context.Context, c *play.Client, pkg, editID string) (json.RawMessage, error) {
				if all {
					return c.Do(ctx, http.MethodDelete, delTarget.path(pkg, editID), nil, nil)
				}
				if _, err := c.Do(ctx, http.MethodDelete, delTarget.path(pkg, editID, imageID), nil, nil); err != nil {
					return nil, err
				}
				return json.Marshal(map[string]any{"deleted": []any{map[string]any{"id": imageID}}})
			})
			if err != nil {
				return err
			}
			return a.print(raw, imagesTable("deleted"))
		},
	}
	delTarget.register(del)
	del.Flags().StringVar(&imageID, "id", "", "ID of the image to delete (from `playship images list`)")
	del.Flags().BoolVar(&all, "all", false, "delete every image of this type and language")
	delFlags.register(del, true)

	cmd.AddCommand(list, upload, del)
	return cmd
}
