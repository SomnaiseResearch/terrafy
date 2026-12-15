#!/bin/sh
# Installs the terrafy binary from a GitHub release on macOS and Linux:
#
#   curl -fsSL https://raw.githubusercontent.com/SomnaiseResearch/terrafy/main/scripts/install.sh | sh
#
# TERRAFY_VERSION picks a release (v0.2.0; the latest when unset) and
# TERRAFY_INSTALL_DIR the directory (/usr/local/bin when it is writable,
# ~/.local/bin otherwise). The archive is checked against the release's
# checksums.txt before anything is installed.
set -eu

repo="SomnaiseResearch/terrafy"

fail() {
	printf 'terrafy install: %s\n' "$*" >&2
	exit 1
}

case "$(uname -s)" in
Darwin) os=darwin ;;
Linux) os=linux ;;
*) fail "this script is for macOS and Linux; on Windows download the zip from https://github.com/$repo/releases" ;;
esac
case "$(uname -m)" in
x86_64 | amd64) arch=amd64 ;;
arm64 | aarch64) arch=arm64 ;;
*) fail "there is no build for $(uname -m)" ;;
esac

command -v curl >/dev/null 2>&1 || fail "curl is needed"
command -v tar >/dev/null 2>&1 || fail "tar is needed"

tag="${TERRAFY_VERSION:-}"
if [ -z "$tag" ]; then
	# The API knows the latest release at once; the web redirect can lag
	# behind for minutes, so it is only the fallback (the API allows 60
	# requests an hour without a token).
	tag=$(curl -fsSL "https://api.github.com/repos/$repo/releases/latest" 2>/dev/null |
		sed -n 's/^ *"tag_name": *"\([^"]*\)".*/\1/p' | head -n 1) || true
	if [ -z "$tag" ]; then
		url=$(curl -fsSLI -o /dev/null -w '%{url_effective}' "https://github.com/$repo/releases/latest") ||
			fail "cannot reach GitHub"
		tag="${url##*/}"
	fi
fi
case "$tag" in
v*) ;;
*) tag="v$tag" ;;
esac
version="${tag#v}"
case "$version" in
*[!0-9A-Za-z.-]* | "") fail "\"$tag\" is not a release tag" ;;
esac

archive="terrafy_${version}_${os}_${arch}.tar.gz"
base="https://github.com/$repo/releases/download/$tag"
tmp=$(mktemp -d)
cleanup() {
	rm -f "$tmp/$archive" "$tmp/checksums.txt" "$tmp/terrafy"
	rmdir "$tmp" 2>/dev/null || true
}
trap cleanup EXIT
trap 'exit 1' INT TERM

printf 'Downloading terrafy %s for %s/%s\n' "$version" "$os" "$arch"
curl -fsSL -o "$tmp/$archive" "$base/$archive" || fail "no $archive in release $tag"
curl -fsSL -o "$tmp/checksums.txt" "$base/checksums.txt" || fail "no checksums.txt in release $tag"

expected=$(awk -v f="$archive" '$2 == f { print $1 }' "$tmp/checksums.txt")
[ -n "$expected" ] || fail "$archive is not listed in checksums.txt"
if command -v sha256sum >/dev/null 2>&1; then
	actual=$(sha256sum "$tmp/$archive" | awk '{ print $1 }')
elif command -v shasum >/dev/null 2>&1; then
	actual=$(shasum -a 256 "$tmp/$archive" | awk '{ print $1 }')
else
	fail "sha256sum or shasum is needed to check the download"
fi
[ "$expected" = "$actual" ] || fail "the checksum of $archive does not match checksums.txt"

dir="${TERRAFY_INSTALL_DIR:-}"
if [ -z "$dir" ]; then
	if [ -d /usr/local/bin ] && [ -w /usr/local/bin ]; then
		dir=/usr/local/bin
	else
		dir="$HOME/.local/bin"
	fi
fi
mkdir -p "$dir"
tar -xzf "$tmp/$archive" -C "$tmp" terrafy || fail "the archive has no terrafy binary"
# Into place in one step: a running terrafy keeps its file.
cp "$tmp/terrafy" "$dir/.terrafy.new"
chmod 0755 "$dir/.terrafy.new"
mv -f "$dir/.terrafy.new" "$dir/terrafy"

printf 'Installed terrafy %s to %s\n' "$version" "$dir/terrafy"
case ":$PATH:" in
*":$dir:"*) ;;
*)
	# shellcheck disable=SC2016 # $PATH is printed as is, for the user to paste
	printf 'Add it to your PATH: export PATH="%s:$PATH"\n' "$dir"
	;;
esac
if ! command -v terraform > /dev/null 2>&1 && ! command -v tofu > /dev/null 2>&1; then
	printf 'Terrafy needs terraform or tofu on the PATH; install one of them, then run terrafy doctor.\n'
fi
