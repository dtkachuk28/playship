package build

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

const (
	rsaFingerprint   = "c85c05a961e5db1dc67403ecc02d35d0350fd355480ba49707278c04e17d500b"
	ecFingerprint    = "8887079dc6f9d00331b91ed1bbc216d8b2dc049e2fec74af56b6fc17a6134e66"
	debugFingerprint = "505cfe8cd463172638673aaa5c320e8604c02b8bf15f4253f754d18197865223"
	shortFingerprint = "ee608dfc0b9c716cd2c484a9e7ead42569f30adb5308a379e7ec5b2a72775cbd"
)

func testdata(t testing.TB, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func fingerprint(t testing.TB, s string) string {
	t.Helper()
	f, err := ParseFingerprint(s)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

// archive builds a ZIP. Names that start with "=" are stored uncompressed.
func archive(t testing.TB, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		h := &zip.FileHeader{Name: strings.TrimPrefix(name, "="), Method: zip.Deflate}
		if strings.HasPrefix(name, "=") {
			h.Method = zip.Store
		}
		f, err := w.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write([]byte(files[name])); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func check(t testing.TB, name, kind string, file []byte, opts Options) Report {
	t.Helper()
	r, err := Check(name, kind, bytes.NewReader(file), int64(len(file)), opts)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// found lists the issues as "severity code path".
func found(r Report) []string {
	list := []string{}
	for _, i := range r.Issues {
		list = append(list, i.Severity+" "+i.Code+" "+i.Path)
	}
	return list
}

func assertFound(t *testing.T, r Report, want ...string) {
	t.Helper()
	if got := found(r); !slices.Equal(got, want) {
		t.Errorf("issues:\n  %s\nwant:\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
	errors := 0
	for _, i := range r.Issues {
		if i.Severity == "error" {
			errors++
		}
		// A table cuts longer text off.
		if n := utf8.RuneCountInString(i.Message); n > 80 {
			t.Errorf("%s: the message has %d characters: %s", i.Code, n, i.Message)
		}
	}
	if r.Errors != errors || r.Warnings != len(r.Issues)-errors {
		t.Errorf("counted %d errors and %d warnings in %d issues", r.Errors, r.Warnings, len(r.Issues))
	}
}

// Encoders for the messages of Resources.proto and config.proto.
func field(n int, data ...string) string {
	body := strings.Join(data, "")
	return string(binary.AppendUvarint(binary.AppendUvarint(nil, uint64(n)<<3|2), uint64(len(body)))) + body
}

func number(n int, v uint64) string {
	return string(binary.AppendUvarint(binary.AppendUvarint(nil, uint64(n)<<3), v))
}

func protoElement(name string, content ...string) string {
	return field(1, field(3, name), strings.Join(content, ""))
}

// attr is an attribute as text; compiled values are in testdata.
func attr(name, value string) string {
	ns := ""
	if rest, ok := strings.CutPrefix(name, "android:"); ok {
		ns, name = androidNS, rest
	}
	return field(4, field(1, ns), field(2, name), field(3, value))
}

type sample struct {
	root, sdk, app string
	features       []string
}

func good() sample {
	return sample{
		root: attr("package", "com.example.app") + attr("android:versionCode", "42"),
		sdk:  attr("android:minSdkVersion", "24") + attr("android:targetSdkVersion", "36"),
	}
}

func (s sample) manifest() string {
	content := s.root + field(5, protoElement("uses-sdk", s.sdk)) + field(5, protoElement("application", s.app))
	for _, f := range s.features {
		content += field(5, protoElement("uses-feature", f))
	}
	return protoElement("manifest", content)
}

func (s sample) bundle(t testing.TB, extra map[string]string) []byte {
	files := map[string]string{bundleManifest: s.manifest(), "META-INF/CERT.RSA": testdata(t, "rsa.p7")}
	for name, content := range extra {
		files[name] = content
		if content == "" {
			delete(files, name)
		}
	}
	return archive(t, files)
}

func TestCleanBundle(t *testing.T) {
	r := check(t, "app.aab", Bundle, good().bundle(t, map[string]string{
		"base/lib/arm64-v8a/liba.so":    testdata(t, "pages-16k.so"),
		"base/lib/armeabi-v7a/liba.so":  "32-bit libraries are not read",
		"feature/lib/x86_64/libb.so":    testdata(t, "pages-16k.so"),
		"base/lib/arm64-v8a/libdata.so": "data under a library's name",
		"base/assets/lib/x86/libc.so":   "not a library folder",
		"BundleConfig.pb":               field(2, field(2, number(1, 1), number(2, 2))),
	}), Options{Package: "com.example.app", CertificateSHA256: fingerprint(t, rsaFingerprint)})
	assertFound(t, r)
	if r.Type != "aab" || r.ApplicationID != "com.example.app" || *r.VersionCode != 42 || *r.MinSDK != 24 || *r.TargetSDK != 36 || r.FormFactor != Mobile {
		t.Errorf("unexpected report: %+v", r)
	}
	if want := []string{"arm64-v8a", "armeabi-v7a", "x86_64"}; !slices.Equal(r.ABIs, want) {
		t.Errorf("ABIs %v, want %v", r.ABIs, want)
	}
	if c := r.Certificate; c == nil || c.SHA256 != fingerprint(t, rsaFingerprint) || c.Subject != "CN=Test Upload,O=Test" || !strings.HasPrefix(c.NotAfter, "2054-") {
		t.Errorf("certificate %+v", c)
	}
}

// The same manifest, compiled by aapt2 in both formats.
func TestCompiledManifests(t *testing.T) {
	for kind, file := range map[string][]byte{
		Bundle: archive(t, map[string]string{bundleManifest: testdata(t, "manifest.pb"), "META-INF/A.EC": testdata(t, "ec.p7")}),
		APK:    archive(t, map[string]string{apkManifest: testdata(t, "manifest.axml"), "META-INF/A.EC": testdata(t, "ec.p7")}),
	} {
		t.Run(kind, func(t *testing.T) {
			r := check(t, "app", kind, file, Options{})
			if len(r.Issues) != 1 || r.Issues[0].Code != "debuggable" {
				t.Errorf("issues %v", found(r))
			}
			if r.ApplicationID != "com.example.app" || r.VersionCode == nil || *r.VersionCode != 42 || r.VersionName != "1.2.0" ||
				r.MinSDK == nil || *r.MinSDK != 24 || r.TargetSDK == nil || *r.TargetSDK != 36 || r.FormFactor != Mobile {
				t.Errorf("unexpected report: %+v", r)
			}
			if r.Certificate.SHA256 != fingerprint(t, ecFingerprint) {
				t.Errorf("certificate %+v", r.Certificate)
			}
		})
	}
}

func TestManifestChecks(t *testing.T) {
	const at = " " + bundleManifest
	for name, tc := range map[string]struct {
		change func(*sample)
		opts   Options
		want   []string
	}{
		"other package":        {nil, Options{Package: "com.example.other"}, []string{"error wrong_package" + at}},
		"one-part ID":          {func(s *sample) { s.root = attr("package", "app") + attr("android:versionCode", "1") }, Options{Package: "com.example.app"}, []string{"error invalid_application_id" + at}},
		"no version code":      {func(s *sample) { s.root = attr("package", "com.example.app") }, Options{}, []string{"error invalid_version_code" + at}},
		"version code 0":       {func(s *sample) { s.root += attr("android:versionCode", "0") }, Options{}, []string{"error invalid_version_code" + at}},
		"version code too big": {func(s *sample) { s.root += attr("android:versionCode", "2100000001") }, Options{}, []string{"error version_code_too_high" + at}},
		"version code major":   {func(s *sample) { s.root += attr("android:versionCodeMajor", "1") }, Options{}, []string{"error version_code_too_high" + at}},
		"debuggable":           {func(s *sample) { s.app = attr("android:debuggable", "true") }, Options{}, []string{"error debuggable" + at}},
		"not debuggable":       {func(s *sample) { s.app = attr("android:debuggable", "false") + attr("android:testOnly", "false") }, Options{}, nil},
		"debuggable resource":  {func(s *sample) { s.app = attr("android:debuggable", "@bool/debug") }, Options{}, []string{"warning unresolved_value" + at}},
		"test only":            {func(s *sample) { s.app = attr("android:testOnly", "true") }, Options{}, []string{"error test_only" + at}},
		"low target":           {func(s *sample) { s.sdk = attr("android:targetSdkVersion", "35") }, Options{}, []string{"error target_sdk_too_low" + at}},
		"accepted low target":  {func(s *sample) { s.sdk = attr("android:targetSdkVersion", "33") }, Options{MinTargetSDK: 33}, nil},
		"stricter target":      {nil, Options{MinTargetSDK: 37}, []string{"error target_sdk_too_low" + at}},
		"no target":            {func(s *sample) { s.sdk = attr("android:minSdkVersion", "36") }, Options{}, nil},
		"no levels":            {func(s *sample) { s.sdk = "" }, Options{}, []string{"error target_sdk_too_low" + at}},
		"preview target":       {func(s *sample) { s.sdk = attr("android:targetSdkVersion", "Baklava") }, Options{}, []string{"warning unresolved_value" + at}},
	} {
		t.Run(name, func(t *testing.T) {
			s := good()
			if tc.change != nil {
				tc.change(&s)
			}
			assertFound(t, check(t, "app.aab", Bundle, s.bundle(t, nil), tc.opts), tc.want...)
		})
	}
}

func TestFormFactors(t *testing.T) {
	for _, tc := range []struct {
		feature, required, want string
		target                  string
		low                     bool
	}{
		{"android.hardware.type.watch", "", Wear, "35", false},
		{"android.hardware.type.watch", "", Wear, "34", true},
		{"android.software.leanback", "true", TV, "34", false},
		{"android.software.leanback", "false", Mobile, "34", true},
		{"android.hardware.type.automotive", "true", Automotive, "35", false},
		{"android.software.xr.api.spatial", "true", XR, "34", false},
		{"android.software.xr.api.openxr", "true", XR, "33", true},
		{"android.hardware.camera", "true", Mobile, "36", false},
	} {
		s := good()
		s.sdk = attr("android:targetSdkVersion", tc.target)
		f := attr("android:name", tc.feature)
		if tc.required != "" {
			f += attr("android:required", tc.required)
		}
		s.features = []string{f}
		r := check(t, "app.aab", Bundle, s.bundle(t, nil), Options{})
		if r.FormFactor != tc.want || (r.Errors == 1) != tc.low {
			t.Errorf("%+v: got %s with issues %v", tc, r.FormFactor, found(r))
		}
	}
}

func TestLibraryChecks(t *testing.T) {
	old, ok := testdata(t, "pages-4k.so"), testdata(t, "pages-16k.so")
	arm, x86 := "base/lib/arm64-v8a/liba.so", "base/lib/x86_64/liba.so"
	config := func(enabled, alignment uint64) string {
		return field(2, field(2, number(1, enabled), number(2, alignment)))
	}
	legacy := good()
	legacy.sdk += attr("android:maxSdkVersion", "27")
	tv := good()
	tv.sdk = attr("android:targetSdkVersion", "34")
	tv.features = []string{attr("android:name", "android.software.leanback")}
	for name, tc := range map[string]struct {
		app   sample
		files map[string]string
		want  []string
	}{
		"4 KB segments":           {good(), map[string]string{arm: old, x86: ok}, []string{"warning page_size_segments " + arm}},
		"targets before 16 KB":    {tv, map[string]string{arm: old, bundleConfig: config(1, 1)}, nil},
		"cut short":               {good(), map[string]string{arm: ok[:100]}, []string{"warning unreadable_library " + arm}},
		"4 KB in APKs":            {good(), map[string]string{arm: ok, bundleConfig: config(1, 1)}, []string{"warning page_size_zip BundleConfig.pb"}},
		"default in APKs":         {good(), map[string]string{arm: ok, bundleConfig: field(2, field(2, number(1, 1)))}, []string{"warning page_size_zip BundleConfig.pb"}},
		"64 KB in APKs":           {good(), map[string]string{arm: ok, bundleConfig: config(1, 3)}, nil},
		"compressed in APKs":      {good(), map[string]string{arm: ok, bundleConfig: config(0, 1)}, nil},
		"no libraries to align":   {good(), map[string]string{bundleConfig: config(1, 1)}, nil},
		"no 64-bit ARM":           {good(), map[string]string{"base/lib/armeabi-v7a/liba.so": "x", x86: ok}, []string{"error missing_64_bit app.aab"}},
		"no 64-bit x86":           {good(), map[string]string{"one/lib/x86/liba.so": "x", arm: ok}, []string{"error missing_64_bit app.aab"}},
		"not for Android 9 or up": {legacy, map[string]string{"base/lib/x86/liba.so": "x"}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			assertFound(t, check(t, "app.aab", Bundle, tc.app.bundle(t, tc.files), Options{}), tc.want...)
		})
	}
}

func TestAPKLibraries(t *testing.T) {
	r := check(t, "app.apk", APK, archive(t, map[string]string{
		apkManifest:                  testdata(t, "manifest.axml"),
		"META-INF/CERT.RSA":          testdata(t, "rsa.p7"),
		"=lib/arm64-v8a/libraw.so":   testdata(t, "pages-16k.so"),
		"lib/arm64-v8a/libpacked.so": testdata(t, "pages-16k.so"),
		"lib/x86/liba.so":            "x",
	}), Options{})
	assertFound(t, r, "error debuggable AndroidManifest.xml", "warning missing_64_bit app.apk", "warning page_size_zip lib/arm64-v8a/libraw.so")
}

// The examples on Google's page about page sizes, and a library from
// AndroidX whose protected part is padded beyond its segment.
func TestPageSupport(t *testing.T) {
	const load, relro = segmentLoad, segmentRELRO
	type segment struct {
		kind, flags          uint32
		address, size, align uint64
	}
	for name, tc := range map[string]struct {
		segments []segment
		want     pageSupport
	}{
		"writable data after RELRO": {[]segment{{load, 5, 0, 0xcfaf0, 0x4000}, {load, 6, 0xdfaf0, 0x4510, 0x4000}, {relro, 4, 0xdfaf0, 0x1510, 1}}, pageSupport{true, false}},
		"RELRO ends on a page":      {[]segment{{load, 5, 0, 0xcfaf0, 0x4000}, {load, 6, 0xdfaf0, 0x1510, 0x4000}, {relro, 4, 0xdfaf0, 0x510, 1}}, pageSupport{true, true}},
		"no RELRO":                  {[]segment{{load, 5, 0, 0x680, 0x4000}, {load, 6, 0x4680, 0x1d8, 0x4000}}, pageSupport{true, true}},
		"RELRO fills its segment":   {[]segment{{load, 5, 0, 0x680, 0x4000}, {load, 6, 0x4680, 0x980, 0x4000}, {relro, 4, 0x4680, 0x980, 1}}, pageSupport{true, true}},
		"RELRO beyond its segment":  {[]segment{{load, 5, 0, 0x1c40, 0x4000}, {load, 6, 0x5c40, 0x390, 0x4000}, {load, 6, 0x9fd0, 0x10, 0x4000}, {relro, 4, 0x5c40, 0x3c0, 1}}, pageSupport{true, true}},
		"data in the next segment":  {[]segment{{load, 6, 0x4680, 0x980, 0x4000}, {load, 6, 0x6000, 0x10, 0x4000}, {relro, 4, 0x4680, 0x980, 1}}, pageSupport{true, false}},
		"4 KB pages":                {[]segment{{load, 5, 0, 0x680, 0x1000}}, pageSupport{false, true}},
		"64 KB pages":               {[]segment{{load, 5, 0, 0x680, 0x10000}}, pageSupport{true, true}},
	} {
		b := make([]byte, 64+56*len(tc.segments))
		copy(b, "\x7fELF\x02\x01")
		binary.LittleEndian.PutUint64(b[32:], 64)
		binary.LittleEndian.PutUint16(b[54:], 56)
		binary.LittleEndian.PutUint16(b[56:], uint16(len(tc.segments)))
		for i, s := range tc.segments {
			h := b[64+56*i:]
			binary.LittleEndian.PutUint32(h, s.kind)
			binary.LittleEndian.PutUint32(h[4:], s.flags)
			binary.LittleEndian.PutUint64(h[16:], s.address)
			binary.LittleEndian.PutUint64(h[40:], s.size)
			binary.LittleEndian.PutUint64(h[48:], s.align)
		}
		if got, err := readPageSupport(bytes.NewReader(b)); err != nil || got != tc.want {
			t.Errorf("%s: got %+v, %v; want %+v", name, got, err, tc.want)
		}
	}
}

func TestSignatures(t *testing.T) {
	for name, tc := range map[string]struct {
		entry, block string
		opts         Options
		print        string
		want         []string
	}{
		"RSA":         {"META-INF/CERT.RSA", "rsa.p7", Options{}, rsaFingerprint, nil},
		"EC":          {"META-INF/UPLOAD.EC", "ec.p7", Options{}, ecFingerprint, nil},
		"debug key":   {"META-INF/ANDROIDD.RSA", "debug.p7", Options{}, debugFingerprint, []string{"error debug_certificate app.aab"}},
		"ends early":  {"META-INF/CERT.RSA", "short.p7", Options{}, shortFingerprint, []string{"warning certificate_expires app.aab"}},
		"another key": {"META-INF/CERT.RSA", "rsa.p7", Options{CertificateSHA256: fingerprint(t, ecFingerprint)}, rsaFingerprint, []string{"error wrong_certificate app.aab"}},
		"not PKCS #7": {"META-INF/CERT.RSA", "README.md", Options{}, "", []string{"error unreadable_signature app.aab"}},
		"unsigned":    {"META-INF/MANIFEST.MF", "README.md", Options{}, "", []string{"error unsigned app.aab"}},
	} {
		t.Run(name, func(t *testing.T) {
			r := check(t, "app.aab", Bundle, good().bundle(t, map[string]string{"META-INF/CERT.RSA": "", tc.entry: testdata(t, tc.block)}), tc.opts)
			assertFound(t, r, tc.want...)
			if (r.Certificate == nil) != (tc.print == "") || (r.Certificate != nil && r.Certificate.SHA256 != fingerprint(t, tc.print)) {
				t.Errorf("certificate %+v, want %s", r.Certificate, tc.print)
			}
		})
	}
	for _, name := range []string{"v2.apk", "v3.apk"} {
		r := check(t, name, APK, []byte(testdata(t, name)), Options{})
		if r.Certificate == nil || r.Certificate.SHA256 != fingerprint(t, rsaFingerprint) {
			t.Errorf("%s: certificate %+v, issues %v", name, r.Certificate, found(r))
		}
	}
	// What users install from an APK is signed with this very key.
	r := check(t, "app.apk", APK, archive(t, map[string]string{apkManifest: testdata(t, "manifest.axml"), "META-INF/C.RSA": testdata(t, "short.p7")}), Options{})
	assertFound(t, r, "error debuggable AndroidManifest.xml", "error certificate_expires app.apk")
}

func TestNotABuild(t *testing.T) {
	apk := archive(t, map[string]string{apkManifest: testdata(t, "manifest.axml")})
	for name, tc := range map[string]struct {
		kind string
		file []byte
		want string
	}{
		"not a ZIP":          {Bundle, []byte("hello"), "not a readable ZIP archive"},
		"APK as a bundle":    {Bundle, apk, "this is an APK"},
		"bundle as an APK":   {APK, good().bundle(t, nil), "this is an app bundle"},
		"no manifest":        {Bundle, archive(t, map[string]string{"a": "b"}), "no base/manifest/AndroidManifest.xml"},
		"no APK manifest":    {APK, archive(t, map[string]string{"a": "b"}), "no AndroidManifest.xml"},
		"wrong bundle XML":   {Bundle, archive(t, map[string]string{bundleManifest: "<manifest/>"}), "read base/manifest"},
		"plain text in APK":  {APK, archive(t, map[string]string{apkManifest: "<manifest/>"}), "read AndroidManifest.xml"},
		"empty manifest":     {Bundle, archive(t, map[string]string{bundleManifest: ""}), "no manifest element"},
		"broken config":      {Bundle, good().bundle(t, map[string]string{bundleConfig: "\x12\xff"}), "read BundleConfig.pb"},
		"manifest too large": {Bundle, archive(t, map[string]string{bundleManifest: strings.Repeat("\x00", maxEntry+1)}), "larger than"},
	} {
		if _, err := Check("app", tc.kind, bytes.NewReader(tc.file), int64(len(tc.file)), Options{}); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: got %v, want %q", name, err, tc.want)
		}
	}
}

func TestParseFingerprint(t *testing.T) {
	plain := fingerprint(t, rsaFingerprint)
	if !strings.HasPrefix(plain, "C8:5C:05:") || fingerprint(t, plain) != plain || fingerprint(t, " "+strings.ToLower(plain)+"\n") != plain {
		t.Errorf("unexpected fingerprint %s", plain)
	}
	for _, bad := range []string{"", "C8:5C", strings.Repeat("g", 64), rsaFingerprint + "00"} {
		if _, err := ParseFingerprint(bad); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
}

// Files come from build scripts and strangers alike. Damage must give an
// error, never a crash.
func FuzzRead(f *testing.F) {
	for _, name := range []string{"manifest.pb", "manifest.axml", "pages-16k.so", "rsa.p7", "v2.apk", "v3.apk"} {
		f.Add([]byte(testdata(f, name)))
	}
	f.Fuzz(func(_ *testing.T, b []byte) {
		_, _ = parseProtoManifest(b)
		_, _ = parseBinaryManifest(b)
		_, _ = readPageSupport(bytes.NewReader(b))
		_, _ = pkcs7Certificate(b)
		_, _ = smallLibraryAlignment(b)
		_, _ = apkCertificate(bytes.NewReader(b), int64(len(b)))
		_, _ = Check("app.apk", APK, bytes.NewReader(b), int64(len(b)), Options{})
	})
}
