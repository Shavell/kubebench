#!/usr/bin/env bash
# Prints the Go release that builds KubeBench (e.g. 1.27.5): the toolchain
# line of backend/go.mod, which actions/setup-go reads in CI and the
# release workflow. The Dockerfile's GO_VERSION build argument must be
# this version (docker build --build-arg GO_VERSION="$(scripts/go-toolchain.sh)").
set -Eeuo pipefail

gomod="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)/backend/go.mod"
version="$(sed -n 's/^toolchain go\([0-9][0-9.]*\)[[:space:]]*$/\1/p' "$gomod")"
if [[ ! "$version" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
  echo "go-toolchain: backend/go.mod needs a \"toolchain goX.Y.Z\" line" >&2
  exit 1
fi
echo "$version"
