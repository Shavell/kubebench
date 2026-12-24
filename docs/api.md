# HTTP API reference

The KubeBench server (the Go binary in [`backend/`](../backend)) serves the
web UI and a JSON API under `/api`. This page lists every route as it is
registered in
[`backend/internal/api/routes.go`](../backend/internal/api/routes.go) and in
the `Routes` method of each backend plugin under
[`backend/internal/plugins/`](../backend/internal/plugins). The TypeScript
shapes the UI uses for these answers live in
[`src/data/types.ts`](../src/data/types.ts) and, for plugins, in
`src/plugins/<id>/data/types.ts`. The behaviour behind each route is
specified in [`design.md`](design.md); the section is given where
it matters.

The API is made for the KubeBench UI and external UI plugins. It is not a
stable public API before 1.0: a minor release may change it, and the
CHANGELOG says how. [compatibility.md](compatibility.md) says which routes
and codes 1.0 keeps stable and which stay experimental (the backend plugin
routes, the read passthrough, `GET /api/watch/status`).

## Removed in 0.14

These v0.4 forms were deprecated in v0.11 and are gone
([deprecation rule](releasing.md#compatibility-and-deprecation)); no
response carries a `Deprecation` header any more.

| Removed form | Answer now | Use instead |
|---|---|---|
| `POST /api/clusters` with query parameters (`?name=&path=&address=&context=`) and no JSON body | `400 bad_request` (`request.body_required`); a form body is `415` (`request.json_required`) | a JSON body `{"name", "path" \| "content" \| "address", "context"?}` |
| `PUT /api/users/{id}/clusters` with `{"clusterIds":[…]}` (granted operator) | `400 bad_request` (`request.invalid_json`), also next to `assignments` | `{"assignments":[{"clusterId","role"}]}` |
| the `clusters` field (cluster names) of `GET /api/users` | absent | `assignments[].cluster` |
| `DELETE /api/clusters?name=` | `405 bad_request` | `DELETE /api/clusters/{id}` |
| `POST /api/clusters/activate?name=` | `400 bad_request` (`api.required_params`) | `POST /api/clusters/activate?id=` |

## Conventions

- **Session.** `POST /api/auth/login` sets the HttpOnly cookie
  `kubebench_session` (SameSite=Lax; `Secure` per
  `KUBEBENCH_SECURE_COOKIES`). Every route except the public ones needs it.
- **Active cluster.** Each user has one active cluster. Routes of level
  `read`, `write`, `exec` and `browse`, and every plugin route except the
  Helm repository administration (*global*, below), act on it. Only
  `POST /api/clusters/activate` changes it, and `GET /api/info` picks the
  first usable cluster when none is active.
- **Origin check.** A non-GET request (and a WebSocket upgrade) whose
  `Origin` header does not match the request host is refused with
  `403 forbidden`, and so is a GET of a write or exec route that a
  browser marks `Sec-Fetch-Site: cross-site`.
- **Bodies** are JSON (`Content-Type: application/json`) unless stated.
  They must arrive within one minute. Most query parameters that name an
  object are `ns` and `name`. Every JSON body is read the same way, core
  and plugin routes alike: a non-empty body with another media type (or
  none) is `415 bad_request` (`request.json_required`); a body over the
  route's limit (1 MiB on core routes; `size` names it) is `413
  bad_request` (`request.too_large`); a missing body (also whitespace or
  `null`) where one is required is `request.body_required`, malformed JSON
  or a field the route does not know is `request.invalid_json` (`detail`)
  and more than one JSON value is `request.trailing_data`, all `400
  bad_request`.
- **Query strings** must parse as a whole: a malformed one (a bad `%`
  escape, a `;` separator) is `400 bad_request` (`request.invalid_query`)
  on every route that needs a session (the passthrough included).
- **Request timeout.** Core and plugin routes of level `read`, `write`,
  `exec`, `contribute` and `browse` end after `KUBEBENCH_REQUEST_TIMEOUT`
  (default 30 s) with `504 kubernetes` when the cluster has not answered
  by then. Not limited: admin routes, `GET /api/logs/stream`,
  `GET /api/watch`, `GET /api/exec/ws`, `POST /api/exec` (20 s of its
  own), `POST /api/nodes/drain` (`timeoutSeconds`), `POST /api/pods/debug`
  (waits for the container), the passthrough (60 s of its own), Helm
  install, upgrade, rollback and uninstall (below) and the security
  `POST /scan` (2 minutes of its own).
- **Booleans** in query strings are `true` or `false`, given once;
  anything else (`1`, `TRUE`, an empty value, a repeated parameter) is
  `400 bad_request` (`field.boolean`), except on the passthrough (below).
- **Mutations without a result** answer `{"ok": true}`.
- **Dry runs.** Routes marked *dry-run* take `dryRun=true` (exactly that
  value). Such a request needs only `read`, is not audited and performs a
  real server-side dry run (§3.2). Exception: a dry run of `apply` or
  `edit` that touches a Secret needs `write` and is audited.

### Expected cluster

Read `cluster.id` from the first `GET /api/info` and keep it for the page
or operation. Send `X-KubeBench-Cluster: <id>` on cluster requests. The UI
plugin SDK supplies it automatically. For example, with a session cookie
file and an expected ID of 42, list Deployments with

```sh
curl --fail-with-body --cookie cookies.txt \
  --header 'X-KubeBench-Cluster: 42' "$BASE_URL/api/deployments?ns=default"
```

If the first response has no active cluster, send `X-KubeBench-Cluster: none`
and use `cluster=none` on streams.
Once a cluster is active, even reads with this value return `409 conflict`.
Sign-in, initial selection by `/api/info` and explicit activation still work.

The pin is required on write and exec routes (including dry runs), service
browser session creation and non-GET plugin routes. Reads allow omission.
For EventSource and WebSocket clients, use `cluster=<id>` in the query
instead on `/api/watch`, `/api/logs/stream` and `/api/exec/ws`. Keep the
same ID on reconnect. Administration, authentication and explicit cluster
activation ignore the header.

- A missing required pin returns `428 bad_request` (`cluster.expected_required`).
- A malformed or repeated pin returns `400 bad_request` (`cluster.invalid_expected`).
- A different active cluster returns `409 conflict` (`cluster.changed`).
  Stop and ask the user which cluster to use. Never retry a mutation
  automatically with a new ID.

When an administrator saves the cluster while a request on it is being
handled, the server reads the cluster and the caller's role again and
retries once on the same cluster (a role removed meanwhile refuses the
request as usual). A cluster saved again during that retry returns `409
conflict` (`cluster.updated`); the request can be sent again with the same
ID.

### Access levels

| Level | Needs | Audited |
|---|---|---|
| `public` | nothing | no |
| `authed` | a session (also one that must still change its password) | no |
| `read` | session, a usable active cluster and any role on it (viewer, operator, admin) | no |
| `write` | `read` + role operator or admin + the cluster is not read-only | yes |
| `exec` | the same gate as `write` | yes |
| `browse` | `read` + role operator or admin; allowed on read-only clusters (the service browser then sends only GET and HEAD, without WebSocket upgrades) | yes |
| `admin` | a global admin | mutations |
| `contribute` | plugin routes only: `read` + role operator or admin; the cluster may be read-only (KubeBench-side data, e.g. shared notes) | mutations |

While a user must change their password, every `read`, `write`, `exec` and
`admin` route answers `403 password_change_required`. The router checks, in
this order, before a handler runs: `password_change_required` →
`admin_required` → `plugin_disabled` (plugin routes) → `no_cluster` →
expected cluster → `cluster_read_only` (admins included) → `forbidden_role` →
`plugin_unavailable` (plugin routes). Refused attempts on audited routes are
audited too.

### Errors

Every error is `{"error": "<message>", "code": "<code>"}`. When KubeBench
explains the error itself (rather than passing on the Kubernetes API's
answer), the body also carries a stable **reason code** with its
parameters:

```json
{"error": "cluster \"prod\" is read-only; an administrator can clear the flag in the Clusters view",
 "code": "cluster_read_only", "reason": "cluster.read_only", "params": {"cluster": "prod"}}
```

`error` is the English text; the UI shows the translation of `reason`
(`src/core/reasons/locales`, `{{param}}` placeholders) and falls back to
`error` for a code it does not know. Reasons are `<group>.<name>` and stable
across releases; parameters named `detail` carry a message from elsewhere
(Kubernetes, Helm, the network), untranslated. Messages of the Kubernetes
API itself (`code: kubernetes`) have no reason, except a `403`:
`kubernetes.forbidden_namespace` (`verb`, `resource`, `namespace`,
`user`), `kubernetes.forbidden_cluster` (`verb`, `resource`, `user`) or
`kubernetes.forbidden` (`detail`, another wording), so the UI can say what
the cluster's credential may not do (design §7.16). The same pair explains
status objects: `reasonCode`/`reasonParams` next to `reason` in plugin
statuses (`GET /api/plugins`), live-update topic statuses (`event: status`
of `/api/watch`) and the security report's `skipped`;
`clusterErrorReason`/`clusterErrorParams` in `/api/info`;
`errorReason`/`errorParams` in the update status; `warningReasons`
(`[{"reason","params"}]`, index by index) next to the `warnings` of the
security report, of apply results and of the storage plugin's creates; a
failed object of an apply has `reason`/`params` next to its `error`; a
drain's `failed[]` has `reason` when KubeBench explains why a pod stayed. Streams end with a **reason message**
`{"error": "<message>", "reason"?: "<code>", "params"?: {…}}`: the data of a
log stream's `event: error` and a watch stream's `event: end`, and
`reason`/`params` next to `message` in a terminal's error frame. A message
can be a parameter itself, translated in place, e.g. `streams.closed`
("the session was closed: {{cause}}") with the refusal that ended the
stream as `cause`. `backend/internal/api/reasons_test.go` fails when a code
the server defines lacks a string in a UI language.

Codes:

| Code | Typical status | Meaning |
|---|---|---|
| `unauthenticated` | 401 | no session |
| `session_expired` | 401 | the session ended |
| `password_change_required` | 403 | change the password first (`POST /api/auth/password`) |
| `forbidden` | 403 | refused by KubeBench (Origin, wrong current password, system namespace, path kubeconfigs, Secrets in the passthrough, …) |
| `forbidden_role` | 403 | the caller's role on the cluster does not allow it (viewer) |
| `cluster_read_only` | 403 | the cluster is flagged read-only |
| `admin_required` | 403 | the route is for global admins |
| `no_cluster` | 409 / 503 | no usable active cluster (409), or its connection cannot be built (503) |
| `not_found` | 404 | unknown object, kind or API path |
| `bad_request` | 400 / 405 / 413 / 415 / 428 | invalid input; `405` with an `Allow` header for a known path with the wrong method; `413` and `415` for a body that is too large or not JSON |
| `conflict` | 409 | state does not allow it (paused rollout, running Argo CD operation, last admin, …) |
| `rate_limited` | 429 | too many attempts or streams. Sign-ins (`auth.too_many_attempts`, `auth.busy`) and the access plugin's review carry `Retry-After`; the stream, terminal and watch limits and Helm's download slots do not, as a slot frees when another request ends: back off and retry. A `429` of the Kubernetes API server (API Priority and Fairness) is `429 kubernetes` instead, with the server's `Retry-After` |
| `plugin_disabled` | 404 | the backend plugin is disabled |
| `plugin_unavailable` | 503 | the plugin's Detect says it cannot work on this cluster |
| `capability_unavailable` | 503 | the cluster lacks what the route needs (e.g. Prometheus), with the reason |
| `redacted_secret` | 400 | a Secret (or a Route, BuildConfig or Build credential) still holds redaction placeholders |
| `kubernetes` | the API server's status | an error from the cluster; its `401` becomes `502` |
| `internal` | 500 / 502 / 503 | a KubeBench-side failure: `500` normally; `502` when the sign-in provider (OIDC or the directory) fails (`auth.signin.provider_error`); `503` while the server shuts down (new terminals) and when the Helm plugin has not started |

Unknown `/api` paths answer `404 not_found`.

## Health and version

| Method | Path | Level | Answer |
|---|---|---|---|
| GET | `/healthz` | public | `{"status":"ok"}`: the process answers (liveness) |
| GET | `/readyz` | public | `{"status":"ok"}` when the database answers a read within 2 s; `503 {"status":"unavailable"}` when it does not and while the server shuts down (readiness). It does not check that the database can be written |
| GET | `/api/version` | public | `{"version","commit","date"}` |

## Session and account

| Method | Path | Level | Parameters | Answer |
|---|---|---|---|---|
| POST | `/api/auth/login` | public | `{"username","password","source"?}` | `{"id","username","role","mustChangePassword","source","displayName"}`; sets the cookie. Every outcome is audited (`auth.signin`, with the client address); local sign-ins are also logged. 10 failed attempts per client IP and username in 15 min → `429`; so are `KUBEBENCH_LOGIN_MAX_FAILURES_PER_IP` (default 50) failed sign-ins of one client IP in 15 min, whatever the usernames, counting local, directory and OIDC failures and wrong current passwords (a success does not reset it; users behind one NAT share that limit). Both carry `Retry-After` and the reason `auth.too_many_attempts`. When too many local sign-ins check a password at once, the server answers `429` with `Retry-After: 1` and the reason `auth.busy`. `source` names a password provider (a directory, §3.6) of `GET /api/auth/methods`; empty or `local` signs in with a local account, which external users have not. A directory takes `user`, `DOMAIN\user` or a UPN; its attempts are counted per normalized login, and a refusal carries the reason code `auth.signin.<failure class>` |
| GET | `/api/auth/methods` | public | — | `{"local":true,"providers":[{"source":"oidc","name","type":"redirect","loginUrl":"/api/auth/oidc/login"}]}` (§3.6); password providers have `"type":"password"` |
| GET | `/api/auth/oidc/login` | public | — | `302` to the provider (authorization code flow with PKCE, state and nonce); sets the short-lived `kubebench_oidc_state` cookie, which holds the pending sign-in sealed by the server (nothing is kept server-side). `404` without OIDC |
| GET | `/api/auth/oidc/callback` | public | `?code=&state=` (from the provider) | `302` to `<public URL>/` with the session cookie, or to `<public URL>/?signInError=<class>` when refused (`invalid_credentials`, `account_disabled`, `domain_not_allowed`, `no_matching_group`, `username_conflict`, `invalid_username`, `invalid_request`, `provider_error`, `rate_limited`). Callbacks whose ID token fails verification (signature, issuer, audience, expiry, nonce) count against the login limit per client IP; other refusals (a wrong state, a made-up code, a provider outage, `domain_not_allowed`, `no_matching_group`, `username_conflict`, `invalid_username`) do not; every outcome is audited (`auth.signin`) |
| POST | `/api/auth/logout` | authed | — | `{"ok":true,"logoutUrl"?}`; `logoutUrl` (OIDC sessions, providers with RP-initiated logout) ends the provider's session and returns to KubeBench |
| GET | `/api/auth/me` | authed | — | `{"id","username","role","mustChangePassword","source","displayName","lastSeenVersion"}` |
| PATCH | `/api/auth/me` | authed | `{"lastSeenVersion":"0.8.2"}` (1–64 characters) | the `me` view |
| POST | `/api/auth/password` | authed | `{"currentPassword","newPassword"}` | `{"ok":true}`; new password 8 characters to 72 bytes and different; a wrong current password is `403 forbidden` and throttled like logins; other sessions of the user end. Audited as `auth.password` (never the passwords) External users (`source` other than `local`) get `400` |
| GET | `/api/info` | authed | — | server, session and active-cluster facts (below) |

`GET /api/info` (§4.1) waits up to 3 s for a fresh cluster connection's
capability probe and provider detection:

```json
{
  "version": "0.8.2", "commit": "abc1234",
  "user": "alice", "role": "admin", "mustChangePassword": false, "authSource": "local",
  "context": "k3s-dev", "server": "https://10.0.0.1:6443",
  "cluster": {"id": 1, "name": "k3s-dev", "environment": "production", "readOnly": false,
              "platform": {"provider": "k3s", "cloud": "", "version": "v1.35.5+k3s1",
                           "support": {"status": "supported", "endDate": "2027-02-28", "basis": "kubernetes"},
                           "detected": true}},
  "permissions": {"role": "admin", "canRead": true, "canWrite": true, "canExec": true, "isAdmin": true, "readOnly": false},
  "capabilities": {"crds": true, "helm": true, "exec": true, "optionalResources": [],
                   "listNamespaces": true, "namespaces": [], "defaultNamespace": ""},
  "features": {"pathKubeconfig": true, "externalPlugins": true, "ambientCloudIdentity": false},
  "clusterError": "",
  "impersonation": null
}
```

`impersonation` is `{"user": "kubebench:alice", "groups": ["kubebench:role:operator"], "extra"?: {…}}`
when the active cluster impersonates its users (§7.20); `capabilities`
are then the user's own, and a cluster whose credential may not
impersonate them reports `clusterErrorReason` `impersonation.not_permitted`.

Without a usable cluster, `cluster` is `null` and `clusterError` says why.

Namespace access (design §7.16): `listNamespaces` is whether the cluster's
credential may list namespaces; `namespaces` are the namespaces the UI
offers when it may not (the cluster's `allowedNamespaces`, else the
kubeconfig context's namespace); `defaultNamespace` is where the UI starts
(`""` = all namespaces). When exec or Helm are allowed only in some of
those namespaces, `execNamespaces` / `helmNamespaces` list them (absent =
cluster-wide), e.g. for a ServiceAccount bound to `edit` in `team-a`:
`{"exec": true, "execNamespaces": ["team-a"], "helm": true, "helmNamespaces": ["team-a"],
"listNamespaces": false, "namespaces": ["team-a"], "defaultNamespace": "team-a"}`.

`capabilities.probeIncomplete` (present only when true) says that the
capability probe could not check some capabilities because the cluster
did not answer or failed (not because it refused): those are `false` for
now, the probe is retried in the background, and a later `/api/info`
reports its result (design §7.16). The UI reads `/api/info` again while
it is set and shows those capabilities as not checked yet.

On OpenShift (§7.15) `capabilities.optionalResources` lists the OpenShift
catalog keys the cluster serves (`routes`, `projects`,
`securitycontextconstraints`, `deploymentconfigs`, `buildconfigs`, `builds`,
`imagestreams`, `imagestreamtags`), and `platform` carries the OpenShift
version and its life cycle:

```json
"platform": {"provider": "openshift", "cloud": "", "version": "v1.36.5", "productVersion": "5.0.0",
             "support": {"status": "supported", "endDate": "2028-11-30", "basis": "openshift",
                         "phase": "full", "fullSupportEnd": "2027-11-30"},
             "detected": true}
```

`productVersion` is read from the ClusterVersion `version`
(`config.openshift.io/v1`); without it the support status is `unknown`.
`endDate` is the end of maintenance support; `phase` is `full`,
`maintenance`, `eus` (past maintenance, in Extended Update Support, which
an EUS subscription needs: the status stays `end-of-life`) or `ended`;
`eusEnd` is set for minors with Extended Update Support.

## Users (admin)

| Method | Path | Level | Parameters | Answer |
|---|---|---|---|---|
| GET | `/api/users` | admin | — | `[{"id","username","role","mustChangePassword","assignments":[{"clusterId","cluster","role"}],"source":"local"\|"oidc"\|"ldap","displayName","email"}]` (`AppUser`) |
| POST | `/api/users` | admin | `{"username","password","role":"admin"\|"user"}` | `{"id"}`; the user must change the password at the first sign-in. `409` (`users.exists`) when the name is taken, ignoring case |
| PATCH | `/api/users/{id}` | admin | `{"role"?, "password"?}` | `{"ok":true}`; a reset sets must-change and ends the user's sessions; external users have no password to reset (`400`), and their role and assignments are replaced at their next sign-in (§3.6) |
| DELETE | `/api/users/{id}` | admin | — | `{"ok":true}`; not yourself, not the last local admin (`409`): it is the break-glass account |
| PUT | `/api/users/{id}/clusters` | admin | `{"assignments":[{"clusterId","role":"viewer"\|"operator"}]}` (required; `[]` removes every assignment) | `{"ok":true}`; `400` (`users.assignments_required`) without `assignments` |

## Authentication settings (admin, §3.6)

| Method | Path | Level | Parameters | Answer |
|---|---|---|---|---|
| GET | `/api/settings/auth` | admin | — | `{"publicUrl","publicUrlConfigured","requireGroup","providers":[{"source","name","settings":[{"key","value","secretSet"?}],"status":{"ok","error"},"warnings":["plaintext"\|"tlsVerifyDisabled"]}],"mappingsDrift"}` (`AuthSettings`); secrets (client secret, bind password) only report `secretSet`, never their value; `status` checks the OIDC discovery document or a search of the directory's user base DN as the service account; `mappingsDrift` is `null`, or `{"seededAt","changed","configured","stored","missing":[{"group","source","role","cluster"}]}` when `KUBEBENCH_AUTH_GROUP_MAPPINGS` is no longer the set that was seeded (`changed`; `false` for databases seeded before v0.13, which only report configured mappings that are not stored): the change is ignored |
| GET | `/api/settings/auth/mappings` | admin | — | `[{"id","group","source":""\|"oidc"\|"ldap","role":"admin"\|"operator"\|"viewer","cluster","clusterId","pending","clusterExists"}]` (`GroupMapping`): an operator or viewer mapping is bound to a cluster (`clusterId`, with `cluster` its current name), or `pending` (`clusterId` `null`, `cluster` the name it was given): it grants nothing until it is bound; `clusterExists` says whether the inventory has a cluster of the mapping's name (always `true` for bound and admin mappings) |
| POST | `/api/settings/auth/mappings` | admin | `{"group","source"?,"role","cluster"?,"clusterId"?}` (a cluster for operator and viewer, none for admin) | `{"id","clusterId","pending"}`: `clusterId` binds that cluster (`400`, reason `mappings.no_such_cluster`, when it does not exist); else the cluster named `cluster` is bound, and a name without a cluster makes the mapping pending. `409` when the group (ignoring case) and source repeat a mapping on the same cluster (or under the same pending name). Audited (target `mapping/<group>`) |
| PUT | `/api/settings/auth/mappings/{id}` | admin | the same body | `{"ok":true}`; binds like `POST`, which is how a pending mapping is bound. Audited |
| DELETE | `/api/settings/auth/mappings/{id}` | admin | — | `{"ok":true}`. Audited |
| POST | `/api/settings/auth/preview` | admin | `{"source":"oidc"\|"ldap","username","groups"?:[…]}` | "Who would I be" without a user or session: `{"source","username","groups","groupsFrom":"input"\|"directory"\|"lastSignIn"\|"none","admin","clusters":[{"cluster","clusterId","role","exists","pending"}],"matched":[<mapping id>],"allowed","reason","existingSource","lastSignIn"}` (`SignInPreview`). Pending mappings that apply are listed with `"pending":true` and `"exists":false` (they grant nothing). Without `groups` a directory looks the user up as its service account (it also resolves `DOMAIN\user` or a UPN to the account's username), else the groups of their last sign-in are used |

## Clusters

| Method | Path | Level | Parameters | Answer |
|---|---|---|---|---|
| GET | `/api/clusters` | authed | — | `ClusterEntry[]`: `{"id","name","source","active","context"?,"server"?,"address"?,"error"?,"readOnly","environment","role","platform","allowedNamespaces"}`; admins also get `kubeconfigPath`, `cloudAuth`, `cloudCredentials` (the provider only, never the secrets), `impersonation` (the settings below) and `origin`: how the cluster was added (`pasted`, `path`, `environment` = seeded from `KUBECONFIG`, `incluster`, `address`, or `unknown` for kubeconfigs stored before v0.9). Listing never connects to a cluster |
| POST | `/api/clusters/activate` | authed | `?id=` (required) | `{"ok":true}`; `404` for a missing cluster, `403` without an assignment, `400` for address bookmarks or a cluster that cannot be reached |
| POST | `/api/clusters` | admin | `{"name", "content"? \| "path"? \| "address"?, "context"?, "credentials"?, "allowedNamespaces"?: [names], "impersonation"?}` | `{"ok":true,"id"}`; `path` needs `features.pathKubeconfig`, else `403`, and a path inside a directory KubeBench writes from requests (the plugins' data directories such as the Helm cache, the external plugins directory) is refused with `403`; pasted kubeconfigs that run exec plugins or read server files are refused with `403` unless `KUBEBENCH_ALLOW_KUBECONFIG_EXEC=true` (EKS, GKE and AKS stanzas and the `oidc` auth provider are handled in process; an `oidc` provider's `idp-certificate-authority` file counts as a server file); auth providers other than `oidc`, and an `oidc` provider without issuer, client ID or token, are refused with `400` for every source; pasted EKS, GKE and AKS kubeconfigs without credentials of their own (none, or an AWS `profile`) are refused with `403` unless `features.ambientCloudIdentity` (`KUBEBENCH_ALLOW_AMBIENT_CLOUD_IDENTITY`) |
| PATCH | `/api/clusters/{id}` | admin | `{"name"?, "readOnly"?, "environment"?: ""\|"development"\|"staging"\|"production", "credentials"?: object\|null, "allowedNamespaces"?: [names], "impersonation"?: object}` | `{"ok":true}`; `impersonation` changes only the fields given (a concurrent change to those settings during the merge returns `409 conflict`, retry with fresh settings); `allowedNamespaces` (design §7.16) are namespace names (at most 20, `[]` clears them) offered when the credential cannot list namespaces: a UI list, not a security boundary; removing the credentials of an EKS, GKE or AKS kubeconfig, or replacing them with an AWS `profile`, is refused with `403` unless `features.ambientCloudIdentity` or the kubeconfig is one of the server's own files (`origin` `path` or `environment`) |
| DELETE | `/api/clusters/{id}` | admin | — | `{"ok":true}`; `404` for an ID that is gone (never resolved by name); sessions' active cluster, assignments and the group mappings bound to the cluster go with it (pending mappings that name it stay pending). Audited (target `cluster/<name>`; the detail counts the mappings as `groupMappingsDeleted`) |

Cloud `credentials` (§7.12) are one of
`{"provider":"aws","accessKeyId","secretAccessKey","sessionToken"?}`,
`{"provider":"aws","profile"}`, `{"provider":"gcp","serviceAccountJson"}`,
`{"provider":"azure","tenantId","clientId","clientSecret"}`. They are
write-only.

`impersonation` (§7.20) is `{"enabled", "userPrefix", "externalUserPrefix",
"groupPrefix", "roleGroup", "sourceExtra"}`: when `enabled`, every request
of a user on the cluster is sent as that user (local users as
`userPrefix` + name, default `kubebench:`; OIDC and LDAP users as
`externalUserPrefix` + name with `groupPrefix` + each group; `roleGroup`
adds `kubebench:role:<role>`, `sourceExtra` the extra field
`kubebench.io/source`). Prefixes: at most 64 bytes, no white space, not
starting with `system:`, and for `groupPrefix` not with `kubebench:role:`
(`400`, `impersonation.invalid_prefix`). When the
stored credential may not impersonate a user, that user's requests answer
`503 capability_unavailable` (`impersonation.not_permitted`); they are
never sent with the credential.

## Plugins, audit, updates

| Method | Path | Level | Parameters | Answer |
|---|---|---|---|---|
| GET | `/api/plugins` | authed | — | `{"plugins":[{"id","name","version","description","category","builtin","external","enabled","status":{"available","reason"?,"reasonCode"?,"reasonParams"?},"entry"}],"settings":{"<id>":{"enabled"}}}`; Detect results are cached 60 s per cluster |
| PUT | `/api/plugins/{id}` | admin | `{"enabled": bool}`; id `^[a-z0-9][a-z0-9-]{0,39}$` | `{"ok":true}` |
| GET | `/plugins/{id}/{file...}` | authed | — | a file of an enabled external plugin from `$KUBEBENCH_PLUGINS_DIR/<id>/` (`.js .mjs .css .json .map .svg .png` only) |
| GET | `/api/audit` | admin | `?limit=` (default 100) `&before=<id>&user=&cluster=&action=` | `{"items":[{"id","ts","user","cluster","action","target","status","detail","impersonatedUser"?,"impersonatedGroups"?}],"nextBefore":<id>\|null}`; the last two say whom the request was sent to the cluster as (§7.20). `user` and `cluster` match exactly and use an index; `action` matches a substring and may scan the log: a page that takes longer than 10 s ends with `503` (code `internal`, reason `audit.query_timeout`) |
| GET | `/api/updates` | authed | — | `{"mode","defaultMode","current","latest","available","prerelease","publishedAt","url","notes","checkedAt","error","errorReason"?,"errorParams"?}` (`UpdateStatus`, §7.11); checks GitHub when the 6 h cache expired |
| PUT | `/api/settings/updates` | admin | `{"mode":"off"\|"stable"\|"prerelease"}` | the update status |
| POST | `/api/updates/check` | admin | — | the update status; `409` while the mode is `off` |

## Resources (active cluster)

All `read` unless stated.

**Lists** (design §4.4, "Lists"). The list routes below read in pages of
500. Without `limit` they read the API server's watch cache
(`resourceVersion=0`, no quorum read from etcd). They take an optional
`limit` (at least 1): at most that many objects are returned, in the
cluster's order (namespace, then name), and the cluster is asked for no
more than that (no `resourceVersion`, which the watch cache needs to honour
a limit).
A list cut at its limit answers the same JSON array with the header
`X-KubeBench-List-Remaining: <n>` (how many were left out) or `unknown`
(the cluster did not say); a complete list has no such header. Without
`limit` the whole list is returned, as before. `limit` is accepted by
`/api/nodes`, `/api/namespaces`, `/api/pods`, `/api/deployments`,
`/api/services`, `/api/resource` and `/api/crds/instances`.
`/api/nodes`, `/api/pods`, `/api/deployments` and `/api/services` also
take `name` (only the object of that name: a `metadata.name` field
selector; none = an empty list) and `labelSelector` (only the objects a
label selector in the Kubernetes string syntax matches, `400` with the
reason `field.invalid` when it does not parse); both are sent with every
page, so the watch cache answers with the matches only. The Events list
(`/api/resource?key=events`) also takes `type` (`Normal` or `Warning`; a
`type=` field selector, so `limit` counts events of that type); other kinds
answer `400` (`field.invalid`) to it.

| Method | Path | Parameters | Answer |
|---|---|---|---|
| GET | `/api/nodes` | `?name=&labelSelector=&limit=` | `K8sNode[]` (with `unschedulable` and `taints` when set; `uid` is `metadata.uid`, as on `Pod`, `Deployment` and `Service`) |
| GET | `/api/namespaces` | `?limit=` | `Namespace[]` |
| GET | `/api/pods` | `?ns=` (empty = all) `&node=` (only the pods scheduled to that node: a `spec.nodeName` field selector) `&name=&labelSelector=&limit=` | `Pod[]` |
| GET | `/api/deployments` | `?ns=&name=&labelSelector=&limit=` | `Deployment[]` (with `paused` when set); `selector` is `spec.selector` (`matchLabels` and `matchExpressions`) in the label selector string syntax, the Deployment's Pods being those it matches (empty when it has none); `labels` is `spec.selector.matchLabels`, or the object's labels when that is empty |
| GET | `/api/services` | `?ns=&name=&labelSelector=&limit=` | `Service[]` |
| GET | `/api/count` | `?topic=<resource>[.<group>]&ns=` | `{"count": n}`: how many objects of the resource exist (in `ns`, ignored for cluster-scoped resources). `topic` names the resource as live-update topics do (`pods`, `deployments.apps`, §7.10; `400` when invalid). Counted from the live-update informer's cache when one watches the resource (with impersonation, §7.20, only where the user may list it), else from a metadata-only list; a resource the cluster does not serve counts 0 |
| POST | `/api/access/review` | `{"checks":[{"verb","group"?,"resource","subresource"?,"namespace"?,"name"?}]}` (1–64) | `{"enforced","user"?,"results":[{"allowed"}]}`: whether the impersonated user may do each (SelfSubjectAccessReview as them, cached 60 s; §7.20). Without impersonation `enforced` is false and every answer is allowed |
| GET | `/api/resource` | `?key=<catalog key>&ns=&limit=&type=` | generic list of a built-in kind (`configmaps`, `secrets`, `statefulsets`, `ingresses`, `persistentvolumeclaims`, `clusterroles`, …; see `backend/internal/kube/catalog.go`); OpenShift's `routes`, `projects`, `securitycontextconstraints`, `deploymentconfigs`, `buildconfigs`, `builds`, `imagestreams`, `imagestreamtags` (§7.15) list as empty on clusters that do not serve them. The kinds whose API version depends on the Kubernetes release are read at the newest version the cluster serves — `deviceclasses`, `resourceclaims`, `resourceclaimtemplates`, `resourceslices` (`resource.k8s.io` `v1`, `v1beta2`, `v1beta1`), `volumeattributesclasses` (`storage.k8s.io` `v1`, `v1beta1`, `v1alpha1`), `mutatingadmissionpolicies`, `mutatingadmissionpolicybindings` (`admissionregistration.k8s.io` `v1`, `v1beta1`, `v1alpha1`) — and a cluster that serves none of these versions answers `503 capability_unavailable` (reason `resource.not_served`) |
| GET | `/api/resource/get` | `?key=&ns=&name=` | one object of that kind (`503 capability_unavailable` as for the list) |
| GET | `/api/yaml` | `?apiVersion=&kind=&ns=&name=&neat=true` | `{"yaml","resourceVersion"}`; without `apiVersion`, lookup by kind supports Pod, Deployment, Service, Node, Namespace, catalog kinds and discoverable CRDs; `neat` strips server-maintained fields (`resourceVersion` is still returned beside the YAML) |
| GET | `/api/events` | `?kind=&ns=&name=&uid=` (`uid` optional: defaults to the current object's UID, which costs a read of the object) | `K8sEvent[]` about that object (that namespace and incarnation), newest first, from the watch cache; `count` and `age` follow an event `series` |
| GET | `/api/events/recent` | `?limit=&ns=&type=` (`limit` required, 1–10000; `type` `Normal` or `Warning`, absent = both) | the `limit` most recently seen Event objects (as `/api/resource?key=events` lists them), newest first, of every namespace or of `ns`; `X-KubeBench-List-Remaining: <n>` when more match. The whole list is read (from the watch cache) but only the newest are kept |
| GET | `/api/logs` | `?ns=&pod=&container=&tail=` (default 300, max 5000) `&previous=&sinceSeconds=` | `string[]` (lines) |
| GET | `/api/crds` | — | `CrdDefinition[]`; `printerColumns` `[{name, type, description?, priority}]` are the `additionalPrinterColumns` of the listed (first served) version in order, without Name, Namespace and Age; `scale` `{specReplicasPath, statusReplicasPath, labelSelectorPath?}` is that version's `scale` subresource, omitted when it has none (the kind cannot be scaled) |
| GET | `/api/crds/{name}` | — | One `CrdDefinition`, by its name (`<plural>.<group>`), as `/api/crds` describes it; read with a single get, so a page about one CRD does not list every definition; 404 when there is none |
| GET | `/api/crds/instances` | `?crd=<name>&limit=` | `CustomResource[]`; `extra` maps each printer column to its value, evaluated on the redacted object with full JSONPath (filters, indexes) and formatted by type like `kubectl get` (a `date` as an age); a column without a value is missing; for a CRD with `scale`, `replicas` is the integer at its `specReplicasPath` (omitted when there is none) |
| GET | `/api/k8s/{path...}` | the Kubernetes API's own query | raw JSON (passthrough, below) |

Secret values are redacted on every read route: `data` and `stringData`
values and kubectl's `last-applied-configuration` annotation. Revealing them
is `POST /api/secrets/reveal`. The credentials of other kinds are
redacted the same way and cannot be revealed: a Route's `spec.tls.key`,
the `secret` of a BuildConfig's `spec.triggers[].github|generic|gitlab|bitbucket`
and of a Build's `spec.triggeredBy[].*WebHook` (§7.15); KubeVirt's inline
cloud-init data (`userData`, `userDataBase64`, `networkData`,
`networkDataBase64` of the `cloudInitNoCloud` and `cloudInitConfigDrive`
volumes) of VirtualMachines, VirtualMachineInstances,
VirtualMachineInstanceReplicaSets, VirtualMachinePools and
VirtualMachineSnapshotContents; and the whole `data` of ControllerRevisions
with an owner in a KubeVirt group (`kubevirt.io` or a subgroup such as
`pool.kubevirt.io`: a VirtualMachine's or a VirtualMachinePool's revisions)
(`<redacted>`).

### Kubernetes read passthrough

`GET /api/k8s/{path...}` (§4.5) forwards a GET to the cluster's API
(`/api/...`, `/apis/...`, `/version`) with the stored credential and returns
the raw JSON (16 MiB at most). It refuses Secrets (`403
passthrough.no_secrets`) and the other kinds whose objects can hold
credentials, which it cannot redact (`403 passthrough.credentials
{resource}`: `routes`, `buildconfigs` and `builds` of OpenShift,
`virtualmachines`, `virtualmachineinstances`,
`virtualmachineinstancereplicasets`, `virtualmachinepools` and
`virtualmachinesnapshotcontents` of KubeVirt, and `apps` `controllerrevisions`),
`watch=true`, `/watch/` paths and `follow=true` (`400`), and the `proxy`, `exec`, `attach`, `portforward`,
`console`, `vnc` (and so `vnc/screenshot`), `usbredir`, `vsock`, `userlist`,
`filesystemlist` and `expand-spec` subresources (`403
passthrough.subresource`). Below KubeVirt's aggregated API
(`/apis/subresources.kubevirt.io/...`) it serves only the discovery
documents, `version`, `guestfs` and `virtualmachineinstances/{name}/guestosinfo`;
every other path there is refused (`403 passthrough.subresource`), since
those endpoints stream, act or echo a VM's spec with its cloud-init data. Booleans
are read the way the API server reads them. Redirects are never followed; answers are
`application/json`, `text/plain` or `application/octet-stream` with
`X-Content-Type-Options: nosniff` and a sandboxing CSP. External plugins
use it through `KubeBench.api.k8sGet`.

For redacted reads, external plugins can call `KubeBench.api.apiFetch`
with the paths below, omitting the `/api` prefix.

- Use `/api/resource` and `/api/resource/get` with catalog keys
  `secrets`, `routes`, `buildconfigs` or `builds`.
- Discover CRDs through `/api/crds` and list instance summaries through
  `/api/crds/instances?crd=<name>`, for example `crd=virtualmachines.kubevirt.io`.
- Read one object through `/api/yaml?apiVersion=<group/version>&kind=<kind>&ns=<namespace>&name=<name>`.
  Use a served version for a VM and `apiVersion=apps/v1&kind=ControllerRevision`
  for a revision. Neither has a catalog key. ControllerRevisions have no
  CRD or dedicated list route.

## Metrics

All `read`. `source` is `auto` (default: Prometheus when one was found,
else metrics-server), `prometheus` or `metrics-server`; `minutes` defaults
to 60. Series answer `MetricPoint[]`.

| Method | Path | Parameters | Answer |
|---|---|---|---|
| GET | `/api/metrics/sources` | — | `{"metricsServer":{"available","location","unavailable"?},"prometheus":{"available","location","unavailable"?}}` |
| GET | `/api/metrics/overview` | — | `ClusterStats` |
| GET | `/api/metrics/allocation` | — | `ClusterAllocation` |
| GET | `/api/metrics/cluster` | `?metric=cpu\|memory\|network\|fs&minutes=&source=` | series |
| GET | `/api/metrics/node` | `?node=&metric=cpu\|memory\|network\|fs&minutes=&source=` | series |
| GET | `/api/metrics/pod` | `?ns=&pod=&metric=cpu\|memory\|network&minutes=&source=` | series |

On a cluster that impersonates its users (§7.20), cluster and node
series need the user's `list nodes.metrics.k8s.io`, Pod series `get
pods.metrics.k8s.io` in the Pod's namespace (else `403 kubernetes` with a
`kubernetes.forbidden_*` reason): both sources read with KubeBench's
credential.

A failing Prometheus query is reported as `503 capability_unavailable`;
only `source=auto` falls back to metrics-server, for CPU and memory. Network
and filesystem series need Prometheus.

metrics-server is `available` only while the sampler's latest scrape of
the metrics API (`metrics.k8s.io`) measured nodes; otherwise its series
answer `503 capability_unavailable` with the reason (`metrics.api_missing`:
the API is not served; `metrics.api_unavailable`: its APIService is not
Available, with the condition's message; `metrics.api_forbidden`,
`metrics.api_failed`, `metrics.api_empty`, `metrics.not_sampled`). An
unavailable source carries that reason as `unavailable: {"error",
"reason", "params"}`; Prometheus says `metrics.no_prometheus`, or why
OpenShift monitoring cannot be used (`metrics.thanos_*`).

From metrics-server, cluster and node series cover the last hour. A Pod's
series starts when it is first asked for, with the Pod's current use, and
grows with every scrape (15 s) while it is asked for again within 15
minutes; at most 200 Pods per cluster keep a series (the ones asked for
most recently). A failing read of Pod metrics fails Pod series only.

`ClusterStats.cpuUsagePercent`/`memoryUsagePercent` and
`ClusterAllocation.{cpu,memory}.usage` come from the newest metrics-server
sample, else from Prometheus' current values; when neither has them they
are `null` (never `0`) and `usageUnavailable` explains why. The other
fields (counts, capacity, requests, limits) are always present.

## Editing (§7.2)

| Method | Path | Level | Parameters | Answer |
|---|---|---|---|---|
| POST | `/api/resource/apply` | write, dry-run | `?ns=&force=&dryRun=`; body YAML or JSON, any number of documents, ≤ 4 MiB | `{"results":[{"apiVersion","kind","namespace"?,"name","action"?:"created"\|"configured"\|"unchanged","error"?,"code"?,"reason"?,"params"?,"warnings"?,"warningReasons"?}]}` (server-side apply, field manager `kubebench`) |
| POST | `/api/resource/edit` | write, dry-run | `?apiVersion=&kind=` or `?key=`, `&ns=&name=&dryRun=`; body `{"original","edited","resourceVersion"?}` | as apply, one result (sent as a JSON merge patch with `resourceVersion` — or the original's `metadata.resourceVersion` — as precondition: an object changed since fails with `code: conflict`, `reason: edit.changed_on_server`) |
| DELETE | `/api/resource` | write | `?apiVersion=&kind=` or `?key=`, `&ns=&name=&propagation=Background\|Foreground\|Orphan&gracePeriod=` | `{"ok":true}`; namespaces use `DELETE /api/namespaces` |
| PATCH | `/api/resource/metadata` | write | the same object parameters; body `{"labels":{…},"annotations":{…}}` (`null` removes a key) | `{"ok":true}` |
| POST | `/api/secrets/reveal` | exec | `?ns=&name=` | the Secret with its `data` (base64), `Cache-Control: no-store` |

## Workload and node operations (§7.3)

| Method | Path | Level | Parameters | Answer |
|---|---|---|---|---|
| DELETE | `/api/pods` | write | `?ns=&name=&force=` (force = grace period 0) | `{"ok":true}` |
| POST | `/api/pods/bulk-delete` | write | `{"items":[{"namespace","name"}],"force":bool}` (1–200 items) | `{"results":[{"namespace","name","error"?}]}` |
| POST | `/api/pods/debug` | exec | `?ns=&pod=&image=` (default `busybox:1.37`) `&target=<container>` | `{"namespace","pod","container"}` once the ephemeral container runs (≤ 60 s, else `409`) |
| POST | `/api/deployments/scale` | write | `?ns=&name=&replicas=` | `{"ok":true}` |
| POST | `/api/deployments/restart` | write | `?ns=&name=` | `{"ok":true}` |
| GET | `/api/deployments/history` | read | `?ns=&name=` | `{"currentRevision","paused","revisions":[{"revision","replicaSet","images","changeCause","created","replicas","readyReplicas","current"}]}` |
| POST | `/api/deployments/rollback` | write | `?ns=&name=&revision=` | `{"ok":true}`; `409` while paused or for the current revision |
| POST | `/api/deployments/pause` | write | `?ns=&name=&paused=true\|false` (default true) | `{"ok":true}` |
| POST | `/api/workloads/restart` | write | `?kind=Deployment\|StatefulSet\|DaemonSet&ns=&name=` | `{"ok":true}` |
| POST | `/api/workloads/scale` | write | `?kind=Deployment\|StatefulSet\|ReplicaSet&ns=&name=&replicas=`, or `?apiVersion=&kind=` for any kind with a `scale` subresource (discovered, e.g. an Argo Rollout; the CRD plugin's Scale sends `apiVersion=<group>/<listed version>`); `ns` may be empty only with `apiVersion` for a cluster-scoped kind; optional `expectedReplicas=`: refused unless the object still has that many replicas (reads the `scale` subresource first, so RBAC also needs `get` on it) | `{"ok":true}`; `400` for a kind without a scale subresource, or a namespaced kind without `ns` (reason `resource.namespaced_kind`); `409 conflict` (reason `workload.scale_changed`) when the count is not `expectedReplicas` or the object changed meanwhile |
| POST | `/api/nodes/cordon` | write | `?name=&unschedulable=true\|false` (default true) | `{"ok":true}` |
| POST | `/api/nodes/drain` | write | `?name=&ignoreDaemonSets=true&deleteEmptyDirData=false&force=false&gracePeriod=-1&timeoutSeconds=120` | `{"node","cordoned","completed","evicted","failed","blockedByPDB","skipped","errors"}` (`DrainResult`) |
| PUT | `/api/nodes/taints` | write | `?name=`; body `{"taints":[{"key","value","effect"}]}` | `{"taints":[…]}` |
| POST | `/api/cronjobs/trigger` | write | `?ns=&name=` | `{"namespace","job"}` |
| POST | `/api/cronjobs/suspend` | write | `?ns=&name=&suspend=true\|false` (default true) | `{"ok":true}` |
| POST | `/api/namespaces` | write | `{"name","labels"?}` | `{"ok":true}` |
| DELETE | `/api/namespaces` | write | `?name=&force=` | `{"ok":true}`; system namespaces and `KUBEBENCH_NAMESPACE` are `403 forbidden` unless `force=true` |

## Shells, logs and live updates

| Method | Path | Level | Parameters | Protocol |
|---|---|---|---|---|
| POST | `/api/exec` | exec | `?ns=&pod=&container=&cmd=` | one-shot command (`sh -c`, 20 s, WebSocket with SPDY fallback) → `string[]` (stdout then stderr lines). A non-zero exit still answers `200` with the output (or `command terminated with exit code N`); failing to run the command answers the Kubernetes error (`404`, `403`, `502`, `504` on the time limit) |
| GET | `/api/exec/ws` | exec | `?ns=&pod=&container=&command=<shell>` | WebSocket terminal (§7.1); audited once as `exec.session` |
| GET | `/api/logs/stream` | read | `?ns=&pod=&container=&tail=&previous=&timestamps=&sinceSeconds=` or `?ns=&selector=<labels>` (≤ 10 pods) | Server-Sent Events |
| GET | `/api/watch` | read | `?topics=pods,deployments,applications.argoproj.io,kubebench:notes` (1–32) | Server-Sent Events (§7.10); with impersonation (§7.20) only changes in namespaces the user may list |
| GET | `/api/watch/status` | read | — | `{"subscribers","informers":[{"resource","mode","reason"?,"subscribers","idleSince"?}],"runtimes"?}` (`runtimes`, administrators only: cluster connections the server keeps open, across all clusters) |

- **Terminal frames.** Client → server text frames
  `{"type":"input","data":"…"}` and `{"type":"resize","cols":N,"rows":N}`;
  server → client binary frames carry terminal output, text frames
  `{"type":"exit","code":N}` and `{"type":"error","message":"…","reason"?,"params"?}`. Without
  `command` the server runs `bash`, falling back to `sh`; `command` may only
  name an interactive shell (`sh`, `bash`, `ash`, `dash`, `zsh` and their
  usual paths). 30 s ping, 30 min idle timeout.
- **Log stream events.** `event: pods` `{"pods":["<pod>/<container>"],"total":N}`
  first, then one `data:` line per log line (prefixed `[pod/container]` with
  a selector), `event: error` with a reason message (a failing log, or why
  the server ended the stream), `event: end`, and `: ping` every 15 s. A
  live selector stream (not `previous`) re-lists its pods after 5 s (the
  interval doubles up to 60 s while it finds the same pods and is back to
  5 s on a change or when a followed log ends),
  follows pods that start to match once their container runs (up to 10 at
  once), closes the logs of
  pods that stopped matching, sends another `event: pods` on every change
  and never sends `event: end`.
- **Watch events.** `event: status` `{"topic","mode":"starting"|"live"|"polling","reason"?}`,
  `event: change` `{"topic","namespace"}` (batched for 500 ms), `event: end`
  with a reason message; a comment heartbeat every 25 s. Topics starting with
  `kubebench:` name KubeBench's own data (`kubebench:notes`): always
  `live`, a change has `namespace` `""` and reaches only the users who may
  see the changed data.
- **Limits.** Per user: 10 terminals, 20 log streams and 16 watch streams
  (`429 rate_limited` beyond that), 32 watched resource types. Streams are
  re-authorized at every heartbeat and end when the session, the assignment
  or (terminals) the exec permission goes away.

## Service browser (§7.14)

| Method | Path | Level | Parameters | Response |
|---|---|---|---|---|
| POST | `/api/proxy/services/{ns}/{name}/{port}` | browse | `?scheme=http\|https` (default `http`); `port` is a Service port number or name | `ProxySession`; audited once as `service.proxy`, target `service/<ns>/<name>:<port>` |
| POST | `/api/proxy/pods/{ns}/{name}/{port}` | browse | as above; a port name must be a container port's | `ProxySession`; audited once as `pod.proxy` |
| POST | `/api/proxy/ingresses/{ns}/{name}` | browse | `?host=&path=` of one rule path, or `?default=true` for the default backend (a rule may have neither host nor path, so empty values do not name the default backend), `?scheme=` | `ProxySession` for the Service port of that route, with `target.host` = the rule's host (none for a wildcard host); audited once as `ingress.proxy`, target `ingress/<ns>/<name>`, detail `{"scheme","host","path","service"}` (plus `"default":true`) |
| POST | `/api/proxy/routes/{ns}/{name}` | browse | `?scheme=` | OpenShift (§7.15): `ProxySession` for the Service port behind the Route (its `targetPort` as a Service port name or a named target port; a number as a numbered target port, the endpoint port of the Service's EndpointSlices behind a named target port, or the Service port; none: the first port), with `target.host` = the Route's host; `400` (`proxy.route_not_service`, `proxy.route_no_port`) for a Route that does not lead to a Service port; audited once as `route.proxy`, target `route/<ns>/<name>`, detail `{"scheme","host","path","service"}` |
| GET | `/api/proxy/sessions/{token}` | authed | only the session that opened it | `ProxySession` with the latest `navigations` |
| DELETE | `/api/proxy/sessions/{token}` | authed | only the session that opened it | `{"ok":true}` |
| GET | `/proxy/{token}` | public | — | `302` to `/proxy/{token}/` (the query kept), so that the page's relative links resolve below the token |
| GET, HEAD, POST, PUT, PATCH, DELETE, OPTIONS | `/proxy/{token}/{path...}` | public (the token is the credential) | anything the proxied page sends | the page, through `/api/v1/namespaces/<ns>/<services\|pods>/<scheme>:<name>:<port>/proxy/<path>` |

`ProxySession` is `{"token","base","sandboxed","readOnly","target":{"kind","namespace","name","port","scheme","host"?},"navigations":[{"seq","location"}]}`
(the latest 16 document loads of the frame and of the frames nested in its
page, oldest first; `location` is the in-cluster path and query, `""` when
longer than 4 KiB);
`base` is `/proxy/<token>` (or `<KUBEBENCH_PROXY_ORIGIN>/proxy/<token>`).
Opening a session fails with `503 capability_unavailable` when
`KUBEBENCH_PROXY_ORIGIN` is on the same site as KubeBench's origin (design
§7.14). Proxied requests are re-authorized every time (session alive,
browse access on the session's cluster, GET/HEAD only on a read-only
cluster) and never audited one by one. Their errors are plain text pages
(they are shown in the browser frame), not JSON. WebSocket upgrades are
forwarded, except on a read-only cluster (`403`).

## Backend plugins

Plugin routes live under `/api/plugins/<id>/`. A disabled plugin answers
`404 plugin_disabled`; one whose Detect fails on the active cluster
`503 plugin_unavailable` with the reason.

### Helm — `/api/plugins/helm` (§7.4)

Available when the credential can list the Helm release Secrets. Routes
that download a chart (install, upgrade, `/charts/values`,
`/charts/oci/values`) run at most 4 downloads at a time and answer
`429 rate_limited` when no slot frees up within 30 s; a download larger
than 50 MiB, or one that takes more than 2 minutes, fails with `400`.
Install, upgrade, rollback and uninstall are not limited by
`KUBEBENCH_REQUEST_TIMEOUT`: Helm gives hooks and deletions 5 minutes.
The other Helm routes end at the request timeout.

| Method | Path | Level | Parameters | Answer |
|---|---|---|---|---|
| GET | `/releases` | read | `?ns=` | `[{"name","namespace","chart","chartVersion","appVersion","revision","status","updated","description"}]` |
| GET | `/releases/{ns}/{name}` | read | — | release + `firstDeployed`, `chartInfo`, `hooks`, `history` |
| GET | `/releases/{ns}/{name}/values` | **exec** | `?all=&revision=` | `{"values":"<yaml>"}` (values often hold credentials; `Cache-Control: no-store`) |
| GET | `/releases/{ns}/{name}/notes` | **exec** | — | `{"notes"}` of the latest revision (rendered from the values; `Cache-Control: no-store`) |
| GET | `/releases/{ns}/{name}/manifest` | read | `?revision=` | `{"revision","manifest"}` (Secrets and Route/BuildConfig/Build credentials redacted) |
| POST | `/releases/{ns}/{name}/rollback` | write | `{"revision"}` (0 = previous) | `{"release"}` |
| POST | `/releases/{ns}/{name}/upgrade` | write | `{"chart"?, "values", "reuseValues", "dryRun"}` | `{"release","manifest","notes","currentManifest","baseRevision","baseStatus"}`: `currentManifest` is the manifest of `baseRevision`, the revision Helm upgrades from (the last deployed one after a failed upgrade); `409` while another operation on the release is pending |
| DELETE | `/releases/{ns}/{name}` | write | `?keepHistory=` | `{"ok":true,"release"}` |
| POST | `/install` | write | `{"name","namespace","createNamespace","chart":{"repo","name","version"}\|{"ref","version"}\|{"uploadId"},"values","dryRun"}` | `{"release","manifest","notes"}` |
| GET | `/repos` | read | — | `[{"name","url","authenticated","chartCount","updated","error"?}]` |
| POST | `/repos` | admin (global) | `{"name","url","username"?,"password"?}` | the repository; `409` for a duplicate name |
| DELETE | `/repos/{name}` | admin (global) | — | `{"ok":true}` |
| POST | `/repos/update` | admin (global) | — | `{"repos":[{"name","ok","error"?}]}` |
| GET | `/charts/search` | read | `?q=` | ≤ 100 charts with their versions |
| GET | `/charts/values` | read | `?repo=&chart=&version=` or `?uploadId=` | `{"chart","values"}` |
| POST | `/charts/oci/values` | write | `{"ref":"oci://…","version"}` | `{"chart","values"}` |
| POST | `/charts/upload` | write | multipart field `chart` (`.tgz`, ≤ 20 MiB) | `{"uploadId","chart","expiresAt"}` (24 h); `409` when the upload quota is reached |

The optional query flags `dryRun` (install and upgrade), `keepHistory` (uninstall)
and `all` (values) each accept a single `true` or `false`. Invalid flags return
`400 bad_request` before the operation starts.

Chart repositories are shared by every cluster. Adding, removing and
updating them are *global* admin routes: they need a global admin and the
plugin enabled, but no active cluster, and they ignore the expected-cluster
pin, the cluster's read-only flag and whether Helm is available on it.
Their audit rows name no cluster. (Before v0.14 an operator could update
the indexes.)

Install and upgrade dry runs need `write` and are audited: Helm's
server-side dry run reads objects for template `lookup`s with KubeBench's
own credential.

### Argo CD — `/api/plugins/argocd` (§7.5)

Available when the cluster serves `applications.argoproj.io/v1alpha1`.
Works through the CRDs; no Argo CD API token.

| Method | Path | Level | Parameters | Answer |
|---|---|---|---|---|
| GET | `/applications` | read | `?ns=` | application summaries |
| GET | `/applications/{ns}/{name}` | read | — | detail: sources, resources, conditions, history, operation state |
| POST | `/applications/{ns}/{name}/sync` | write | `{"revision"?,"prune"?,"dryRun"?,"resources"?,"syncOptions"?}` | the detail. Omit `resources` or send `null` to sync everything. An empty array returns `400 bad_request`. A running operation returns `409` |
| POST | `/applications/{ns}/{name}/refresh` | write | `?hard=` | the detail |
| POST | `/applications/{ns}/{name}/rollback` | write | `{"historyId","prune"?}` | the detail; `409` with automated sync |
| DELETE | `/applications/{ns}/{name}` | write | `?cascade=` (default true) | `{"deleted":true,"cascade"}` |
| GET | `/projects` | read | — | AppProjects |
| GET | `/applicationsets` | read | — | ApplicationSets |

Sync and rollback try again when the controller wrote the Application
between KubeBench's read and its change; they answer `409` when an
operation started meanwhile or the Application was deleted and created
again (`argocd.application_replaced`). Refresh only sets the refresh
annotation.

### Storage — `/api/plugins/storage` (§7.6)

Always available.

| Method | Path | Level | Parameters | Answer |
|---|---|---|---|---|
| GET | `/overview` | read | — | `{classes, defaultClass, pvcs, pvs, capacity: {requestedBytes, provisionedBytes, availableBytes}, csiDrivers, snapshotsAvailable, errors}`: storage classes (default marker, each with `pvcs`, `pvs`, `requestedBytes`), counts and capacity. A list the credential cannot read leaves what depends on it `null` (unknown, never 0) and adds `{section: classes\|pvcs\|pvs\|csiDrivers\|snapshots, error, errorReason?, errorParams?}` to `errors`; the request fails only when no list could be read |
| GET | `/pvcs` | read | `?ns=` | claim summaries (with `expandBlocker`) |
| GET | `/pvs` | read | — | volume summaries |
| GET | `/csidrivers` | read | — | CSI drivers |
| GET | `/snapshots` | read | `?ns=` | VolumeSnapshots; `503 capability_unavailable` without the snapshot CRDs |
| POST | `/pvcs` | write, dry-run | `{"namespace","name","storageClassName"?,"accessModes","size","volumeMode"?,"volumeName"?,"dataSource"?,"labels"?}` | `{"apiVersion","kind","namespace"?,"name","dryRun","warnings"?,"warningReasons"?}` |
| POST | `/pvs` | write, dry-run | `{"name","capacity","accessModes",…,"hostPath"\|"nfs"\|"local"\|"csi"}` | as above |
| POST | `/storageclasses` | write, dry-run | `{"name","provisioner",…}` | as above |
| PATCH | `/pvcs/{ns}/{name}/resize` | write | `{"size"}` | the claim summary without needing to list StorageClasses. `409` when not Bound or the class does not allow expansion |

### Security — `/api/plugins/security` (§7.7)

Always available. Scans only read the cluster.

| Method | Path | Level | Parameters | Answer |
|---|---|---|---|---|
| POST | `/scan` | read | `{"includeSystem"?: bool}` | the report: `generatedAt`, `score`, `counts`, `findings`, `skipped`, `warnings`, `inventory`, `systemNamespaces`; `409` while a scan with other options runs. On OpenShift the SCC checks run too (category `openshift`, target `scc`; §7.15) and `inventory` counts `securitycontextconstraints` |
| GET | `/report` | read | — | the last report of the cluster, or `null`; with impersonation the caller's own, kept for an hour |
| GET | `/checks` | read | — | the check catalog |
| GET | `/export` | read | `?format=md\|csv` | a file download; `404` before the first scan |
| GET | `/accepted` | read | — | stored acceptances `{key, checkId, resource, by, reason, at, expiresAt?, expired}`; with impersonation only those of findings in the caller's last scan (admins: all) |
| POST | `/accept` | write | `{"key","reason","expiresAt"?}` | the acceptance; `409` before the caller's first scan, `404` when the caller's last scan has no such finding |
| DELETE | `/accept/{key}` | write | — | `{"ok":true}`; with impersonation `404` unless the finding is in the caller's last scan (admins: any) |

### Access — `/api/plugins/access` (§7.8)

Always available; every route is `read` and not audited.

| Method | Path | Parameters | Answer |
|---|---|---|---|
| GET | `/subjects` | — | users, groups and ServiceAccounts named by bindings |
| GET | `/subjects/{kind}/{name}` | `?namespace=` | `{subject, user, groups, missing?, bindings, rules}` (effective rules with their binding path) |
| GET | `/who-can` | `?verb=&group=&resource=&subresource=&namespace=&name=` or `?verb=&path=` | `{request, subjects:[{kind, name, namespace?, grants}]}` |
| GET | `/risky` | — | roles with risks, most severe first; on OpenShift also `scc-privileged` (critical) and `scc-anyuid` (high) for "use" of privileged or anyuid SCCs (§7.15) |
| GET | `/graph` | `?namespace=&system=true` | `{subjects, bindings, roles, edges, truncated}` (≤ 300 bindings) |
| POST | `/review` | `{"subject":{kind,name,namespace?},"verb","group","resource","subresource","namespace","name"}` or `{subject, verb, path}` | `{allowed, denied?, reason?, evaluationError?, user, groups, grants}` (a SubjectAccessReview; 30 per user per minute) |

### Gateway API — `/api/plugins/gateway` (§7.18)

Available when discovery serves `gateway.networking.k8s.io` Gateways.
Every route is `read`. Each resource is read at the most preferred
version that serves it; a resource the cluster does not serve answers
`503 capability_unavailable` (`gateway.not_served`). `?ns=` is optional
(all namespaces) and must be a namespace name.

| Method | Path | Parameters | Answer |
|---|---|---|---|
| GET | `/kinds` | — | the served resources `[{resource, kind, apiVersion, namespaced, route}]` (GatewayClass, Gateway, HTTPRoute, GRPCRoute, TLSRoute, TCPRoute, UDPRoute, ReferenceGrant, BackendTLSPolicy) |
| GET | `/gatewayclasses` | — | `[{name, controller, description, accepted, conditions, gateways, age}]`; `gateways` is `null` when the Gateways cannot be listed |
| GET | `/gateways` | `?ns=` | `[{namespace, name, class, addresses, listeners, accepted, programmed, conditions, attachedRoutes, routes, age}]`; a listener is `{name, protocol, port, hostname, tlsMode, certificateRefs, allowedRoutes, allowedKinds, attachedRoutes, programmed, conditions}`; `attachedRoutes` is the controller's count, `routes` the routes of any namespace whose parentRefs name the Gateway (`null` when the routes cannot be listed) |
| GET | `/gateways/{ns}/{name}` | — | the Gateway plus `routeList`: those routes, backends resolved |
| GET | `/routes` | `?ns=&resource=` | routes of every served route kind, or of one (`resource=httproutes`; `400` for a resource that is not a route): `[{resource, kind, apiVersion, namespace, name, hostnames, parents, rules, accepted, age}]`; a parent is `{group, kind, namespace, name, sectionName, port?, controller, accepted, resolvedRefs, reason, message}`, a rule `{name?, matches, filters, backends}`, a backend `{group, kind, namespace, name, port?, weight?, service, exists}` (`exists` is `null` when the Services could not be listed) |
| GET | `/routes/{resource}/{ns}/{name}` | — | one route |
| GET | `/referencegrants` | `?ns=` | `[{namespace, name, from:[{group, kind, namespace}], to:[{group, kind, name}], age}]` |
| GET | `/backendtlspolicies` | `?ns=` | `[{namespace, name, targets, hostname, caCertificateRefs, wellKnownCACertificates, ancestors, accepted, age}]` |

Condition statuses (`accepted`, `programmed`, `resolvedRefs`) are `"True"`,
`"False"`, `"Unknown"` or `""` while no controller reported; a route's
`accepted` is `"True"` when every parent accepted it and `"False"` when any
refused it.

### Admission — `/api/plugins/admission` (§7.19)

Always available; every route is `read`.

| Method | Path | Parameters | Answer |
|---|---|---|---|
| GET | `/overview` | — | `{engines, policies, bindings, webhooks, reports}`: `engines` `[{id: vap\|map\|kyverno\|gatekeeper, served, apiVersion, error?, errorReason?, errorParams?}]` (an engine whose list failed explains why; the others are still listed); `policies` `[{engine, group, resource, kind, apiVersion, namespace, name, status: Ready\|NotReady\|Unbound\|Unknown, message, actions, rules, targets, bindings, violations, constraints, age}]` (`null` where a count does not apply); `bindings` of ValidatingAdmissionPolicies and MutatingAdmissionPolicies `[{engine, resource, kind, apiVersion, name, policy, actions, paramRef, scoped, age}]`; `webhooks` `[{resource, kind, name, webhooks, failurePolicies, targets, age}]` (when the mutating or the validating configurations cannot be listed, the others still are and `webhooksError`, `webhooksErrorReason`, `webhooksErrorParams` say why); a template's `constraints` is `null` when its constraints could not be listed; `reports` (Kyverno policy reports per namespace) `[{namespace, reports, pass, fail, warn, error, skip}]` |
| GET | `/policies/{group}/{resource}/{name}` | `?ns=` (Kyverno Policies) | the policy plus `ruleList` `[{name, type, detail, message}]`, `bindingList`, `constraintList` (a template's constraints), `violationList` `[{namespace, kind, name, message, action, rule?}]` (at most 200, `truncated`); `400` for a resource that is not a policy, `503 capability_unavailable` when not served |

### Notes — `/api/plugins/notes` (§7.13)

Always available. Notes are KubeBench data, so a read-only cluster does not
block them. A note is
`{"id","visibility":"personal"|"shared","clusterId"|null,"clusterName","resource":{"apiVersion","kind","namespace","name"}|null,"title","body","tags","pinned","version","createdBy","createdAt","updatedBy","updatedAt"}`
(`createdBy`/`updatedBy` are `""` once that user was deleted). Another
user's personal note, and a shared note of another cluster, answer
`404 not_found`, for admins too.

| Method | Path | Access | Body / parameters | Answer |
|---|---|---|---|---|
| GET | `/notes` | read | `?scope=all\|personal\|shared&clusters=current\|all&kind=&apiVersion=&namespace=&name=&tag=&q=&limit=200&body=false` | `{"items":[note],"truncated"}`, pinned first, then newest; bodies only with `body=true` |
| GET | `/notes/{id}` | read | — | the note with its body |
| GET | `/tags` | read | the filters of `/notes` | `{"tags":[{"tag","count"}]}` |
| GET | `/counts` | read | `?kind=&apiVersion=&namespace=&name=` | `{"items":[{"apiVersion","kind","namespace","name","personal","shared"}]}` |
| POST | `/notes/personal` | read | `{"title","body","tags","pinned","global","resource"?}` | the note |
| PUT | `/notes/personal/{id}` | read | `{"title","body","tags","version"}` | the note; `409 conflict` for an outdated `version` |
| PUT | `/notes/personal/{id}/pin` | read | `{"pinned"}` | the note |
| DELETE | `/notes/personal/{id}` | read | — | `{"deleted":id}` |
| POST | `/notes/shared` | contribute | `{"title","body","tags","pinned","resource"?}` | the note |
| PUT | `/notes/shared/{id}` | contribute | as for personal notes | the note |
| PUT | `/notes/shared/{id}/pin` | contribute | `{"pinned"}` | the note |
| DELETE | `/notes/shared/{id}` | contribute | — | `{"deleted":id}`; `403 forbidden` unless the caller wrote it or is an admin |

Limits: title 200 characters, body 64 KiB, 16 tags, 1000 notes per author
(`409 conflict`). Shared-note changes are audited with target `note/<id>`
and at most the object (`{"resource":"Deployment/shop/web"}`) or
`{"pinned":true}` as detail; personal notes are not audited.

Live updates: every stored change publishes the topic `kubebench:notes`
on `GET /api/watch` — a shared note's to the streams on its cluster, a
personal note's to its owner's streams only (on any cluster).

The Topology plugin has no backend routes: it reads through the core
routes and the passthrough.

## Audit records

The router writes one row per audited request: `action` is
`"<METHOD> <route pattern>"` (for example `POST /api/deployments/scale`) or
a named action (`exec.session`, `service.proxy`, `route.proxy`, `argocd.sync`;
sign-ins, local and external, are `auth.signin` rows with
`{"source","address"}` or `{"source","address","reason":"<failure class>"}`
(`rate_limited` once per blocked login and window), and changes of one's
own password are `auth.password` rows with
`{"address","sessionsEnded","forced"?}` or
`{"address","reason":"wrong_password"|"rate_limited"}`, written by those
routes themselves), `target` is
`<kind>/<namespace>/<name>`, `status` the HTTP status and `detail` a short
JSON object or the refusal. On a cluster that impersonates its users,
`impersonatedUser` and `impersonatedGroups` say whom the request was sent
as (§7.20). Request bodies are never recorded. See §3.4 of
the design for the full rules.
