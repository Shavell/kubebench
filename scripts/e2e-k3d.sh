#!/usr/bin/env bash
# The whole end-to-end run in one command: creates two disposable k3d
# clusters, starts KubeBench on a fresh data directory, runs scripts/e2e.sh
# with both clusters (the two-tab scenario is mandatory) and removes
# everything again, also after a failure. CI runs the same script
# (.github/workflows/e2e.yml).
#
#   make build && scripts/e2e-k3d.sh                 # bin/kubebench
#   scripts/e2e-k3d.sh --binary path/to/kubebench    # another binary
#   scripts/e2e-k3d.sh --image kubebench:e2e         # a local image (host network)
#
# Needs k3d, docker, kubectl, curl, node with `npm ci` done and the Playwright
# Chromium (`npx playwright install chromium`). Images missing locally are
# pulled once: the k3s node image (K3S_IMAGE, default rancher/k3s:v1.37.4-k3s1)
# and the workload image (E2E_IMAGE, default busybox:1.37).
# E2E_OUTPUT names a directory for the server and k3d logs (default: a new
# temporary directory). The clusters are named kb-e2e-<run>-a and -b; their
# kubeconfigs are temporary files, and the default kubeconfig is never read
# or changed.
set -euo pipefail

root=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
cd "$root"

die() { echo "e2e-k3d: $*" >&2; exit 2; }
log() { echo "e2e-k3d: $*"; }

binary=bin/kubebench
image=
while [[ $# -gt 0 ]]; do
  case "$1" in
    --binary) binary=${2:?--binary needs a path}; image=; shift 2 ;;
    --image) image=${2:?--image needs an image reference}; shift 2 ;;
    -h | --help) sed -n '2,20p' "$0"; exit 0 ;;
    *) die "unknown argument: $1 (see --help)" ;;
  esac
done

K3S_IMAGE=${K3S_IMAGE:-rancher/k3s:v1.37.4-k3s1}
E2E_IMAGE=${E2E_IMAGE:-busybox:1.37}
export E2E_IMAGE
for tool in k3d docker kubectl curl node; do command -v "$tool" >/dev/null || die "$tool not found"; done
[[ -d node_modules/@playwright/test ]] || die "run npm ci first"
if [[ -n "$image" ]]; then
  docker image inspect "$image" >/dev/null 2>&1 || die "image $image not found locally (build it first)"
else
  [[ -x "$binary" ]] || die "$binary not found (run make build, or pass --binary or --image)"
fi

run="$(date +%H%M%S)-$$"
tmp=$(mktemp -d "${TMPDIR:-/tmp}/kb-e2e.XXXXXX")
chmod 700 "$tmp"
out=${E2E_OUTPUT:-$(mktemp -d "${TMPDIR:-/tmp}/kb-e2e-output.XXXXXX")}
mkdir -p "$out"
# k3d also reads (and on delete edits) the default kubeconfig: show it an empty one.
: >"$tmp/empty.yaml"
k3d() { KUBECONFIG="$tmp/empty.yaml" command k3d "$@"; }
clusters=()
server_pid=
container=

# shellcheck disable=SC2317,SC2329 # invoked by the EXIT trap
cleanup() {
  local code=$?
  trap - EXIT INT TERM
  if [[ -n "$server_pid" ]]; then kill "$server_pid" 2>/dev/null || true; wait "$server_pid" 2>/dev/null || true; fi
  if [[ -n "$container" ]]; then
    docker logs "$container" >"$out/server.log" 2>&1 || true
    docker rm -f "$container" >/dev/null 2>&1 || true
  fi
  for c in "${clusters[@]}"; do
    k3d cluster delete "$c" >>"$out/k3d.log" 2>&1 || { echo "e2e-k3d: could not delete cluster $c" >&2; code=1; }
  done
  rm -rf "$tmp"
  log "exit $code (logs: $out)"
  exit "$code"
}
trap cleanup EXIT
trap 'exit 130' INT TERM

free_port() { node -e 'const s=require("net").createServer().listen(0,"127.0.0.1",()=>{console.log(s.address().port);s.close()})'; }
pull() { docker image inspect "$1" >/dev/null 2>&1 || docker pull -q "$1" >/dev/null; }

pull "$K3S_IMAGE"
pull "$E2E_IMAGE"

# create_cluster NAME KUBECONFIG-FILE
create_cluster() {
  k3d cluster create "$1" --image "$K3S_IMAGE" --servers 1 --agents 0 --no-lb \
    --api-port "127.0.0.1:$(free_port)" --timeout 180s \
    --kubeconfig-update-default=false --kubeconfig-switch-context=false >>"$out/k3d-$1.log" 2>&1
  (umask 077; k3d kubeconfig get "$1" >"$2")
  k3d image import "$E2E_IMAGE" -c "$1" >>"$out/k3d-$1.log" 2>&1
  kubectl --kubeconfig "$2" wait --for=condition=Ready node --all --timeout=120s >/dev/null
}

log "creating clusters kb-e2e-$run-a and kb-e2e-$run-b ($K3S_IMAGE)"
clusters=("kb-e2e-$run-a" "kb-e2e-$run-b")
create_cluster "${clusters[0]}" "$tmp/a.yaml" & a=$!
create_cluster "${clusters[1]}" "$tmp/b.yaml" & b=$!
ok=1
wait "$a" || ok=
wait "$b" || ok=
[[ -n "$ok" ]] || { tail -n 20 "$out"/k3d-*.log >&2; die "a cluster could not be created (logs: $out)"; }
export KUBECONFIG="$tmp/a.yaml" KUBECONFIG2="$tmp/b.yaml"
unset E2E_SINGLE_CLUSTER

port=$(free_port)
export KUBEBENCH_URL="http://127.0.0.1:$port"
KUBEBENCH_ADMIN_PASSWORD=$(node -e 'console.log(require("crypto").randomBytes(18).toString("base64url"))')
export KUBEBENCH_ADMIN_PASSWORD
mkdir -m 700 "$tmp/data"
# The server's settings: a fresh data directory, the first cluster seeded from KUBECONFIG.
server_env=(
  "KUBEBENCH_LISTEN_ADDR=127.0.0.1:$port"
  "KUBEBENCH_ADMIN_PASSWORD=$KUBEBENCH_ADMIN_PASSWORD"
)
if [[ -n "$image" ]]; then
  log "starting $image on $KUBEBENCH_URL"
  container="kb-e2e-$run"
  env_args=()
  for e in "${server_env[@]}"; do env_args+=(-e "$e"); done
  docker run -d --name "$container" --network host --user "$(id -u):$(id -g)" \
    -v "$tmp/data:/data" -v "$KUBECONFIG:/kubeconfig/a.yaml:ro" -e KUBECONFIG=/kubeconfig/a.yaml \
    "${env_args[@]}" "$image" >/dev/null
else
  log "starting $binary on $KUBEBENCH_URL"
  env "${server_env[@]}" KUBEBENCH_DATA_DIR="$tmp/data" KUBEBENCH_DB="$tmp/data/kubebench.db" \
    "$binary" >"$out/server.log" 2>&1 &
  server_pid=$!
fi
for _ in $(seq 120); do
  curl -fsS -o /dev/null "$KUBEBENCH_URL/healthz" 2>/dev/null && break
  if [[ -n "$server_pid" ]] && ! kill -0 "$server_pid" 2>/dev/null; then break; fi
  sleep 0.5
done
curl -fsS -o /dev/null "$KUBEBENCH_URL/healthz" || { tail -n 20 "$out/server.log" >&2 || true; die "KubeBench did not start (logs: $out)"; }

code=0
scripts/e2e.sh || code=$?
exit "$code"
