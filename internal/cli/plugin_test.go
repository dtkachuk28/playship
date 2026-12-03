package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

// The plugin lives in the repository so that it ships with the tool. These
// tests keep it honest: its manifests must agree with each other, and
// every command its skills teach must exist in the CLI.

const pluginRoot = "../../plugins/playship"

func readJSON(t *testing.T, path string, v any) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, v); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
}

// The same plugin folder serves several assistants, each with its own
// manifest and MCP file names:
//
//	Claude Code            .claude-plugin/plugin.json   .mcp.json
//	Codex, ChatGPT desktop plugin.json (Agent Plugins)  mcp.json
//	Antigravity            plugin.json (Agent Plugins)  mcp_config.json, or
//	                                                    mcp.json with its
//	                                                    Agent Plugins flag
//
// They must all describe the same plugin and start the same server, in its
// default mode.
func TestPluginManifestsForOtherAssistants(t *testing.T) {
	var claude, portable struct {
		Schema      string `json:"$schema"`
		Name        string `json:"name"`
		Description string `json:"description"`
		Version     string `json:"version"`
		License     string `json:"license"`
		Repository  string `json:"repository"`
	}
	readJSON(t, filepath.Join(pluginRoot, ".claude-plugin", "plugin.json"), &claude)
	readJSON(t, filepath.Join(pluginRoot, "plugin.json"), &portable)
	if portable.Schema != "https://agent-plugins.org/schemas/1.0.0/plugin.schema.json" {
		t.Errorf("plugin.json $schema = %q; Codex and Antigravity pick the format by it", portable.Schema)
	}
	if portable.Name != claude.Name || portable.License != claude.License || portable.Repository != claude.Repository || portable.Description == "" {
		t.Errorf("plugin.json = %+v, .claude-plugin/plugin.json = %+v", portable, claude)
	}
	// As with the Claude manifest: no version, so updates follow the
	// repository.
	if portable.Version != "" {
		t.Errorf("plugin.json sets version %q", portable.Version)
	}

	type server struct {
		Type    string   `json:"type"`
		Command string   `json:"command"`
		Args    []string `json:"args"`
	}
	for file, wantType := range map[string]string{".mcp.json": "", "mcp.json": "stdio", "mcp_config.json": ""} {
		var config struct {
			Schema  string            `json:"$schema"`
			Servers map[string]server `json:"mcpServers"`
		}
		readJSON(t, filepath.Join(pluginRoot, file), &config)
		got, ok := config.Servers["playship"]
		if !ok || len(config.Servers) != 1 || got.Command != "playship" || strings.Join(got.Args, " ") != "mcp" || got.Type != wantType {
			t.Errorf("%s = %+v; every assistant must start `playship mcp`, with no flag that allows changes", file, config.Servers)
		}
		// The Agent Plugins MCP file must name its schema and the
		// transport; the other two formats have neither field.
		if file == "mcp.json" && config.Schema != "https://agent-plugins.org/schemas/1.0.0/mcp.schema.json" {
			t.Errorf("mcp.json $schema = %q", config.Schema)
		}
	}
}

// The Agent Skills specification, which Codex, Antigravity and the
// `npx skills` installer follow: a skill's name is lowercase letters,
// digits and hyphens, at most 64 characters, and equal to its folder's
// name; its description is at most 1024 characters.
func TestPluginSkillsFollowTheAgentSkillsSpec(t *testing.T) {
	dirs, err := os.ReadDir(filepath.Join(pluginRoot, "skills"))
	if err != nil {
		t.Fatal(err)
	}
	name := regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
	nameLine := regexp.MustCompile(`(?m)^name:\s*(.+)$`)
	descLine := regexp.MustCompile(`(?m)^description:\s*(.+)$`)
	for _, dir := range dirs {
		data, err := os.ReadFile(filepath.Join(pluginRoot, "skills", dir.Name(), "SKILL.md"))
		if err != nil {
			t.Errorf("%s: %v", dir.Name(), err)
			continue
		}
		front, _, _ := strings.Cut(strings.TrimPrefix(string(data), "---\n"), "\n---")
		n, d := nameLine.FindStringSubmatch(front), descLine.FindStringSubmatch(front)
		if n == nil || d == nil {
			t.Errorf("%s: frontmatter needs name and description", dir.Name())
			continue
		}
		if got := strings.TrimSpace(n[1]); got != dir.Name() || !name.MatchString(got) || len(got) > 64 {
			t.Errorf("%s: name %q must equal the folder name and be lowercase with hyphens, at most 64 characters", dir.Name(), got)
		}
		if got := strings.TrimSpace(d[1]); len(got) > 1024 {
			t.Errorf("%s: description is %d characters, over 1024", dir.Name(), len(got))
		}
	}
}

func TestPluginManifests(t *testing.T) {
	var plugin struct {
		Name        string `json:"name"`
		Description string `json:"description"`
		Version     string `json:"version"`
	}
	readJSON(t, filepath.Join(pluginRoot, ".claude-plugin", "plugin.json"), &plugin)
	if plugin.Name != "playship" || plugin.Description == "" {
		t.Errorf("plugin.json = %+v", plugin)
	}
	// With no version, a git-hosted marketplace uses the commit, so every
	// merge is an update. A fixed version would have to be bumped by hand.
	if plugin.Version != "" {
		t.Errorf("plugin.json sets version %q; leave it out so updates follow the repository", plugin.Version)
	}

	var marketplace struct {
		Name  string `json:"name"`
		Owner struct {
			Name string `json:"name"`
		} `json:"owner"`
		Plugins []struct {
			Name   string `json:"name"`
			Source string `json:"source"`
		} `json:"plugins"`
	}
	readJSON(t, "../../.claude-plugin/marketplace.json", &marketplace)
	if marketplace.Name == "" || marketplace.Owner.Name == "" || len(marketplace.Plugins) != 1 {
		t.Fatalf("marketplace.json = %+v", marketplace)
	}
	entry := marketplace.Plugins[0]
	// The entry must carry the plugin's own name and point at its folder.
	if entry.Name != plugin.Name || entry.Source != "./plugins/playship" {
		t.Errorf("marketplace entry = %+v", entry)
	}

	var mcpConfig struct {
		Servers map[string]struct {
			Command string   `json:"command"`
			Args    []string `json:"args"`
		} `json:"mcpServers"`
	}
	readJSON(t, filepath.Join(pluginRoot, ".mcp.json"), &mcpConfig)
	server, ok := mcpConfig.Servers["playship"]
	// The plugin must start the server in its default mode: read and dry
	// run. Allowing changes is the user's decision, never the plugin's.
	if !ok || server.Command != "playship" || strings.Join(server.Args, " ") != "mcp" {
		t.Errorf(".mcp.json = %+v", mcpConfig)
	}

	// Only the manifest belongs inside .claude-plugin; components put there
	// are not loaded.
	entries, err := os.ReadDir(filepath.Join(pluginRoot, ".claude-plugin"))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "plugin.json" {
		t.Errorf(".claude-plugin should hold only plugin.json, has %d entries", len(entries))
	}
}

var frontmatter = regexp.MustCompile(`(?s)\A---\n(.*?)\n---\n`)

func skillFiles(t *testing.T) map[string]string {
	t.Helper()
	dirs, err := os.ReadDir(filepath.Join(pluginRoot, "skills"))
	if err != nil {
		t.Fatal(err)
	}
	skills := map[string]string{}
	for _, d := range dirs {
		if !d.IsDir() {
			t.Errorf("skills/%s is not a skill directory", d.Name())
			continue
		}
		data, err := os.ReadFile(filepath.Join(pluginRoot, "skills", d.Name(), "SKILL.md"))
		if err != nil {
			t.Errorf("skill %s: %v", d.Name(), err)
			continue
		}
		skills[d.Name()] = strings.ReplaceAll(string(data), "\r\n", "\n")
	}
	if len(skills) == 0 {
		t.Fatal("no skills found")
	}
	return skills
}

func TestPluginSkillFrontmatter(t *testing.T) {
	for dir, text := range skillFiles(t) {
		m := frontmatter.FindStringSubmatch(text)
		if m == nil {
			t.Errorf("%s: no frontmatter", dir)
			continue
		}
		fields := map[string]string{}
		for _, line := range strings.Split(m[1], "\n") {
			if key, value, ok := strings.Cut(line, ": "); ok {
				fields[key] = strings.TrimSpace(value)
			}
		}
		if fields["name"] != dir {
			t.Errorf("%s: frontmatter name is %q, want the directory name", dir, fields["name"])
		}
		desc := fields["description"]
		// The description is how an assistant decides to use the skill, and
		// it is cut off at 1536 characters in the skill listing.
		if len(desc) < 80 || len(desc) > 1024 || !strings.Contains(desc, "Use when") {
			t.Errorf("%s: description is %d characters and must say when to use the skill", dir, len(desc))
		}
		if strings.ContainsAny(desc, "<>") {
			t.Errorf("%s: description contains angle brackets", dir)
		}
	}
}

// commandLines extracts the playship invocations a skill shows, joining
// lines that end in a backslash and skipping ones with <placeholders>.
func commandLines(text string) []string {
	var out []string
	lines := strings.Split(text, "\n")
	for i := 0; i < len(lines); i++ {
		line := strings.TrimSpace(lines[i])
		for strings.HasSuffix(line, "\\") && i+1 < len(lines) {
			i++
			line = strings.TrimSuffix(line, "\\") + " " + strings.TrimSpace(lines[i])
		}
		if !strings.HasPrefix(line, "playship ") || strings.Contains(line, "<") {
			continue
		}
		// Drop a trailing comment and anything after a pipe.
		for _, sep := range []string{" #", " | "} {
			if j := strings.Index(line, sep); j >= 0 {
				line = line[:j]
			}
		}
		out = append(out, strings.TrimSpace(line))
	}
	return out
}

// Every command a skill teaches must exist, with every flag it uses. A
// skill that drifts from the CLI teaches an assistant to run things that
// fail.
func TestPluginSkillCommandsExist(t *testing.T) {
	root := NewRootCmd("test", Streams{})
	checked := 0
	for dir, text := range skillFiles(t) {
		for _, line := range commandLines(text) {
			words := strings.Fields(line)[1:]
			var path []string
			for _, w := range words {
				if strings.HasPrefix(w, "-") {
					break
				}
				path = append(path, w)
			}
			cmd, rest, err := root.Find(path)
			// A bare "playship --help" names the root; anything else must
			// resolve to a subcommand.
			if err != nil || (cmd == root && len(path) > 0) {
				t.Errorf("%s: %q: no such command", dir, line)
				continue
			}
			// `api GET <path>` takes positional arguments; nothing else does.
			if len(rest) > 0 && cmd.Name() != "api" {
				t.Errorf("%s: %q: unknown subcommand %q", dir, line, rest[0])
				continue
			}
			for _, w := range words {
				if !strings.HasPrefix(w, "--") {
					continue
				}
				name, _, _ := strings.Cut(strings.TrimPrefix(w, "--"), "=")
				if !hasFlag(cmd, name) {
					t.Errorf("%s: %q: %s has no flag --%s", dir, line, cmd.CommandPath(), name)
				}
			}
			checked++
		}
	}
	if checked < 30 {
		t.Errorf("only %d command lines were checked; the extraction is probably broken", checked)
	}
	t.Logf("checked %d command lines", checked)
}

func hasFlag(cmd *cobra.Command, name string) bool {
	if name == "help" || name == "version" {
		return true
	}
	return cmd.Flags().Lookup(name) != nil || cmd.InheritedFlags().Lookup(name) != nil
}

// The skills name MCP tools; those names must be real tools.
func TestPluginSkillsNameRealTools(t *testing.T) {
	tools := map[string]bool{}
	for _, spec := range mcpTools {
		tools[spec.Name] = true
	}
	mention := regexp.MustCompile("`([a-z]+_[a-z_]+)`")
	for dir, text := range skillFiles(t) {
		for _, m := range mention.FindAllStringSubmatch(text, -1) {
			name := m[1]
			// File names such as short_description.txt are not tools.
			if strings.HasSuffix(name, "_description") || tools[name] {
				continue
			}
			t.Errorf("%s: mentions `%s`, which is not an MCP tool", dir, name)
		}
	}
}
