#!/usr/bin/env bash
# Upgrade test: installs an earlier release, fills it with data through the
# API, upgrades it to the candidate and checks that everything is still
# there and that the database was migrated (with the pre-migration backup
# when the schema changed). Two installations:
#
#   helm    the published chart of the earlier release (with its image and a
#           PersistentVolumeClaim) on a disposable cluster, upgraded with
#           `helm upgrade` to charts/kubebench and the candidate image;
#   binary  the earlier release's linux archive from GitHub with a data
#           directory, replaced by the candidate binary.
#
#   scripts/test-upgrade.sh --kubeconfig FILE --image kubebench:candidate \
#     --binary bin/kubebench [--from v0.13.0] [--only helm|binary]
#
# --from defaults to the newest stable vX.Y.Z tag before HEAD. --image must
# be a local image with a tag; it is loaded into the cluster (k3d or kind,
# from the context name). The kubeconfig's current context must be a k3d,
# kind or minikube cluster (UPGRADE_ALLOW_ANY_CLUSTER=1 overrides); the test
# works in a namespace of its own and removes it afterwards. Downloads: the
# release archive and checksums (KUBEBENCH_RELEASES, default the GitHub
# releases of the project), the chart (KUBEBENCH_CHARTS) and the images the
# cluster pulls. Needs kubectl, helm, curl, jq, sha256sum and tar.
# shellcheck disable=SC2015 # `check && pass || fail`: pass only prints, it never fails
set -euo pipefail

root=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
cd "$root"

die() { echo "test-upgrade: $*" >&2; exit 2; }
log() { echo "test-upgrade: $*"; }
fail() { echo "test-upgrade: FAIL: $*" >&2; failures=$((failures + 1)); }
pass() { echo "test-upgrade: ok   $*"; }

kubeconfig='' image='' binary='' from='' only=''
while [[ $# -gt 0 ]]; do
  case "$1" in
    --kubeconfig) kubeconfig=${2:?}; shift 2 ;;
    --image) image=${2:?}; shift 2 ;;
    --binary) binary=${2:?}; shift 2 ;;
    --from) from=${2:?}; shift 2 ;;
    --only) only=${2:?}; shift 2 ;;
    -h | --help) sed -n '2,25p' "$0"; exit 0 ;;
    *) die "unknown argument: $1 (see --help)" ;;
  esac
done
[[ -z "$only" || "$only" == helm || "$only" == binary ]] || die "--only takes helm or binary"
do_helm=; do_binary=
[[ "$only" == binary ]] || do_helm=1
[[ "$only" == helm ]] || do_binary=1

RELEASES=${KUBEBENCH_RELEASES:-https://github.com/Shavell/kubebench/releases/download}
CHARTS=${KUBEBENCH_CHARTS:-oci://ghcr.io/shavell/charts}
HELPER_IMAGE=${HELPER_IMAGE:-busybox:1.37}
for tool in kubectl curl jq sha256sum tar od python3; do command -v "$tool" >/dev/null || die "$tool not found"; done
[[ -n "$kubeconfig" ]] || die "--kubeconfig is required (a disposable cluster)"
[[ "$kubeconfig" != *:* && -r "$kubeconfig" ]] || die "--kubeconfig must name one readable file"
kc() { kubectl --kubeconfig "$kubeconfig" --request-timeout=60s "$@"; }
context=$(kubectl --kubeconfig "$kubeconfig" config current-context) || die "no current context in $kubeconfig"
if [[ "${UPGRADE_ALLOW_ANY_CLUSTER:-}" != 1 && ! "$context" =~ ^(k3d|kind|minikube)- ]]; then
  die "context '$context' is not a disposable k3d/kind/minikube cluster (UPGRADE_ALLOW_ANY_CLUSTER=1 overrides)"
fi
kc get --raw /version >/dev/null || die "the cluster of $kubeconfig is not reachable"
if [[ -n "$do_helm" ]]; then
  command -v helm >/dev/null || die "helm not found"
  [[ -n "$image" ]] || die "--image is required for the helm test (or --only binary)"
  [[ "${image##*/}" == *:* && "$image" != *@* ]] || die "--image needs a tag (repository:tag)"
  command -v docker >/dev/null || die "docker not found (the candidate image is loaded from it)"
  docker image inspect "$image" >/dev/null 2>&1 || die "image $image not found locally"
fi
if [[ -n "$do_binary" ]]; then
  [[ -n "$binary" && -x "$binary" ]] || die "--binary must name the candidate binary (or --only helm)"
  [[ "$(uname -s)" == Linux ]] || die "the binary test runs on Linux"
fi

# The earlier release: the newest stable tag before HEAD.
if [[ -z "$from" ]]; then
  from=$(git describe --tags --abbrev=0 --match 'v[0-9]*.[0-9]*.[0-9]*' --exclude '*-*' HEAD^ 2>/dev/null) \
    || die "no earlier release tag found; pass --from"
fi
[[ "$from" =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]] || die "--from must be a release like v0.13.0, got '$from'"
fromver=${from#v}
# The candidate's schema version: the number of migration steps in its source.
latest=$(grep -cE '^[[:space:]]+migrateV[0-9]+,$' backend/internal/store/migrate.go)
[[ "$latest" -gt 0 ]] || die "cannot read the schema version from backend/internal/store/migrate.go"
log "upgrading $from to the candidate (schema v$latest) on context $context"

run="$(date +%H%M%S)-$$"
tmp=$(mktemp -d "${TMPDIR:-/tmp}/kb-upgrade.XXXXXX")
chmod 700 "$tmp"
ns="kb-upgrade-$run"
failures=0
pids=()
server_pid=
helm_installed=

# shellcheck disable=SC2317,SC2329 # invoked by the EXIT trap
cleanup() {
  local code=$?
  trap - EXIT INT TERM
  [[ -z "$server_pid" ]] || { kill "$server_pid" 2>/dev/null || true; wait "$server_pid" 2>/dev/null || true; }
  for p in "${pids[@]}"; do kill "$p" 2>/dev/null || true; done
  if [[ -n "$helm_installed" ]]; then
    helm --kubeconfig "$kubeconfig" uninstall kubebench -n "$ns" --wait --timeout 2m >/dev/null 2>&1 || true
  fi
  if kc get namespace "$ns" >/dev/null 2>&1; then
    kc delete namespace "$ns" --wait=true --timeout=180s >/dev/null || { echo "test-upgrade: namespace $ns was not removed" >&2; code=1; }
  fi
  rm -rf "$tmp"
  exit "$code"
}
trap cleanup EXIT
trap 'exit 130' INT TERM

free_port() { python3 -c 'import socket; s=socket.socket(); s.bind(("127.0.0.1",0)); print(s.getsockname()[1])'; }
secret() { head -c 18 /dev/urandom | base64 | tr -d '/+='; }

# api JAR METHOD PATH [BODY]: the KubeBench API at $url with a cookie jar.
# Prints the answer; on an error status prints it to stderr and fails.
api() {
  local args=(-sS -b "$1" -c "$1" -X "$2" -H 'Content-Type: application/json' -w '\n%{http_code}') out status
  [[ -z "$cluster_id" ]] || args+=(-H "X-KubeBench-Cluster: $cluster_id")
  [[ $# -lt 4 ]] || args+=(--data-binary "$4")
  out=$(curl "${args[@]}" "$url$3") || return 1
  status=${out##*$'\n'}
  out=${out%$'\n'*}
  if [[ "$status" != 2* ]]; then
    echo "test-upgrade: $2 ${3%%\?*} answered $status: ${out:0:300}" >&2
    return 1
  fi
  printf '%s\n' "$out"
}
wait_healthy() {
  for _ in $(seq 120); do
    curl -fsS -o /dev/null "$url/healthz" 2>/dev/null && return 0
    sleep 0.5
  done
  return 1
}

# A kubeconfig that names a cluster no one can reach: registering it stores
# it without connecting, and it holds no credential worth keeping.
pasted=$(jq -n '{apiVersion:"v1",kind:"Config","current-context":"upgrade",
  clusters:[{name:"upgrade",cluster:{server:"https://127.0.0.1:1"}}],
  contexts:[{name:"upgrade",context:{cluster:"upgrade",user:"upgrade"}}],
  users:[{name:"upgrade",user:{token:"unused"}}]}')
admin_password=$(secret)
user_password=$(secret)

# activate JAR: makes the first cluster the session's active one (notes
# need one) and names it in the X-KubeBench-Cluster header of later calls;
# releases before v0.9 only take the cluster's name.
cluster_id=
activate() {
  local first
  cluster_id=
  first=$(api "$1" GET /api/clusters | jq -c '.[0]')
  api "$1" POST "/api/clusters/activate?id=$(jq -r .id <<<"$first")" >/dev/null 2>&1 \
    || api "$1" POST "/api/clusters/activate?name=$(jq -r '.name | @uri' <<<"$first")" >/dev/null
  cluster_id=$(jq -r .id <<<"$first")
}

# seed INITIAL-ADMIN-PASSWORD: the data the upgrade must keep.
seed() {
  local jar="$tmp/admin.jar" ujar="$tmp/user.jar" first cluster uid
  rm -f "$jar" "$ujar"
  cluster_id=
  api "$jar" POST /api/auth/login "$(jq -n --arg p "$1" '{username:"admin",password:$p}')" >/dev/null
  api "$jar" POST /api/auth/password "$(jq -n --arg o "$1" --arg n "$admin_password" '{currentPassword:$o,newPassword:$n}')" >/dev/null
  api "$jar" POST /api/auth/login "$(jq -n --arg p "$admin_password" '{username:"admin",password:$p}')" >/dev/null
  cluster=$(api "$jar" GET /api/clusters | jq -r '.[0].id')
  [[ "$cluster" =~ ^[0-9]+$ ]] || { echo "test-upgrade: no cluster was seeded" >&2; return 1; }
  activate "$jar"
  first=$(secret)
  uid=$(api "$jar" POST /api/users "$(jq -n --arg p "$first" '{username:"upgrade-user",password:$p,role:"user"}')" | jq -r .id)
  api "$jar" PUT "/api/users/$uid/clusters" "$(jq -n --argjson c "$cluster" '{assignments:[{clusterId:$c,role:"viewer"}]}')" >/dev/null
  api "$ujar" POST /api/auth/login "$(jq -n --arg p "$first" '{username:"upgrade-user",password:$p}')" >/dev/null
  api "$ujar" POST /api/auth/password "$(jq -n --arg o "$first" --arg n "$user_password" '{currentPassword:$o,newPassword:$n}')" >/dev/null
  api "$jar" POST /api/clusters "$(jq -n --arg c "$pasted" '{name:"upgrade-pasted",content:$c}')" >/dev/null
  api "$jar" POST /api/settings/auth/mappings '{"group":"upgrade-admins","role":"admin"}' >/dev/null
  api "$jar" POST /api/plugins/notes/notes/personal \
    '{"title":"upgrade note","body":"kept across the upgrade","tags":["upgrade"],"pinned":false,"global":true}' >/dev/null
}

# verify WHAT: the seeded data, read through the upgraded server.
verify() {
  local jar="$tmp/check.jar" ujar="$tmp/check-user.jar" version
  rm -f "$jar" "$ujar"
  cluster_id=
  curl -fsS "$url/healthz" | jq -e '.status == "ok"' >/dev/null && pass "$1: /healthz" || fail "$1: /healthz"
  version=$(curl -fsS "$url/api/version" | jq -r .version)
  [[ "$version" != "$fromver" ]] && pass "$1: runs the candidate ($version)" || fail "$1: still runs $version"
  if api "$jar" POST /api/auth/login "$(jq -n --arg p "$admin_password" '{username:"admin",password:$p}')" \
    | jq -e '.mustChangePassword == false' >/dev/null; then pass "$1: admin signs in with the changed password"
  else fail "$1: admin sign-in"; return; fi
  api "$ujar" POST /api/auth/login "$(jq -n --arg p "$user_password" '{username:"upgrade-user",password:$p}')" >/dev/null \
    && pass "$1: the seeded user signs in" || fail "$1: the seeded user cannot sign in"
  api "$jar" GET /api/users | jq -e 'any(.[]; .username == "upgrade-user")' >/dev/null \
    && pass "$1: users kept" || fail "$1: the seeded user is missing"
  api "$jar" GET /api/clusters | jq -e 'any(.[]; .name == "upgrade-pasted") and length >= 2' >/dev/null \
    && pass "$1: cluster registrations kept" || fail "$1: a cluster registration is missing"
  api "$jar" GET /api/settings/auth/mappings | jq -e 'any(.[]; .group == "upgrade-admins" and .role == "admin")' >/dev/null \
    && pass "$1: group mappings kept" || fail "$1: the group mapping is missing"
  activate "$jar" || fail "$1: cannot activate the seeded cluster"
  api "$jar" GET '/api/plugins/notes/notes?scope=personal&clusters=all&body=true' \
    | jq -e 'any(.items[]; .title == "upgrade note" and .body == "kept across the upgrade")' >/dev/null \
    && pass "$1: notes kept" || fail "$1: the note is missing"
}

# check_schema WHAT BEFORE AFTER FILES: the schema versions read from the
# database header before and after the upgrade, and the files beside it.
check_schema() {
  local what=$1 before=$2 after=$3 files=$4 backup
  backup="kubebench.db.pre-v$latest-from-v$before.bak"
  [[ "$after" == "$latest" ]] && pass "$what: schema v$after" || fail "$what: schema v$after, expected v$latest"
  if [[ "$before" -lt "$latest" ]]; then
    grep -qxF "$backup" <<<"$files" && pass "$what: pre-migration backup $backup" \
      || fail "$what: no pre-migration backup $backup (files: $(echo "$files" | tr '\n' ' '))"
  else
    ! grep -q '\.bak$' <<<"$files" && pass "$what: schema unchanged (v$before), no backup" \
      || fail "$what: a backup without a schema change (files: $(echo "$files" | tr '\n' ' '))"
  fi
}

# PRAGMA user_version is the big-endian 32-bit integer at offset 60 of the
# header; the database must be closed (no -wal file left).
header_version() { od -An -tu1 -j60 -N4 | awk '{print $1*16777216 + $2*65536 + $3*256 + $4}'; }

# load_image REF: makes a local image available to the cluster's nodes. The
# image is saved for this platform only (a multi-platform index without the
# other platforms' layers cannot be imported) and, on k3d, checked on the
# node afterwards: k3d does not report a failed import.
load_image() {
  local tar="$tmp/image.tar" platform
  platform="linux/$(docker version --format '{{.Server.Arch}}')"
  docker save --platform "$platform" -o "$tar" "$1" 2>/dev/null || docker save -o "$tar" "$1" || return 1
  case "$context" in
    k3d-*)
      : >"$tmp/empty.yaml"
      KUBECONFIG="$tmp/empty.yaml" k3d image import "$tar" -c "${context#k3d-}" >/dev/null 2>&1 || return 1
      docker exec "$context-server-0" crictl inspecti -q "$1" >/dev/null 2>&1 ;;
    kind-*) kind load image-archive "$tar" --name "${context#kind-}" >/dev/null ;;
    minikube*) minikube image load "$tar" >/dev/null ;;
    *) return 1 ;;
  esac
}

test_helm() {
  local values="$tmp/values.yaml" pvc pvc_uid claim before after files pf repo tag
  log "helm: installing chart $fromver from $CHARTS in namespace $ns"
  kc create namespace "$ns" >/dev/null
  kc label namespace "$ns" kubebench-upgrade-test=1 >/dev/null
  # What an operator keeps in a values file across upgrades.
  jq -n --arg p "$(secret)" '{auth:{adminPassword:$p}}' >"$values"
  local initial
  initial=$(jq -r .auth.adminPassword "$values")
  if docker image inspect "ghcr.io/shavell/kubebench:$fromver" >/dev/null 2>&1; then load_image "ghcr.io/shavell/kubebench:$fromver" || true; fi
  if docker image inspect "$HELPER_IMAGE" >/dev/null 2>&1; then load_image "$HELPER_IMAGE" || true; fi
  helm --kubeconfig "$kubeconfig" install kubebench "$CHARTS/kubebench" --version "$fromver" -n "$ns" \
    -f "$values" --wait --timeout 5m >"$tmp/helm-install.log" 2>&1 \
    || { cat "$tmp/helm-install.log" >&2; fail "helm: install of $fromver"; return; }
  helm_installed=1
  forward() {
    local port
    port=$(free_port)
    kc -n "$ns" port-forward deploy/kubebench "$port:9876" >/dev/null 2>&1 &
    pf=$!
    pids+=("$pf")
    url="http://127.0.0.1:$port"
    wait_healthy
  }
  forward || { fail "helm: $fromver is not answering"; return; }
  seed "$initial" || { fail "helm: seeding $fromver failed"; return; }
  kill "$pf" 2>/dev/null || true
  claim_of() { kc -n "$ns" get "$1" -o jsonpath='{.spec.template.spec.volumes[?(@.name=="data")].persistentVolumeClaim.claimName}{.spec.volumes[?(@.name=="data")].persistentVolumeClaim.claimName}' || true; }
  pvc=$(claim_of deploy/kubebench)
  pvc_uid=$(kc -n "$ns" get pvc "$pvc" -o jsonpath='{.metadata.uid}' 2>/dev/null || true)
  [[ -n "$pvc" && -n "$pvc_uid" ]] || { fail "helm: $fromver has no PersistentVolumeClaim for its data"; return; }

  # Stop the old release cleanly, then read its schema version from the volume.
  inspect() {
    kc -n "$ns" scale deploy/kubebench --replicas=0 >/dev/null
    kc -n "$ns" wait --for=delete pod -l app.kubernetes.io/instance=kubebench --timeout=120s >/dev/null 2>&1 || true
    kc -n "$ns" delete pod inspect --ignore-not-found --wait=true >/dev/null
    kc -n "$ns" apply -f - >/dev/null <<EOF
apiVersion: v1
kind: Pod
metadata: {name: inspect}
spec:
  restartPolicy: Never
  containers:
    - name: inspect
      image: $HELPER_IMAGE
      imagePullPolicy: IfNotPresent
      command: [sh, -c, 'ls -1 /data; echo ---; od -An -tu1 -j60 -N4 /data/kubebench.db']
      volumeMounts: [{name: data, mountPath: /data, readOnly: true}]
  volumes: [{name: data, persistentVolumeClaim: {claimName: $pvc}}]
EOF
    kc -n "$ns" wait --for=jsonpath='{.status.phase}'=Succeeded pod/inspect --timeout=180s >/dev/null || return 1
    kc -n "$ns" logs inspect
    kc -n "$ns" delete pod inspect --wait=true >/dev/null
  }
  local out
  out=$(inspect) || { fail "helm: cannot read the volume of $fromver"; return; }
  before=$(sed -n '/^---$/,$p' <<<"$out" | tail -n 1 | awk '{print $1*16777216 + $2*65536 + $3*256 + $4}')
  sed -n '/^---$/q;p' <<<"$out" | grep -q -- '-wal$' && fail "helm: $fromver left a -wal file (not closed cleanly)"
  log "helm: $fromver wrote schema v$before"

  repo=${image%:*}
  tag=${image##*:}
  load_image "$image" || { fail "helm: cannot load $image into the cluster ($context)"; return; }
  log "helm: upgrading to charts/kubebench with $image"
  if ! helm --kubeconfig "$kubeconfig" upgrade kubebench charts/kubebench -n "$ns" -f "$values" \
    --set "image.repository=$repo" --set "image.tag=$tag" --set image.pullPolicy=IfNotPresent \
    --timeout 5m >"$tmp/helm-upgrade.log" 2>&1; then
    cat "$tmp/helm-upgrade.log" >&2
    fail "helm: upgrade refused (an immutable field or a template error)"
    return
  fi
  pass "helm: helm upgrade accepted"
  kc -n "$ns" scale deploy/kubebench --replicas=1 >/dev/null
  if ! kc -n "$ns" rollout status deploy/kubebench --timeout=180s >/dev/null; then
    kc -n "$ns" logs deploy/kubebench --tail=20 >&2 || true
    fail "helm: the upgraded pod did not become ready (it may not open the database)"
    return
  fi
  pass "helm: the upgraded pod is ready"
  [[ "$(kc -n "$ns" get pvc "$pvc" -o jsonpath='{.metadata.uid}' 2>/dev/null || true)" == "$pvc_uid" ]] \
    && pass "helm: the same PersistentVolumeClaim ($pvc)" || fail "helm: the PersistentVolumeClaim $pvc was replaced"
  claim=$(kc -n "$ns" get pod -l app.kubernetes.io/instance=kubebench -o name | head -n 1)
  claim=${claim:+$(claim_of "$claim")}
  [[ "$claim" == "$pvc" ]] && pass "helm: the upgraded pod mounts it" || fail "helm: the upgraded pod mounts '$claim', not $pvc"
  forward || { fail "helm: the candidate is not answering"; return; }
  verify helm
  kill "$pf" 2>/dev/null || true
  out=$(inspect) || { fail "helm: cannot read the volume after the upgrade"; return; }
  after=$(sed -n '/^---$/,$p' <<<"$out" | tail -n 1 | awk '{print $1*16777216 + $2*65536 + $3*256 + $4}')
  files=$(sed -n '/^---$/q;p' <<<"$out")
  check_schema helm "$before" "$after" "$files"
}

test_binary() {
  local arch archive dir="$tmp/release" data="$tmp/data" port before after files
  case "$(uname -m)" in x86_64) arch=amd64 ;; aarch64 | arm64) arch=arm64 ;; *) die "unsupported machine $(uname -m)" ;; esac
  archive="kubebench_${fromver}_linux_${arch}.tar.gz"
  log "binary: downloading $archive"
  mkdir -p "$dir" "$data"
  chmod 700 "$data"
  curl -fsSL -o "$dir/$archive" "$RELEASES/$from/$archive" || { fail "binary: download of $archive"; return; }
  curl -fsSL -o "$dir/checksums.txt" "$RELEASES/$from/checksums.txt" || { fail "binary: download of checksums.txt"; return; }
  (cd "$dir" && grep -E "  $archive\$" checksums.txt | sha256sum -c --status) || { fail "binary: checksum of $archive"; return; }
  tar -xzf "$dir/$archive" -C "$dir" kubebench
  local initial
  initial=$(secret)
  port=$(free_port)
  url="http://127.0.0.1:$port"
  start() {
    KUBECONFIG="$kubeconfig" KUBEBENCH_LISTEN_ADDR="127.0.0.1:$port" KUBEBENCH_DATA_DIR="$data" \
      KUBEBENCH_DB="$data/kubebench.db" KUBEBENCH_ADMIN_PASSWORD="$initial" "$1" >>"$tmp/server.log" 2>&1 &
    server_pid=$!
    wait_healthy
  }
  stop() { kill "$server_pid"; wait "$server_pid" 2>/dev/null || true; server_pid=; }
  start "$dir/kubebench" || { tail -n 20 "$tmp/server.log" >&2; fail "binary: $from did not start"; return; }
  seed "$initial" || { fail "binary: seeding $from failed"; stop; return; }
  stop
  [[ ! -e "$data/kubebench.db-wal" ]] || fail "binary: $from left a -wal file (not closed cleanly)"
  before=$(header_version <"$data/kubebench.db")
  log "binary: $from wrote schema v$before"
  start "$binary" || { tail -n 20 "$tmp/server.log" >&2; fail "binary: the candidate did not start on the data directory"; return; }
  verify binary
  stop
  after=$(header_version <"$data/kubebench.db")
  files=$(ls -1 "$data")
  check_schema binary "$before" "$after" "$files"
}

[[ -z "$do_helm" ]] || test_helm
[[ -z "$do_binary" ]] || test_binary
if [[ "$failures" -gt 0 ]]; then
  log "$failures check(s) failed"
  exit 1
fi
log "all checks passed ($from -> candidate)"
