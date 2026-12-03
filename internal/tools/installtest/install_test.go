// Package installtest runs install.sh against a fake release server, so the
// script's promises (it installs the right file, and installs nothing when
// the checksum does not match) are tested without touching the network.
package installtest

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

const script = "../../../install.sh"

// archive builds a release archive holding a stand-in "playship" that
// prints its version, as the real binary does for --version.
func archive(t *testing.T, version string) []byte {
	t.Helper()
	body := []byte("#!/bin/sh\necho \"playship " + version + "\"\n")
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, data := range map[string][]byte{"playship": body, "LICENSE": []byte("MIT\n")} {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o755, Size: int64(len(data))}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	tw.Close()
	gz.Close()
	return buf.Bytes()
}

func goos() string {
	return runtime.GOOS
}

func goarch() string {
	return runtime.GOARCH
}

// releases serves one version the way GitHub does: /latest redirects to the
// tag, and assets are under /download/v<version>/.
type releases struct {
	version   string
	archive   []byte
	checksums string
}

func (r *releases) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	name := fmt.Sprintf("playship_%s_%s_%s.tar.gz", r.version, goos(), goarch())
	switch req.URL.Path {
	case "/latest":
		http.Redirect(w, req, "/tag/v"+r.version, http.StatusFound)
	case "/tag/v" + r.version:
		fmt.Fprint(w, "release page")
	case "/download/v" + r.version + "/" + name:
		w.Write(r.archive)
	case "/download/v" + r.version + "/checksums.txt":
		fmt.Fprint(w, r.checksums)
	default:
		http.NotFound(w, req)
	}
}

func sum(data []byte) string {
	h := sha256.Sum256(data)
	return hex.EncodeToString(h[:])
}

// install runs the script against srv and returns its combined output.
func install(t *testing.T, srv *httptest.Server, dir, version string) (string, error) {
	t.Helper()
	cmd := exec.Command("sh", script)
	cmd.Env = append(os.Environ(),
		"PLAYSHIP_RELEASES_URL="+srv.URL,
		"PLAYSHIP_INSTALL_DIR="+dir,
		"PLAYSHIP_VERSION="+version,
	)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func skipWithoutShell(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("install.sh needs a POSIX shell; the action is tested on Windows in CI")
	}
	if runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64" {
		t.Skipf("no release is published for %s", runtime.GOARCH)
	}
}

func TestInstallVerifiesAndInstalls(t *testing.T) {
	skipWithoutShell(t)
	data := archive(t, "1.2.3")
	name := fmt.Sprintf("playship_1.2.3_%s_%s.tar.gz", goos(), goarch())
	r := &releases{version: "1.2.3", archive: data,
		checksums: "0000  some_other_file.tar.gz\n" + sum(data) + "  " + name + "\n"}
	srv := httptest.NewServer(r)
	defer srv.Close()

	for _, version := range []string{"latest", "1.2.3", "v1.2.3"} {
		t.Run(version, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "bin")
			out, err := install(t, srv, dir, version)
			if err != nil {
				t.Fatalf("install failed: %v\n%s", err, out)
			}
			for _, want := range []string{"Checksum verified.", "playship 1.2.3"} {
				if !strings.Contains(out, want) {
					t.Errorf("output missing %q:\n%s", want, out)
				}
			}
			info, err := os.Stat(filepath.Join(dir, "playship"))
			if err != nil || info.Mode().Perm()&0o100 == 0 {
				t.Errorf("binary not installed as an executable: %v", err)
			}
			// Only the binary is installed, not the rest of the archive.
			if entries, _ := os.ReadDir(dir); len(entries) != 1 {
				t.Errorf("install directory has %d entries", len(entries))
			}
		})
	}
}

// The reason the script exists: a download that does not match the
// published checksum must install nothing.
func TestInstallRefusesAMismatchedDownload(t *testing.T) {
	skipWithoutShell(t)
	good := archive(t, "1.2.3")
	tampered := archive(t, "6.6.6")
	name := fmt.Sprintf("playship_1.2.3_%s_%s.tar.gz", goos(), goarch())

	tests := []struct {
		name      string
		checksums string
		want      string
	}{
		{"archive replaced", sum(good) + "  " + name + "\n", "checksum mismatch"},
		{"no entry for this archive", sum(tampered) + "  something_else.tar.gz\n", "no entry for"},
		{"empty checksums file", "", "no entry for"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(&releases{version: "1.2.3", archive: tampered, checksums: tt.checksums})
			defer srv.Close()
			dir := filepath.Join(t.TempDir(), "bin")
			out, err := install(t, srv, dir, "1.2.3")
			if err == nil {
				t.Fatalf("install succeeded:\n%s", out)
			}
			if !strings.Contains(out, tt.want) {
				t.Errorf("output missing %q:\n%s", tt.want, out)
			}
			if _, statErr := os.Stat(filepath.Join(dir, "playship")); statErr == nil {
				t.Error("a binary was installed despite the failed check")
			}
			if strings.Contains(out, "playship 6.6.6") {
				t.Error("the unverified binary was run")
			}
		})
	}
}

func TestInstallFailsCleanlyForAMissingRelease(t *testing.T) {
	skipWithoutShell(t)
	srv := httptest.NewServer(&releases{version: "1.2.3"})
	defer srv.Close()
	dir := filepath.Join(t.TempDir(), "bin")
	out, err := install(t, srv, dir, "9.9.9")
	if err == nil || !strings.Contains(out, "could not download") {
		t.Errorf("err %v, output:\n%s", err, out)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Errorf("install directory has %d entries", len(entries))
	}
	// A version that is not a version must not be turned into a URL.
	out, err = install(t, srv, dir, "../../etc")
	if err == nil || !strings.Contains(out, "unexpected version") {
		t.Errorf("err %v, output:\n%s", err, out)
	}
}
