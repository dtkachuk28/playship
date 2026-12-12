#!/bin/sh
# Install playship: download a release for this machine, check it against
# the release's published SHA-256 sums, and put the binary on your PATH.
#
#   curl -fsSL https://raw.githubusercontent.com/dtkachuk28/playship/main/install.sh | sh
#
# Options, as environment variables:
#   PLAYSHIP_VERSION      version to install, e.g. 0.5.0 or v0.5.0 (default: latest)
#   PLAYSHIP_INSTALL_DIR  where to put the binary (default: ~/.local/bin)
#   PLAYSHIP_RELEASES_URL where releases are served from, for mirrors and
#                         tests (default: this project's GitHub releases)
#
# Nothing is installed unless the checksum matches. No sudo is used.
set -eu

REPO="dtkachuk28/playship"
BASE=${PLAYSHIP_RELEASES_URL:-"https://github.com/${REPO}/releases"}

say() { printf '%s\n' "$*"; }
fail() {
	printf 'install.sh: %s\n' "$*" >&2
	exit 1
}
need() { command -v "$1" >/dev/null 2>&1 || fail "$1 is required but was not found"; }

# The whole script is wrapped in a function and called on the last line, so
# a download that is cut off part way cannot run half of it.
main() {
	need curl
	need uname

	os=$(uname -s)
	case "$os" in
	Darwin) os=darwin ;;
	Linux) os=linux ;;
	MINGW* | MSYS* | CYGWIN*) os=windows ;;
	*) fail "unsupported operating system: $os" ;;
	esac

	arch=$(uname -m)
	case "$arch" in
	x86_64 | amd64) arch=amd64 ;;
	arm64 | aarch64) arch=arm64 ;;
	*) fail "unsupported architecture: $arch" ;;
	esac

	version=${PLAYSHIP_VERSION:-latest}
	if [ "$version" = "latest" ]; then
		# The "latest" page redirects to the newest release's tag.
		latest_url=$(curl -fsSLI -o /dev/null -w '%{url_effective}' "${BASE}/latest") ||
			fail "could not look up the latest release"
		version=${latest_url##*/}
	fi
	version=${version#v}
	case "$version" in
	'' | *[!0-9A-Za-z.+-]*) fail "unexpected version: ${version}" ;;
	esac

	if [ "$os" = "windows" ]; then
		archive="playship_${version}_${os}_${arch}.zip"
		binary="playship.exe"
		if command -v unzip >/dev/null 2>&1; then
			extract() { unzip -q -o "$archive" "$binary"; }
		else
			# Windows ships bsdtar with ZIP support. Git Bash can put
			# a different tar first on PATH.
			win_tar="${SYSTEMROOT:-${SystemRoot:-}}/System32/tar.exe"
			[ -x "$win_tar" ] || fail "unzip or Windows tar.exe is required to extract the ZIP"
			extract() { "$win_tar" -xf "$archive" "$binary"; }
		fi
	else
		archive="playship_${version}_${os}_${arch}.tar.gz"
		binary="playship"
		need tar
		extract() { tar -xzf "$archive" "$binary"; }
	fi

	if command -v sha256sum >/dev/null 2>&1; then
		sha256() { sha256sum "$1" | cut -d' ' -f1; }
	elif command -v shasum >/dev/null 2>&1; then
		sha256() { shasum -a 256 "$1" | cut -d' ' -f1; }
	else
		fail "sha256sum or shasum is required to verify the download"
	fi

	tmp=$(mktemp -d)
	trap 'rm -rf "$tmp"' EXIT INT TERM

	say "Downloading playship ${version} for ${os}/${arch}..."
	curl -fsSL -o "${tmp}/${archive}" "${BASE}/download/v${version}/${archive}" ||
		fail "could not download ${archive}; is ${version} a published release for ${os}/${arch}?"
	curl -fsSL -o "${tmp}/checksums.txt" "${BASE}/download/v${version}/checksums.txt" ||
		fail "could not download checksums.txt for ${version}"

	# checksums.txt has one "<sha256>  <file name>" line per archive.
	expected=$(awk -v name="$archive" '$2 == name { print $1 }' "${tmp}/checksums.txt")
	[ -n "$expected" ] || fail "checksums.txt has no entry for ${archive}"
	actual=$(sha256 "${tmp}/${archive}")
	[ "$expected" = "$actual" ] ||
		fail "checksum mismatch for ${archive}: expected ${expected}, got ${actual}. Nothing was installed."
	say "Checksum verified."

	# Relative names also work when Git Bash calls native Windows tools.
	(cd "$tmp" && extract)

	dir=${PLAYSHIP_INSTALL_DIR:-"${HOME}/.local/bin"}
	mkdir -p "$dir"
	mv -f "${tmp}/${binary}" "${dir}/${binary}"
	chmod +x "${dir}/${binary}"

	say "Installed ${dir}/${binary}"
	"${dir}/${binary}" --version

	case ":${PATH}:" in
	*":${dir}:"*) ;;
	*) say "Note: ${dir} is not on your PATH. Add it, for example: export PATH=\"${dir}:\$PATH\"" ;;
	esac
}

main "$@"
