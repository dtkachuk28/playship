package cli

import (
	"context"
	"strings"

	"github.com/spf13/cobra"

	"github.com/dtkachuk28/playship/internal/metadata"
	"github.com/dtkachuk28/playship/internal/play"
)

// Diff and push must select the same files and compare the same image groups.
type metadataSource struct {
	dir       string
	languages []string
	images    bool
}

func (s *metadataSource) register(cmd *cobra.Command) {
	cmd.Flags().StringVar(&s.dir, "dir", "metadata", "directory to read")
	cmd.Flags().StringArrayVar(&s.languages, "language", nil, "only include these languages (repeatable or comma-separated, no blank entries)")
	cmd.Flags().BoolVar(&s.images, "images", false, "include screenshots and graphics")
}

type metadataPlan struct {
	listings []metadata.Listing
	groups   []localImageGroup

	// Only languages with local text get an entry. A nil value means the
	// listing needs to be created. Images alone never create a listing.
	current map[string]map[string]string
}

func (p *metadataPlan) creating(language string) bool {
	fields, selected := p.current[language]
	return selected && fields == nil
}

type imageReader func(dir, language, imageType string) ([]metadata.ImageFile, error)

// Read and hash the selected files before opening an edit.
func (s metadataSource) read(readImages imageReader) (*metadataPlan, error) {
	if strings.TrimSpace(s.dir) == "" {
		return nil, usagef("--dir cannot be blank")
	}
	selected, err := nonBlankList("language", s.languages)
	if err != nil {
		return nil, err
	}
	for _, lang := range selected {
		if err := metadata.CheckLanguage(lang); err != nil {
			return nil, usagef("--language: %v", err)
		}
	}
	listings, err := metadata.ReadListings(s.dir, selected...)
	if err != nil {
		return nil, usagef("%v", err)
	}
	plan := &metadataPlan{listings: listings}
	if s.images {
		langs, err := metadata.Languages(s.dir)
		if err != nil {
			return nil, usagef("%v", err)
		}
		for _, lang := range langs {
			if len(selected) > 0 && !contains(selected, lang) {
				continue
			}
			for _, imageType := range metadata.ImageTypes() {
				files, err := readImages(s.dir, lang, imageType)
				if err != nil {
					return nil, usagef("%v", err)
				}
				if len(files) > 0 {
					plan.groups = append(plan.groups, localImageGroup{language: lang, imageType: imageType, files: files})
				}
			}
		}
	}
	if len(plan.listings) == 0 && len(plan.groups) == 0 {
		if s.images {
			return nil, usagef("no listing files or images found in %s", s.dir)
		}
		return nil, usagef("no listing files found in %s", s.dir)
	}
	return plan, nil
}

// compare never stages changes. Only push can look up images that require
// the listing to be created first.
func (p *metadataPlan) compare(ctx context.Context, c *play.Client, pkg, editID string) error {
	if len(p.listings) > 0 {
		current, err := readRemoteListings(ctx, c, pkg, editID)
		if err != nil {
			return err
		}
		p.current = make(map[string]map[string]string, len(p.listings))
		for _, l := range p.listings {
			p.current[l.Language] = nil
		}
		for _, l := range current {
			if _, selected := p.current[l.Language]; selected {
				p.current[l.Language] = l.Fields
			}
		}
	}
	for i := range p.groups {
		g := &p.groups[i]
		if p.creating(g.language) {
			continue
		}
		if err := g.compare(ctx, c, pkg, editID); err != nil {
			return err
		}
	}
	return nil
}

type localImageGroup struct {
	language, imageType string
	files               []metadata.ImageFile
	remoteCount         int
	difference          string // empty for matching images
}

func (g *localImageGroup) compare(ctx context.Context, c *play.Client, pkg, editID string) error {
	remote, err := readRemoteImages(ctx, c, pkg, editID, g.language, g.imageType)
	if err != nil {
		return err
	}
	g.remoteCount = len(remote)
	g.difference = imageDifference(g.files, remote)
	return nil
}

func imageDifference(local []metadata.ImageFile, remote []remoteImage) string {
	if len(local) != len(remote) {
		return "count"
	}
	for i, image := range remote {
		if strings.EqualFold(local[i].SHA256, image.SHA256) {
			continue
		}
		// The order differs. Count each digest, including repeated images,
		// to tell a pure reorder from a change to the files themselves.
		counts := make(map[string]int, len(local))
		for j, file := range local {
			counts[file.SHA256]++
			counts[strings.ToLower(remote[j].SHA256)]--
		}
		for _, count := range counts {
			if count != 0 {
				return "content"
			}
		}
		return "order"
	}
	return ""
}
