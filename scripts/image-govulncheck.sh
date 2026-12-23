#!/usr/bin/env bash
# Scans the KubeBench binary inside an image with govulncheck
# (-mode=binary): the binary that the Dockerfile's toolchain built, with
# its standard library, rather than the source. Fails on any finding.
#
# Usage: scripts/image-govulncheck.sh <image ref> <platform>...
#   e.g. scripts/image-govulncheck.sh ghcr.io/shavell/kubebench@sha256:... linux/amd64 linux/arm64
# govulncheck comes from $GOVULNCHECK, else from the PATH.
set -Eeuo pipefail

die() {
  printf 'image-govulncheck: %s\n' "$*" >&2
  exit 1
}

(($# >= 2)) || die "usage: scripts/image-govulncheck.sh <image ref> <platform>..."
image="$1"
shift
govulncheck="${GOVULNCHECK:-govulncheck}"
command -v "$govulncheck" >/dev/null || die "govulncheck not found (set GOVULNCHECK)"

dir="$(mktemp -d)"
container=""
cleanup() {
  if [[ -n "$container" ]]; then docker rm "$container" >/dev/null 2>&1 || true; fi
  rm -rf "$dir"
}
trap cleanup EXIT

for platform in "$@"; do
  container="$(docker create --platform "$platform" "$image")"
  docker cp "$container:/kubebench" "$dir/kubebench"
  docker rm "$container" >/dev/null
  container=""
  echo "govulncheck: $image ($platform)"
  "$govulncheck" -mode=binary "$dir/kubebench"
  rm -f "$dir/kubebench"
done
