package cli

import (
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/dtkachuk28/playship/internal/build"
	"github.com/dtkachuk28/playship/internal/metadata"
	"github.com/dtkachuk28/playship/internal/output"
)

var errBuildLint = errors.New("build checks failed")

func newBuildsCmd(a *app) *cobra.Command {
	cmd := group("builds", "Check app bundles and APKs on this machine",
		`Check a build before uploading it. Nothing here contacts Google Play. To
see what is uploaded, use "playship bundles" and "playship apks".`)
	cmd.AddCommand(newBuildsLintCmd(a))
	return cmd
}

func newBuildsLintCmd(a *app) *cobra.Command {
	var aab, apk, certificate string
	var minTarget int
	var flags lintFlags
	cmd := &cobra.Command{
		Use:   "lint",
		Short: "Check an app bundle or APK offline before uploading it",
		Long: `Read an app bundle or APK on this machine and report what Google Play
would refuse or warn about. No Play account, network or Android SDK is
needed, and the file is not changed.

Errors:
  - an application ID that is invalid, or not the package in use
  - a version code that is missing or above 2100000000
  - a debuggable or testOnly build
  - a target API level below Google Play's requirement for new apps and
    updates on phones, Wear OS, Android TV, Automotive OS or Android XR
  - no signature, a debug key, or another certificate than the one given
  - 32-bit native libraries without their 64-bit counterparts (a warning
    for an APK, because another APK in the release may have them)

Warnings:
  - 64-bit native libraries that do not support 16 KB memory pages
  - an upload key that expires too early (an error for an APK)
  - a value the build takes from a resource, which is not followed

The package in use is the one other commands would get: --package,
PLAYSHIP_PACKAGE or the profile. Without one, the ID is only reported.

Google Play's requirements change over time, and each playship release
knows those of its day. Use --min-target-sdk to set another level, for
example for a private app, which is exempt.

Give --certificate-sha256 the fingerprint of your upload key certificate,
from the app signing page in Play Console, to catch a build signed with
the wrong key. The command reads which certificate a build names. It does
not verify the signature itself; use jarsigner or apksigner for that.

JSON includes the application ID, version, API levels, ABIs, certificate,
error and warning counts and an issues array. Exit 9 means errors were
found, or warnings with --strict. Exit 2 means invalid flags or a file
that is not a readable build. A clean report does not promise that Google
Play accepts the build: "playship publish --dry-run" asks it.`,
		Example: `  playship builds lint --aab app-release.aab
  playship builds lint --aab app-release.aab --package com.example.app --strict
  playship builds lint --apk app-release.apk --github-annotations -o json`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			kind, file, _, err := pickArtifact(aab, apk)
			if err != nil {
				return err
			}
			opts := build.Options{MinTargetSDK: minTarget}
			if cmd.Flags().Changed("min-target-sdk") && minTarget < 1 {
				return usagef("--min-target-sdk must be 1 or higher")
			}
			if cmd.Flags().Changed("certificate-sha256") {
				if opts.CertificateSHA256, err = build.ParseFingerprint(certificate); err != nil {
					return usagef("--certificate-sha256: %v", err)
				}
			}
			if opts.Package, err = a.configuredPackage(); err != nil {
				return err
			}
			format, limit := build.Bundle, int64(maxBundleBytes)
			if kind == "apk" {
				format, limit = build.APK, maxAPKBytes
			}
			input, err := openUpload(file, limit)
			if err != nil {
				return err
			}
			defer input.Close()
			report, err := build.Check(filepath.Base(file), format, input, input.size, opts)
			if err != nil {
				return usagef("cannot check %s: %v", filepath.Base(file), err)
			}
			if err := a.printLint(report, func() *output.TableData { return buildTable(report) }); err != nil {
				return err
			}
			if flags.githubAnnotations {
				if err := writeLintAnnotations(a.Err, "", buildAnnotations(report)); err != nil {
					return err
				}
			}
			return flags.result(report.Errors, report.Warnings, errBuildLint)
		},
	}
	cmd.Flags().StringVar(&aab, "aab", "", "path to the .aab file")
	cmd.Flags().StringVar(&apk, "apk", "", "path to the .apk file")
	cmd.Flags().StringVar(&certificate, "certificate-sha256", "", "SHA-256 fingerprint the signing certificate must have")
	cmd.Flags().IntVar(&minTarget, "min-target-sdk", 0, "lowest target API level to accept (default: Google Play's requirement)")
	flags.register(cmd)
	cmd.Flags().Lookup("strict").Usage = "also exit 9 for warnings"
	return cmd
}

// buildAnnotations has no file links: a build is not part of the checkout.
func buildAnnotations(report build.Report) metadata.LintReport {
	issues := make([]metadata.LintIssue, len(report.Issues))
	for i, issue := range report.Issues {
		issues[i] = metadata.LintIssue{Path: issue.Path, Severity: issue.Severity, Code: issue.Code, Message: issue.Message}
	}
	return metadata.LintReport{Issues: issues}
}

func buildTable(report build.Report) *output.TableData {
	table := &output.TableData{Headers: []string{"STATUS", "SUBJECT", "DETAILS"}}
	info := func(subject, details string) {
		if details != "" {
			table.Rows = append(table.Rows, []string{"info", subject, details})
		}
	}
	info("application ID", report.ApplicationID)
	version := report.VersionName
	if report.VersionCode != nil {
		version = strings.TrimSpace(fmt.Sprintf("%s (%d)", version, *report.VersionCode))
	}
	info("version", version)
	info("target API level", optionalInt(report.TargetSDK))
	info("minimum API level", optionalInt(report.MinSDK))
	info("form factor", report.FormFactor)
	info("native code", strings.Join(report.ABIs, ", "))
	if report.Certificate != nil {
		info("certificate SHA-256", report.Certificate.SHA256)
	}
	for _, issue := range report.Issues {
		table.Rows = append(table.Rows, []string{issue.Severity, lintPath(issue.Path), issue.Message})
	}
	if len(report.Issues) == 0 {
		table.Rows = append(table.Rows, []string{"ok", "checks", "No issues found."})
	}
	return table
}

func optionalInt(n *int64) string {
	if n == nil {
		return ""
	}
	return strconv.FormatInt(*n, 10)
}
