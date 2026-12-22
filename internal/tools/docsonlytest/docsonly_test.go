// Package docsonlytest checks which changes scripts/docs-only.sh lets skip
// the macOS jobs in CI. A wrong "true" would merge code untested on macOS.
package docsonlytest

import (
	"os/exec"
	"runtime"
	"strings"
	"testing"
)

func TestDocsOnly(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("CI runs the script on Linux")
	}
	for _, tc := range []struct {
		name  string
		paths []string
		want  string
	}{
		{"a release's version numbers", []string{"README.md", "docs/CI.md", "docs/MIGRATING.md", "server.json"}, "true"},
		{"a skill", []string{"plugins/playship/skills/playship-setup/SKILL.md"}, "true"},
		{"an issue form", []string{".github/ISSUE_TEMPLATE/bug_report.yml"}, "true"},
		{"nothing", nil, "false"},
		{"code", []string{"internal/cli/publish.go"}, "false"},
		{"docs, then code", []string{"README.md", "cmd/playship/main.go"}, "false"},
		{"code, then docs", []string{"go.mod", "README.md"}, "false"},
		{"Markdown test data", []string{"internal/metadata/testdata/notes.md"}, "false"},
		{"a workflow", []string{".github/workflows/ci.yml"}, "false"},
		{"the setup action", []string{"action.yml"}, "false"},
		{"the install script", []string{"install.sh"}, "false"},
		{"this script", []string{"scripts/docs-only.sh"}, "false"},
		{"a plugin manifest", []string{"plugins/playship/plugin.json"}, "false"},
		{"another server.json", []string{"plugins/server.json"}, "false"},
		{"a name git quotes", []string{`"docs/caf\303\251.md"`}, "false"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Without the last newline too: the last path must still count.
			for _, end := range []string{"\n", ""} {
				input := strings.Join(tc.paths, "\n")
				if input != "" {
					input += end
				}
				cmd := exec.Command("sh", "../../../scripts/docs-only.sh")
				cmd.Stdin = strings.NewReader(input)
				out, err := cmd.Output()
				if err != nil {
					t.Fatal(err)
				}
				if got := strings.TrimSpace(string(out)); got != tc.want {
					t.Errorf("%q: got %s, want %s", input, got, tc.want)
				}
			}
		})
	}
}
