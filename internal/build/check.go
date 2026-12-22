package build

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Google Play's requirements. Each has a page that says when it changes;
// "Google Play's rules for builds" in docs/RELEASING.md lists them.
const (
	// https://developer.android.com/studio/publish/versioning
	maxVersionCode = 2_100_000_000

	// https://developer.android.com/guide/practices/page-sizes
	pageSizeFromTarget = 35
	pageSizeDeadline   = "1 February 2027"
)

// requiredTargetSDK is the level new apps and updates must target since
// 31 August 2026.
// https://developer.android.com/google/play/requirements/target-sdk
var requiredTargetSDK = map[string]int64{
	Mobile:     36,
	Wear:       35,
	Automotive: 35,
	TV:         34,
	XR:         34,
}

// A key that signs an app must be valid beyond this day.
// https://developer.android.com/studio/publish/app-signing
var certificateMinimum = time.Date(2033, time.October, 23, 0, 0, 0, 0, time.UTC)

// https://developer.android.com/build/configure-app-module
var applicationID = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9_]*(\.[a-zA-Z][a-zA-Z0-9_]*)+$`)

// formFactors are the features that make Google Play offer a build only to
// one kind of device. A build that declares one as not required also runs on
// phones, and has to meet the level for those.
var formFactors = map[string]string{
	"android.hardware.type.watch":      Wear,
	"android.software.leanback":        TV,
	"android.hardware.type.automotive": Automotive,
	"android.software.xr.api.spatial":  XR,
	"android.software.xr.api.openxr":   XR,
}

func (r *Report) add(severity, path, code, format string, args ...any) {
	if severity == "error" {
		r.Errors++
	} else {
		r.Warnings++
	}
	r.Issues = append(r.Issues, Issue{Path: path, Severity: severity, Code: code, Message: fmt.Sprintf(format, args...)})
}

func (c *contents) check(opts Options) Report {
	r := Report{
		Type:          c.kind,
		ApplicationID: c.manifest.root.attrs["package"].text,
		VersionCode:   c.manifest.root.attrs["android:versionCode"].number,
		VersionName:   c.manifest.root.attrs["android:versionName"].text,
		FormFactor:    c.formFactor(),
		ABIs:          c.abis,
		Certificate:   c.certificate,
		Issues:        []Issue{},
	}
	c.checkIdentity(&r, opts)
	c.checkApplication(&r)
	c.checkSDK(&r, opts)
	c.checkLibraries(&r)
	c.checkCertificate(&r, opts)
	return r
}

func (c *contents) checkIdentity(r *Report, opts Options) {
	switch {
	case !applicationID.MatchString(r.ApplicationID):
		r.add("error", c.manifestPath, "invalid_application_id", "Use an application ID with two or more parts, such as com.example.app.")
	case opts.Package != "" && r.ApplicationID != opts.Package:
		r.add("error", c.manifestPath, "wrong_package", "The application ID is %s, not %s.", r.ApplicationID, opts.Package)
	}
	major := c.manifest.root.attrs["android:versionCodeMajor"].number
	switch {
	case r.VersionCode == nil || *r.VersionCode < 1:
		r.add("error", c.manifestPath, "invalid_version_code", "Set versionCode to a whole number from 1 to %d.", maxVersionCode)
	case *r.VersionCode > maxVersionCode || (major != nil && *major != 0):
		r.add("error", c.manifestPath, "version_code_too_high", "versionCode is above %d, the highest Google Play allows.", maxVersionCode)
	}
}

func (c *contents) checkApplication(r *Report) {
	attrs := c.manifest.child("application").attrs
	for _, flag := range []struct{ name, code, message string }{
		{"debuggable", "debuggable", "Debuggable builds are for internal app sharing only. Build a release."},
		{"testOnly", "test_only", "Marked testOnly, which cannot be published. Build a release."},
	} {
		value, ok := attrs["android:"+flag.name]
		switch {
		case !ok:
		case value.boolean == nil:
			r.add("warning", c.manifestPath, "unresolved_value", "%s is set by a resource, which is not checked.", flag.name)
		case *value.boolean:
			r.add("error", c.manifestPath, flag.code, "%s", flag.message)
		}
	}
}

func (c *contents) formFactor() string {
	for _, e := range c.manifest.children {
		if e.name != "uses-feature" {
			continue
		}
		factor, ok := formFactors[e.attrs["android:name"].text]
		required := e.attrs["android:required"].boolean
		if ok && (required == nil || *required) {
			return factor
		}
	}
	return Mobile
}

func (c *contents) checkSDK(r *Report, opts Options) {
	attrs := c.manifest.child("uses-sdk").attrs
	r.MinSDK = attrs["android:minSdkVersion"].number
	target, ok := attrs["android:targetSdkVersion"]
	if !ok {
		// The platform's own rule for a manifest that does not say.
		target = attrs["android:minSdkVersion"]
	}
	r.TargetSDK = target.number

	required := requiredTargetSDK[r.FormFactor]
	source := "Google Play requires"
	if opts.MinTargetSDK > 0 {
		required, source = int64(opts.MinTargetSDK), "--min-target-sdk asks for"
	}
	switch {
	case target.text == "":
		r.add("error", c.manifestPath, "target_sdk_too_low", "Does not set targetSdkVersion. %s %d or higher.", source, required)
	case target.number == nil:
		r.add("warning", c.manifestPath, "unresolved_value", "targetSdkVersion is %s, not an API level number.", target.text)
	case *target.number < required:
		r.add("error", c.manifestPath, "target_sdk_too_low", "Targets API level %d. %s %d or higher.", *target.number, source, required)
	}
}

func (c *contents) checkLibraries(r *Report) {
	c.check64Bit(r)
	// A preview build has a codename for a target, and is newer than this.
	if r.TargetSDK != nil && *r.TargetSDK < pageSizeFromTarget {
		return
	}
	for _, lib := range c.libraries {
		switch {
		case lib.err != nil:
			r.add("warning", lib.path, "unreadable_library", "Cannot read this library's segments, so page sizes are not checked.")
		case !lib.support.loadAligned:
			r.add("warning", lib.path, "page_size_segments", "Not built for 16 KB pages. Updates need it from %s.", pageSizeDeadline)
		case !lib.support.relroAligned:
			r.add("warning", lib.path, "page_size_relro", "RELRO shares a 16 KB page with writable data, which can crash the app.")
		}
		if lib.misaligned {
			r.add("warning", lib.path, "page_size_zip", "Not at a 16 KB boundary in the APK. Updates need it from %s.", pageSizeDeadline)
		}
	}
	if len(c.libraries) > 0 && c.smallAlignment {
		r.add("warning", bundleConfig, "page_size_zip", "APKs will align libraries to 4 KB, not 16 KB. Build with AGP 8.5.1 or later.")
	}
}

// https://developer.android.com/google/play/requirements/64-bit
func (c *contents) check64Bit(r *Report) {
	// Builds that never reach Android 9 (API level 28) are exempt.
	if limit := c.manifest.child("uses-sdk").attrs["android:maxSdkVersion"].number; limit != nil && *limit < 28 {
		return
	}
	severity := "error"
	if c.kind == APK {
		// The rule is for a release, and another APK in it may have them.
		severity = "warning"
	}
	for _, pair := range [][2]string{{"armeabi", "arm64-v8a"}, {"armeabi-v7a", "arm64-v8a"}, {"x86", "x86_64"}} {
		if slices.Contains(c.abis, pair[0]) && !slices.Contains(c.abis, pair[1]) {
			r.add(severity, c.name, "missing_64_bit", "Has native libraries for %s but none for %s.", pair[0], pair[1])
		}
	}
}

func (c *contents) checkCertificate(r *Report, opts Options) {
	cert := c.certificate
	switch {
	case c.certificateErr != nil:
		r.add("error", c.name, "unreadable_signature", "Cannot read the signature. Sign the build again.")
		return
	case cert == nil:
		r.add("error", c.name, "unsigned", "Not signed. Sign it with your upload key.")
		return
	}
	if opts.CertificateSHA256 != "" && cert.SHA256 != opts.CertificateSHA256 {
		r.add("error", c.name, "wrong_certificate", "Signed with a different certificate than --certificate-sha256.")
	}
	if cert.parsed == nil {
		r.add("warning", c.name, "unreadable_certificate", "Cannot read the certificate, so its expiry is not checked.")
		return
	}
	if strings.EqualFold(cert.parsed.Subject.CommonName, "Android Debug") {
		r.add("error", c.name, "debug_certificate", "Signed with a debug key. Sign it with your upload key.")
		return
	}
	if expiry := cert.parsed.NotAfter; expiry.Before(certificateMinimum) {
		// Google signs what users install from a bundle, so the date of an
		// upload key matters less than that of an app signing key.
		severity := "warning"
		if c.kind == APK {
			severity = "error"
		}
		r.add(severity, c.name, "certificate_expires", "The certificate ends on %s. Google asks for after 22 October 2033.", expiry.UTC().Format("2 January 2006"))
	}
}
