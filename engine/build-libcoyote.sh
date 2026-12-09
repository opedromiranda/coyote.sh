#!/bin/sh
# Builds the engine as a universal static library for the Mac app:
#   <out>/libcoyote.a and <out>/libcoyote.h
#
# Usage: engine/build-libcoyote.sh [out-dir]       (default: engine/build)
# Env:   ARCHS                   architectures, as Xcode sets it (default: "arm64 x86_64")
#        MACOSX_DEPLOYMENT_TARGET minimum macOS (default: 15.0)
#
# The output is replaced only when it changed, so Xcode doesn't relink for nothing.
set -eu

here=$(cd "$(dirname "$0")" && pwd)
out=${1:-"$here/build"}
archs=${ARCHS:-"arm64 x86_64"}
export MACOSX_DEPLOYMENT_TARGET=${MACOSX_DEPLOYMENT_TARGET:-15.0}

# Xcode runs scripts with a minimal PATH; find Go where mise or Homebrew put it.
if ! command -v go >/dev/null 2>&1; then
	for dir in "$HOME/.local/share/mise/shims" /opt/homebrew/bin /usr/local/bin /usr/local/go/bin; do
		[ -x "$dir/go" ] && PATH="$dir:$PATH" && break
	done
fi
command -v go >/dev/null 2>&1 || { echo "error: Go not found; install it (mise install) and retry" >&2; exit 1; }

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
mkdir -p "$out"

libs=""
for arch in $archs; do
	case $arch in
	arm64) goarch=arm64 ;;
	x86_64) goarch=amd64 ;;
	*) echo "error: unsupported architecture $arch" >&2; exit 1 ;;
	esac
	(
		cd "$here"
		CGO_ENABLED=1 GOOS=darwin GOARCH=$goarch \
			CC="xcrun --sdk macosx clang -arch $arch" \
			go build -trimpath -buildmode=c-archive -o "$work/libcoyote-$arch.a" ./cmd/libcoyote
	)
	libs="$libs $work/libcoyote-$arch.a"
	header="$work/libcoyote-$arch.h"
done

# shellcheck disable=SC2086 # $libs is a list of paths
lipo -create $libs -output "$work/libcoyote.a"

replace() { cmp -s "$1" "$2" || cp "$1" "$2"; }
replace "$work/libcoyote.a" "$out/libcoyote.a"
replace "$header" "$out/libcoyote.h"
echo "built $out/libcoyote.a ($archs)"
