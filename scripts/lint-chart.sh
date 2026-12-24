#!/usr/bin/env bash
# Lints charts/kubebench and validates what it renders.
#
# Every scenario (the defaults, each charts/kubebench/ci/*-values.yaml and
# deploy/{kubernetes,openshift}/values.yaml) goes through `helm lint --strict`
# and `helm template`; the renders plus deploy/*/kubebench.yaml are then
# checked with `kubeconform -strict` for each Kubernetes version. kubeconform
# has no schema for the OpenShift Route, so Routes are skipped there; the
# Gateway API HTTPRoute is validated against the CRD schema catalog. A
# NetworkPolicy without API server CIDRs, a Route outside OpenShift mode and
# an HTTPRoute without parentRefs must fail to render offline; a new identity
# provider secret or CA bundle must change the pod template.
#
# Usage: scripts/lint-chart.sh
#   KUBE_VERSIONS="1.30.0 1.35.0"  Kubernetes schema versions to validate against
#   KUBECONFORM_CACHE=DIR          cache downloaded schemas in DIR
#
# Requires helm and kubeconform (which downloads schemas from GitHub).
set -Eeuo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
chart="$root/charts/kubebench"
read -r -a kube_versions <<<"${KUBE_VERSIONS:-1.30.0 1.35.0}"

die() { printf 'lint-chart: %s\n' "$*" >&2; exit 1; }
for tool in helm kubeconform; do
  command -v "$tool" >/dev/null 2>&1 || die "$tool is required"
done

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

scenarios=(default "$chart"/ci/*-values.yaml "$root"/deploy/{kubernetes,openshift}/values.yaml)
for scenario in "${scenarios[@]}"; do
  args=()
  name=default
  if [[ "$scenario" != default ]]; then
    args=(--values "$scenario")
    name="$(basename "$(dirname "$scenario")")-$(basename "$scenario" .yaml)"
  fi
  printf '==> helm lint/template: %s\n' "$name"
  helm lint --strict --quiet "$chart" "${args[@]}"
  helm template kubebench "$chart" --namespace kubebench "${args[@]}" >"$work/$name.yaml"
done

# Offline, a NetworkPolicy without API server CIDRs cannot be confined and
# must not render (it would allow every destination on the API ports).
printf '==> helm template: networkPolicy without apiServer.cidrs fails\n'
if helm template kubebench "$chart" --set networkPolicy.enabled=true >/dev/null 2>&1; then
  die "networkPolicy.enabled without apiServer.cidrs rendered offline; it must fail"
fi

# `--set key={}` yields [""], not an empty list: the schema must refuse an
# empty CIDR, which would otherwise render an ipBlock the API server rejects.
for empty in networkPolicy.apiServer.cidrs networkPolicy.extraEgressCIDRs; do
  printf '==> helm template: an empty CIDR in %s fails the schema\n' "$empty"
  if out="$(helm template kubebench "$chart" --set networkPolicy.enabled=true \
    --set 'networkPolicy.apiServer.cidrs={10.96.0.1/32}' --set "$empty={}" 2>&1)"; then
    die "an empty CIDR in $empty rendered; the schema must refuse it"
  fi
  grep -q 'schema' <<<"$out" || die "an empty CIDR in $empty failed for another reason: $out"
done

# A Route needs OpenShift mode, which an offline render detects only when forced.
printf '==> helm template: route.enabled without OpenShift mode fails\n'
if helm template kubebench "$chart" --set route.enabled=true >/dev/null 2>&1; then
  die "route.enabled rendered without OpenShift mode; it must fail"
fi

# An HTTPRoute needs a Gateway to attach to.
printf '==> helm template: httpRoute.enabled without parentRefs fails\n'
if helm template kubebench "$chart" --set httpRoute.enabled=true >/dev/null 2>&1; then
  die "httpRoute.enabled rendered without httpRoute.parentRefs; it must fail"
fi

# A new identity provider secret or CA bundle must replace the pod, which
# reads them only at start.
printf '==> helm template: identity secrets and CA bundles roll the pod\n'
identity_args=(
  --set identity.oidc.enabled=true
  --set-string identity.oidc.issuer=https://sso.example.com
  --set-string identity.oidc.clientId=kubebench
  --set identity.ldap.enabled=true
  --set-string identity.ldap.url=ldaps://dc1.example.com
  --set-string identity.ldap.bindDN=cn=svc
  --set-string identity.ldap.userBaseDN=dc=example
)
identity_checksum() {
  helm template kubebench "$chart" --show-only templates/deployment.yaml "${identity_args[@]}" "$@" |
    sed -n 's/^ *checksum\/identity: *//p'
}
base="$(identity_checksum --set-string identity.oidc.clientSecret=one,identity.ldap.bindPassword=one)"
[[ -n "$base" ]] || die "the pod template has no checksum/identity annotation"
[[ "$(identity_checksum --set-string identity.oidc.clientSecret=one,identity.ldap.bindPassword=one \
  --set-string resources.limits.memory=1Gi)" == "$base" ]] ||
  die "checksum/identity changed with an unrelated value"
for change in identity.oidc.clientSecret=two,identity.ldap.bindPassword=one \
  identity.oidc.clientSecret=one,identity.ldap.bindPassword=two \
  identity.oidc.clientSecret=one,identity.ldap.bindPassword=one,identity.oidc.caBundle=ca \
  identity.oidc.clientSecret=one,identity.ldap.bindPassword=one,identity.ldap.caBundle=ca; do
  [[ "$(identity_checksum --set-string "$change")" != "$base" ]] ||
    die "checksum/identity did not change with $change"
done

# The CRD catalog has the Gateway API schemas (HTTPRoute) that kubeconform lacks.
crd_schemas='https://raw.githubusercontent.com/datreeio/CRDs-catalog/main/{{.Group}}/{{.ResourceKind}}_{{.ResourceAPIVersion}}.json'
kubeconform_args=(-strict -summary -skip Route -schema-location default -schema-location "$crd_schemas")
if [[ -n "${KUBECONFORM_CACHE:-}" ]]; then
  mkdir -p "$KUBECONFORM_CACHE"
  kubeconform_args+=(-cache "$KUBECONFORM_CACHE")
fi
for version in "${kube_versions[@]}"; do
  printf '==> kubeconform: Kubernetes %s\n' "$version"
  kubeconform "${kubeconform_args[@]}" -kubernetes-version "$version" \
    "$work"/*.yaml "$root"/deploy/{kubernetes,openshift}/kubebench.yaml
done
