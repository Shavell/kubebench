#!/usr/bin/env bash
# Runs the end-to-end suite (e2e/, Playwright + Chromium) against a KubeBench
# you already started on a disposable cluster. It never creates or deletes a
# cluster and downloads nothing: run `npm ci` first and have the Playwright
# Chromium and the workload image (E2E_IMAGE, default busybox:1.37) in place.
#
#   KUBECONFIG=<disposable cluster, cluster admin> \
#   KUBEBENCH_URL=http://127.0.0.1:9876 \
#   KUBEBENCH_ADMIN_PASSWORD=<bootstrap admin password> scripts/e2e.sh
#
# KUBECONFIG2 (a second disposable cluster, another API server) is required
# for the two-tab scenario. E2E_SINGLE_CLUSTER=1 runs without it: the scenario
# then skips with a warning, and the run does not count as a full pass.
# E2E_ALLOW_ANY_CLUSTER=1 skips the check that the context is k3d/kind/minikube.
# E2E_IDP=1 (with E2E_IDP_PASSWORD) runs the identity-provider scenarios,
# which need the fixtures scripts/e2e-k3d.sh deploys; without it they skip.
# scripts/e2e-k3d.sh creates the clusters, starts KubeBench and calls this.
set -euo pipefail

root=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
cd "$root"

die() { echo "e2e: $*" >&2; exit 2; }

[[ -n "${KUBECONFIG:-}" ]] || die "KUBECONFIG is required (the disposable cluster's kubeconfig)"
[[ "$KUBECONFIG" != *:* && -r "$KUBECONFIG" ]] || die "KUBECONFIG must name one readable file"
[[ -n "${KUBEBENCH_URL:-}" ]] || die "KUBEBENCH_URL is required (a running KubeBench)"
[[ -n "${KUBEBENCH_ADMIN_PASSWORD:-}" ]] || die "KUBEBENCH_ADMIN_PASSWORD is required (the bootstrap admin password)"
[[ "${E2E_IDP:-}" != 1 || -n "${E2E_IDP_PASSWORD:-}" ]] \
  || die "E2E_IDP=1 needs E2E_IDP_PASSWORD, the password of the identity-provider users (scripts/e2e-k3d.sh sets both)"
if [[ -n "${KUBECONFIG2:-}" ]]; then
  [[ "$KUBECONFIG2" != *:* && -r "$KUBECONFIG2" ]] || die "KUBECONFIG2 must name one readable file"
elif [[ "${E2E_SINGLE_CLUSTER:-}" == 1 ]]; then
  echo "e2e: WARNING: E2E_SINGLE_CLUSTER=1, the two-tab scenario will be skipped; this is not a full run" >&2
else
  die "KUBECONFIG2 is required (a second disposable cluster for the two-tab scenario); set E2E_SINGLE_CLUSTER=1 to run without it"
fi
command -v kubectl >/dev/null || die "kubectl not found"
command -v node >/dev/null || die "node not found"
[[ -d node_modules/@playwright/test ]] || die "run npm ci first"

kc() { kubectl --kubeconfig "$KUBECONFIG" --request-timeout=60s "$@"; }
for cfg in "$KUBECONFIG" ${KUBECONFIG2:+"$KUBECONFIG2"}; do
  ctx=$(kubectl --kubeconfig "$cfg" config current-context) || die "no current context in $cfg"
  if [[ "${E2E_ALLOW_ANY_CLUSTER:-}" != 1 && ! "$ctx" =~ ^(k3d|kind|minikube)- ]]; then
    die "context '$ctx' is not a disposable k3d/kind/minikube cluster (E2E_ALLOW_ANY_CLUSTER=1 overrides)"
  fi
done
if [[ -n "${KUBECONFIG2:-}" ]]; then
  server() { kubectl --kubeconfig "$1" config view --minify -o 'jsonpath={.clusters[0].cluster.server}'; }
  [[ "$(server "$KUBECONFIG")" != "$(server "$KUBECONFIG2")" ]] || die "KUBECONFIG2 names the same API server as KUBECONFIG"
fi
for cfg in "$KUBECONFIG" ${KUBECONFIG2:+"$KUBECONFIG2"}; do
  kubectl --kubeconfig "$cfg" --request-timeout=60s get --raw /version >/dev/null || die "cluster of $cfg is not reachable"
done
curl -fsS -o /dev/null "${KUBEBENCH_URL%/}/api/version" || die "KubeBench is not answering at $KUBEBENCH_URL"
node -e "
const { chromium } = require('./node_modules/@playwright/test');
if (!require('node:fs').existsSync(chromium.executablePath())) process.exit(1)" 2>/dev/null \
  || die "the Playwright Chromium is not installed locally (this script downloads nothing)"

cd e2e
[[ ! -f .state/run.json ]] || die "previous run state exists, run node e2e/lib/cli.ts teardown first"
rm -rf results.json screenshots test-output
mkdir -p screenshots
before=$(kc get namespaces -o name | sort)
echo "e2e: ${before//$'\n'/ }" | sed 's/namespace\///g; s/^e2e:/e2e: namespaces before:/'

code=0
E2E_WRAPPER=1 npx --no-install playwright test || code=$?

if [[ -f results.json ]]; then
  node summary.mjs || code=1
else
  echo "e2e: no results.json"
  code=1
fi

# Clean up even if the tests or report failed.
if [[ -f .state/run.json ]]; then
  echo "e2e: cleaning up fixtures"
  node lib/cli.ts teardown || code=1
fi
left=$(diff <(echo "$before") <(kc get namespaces -o name | sort) || true)
if [[ -n "$left" ]]; then echo "e2e: namespaces changed after the run:"; echo "$left"; code=1; fi
if [[ -n "$(kc get namespaces,clusterroles,clusterrolebindings,validatingadmissionpolicies,validatingadmissionpolicybindings,customresourcedefinitions,storageclasses,persistentvolumes -l kubebench-e2e/run -o name)" ]]; then
  echo "e2e: fixtures left behind"; code=1
fi
if [[ -n "${KUBECONFIG2:-}" && -n "$(kubectl --kubeconfig "$KUBECONFIG2" --request-timeout=60s get namespaces -l kubebench-e2e/run -o name)" ]]; then
  echo "e2e: fixtures left behind on the second cluster"; code=1
fi

echo "e2e: results e2e/results.json, screenshots e2e/screenshots/ (exit $code)"
exit "$code"
