package cli

import (
	"context"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/dtkachuk28/playship/internal/metadata"
	"github.com/dtkachuk28/playship/internal/play"
)

type metadataFlags struct {
	dir       string
	languages []string
	images    bool
}

func (s *metadataFlags) register(cmd *cobra.Command) {
	cmd.Flags().StringVar(&s.dir, "dir", "metadata", "local metadata directory")
	cmd.Flags().StringArrayVar(&s.languages, "language", nil, "only include these languages (repeatable or comma-separated, no blank entries)")
	cmd.Flags().BoolVar(&s.images, "images", false, "include screenshots and graphics")
}

// An omitted selector includes every language. A blank selector is an error.
func (s metadataFlags) selection() ([]string, error) {
	if strings.TrimSpace(s.dir) == "" {
		return nil, usagef("--dir cannot be blank")
	}
	return languageSelection("language", s.languages)
}

func languageSelection(flag string, values []string) ([]string, error) {
	selected, err := nonBlankList(flag, values)
	if err != nil {
		return nil, err
	}
	var unique []string
	seen := make(map[string]string, len(selected))
	for _, lang := range selected {
		if err := metadata.CheckLanguage(lang); err != nil {
			return nil, usagef("--%s: %v", flag, err)
		}
		key := strings.ToLower(lang)
		if prior, ok := seen[key]; ok {
			if prior != lang {
				return nil, usagef("--%s: %s and %s differ only in capitalization", flag, prior, lang)
			}
			continue
		}
		seen[key] = lang
		unique = append(unique, lang)
	}
	return unique, nil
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

// Diff and push read and hash the same files before opening an edit.
func (s metadataFlags) read(readImages imageReader) (*metadataPlan, error) {
	selected, err := s.selection()
	if err != nil {
		return nil, err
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
	// A partial match must not turn a misspelled language into a clean
	// comparison or let a push stage just part of the requested set.
	if len(selected) > 0 {
		present := make(map[string]bool)
		for _, l := range plan.listings {
			present[l.Language] = true
		}
		for _, group := range plan.groups {
			present[group.language] = true
		}
		var missing []string
		for _, lang := range selected {
			if !present[lang] {
				missing = append(missing, lang)
			}
		}
		if len(missing) > 0 {
			return nil, usagef("--language: no matching input for %s in %s. Check tag capitalization and include --images for image-only languages", strings.Join(missing, ", "), s.dir)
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
		remote := make(map[string]metadata.Listing, len(current))
		for _, l := range current {
			remote[strings.ToLower(l.Language)] = l
		}
		p.current = make(map[string]map[string]string, len(p.listings))
		for _, l := range p.listings {
			// A case mismatch must never turn an update into a create.
			existing, found := remote[strings.ToLower(l.Language)]
			if found && existing.Language != l.Language {
				return fmt.Errorf("local language %s differs from %s on Play, use the exact capitalization shown by Play", l.Language, existing.Language)
			}
			p.current[l.Language] = existing.Fields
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
