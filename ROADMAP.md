# KubeBench roadmap

This page lists what is being built now, what is likely to come next, and
what has already shipped. It is a statement of direction, not a promise:
items move, merge or disappear as we learn more.

## How the roadmap works

- **Themes, not dates.** Work is grouped by theme. Only the version in
  progress has a fixed scope; everything under [Next](#next-candidates)
  is a candidate, in no particular order.
- **GitHub is the place to discuss it.** Proposals, votes and questions go
  to [issues](https://github.com/Shavell/kubebench/issues) and
  [discussions](https://github.com/Shavell/kubebench/discussions) on
  `Shavell/kubebench`. Before you start on something large, open an issue
  so we can agree on the approach ([CONTRIBUTING.md](CONTRIBUTING.md)).
- **Versions follow [Semantic Versioning](https://semver.org/spec/v2.0.0.html).**
  While KubeBench is `0.x`, a minor version may change behaviour; the
  [CHANGELOG](CHANGELOG.md) says what to do when upgrading
  ([docs/releasing.md](docs/releasing.md) describes how a release is cut).
- **The CHANGELOG records what shipped.** This page records intent. When an
  item ships it moves to the CHANGELOG and leaves this page.
- **Sizes** are rough: **S** is a contained change in one layer, **M** a
  feature across the backend and the UI, **L** a new subsystem or a change
  to the security model.

## v0.6 (released 2026-11-18)

Two new plugins, built on the v0.5 plugin platform: notes (a backend
plugin with its own frontend plugin, like Argo CD or Storage) and the
service browser (a frontend plugin on new core proxy routes).

### Notes plugin

- Write notes attached to a cluster or to a single resource
  (kind, namespace and name), and find them again from that resource.
- **Personal** notes are visible only to their author; **shared** notes
  are visible to every user who can open the cluster, the way accepted
  security risks are shared today.
- Notes live in KubeBench's own database, so the managed cluster stays
  untouched: no CRDs, annotations or ConfigMaps are written.

### Service browser

- Open a Service's or Pod's web UI (a dashboard, an admin console, a
  health page) in a browser tab next to the editor, without a
  port-forward or an Ingress: back, forward, reload, path, port and
  scheme, open in a new browser tab.
- Traffic goes through the Kubernetes API server's proxy, using the
  cluster credentials KubeBench already holds, so the browser never needs
  network access to the cluster or its credentials. Operators and admins
  only; on read-only clusters only GET and HEAD requests are forwarded
  (no WebSocket connections).
- The page is shown sandboxed, so the proxied application cannot reach
  KubeBench's session, cookies or UI.
- An optional, separate proxy origin (a host on another domain) serves the pages
  unsandboxed, isolated from KubeBench by the origin, so apps that need
  cookies or storage (for example sign-ins) work too.

## v0.7 (released 2026-11-18)

### External identities

- **OIDC / SSO**: sign in with the organization's identity provider
  (authorization code flow with PKCE; Keycloak, Entra ID, Google, Okta, …).
- **LDAP and Active Directory**: directory sign-in over LDAPS or StartTLS
  with `uid`, `sAMAccountName`, UPN or `DOMAIN\user`, nested AD groups and
  disabled-account checks.
- Users are created at first sign-in; directory and IdP groups map to the
  admin role and per-cluster viewer/operator assignments, re-computed at
  every sign-in and managed in Settings → Authentication. A local
  break-glass admin always remains.

### Polish

- **Open an Ingress in the service browser**, **live shared notes**,
  **interface scale and font settings**, and a lint-clean frontend.

### Security and polish

- **Hashed session tokens**: the database keeps only a SHA-256 digest of
  each session token, so a copy of it does not hold usable sessions;
  sessions of earlier versions are converted in place on upgrade.
- **Localized server-side reasons and errors**: the server's own errors
  and unavailable reasons carry stable reason codes with parameters, which
  the UI shows in every UI language.

## v0.8 (released 2026-11-18)

### OpenShift

- **Least-privilege install**: the chart detects OpenShift, lets the SCC
  assign user and group IDs, pins `restricted-v2` (or `restricted-v3` with
  user namespaces), ships a Route template and an OpenShift NetworkPolicy;
  plain OpenShift manifests in `deploy/openshift/`.
- **OpenShift-aware UI**: Routes, Projects, SCCs, DeploymentConfigs,
  BuildConfigs, Builds and ImageStreams; Routes open in the service
  browser; the security scan skips OpenShift's own namespaces and checks
  SCC grants; OpenShift version support status.
- **Monitoring**: OpenShift's Thanos Querier as a metrics source.

### Honest metrics

- A cluster without a working metrics API shows why metrics are
  unavailable instead of zeros, on every metrics view.

## v0.9 (released 2026-12-09)

### Identity towards the cluster

- **Kubernetes impersonation per user** (opt-in per cluster): requests are
  made as the signed-in KubeBench user and their groups, so the cluster's
  own RBAC and audit log see the real user; KubeBench roles stay the outer
  gate.
- **RBAC-aware actions**: with impersonation on, buttons follow what the
  cluster allows the user (exec, changes, Helm) and say why when it does
  not.

### Networking and policy views

- **Gateway API**: GatewayClasses, Gateways and their routes (HTTP, GRPC
  and, when served, TLS, TCP and UDP) with per-parent status and links to
  backend Services.
- **Admission policies**: ValidatingAdmissionPolicy and
  MutatingAdmissionPolicy with bindings, Kyverno and Gatekeeper policies
  with their reports and violations, next to the webhook lists.

### Smaller items

- Built-in kinds of Kubernetes 1.34 and later: Dynamic Resource Allocation
  (`resource.k8s.io`) and VolumeAttributesClass.
- Node details read only the node's pods.
- Cluster-scoped custom resources with a scale subresource can be scaled.
- An optional Gateway API `HTTPRoute` in the Helm chart.
- KubeBench records how a kubeconfig was added, so credentials of
  clusters added by path can be removed.

## v0.10 (released 2026-12-18)

- **Requests name their cluster**, so a browser tab never changes another
  cluster than the one it shows; clients of the HTTP API name it in a header.
- **Tighter identity and redaction**: streams and sessions end when the
  identity behind them changes, and more kinds and read paths redact
  credentials.
- **Fewer misleading answers** in Argo CD, Helm, storage, the YAML editor,
  admission and Gateway API views.
- **Component tests and an end-to-end suite** that runs on disposable
  clusters.

## v0.11 (released 2026-12-22)

- **Safer sign-in**: per-address limits on failed sign-ins, audited local
  sign-ins and password changes, and a random first admin password instead
  of a well-known one.
- **Tighter permissions**: buttons and menus check the permission each
  action needs, Helm release notes need the same access as values, and
  accepted security risks follow each user's own view.
- **Hardened releases**: security headers, publishing only from the release
  workflow, and a written support and compatibility policy.

## v0.12 (released 2026-12-23)

- **Safer upgrades**: the database is copied before a schema migration, the
  deployment guide describes rolling back, and the installer refuses a
  downgrade without `--force`.
- **Resilient workbench**: a failing plugin shows its error in its own area
  instead of blanking the workbench, and unsaved Helm values and note edits
  are no longer lost.
- **Helm durability**: bounded uploads and downloads, previews from the
  deployed revision after a failed upgrade, and time for running operations
  to finish on shutdown.
- **Clusters by ID** and TLS certificates renewed without a restart.

## v0.13 (released 2026-12-23)

- **Reliable live updates**: an invalid topic or a refused stream no longer
  stops updates, changes are not lost when streams switch, and a transient
  refresh failure keeps the loaded rows.
- **Resilient cluster connections**: bounded discovery, informers and
  capability checks that recover from rejected credentials and transient
  failures without a restart.
- **Correct details**: a Deployment's Pods come from its selector, detail
  pages read their object by name, and late containers' logs are followed.
- **Safer actions**: one-step scales cannot act on a stale count, and
  counts that could not be read show as unknown instead of 0.

## v0.14 (released 2026-12-24)

- **Stable API surface**: one request reader for every route, the v0.4
  request forms removed, and snapshot tests that pin routes, reason codes,
  audit actions and the plugin SDK ahead of 1.0
  ([compatibility](docs/compatibility.md)).
- **Group mappings by cluster ID** (schema v11), with pending mappings and
  faster audit queries.
- **Verified releases**: built only from tags on `main` after CI, Trivy, the
  end-to-end suite with real identity providers and the upgrade test; images
  tagged and the signed chart pushed only after the release is published;
  `install.sh` served from the release and checked against its signature.

## v0.15 (released 2026-12-24)

- **Large clusters**: limited lists are limited at the API server, the
  Events view and the overview read only the newest events, the Helm
  release list decodes only each release's latest revision, and the
  metrics sampler no longer keeps a history per Pod.
- **Lighter server**: idle cluster connections are closed, caches are
  bounded and the soft memory limit follows the container's limit.
- **Readiness** (`/readyz`) backed by the database, and keyboard and
  screen-reader support for the sidebar trees, editor tabs and resize
  handles.

## v0.16 (planned, before 1.0)

- **Harbor plugin**: one Harbor registry per cluster (admin-configured,
  with a project allowlist): browse projects, repositories and artifacts,
  read vulnerability reports, start scans through Harbor's scanner (Trivy
  by default), and open a workload's images in Harbor.
- **Trivy Operator reports** in the Security plugin: image
  vulnerabilities, configuration audits, compliance and exposed-secret
  counts, read with the user's own access.

## Next (candidates)

Collected from the [design contract](docs/design.md), the
[v0.5 hand-off](docs/dev/v0.5-handoff.md#95-known-limitations-after-the-w4-review)
and the limitations documented in [docs/security.md](docs/security.md).

### Operations

| Item | Value | Size |
|---|---|---|
| Port-forward for non-HTTP ports | The v0.6 service browser covers HTTP; databases and other TCP ports still need a local `kubectl port-forward` | M |
| Exact service browser address with self-navigating nested frames | The address bar follows the page's first document load; a widget frame that navigates on its own between two page loads is taken for the page at the next load ([design §7.14](docs/design.md#714-service-browser-core--service-browser-plugin--v06)). Knowing the page's frame for sure needs a report from inside the page itself | M |
| Cluster compare | A/B diff of two clusters or namespaces on neat YAML, to find drift between environments | L |
| Manifest Composer | Form wizards for common resources beyond storage, with templates | L |
| Several active clusters per user | Side-by-side views instead of switching the one active cluster | L |
| Node shell | Open a shell on a node (a privileged debug pod), admin only and audited like exec | M |
| Base path | Serve KubeBench under a path prefix (for example `/kubebench`) instead of a host of its own | M |
| Actions follow the credential's RBAC without impersonation | Disable buttons the stored credential may not use, not only by KubeBench role | M |

### GitOps

| Item | Value | Size |
|---|---|---|
| Multi-cluster apply | Apply the same manifests (from the Composer or a YAML import) to several clusters in one step, to keep environments in line | M |

### Security

| Item | Value | Size |
|---|---|---|
| Background directory sync | Disable or demote external users between sign-ins when the IdP or directory changes (today roles update at the next sign-in) | M |
| NSA/CISA mapping and PDF export | Map the posture checks to the NSA/CISA guide and export a printable report | M |
| Narrower ambient cloud identity | Limit `KUBEBENCH_ALLOW_AMBIENT_CLOUD_IDENTITY` instead of all or nothing | M |
| Real-cloud validation of EKS, AKS and GKE sign-in | The in-process token providers are tested against fakes only; confirm them on real clusters | M |
| AI assistant (opt-in, bring your own model) | Ask about the cluster through a server-side assistant with read-only tools by default and every action audited; off unless an admin configures a model | L |

### Platform and plugins

| Item | Value | Size |
|---|---|---|
| Context-aware discovery | Bound discovery calls so that closing a runtime of an unreachable cluster ends promptly | M |
| Update checks for private repositories | Accept a token for the GitHub release check, for forks and private mirrors | S |
| KubeVirt plugin | Manage virtual machines next to containers on clusters running KubeVirt (detected like Argo CD): VirtualMachines and their instances, start, stop, restart, pause and live migration, serial and VNC consoles in a tab, and DataVolumes and disk imports with CDI. Operators and admins only for power and console actions, audited like exec | L |

### UX and i18n

| Item | Value | Size |
|---|---|---|
| More UI languages | English, Turkish and German ship today; a language is data only ([docs/i18n.md](docs/i18n.md)) | S each |
| Smaller main bundle | Split the main chunk (over 800 kB minified) further, for a faster first load | M |

### Distribution

| Item | Value | Size |
|---|---|---|
| APT and YUM repositories | Upgrade VM installs with the system package manager | M |

## Done

### v0.5

v0.5 turned KubeBench from a viewer into a multi-user workbench:
per-cluster roles, read-only clusters and an audit log; YAML editing with
diff and dry run, real terminals and streaming logs, node, rollout and
workload operations; Helm install and upgrade, and the Argo CD, Storage,
Security, Access and Topology plugins on a new plugin platform with
runtime-loaded external UI plugins; live updates over Server-Sent Events;
a kubectl-style command palette and keyboard navigation; English, Turkish
and German; EKS, AKS and GKE sign-in without the clouds' CLIs; update
checks with What's new; and packages for every install method (image,
chart, manifests, `.deb`/`.rpm`, installer, offline bundle).

The full list, including upgrade notes and security fixes, is in the
[CHANGELOG](CHANGELOG.md).
