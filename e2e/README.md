# End-to-end tests

Playwright (Chromium only) against a real KubeBench and a disposable
Kubernetes cluster, signing in as real users whose Kubernetes access comes
from per-user impersonation. Every UI statement is checked with `kubectl`
under the same identity.

The whole run in one command, on two k3d clusters that it creates and
removes again (the default kubeconfig is never read or changed); CI runs
the same script (`.github/workflows/e2e.yml`, on pushes to `main`, nightly
and by hand):

```bash
make e2e-k3d                                  # builds bin/kubebench, then scripts/e2e-k3d.sh
scripts/e2e-k3d.sh --image kubebench:e2e      # a local image instead, as CI does
```

It needs k3d, Docker, kubectl, `npm ci` and the Playwright Chromium
(`npx playwright install chromium`), and pulls missing images once
(`K3S_IMAGE`, `E2E_IMAGE`). The full pre-release run adds the
identity-provider scenarios, which need jq too:

```bash
E2E_IDP=1 make e2e-k3d
```

With `E2E_IDP=1` the script deploys an OIDC provider and an LDAP directory
(images pinned by digest) into the first cluster, forwards loopback ports
to them and starts KubeBench with both configured; CI runs it this way.
Without it, scenario 13 skips with a message saying so.

Against a KubeBench you started yourself:

```bash
KUBECONFIG=<disposable cluster, cluster admin> \
KUBECONFIG2=<a second disposable cluster> \
KUBEBENCH_URL=http://127.0.0.1:9876 \
KUBEBENCH_ADMIN_PASSWORD=<bootstrap admin password> make e2e   # or scripts/e2e.sh
```

KubeBench must be a fresh instance (bootstrap admin, the cluster seeded from
`KUBECONFIG`). `KUBECONFIG2` (a second disposable cluster with another API
server) is required for the two-tab scenario. `E2E_SINGLE_CLUSTER=1` runs
without it: the scenario then skips with a warning, and such a run is not a
full pass; CI never sets it. `E2E_IMAGE` (default `busybox:1.37`) must
already be on the cluster's nodes; run `npm ci` first. `scripts/e2e.sh`
downloads nothing and creates or deletes no cluster. Setup and cleanup refuse contexts that
are not k3d, kind or minikube unless `E2E_ALLOW_ANY_CLUSTER=1`, also when
Playwright or `e2e/lib/cli.ts` runs directly, and change nothing unless
`KUBECONFIG`'s API server is exactly one of KubeBench's clusters.

Scenarios: sign-in, Pod list parity, namespace isolation, Admission bindings
shown as Unknown when unreadable, `?demo`, and (two clusters) a scale from a
stale tab. Opening the row menu already reports the changed cluster, and the
server refuses the scale on both clusters. After switching back, retrying it
must change only the original cluster.

The remaining scenarios run on the first cluster.

- 07 checks empty and selective Application syncs, then removes the selected
  resource while the dialog is open. Plugin discovery can take a minute.
- 08 builds a local chart with `tar` and gzip, checks malformed dry-run flags,
  and compares the preview with the installed ConfigMap. An operator whose
  RBAC may read release Secrets but not create them then installs through
  the API: the dry run works, and the cluster refuses the install (`403`)
  as the operator's impersonated identity; nothing is created.
- 09 expands a pre-bound claim as an operator who can get its StorageClass
  but cannot list classes. Only the requested size changes. No driver runs.
- 10 checks cloud-init redaction in printer columns and YAML, including an
  orphaned ControllerRevision, and verifies that raw reads are refused.
- 11 opens a live watch, observes a ConfigMap change, and changes a local
  user's role group. The original stream must end with the identity-change
  reason. Changes to external group membership require an identity provider
  and are outside this scenario.
- 12 signs in as an operator who may only patch `deployments/scale`. Restart,
  delete and the one-step "Scale up" (which also needs `get` on
  `deployments/scale`) are disabled with the missing permission as the
  reason; the Scale… dialog works and the open list shows the result live.
  Once `get` is granted too, a one-step scale sent with the current count
  works (scenario 06 drives "Scale up" itself). A scale sent with a replica
  count that is no longer current is refused (`409`, reason
  `workload.scale_changed`) and changes nothing.
- 13 (`E2E_IDP=1`) signs in through the OIDC provider's own page and
  through the directory. Each user gets the role that the mapping of their
  provider group grants on the cluster (operator, viewer), never the admin
  role. With the role group on, KubeBench sends the provider group and its
  own role group, and the cluster answers for exactly that identity: it may
  list Pods where RBAC binds the provider group, but not where only
  `kubebench:role:admin` is bound, although both users are in a provider
  group of that name. The just-in-time users and the mappings are removed
  afterwards.

Start without `applications.argoproj.io`, `virtualmachines.kubevirt.io` or
`virtualmachinesnapshotcontents.snapshot.kubevirt.io`. The suite creates
these fixed-name CRDs and fails on collisions. It checks UIDs on deletion,
removes instances before definitions and refuses to delete a definition
that still has instances.

The suite creates run-labelled (`kubebench-e2e/run`) namespaces, RBAC, a
ValidatingAdmissionPolicy and binding, storage fixtures, custom resources,
a chart release, local users, and impersonation settings;
it removes them and restores the cluster's settings afterwards, also after a
failure, and fails if anything is left. The bootstrap admin's password is
changed during the run and restored at the end. Output (git-ignored):
`e2e/results.json` and `e2e/screenshots/`.
