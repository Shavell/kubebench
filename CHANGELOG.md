# Changelog

All notable changes to KubeBench are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

<!--
Versions 0.1.0 to 0.4.0 were never tagged. Their entries were reconstructed
from `git log --reverse acc8149`: 0.2.0, 0.3.0 and 0.4.0 are the image
versions that the commit messages of b382f96, 6bec8c1 and acc8149 report as
deployed; 0.1.0 collects everything up to the first container image and Helm
chart (chart appVersion 0.1.0, d14cadc and a0129ab). Their links point at
those commits.
-->

## [Unreleased]

## [0.15.0] - 2026-12-24

### Added

- Server: `GET /readyz` reports whether the database answers (503 when it
  does not or while the server shuts down); `/healthz` stays a liveness
  check.

### Changed

- Helm chart and manifests: The readiness probe asks `/readyz`, so a pod
  whose database stops answering leaves the Service instead of taking
  requests that fail; the startup and liveness probes stay on `/healthz`.
- A custom resource list reads only its own CustomResourceDefinition instead
  of every definition in the cluster, so it opens faster on clusters with many
  CRDs.
- A log stream that follows the pods of a selector lists them from the API
  server's cache, and less often while they stay the same (from every 5 s up
  to every 60 s, back to 5 s on a change).
- Clusters: The connection to a cluster nobody used for 30 minutes is
  closed, which stops its metrics sampler, Prometheus discovery, CRD watch
  and live updates until the next request; open live-update streams,
  terminals and service browser pages keep it open. Set the time with
  `KUBEBENCH_CLUSTER_IDLE_TIMEOUT` (`0` keeps connections open).
  `GET /api/watch/status` reports the open connections as `runtimes`.
- Helm: The sidebar lists the releases of the namespace selected in the
  status bar, like the Releases page, and release lists refresh for changes
  made outside KubeBench at most every 15 seconds, as any Secret change in
  the cluster made them read every release again.
- Helm: Listing releases reads and decodes only the latest revision of each
  release, keeps what it decoded until the release changes, and stops,
  like every other release read, when the request ends; on clusters with
  many releases and long histories it no longer reads every stored
  revision.

### Fixed

- Helm chart: An empty entry in `networkPolicy.apiServer.cidrs` or
  `networkPolicy.extraEgressCIDRs` (what `--set key={}` produces) is refused
  by the values schema instead of failing the upgrade on the cluster; the
  chart README shows `--set-json` for these lists.
- `GET /api/events/recent` returns the newest Events (optionally of one type
  and namespace) without sending the whole list; `/api/resource?key=events`
  takes `type` (`docs/api.md`).
- The Pod, Deployment, Service and Node lists return each object's `uid`.
- Lists read with a row limit (the list views' 2,000 rows) ask the API
  server for only those rows; on a large cluster each refresh made it build
  and send the whole list. Server-side counts read one page where the
  cluster reports the rest.
- The Events view shows the newest 2,000 events, 2,000 more with each "Load
  more" up to 10,000, instead of loading every Event of the cluster on each
  refresh; "Warnings only" filters on the server. The overview's recent
  warnings no longer load every Event either.
- A detail page's events table reads from the API server's cache and no
  longer reads its object again on every refresh.
- API: `GET /api/crds/{name}` returns one CustomResourceDefinition, described
  as in `GET /api/crds` (`docs/api.md`).
- With impersonation, each user's last security report is kept for an hour
  and at most 64 of them; before, they were never released. After that the
  Security pages ask for a new scan.
- The cache of plugin availability no longer grows past its limit.
- Metrics: The metrics-server sampler's memory no longer grows with the
  cluster's Pods. It keeps an hour of cluster and node use, reads the nodes'
  capacity every few minutes instead of on every scrape, and reads Pod
  metrics only for the Pods whose charts are open (up to 200 per cluster). A
  Pod's chart starts when it is first opened, with the Pod's current use. A
  failing read of Pod metrics no longer hides the cluster and node charts.
- In a container with a memory limit, the server sets its soft memory limit
  to 90% of it (unless `GOMEMLIMIT` is set), so it collects garbage harder
  before it reaches the limit.
- Keyboard and screen reader support for the sidebar trees, the editor tabs
  and the resize handles: the arrow keys move through tree nodes and tabs
  and resize the sidebar, the panel and the side editor group, and Delete
  closes the focused tab (asking first when it has unsaved changes).

## [0.14.0] - 2026-12-24

### Security

- Authentication: Group mappings are bound to their cluster by ID instead of
  by name: a mapping keeps a renamed cluster, goes with a deleted one and
  never applies to another cluster that later takes the name. The upgrade
  binds existing mappings to the cluster of their name; mappings that name no
  cluster become pending and grant nothing until an admin binds them
  ("Bind" in Settings > Authentication).
- Plugins: External UI plugins load one after another, and each can
  register only under its own id; boot takes a little longer with several
  plugins (`docs/plugins.md`).
- Releases are built only from a release tag whose commit is on `main`, after
  the CI and Trivy checks, the end-to-end suite and the upgrade test from the
  previous release run on that commit; the documented signature checks accept
  only signatures made for a release tag.

### Added

- The Helm chart in `oci://ghcr.io/shavell/charts` is signed with cosign and
  has a build provenance attestation, like the image (`docs/releasing.md`,
  Verifying a release).
- `install.sh` checks where a download comes from when the host has the
  tools: the cosign signature of the release's `checksums.txt`, or else the
  build provenance of the package with a signed-in `gh`; a check that fails
  stops the install. `--require-signature` refuses to install without
  either tool.

### Changed

- The documented one-line install and the installer's upgrade command in
  Updates download `install.sh` from the release
  (`https://github.com/Shavell/kubebench/releases/latest/download/install.sh`
  or `/releases/download/vX.Y.Z/install.sh`) instead of from `main`, so it
  is the installer that was released with that version.
- The container image is built with the Go release of `backend/go.mod`'s
  toolchain line and with Node 24, the versions CI tests (Node 26 before);
  other base images fail the build, and a release scans the image's binary
  for known vulnerabilities before it is published.
- Releases: the image tags (`X.Y.Z`, `X.Y`, `latest`) and the Helm chart are
  published only when a release is published, after it was tested as a
  draft, and the chart only once its image is tagged. `latest` and `X.Y` move
  only to the highest release, so a later patch of an older line no longer
  takes `latest` back.
- Docs: A draft of `docs/compatibility.md`, which lists what stays compatible
  from 1.0 on (the core HTTP API, error and reason codes, the plugin SDK,
  settings, chart values, the command line, audit actions, the data
  directory) and what is experimental (backend plugin routes, the read
  passthrough, `GET /api/watch/status`).
- API: Group mappings carry `clusterId` and `pending` and accept an optional
  `clusterId`; a cluster name in a request binds the cluster of that name at
  that moment. A mapping to a name without a cluster no longer starts
  granting when such a cluster is added. Renames no longer record
  `groupMappingsMoved` nor refuse a name that pending mappings use
  (`clusters.rename_mapping_conflict` is gone).
- Audit: Filtering the audit log by user or cluster uses an index. The first
  start after the upgrade builds the indexes, which takes longer on a large
  audit log. A page of the audit log that takes longer than 10 s (an action
  filter on a large log) ends with `503` instead of holding up other
  requests.
- API: Every route reads JSON bodies and boolean query parameters the same
  way. A body must be sent as `Content-Type: application/json` (otherwise
  `415`), may only hold the fields the route knows and exactly one JSON
  value, and a body over the route's limit is `413`; the errors carry the
  reasons `request.json_required`, `request.too_large`,
  `request.body_required`, `request.invalid_json` and
  `request.trailing_data`. Booleans in query strings are only `true` or
  `false` (no longer `1` or `t` on core routes), and a malformed query
  string is refused with `request.invalid_query` instead of losing the
  pairs it cannot read. Scripts that post JSON without the header must
  add it.
- API: A `429` of the Kubernetes API server keeps the `Retry-After` it
  asked for.
- Helm: Updating the chart repositories' indexes needs a global admin, like
  adding and removing them; operators could before. The three repository
  actions no longer depend on the admin's active cluster: they work with no
  cluster, on a read-only cluster and where Helm is unavailable, and their
  audit rows name no cluster. Upgrade note: scripts that call
  `POST /api/plugins/helm/repos/update` with an operator's session now get
  `403 admin_required`.
- Helm chart: With `networkPolicy.enabled` and no `networkPolicy.apiServer.cidrs`,
  the install notes list the API server addresses the policy allows, which stay
  fixed until the next upgrade; the chart README explains which CIDRs to set
  when the control plane's addresses can change.

### Removed

- API: The v0.4 request forms deprecated in v0.11: `POST /api/clusters` with
  query parameters (use a JSON body), `clusterIds` in
  `PUT /api/users/{id}/clusters` (use `assignments`), the `clusters` field
  of `GET /api/users` (use `assignments[].cluster`), `DELETE
  /api/clusters?name=` (use `DELETE /api/clusters/{id}`) and `POST
  /api/clusters/activate?name=` (use `?id=`). They are refused now; no
  response carries `Deprecation: true` any more.

### Fixed

- Helm chart: A `helm upgrade` that changes the OIDC client secret, the LDAP bind
  password or an identity provider CA bundle restarts the pod, which read the
  old value until it was restarted by hand.

## [0.14.0-rc.2] - 2026-12-24

Pre-release of 0.14.0, with the same changes (listed under 0.14.0).

## [0.13.0] - 2026-12-23

### Added

- API: `/api/pods`, `/api/deployments`, `/api/services` and `/api/nodes` take
  `name` and `labelSelector`, and Deployments carry their `selector`.
- Authentication: When `KUBEBENCH_AUTH_GROUP_MAPPINGS` changes after the group
  mappings were seeded from it (removing it included), KubeBench logs a warning
  at startup and Settings > Authentication shows it, with the configured
  mappings that are not stored; the change is still ignored.

### Changed

- Workloads: The detail pages of Pods, Deployments, Services and Nodes, and
  the container pickers, read only their object instead of every object of
  the namespace (or every node).
- Workloads: The one-step scale actions (the Deployment row menu's "Scale
  up" and the detail page's −/+) are refused when the replica count changed
  since it was shown, e.g. by an autoscaler, instead of overwriting it; the
  list refreshes. Scaling to 0, and any one-step change on a production
  cluster, opens the Scale dialog first. `POST /api/workloads/scale` takes an
  optional `expectedReplicas` for this.
- Workloads: On clusters that impersonate users, the one-step scale actions
  need `get` as well as `patch` on the scale subresource and are disabled
  with the reason otherwise. The Deployment row menu gains "Scale…", which
  needs only `patch`.
- Plugins: Requests to plugin pages (Argo CD, Storage, Access, Admission,
  Gateway and the others) now end after `KUBEBENCH_REQUEST_TIMEOUT` with `504`
  when the cluster does not answer, like the core pages. Helm installs,
  upgrades, rollbacks and uninstalls and security scans keep their own
  limits; Helm chart, index and registry downloads give up after 2 minutes.

### Fixed

- Lists: A refresh that fails for a moment (network, timeout, server error)
  no longer replaces a loaded resource or Events list with an error page;
  the rows stay, with a notice saying how old they are and a Retry button,
  and bulk Pod delete waits for a successful refresh. A list that could not
  be loaded at all offers Retry too.
- Live updates: Views opened while their live-update stream is refused (too
  many streams, or the cluster connection is being rebuilt) are refreshed on
  a timer until it opens, and the status bar shows "Partly live" with the
  reason instead of "Live".
- Live updates: Opening another view no longer loses changes that the
  previous live-update stream had not delivered yet (a deleted Pod could stay
  listed), and a change between a view's first read and its stream opening
  is no longer missed.
- Live updates: A view that names an invalid live-update topic (for example
  an external plugin's `Pods`) is refreshed on a timer instead of stopping
  live updates for every view.
- Live updates: A refused stream for newly opened views is no longer retried
  once the session has ended, and the end of a stream that was already
  replaced no longer delays subscribing new views.
- Workloads: A Deployment's detail page lists the Pods its selector matches,
  also when they have no `app` label (such as CoreDNS's), and no longer shows
  other workloads' Pods with the same `app` label; its "Logs (all pods)"
  honours `matchExpressions` too.
- Logs: A pod whose container was still being created when "Logs (all pods)"
  opened is followed once it runs, instead of showing an error and never
  opening; a pod that matches again after it left is followed again.
- Logs: The log view keeps at most about 32 MB of text besides its 10,000
  lines, so long lines no longer make an open log tab grow without bound;
  Clear also drops lines that had not been shown yet.
- Clusters: Switching the active cluster (status bar, command palette,
  Clusters page, removing the active cluster) asks about unsaved editor
  changes before the server switches; keeping them leaves the active
  cluster unchanged, and a failed switch keeps them.
- Clusters: After editing the active cluster (e.g. a new credential), the
  terminal and custom resource pages follow its new capabilities at once
  instead of after a reload.
- Namespaces: Favourite and hidden namespaces and the last namespace filter
  are kept per cluster ID instead of per name, so renaming a cluster keeps
  them and a new cluster with an old name does not inherit them. Values
  saved by earlier versions move over the next time their cluster is
  active.
- Metrics: Charts that are already open load their series again when the
  metrics source changes in Settings, instead of keeping the previous
  source's data under the new source's name.
- Plugins: An external plugin whose script takes longer than 5 seconds to
  load (e.g. over a slow connection) may still register until 60 seconds
  have passed, instead of being refused and reported as timed out.
- Clusters: An API server or proxy that does not answer discovery no longer
  holds up that cluster's requests, live updates and counts indefinitely;
  discovery requests time out after 30 seconds.
- Live updates: A rejected credential (`401`), e.g. while a cloud token is
  renewed, no longer stops live updates of a resource type or the tracking of
  CustomResourceDefinitions until the cluster connection is rebuilt; they
  are polled meanwhile and retried with backoff.
- Live updates: A resource type whose watch keeps failing (an aggregated API
  or the network down) no longer shows as live with stale counts; it is
  reported as polled with the reason and restarted, and shows as live again
  once it has caught up. One that takes long to list the first time is
  polled meanwhile instead of staying in "starting".
- Clusters: Requests that arrive while an administrator saves a cluster are
  retried with the saved settings instead of failing with "cluster
  unavailable" (`503`) or, when activating it, "cannot connect" (`400`); a
  cluster saved again meanwhile is a `409` conflict to retry.
- Clusters: A capability check that fails because the cluster does not answer
  (network, server error, timeout) no longer turns off the terminal, custom
  resources, Helm or OpenShift resources until the cluster connection is
  rebuilt. The check is retried in the background, `/api/info` reports
  `capabilities.probeIncomplete` meanwhile, and open pages pick up the
  recovered capabilities without a reload; until then they show these
  capabilities as not checked yet instead of not permitted.
- Argo CD: Sync, rollback and refresh no longer fail with "the object has been
  modified" when the Argo CD controller updates the application at the same
  moment.
- Argo CD: While an operation runs, the application page re-reads only Argo CD
  applications every 3 seconds instead of every open view.
- Storage, Admission: The overviews no longer fail as a whole when the
  credential may not list one kind of object (for example webhook
  configurations or PersistentVolumeClaims); they say which list is missing and
  show the rest.
- Storage, Gateway API, Admission: Counts that could not be read (claims,
  volumes, capacity, Gateways per class, routes per Gateway, Gatekeeper
  constraints) show as unknown instead of 0.

## [0.12.0] - 2026-12-23

### Security

- Clusters: Group mappings follow a renamed cluster and are removed with a
  deleted one; a rename that would clash with the new name's mappings is
  refused. With `KUBEBENCH_AUTH_REQUIRE_GROUP`, mappings to clusters that are
  not in the inventory no longer admit a user.
- Helm: Chart uploads and downloads are limited in size and number (uploads
  `409`, downloads `429` beyond the limits), and downloaded archives are
  removed once loaded.

### Added

- Upgrades: Before migrating an existing database to a new schema, KubeBench
  copies it next to itself (`kubebench.db.pre-v<new>-from-v<old>.bak`, the two
  newest kept) and does not start when the copy cannot be written
  (`KUBEBENCH_SKIP_MIGRATION_BACKUP` skips it). The deployment guide describes
  how to roll back with it.
- API: `DELETE /api/clusters/{id}` removes a cluster by its ID.

### Changed

- Installer: `install.sh` refuses to install a release older than the
  installed one unless `--force` is given.
- Stopping KubeBench gives running requests, such as Helm operations, up to
  25 seconds instead of 10 (`KUBEBENCH_SHUTDOWN_GRACE`; the chart derives it
  from `terminationGracePeriodSeconds`).

### Deprecated

- API: `DELETE /api/clusters?name=` and `POST /api/clusters/activate?name=` are
  deprecated and will be removed in v0.14; use `DELETE /api/clusters/{id}` and
  `activate?id=`. Responses carry `Deprecation: true`.

### Fixed

- Plugins: A plugin view, tab, panel, status bar item or settings section that
  fails while rendering shows the error in its own area with Retry instead of
  blanking the whole workbench; Extensions marks the plugin so an
  administrator can turn it off.
- Clusters: Removing or switching to a cluster selects it by its ID, so a list
  opened before another administrator renamed clusters can no longer act on a
  different cluster.
- Native TLS: A renewed certificate and key (cert-manager, the OpenShift
  service CA, a renewal timer) are served without a restart; the files are
  checked every 30 seconds, and the log warns from seven days before the
  certificate's expiry.
- Helm: After a failed upgrade, the upgrade preview compares with the deployed
  revision Helm upgrades from, and the editor starts from that revision's
  values. An upgrade while another operation on the release is pending is
  refused with `409` and a hint; a release left pending says how to recover it.
- Helm: Closing an install or upgrade tab with edited values asks first.
- Helm: The list of chart repositories is replaced as a whole when it changes,
  so a failed write keeps the previous list.
- Argo CD: A sync with Prune or `Replace=true` asks for confirmation first, and
  on production clusters for the application's name.
- Notes: The editor is locked while a note is saved, and text typed during a
  save is no longer lost.

## [0.11.0] - 2026-12-22

### Security

- Impersonation: groups from identity providers can no longer use names reserved for KubeBench's role groups.
- Helm: Reading release notes now needs the same permission as reading release values.
- Sign-in: Rate limiting is stricter and more precise. Failed sign-ins are also
  limited per client address across all usernames and sign-in methods
  (`KUBEBENCH_LOGIN_MAX_FAILURES_PER_IP`, default 50 per 15 minutes, Helm
  `config.loginMaxFailuresPerIP`; users behind one NAT share it), and password
  checks run a few at a time.
- Audit: Local sign-ins and changes of one's own password are recorded with the
  client address; sign-in log lines are written safely.
- KubeBench's pages and API send headers against framing, limit the referrer
  and, over HTTPS, enable HSTS.
- Security plugin: With impersonation, users list, accept and remove only the
  accepted risks of findings they can see; administrators keep the full list.
- New installations no longer start with a well-known admin password: without
  `KUBEBENCH_ADMIN_PASSWORD` the first start generates a random one into
  `initial-admin-password` in the data directory (readable by the server's user
  only, never logged; `kubebench initial-admin-password` prints it). Upgrading
  keeps the existing users and passwords.

### Added

- Clusters: Administrators can enable per-user Kubernetes impersonation while adding a kubeconfig-backed cluster, without reopening its settings.

### Changed

- SECURITY.md lists the supported versions again: security fixes ship for the
  latest minor line only, before and after 1.0. docs/releasing.md defines what
  1.0 keeps compatible and how deprecations work.
- OpenShift manifests: `kubebench-openshift.yaml` no longer creates a Route, so
  nothing is exposed before the first sign-in; create the Route afterwards
  (deploy/openshift/README.md). Applying the new file keeps an existing Route.

### Deprecated

- API: The v0.4 request forms are deprecated and will be removed in v0.14:
  `POST /api/clusters` with query parameters (send a JSON body),
  `clusterIds` in `PUT /api/users/{id}/clusters` (send `assignments`), and the
  `clusters` field of `GET /api/users` (read `assignments`). Responses to the
  deprecated requests carry `Deprecation: true`.

### Fixed

- Live updates for Deployments and other grouped resources now reach impersonated users who can list them.
- Visible controls refresh Kubernetes permissions every minute and retry failed checks.
- Permission answers stay separate when a group name contains a comma.
- Workload, node, storage and Argo CD actions now check the permissions each action needs, including every selected Pod for bulk deletion.
- Demo: Scaling a namespaced workload without selecting a namespace now reports
  the missing namespace, matching live mode, instead of saying the workload was
  not found.

## [0.10.0] - 2026-12-18

### Security

- A browser tab can no longer change a cluster other than the one it shows.
  The active cluster belongs to the user, so switching it in one window also
  redirected the requests of the others. Requests now name the cluster they
  were made for, and a page whose cluster is no longer the active one shows
  a notice to reload or switch back.
- KubeVirt cloud-init data (user data and network data, often holding
  passwords and SSH keys) is redacted like Secret values in
  VirtualMachines, VirtualMachineInstances, their replica sets, pools and
  snapshot contents, and in the ControllerRevisions that keep copies of
  them: in lists, custom columns, YAML views, last-applied annotations and
  Helm manifests. YAML opened by kind alone (from an event's object link,
  for example) redacts custom resources too.
- The `/api/k8s` passthrough for external plugins refuses the kinds that
  can hold credentials (OpenShift Routes and builds, the KubeVirt kinds
  above, ControllerRevisions), which it could not redact, and everything of
  KubeVirt's subresource API but discovery, `version`, `guestfs` and
  `guestosinfo`.
- Watch, log and terminal streams end when a new sign-in changes the user
  name or groups the user is impersonated with, not only the role.
- A sign-in refused because the user name belongs to another account ends
  the refused account's sessions, like the other refusals.
- A request that was under way while a cluster was edited can no longer
  bring back its old credentials.
- KubeBench is built with Go 1.27.5 and `golang.org/x/net` 0.64.0, which
  fix vulnerabilities in the Go standard library and in host name handling.

### Changed

- **API clients must name the cluster.** Requests that write, run commands,
  open the service browser or send anything but a `GET` to a plugin need the
  header `X-KubeBench-Cluster: <id>`; without it they answer `428`, and
  `409` when another cluster is active. WebSocket clients can send
  `cluster=<id>` instead. `GET /api/info` returns the id
  ([docs/api.md](docs/api.md)). External UI plugins need no change.

### Fixed

- Argo CD: a selective sync no longer becomes a full sync when the selected
  resources disappear from the application while the dialog is open; the
  server refuses an empty resource list.
- Helm: a misspelled or malformed `dryRun`, `keepHistory` or `all` is refused
  instead of running the real operation, and a dry run preview is shown and
  installed only for the inputs it was made for.
- YAML editor: it is locked while an apply runs, also after switching tabs,
  and text changed in the meantime is kept as a draft.
- Storage: users who may not list StorageClasses can open the volume claims
  page and expand claims; a claim whose class they may not read says so.
- Custom resources: clicking a row right after the list opened works.
- Node, Deployment and Service pages say that the object no longer exists
  instead of loading forever.
- Admission policies: bindings that cannot be read are reported as unknown
  instead of "Unbound", bindings with only empty selectors no longer read
  as scoped, and an engine's error no longer keeps the reason of an earlier
  one.
- Gateway API: pages say that Gateways are not served instead of showing an
  empty list; reference grants and backend TLS policies sort by namespace,
  then name.
- Live updates: views shown again after being hidden read the change that
  was waiting, and the first status of notes arrives at once.
- Impersonation: concurrent edits of a cluster's settings answer with a
  conflict instead of losing one of them, a failed access review reports the
  cluster's error, and user names with invisible characters are refused with
  the real reason.

## [0.9.0] - 2026-12-09

### Added

- Kubernetes impersonation per user (opt-in per cluster, Clusters >
  Edit): requests are sent as the KubeBench user (local users prefixed
  `kubebench:`, single sign-on users with their groups, optionally the
  KubeBench role as a group and the account source), so the cluster's
  RBAC and audit log see the real user. KubeBench's roles stay the first
  gate; when the cluster's credential may not impersonate a user, their
  requests are refused with the reason instead of being sent with the
  credential.
- On impersonating clusters, buttons the cluster would refuse (delete,
  edit, shell, debug, Helm actions, Secret reveal) are disabled with the
  cluster's reason, the status bar shows whom requests are sent as, live
  updates, counts and metrics only show what the user may read, and the
  audit log records the impersonated user and groups.
- Gateway API views: GatewayClasses, Gateways with their listeners,
  attached and referencing routes and conditions, HTTP, gRPC, TLS, TCP and
  UDP routes with each parent's verdict, rules and backends (open a
  Service's page or its web UI in the service browser), ReferenceGrants
  and BackendTLSPolicies. Shown only where the cluster serves the Gateway
  API.
- Admission view: ValidatingAdmissionPolicies and
  MutatingAdmissionPolicies with their bindings, Kyverno ClusterPolicies
  and Policies with their policy report results, and Gatekeeper
  ConstraintTemplates and constraints with their violations, next to the
  admission webhook configurations. Read-only; policies open in the YAML
  editor. The webhook configuration lists gain an "Admission policies"
  action.
- Dynamic Resources (DeviceClasses, ResourceClaims,
  ResourceClaimTemplates, ResourceSlices), VolumeAttributesClasses and
  MutatingAdmissionPolicies with their bindings, read at the newest API
  version the cluster serves; a cluster that serves none shows why the
  list is unavailable.
- Custom resources: Scale… also for cluster-scoped kinds with a scale
  subresource.
- Helm chart: optional Gateway API `HTTPRoute` (`httpRoute.enabled`,
  `parentRefs`, `hostnames`, `annotations`, `labels`, `rules`), next to
  the Ingress and the OpenShift Route; by default it sends `PathPrefix /`
  to the KubeBench Service, and `config.trustProxy` follows it like an
  Ingress.
- Helm chart: `rbac.impersonation` grants the ServiceAccount the
  impersonate permission (optionally restricted to named users and
  groups).
- The server records how each cluster was added (pasted, path,
  `KUBECONFIG`, in-cluster, address bookmark); admins see it as `origin`
  in `GET /api/clusters`.

### Changed

- Node details list only that node's pods (`GET /api/pods?node=`),
  bounded like the other lists, instead of reading every pod of the
  cluster.
- The per-cluster cloud credentials of a kubeconfig added by path or
  seeded from `KUBECONFIG` can be removed (or replaced with an AWS
  profile) without `KUBEBENCH_ALLOW_AMBIENT_CLOUD_IDENTITY`, as such a
  kubeconfig is one of the server's own files. Clusters added before this
  version count as pasted unless their stored kubeconfig equals the
  current `KUBECONFIG` files; add such a cluster by path again to record
  its origin.

### Security

- The YAML editor's bundled DOMPurify (through Monaco) is 3.5.1, which
  fixes a `SAFE_FOR_TEMPLATES` sanitizer bypass (GHSA-hrxw-jjj6-2g2j).

## [0.8.4] - 2026-11-26

Contains everything listed under 0.8.3, which was tagged but not
published.

### Changed

- The documentation describes KubeBench on its own: the product
  comparison notes and the internal development prompts are removed, and
  the project's practices (code scanning triage, dependency updates,
  language and wording rules, test clusters) are written down in
  CONTRIBUTING.md and docs/releasing.md.

## [0.8.3] - 2026-11-26

### Added

- Clusters added with namespace-scoped credentials: KubeBench starts in
  the kubeconfig context's namespace (then in your last choice per
  cluster) instead of "All namespaces", and an admin can set a cluster's
  allowed namespaces, which the namespace pickers offer when the
  credential may not list namespaces. The list only shapes the UI; it is
  not a security boundary.
- Scaling (`POST /api/workloads/scale?apiVersion=…`) works for any kind
  with a `scale` subresource, such as Argo Rollouts and other custom
  resources.
- Cluster API requests time out after 30 s
  (`KUBEBENCH_REQUEST_TIMEOUT`, `0` = no limit) with a 504 instead of
  hanging on an unresponsive API server; log streams, live updates,
  terminals, exec, drain and Helm operations are not affected.
- Custom resources whose CRD has a scale subresource can be scaled from
  the custom resource list (row menu → Scale…, needs write permission);
  `GET /api/crds` reports each CRD's `scale` paths and
  `GET /api/crds/instances` the desired `replicas`.

### Changed

- Lists are read from the API server's watch cache in pages of 500
  instead of one unbounded quorum read from etcd; list routes accept an
  optional `limit` and report a cut list in `X-KubeBench-List-Remaining`.
- List views (Pods, Deployments, Services, Nodes, Namespaces, catalog
  lists, custom resources) load up to 2,000 rows and offer "Load 2,000
  more", with a notice that search, sorting and filters apply to the
  loaded rows.
- Live updates are paced: views that cannot be seen (a background browser
  tab, hidden side-group pages, editors under a maximized panel) refresh
  once when shown, a view never re-reads while its read is running, and
  continuous changes back off to one refresh every 5 s.
- The explorer's badges are counted on the server (new `GET /api/count`)
  instead of listing every Pod, Deployment, Service, Node and Namespace;
  detail pages read only their own kind in their namespace.
- The capability probe checks exec and Helm per namespace when the
  credential lacks them cluster-wide, so a ServiceAccount bound to one
  namespace keeps its terminal and Helm there.
- A Kubernetes 403 reads "No permission" with the denied verb, resource
  and namespace (in your language), and sidebars sum such refusals up as
  one quiet notice instead of a red banner per count.
- Live updates watch object metadata only, so Secret values are no
  longer downloaded by the watch hub.

### Fixed

- A custom resource list no longer flashes its loading line on every
  refresh.
- YAML editor: an edit of an object that changed on the server since
  editing started is refused ("changed on the server") instead of
  silently overwriting the other change; the editor offers to review
  your text against the current version or to discard it and reload.
  Dry runs detect it too.
- Custom resource lists show every printer column of the CRD, in its
  order, with full JSONPath support (filters such as
  `[?(@.type=="Ready")]` and indexes), formatted by type like
  `kubectl get` (dates as ages). Columns with a priority above 0 appear
  with "Show all columns".
- Discovery is refreshed whenever a CustomResourceDefinition is added,
  changed or deleted, so removed CRD versions no longer linger.
- Rolling a Deployment back no longer drops its annotations: the
  revision's annotations (such as its change-cause) are merged into the
  Deployment's own.
- Kubeconfigs using the legacy `oidc` auth provider work (ID tokens are
  refreshed in memory, per cluster) and can be pasted when the identity
  provider's CA is embedded; other auth providers are refused with a
  clear reason.
- Object events no longer include events of a deleted object of the same
  name or of same-name objects in other namespaces; event series show
  their real count and last-seen time, and events are listed newest
  first.
- One-shot exec (`POST /api/exec`) uses WebSocket with SPDY fallback and
  reports failures to run the command as errors instead of as output.
- Log streams by label selector follow pods that appear later (new or
  rescheduled) and stop following deleted pods.

### Security

- `kubebench healthcheck` verifies the server's TLS certificate against
  `KUBEBENCH_TLS_CERT` (its only trusted root) instead of skipping
  verification. Self-signed certificates keep working; a certificate
  without a subject alternative name, or an expired one, now reports the
  server as unhealthy.
- Helm chart uploads check the upload id where the archive path is built,
  so no id can name a file outside the uploads directory.
- Log lines that quote request input (failed audit writes, server errors)
  escape line breaks, so a request can no longer forge log lines.
- The service browser refuses an in-cluster path that starts with `//`.

## [0.8.2] - 2026-11-19

### Added

- Development: Go fuzz tests for the code that reads untrusted input
  (apply manifests, Secret and Helm manifest redaction, the service
  browser's paths and redirects, LDAP filters, OIDC claims, the release
  list), run for a short while in CI on `main` and weekly.

### Changed

- Releases carry their build provenance as `kubebench-<version>.intoto.jsonl`
  too (it was only in the attestations API), so it can be verified offline;
  added to 0.8.1 as well.
- The container image's base images (Node, Go, distroless) are pinned by
  the digest of their multi-arch index; Dependabot updates tag and digest
  together.
- Pushing a `v*` tag starts the release workflow (image and chart
  included; the GitHub release stays a draft), and pull requests that touch
  the image build and smoke-test it.

### Security

- A Helm manifest document with a stray leading indent is redacted too:
  the YAML parser read only its first key while Helm, which trims each
  document, saw the whole Secret (found by the CI fuzz job).
- A Helm release's manifest view no longer shows the values of a Secret
  written on the `---` line (`--- {kind: Secret, …}`) or whose kind is
  spelled with YAML escapes or tags; both were passed on unredacted.
- The service browser keeps redirects inside the browsing session: a
  `Location` with `..` segments, a leading space or backslash, or an
  `http:` URL without a host is no longer able to send the frame to
  KubeBench's own paths.
- `backend/go.mod` now requires Go 1.26.11 or later, so a build with an
  older Go (whose standard library has known vulnerabilities) is refused
  instead of producing a vulnerable binary. Release builds keep using the
  `toolchain` (Go 1.27.4).


## [0.8.1] - 2026-11-18

### Added

- **Verifiable releases**: every archive and package comes with an SPDX
  SBOM (`<file>.sbom.json`), `checksums.txt` is signed keylessly with
  cosign (`checksums.txt.sigstore.json`), the container image is signed
  with cosign, and the binaries, packages, chart, manifests, installer,
  offline bundle and image have GitHub build provenance attestations.
  `cosign verify-blob`, `cosign verify` and `gh attestation verify` check
  them; the commands are in `SECURITY.md` and `docs/releasing.md`.

### Security

- The binaries and `.deb`/`.rpm` packages are built with Go 1.27.4, like
  the container image. 0.8.0's binaries and packages were built with Go
  1.26.5, whose standard library has known vulnerabilities (among them in
  `net/http`, `crypto/tls` and `crypto/x509`). The 0.8.0 image already
  used Go 1.27.
- go-jose 4.1.6 (CVE-2026-116587, denial of service through crafted RSA
  keys in a JWK set, and two smaller fixes). govulncheck finds the affected
  code unreachable from KubeBench; the update keeps image scans clean.
- The YAML editor's bundled DOMPurify (through Monaco) is 3.4.18, which
  fixes several sanitizer bypasses.
- Every push and pull request is scanned with CodeQL, govulncheck,
  `npm audit`, Trivy and dependency review; OpenSSF Scorecard rates the
  repository weekly.

### Fixed

- Helm upgrades are no longer marked failed in the background after they
  succeeded: Helm 3.22 watches the upgrade's context from a goroutine that
  could see its cancellation after a successful upgrade had returned.


## [0.8.0] - 2026-11-18

_The GitHub release (its downloads) was withdrawn on 2026-11-18: its builds
have known vulnerabilities and were not signed. The `v0.8.0` tag remains for
the history. Use 0.8.1 or later._

### Added

- **OpenShift monitoring as a metrics source**: on OpenShift the charts,
  the overview and the status bar read from the cluster monitoring's Thanos
  Querier (with KubeBench's own token; it needs the
  `cluster-monitoring-view` ClusterRole), including network and filesystem
  series. Node charts also find OpenShift's node-exporter series, the disk
  chart reads RHCOS' root filesystem, and pod CPU and memory no longer count
  the pod cgroup twice.
- **OpenShift install with least privilege**: the Helm chart detects
  OpenShift (`openshift.enabled: auto`) and then leaves the UIDs and
  `fsGroup` to the SCC and pins the pod to `restricted-v2`, so both the
  `cluster-admin` and the `read-only` presets install without extra SCC
  grants. `route.enabled` adds a Route (edge, reencrypt with a service CA
  certificate, or passthrough), the `read-only` preset reads the OpenShift
  API groups (Routes, Projects, DeploymentConfigs, Builds, ImageStreams,
  SCCs; no SCC `use`) and gets `cluster-monitoring-view` for OpenShift
  monitoring, and the NetworkPolicy reaches OpenShift's DNS on port 5353
  and the Thanos Querier on port 9091. `hostUsers: false` runs the pod in a user namespace
  (`restricted-v3`). Plain manifests for OpenShift with a Route ship as
  `kubebench-openshift.yaml`; see the OpenShift section in
  docs/deployment.md.
- **OpenShift resources**: on OpenShift clusters the Workloads sidebar has
  an OpenShift group with Routes, DeploymentConfigs, BuildConfigs, Builds,
  ImageStreams, ImageStreamTags and Security Context Constraints, and
  Projects next to Namespaces, with columns of their own (Route host,
  TLS termination and admission, build phase and duration, …), conditions
  on the detail pages and Route → Service edges in the topology. Other
  clusters do not show them. A Route's TLS private key and the webhook
  secrets of BuildConfigs and Builds are hidden like Secret values,
  in Helm release manifests too.
- **Open a Route in the service browser**: "Open in browser" on a Route
  opens the Service behind it with the Route's host, and "Open route URL"
  opens its public address.
- **OpenShift version support**: the provider badge shows the OpenShift
  version (read from the ClusterVersion) and Red Hat's life cycle (full
  support, maintenance support, Extended Update Support), with a warning
  when it ends.
- **OpenShift security checks**: privileged and anyuid SCCs granted to
  users, groups or ServiceAccounts (in the SCC or through RBAC), workloads
  admitted with them and custom privileged SCCs; risky roles list SCC
  "use" grants. An SCC that forces UID 0 (or a UID range starting at 0)
  counts as anyuid, and one that adds capabilities such as `SYS_ADMIN`
  as privileged.

### Changed

- **Security scans skip OpenShift's own namespaces** (`openshift`,
  `openshift-*`, `kube-*` and those OpenShift labels as its own) on
  OpenShift unless system namespaces are included; on a fresh OpenShift
  5.0 cluster the default scan went from 633 to 73 findings. Other
  clusters still skip only `kube-system`, `kube-public` and
  `kube-node-lease`.

### Fixed

- **No made-up metrics**: a cluster without a working metrics API no
  longer reports metrics-server as available and 0% CPU and memory use.
  The overview, the allocation bars and the status bar show "—" / "No
  metrics" with the reason (e.g. the metrics API is not served, or its
  APIService is not available), and the charts show why they are empty.
  Nodes and pods that were not measured have no points instead of zeros.
- The container image's `/data` is writable by an arbitrary UID in group 0
  (OpenShift, `docker run --user <uid>:0`), not only by UID 65532.

## [0.7.0] - 2026-11-18

_The GitHub release (its downloads) was withdrawn on 2026-11-18: its builds
have known vulnerabilities and were not signed. The `v0.7.0` tag remains for
the history. Use 0.8.1 or later._

### Added

- **Interface scale and fonts**: Settings → Appearance zooms the whole
  interface (90–130%), and Settings → Editor and Terminal and logs choose
  the font family and size of the code editors and of the terminal, exec
  and log views. They are kept in the browser for each user.
- **Notes live updates**: other users' changes to shared notes, and your
  own changes in another tab, appear at once instead of when the window
  regains focus. Personal notes are announced to their owner only.
- **Open an Ingress in the service browser**: "Open in browser" on an
  Ingress picks one of its rules (host and path) and shows the Service
  behind it, sending the rule's host, so virtual-hosted applications work.
- Single sign-on with OpenID Connect: "Sign in with <provider>" on the
  sign-in screen (authorization code flow with PKCE), users created at
  their first sign-in, and global and cluster roles re-computed from group
  mappings at every sign-in. Local accounts keep working; the last local
  admin is the break-glass account and cannot be removed (Users explains
  a refused change with that reason: promote another local user first). Allowed email
  domains admit only addresses the provider marks verified. Sign-ins in
  progress are kept in the browser, sealed by the server, so a flood of
  started sign-ins cannot break other users' sign-ins, and callbacks that
  never reached the provider do not count against the login limit. An
  external username that differs from an existing account's only in case
  (`Admin` next to the local `admin`) is refused, and new local users
  cannot be such a variant either.
- Sign-in with an LDAP directory or Active Directory: the sign-in screen
  offers the directory next to SSO and local accounts; users sign in as
  `user`, `DOMAIN\user` or `user@domain`, over LDAPS or StartTLS with a
  custom CA. Active Directory nested groups count for group mappings, and
  disabled accounts are refused.
- Settings > Authentication for admins: the sign-in methods, group
  mappings (audited) and a "test sign-in" preview of what a user would get
  (looked up in the directory for directory users).
- New settings `KUBEBENCH_PUBLIC_URL`, `KUBEBENCH_AUTH_REQUIRE_GROUP`,
  `KUBEBENCH_AUTH_GROUP_MAPPINGS`, `KUBEBENCH_OIDC_*` and `KUBEBENCH_LDAP_*`,
  with matching Helm chart values (`config.publicUrl`, `identity.*`, the
  client secret and bind password from an existing Secret).

### Changed

- **Server messages in your language**: errors and explanations from the
  server (a refused change on a read-only cluster or for a viewer, a missing
  Prometheus, Argo CD not installed, validation errors, why live updates
  fall back to polling, why the update check failed, why a terminal, log
  stream or live-update stream was closed) are shown in Turkish and German
  too. The API adds a stable `reason` code and `params` to such
  errors; messages of the Kubernetes API itself stay as they are.

### Security

- The database keeps only a SHA-256 digest of each session token, so a
  copy of it or of a backup holds no usable sessions. Existing sessions are
  converted when the new version first starts; nobody is signed out.

## [0.6.0] - 2026-11-18

_The GitHub release (its downloads) was withdrawn on 2026-11-18: its builds
have known vulnerabilities and were not signed. The `v0.6.0` tag remains for
the history. Use 0.8.1 or later._

First public release. It also ships everything listed under 0.5.0, which
was never published on its own.

### Added

- **Notes**: personal and shared Markdown notes on a cluster, on any of its
  objects (a "Notes" button with a count on every detail page) or, for
  personal notes, on every cluster — with tags, search, pins, an editor with
  preview and conflict detection. Shared notes are written by operators and
  admins, also on read-only clusters, and their changes are audited.
- **Service browser**: "Open in browser" on Services and Pods shows the
  workload's web interface in a browser tab to the right of the editor
  (back, forward, reload, path, port, open in a new tab), through
  KubeBench's proxy and the API server, sandboxed and isolated from
  KubeBench. Operators and admins only; read-only clusters allow reading
  (no form posts, no WebSockets). `KUBEBENCH_PROXY_ORIGIN` serves the pages
  on a separate origin on another domain, where apps with sign-ins work too.

### Changed

- Dependencies: Kubernetes client libraries 0.37, Helm 3.22, React 19.3,
  TypeScript 7, Vite 8.3, monaco-editor 0.57, SQLite driver 1.62; images
  build with Go 1.27 and Node 26.
- The repository is now `github.com/Shavell/kubebench` and the container
  image `ghcr.io/shavell/kubebench`; the installer, the update check, the
  chart and the docs use the new names.

## [0.5.0] - 2026-11-15

Not published separately; first released as part of 0.6.0.

Upgrading from 0.4 or the 0.1 chart: read **Changed** first (chart
resource names, the forced password change, the moved Helm routes).

### Added

- Per-cluster roles: users get `viewer` or `operator` on each assigned
  cluster (admins keep full access). Clusters can be flagged read-only,
  which blocks every change and shell for everyone, and tagged with an
  environment (development, staging, production) shown in the status bar;
  on production clusters destructive actions ask for the name.
- Audit log of all changes, shells and admin actions, refused attempts
  included, with filters and automatic pruning
  (`KUBEBENCH_AUDIT_RETENTION_DAYS`).
- Plugin platform: backend plugins with per-cluster availability checks and
  their own storage, a frontend plugin SDK, an Extensions view to enable or
  disable plugins, and runtime-loaded external UI plugins
  (`window.KubeBench`, example in `examples/plugins/hello-cluster`).
- Argo CD plugin: applications by project with sync and health, resource
  tree, sync with prune, dry run, revision and selected resources, refresh
  and hard refresh, rollback, delete with or without cascade, projects and
  ApplicationSets, through the Argo CD CRDs.
- Storage plugin: overview, PVC, PV and StorageClass wizards with
  validation, YAML preview and dry run, binding to an available PV, cloning
  and restoring from snapshots, and PVC expansion.
- Security plugin: posture scan with about 25 checks (Pod Security
  Standards, workload hygiene, RBAC, NetworkPolicies, secrets in
  environment variables, namespaces), a score per category, accepted risks
  shared by every user of the cluster, and Markdown and CSV export.
- Access plugin: RBAC "who can", effective permissions of a subject with
  the binding path, risky roles, a binding graph and SubjectAccessReview
  checks.
- Topology plugin: a namespace graph of Ingresses, Services, Pods, their
  owners, volumes and ConfigMap/Secret references, with a focus on one
  object ("Show topology" on workloads, Services and Ingresses).
- English, Turkish and German user interface with per-plugin translations;
  further languages are added as data.
- Light, dark and system themes.
- Real terminal sessions (WebSocket, xterm.js) with several sessions and
  resizing; streaming logs with follow, tail size, previous container,
  timestamps, filtering, download and multi-Pod selection by label.
- YAML editing with diff review, server-side dry run and apply; resource
  creation from templates and imported files; generic delete with a
  propagation choice; label and annotation editing; Secret values revealed
  on demand (shell permission, audited). Tabs with unsaved changes ask
  before they close.
- Node cordon, drain and taints; Deployment rollout history, rollback and
  pause; restart and scale for StatefulSets, DaemonSets and ReplicaSets;
  force and multi-select bulk delete of Pods; debug containers; CronJob
  trigger and suspend; namespace create and delete, which refuses system
  namespaces and KubeBench's own (`KUBEBENCH_NAMESPACE`) unless forced.
- Helm: install and upgrade with values editing and dry-run diffs, values
  diff between revisions, chart repositories, search, OCI charts, and chart
  upload for offline clusters.
- Live updates pushed from shared informers over Server-Sent Events, with a
  Live / Polling indicator in the status bar and a setting to turn them off.
- Command palette with kubectl-style commands (`get`, `describe`, `logs`,
  `exec`, `ns`, `ctx`, with `-n`/`-A` and Tab completion) and user aliases;
  keyboard shortcuts with a cheat sheet (`?`) and a setting to turn them
  off.
- Events view sorted newest first with a Warning filter and grouping by
  reason; a recent warnings card on the cluster overview; Copy name and Copy
  YAML in row menus; namespace favourites and hidden namespaces in the
  namespace picker.
- Keyboard navigation of tables, and windowed rendering of lists above 300
  rows.
- Cloud providers: KubeBench detects EKS, AKS, GKE, OpenShift, DigitalOcean,
  Linode, OVH, k3s and RKE2 clusters, shows the provider and version, and
  warns when the Kubernetes version leaves the provider's standard support.
  Kubeconfigs from `aws eks`, `gcloud` and `az aks` work without exec
  plugins: KubeBench gets the tokens itself, with per-cluster credentials
  (AWS access key or profile, GCP service-account key, Azure service
  principal) or, when `KUBEBENCH_ALLOW_AMBIENT_CLOUD_IDENTITY` is on (or the
  kubeconfig was added by path), the server's own cloud identity.
- Distribution: multi-arch container image `ghcr.io/shavell/kubebench`,
  Helm chart on `oci://ghcr.io/shavell/charts`, plain manifests
  (`deploy/kubernetes/kubebench.yaml`), `.deb` and `.rpm` packages with a
  hardened systemd unit, release archives for Linux, macOS and Windows, the
  `install.sh` installer (online and offline), offline bundles, a Makefile,
  GitHub Actions workflows (manual for now) and Dependabot.
- `kubebench --version`, `kubebench healthcheck`, `GET /api/version`.
- Update checks: administrators see new GitHub releases in the status bar
  with their notes and the upgrade steps for each install method; the mode
  (`off`, `stable`, `prerelease`) is set in Settings or with
  `KUBEBENCH_UPDATE_MODE`, and air-gapped installs turn it off. After an
  upgrade every user sees What's new once; Help: What's New shows the whole
  changelog.
- Documentation: deployment, configuration, security, architecture,
  plugin development, HTTP API and translation guides, CONTRIBUTING and
  SECURITY.

### Changed

- Live mode never shows mock data: a missing capability is reported as
  unavailable with its reason, and a failing Prometheus query is reported
  instead of being replaced by other data. Mock data is only used in
  development and demo builds (`?demo`).
- Server configuration is read and validated once from the environment
  (`PORT`, `KUBEBENCH_*`); an invalid value stops the start with every
  problem listed. See `docs/configuration.md`.
- The bootstrap `admin` password, a configured one included, must be
  changed at the first sign-in; so must passwords an admin sets for others.
- Helm chart 0.5.0: image `ghcr.io/shavell/kubebench`; a random admin
  password kept across upgrades instead of `admin`; RBAC presets
  (`cluster-admin`, `read-only`, `custom`); restricted Pod Security settings
  with a read-only root filesystem; startup probe; optional NetworkPolicy;
  `config.*`, `extraEnv` and `extraVolumes` values; a values schema. Resource
  names follow the usual Helm convention, so the release `kubebench` now
  creates `kubebench` instead of `kubebench-kubebench`: when upgrading a 0.1
  release, keep its data with
  `--set persistence.existingClaim=<release>-kubebench-data`.
- The container image runs on `distroless/static-debian13` and has a
  `HEALTHCHECK`.
- Helm API routes moved under `/api/plugins/helm`; reading a release's
  values now needs the shell permission (values often hold credentials).
- The YAML editor applies an edit as a merge patch of the changes, so
  fields removed in the editor are removed from the object.
- The Monaco editor is bundled instead of loaded from a CDN, so offline
  installs work; plugin pages load on first use, which halves the initial
  download.

### Removed

- The `/api/helm/*` routes (replaced by `/api/plugins/helm/*`).
- The legacy Node proxy under `server/` and its npm script: it was never
  shipped, and was an unauthenticated cluster proxy.

### Fixed

- A deleted cluster's runtime can no longer be rebuilt by a request that
  raced the delete, editing a cluster stops its background work on the old
  record at once, and removing an unreachable cluster no longer stalls
  requests for the other clusters.
- An unreadable `KUBEBENCH_TLS_CERT`/`KUBEBENCH_TLS_KEY` is a configuration
  error (exit status 2) found before anything starts.
- The release archives, packages, image, offline bundle and chart carry
  the GPL-3.0 license text.
- Events of one object no longer include events of other kinds with the same
  name.
- Deleting a user or cluster removes its sessions and assignments.
- Helm releases with the same name in two namespaces are kept apart;
  rollback and uninstall act on the selected one.
- A `KUBECONFIG` path list (`a:b`) seeds the inventory the way kubectl
  merges it.
- Views no longer show a previous query's data for new inputs, and
  sidebars and charts say why they are empty.

### Security

- Signing in with the default password `admin` now forces a password
  change, also for accounts upgraded from 0.4.
- Login rate limiting, an Origin check on state-changing requests and
  WebSocket upgrades, `Secure` session cookies behind TLS, and
  `KUBEBENCH_ALLOW_PATH_KUBECONFIG` (off in clusters) for adding clusters by
  server-side path.
- Pasted kubeconfigs may no longer run exec plugins or auth providers or
  read files on the server unless `KUBEBENCH_ALLOW_KUBECONFIG_EXEC=true`;
  kubeconfigs added by path still may, unless the path lies in a directory
  KubeBench fills from requests (the Helm cache, plugin data, external
  plugins). The EKS, GKE and AKS sign-ins are handled in process instead;
  pasted ones need per-cluster credentials unless
  `KUBEBENCH_ALLOW_AMBIENT_CLOUD_IDENTITY=true` lends them the server's own
  cloud identity (whose token goes to the API server the kubeconfig
  names). GCP credential files that could read files, call URLs or run
  commands are refused.
- Secret values no longer leak to viewers through kubectl's
  `last-applied-configuration` annotation or through Helm release
  manifests, dry runs and upgrade diffs; Secret dry runs need the same
  permission as the change and are audited.
- The `/api/k8s` passthrough and the cluster clients behind the other
  endpoints no longer follow redirects, which would send the stored
  credential elsewhere, and the passthrough no longer serves the cluster's
  content type from KubeBench's origin. Helm's clients are pinned to the
  API server's host, and OCI chart downloads use HTTPS only, need write
  access and are POST requests (`POST /api/plugins/helm/charts/oci/values`),
  so that the Origin check covers them; GETs of write and exec routes sent
  from another site are refused.
- Terminals, log streams and live-update streams end when the session, the
  cluster assignment or the permission they need goes away, and when the
  server shuts down (terminals are hung up, so their shells do not keep
  running in the container); terminals may only start interactive shells;
  per-user stream limits apply.
- Every change is attributed to the `kubebench` field manager, and every
  Pod of a bulk delete is recorded in the audit log.
- Request bodies must arrive within a minute; the database is created
  readable by its owner only; audit rows have a size limit, requests too
  long to be recorded completely are refused, and long lists (cluster
  assignments, labels, taints) are recorded across several rows.
- The chart's NetworkPolicy can restrict who reaches the pod
  (`networkPolicy.ingressFrom`), as needed behind an Ingress. Rendered
  offline (`helm template`, GitOps) without `networkPolicy.apiServer.cidrs`
  it fails instead of allowing every destination on the API server ports.
- Plugin routes refuse a misspelt `dryRun` (anything but `true` or
  `false`) instead of making the change for real.
- The security report export escapes Markdown and HTML, and CSV cells that
  a spreadsheet would run as formulas.

## [0.4.0] - 2026-08-14

### Added

- Right-click menus on table rows: details, logs, shell, YAML, delete for
  Pods; details, restart, scale and YAML for Deployments; YAML for other
  resources.
- Live Pod logs and shell in the bottom panel, targeted from the row menus.

## [0.3.0] - 2026-08-14

### Added

- The remaining built-in resource types: ResourceQuotas, LimitRanges,
  HorizontalPodAutoscalers, PodDisruptionBudgets, PriorityClasses,
  RuntimeClasses, Leases, mutating and validating webhook configurations,
  IngressClasses, EndpointSlices and ReplicationControllers.

### Changed

- Resource types that a cluster does not serve show an empty list instead of
  an error.

## [0.2.0] - 2026-08-14

### Added

- Generic resource browser driven by a resource catalog: ConfigMaps, Secrets
  (values redacted by the server), Ingresses, StorageClasses, RBAC objects
  and more, with list, detail, events and YAML views, grouped into Cluster,
  Workloads, Config, Network, Storage and Access Control.

## [0.1.0] - 2026-08-13

### Added

- VSCode-style workbench: activity bar, resizable sidebar, tabbed editor,
  bottom panel (problems, logs, terminal), status bar, command palette and
  context menus.
- Plugin modules for workloads, CRDs, Helm, metrics, cluster inventory,
  settings and users, on typed data providers with a deterministic mock
  cluster.
- Rich Pod, Node and Deployment pages: utilization charts, events, logs,
  exec, delete, scale and restart.
- Helm releases with history, values, rollback and uninstall.
- Metrics from metrics-server or an auto-discovered Prometheus: cluster
  overview with allocation (requests, limits, usage) and per-node pages.
- List filters (name, namespace, Pod status).
- Go backend: a single binary with the frontend embedded, client-go and the
  Helm SDK, SQLite storage, users with sessions, per-user cluster assignment
  and active cluster.
- Container image and Helm chart for running KubeBench inside the cluster it
  manages.

[Unreleased]: https://github.com/Shavell/kubebench/compare/v0.15.0...HEAD
[0.15.0]: https://github.com/Shavell/kubebench/compare/v0.14.0...v0.15.0
[0.14.0]: https://github.com/Shavell/kubebench/compare/v0.13.0...v0.14.0
[0.14.0-rc.2]: https://github.com/Shavell/kubebench/compare/v0.13.0...v0.14.0-rc.2
[0.13.0]: https://github.com/Shavell/kubebench/compare/v0.12.0...v0.13.0
[0.12.0]: https://github.com/Shavell/kubebench/compare/v0.11.0...v0.12.0
[0.11.0]: https://github.com/Shavell/kubebench/compare/v0.10.0...v0.11.0
[0.10.0]: https://github.com/Shavell/kubebench/compare/v0.9.0...v0.10.0
[0.9.0]: https://github.com/Shavell/kubebench/compare/v0.8.4...v0.9.0
[0.8.4]: https://github.com/Shavell/kubebench/compare/v0.8.3...v0.8.4
[0.8.3]: https://github.com/Shavell/kubebench/compare/v0.8.2...v0.8.3
[0.8.2]: https://github.com/Shavell/kubebench/compare/v0.8.1...v0.8.2
[0.8.1]: https://github.com/Shavell/kubebench/compare/v0.8.0...v0.8.1
[0.8.0]: https://github.com/Shavell/kubebench/compare/v0.7.0...v0.8.0
[0.7.0]: https://github.com/Shavell/kubebench/compare/v0.6.0...v0.7.0
[0.6.0]: https://github.com/Shavell/kubebench/compare/acc8149...v0.6.0
[0.5.0]: https://github.com/Shavell/kubebench/compare/acc8149...v0.6.0
[0.4.0]: https://github.com/Shavell/kubebench/commit/acc8149
[0.3.0]: https://github.com/Shavell/kubebench/commit/6bec8c1
[0.2.0]: https://github.com/Shavell/kubebench/commit/b382f96
[0.1.0]: https://github.com/Shavell/kubebench/commit/a0129ab
