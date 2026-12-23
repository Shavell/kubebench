#!/usr/bin/env bash
# Checks what the release workflow may build: only a v* tag (vX.Y.Z or
# vX.Y.Z-suffix) whose commit is on main, never a branch or a tag on an
# unmerged commit. Fetches main from origin first. Prints the tag, the
# version and the commit in GITHUB_OUTPUT format:
#
#   tag=v1.2.3
#   version=1.2.3
#   sha=<full commit hash>
#
# Usage: scripts/release-source.sh <git ref>   (e.g. "$GITHUB_REF", refs/tags/v1.2.3)
set -Eeuo pipefail

die() {
  printf 'release-source: %s\n' "$*" >&2
  exit 1
}

(($# == 1)) || die "usage: scripts/release-source.sh <git ref>"
ref="$1"

[[ "$ref" == refs/tags/* ]] ||
  die "$ref: a release is built only from a v* tag; push the tag (or run the workflow on it: Use workflow from > Tags)"
tag="${ref#refs/tags/}"
[[ "$tag" =~ ^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$ ]] ||
  die "tag $tag: a release tag must look like v1.2.3 or v1.2.3-rc.1"

git rev-parse -q --verify "refs/tags/$tag" >/dev/null || die "tag $tag does not exist in this checkout"
sha="$(git rev-parse --verify "refs/tags/$tag^{commit}")"

git fetch --quiet --no-tags origin +refs/heads/main:refs/remotes/origin/main ||
  die "cannot fetch main from origin"
git merge-base --is-ancestor "$sha" refs/remotes/origin/main ||
  die "tag $tag points at $sha, which is not on main; release only merged commits"

printf 'tag=%s\nversion=%s\nsha=%s\n' "$tag" "${tag#v}" "$sha"
