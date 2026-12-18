#!/usr/bin/env bash
# Builds the files of a release into a directory: the vigie binary for Linux
# and macOS, the browser extension, and their checksums. It publishes
# nothing; the release workflow calls it and uploads the result.
#
#   scripts/release.sh v0.2.0 dist
set -euo pipefail

VERSION="${1:?usage: scripts/release.sh <vX.Y.Z> <output directory>}"
OUT="${2:?usage: scripts/release.sh <vX.Y.Z> <output directory>}"
case "$VERSION" in
  v[0-9]*.[0-9]*.[0-9]*) ;;
  *) echo "version must look like v1.2.3, got: $VERSION" >&2; exit 2 ;;
esac

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

# The extension carries its own version: a release never ships another one.
manifest="$(sed -n 's/.*"version": *"\([^"]*\)".*/\1/p' extension/manifest.json | head -n 1)"
if [ "v$manifest" != "$VERSION" ]; then
  echo "extension/manifest.json says $manifest, the release is $VERSION" >&2
  exit 1
fi

mkdir -p "$OUT"
OUT="$(cd "$OUT" && pwd)"
WORK="$(mktemp -d)"
trap 'rm -rf "$WORK"' EXIT

for target in linux/amd64 linux/arm64 darwin/amd64 darwin/arm64; do
  os="${target%/*}"
  arch="${target#*/}"
  name="vigie-$VERSION-$os-$arch"
  mkdir -p "$WORK/$name"
  CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" go build -trimpath \
    -ldflags "-s -w -X main.version=$VERSION" -o "$WORK/$name/vigie" ./cmd/vigie
  cp LICENSE README.md "$WORK/$name/"
  tar -C "$WORK" -czf "$OUT/$name.tar.gz" "$name"
done

# The extension as it is loaded: no tests, no package file.
mkdir -p "$WORK/extension"
cp -R extension/manifest.json extension/*.html extension/*.js extension/*.css extension/icons extension/README.md "$WORK/extension/"
(cd "$WORK/extension" && zip -q -r -X "$OUT/vigie-extension-$VERSION.zip" .)

(cd "$OUT" && rm -f SHA256SUMS.txt && { sha256sum -- * 2>/dev/null || shasum -a 256 -- *; } > "$WORK/sums" && mv "$WORK/sums" SHA256SUMS.txt)
ls -l "$OUT"
