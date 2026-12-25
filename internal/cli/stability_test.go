package cli

import (
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

func testRoot() *cobra.Command {
	return NewRootCmd("dev", Streams{In: strings.NewReader(""), Out: io.Discard, Err: io.Discard})
}

// runnable returns every command that does something, by its path below
// the root.
func runnable(root *cobra.Command) map[string]*cobra.Command {
	out := map[string]*cobra.Command{}
	var walk func(cmd *cobra.Command)
	walk = func(cmd *cobra.Command) {
		if cmd.Hidden || cmd.Name() == "help" || cmd.Name() == "completion" {
			return
		}
		if cmd != root && cmd.Annotations[groupAnnotation] == "" {
			out[pathBelowRoot(cmd)] = cmd
		}
		for _, sub := range cmd.Commands() {
			walk(sub)
		}
	}
	walk(root)
	return out
}

// The snapshot in docs/surface.txt is what docs/STABILITY.md points
// people to. It must be the program's surface, and a change to it must
// not take anything away from the stable part unnoticed.
func TestSurfaceMatchesItsSnapshot(t *testing.T) {
	path := filepath.Join("..", "..", "docs", "surface.txt")
	saved, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v; run `make docs`", err)
	}
	// A Windows checkout may have converted the line endings.
	saved = []byte(strings.ReplaceAll(string(saved), "\r\n", "\n"))
	now := Surface(testRoot())
	if string(saved) == now {
		return
	}
	if breaks := SurfaceBreaks(string(saved), now); len(breaks) > 0 {
		t.Fatalf("this change breaks the stability promise in docs/STABILITY.md:\n  %s\n"+
			"Keep the old form working. If the break is meant, see \"How a stable command changes\" there.",
			strings.Join(breaks, "\n  "))
	}
	t.Fatal("docs/surface.txt is out of date; run `make docs` and commit the result")
}

func TestEveryCommandHasAStabilityLevel(t *testing.T) {
	root := testRoot()
	commands := runnable(root)
	for path, cmd := range commands {
		level := Stability(cmd)
		if level != StabilityStable && level != StabilityExperimental {
			t.Errorf("%s: stability level %q", path, level)
		}
		if noted := strings.Contains(cmd.Long, ExperimentalNote); noted != (level == StabilityExperimental) {
			t.Errorf("%s is %s, but its help says experimental: %v", path, level, noted)
		}
		if strings.Count(cmd.Long, ExperimentalNote) > 1 {
			t.Errorf("%s: the experimental note is repeated", path)
		}
	}

	if !sort.StringsAreSorted(stableCommands) {
		t.Error("stableCommands must be sorted")
	}
	seen := map[string]bool{}
	for _, path := range stableCommands {
		if seen[path] {
			t.Errorf("stableCommands lists %q twice", path)
		}
		seen[path] = true
		if commands[path] == nil {
			t.Errorf("stableCommands lists %q, which is not a command", path)
		}
	}

	// A command that only holds others has no level of its own.
	for _, name := range []string{"releases", "vitals", "purchases"} {
		cmd, _, err := root.Find([]string{name})
		if err != nil || Stability(cmd) != "" {
			t.Errorf("group %s: level %q, %v", name, Stability(cmd), err)
		}
	}
}

// An experimental command says so where people look first, and a stable
// one stays quiet.
func TestHelpNamesExperimentalCommands(t *testing.T) {
	_, srv := newFakePlay(t)
	if res := run(t, srv, "releases", "watch", "--help"); !strings.Contains(res.stdout, "Experimental: ") || !strings.Contains(res.stdout, StabilityURL) {
		t.Errorf("releases watch --help: %s", res.stdout)
	}
	if res := run(t, srv, "releases", "status", "--help"); strings.Contains(res.stdout, "Experimental") {
		t.Errorf("releases status --help: %s", res.stdout)
	}
}

// Exit codes are part of the promise for every command. A script that
// tests for 6 must go on meaning "refused by the policy".
func TestExitCodesKeepTheirNumbers(t *testing.T) {
	want := map[string]int{"ok": 0, "error": 1, "usage": 2, "auth": 3, "api": 4, "timeout": 5, "policy": 6, "threshold": 7, "differences": 8, "lint": 9}
	if len(exitCodes) != len(want) {
		t.Errorf("%d exit codes, want %d; a new one belongs here, in the README's table and in docs/surface.txt", len(exitCodes), len(want))
	}
	for _, e := range exitCodes {
		if code, ok := want[e.name]; !ok || code != e.code {
			t.Errorf("exit code %s = %d, want %d", e.name, e.code, code)
		}
	}
}

func TestSurfaceBreaks(t *testing.T) {
	const before = `# a comment
exit 0 ok
exit 6 policy

env PLAYSHIP_PACKAGE

global
  --output string

stable releases status
  --track string = production
  --watch bool

stable api : <method> <path>
  --body string

experimental catalog pull
  --dir string

tool-stable tracks_list
  package string
  track string required

tool-experimental catalog_pull
  dir string
`
	change := func(old, replacement string) string {
		t.Helper()
		if strings.Count(before, old) != 1 {
			t.Fatalf("%q is not in the snapshot exactly once", old)
		}
		return strings.Replace(before, old, replacement, 1)
	}
	for name, tc := range map[string]struct {
		after string
		want  []string
	}{
		"nothing":                {before, nil},
		"new stable command":     {before + "\nstable tracks list\n  --edit string\n", nil},
		"new flag":               {change("  --watch bool\n", "  --watch bool\n  --json bool\n"), nil},
		"new exit code":          {change("exit 6 policy\n", "exit 6 policy\nexit 7 threshold\n"), nil},
		"experimental removed":   {change("experimental catalog pull\n  --dir string\n", ""), nil},
		"experimental changed":   {change("  --dir string\n", "  --folder string\n"), nil},
		"experimental tool":      {change("tool-experimental catalog_pull\n  dir string\n", ""), nil},
		"promoted":               {change("experimental catalog pull", "stable catalog pull"), nil},
		"required made optional": {change("  track string required\n", "  track string\n"), nil},
		"new optional parameter": {change("  package string\n", "  package string\n  edit string\n"), nil},

		"stable command removed": {change("stable releases status\n  --track string = production\n  --watch bool\n", ""),
			[]string{"command releases status is gone"}},
		"stable command demoted": {change("stable releases status", "experimental releases status"),
			[]string{"command releases status is no longer stable"}},
		"flag removed": {change("  --watch bool\n", ""),
			[]string{"command releases status lost --watch"}},
		"flag renamed": {change("  --body string\n", "  --data string\n"),
			[]string{"command api lost --body"}},
		"flag retyped": {change("  --watch bool\n", "  --watch duration\n"),
			[]string{`command releases status: --watch changed from "bool" to "duration"`}},
		"default changed": {change("string = production", "string = internal"),
			[]string{`command releases status: --track changed from "string = production" to "string = internal"`}},
		"default dropped": {change("string = production", "string"),
			[]string{`command releases status: --track changed from "string = production" to "string"`}},
		"arguments changed": {change(" : <method> <path>", " : <path>"),
			[]string{`command api changed from "<method> <path>" to "<path>"`}},
		"global flag removed": {change("  --output string\n", ""),
			[]string{"the global flags lost --output"}},
		"environment variable removed": {change("env PLAYSHIP_PACKAGE\n", ""),
			[]string{"environment variable PLAYSHIP_PACKAGE is gone"}},
		"exit code renumbered": {change("exit 6 policy", "exit 16 policy"),
			[]string{"exit code 6 is gone"}},
		"exit code reused": {change("exit 6 policy", "exit 6 threshold"),
			[]string{`exit code 6 changed from "policy" to "threshold"`}},
		"tool removed": {change("tool-stable tracks_list\n  package string\n  track string required\n", ""),
			[]string{"MCP tool tracks_list is gone"}},
		"tool demoted": {change("tool-stable tracks_list", "tool-experimental tracks_list"),
			[]string{"MCP tool tracks_list is no longer stable"}},
		"parameter removed": {change("  package string\n", ""),
			[]string{"MCP tool tracks_list lost package"}},
		"optional made required": {change("  package string\n", "  package string required\n"),
			[]string{`MCP tool tracks_list: package changed from "string" to "string required"`}},
		"two breaks, sorted": {strings.Replace(change("  --watch bool\n", ""), "env PLAYSHIP_PACKAGE\n", "", 1),
			[]string{"command releases status lost --watch", "environment variable PLAYSHIP_PACKAGE is gone"}},
	} {
		got := SurfaceBreaks(before, tc.after)
		if strings.Join(got, "|") != strings.Join(tc.want, "|") {
			t.Errorf("%s:\n got %q\nwant %q", name, got, tc.want)
		}
	}

	// With no earlier snapshot there is nothing to break.
	if got := SurfaceBreaks("", before); got != nil {
		t.Errorf("first snapshot: %q", got)
	}
}

// The snapshot must describe the real program in the terms SurfaceBreaks
// reads, or the guard would pass while checking nothing.
func TestSurfaceCoversTheStableCommands(t *testing.T) {
	items := parseSurface(Surface(testRoot()))
	for _, path := range stableCommands {
		if items[StabilityStable+" "+path] == nil {
			t.Errorf("the snapshot has no stable entry for %q", path)
		}
	}
	for key, want := range map[string]string{
		"stable releases status":          "--track",
		"stable publish":                  "--confirm",
		"global ":                         "--package",
		"tool-stable tracks_availability": "track",
	} {
		item := items[key]
		if item == nil {
			t.Errorf("no %q in the snapshot", key)
			continue
		}
		if _, ok := item.lines[want]; !ok {
			t.Errorf("%q has no %s: %v", key, want, item.lines)
		}
	}
	if items["exit 6"] == nil || items["exit 6"].detail != "policy" || items["env "+EnvPolicy] == nil {
		t.Errorf("exit codes or environment variables are missing: %+v", items["exit 6"])
	}
	if items["stable api"] == nil || items["stable api"].detail == "" {
		t.Errorf("api lost its arguments: %+v", items["stable api"])
	}

	// Taking away a real stable flag is caught end to end.
	root := testRoot()
	status, _, err := root.Find([]string{"releases", "status"})
	if err != nil {
		t.Fatal(err)
	}
	status.Flags().Lookup("track").Hidden = true
	breaks := SurfaceBreaks(Surface(testRoot()), Surface(root))
	if len(breaks) != 1 || breaks[0] != "command releases status lost --track" {
		t.Errorf("hiding --track: %q", breaks)
	}
}
