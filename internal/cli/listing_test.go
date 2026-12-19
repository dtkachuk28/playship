package cli

import (
	"os"
	"regexp"
	"strings"
	"testing"
	"unicode/utf8"
)

// server.json is playship's entry in the MCP Registry, published by
// .github/workflows/mcp-registry.yml. The registry refuses an entry that
// breaks its schema, and nothing else reads the file, so these checks are
// what catches a mistake before a maintainer runs the workflow.
//
// https://static.modelcontextprotocol.io/schemas/2025-12-11/server.schema.json
func TestServerJSONForTheMCPRegistry(t *testing.T) {
	var entry struct {
		Schema      string `json:"$schema"`
		Name        string `json:"name"`
		Title       string `json:"title"`
		Description string `json:"description"`
		Version     string `json:"version"`
		WebsiteURL  string `json:"websiteUrl"`
		Repository  struct {
			URL    string `json:"url"`
			Source string `json:"source"`
		} `json:"repository"`
		Packages []any `json:"packages"`
		Remotes  []any `json:"remotes"`
	}
	readJSON(t, "../../server.json", &entry)

	if !strings.HasPrefix(entry.Schema, "https://static.modelcontextprotocol.io/schemas/") {
		t.Errorf("$schema = %q", entry.Schema)
	}
	// Signing in from GitHub Actions gives the right to publish under
	// io.github.<repository owner>/ and nowhere else.
	if entry.Name != "io.github.dtkachuk28/playship" {
		t.Errorf("name = %q", entry.Name)
	}
	if n := utf8.RuneCountInString(entry.Description); n == 0 || n > 100 {
		t.Errorf("description has %d characters; the registry takes 1 to 100", n)
	}
	if n := utf8.RuneCountInString(entry.Title); n == 0 || n > 100 {
		t.Errorf("title has %d characters; the registry takes 1 to 100", n)
	}
	if entry.Repository.URL != "https://github.com/dtkachuk28/playship" || entry.Repository.Source != "github" {
		t.Errorf("repository = %+v", entry.Repository)
	}
	// An entry with no package and no remote must say where the setup is
	// described, at an https address.
	if len(entry.Packages) == 0 && len(entry.Remotes) == 0 && !strings.HasPrefix(entry.WebsiteURL, "https://") {
		t.Errorf("websiteUrl = %q; an entry without packages needs an https address", entry.WebsiteURL)
	}

	// The version is the release the documentation tells people to
	// install, so that the two are raised together after a release.
	readme, err := os.ReadFile("../../README.md")
	if err != nil {
		t.Fatal(err)
	}
	pin := regexp.MustCompile(`uses: dtkachuk28/playship@v(\d+\.\d+\.\d+)`).FindSubmatch(readme)
	if pin == nil {
		t.Fatal("README.md has no `uses: dtkachuk28/playship@v…` example")
	}
	if entry.Version != string(pin[1]) {
		t.Errorf("server.json version = %q, README.md installs %q; docs/RELEASING.md says to raise both", entry.Version, pin[1])
	}
}
