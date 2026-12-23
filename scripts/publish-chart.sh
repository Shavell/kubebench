#!/usr/bin/env bash
# Pushes a packaged chart to an OCI repository and prints the digest of
# the chart in the registry (sha256:<64 hex>). A published chart version is
# never replaced: when the version exists, the push is skipped if the
# registry holds this very package (a re-run) and fails otherwise. Any
# registry error but "not found" stops it. Needs `helm registry login`.
#
# Usage: scripts/publish-chart.sh <kubebench-X.Y.Z.tgz> <oci://registry/path>
#   HELM_PLAIN_HTTP=1 talks plain HTTP (a local test registry only).
set -Eeuo pipefail

die() {
  printf 'publish-chart: %s\n' "$*" >&2
  exit 1
}

(($# == 2)) || die "usage: scripts/publish-chart.sh <chart.tgz> <oci://repository>"
chart="$1" repository="${2%/}"
[[ -f "$chart" ]] || die "$chart not found"
[[ "$repository" == oci://* ]] || die "$repository is not an oci:// repository"
name="$(basename "$chart")"
[[ "$name" =~ ^(.+)-([0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?)\.tgz$ ]] || die "$name is not <chart>-<version>.tgz"
chart_name="${BASH_REMATCH[1]}" version="${BASH_REMATCH[2]}"
flags=()
if [[ -n "${HELM_PLAIN_HTTP:-}" ]]; then flags+=(--plain-http); fi

tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT

# digest_in LOG prints the "Digest: sha256:..." of a helm pull or push.
digest_in() { sed -n 's/^Digest: \(sha256:[0-9a-f]\{64\}\)[[:space:]]*$/\1/p' "$1" | head -n1; }

if helm pull "$repository/$chart_name" --version "$version" --destination "$tmp" "${flags[@]}" >"$tmp/pull.log" 2>&1; then
  cmp -s "$tmp/$name" "$chart" ||
    die "$chart_name $version is already published with other content; a published chart is never replaced"
  digest="$(digest_in "$tmp/pull.log")"
  echo "$chart_name $version is already published with this content" >&2
elif grep -qiE 'not found|manifest unknown' "$tmp/pull.log"; then
  helm push "$chart" "$repository" "${flags[@]}" >"$tmp/push.log" 2>&1 || {
    cat "$tmp/push.log" >&2
    die "helm push failed"
  }
  cat "$tmp/push.log" >&2
  digest="$(digest_in "$tmp/push.log")"
else
  cat "$tmp/pull.log" >&2
  die "cannot tell whether $chart_name $version is already published"
fi
[[ "$digest" =~ ^sha256:[0-9a-f]{64}$ ]] || die "no chart digest in helm's output"
echo "$digest"
