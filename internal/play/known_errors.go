package play

import "strings"

// KnownError is an error Google Play is known to return, with what it
// really means. Google's messages are often terse, and several unrelated
// refusals share the status PERMISSION_DENIED, so the status alone cannot
// tell a user what to do. The catalog matches on the message.
//
// Every entry records where its example message came from: "live" means
// this project received it from Google Play; otherwise it is a link to a
// public report that quotes it. docs/ERRORS.md is generated from this list.
type KnownError struct {
	// Title names the situation in a few words.
	Title string
	// Match lists lowercase fragments; the entry applies when the error
	// message contains any of them.
	Match []string
	// Example is a real message, verbatim.
	Example string
	// Cause says what is actually wrong.
	Cause string
	// Fix says what to do next.
	Fix string
	// Source is "live" or the URL of a report that quotes the message.
	Source string
}

// Hint is the text shown under the error.
func (k KnownError) Hint() string { return k.Cause + " " + k.Fix }

const sourceLive = "live"

// KnownErrors is checked in order; the first match wins, so more specific
// entries come before more general ones.
var KnownErrors = []KnownError{
	// Uploads.
	{
		Title:   "Version code already used",
		Match:   []string{"has already been used"},
		Example: "Version code 19 has already been used.",
		Cause:   "Every upload needs a version code higher than any used before, including builds that were uploaded but never released.",
		Fix:     "Raise versionCode in your build and upload again. `playship bundles list` shows the codes Google Play already has.",
		Source:  sourceLive,
	},
	{
		Title:   "Version code not uploaded",
		Match:   []string{"version codes could not be found"},
		Example: "The following APK version codes could not be found: [999999].",
		Cause:   "A release can only contain builds Google Play already has, and it has no build with this version code.",
		Fix:     "Upload the build first, or use `playship publish` to upload and release in one step. `playship bundles list` shows what is there.",
		Source:  sourceLive,
	},

	// Releases and rollouts.
	{
		Title:   "Staged rollout without a fraction",
		Match:   []string{"in_progress release must have fraction"},
		Example: "IN_PROGRESS release must have fraction",
		Cause:   "A release with status inProgress is a staged rollout and needs to know what share of users gets it.",
		Fix:     "Pass --rollout with a fraction such as 0.1, or use status completed to release to everyone.",
		Source:  sourceLive,
	},
	{
		Title:   "Full release with a fraction",
		Match:   []string{"completed release must not have fraction"},
		Example: "COMPLETED release must not have fraction",
		Cause:   "A completed release goes to everyone, so it cannot also carry a rollout fraction.",
		Fix:     "Drop --rollout, or use status inProgress for a staged rollout.",
		Source:  sourceLive,
	},
	{
		Title:   "Rollout fraction out of range",
		Match:   []string{"user fraction must be"},
		Example: "User fraction must be greater than or equal to 0 and lower than one. Provided: 1.500000",
		Cause:   "A rollout fraction is a share of users written as a number below 1, so 10% is 0.1.",
		Fix:     "Use a fraction greater than 0 and less than 1. To reach everyone, run `playship releases complete`.",
		Source:  sourceLive,
	},
	{
		Title:   "In-app update priority out of range",
		Match:   []string{"in app update priority must be"},
		Example: "In app update priority must be within [0, 5].",
		Cause:   "In-app update priority is a whole number from 0 to 5.",
		Fix:     "Pass --priority with a value in that range.",
		Source:  sourceLive,
	},
	{
		Title:   "Release notes too long",
		Match:   []string{"which is too long (max:"},
		Example: "The release created has notes in language en-US with length 501, which is too long (max: 500).",
		Cause:   "Release notes are limited to 500 characters per language.",
		Fix:     "Shorten the notes for the language named in the message.",
		Source:  sourceLive,
	},
	{
		Title:   "Unknown track",
		Match:   []string{"track not found"},
		Example: "Track not found: nope.",
		Cause:   "The app has no track with this name. Track names differ between apps, and testing tracks may have custom names.",
		Fix:     "Run `playship tracks list` to see the track names this app has.",
		Source:  sourceLive,
	},

	// Store listing.
	{
		Title:   "Listing text too long",
		Match:   []string{"for the app is too long for language"},
		Example: "The title for the app is too long for language en-US.",
		Cause:   "Store listing text has fixed limits: 30 characters for the title, 80 for the short description and 4000 for the full description.",
		Fix:     "Shorten the field named in the message, for the language it names.",
		Source:  sourceLive,
	},
	{
		Title:   "Unsupported language",
		Match:   []string{"language is not currently supported"},
		Example: "The requested language is not currently supported: und.",
		Cause:   "Google Play did not recognise the language tag. It reports tags it cannot parse as \"und\".",
		Fix:     "Use a tag Google Play lists, such as en-US or pt-BR. `playship listings list` shows the ones the app already uses.",
		Source:  sourceLive,
	},

	// Edits.
	{
		Title:   "Edit no longer exists",
		Match:   []string{"edit has been deleted", "edit not found", "edit has expired"},
		Example: "This Edit has been deleted.",
		Cause:   "The edit was discarded. Google Play keeps one open edit per account and app, so opening another one (any playship command without --edit does), committing one, or changing the app in Play Console invalidates it. Edits also expire.",
		Fix:     "Run the command again, and do not run two playship commands for the same app at once.",
		Source:  sourceLive,
	},

	// Limits.
	{
		Title:   "Release listing quota",
		Match:   []string{"listing releases quota exceeded"},
		Example: "Listing releases quota exceeded.",
		Cause:   "Listing a track's releases has a small quota of its own, shared by every track of the app. A few dozen calls in a short time use it up. This is not a permission problem, although Google reports it with the status PERMISSION_DENIED.",
		Fix:     "Wait several minutes. Use `playship releases wait`, which paces itself, instead of calling `playship releases status` in a loop; `playship tracks list` shows release status without using this quota.",
		Source:  sourceLive,
	},
}

// Known returns the catalog entry that matches the error, if any.
func (e *APIError) Known() (KnownError, bool) {
	msg := strings.ToLower(e.Message)
	for _, k := range KnownErrors {
		for _, fragment := range k.Match {
			if strings.Contains(msg, fragment) {
				return k, true
			}
		}
	}
	return KnownError{}, false
}
