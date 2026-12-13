package metadata

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
)

// LintChanged selects languages from a commit-to-commit diff. It reads
// listing contents from disk, exactly like Lint. A rename touches both
// sides, and a removed language has no remaining input to check.
func LintChanged(ctx context.Context, dir string, images bool, ref string) (LintReport, error) {
	if ref == "" || strings.TrimSpace(ref) != ref || strings.HasPrefix(ref, "-") || strings.Contains(ref, "..") {
		return LintReport{}, fmt.Errorf("--changed-since requires one Git commit or ref")
	}
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return LintReport{}, fmt.Errorf("--changed-since requires an existing metadata directory. Check --dir")
	}
	// Resolve one commit before passing it to diff. Keep Git's own
	// diagnostics (which can include paths and ref names) out of CI logs.
	// https://git-scm.com/docs/git-rev-parse
	id, err := lintGit(ctx, dir, "rev-parse", "--verify", "--quiet", "--end-of-options", ref+"^{commit}")
	if errors.Is(err, exec.ErrNotFound) {
		return LintReport{}, fmt.Errorf("--changed-since requires Git on PATH")
	}
	if err != nil {
		return LintReport{}, fmt.Errorf("--changed-since could not resolve the base commit. Check the Git checkout and fetch the base ref before linting")
	}
	// Comparing two commits avoids running worktree clean filters. Git
	// supplies NUL-delimited names relative to --dir, even in a monorepo.
	// https://git-scm.com/docs/git-diff
	files, err := lintGit(ctx, dir, "diff", "--merge-base", "--name-only", "-z", "--relative",
		"--no-renames", "--no-ext-diff", "--no-textconv", strings.TrimSpace(string(id)), "HEAD", "--", ".")
	if err != nil {
		return LintReport{}, fmt.Errorf("--changed-since could not compare commits. Use Git 2.30 or later and include their common ancestor in the checkout")
	}
	changed := make(map[string]bool)
	for name := range bytes.SplitSeq(files, []byte{0}) {
		if lang := changedListing(string(name), images); lang != "" {
			changed[lang] = true
		}
	}
	return lint(dir, images, nil, changed)
}

func lintGit(ctx context.Context, dir string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"--no-pager", "-c", "core.fsmonitor=false"}, args...)...)
	cmd.Dir = dir
	cmd.Stderr = io.Discard
	// Use the repository containing --dir even when launched from a Git
	// hook. Missing history must fail locally, including in partial clones.
	cmd.Env = slices.DeleteFunc(cmd.Environ(), func(v string) bool {
		name, _, _ := strings.Cut(v, "=")
		switch strings.ToUpper(name) {
		case "GIT_DIR", "GIT_WORK_TREE", "GIT_COMMON_DIR", "GIT_INDEX_FILE", "GIT_PREFIX", "GIT_OBJECT_DIRECTORY":
			return true
		}
		return false
	})
	cmd.Env = append(cmd.Env, "GIT_NO_LAZY_FETCH=1", "GIT_ALLOW_PROTOCOL=", "GIT_OPTIONAL_LOCKS=0", "GIT_TERMINAL_PROMPT=0")
	return cmd.Output()
}

// Keep malformed listing candidates so lint can report them. Ignore
// release notes and supporting files that the full lint never checks.
func changedListing(name string, images bool) string {
	lang, rest, nested := strings.Cut(name, "/")
	if strings.HasPrefix(lang, ".") {
		return ""
	}
	if !nested {
		// A misplaced field at the root or a language symlink.
		if ListingFiles[lang] != "" || languageDir.MatchString(lang) {
			return lang
		}
		return ""
	}
	file, assets, folder := strings.Cut(rest, "/")
	if strings.HasPrefix(file, ".") || !listingCandidate(file, images) {
		return ""
	}
	if file != "images" || !folder {
		return lang
	}
	kind, shot, group := strings.Cut(assets, "/")
	if strings.HasPrefix(kind, ".") {
		return ""
	}
	if slices.Contains(ScreenshotTypes, kind) {
		first, _, nested := strings.Cut(shot, "/")
		if group && !screenshotCandidate(first, nested) {
			return ""
		}
	} else if !group && singleImageKind(kind) == "" && !looksLikeImage(kind) {
		return ""
	}
	return lang
}
