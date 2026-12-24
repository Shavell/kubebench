# Compatibility for 1.0

> **Draft.** This page describes the code as it is now. The 1.0 release
> candidate finalises it; until then it may still change.

This page lists what KubeBench keeps compatible from 1.0 on and what it
does not. The rules themselves (Semantic Versioning, deprecation before
removal, the forward-only database) are in
[releasing.md](releasing.md#compatibility-and-deprecation); security
support is in [SECURITY.md](../SECURITY.md#supported-versions).

Three classes:

- **Stable**: a minor or patch release only adds to it. Removing or
  changing something stable follows the deprecation rule and happens in a
  major release.
- **Experimental**: may change or go in any minor release. The CHANGELOG
  says so under Changed or Removed; no deprecation period is promised.
- **Not covered**: internal; no promise at all.

Adding a route, a field, a query parameter, an error or reason code, a
setting, a chart value, an audit action or an SDK member is not a breaking
change. Clients ignore JSON fields they do not know and handle codes they
do not know like the generic error of the HTTP status.

## HTTP API

| What | Class |
|---|---|
| Core routes under `/api` listed in [api.md](api.md) (except below), with their methods, access levels, query parameters, request and response fields and status codes | stable |
| `GET /healthz`, `GET /readyz` and `GET /api/version` | stable |
| The session: `POST /api/auth/login`, the `kubebench_session` cookie, `POST /api/auth/logout` | stable |
| The expected-cluster pin: `X-KubeBench-Cluster` and `cluster=` on streams | stable |
| Stream protocols: the events of `GET /api/watch` and `GET /api/logs/stream`, the terminal frames of `GET /api/exec/ws` | stable |
| Live-update topic names (Kubernetes resource names, `<resource>.<group>`, `kubebench:notes`) | stable |
| `GET /plugins/{id}/{file...}` (files of external plugins) | stable |
| Backend plugin routes under `/api/plugins/<id>/` (Helm, Argo CD, Storage, Security, Access, Gateway API, Admission, Notes) | experimental |
| `GET /api/k8s/{path...}` (the read passthrough): its answers are the cluster's own, and the paths, kinds and subresources it refuses may grow in any release | experimental |
| `GET /api/watch/status` (diagnostics) | experimental |
| Numeric limits: stream and terminal counts, body sizes, sign-in limits, time-outs | stable where a setting controls them; otherwise they may be tuned in a minor release. Clients handle `413`, `429` and `504` anyway |
| The service browser's proxied URLs (`/proxy/{token}/...`) | not covered (made for the UI) |

Scripts use the session cookie: sign in with `POST /api/auth/login`, keep
the cookie and send it with each request. Users who sign in only through
OIDC cannot do that. API tokens are not part of 1.0.

### Errors

| What | Class |
|---|---|
| The error body `{"error","code","reason"?,"params"?}` | stable |
| The `code` values ([api.md](api.md#errors)) | stable |
| Reason codes and the names of their parameters, also in statuses and stream messages (`reasonCode`/`reasonParams`, `warningReasons`, ...) | stable; the reasons of experimental routes follow the route |
| The English `error` text and the translations | not covered; branch on `code` and `reason`, never on the text |

## External UI plugin SDK

| What | Class |
|---|---|
| `window.KubeBench` at `apiVersion` `1` with the members of [`src/core/plugin/sdk/kubebench.d.ts`](../src/core/plugin/sdk/kubebench.d.ts), including the React major version it shares through `React` and `jsxRuntime` | stable ([plugins.md](plugins.md#sdk-reference)) |
| `apiVersion` itself: version `1` includes React 19; a new React major version or another breaking SDK change makes it `2`, in a major release only ([SDK versions](plugins.md#sdk-versions)) | stable |
| `plugin.json` fields (`id`, `name`, `version`, `description`, `category`, `entry`), the reserved `sdk` field, the plugin folder layout and the loading rules | stable |
| The backend plugin routes a plugin calls through `api.pluginApi(id)` | experimental, as above; `api.pluginApi` itself is stable |
| Built-in UI plugins, their tab kinds and the frontend's own modules | not covered, except the tab kinds `plugins.md` names as stable |
| Backend plugins (`internal/plugin`) | not covered: they are linked into the binary |

## Configuration and installation

| What | Class |
|---|---|
| `KUBEBENCH_*` variables, `PORT` and `KUBECONFIG`, with their meaning and defaults ([configuration.md](configuration.md)) | stable |
| Helm chart values as `charts/kubebench/values.schema.json` describes them; since the schema refuses unknown values, renaming or removing a value is breaking | stable |
| The chart's resource names and selector labels (a rename breaks `helm upgrade`) | stable |
| The command line: `kubebench [--version] [healthcheck \| initial-admin-password]`, exit status `2` for invalid configuration | stable |
| `install.sh` options and the package layout: the `kubebench` service, `/etc/kubebench/kubebench.env`, `/var/lib/kubebench` | stable |
| Log messages and their format | not covered |

## Audit log

| What | Class |
|---|---|
| Action names: `"<METHOD> <route pattern>"` of an audited route, and the named actions (`auth.signin`, `auth.password`, `exec.session`, `service.proxy`, `pod.proxy`, `ingress.proxy`, `route.proxy`) | stable; the actions of experimental routes, and the extra rows of a plugin (`argocd.sync`, `argocd.rollback`), follow the route |
| Row fields of `GET /api/audit` and the `target` format | stable |
| The keys of `detail` | stable; new keys may be added |

The action of a route stays the same when the route's path changes: the
old name is kept in `auditActions` (`backend/internal/api/routes.go`).

## How it is checked

Snapshots of the current code are committed, and CI (`go test`,
`npm test`) fails when the code drifts from them:

| Snapshot | What it lists |
|---|---|
| `backend/internal/api/testdata/compat/routes.txt` | every route with its method, access level and the `dry-run` and `global` flags (`docs/api.md` must list the same routes and levels) |
| `backend/internal/api/testdata/compat/audit-actions.txt` | the audit action of every audited route, and the named actions |
| `backend/internal/api/testdata/compat/error-codes.txt` | the `code` values |
| `backend/internal/api/testdata/compat/reasons.txt` | the reason codes with their parameter names |
| `src/core/plugin/sdk/kubebench.surface.txt` | the declarations of `kubebench.d.ts`, without comments |

After a deliberate change, regenerate them all with

```sh
make contract-update
```

and commit the result with the change, so that the review sees the
contract move. An addition only needs the update. A route, code or reason
code that is gone is a removal: `make contract-update` refuses it until the
CHANGELOG names it, backquoted, under `### Removed` in the `[Unreleased]`
section, and docs/api.md says what to use instead. Removing something
stable also follows the
[deprecation rule](releasing.md#compatibility-and-deprecation). Changes to the SDK surface
are reviewed by hand: only additions are allowed in a minor release.

## Data directory and database

| What | Class |
|---|---|
| `KUBEBENCH_DATA_DIR` and `KUBEBENCH_DB`, the files the docs name in them: the database, `initial-admin-password`, `plugins/` | stable |
| The upgrade path: a release migrates the database of every earlier release forward, without stops in between (today from the first schema on) | stable |
| Going back to an older release: restoring the copy taken before the migration (`<KUBEBENCH_DB>.pre-v<new>-from-v<old>.bak`, [rolling back](deployment.md#rolling-back)) | stable; an older release never opens a newer database |
| The database schema itself (tables, columns) | not covered: use the API, not the database |
| The Helm cache and uploads under `helm/`, plugin data | not covered |

## Security fixes

A security fix may refuse a request that was allowed before, or make a
default safer, in a minor or patch release. The CHANGELOG lists it under
Security, with what to set to keep the old behaviour where that is still
possible.

## Not covered

Besides the rows above: Go packages under `backend/internal`, the
frontend's modules, the UI's layout, wording and translations, mock mode
(`?demo`), the bundled CHANGELOG and What's new, the end-to-end tests, and
anything marked experimental in the docs.
