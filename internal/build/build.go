// Package build reads Android builds, app bundles and APKs, and checks them
// for problems Google Play would only report after an upload. It works
// offline and needs none of the Android SDK's tools.
package build

import (
	"archive/zip"
	"errors"
	"fmt"
	"io"
	"path"
	"slices"
	"strings"
)

// Kinds of build.
const (
	Bundle = "aab"
	APK    = "apk"
)

// Form factors with a target API level of their own on Google Play.
const (
	Mobile     = "mobile"
	Wear       = "wear"
	TV         = "tv"
	Automotive = "automotive"
	XR         = "xr"
)

const (
	bundleManifest = "base/manifest/AndroidManifest.xml"
	apkManifest    = "AndroidManifest.xml"
	bundleConfig   = "BundleConfig.pb"

	maxEntry = 32 << 20
)

// Report is what a build says about itself, and the problems found.
type Report struct {
	Type          string `json:"type"`
	ApplicationID string `json:"applicationId"`
	// VersionCode, MinSDK and TargetSDK are null when the manifest has no
	// number for them.
	VersionCode *int64       `json:"versionCode"`
	VersionName string       `json:"versionName"`
	MinSDK      *int64       `json:"minSdkVersion"`
	TargetSDK   *int64       `json:"targetSdkVersion"`
	FormFactor  string       `json:"formFactor"`
	ABIs        []string     `json:"abis"`
	Certificate *Certificate `json:"certificate"`
	Errors      int          `json:"errors"`
	Warnings    int          `json:"warnings"`
	Issues      []Issue      `json:"issues"`
}

// Issue is one problem. Path is a file inside the build, or the name of the
// build itself.
type Issue struct {
	Path     string `json:"path"`
	Severity string `json:"severity"`
	Code     string `json:"code"`
	Message  string `json:"message"`
}

// Options are what a build is expected to be. Zero values check nothing.
type Options struct {
	// Package is the application ID the build must have.
	Package string
	// MinTargetSDK replaces Google Play's target API level requirement.
	MinTargetSDK int
	// CertificateSHA256 is a fingerprint from ParseFingerprint.
	CertificateSHA256 string
}

// library is a native library for a 64-bit ABI.
type library struct {
	path    string
	support pageSupport
	err     error
	// misaligned means an APK stores the library uncompressed, but not at
	// a 16 KB boundary.
	misaligned bool
}

// contents is everything the checks need from a build.
type contents struct {
	name         string
	kind         string
	manifestPath string
	manifest     manifest
	abis         []string
	libraries    []library
	// smallAlignment means the bundle asks for APKs whose uncompressed
	// libraries are aligned to less than 16 KB.
	smallAlignment bool
	certificate    *Certificate
	certificateErr error
}

// Check reads the build called name and checks it. An error means that the
// file is not a build of this kind, or is damaged.
func Check(name, kind string, r io.ReaderAt, size int64, opts Options) (Report, error) {
	c, err := read(name, kind, r, size)
	if err != nil {
		return Report{}, err
	}
	return c.check(opts), nil
}

func read(name, kind string, r io.ReaderAt, size int64) (*contents, error) {
	archive, err := zip.NewReader(r, size)
	if err != nil {
		return nil, fmt.Errorf("not a readable ZIP archive: %w", err)
	}
	c := &contents{name: name, kind: kind, manifestPath: bundleManifest}
	parse := parseProtoManifest
	if kind == APK {
		c.manifestPath, parse = apkManifest, parseBinaryManifest
	}
	entries := make(map[string]*zip.File, len(archive.File))
	for _, f := range archive.File {
		if _, ok := entries[f.Name]; !ok {
			entries[f.Name] = f
		}
	}
	entry, ok := entries[c.manifestPath]
	if !ok {
		return nil, missingManifest(kind, entries)
	}
	raw, err := readEntry(entry)
	if err != nil {
		return nil, err
	}
	if c.manifest, err = parse(raw); err != nil {
		return nil, fmt.Errorf("read %s: %w", c.manifestPath, err)
	}
	if c.manifest.root.name != "manifest" {
		return nil, fmt.Errorf("read %s: no manifest element", c.manifestPath)
	}
	if err := c.readLibraries(archive.File); err != nil {
		return nil, err
	}
	if config, ok := entries[bundleConfig]; ok && kind == Bundle {
		raw, err := readEntry(config)
		if err != nil {
			return nil, err
		}
		if c.smallAlignment, err = smallLibraryAlignment(raw); err != nil {
			return nil, fmt.Errorf("read %s: %w", bundleConfig, err)
		}
	}
	c.readCertificate(archive.File, r, size)
	return c, nil
}

func missingManifest(kind string, entries map[string]*zip.File) error {
	if kind == Bundle {
		if _, ok := entries[apkManifest]; ok {
			return errors.New("this is an APK, not an app bundle")
		}
		return fmt.Errorf("not an app bundle with an app in it: there is no %s", bundleManifest)
	}
	if _, ok := entries[bundleManifest]; ok {
		return errors.New("this is an app bundle, not an APK")
	}
	return fmt.Errorf("not an APK: there is no %s", apkManifest)
}

func readEntry(f *zip.File) ([]byte, error) {
	in, err := f.Open()
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", f.Name, err)
	}
	defer in.Close()
	b, err := io.ReadAll(io.LimitReader(in, maxEntry+1))
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", f.Name, err)
	}
	if len(b) > maxEntry {
		return nil, fmt.Errorf("read %s: larger than %d bytes", f.Name, maxEntry)
	}
	return b, nil
}

// libraryABI returns the ABI of a native library: lib/<abi>/<file>.so in an
// APK, and the same below a module's folder in a bundle.
func libraryABI(kind, name string) string {
	parts := strings.Split(name, "/")
	if kind == Bundle {
		parts = parts[1:]
	}
	if len(parts) != 3 || parts[0] != "lib" || path.Ext(parts[2]) != ".so" {
		return ""
	}
	return parts[1]
}

func (c *contents) readLibraries(files []*zip.File) error {
	c.abis = []string{}
	for _, f := range files {
		abi := libraryABI(c.kind, f.Name)
		if abi == "" {
			continue
		}
		if !slices.Contains(c.abis, abi) {
			c.abis = append(c.abis, abi)
		}
		if abi != "arm64-v8a" && abi != "x86_64" {
			continue
		}
		lib := library{path: f.Name}
		in, err := f.Open()
		if err != nil {
			return fmt.Errorf("read %s: %w", f.Name, err)
		}
		lib.support, lib.err = readPageSupport(in)
		in.Close()
		if errors.Is(lib.err, errNotELF) {
			// Some apps store other data under a library's name.
			continue
		}
		if c.kind == APK && f.Method == zip.Store {
			offset, err := f.DataOffset()
			if err != nil {
				return fmt.Errorf("read %s: %w", f.Name, err)
			}
			lib.misaligned = offset%pageSize16K != 0
		}
		c.libraries = append(c.libraries, lib)
	}
	slices.Sort(c.abis)
	return nil
}

// smallLibraryAlignment reads BundleConfig, from bundletool's config.proto:
// optimizations (2) > uncompress_native_libraries (2) > enabled (1) and
// alignment (2), where 2 is 16 KB, 3 is 64 KB and everything else 4 KB.
func smallLibraryAlignment(b []byte) (bool, error) {
	var enabled bool
	var alignment uint64
	err := protoFields(b, func(field int, _ uint64, data []byte) error {
		if field != 2 {
			return nil
		}
		return protoFields(data, func(field int, _ uint64, data []byte) error {
			if field != 2 {
				return nil
			}
			return protoFields(data, func(field int, number uint64, _ []byte) error {
				switch field {
				case 1:
					enabled = number != 0
				case 2:
					alignment = number
				}
				return nil
			})
		})
	})
	return enabled && alignment != 2 && alignment != 3, err
}

func (c *contents) readCertificate(files []*zip.File, r io.ReaderAt, size int64) {
	var der []byte
	if c.kind == APK {
		der, c.certificateErr = apkCertificate(r, size)
	}
	if der == nil && c.certificateErr == nil {
		der, c.certificateErr = jarCertificate(files)
	}
	if der != nil {
		c.certificate = newCertificate(der)
	}
}
