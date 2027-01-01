#!/bin/sh
# Installs or upgrades dynamotd on Linux, and makes it shown on login:
#
#   curl -fsSL https://github.com/gdubicki/dynamotd/releases/latest/download/install.sh | sudo sh
#
# The arguments are passed to "dynamotd install", f.e. to disable the colors: ... | sudo sh -s -- -no-color
# To install a specific version: ... | sudo DYNAMOTD_URL=https://github.com/gdubicki/dynamotd/releases/download/v1.2.3 sh
set -eu

url=${DYNAMOTD_URL:-https://github.com/gdubicki/dynamotd/releases/latest/download}
target=/usr/local/bin/dynamotd

fail() {
	echo "dynamotd: $*" >&2
	exit 1
}

# it's called in the last line, in braces, so that nothing is run if downloading this script was interrupted
main() {
	[ "$(uname -s)" = Linux ] || fail "this script supports only Linux, see https://github.com/gdubicki/dynamotd/blob/main/docs/manual-installation.md"
	[ "$(id -u)" -eq 0 ] || fail "this script has to be run as root, f.e. with sudo"
	for arg in "$@"; do
		case $arg in
		-dry-run* | --dry-run*) fail "this script would install the binary anyway, so to use $arg install it manually, see https://github.com/gdubicki/dynamotd/blob/main/docs/manual-installation.md" ;;
		esac
	done

	case $(uname -m) in
	x86_64 | amd64) arch=amd64 ;;
	aarch64 | arm64) arch=arm64 ;;
	*) fail "there is no binary for $(uname -m)" ;;
	esac
	binary=dynamotd-linux-$arch

	[ ! -e /usr/bin/dynamotd ] || fail "/usr/bin/dynamotd already exists, probably from the .deb or .rpm package, so upgrade or remove that package instead"
	for command in curl sha256sum; do
		command -v "$command" >/dev/null || fail "$command is required"
	done

	dir=$(mktemp -d)
	trap 'rm -rf "$dir" "$target.new"' EXIT
	trap 'exit 1' HUP INT TERM

	echo "Downloading $url/$binary"
	curl -fsSL -o "$dir/$binary" "$url/$binary"
	curl -fsSL -o "$dir/checksums.txt" "$url/checksums.txt"
	grep "  $binary\$" "$dir/checksums.txt" >"$dir/checksum" || fail "there is no checksum for $binary"
	(cd "$dir" && sha256sum -c checksum >/dev/null) || fail "the checksum of $binary doesn't match"

	mkdir -p "${target%/*}"
	# copied first, as moving from another directory would keep the wrong SELinux context,
	# and then moved, as it's not possible to overwrite a running binary
	cp "$dir/$binary" "$target.new"
	chown 0:0 "$target.new"
	chmod 755 "$target.new"
	mv -f "$target.new" "$target"
	echo "Installed $target"

	# the standard input is this script
	"$target" install "$@" </dev/null
}

{ main "$@"; }
