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
#
# E2E_IDP=1 adds the identity-provider scenarios (e2e/13-identity-providers):
# an OIDC provider and an LDAP directory run in the first cluster (images
# pinned by digest, pulled once), reached through port forwards, and
# KubeBench starts with both configured. This is the full pre-release run:
#
#   E2E_IDP=1 make e2e-k3d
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
# The identity-provider fixtures (E2E_IDP=1), pinned by digest.
OIDC_IMAGE=quay.io/keycloak/keycloak:26.4@sha256:9409c59bdfb65dbffa20b11e6f18b8abb9281d480c7ca402f51ed3d5977e6007
LDAP_IMAGE=osixia/openldap:1.5.0@sha256:18742e9c449c9c1afe129d3f2f3ee15fb34cc43e5f940a20f3399728f41d7c28
E2E_IMAGE=${E2E_IMAGE:-busybox:1.37}
export E2E_IMAGE
for tool in k3d docker kubectl curl node; do command -v "$tool" >/dev/null || die "$tool not found"; done
if [[ "${E2E_IDP:-}" == 1 ]]; then command -v jq >/dev/null || die "jq not found (needed with E2E_IDP=1)"; else unset E2E_IDP; fi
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
forwards=()

# shellcheck disable=SC2317,SC2329 # invoked by the EXIT trap
cleanup() {
  local code=$?
  trap - EXIT INT TERM
  if [[ -n "$server_pid" ]]; then kill "$server_pid" 2>/dev/null || true; wait "$server_pid" 2>/dev/null || true; fi
  for p in "${forwards[@]}"; do kill "$p" 2>/dev/null || true; done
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
# The images the nodes get from here, saved once for this platform only:
# a multi-platform index without the other platforms' layers cannot be
# imported. The fixtures' images are pulled by their pinned digest and
# tagged; the nodes run that tag and never pull it (imagePullPolicy: Never).
platform="linux/$(docker version --format '{{.Server.Arch}}')"
# (Docker before 28 has no --platform and keeps one platform per image anyway.)
save() { docker save --platform "$platform" -o "$1" "${@:2}" 2>/dev/null || docker save -o "$1" "${@:2}"; }
idp_tags=()
if [[ -n "${E2E_IDP:-}" ]]; then
  for ref in "$OIDC_IMAGE" "$LDAP_IMAGE"; do
    pull "${ref%%:*}@${ref#*@}"
    docker tag "${ref%%:*}@${ref#*@}" "${ref%@*}"
    idp_tags+=("${ref%@*}")
  done
  save "$tmp/idp-images.tar" "${idp_tags[@]}"
fi
save "$tmp/images.tar" "$E2E_IMAGE"

# create_cluster NAME KUBECONFIG-FILE [TAR...]: imports images.tar and the
# TARs, and checks that the node has each image (k3d does not report a
# failed import).
create_cluster() {
  local name=$1 config=$2 ref
  shift 2
  k3d cluster create "$name" --image "$K3S_IMAGE" --servers 1 --agents 0 --no-lb \
    --api-port "127.0.0.1:$(free_port)" --timeout 180s \
    --kubeconfig-update-default=false --kubeconfig-switch-context=false >>"$out/k3d-$name.log" 2>&1
  (umask 077; k3d kubeconfig get "$name" >"$config")
  k3d image import "$tmp/images.tar" "$@" -c "$name" >>"$out/k3d-$name.log" 2>&1
  for ref in "$E2E_IMAGE" ${1:+"${idp_tags[@]}"}; do
    docker exec "k3d-$name-server-0" crictl inspecti -q "$ref" >/dev/null 2>&1 \
      || { echo "e2e-k3d: $ref was not imported into $name" >&2; return 1; }
  done
  kubectl --kubeconfig "$config" wait --for=condition=Ready node --all --timeout=120s >/dev/null
}

log "creating clusters kb-e2e-$run-a and kb-e2e-$run-b ($K3S_IMAGE)"
clusters=("kb-e2e-$run-a" "kb-e2e-$run-b")
create_cluster "${clusters[0]}" "$tmp/a.yaml" ${E2E_IDP:+"$tmp/idp-images.tar"} & a=$!
create_cluster "${clusters[1]}" "$tmp/b.yaml" & b=$!
ok=1
wait "$a" || ok=
wait "$b" || ok=
[[ -n "$ok" ]] || { tail -n 20 "$out"/k3d-*.log >&2; die "a cluster could not be created (logs: $out)"; }
export KUBECONFIG="$tmp/a.yaml" KUBECONFIG2="$tmp/b.yaml"
unset E2E_SINGLE_CLUSTER

secret() { node -e 'console.log(require("crypto").randomBytes(18).toString("base64url"))'; }
port=$(free_port)
export KUBEBENCH_URL="http://127.0.0.1:$port"
KUBEBENCH_ADMIN_PASSWORD=$(secret)
export KUBEBENCH_ADMIN_PASSWORD
mkdir -m 700 "$tmp/data"
# The server's settings: a fresh data directory, the first cluster seeded from KUBECONFIG.
server_env=(
  "KUBEBENCH_LISTEN_ADDR=127.0.0.1:$port"
  "KUBEBENCH_ADMIN_PASSWORD=$KUBEBENCH_ADMIN_PASSWORD"
)

# The identity-provider fixtures in the first cluster, namespace
# kubebench-e2e-idp: users, groups and names as e2e/13-identity-providers
# expects them. Both providers listen on loopback ports forwarded to the
# pods, so KubeBench and the browser reach them at the same addresses.
deploy_idp() {
  local ns=kubebench-e2e-idp oidc_port ldap_port client_secret ldap_admin_password realm ldif issuer
  local k=(kubectl --kubeconfig "$KUBECONFIG" --request-timeout=60s -n "$ns")
  oidc_port=$(free_port)
  ldap_port=$(free_port)
  client_secret=$(secret)
  ldap_admin_password=$(secret)
  E2E_IDP_PASSWORD=$(secret)
  export E2E_IDP_PASSWORD
  realm=$(jq -n --arg url "$KUBEBENCH_URL" --arg secret "$client_secret" --arg password "$E2E_IDP_PASSWORD" '{
    realm: "kubebench-e2e", enabled: true, sslRequired: "none",
    groups: [{name: "kubebench-e2e-operators"}, {name: "kubebench:role:admin"}],
    clients: [{
      clientId: "kubebench", enabled: true, publicClient: false, secret: $secret,
      standardFlowEnabled: true, directAccessGrantsEnabled: false,
      redirectUris: [$url + "/api/auth/oidc/callback"],
      attributes: {"pkce.code.challenge.method": "S256", "post.logout.redirect.uris": ($url + "/")},
      protocolMappers: [{
        name: "groups", protocol: "openid-connect", protocolMapper: "oidc-group-membership-mapper",
        config: {"claim.name": "groups", "full.path": "false", "id.token.claim": "true",
                 "access.token.claim": "true", "userinfo.token.claim": "true"}
      }]
    }],
    users: [{
      username: "idp-ann", enabled: true, email: "ann@example.org", emailVerified: true,
      firstName: "Ann", lastName: "Example",
      credentials: [{type: "password", value: $password, temporary: false}],
      groups: ["/kubebench-e2e-operators", "/kubebench:role:admin"]
    }]
  }')
  ldif=$(cat <<LDIF
dn: ou=people,dc=example,dc=org
objectClass: organizationalUnit
ou: people

dn: ou=groups,dc=example,dc=org
objectClass: organizationalUnit
ou: groups

dn: uid=idp-ben,ou=people,dc=example,dc=org
objectClass: inetOrgPerson
uid: idp-ben
cn: Ben Example
sn: Example
mail: ben@example.org
userPassword: $E2E_IDP_PASSWORD

dn: cn=kubebench-e2e-viewers,ou=groups,dc=example,dc=org
objectClass: groupOfNames
cn: kubebench-e2e-viewers
member: uid=idp-ben,ou=people,dc=example,dc=org

dn: cn=kubebench:role:admin,ou=groups,dc=example,dc=org
objectClass: groupOfNames
cn: kubebench:role:admin
member: uid=idp-ben,ou=people,dc=example,dc=org
LDIF
)
  log "deploying the identity-provider fixtures (namespace $ns)"
  kubectl --kubeconfig "$KUBECONFIG" --request-timeout=60s create namespace "$ns" >/dev/null
  "${k[@]}" create secret generic idp --from-literal=realm.json="$realm" \
    --from-literal=directory.ldif="$ldif" --from-literal=ldap-admin-password="$ldap_admin_password" >/dev/null
  "${k[@]}" apply -f - >/dev/null <<YAML
apiVersion: apps/v1
kind: Deployment
metadata: {name: oidc}
spec:
  selector: {matchLabels: {app: oidc}}
  template:
    metadata: {labels: {app: oidc}}
    spec:
      containers:
        - name: oidc
          image: ${OIDC_IMAGE%@*}
          imagePullPolicy: Never
          args: [start-dev, --import-realm, --http-port=8080, --health-enabled=true, "--hostname=http://127.0.0.1:$oidc_port"]
          readinessProbe:
            httpGet: {path: /health/ready, port: 9000}
            periodSeconds: 3
            failureThreshold: 100
          volumeMounts: [{name: realm, mountPath: /opt/keycloak/data/import, readOnly: true}]
      volumes: [{name: realm, secret: {secretName: idp, items: [{key: realm.json, path: realm.json}]}}]
---
apiVersion: apps/v1
kind: Deployment
metadata: {name: ldap}
spec:
  selector: {matchLabels: {app: ldap}}
  template:
    metadata: {labels: {app: ldap}}
    spec:
      containers:
        - name: ldap
          image: ${LDAP_IMAGE%@*}
          imagePullPolicy: Never
          # The seed must be a regular file in the bootstrap directory; a low
          # descriptor limit keeps the directory server's memory small.
          command: [/bin/sh, -c]
          args:
            - mkdir -p /container/service/slapd/assets/config/bootstrap/ldif/custom &&
              cp /seed/directory.ldif /container/service/slapd/assets/config/bootstrap/ldif/custom/ &&
              ulimit -n 1024 && exec /container/tool/run --copy-service
          env:
            - {name: LDAP_ORGANISATION, value: KubeBench e2e}
            - {name: LDAP_DOMAIN, value: example.org}
            - {name: LDAP_TLS, value: "false"}
            - {name: LDAP_ADMIN_PASSWORD, valueFrom: {secretKeyRef: {name: idp, key: ldap-admin-password}}}
          readinessProbe:
            exec:
              command:
                - /bin/sh
                - -c
                - >-
                  ldapsearch -x -H ldap://127.0.0.1 -D cn=admin,dc=example,dc=org -w "\$LDAP_ADMIN_PASSWORD"
                  -b ou=groups,dc=example,dc=org "(member=uid=idp-ben,ou=people,dc=example,dc=org)" cn
                  | grep -q "^cn: kubebench:role:admin"
            periodSeconds: 3
            failureThreshold: 100
          volumeMounts: [{name: seed, mountPath: /seed, readOnly: true}]
      volumes: [{name: seed, secret: {secretName: idp, items: [{key: directory.ldif, path: directory.ldif}]}}]
YAML
  if ! "${k[@]}" wait --for=condition=Available deployment/oidc deployment/ldap --timeout=300s >/dev/null; then
    "${k[@]}" get pods,events >&2 || true
    die "the identity-provider fixtures did not start"
  fi
  "${k[@]}" port-forward deployment/oidc "$oidc_port:8080" >>"$out/port-forward.log" 2>&1 &
  forwards+=($!)
  "${k[@]}" port-forward deployment/ldap "$ldap_port:389" >>"$out/port-forward.log" 2>&1 &
  forwards+=($!)
  issuer="http://127.0.0.1:$oidc_port/realms/kubebench-e2e"
  for _ in $(seq 60); do curl -fsS -o /dev/null "$issuer/.well-known/openid-configuration" 2>/dev/null && break; sleep 0.5; done
  curl -fsS -o /dev/null "$issuer/.well-known/openid-configuration" || die "the OIDC provider is not answering at $issuer"
  server_env+=(
    "KUBEBENCH_PUBLIC_URL=$KUBEBENCH_URL"
    "KUBEBENCH_OIDC_ISSUER=$issuer"
    "KUBEBENCH_OIDC_CLIENT_ID=kubebench"
    "KUBEBENCH_OIDC_CLIENT_SECRET=$client_secret"
    "KUBEBENCH_OIDC_NAME=Test SSO"
    "KUBEBENCH_LDAP_URL=ldap://127.0.0.1:$ldap_port"
    "KUBEBENCH_LDAP_NAME=Test directory"
    "KUBEBENCH_LDAP_BIND_DN=cn=admin,dc=example,dc=org"
    "KUBEBENCH_LDAP_BIND_PASSWORD=$ldap_admin_password"
    "KUBEBENCH_LDAP_USER_BASE_DN=ou=people,dc=example,dc=org"
    "KUBEBENCH_LDAP_GROUP_BASE_DN=ou=groups,dc=example,dc=org"
  )
}
[[ -z "${E2E_IDP:-}" ]] || deploy_idp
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
