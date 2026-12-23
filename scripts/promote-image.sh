#!/usr/bin/env bash
# Promotes a release's candidate image (pushed by digest only) to its tags:
#   <version>  always; never moved once it exists (a different image under
#              it is an error, the same one is skipped)
#   X.Y        when <version> is the highest stable release of X.Y
#   latest     when <version> is the highest stable release
# Pre-releases (X.Y.Z-rc.N) get only <version>. The published releases are
# read from stdin, one tag or version per line (e.g. `gh release list`
# output); <version> counts as published. Every tag is read back after it
# is written and must name <digest>. Re-running it finishes what a failed
# run left undone.
#
# Usage: scripts/promote-image.sh <image> <sha256:digest> <version> <published-versions
set -Eeuo pipefail

die() {
  printf 'promote-image: %s\n' "$*" >&2
  exit 1
}

(($# == 3)) || die "usage: scripts/promote-image.sh <image> <sha256:digest> <version> <published-versions"
image="$1" digest="$2" version="${3#v}"
[[ "$digest" =~ ^sha256:[0-9a-f]{64}$ ]] || die "'$digest' is not a sha256 digest"
[[ "$version" =~ ^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$ ]] || die "'$version' is not a release version"

# digest_of REF prints the digest REF names, or nothing when the registry
# has no such tag; any other error stops the promotion.
digest_of() {
  local out
  if out="$(docker buildx imagetools inspect "$1" --format '{{.Manifest.Digest}}' 2>&1)"; then
    printf '%s' "$out"
  elif [[ "$out" == *"not found"* || "$out" == *"MANIFEST_UNKNOWN"* ]]; then
    return 0
  else
    printf '%s\n' "$out" >&2
    die "cannot read $1 from the registry"
  fi
}

# point TAG sets image:TAG to the candidate and checks the result.
point() {
  local ref="$image:$1"
  docker buildx imagetools create --tag "$ref" "$image@$digest" >&2
  [[ "$(digest_of "$ref")" == "$digest" ]] || die "$ref does not name $digest after tagging"
  echo "tagged $ref"
}

current="$(digest_of "$image:$version")"
if [[ -z "$current" ]]; then
  point "$version"
elif [[ "$current" == "$digest" ]]; then
  echo "kept $image:$version (already $digest)"
else
  die "$image:$version already names $current; a released tag is never moved"
fi

if [[ "$version" == *-* ]]; then
  exit 0
fi

# The stable releases, highest first, <version> included.
stable="$({
  echo "$version"
  sed 's/^[[:space:]]*v\{0,1\}//; s/[[:space:]]*$//'
} | grep -E '^[0-9]+\.[0-9]+\.[0-9]+$' | sort -u -t. -k1,1nr -k2,2nr -k3,3nr)"
line="${version%.*}"
floating=()
if [[ "$(grep -m1 "^${line//./\\.}\\." <<<"$stable")" == "$version" ]]; then floating+=("$line"); fi
if [[ "$(head -n1 <<<"$stable")" == "$version" ]]; then floating+=(latest); fi

for tag in "${floating[@]}"; do
  if [[ "$(digest_of "$image:$tag")" == "$digest" ]]; then
    echo "kept $image:$tag (already $digest)"
  else
    point "$tag"
  fi
done
