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
	// Access marks errors that really are about who is calling:
	// credentials, permissions or account setup. Only these count as
	// permission errors; every other entry is about what was sent, whatever
	// status Google gave it.
	Access bool
}

// Hint is the text shown under the error.
func (k KnownError) Hint() string { return k.Cause + " " + k.Fix }

const sourceLive = "live"

// Several refusals have the same cause and the same way out.
const (
	declarationCause = "A declaration under Policy > App content in Play Console is missing, or says something the build contradicts. This is not a problem with the credentials, although Google reports it with the status PERMISSION_DENIED and the message may mention permissions."
	declarationFix   = "Complete or correct the declaration in Play Console, then run the command again. Uploading the same build by hand in Play Console shows the exact form that is missing. If the declaration looks complete, check whether a library added the permission to the merged manifest."
	signingFix       = "Build a release variant signed with your upload key and upload that. `keytool -printcert -jarfile <file>` shows which certificate signed a file."
)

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
	{
		Title:   "Bundle not signed",
		Match:   []string{"bundles must be signed"},
		Example: "All uploaded bundles must be signed. Please sign the bundle using jarsigner.",
		Cause:   "The app bundle has no signature: the release build has no signing configuration. This is not a problem with the credentials, although Google reports it with the status PERMISSION_DENIED.",
		Fix:     signingFix,
		Source:  "https://github.com/fastlane/fastlane/issues/29858",
	},
	{
		Title:   "Signed with the debug key",
		Match:   []string{"signed in debug mode"},
		Example: "APK has been signed in debug mode.",
		Cause:   "The file was signed with the debug keystore, which Google Play does not accept. Usually a debug variant was built, or the release variant has no signing configuration of its own.",
		Fix:     signingFix,
		Source:  "https://github.com/fastlane/fastlane/issues/21126",
	},
	{
		Title:   "Signature invalid or missing",
		Match:   []string{"signature is invalid or does not exist"},
		Example: "APK signature is invalid or does not exist. Error from apksigner: ERROR: JAR_SIG_NO_SIGNATURES: No JAR signatures",
		Cause:   "The file is unsigned, or signed in a way Google Play cannot verify. The text after \"Error from apksigner\" names what the verifier found.",
		Fix:     signingFix,
		Source:  "https://github.com/Triple-T/gradle-play-publisher/issues/700",
	},
	{
		Title:   "Signed with the wrong key",
		Match:   []string{"signed with the wrong key", "not been signed with the upload certificate", "signed with a different certificate"},
		Example: "The Android App Bundle was signed with the wrong key. Found: SHA1: 7A:44:..., expected: SHA1: BA:F5:00:5F:0F:06:...",
		Cause:   "The build was signed with a different key from the one registered for this app. \"Expected\" is the upload key Play Console knows; \"found\" is the key the build was signed with, often another keystore on the build machine. This is not a problem with the credentials.",
		Fix:     "Sign with the upload key shown under App integrity in Play Console. " + signingFix,
		Source:  "https://github.com/Triple-T/gradle-play-publisher/issues/896",
	},
	{
		Title:   "Play App Signing not set up",
		Match:   []string{"must be enrolled in play signing"},
		Example: "For uploading an AppBundle you must be enrolled in Play Signing.",
		Cause:   "App bundles need Play App Signing, and this app has not been enrolled in it.",
		Fix:     "Enrol the app under App integrity in Play Console, then upload again.",
		Source:  "https://github.com/Triple-T/gradle-play-publisher/issues/700",
	},
	{
		Title:   "APK uploaded where a bundle is required",
		Match:   []string{"apks are not allowed for this application"},
		Example: "APKs are not allowed for this application.",
		Cause:   "This app must be published as an Android App Bundle; Google Play does not take APKs for it.",
		Fix:     "Build an .aab and upload it with --aab.",
		Source:  "https://github.com/fastlane/fastlane/issues/19831",
	},
	{
		Title:   "Build has another package name",
		Match:   []string{"has the wrong package name"},
		Example: "APK has the wrong package name.",
		Cause:   "The applicationId inside the build is not the package the command was run for. A build flavour that adds a suffix is a common reason.",
		Fix:     "Upload the variant whose applicationId matches --package, or pass the package the build really has.",
		Source:  "https://github.com/bitrise-steplib/steps-google-play-deploy/issues/113",
	},
	{
		Title:   "Internal app sharing terms not accepted",
		Match:   []string{"tos_not_accepted"},
		Example: "UploadException: TOS_NOT_ACCEPTED [[]] (com.example.app)",
		Cause:   "Internal app sharing has terms of service of its own, separate from the developer agreement, and nobody on this developer account has accepted them yet. Google Play checks this only after receiving the whole file, and the API has no way to ask beforehand.",
		Fix:     "An account owner opens Internal app sharing in Play Console (under Setup in the app's menu) and accepts the terms once; then run the upload again.",
		Source:  sourceLive,
	},
	{
		Title:   "Upload still being processed",
		Match:   []string{"uploads are not completed yet"},
		Example: "Some of the Android App Bundle uploads are not completed yet.",
		Cause:   "The change was committed while Google Play was still processing an uploaded bundle.",
		Fix:     "Wait a minute and run the command again.",
		Source:  "https://github.com/fastlane/fastlane/issues/21126",
	},
	{
		Title:   "Target API level too low",
		Match:   []string{"target sdk of artifact is too low"},
		Example: "Target SDK of artifact is too low: 148.",
		Cause:   "The build targets an Android API level below the minimum Google Play currently requires. The number in the message is the build's version code, not an API level. This is not a problem with the credentials, although Google reports it with the status PERMISSION_DENIED.",
		Fix:     "Raise targetSdk to the level Play Console asks for, rebuild and upload again.",
		Source:  "https://github.com/bitrise-steplib/steps-google-play-deploy/issues/180",
	},

	// Releases and rollouts.
	{
		Title:   "App never published",
		Match:   []string{"may be created on draft app", "not permitted on draft app"},
		Example: "Only releases with status draft may be created on draft app.",
		Cause:   "The app is still a draft in Play Console: its setup is unfinished or it has never been published. Until then the API only accepts draft releases.",
		Fix:     "Pass --status draft and roll the release out in Play Console, or finish the app's setup and publish its first release there. After that other statuses work.",
		Source:  "https://github.com/bitrise-steplib/steps-google-play-deploy/issues/90",
	},
	{
		Title:   "No existing user could upgrade",
		Match:   []string{"does not allow any existing users to upgrade"},
		Example: "You cannot rollout this release because it does not allow any existing users to upgrade to the newly added APKs.",
		Cause:   "No device that has the app would receive this build. Usually its version code is lower than the one the track already serves, or the build is for another kind of device than the track. This is not a problem with the credentials.",
		Fix:     "Release a build with a higher version code than the track has (`playship tracks list` shows it), on the track for its device type.",
		Source:  "https://github.com/Triple-T/gradle-play-publisher/issues/1060",
	},
	{
		Title:   "Changes must be sent for review by hand",
		Match:   []string{"changes cannot be sent for review automatically"},
		Example: "Changes cannot be sent for review automatically. Please set the query parameter changesNotSentForReview to true. Once committed, the changes in this edit can be sent for review from the Google Play Console UI.",
		Cause:   "Google Play will not send this app's changes for review by itself. That happens after an update was rejected, or while other changes wait in Publishing overview.",
		Fix:     "Run the command again with --changes-not-sent-for-review, then open Publishing overview in Play Console and send the changes for review.",
		Source:  "https://github.com/Triple-T/gradle-play-publisher/issues/956",
	},
	{
		Title:   "Changes are sent for review automatically",
		Match:   []string{"changesnotsentforreview must not be set"},
		Example: "Changes are sent for review automatically. The query parameter changesNotSentForReview must not be set.",
		Cause:   "This app's changes go to review as soon as they are committed, so Google Play refuses a commit that asks to hold them back.",
		Fix:     "Run the command again without --changes-not-sent-for-review.",
		Source:  "https://github.com/Triple-T/gradle-play-publisher/issues/970",
	},
	{
		Title:   "Changes already in review",
		Match:   []string{"already have changes in review"},
		Example: "You already have changes in review. Cancel this review or wait for it to complete before you try again. See https://developers.google.com/android-publisher/api-ref/rest/v3/applications.tracks.releases",
		Cause:   "Earlier changes are still in review, and the command was run with --error-if-in-review, which refuses to cancel that review.",
		Fix:     "Wait for the review to finish (`playship releases wait`), or run the command without --error-if-in-review to replace the changes in review.",
		Source:  "https://developers.google.com/android-publisher/api-ref/rest/v3/edits/commit",
	},
	{
		Title:   "First release on a track cannot be staged",
		Match:   []string{"first release on a track cannot be staged"},
		Example: "The first release on a track cannot be staged",
		Cause:   "A track that has never had a release cannot start with a staged rollout: its first release has to go to everyone.",
		Fix:     "Release to everyone on this track first (drop --rollout). Later releases on the track can be staged.",
		Source:  sourceLive,
	},
	{
		Title:   "Rollout limited to a country the app is not in",
		Match:   []string{"cannot target countries not targeted by app"},
		Example: "Staged rollout cannot target countries not targeted by app: ZZ.",
		Cause:   "The rollout is limited to a country in which the app is not available, or the code is not a country.",
		Fix:     "`playship tracks availability --track production` lists the countries you can use. To make the app available in another one, change its countries in Play Console.",
		Source:  sourceLive,
	},
	{
		Title:   "Country limit outside a staged production rollout",
		Match:   []string{"country targeting is only supported"},
		Example: "Country targeting is only supported for staged releases.",
		Cause:   "Only a staged rollout on the production track can be limited to countries, not a draft or a completed release, and not one on a testing track.",
		Fix:     "Use --country together with --rollout and --track production, or leave --country out. The countries of a testing track are set in Play Console.",
		Source:  sourceLive,
	},
	{
		Title:   "Staged rollout without a fraction",
		Match:   []string{"in_progress release must have fraction", "halted release must have fraction"},
		Example: "IN_PROGRESS release must have fraction",
		Cause:   "A release with status inProgress or halted is a staged rollout and needs to know what share of users gets it.",
		Fix:     "Pass --rollout with a fraction such as 0.1, or use status completed to release to everyone.",
		Source:  sourceLive,
	},
	{
		Title:   "Rollout fraction on a release that cannot have one",
		Match:   []string{"completed release must not have fraction", "draft release must not have fraction"},
		Example: "COMPLETED release must not have fraction",
		Cause:   "A completed release goes to everyone and a draft goes to nobody, so neither can carry a rollout fraction.",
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
		Fix:     "Shorten the notes for the language named in the message. For files, run playship releases lint-notes --notes-dir DIR before uploading again. Pass --version-code for numbered changelogs.",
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
	{
		Title:   "Unknown APK",
		Match:   []string{"apk not found"},
		Example: "Apk not found: 21.",
		Cause:   "The app has no APK with this version code. A version code built from an app bundle is not an uploaded APK, so APK features such as expansion files do not apply to it.",
		Fix:     "Run `playship apks list` to see the APKs uploaded for the app.",
		Source:  sourceLive,
	},
	{
		Title:   "Form factor not turned on",
		Match:   []string{"is not configured. configure this form factor"},
		Example: "Form factor 'wear' is not configured. Configure this form factor in 'Advanced settings' page on Play Console.",
		Cause:   "The app has no release tracks for this kind of device yet, so no testing track can be added for it.",
		Fix:     "Add the form factor under Advanced settings in Play Console, then run the command again.",
		Source:  sourceLive,
	},
	{
		Title:   "Not a Google Group",
		Match:   []string{"invalid google groups"},
		Example: "Invalid Google Groups: [playship-check@googlegroups.com].",
		Cause:   "Google Play found no Google Group with this address. Testers can only be set as groups; the address of a person is not one.",
		Fix:     "Check the address, or create the group at groups.google.com first. Lists of single email addresses can only be edited in Play Console.",
		Source:  sourceLive,
	},

	// Store listing.
	{
		Title:   "Too few screenshots",
		Match:   []string{"too few screenshots"},
		Example: "This app has too few screenshots for language en-CA.",
		Cause:   "The change would leave the listing with fewer screenshots than Google Play requires, for example after deleting all of them. This is not a permission problem, although Google reports it with the status PERMISSION_DENIED.",
		Fix:     "To swap screenshots, use `playship images upload --replace`, which deletes and uploads in one change.",
		Source:  sourceLive,
	},
	{
		Title:   "Listing incomplete",
		Match:   []string{"this app has no short description", "this app has no full description", "this app has no title"},
		Example: "This app has no short description (promotional text) for language fr-CA.",
		Cause:   "A listing needs a title, a short description and a full description in each of its languages, and one is missing. This is not a permission problem, although Google reports it with the status PERMISSION_DENIED.",
		Fix:     "Pass all three when adding a language: `playship listings update --language <tag> --title ... --short-description ... --full-description ...`.",
		Source:  sourceLive,
	},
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

	// Declarations in Play Console. Google reports these as 403, and some
	// mention permissions, but none is about the credentials.
	{
		Title:   "Declaration missing in Play Console",
		Match:   []string{"you must let us know whether your app"},
		Example: "You must let us know whether your app uses any Foreground Service permissions.",
		Cause:   declarationCause,
		Fix:     declarationFix,
		Source:  "https://github.com/yasserstudio/gpc/issues/101",
	},
	{
		Title:   "Permissions not declared in Play Console",
		Match:   []string{"missing from permission declaration"},
		Example: "Release artifacts require permissions that are missing from permission declaration.",
		Cause:   declarationCause,
		Fix:     declarationFix,
		Source:  "https://github.com/bitrise-steplib/steps-google-play-deploy/issues/107",
	},
	{
		Title:   "Advertising ID declaration does not match the build",
		Match:   []string{"advertising id declaration"},
		Example: "This release includes the com.google.android.gms.permission.AD_ID permission but your declaration on Play Console says your app doesn't use advertising ID. You must update your advertising ID declaration.",
		Cause:   declarationCause,
		Fix:     declarationFix,
		Source:  "https://github.com/bitrise-steplib/steps-google-play-deploy/issues/141",
	},
	{
		Title:   "Photo and video permissions not explained",
		Match:   []string{"required to tell google play about"},
		Example: "All developers requesting access to the photo and video permissions are required to tell Google Play about the core functionality of their app",
		Cause:   declarationCause,
		Fix:     declarationFix,
		Source:  "https://github.com/fastlane/fastlane/issues/29512",
	},

	// Access: who is calling, and whether the app exists for them.
	{
		Title:   "API not enabled in the Google Cloud project",
		Match:   []string{"has not been used in project"},
		Example: "Access Not Configured. Google Play Developer API has not been used in project 141409347850 before or it is disabled. Enable it by visiting https://console.developers.google.com/apis/api/androidpublisher.googleapis.com/overview?project=141409347850 then retry. If you enabled this API recently, wait a few minutes for the action to propagate to our systems and retry.",
		Cause:   "The API named in the message is switched off in the Google Cloud project the credentials belong to. That is the project in the key file, which may not be the one open in your browser. Android vitals use a second API, the Google Play Developer Reporting API, which is enabled separately.",
		Fix:     "Open the link in the message, enable the API, wait a few minutes and try again.",
		Source:  "https://github.com/bitrise-steplib/steps-google-play-deploy/issues/82",
		Access:  true,
	},
	{
		Title:   "Account may not see this",
		Match:   []string{"permission to access this object"},
		Example: "You do not have permission to access this object",
		Cause:   "The account is not allowed to see what was asked for. Google Play answered this when an account without the Admin permission listed the users of a developer account: seeing or changing users and their access needs Admin.",
		Fix:     "For `playship users` and `playship grants`, use an account that has the Admin permission in Play Console, and check that --developer is the ID of the developer account it belongs to. For anything else, check the account's access under Users and permissions.",
		Source:  sourceLive,
		Access:  true,
	},
	{
		Title:   "Account has no access",
		Match:   []string{"caller does not have permission"},
		Example: "The caller does not have permission",
		Cause:   "Google Play does not let this account do this to this app. Google Play answered this when an account that may release to testing tracks, but not to production, rehearsed a production release; the same release on a testing track was accepted. It also refused every change to products, subscriptions and prices, and the price calculation, in an app never published to production, until the account had \"Edit and delete draft apps\" for it as well as \"Manage store presence\". In other reports the cause was one of: the service account was never invited under Users and permissions in Play Console, it was invited without access to this app, the key belongs to another service account than intended, or the package name is wrong or belongs to another developer account.",
		Fix:     "If testing tracks work and production does not, grant the account \"Release to production, exclude devices, and use Play App Signing\" for this app under Users and permissions in Play Console; when tested, the next command was accepted within a minute. Products, subscriptions and prices need \"Manage store presence\", and in an app that was never published to production also \"Edit and delete draft apps\". Otherwise run `playship auth status` to see which account and package are in use, and check that account's access to this app there (releases to production, releases to testing tracks, store presence and reviews are granted separately). New invitations and permissions can take a while to take effect: often a minute, once more than half an hour.",
		Source:  "https://github.com/Triple-T/gradle-play-publisher/issues/933",
		Access:  true,
	},
	{
		Title:   "Account lacks a permission",
		Match:   []string{"insufficient permissions to perform"},
		Example: "The current user has insufficient permissions to perform the requested operation.",
		Cause:   "The account can see the app but lacks the permission for this action. Releasing to production, releasing to testing tracks, store presence, reviews and financial data each have a permission of their own. Orders and purchases need \"View financial data\", and refunds \"Manage orders and subscriptions\"; in one report even a draft on the production track needed \"Release to production\". When tested, \"View financial data\" for the app alone was enough to look up orders and list voided purchases, but Google Play went on refusing for a few minutes after it was granted.",
		Fix:     "In Play Console open Users and permissions, find the service account's email, and grant the permission this action needs. If it was granted a moment ago, wait a few minutes and try again.",
		Source:  sourceLive,
		Access:  true,
	},
	{
		Title:   "Order not found",
		Match:   []string{"order(s) were not found"},
		Example: "The following order(s) were not found: GPA.0000-0000-0000-00000.",
		Cause:   "This app has no order with that ID. Google Play answers this only to an account that may see orders, so it is not a permission problem.",
		Fix:     "Check the order ID against Order management in Play Console or the buyer's receipt: it starts with GPA. and is followed by groups of digits. Check that the package is the app the order was placed in.",
		Source:  sourceLive,
	},
	{
		Title:   "External transaction not found",
		Match:   []string{"transaction not found for id"},
		Example: "Transaction not found for id: order-1001",
		Cause:   "No external transaction with that ID has been reported for this app. If a report was sent and no answer came back, Google Play has no record of it so far.",
		Fix:     "Check the ID: it is the developer's own, the one given to --transaction-id when the payment was reported, not an order ID or a refund ID. Check that the package is the app the payment was made in.",
		Source:  sourceLive,
	},
	{
		Title:   "Package not found",
		Match:   []string{"package not found:", "no application was found for the given package name"},
		Example: "Package not found: x.y.z.",
		Cause:   "Google Play has no app with this package name that the account can reach. Either the name is wrong (a build flavour's suffix is a common reason), the app was never created in Play Console, or it belongs to another developer account.",
		Fix:     "Check the package name. The app must already exist in Play Console, and its first build must be uploaded there before the API can manage it.",
		Source:  "https://github.com/Triple-T/gradle-play-publisher/issues/979",
	},

	// Reports in Cloud Storage.
	{
		Title:   "Reports bucket not found",
		Match:   []string{"specified bucket does not exist"},
		Example: "The specified bucket does not exist.",
		Cause:   "There is no Cloud Storage bucket with the name given to --bucket. Each developer account has its own reports bucket, named pubsite_prod_ or pubsite_prod_rev_ followed by a number.",
		Fix:     "In Play Console open Download reports, pick any report and click \"Copy Cloud Storage URI\", then pass that to --bucket.",
		Source:  sourceLive,
	},
	{
		Title:   "No access to the reports bucket",
		Match:   []string{"access to the google cloud storage"},
		Example: "ci@project.iam.gserviceaccount.com does not have storage.objects.list access to the Google Cloud Storage bucket. Permission 'storage.objects.list' denied on resource '//storage.googleapis.com/projects/_/buckets/pubsite_prod_1234567890123456789' (or it may not exist).",
		Cause:   "The account may not read the reports bucket. Access to it follows Play Console's permissions: \"View app information and download bulk reports\" for statistics and reviews, and \"View financial data\" for sales, earnings and subscription reports. Google gives the same answer for a bucket that does not exist, and for a while after the permission is granted: when tested, the bucket still refused the account on the day of the grant and could be read two days later. The account and bucket in the example are placeholders.",
		Fix:     "In Play Console open Users and permissions and give the account those permissions for the developer account, then check the bucket name against the Cloud Storage URI that Download reports shows. If the permission is new, try again the next day.",
		Source:  sourceLive,
		Access:  true,
	},

	// Android vitals.
	{
		Title:   "Vitals metric limited to games",
		Match:   []string{"only accessible to games"},
		Example: "slowRenderingRateMetricSet resource is only accessible to games",
		Cause:   "Google Play only has this metric for apps in a games category. This is not a permission problem, although Google reports it with the status PERMISSION_DENIED.",
		Fix:     "Use another vitals command; this one has no data for the app.",
		Source:  sourceLive,
	},
	{
		Title:   "Vitals metrics that cannot be combined",
		Match:   []string{"do not match any possible combination"},
		Example: "The requested metrics, dimensions and aggregation_period do not match any possible combination.",
		Cause:   "This set of metrics and dimensions does not exist for the chosen period. Hourly data, for example, has no 7-day or 28-day averages. The rest of Google's message lists the combinations it accepts.",
		Fix:     "Pick metrics and dimensions from one of the combinations in the message, or drop --metric to use the defaults.",
		Source:  sourceLive,
	},

	// Refusals that say nothing.
	{
		Title:   "Precondition check failed",
		Match:   []string{"precondition check failed"},
		Example: "Precondition check failed.",
		Cause:   "Google Play refused without saying why. In reports of this message the cause was a release to production on an app that had never been released on any track, or an edit made stale by a change in Play Console or by another edit.",
		Fix:     "Run the command again once. If it still fails, make the same change by hand in Play Console, which shows the real reason.",
		Source:  "https://github.com/r0adkll/upload-google-play/issues/239",
	},
	{
		Title:   "Internal error",
		Match:   []string{"internal error encountered"},
		Example: "Internal error encountered.",
		Cause:   "Google Play returned a server error. It is often temporary. It is also how Google Play answers some changes it does not allow, with no reason given: reports include a completed release on an app that was never published, a production change by an account without \"Release to production\", and halting a release when no earlier release can take over.",
		Fix:     "Try again in a few minutes. If it keeps failing, make the same change by hand in Play Console, which shows the real reason.",
		Source:  "https://github.com/Triple-T/gradle-play-publisher/issues/758",
	},

	// Limits.
	{
		Title:   "Release listing quota",
		Match:   []string{"listing releases quota exceeded"},
		Example: "Listing releases quota exceeded.",
		Cause:   "Listing a track's releases has a small quota of its own, shared by every track of the app. It is smaller than it sounds: in one run eight calls in about ten minutes used it up, and reading three tracks one after another was enough to hit it. This is not a permission problem, although Google reports it with the status PERMISSION_DENIED.",
		Fix:     "Wait several minutes. Read one track when you need its review state, not every track. Use `playship releases wait`, which paces itself, instead of calling `playship releases status` in a loop; `playship tracks list` shows every track's releases without using this quota, though not their review state.",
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
