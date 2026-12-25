package cli

import (
	"strings"

	"github.com/spf13/cobra"
)

// Every command that does something has a stability level. docs/STABILITY.md
// says what each level promises.
const (
	// StabilityStable commands keep their names, flags and exit codes.
	StabilityStable = "stable"
	// StabilityExperimental commands may still change in any release.
	StabilityExperimental = "experimental"

	stabilityAnnotation = "playship/stability"
	groupAnnotation     = "playship/group"

	// StabilityURL is where the promise is written down.
	StabilityURL = "https://github.com/dtkachuk28/playship/blob/main/docs/STABILITY.md"
)

// stableCommands are the commands covered by the stability promise, by
// their path below "playship". A command that is not listed here is
// experimental: a new command starts that way, and is added here once it
// meets the conditions in docs/STABILITY.md: Google Play itself has
// accepted its requests, and its flags have settled.
//
// Taking a command off this list, or removing or retyping one of its
// flags, breaks the promise. `make docs` refuses to do that silently; see
// SurfaceBreaks.
var stableCommands = []string{
	"api",
	"apks list",
	"apps list",
	"auth list",
	"auth login",
	"auth logout",
	"auth status",
	"auth update",
	"auth use",
	"bundles list",
	"bundles upload",
	"catalog pull",
	"catalog push",
	"details get",
	"details update",
	"doctor",
	"edits commit",
	"edits create",
	"edits delete",
	"edits get",
	"edits validate",
	"generated-apks list",
	"images delete",
	"images list",
	"images upload",
	"listings delete",
	"listings get",
	"listings list",
	"listings update",
	"mcp",
	"metadata diff",
	"metadata lint",
	"metadata pull",
	"metadata push",
	"orders get",
	"pricing convert",
	"products create",
	"products delete",
	"products get",
	"products list",
	"products offers activate",
	"products offers create",
	"products offers deactivate",
	"products offers delete",
	"products offers get",
	"products offers list",
	"products offers update",
	"products purchase-options activate",
	"products purchase-options deactivate",
	"products purchase-options delete",
	"products update",
	"publish",
	"purchases voided",
	"releases complete",
	"releases create",
	"releases halt",
	"releases lint-notes",
	"releases next-version-code",
	"releases promote",
	"releases resume",
	"releases rollout",
	"releases status",
	"releases wait",
	"reports download",
	"reports list",
	"reviews list",
	"subscriptions base-plans activate",
	"subscriptions base-plans deactivate",
	"subscriptions base-plans delete",
	"subscriptions base-plans migrate-prices",
	"subscriptions create",
	"subscriptions delete",
	"subscriptions get",
	"subscriptions list",
	"subscriptions offers",
	"subscriptions offers activate",
	"subscriptions offers create",
	"subscriptions offers deactivate",
	"subscriptions offers delete",
	"subscriptions offers get",
	"subscriptions offers update",
	"subscriptions update",
	"testers get",
	"tracks availability",
	"tracks create",
	"tracks get",
	"tracks list",
	"version",
	"vitals anomalies",
	"vitals anrs",
	"vitals crashes",
	"vitals error-counts",
	"vitals issues",
	"vitals low-memory-kills",
	"vitals releases",
	"vitals reports",
	"vitals slow-starts",
	"vitals wakelocks",
	"vitals wakeups",
}

// ExperimentalNote is added to the help of an experimental command.
const ExperimentalNote = "Experimental: this command's flags and output may still change in any\nrelease. " + StabilityURL

// Stability returns a command's level, or "" for a command that only
// holds subcommands.
func Stability(cmd *cobra.Command) string {
	return cmd.Annotations[stabilityAnnotation]
}

// pathBelowRoot is a command's path below the root: "releases status".
func pathBelowRoot(cmd *cobra.Command) string {
	_, path, _ := strings.Cut(cmd.CommandPath(), " ")
	return path
}

// applyStability gives every runnable command its level and says so in
// the help of the experimental ones.
func applyStability(root *cobra.Command) {
	stable := make(map[string]bool, len(stableCommands))
	for _, path := range stableCommands {
		stable[path] = true
	}
	var walk func(cmd *cobra.Command)
	walk = func(cmd *cobra.Command) {
		for _, sub := range cmd.Commands() {
			walk(sub)
		}
		if cmd == root || cmd.Annotations[groupAnnotation] != "" {
			return
		}
		if cmd.Annotations == nil {
			cmd.Annotations = map[string]string{}
		}
		if stable[pathBelowRoot(cmd)] {
			cmd.Annotations[stabilityAnnotation] = StabilityStable
			return
		}
		cmd.Annotations[stabilityAnnotation] = StabilityExperimental
		text := strings.TrimSpace(cmd.Long)
		if text == "" {
			text = strings.TrimSpace(cmd.Short)
		}
		cmd.Long = text + "\n\n" + ExperimentalNote
	}
	walk(root)
}
