package cli

// The MCP tools are a declarative table over the command tree: each tool
// names a playship command and maps its arguments to that command's flags.
// A tool call runs the command in-process, so flag validation, the edit
// lifecycle and the safety gates are exactly those of the CLI.

// toolMode says what a tool can change.
type toolMode int

const (
	// toolRead inspects Play or local data without writing files or applying changes.
	toolRead toolMode = iota
	// toolLocal reads from Google Play and writes files on this machine.
	toolLocal
	// toolEdit changes Google Play through an edit. It runs with --dry-run
	// unless the caller passes apply and the server allows applying.
	toolEdit
	// toolImmediate changes Google Play at once, with no dry run. It is
	// only offered when the server allows applying.
	toolImmediate
)

// Parameter types, as JSON Schema type names. An "array" is of strings.
const (
	typeString  = "string"
	typeNumber  = "number"
	typeInteger = "integer"
	typeBoolean = "boolean"
	typeArray   = "array"
)

// toolParam maps one tool argument to one command flag.
type toolParam struct {
	Name     string // argument name, snake_case
	Flag     string // command flag, without the leading dashes
	Type     string
	Desc     string
	Required bool
}

type toolSpec struct {
	Name    string
	Title   string
	Desc    string
	Command []string
	Mode    toolMode
	Params  []toolParam
	// Untrusted names who wrote free text in the tool's results, when
	// that is someone other than the app's team: such text can carry
	// instructions aimed at the assistant, so results are labelled.
	Untrusted string
}

func str(name, flag, desc string) toolParam {
	return toolParam{Name: name, Flag: flag, Type: typeString, Desc: desc}
}

func req(p toolParam) toolParam {
	p.Required = true
	return p
}

var (
	paramTrack    = str("track", "track", "Track identifier, e.g. production or internal. Use tracks_list to see the app's tracks.")
	paramLanguage = str("language", "language", "Language tag, e.g. en-US.")
	paramPaginate = toolParam{Name: "paginate", Flag: "paginate", Type: typeBoolean, Desc: "Fetch every page and merge the results."}
	paramVersion  = str("version_code", "version-code", "Select the release that contains this version code.")
	paramStatus   = str("status", "status", "Release status: draft, inProgress, halted or completed. Defaults to completed, or inProgress when rollout is set.")
	paramCountry  = toolParam{Name: "countries", Flag: "country", Type: typeArray, Desc: "Limit a staged rollout to these two-letter country codes, e.g. NZ. Only with rollout, on the production track. A country cannot be removed once the rollout has started."}
	paramRest     = toolParam{Name: "rest_of_world", Flag: "rest-of-world", Type: typeBoolean, Desc: "Limit a staged rollout to the countries Play Console groups as rest of world, together with any countries given."}
	paramRollout  = toolParam{Name: "rollout", Flag: "rollout", Type: typeNumber, Desc: "Staged rollout fraction, greater than 0 and less than 1, e.g. 0.1 for 10%."}
	paramNotes    = toolParam{Name: "notes", Flag: "notes", Type: typeArray, Desc: `Release notes, one entry per language, each as "language=text", e.g. "en-US=Bug fixes".`}
	paramName     = str("name", "name", "Release name. Google Play generates one from the version name if omitted.")
	paramImages   = toolParam{Name: "images", Flag: "images", Type: typeBoolean, Desc: "Include screenshots and graphics, not just listing text."}
	paramImgType  = str("type", "type", "Image type: phoneScreenshots, sevenInchScreenshots, tenInchScreenshots, tvScreenshots, wearScreenshots, icon, featureGraphic or tvBanner.")

	paramMetadataDir = req(str("dir", "dir", "Directory to read, e.g. metadata."))
	paramLanguages   = toolParam{Name: "languages", Flag: "language", Type: typeArray, Desc: "Exact language tags. Each must have input on Play for pull, or locally for lint, diff and push. Include images for image-only folders. Omit to include every language."}
	paramReadEdit    = str("edit", "edit", "Read this open edit and leave it open. Otherwise a temporary edit invalidates any existing edit for the same account and app.")

	paramVersions  = toolParam{Name: "version_codes", Flag: "version-code", Type: typeArray, Desc: "Only count these version codes, as strings."}
	paramErrorType = str("type", "type", "Only this kind of error: crash, anr or non-fatal.")
	paramLookBack  = toolParam{Name: "days", Flag: "days", Type: typeInteger, Desc: "Look back this many days. Without it Google looks at the last 24 hours."}
	paramPerceived = toolParam{Name: "user_perceived", Flag: "user-perceived", Type: typeBoolean, Desc: "Only errors the user is likely to have noticed."}

	// vitalsRateParams are the arguments of the crash and ANR rate tools.
	vitalsRateParams = []toolParam{
		{Name: "days", Flag: "days", Type: typeInteger, Desc: "Days of data to read, ending at the newest day Google Play has. Default 7."},
		str("from", "from", "First day of the window, YYYY-MM-DD, in Pacific time."),
		str("to", "to", "Last day of the window, YYYY-MM-DD. Defaults to the newest day with data."),
		{Name: "hourly", Flag: "hourly", Type: typeBoolean, Desc: "Read hourly data in UTC, which arrives sooner than daily data. Use with hours, not days."},
		{Name: "hours", Flag: "hours", Type: typeInteger, Desc: "With hourly, hours of data to read. Default 24."},
		paramVersions,
		{Name: "dimensions", Flag: "dimension", Type: typeArray, Desc: "Break the numbers down, e.g. versionCode, countryCode, apiLevel, deviceModel."},
		{Name: "metrics", Flag: "metric", Type: typeArray, Desc: "Metrics to read, by Google's names. Defaults to the user-perceived rate, its 28-day average, the plain rate and distinctUsers."},
		str("filter", "filter", "Extra filter on dimensions, e.g. countryCode = US OR countryCode = CA."),
		str("user_cohort", "user-cohort", "Whose data to read: OS_PUBLIC (default), APP_TESTERS or OS_BETA."),
	}
)

// mcpTools is every tool the server can offer.
var mcpTools = []toolSpec{
	// Reading.
	{Name: "auth_status", Title: "Show credentials in use", Mode: toolRead, Command: []string{"auth", "status"},
		Desc:   "Show which Google Play credentials and package playship is using. Never returns key material.",
		Params: []toolParam{{Name: "validate", Flag: "validate", Type: typeBoolean, Desc: "Contact Google to confirm the credentials work and can read the app."}}},
	{Name: "doctor", Title: "Diagnose app access", Mode: toolRead, Command: []string{"doctor"},
		Desc: "Check the profile, policy, package, credentials and app read access without opening an edit. Read access does not establish permission to publish.",
		Params: []toolParam{
			{Name: "offline", Flag: "offline", Type: typeBoolean, Desc: "Check only local configuration, without accessing credentials or the network."},
			{Name: "vitals", Flag: "vitals", Type: typeBoolean, Desc: "Also check the Reporting API. Incompatible with offline."},
		}},
	{Name: "tracks_list", Title: "List tracks and releases", Mode: toolRead, Command: []string{"tracks", "list"},
		Desc: "List every release track of the app with the releases on it: status, version codes, rollout fraction and release notes."},
	{Name: "tracks_availability", Title: "Show a track's countries", Mode: toolRead, Command: []string{"tracks", "availability"},
		Desc:   "Show the countries where a track's releases are available, whether the rest of the world is included, and whether the track syncs with production. The internal testing track has none.",
		Params: []toolParam{req(paramTrack)}},
	{Name: "releases_status", Title: "Show review state of releases", Mode: toolRead, Command: []string{"releases", "status"},
		Desc:   "Check the review and publishing state of a track once. All tracks of the app share a small quota. Use the playship releases wait CLI command for repeated checks.",
		Params: []toolParam{paramTrack}},
	{Name: "releases_next_version_code", Title: "Find the next version code", Mode: toolRead, Command: []string{"releases", "next-version-code"},
		Desc: "Return the highest version code Google Play has seen for the app, on any track or only uploaded, and the next one, which a new build should use."},
	{Name: "releases_lint_notes", Title: "Check release notes", Mode: toolRead, Command: []string{"releases", "lint-notes"},
		Desc:      "Check release notes offline before uploading a build. Supply notes_dir, notes or both. The last inline entry for a language overrides its file. Returns selected sources, counts and findings without draft text. Check errors and warnings even when the call succeeds.",
		Untrusted: "the authors of local file names",
		Params: []toolParam{
			str("notes_dir", "notes-dir", "Directory containing the release notes, e.g. fastlane/metadata/android."),
			paramNotes,
			{Name: "version_codes", Flag: "version-code", Type: typeArray, Desc: "Version codes as strings in build order. Required for numbered changelogs. The first match wins before default.txt."},
			{Name: "required_languages", Flag: "require-language", Type: typeArray, Desc: "Exact tags that must have nonblank notes. All other selected files are also checked."},
		}},
	{Name: "builds_lint", Title: "Check a build", Mode: toolRead, Command: []string{"builds", "lint"},
		Desc:      "Check an app bundle or APK on this machine before uploading it. Give aab or apk, not both. Reports the application ID, version, API levels, ABIs and signing certificate, with findings such as a debuggable build, a target API level that is too low, a debug key, or no support for 16 KB pages. Works offline. Check errors and warnings even when the call succeeds.",
		Untrusted: "the authors of the build",
		Params: []toolParam{
			str("aab", "aab", "Path to the .aab file."),
			str("apk", "apk", "Path to the .apk file."),
			str("certificate_sha256", "certificate-sha256", "SHA-256 fingerprint of the upload key certificate the build must be signed with."),
			{Name: "min_target_sdk", Flag: "min-target-sdk", Type: typeInteger, Desc: "Lowest target API level to accept. Omit for Google Play's requirement."},
		}},
	{Name: "bundles_list", Title: "List uploaded app bundles", Mode: toolRead, Command: []string{"bundles", "list"},
		Desc: "List the Android App Bundles uploaded for the app, with version codes and hashes."},
	{Name: "generated_apks_list", Title: "List APKs generated from a bundle", Mode: toolRead, Command: []string{"generated-apks", "list"},
		Desc:   "List the APKs Google Play generated and signed from an uploaded app bundle (universal, split, standalone, asset pack slices), with their download IDs.",
		Params: []toolParam{{Name: "version_code", Flag: "version-code", Type: typeInteger, Desc: "Version code of the app bundle.", Required: true}}},
	{Name: "system_apks_list", Title: "List system APK variants", Mode: toolRead, Command: []string{"system-apks", "list"},
		Desc:   "List previously created APK variants for preinstallation in an Android system image.",
		Params: []toolParam{req(str("version_code", "version-code", "Version code of the uploaded app bundle."))}},
	{Name: "system_apks_get", Title: "Show a system APK variant", Mode: toolRead, Command: []string{"system-apks", "get"},
		Desc:   "Read the device specification and options for an existing system APK variant.",
		Params: []toolParam{req(str("version_code", "version-code", "Version code of the uploaded app bundle.")), req(str("variant_id", "variant-id", "Decimal variant ID from system_apks_list."))}},
	{Name: "listings_list", Title: "List store listings", Mode: toolRead, Command: []string{"listings", "list"},
		Desc: "List the store listing text (title, short and full description, video) for every language."},
	{Name: "listings_get", Title: "Show one store listing", Mode: toolRead, Command: []string{"listings", "get"},
		Desc: "Show the store listing text for one language.", Params: []toolParam{req(paramLanguage)}},
	{Name: "details_get", Title: "Show app contact details", Mode: toolRead, Command: []string{"details", "get"},
		Desc: "Show the app's user-visible contact email, phone, website and default language."},
	{Name: "images_list", Title: "List store images", Mode: toolRead, Command: []string{"images", "list"},
		Desc: "List the images of one type for one language, with IDs, hashes and preview URLs.", Params: []toolParam{req(paramLanguage), req(paramImgType)}},
	{Name: "reviews_list", Title: "List recent reviews", Mode: toolRead, Command: []string{"reviews", "list"},
		Desc:      "List user reviews from the last week that have a comment. Google Play does not return older reviews.",
		Untrusted: "the app's users, in their reviews",
		Params: []toolParam{
			{Name: "max_results", Flag: "max-results", Type: typeInteger, Desc: "Reviews per page, 1 to 100."},
			str("translation_language", "translation-language", "Translate review text into this language, e.g. en."),
			paramPaginate,
		}},
	{Name: "subscriptions_list", Title: "List subscriptions", Mode: toolRead, Command: []string{"subscriptions", "list"},
		Desc: "List the app's subscriptions with their base plans and listings.", Params: []toolParam{paramPaginate}},
	{Name: "subscriptions_get", Title: "Show one subscription", Mode: toolRead, Command: []string{"subscriptions", "get"},
		Desc: "Show one subscription in full.", Params: []toolParam{req(str("product_id", "product-id", "Subscription product ID."))}},
	{Name: "subscriptions_offers", Title: "List subscription offers", Mode: toolRead, Command: []string{"subscriptions", "offers"},
		Desc: "List subscription offers: all of them, or those of one subscription or one base plan.",
		Params: []toolParam{
			str("product_id", "product-id", "Only offers of this subscription."),
			str("base_plan_id", "base-plan-id", "Only offers of this base plan. Needs product_id."),
			paramPaginate,
		}},
	{Name: "products_list", Title: "List one-time products", Mode: toolRead, Command: []string{"products", "list"},
		Desc: "List the app's one-time products (in-app purchases that are not subscriptions) with their purchase options.", Params: []toolParam{paramPaginate}},
	{Name: "products_get", Title: "Show one one-time product", Mode: toolRead, Command: []string{"products", "get"},
		Desc: "Show one one-time product in full.", Params: []toolParam{req(str("product_id", "product-id", "One-time product ID."))}},
	{Name: "vitals_crashes", Title: "Show the crash rate", Mode: toolRead, Command: []string{"vitals", "crashes"},
		Desc:   "Show the app's crash rate per day (or hour) from Android vitals. Rates are fractions of users: 0.0109 is 1.09%. Daily data arrives a day or two late, and Google Play leaves out rows with too few users, so an empty answer does not mean zero crashes.",
		Params: vitalsRateParams},
	{Name: "vitals_anrs", Title: "Show the ANR rate", Mode: toolRead, Command: []string{"vitals", "anrs"},
		Desc:   "Show the app's ANR (Application Not Responding) rate per day (or hour) from Android vitals. Rates are fractions of users: 0.0047 is 0.47%. An empty answer does not mean zero ANRs.",
		Params: vitalsRateParams},
	{Name: "vitals_issues", Title: "List crash and ANR issues", Mode: toolRead, Command: []string{"vitals", "issues"},
		Desc:      "List the issues Google Play has grouped crashes and ANRs into, with the cause, location, report and user counts, and the version codes each was seen in.",
		Untrusted: "devices, in crash and ANR messages",
		Params: []toolParam{paramErrorType, paramVersions, paramPerceived, paramLookBack,
			str("order_by", "order-by", `Sort order: "errorReportCount desc" or "distinctUsers desc".`),
			str("filter", "filter", `Extra filter, e.g. apiLevel = 34.`),
			paramPaginate}},
	{Name: "vitals_reports", Title: "List error reports with stack traces", Mode: toolRead, Command: []string{"vitals", "reports"},
		Desc:      "List individual crash, ANR and non-fatal error reports, each with its stack trace, device, Android version and version code.",
		Untrusted: "devices, in error messages and stack traces",
		Params: []toolParam{
			str("issue_id", "issue-id", "Only reports of this issue, from vitals_issues."),
			paramErrorType, paramVersions, paramPerceived, paramLookBack,
			{Name: "page_size", Flag: "page-size", Type: typeInteger, Desc: "Reports to return, at most 100. Stack traces are long; ask for a few."},
			str("filter", "filter", `Extra filter, e.g. apiLevel = 34.`)}},
	{Name: "vitals_releases", Title: "Show active releases and version codes", Mode: toolRead, Command: []string{"vitals", "releases"},
		Desc: "Show each track's serving releases and the version codes in them, from the Reporting API. One request, no edit, and it does not use the small quota for listing releases. Shows no drafts, rollout fractions or review state; use releases_status for those."},
	{Name: "apps_list", Title: "List the apps the account can see", Mode: toolRead, Command: []string{"apps", "list"},
		Desc:   "List the apps the credentials can reach, with package names and titles, from the Reporting API. Needs no package. Use it to find a package name.",
		Params: []toolParam{paramPaginate}},
	{Name: "users_list", Title: "List Play Console users", Mode: toolRead, Command: []string{"users", "list"},
		Desc:   "List who has access to the Play Console developer account, with each user's account-wide permissions and per-app grants. Needs the Admin permission. Changing users is not offered as a tool.",
		Params: []toolParam{req(str("developer", "developer", "Developer account ID: the number after developers/ in the Play Console address."))}},
	{Name: "pricing_convert", Title: "Convert a price for every region", Mode: toolRead, Command: []string{"pricing", "convert"},
		Desc: "Ask Google Play what a price is in every region, at today's exchange rates and with each country's pricing patterns. Calculates only; changes nothing. Also reports the current regions version.",
		Params: []toolParam{
			req(str("price", "price", "Price before tax, as a decimal, e.g. 4.99.")),
			req(str("currency", "currency", "Three-letter currency code of the price, e.g. USD.")),
		}},
	{Name: "reports_list", Title: "List Play Console report files", Mode: toolRead, Command: []string{"reports", "list"},
		Desc: "List the monthly report files Play Console exports to the developer account's Cloud Storage bucket: installs, ratings, crashes, reviews, subscriptions, sales, earnings and others.",
		Params: []toolParam{
			str("bucket", "bucket", "Reports bucket, as a name or a gs:// URI, e.g. pubsite_prod_rev_01234567890987654321. Not needed if the profile has one (playship auth update --reports-bucket) or PLAYSHIP_REPORTS_BUCKET is set."),
			str("type", "type", "Report type: installs, ratings, crashes, store-performance, reviews, subscriptions, cancellations, retained-installers, buyers, sales, earnings, invoices or play-balance-krw."),
			str("month", "month", "Only reports for this month, YYYY-MM. Needs type."),
			paramPaginate,
		}},

	{Name: "metadata_lint", Title: "Check local store listing files", Mode: toolRead, Command: []string{"metadata", "lint"},
		Desc:      "Check local listing files offline without credentials or a package. Returns error and warning counts and issues with relative paths. Draft text is omitted. Check the counts even when this call succeeds.",
		Untrusted: "the authors of local file names",
		Params:    []toolParam{paramMetadataDir, paramImages, paramLanguages}},

	{Name: "metadata_diff", Title: "Preview store listing changes", Mode: toolRead, Command: []string{"metadata", "diff"},
		Desc:   "Compare local files with Google Play without uploading or staging changes. Returns changed field names and image counts without listing text. Images for new languages are pending until push creates the listing.",
		Params: []toolParam{paramMetadataDir, paramImages, paramLanguages, paramReadEdit}},

	// Reads Google Play, writes local files.
	{Name: "metadata_pull", Title: "Download the store listing to files", Mode: toolLocal, Command: []string{"metadata", "pull"},
		Desc:   "Download store listings into one local folder per language. Replaces text and, with images, the local images for the selected languages. Omitting languages selects every language on Google Play.",
		Params: []toolParam{req(str("dir", "dir", "Directory to write, e.g. metadata.")), paramImages, paramLanguages, paramReadEdit}},

	// Changing Google Play through an edit: dry run unless apply is set.
	{Name: "publish", Title: "Upload a build and release it", Mode: toolEdit, Command: []string{"publish"},
		Desc: "Upload one or more app bundles (or APKs) and release them on a track, in one atomic change.",
		Params: []toolParam{
			{Name: "aab", Flag: "aab", Type: typeArray, Desc: "Paths on this machine to .aab files; one path for a single build."},
			{Name: "apk", Flag: "apk", Type: typeArray, Desc: "Paths on this machine to .apk files, instead of aab."},
			req(paramTrack), paramStatus, paramRollout, paramCountry, paramRest, paramName, paramNotes,
			str("notes_dir", "notes-dir", "Directory of release notes: <language>.txt, <language>/changelogs/<versionCode>.txt or whatsnew-<language> files."),
			{Name: "mapping", Flag: "mapping", Type: typeArray, Desc: "R8/ProGuard mapping.txt paths, one per build, in the order of the builds."},
			{Name: "native_symbols", Flag: "native-symbols", Type: typeArray, Desc: "Native debug symbols .zip paths, one per build, in the order of the builds."},
			{Name: "retain_version_codes", Flag: "retain-version-code", Type: typeArray, Desc: "Version codes from earlier releases to keep in this release, e.g. a Wear or expansion-file APK."},
			{Name: "priority", Flag: "priority", Type: typeInteger, Desc: "In-app update priority, 0 to 5."},
		}},
	{Name: "releases_create", Title: "Release an uploaded build", Mode: toolEdit, Command: []string{"releases", "create"},
		Desc: "Create a release on a track from version codes Google Play already has.",
		Params: []toolParam{req(paramTrack),
			req(toolParam{Name: "version_codes", Flag: "version-code", Type: typeArray, Desc: "Version codes to include, as strings."}),
			paramStatus, paramRollout, paramCountry, paramRest, paramName, paramNotes}},
	{Name: "releases_promote", Title: "Promote a release to another track", Mode: toolEdit, Command: []string{"releases", "promote"},
		Desc: "Take a release from one track and create it on another, for example from internal to production. The source track is unchanged.",
		Params: []toolParam{req(str("from", "from", "Source track.")), req(str("to", "to", "Destination track.")), paramVersion, paramStatus, paramRollout, paramCountry, paramRest, paramName, paramNotes,
			{Name: "priority", Flag: "priority", Type: typeInteger, Desc: "In-app update priority, 0 to 5. Default: the source release's."}}},
	{Name: "releases_rollout", Title: "Change a staged rollout", Mode: toolEdit, Command: []string{"releases", "rollout"},
		Desc: "Change the user fraction of the track's in-progress staged rollout, or add countries to one that is limited to countries. Give fraction, add_countries or both.",
		Params: []toolParam{req(paramTrack), {Name: "fraction", Flag: "fraction", Type: typeNumber, Desc: "New rollout fraction, greater than 0 and less than 1."},
			{Name: "add_countries", Flag: "add-country", Type: typeArray, Desc: "Two-letter country codes to add. They cannot be removed later."},
			{Name: "add_rest_of_world", Flag: "add-rest-of-world", Type: typeBoolean, Desc: "Add the countries Play Console groups as rest of world."},
			paramVersion}},
	{Name: "releases_halt", Title: "Halt a release", Mode: toolEdit, Command: []string{"releases", "halt"},
		Desc: "Stop serving a release to new users. Users who already have the build keep it.", Params: []toolParam{req(paramTrack), paramVersion}},
	{Name: "releases_resume", Title: "Resume a halted release", Mode: toolEdit, Command: []string{"releases", "resume"},
		Desc:   "Resume the track's halted release, at its previous rollout fraction unless fraction is given.",
		Params: []toolParam{req(paramTrack), {Name: "fraction", Flag: "fraction", Type: typeNumber, Desc: "Resume at this rollout fraction."}, paramVersion}},
	{Name: "releases_complete", Title: "Roll a release out to everyone", Mode: toolEdit, Command: []string{"releases", "complete"},
		Desc: "Complete the track's staged rollout, or roll out a draft or halted release, to all users. This also ends a limit to countries.", Params: []toolParam{req(paramTrack), paramVersion}},
	{Name: "listings_update", Title: "Update a store listing", Mode: toolEdit, Command: []string{"listings", "update"},
		Desc: "Update fields of one language's store listing. Fields that are not passed keep their current value. A language the app has no listing in is created, and then needs all of title, short_description and full_description.",
		Params: []toolParam{req(paramLanguage),
			str("title", "title", "App title."),
			str("short_description", "short-description", "Short description."),
			str("full_description", "full-description", "Full description."),
			str("video", "video", "Promo YouTube video URL.")}},
	{Name: "metadata_push", Title: "Upload the store listing from files", Mode: toolEdit, Command: []string{"metadata", "push"},
		Desc:   "Upload the store listing found in a directory on this machine. Only fields and image types that have files are changed; with images, files are compared with Google Play by hash and only changed image types are replaced.",
		Params: []toolParam{paramMetadataDir, paramImages, paramLanguages}},
	{Name: "images_upload", Title: "Upload store images", Mode: toolEdit, Command: []string{"images", "upload"},
		Desc: "Upload images of one type for one language, in the order given.",
		Params: []toolParam{req(paramLanguage), req(paramImgType),
			req(toolParam{Name: "files", Flag: "file", Type: typeArray, Desc: "Paths on this machine to the image files, in upload order."}),
			{Name: "replace", Flag: "replace", Type: typeBoolean, Desc: "Delete the existing images of this type first, so the listing ends up with exactly these files."}}},

	// Changing Google Play immediately; there is no dry run for these.
	{Name: "reviews_reply", Title: "Reply to a review", Mode: toolImmediate, Command: []string{"reviews", "reply"},
		Desc:   "Post a public reply to a user review, or replace the existing reply. The reply is visible on Google Play at once.",
		Params: []toolParam{req(str("review_id", "review-id", "Review ID, from reviews_list.")), req(str("text", "text", "Reply text, at most about 350 characters."))}},
}
