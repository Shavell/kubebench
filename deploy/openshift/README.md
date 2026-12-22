# KubeBench on OpenShift with plain manifests

`kubebench.yaml` installs KubeBench on OpenShift without Helm. It is
rendered from the Helm chart by `scripts/render-manifests.sh` (`make
manifests`) with [`values.yaml`](values.yaml) and holds the objects of
[the Kubernetes manifests](../kubernetes/README.md), without fixed UIDs:

| Object | Notes |
|---|---|
| Namespace `kubebench` | Pod Security `restricted` (enforce, warn, audit) |
| ServiceAccount `kubebench` | registered as the `in-cluster` cluster on first start |
| ClusterRoleBinding `kubebench` | to the built-in `cluster-admin` ClusterRole |
| PersistentVolumeClaim `kubebench-data` | 1Gi on the default StorageClass, holds the SQLite database |
| Service `kubebench` | ClusterIP, port 80 |
| Deployment `kubebench` | one replica, `Recreate`, pinned to the `restricted-v2` SCC, no fixed UIDs |

There is **no Route**: nothing is reachable from outside the cluster until
you have signed in and created one ([Open the UI](#open-the-ui)).

The pod sets no `runAsUser`, `runAsGroup` or `fsGroup`: the SCC assigns
them from the project's ranges and the image runs with any UID in group 0.
The `openshift.io/required-scc: restricted-v2` annotation keeps the pod on
`restricted-v2` even though the `cluster-admin` binding would allow every
SCC. There is **no password Secret**: on its first start KubeBench creates
the `admin` user with a random password, stores it in
`/data/initial-admin-password` on the volume and asks for a new password at
the first sign-in. Use the Helm chart for your own Secret, the `read-only`
RBAC preset, a Route with your own host or certificate, or a NetworkPolicy
([docs/deployment.md](../../docs/deployment.md#openshift)).

## Install

Applying needs a user who may create the ClusterRoleBinding (a cluster
administrator):

```bash
oc apply -f https://github.com/Shavell/kubebench/releases/download/v0.8.2/kubebench-openshift.yaml
# or from a checkout / the offline bundle:
oc apply -f deploy/openshift/kubebench.yaml
oc -n kubebench rollout status deploy/kubebench
oc -n kubebench get pod -l app.kubernetes.io/name=kubebench \
  -o jsonpath='{.items[*].metadata.annotations.openshift\.io/scc}'   # restricted-v2
oc -n kubebench exec deploy/kubebench -- /kubebench initial-admin-password
```

The image has no shell; `kubebench initial-admin-password` prints the
generated password. Once you have chosen a new one the file is stale.

To use a project created with `oc new-project kubebench` instead, the
Namespace in the file is applied onto it (the labels are added).

## Open the UI

Sign in through a port-forward first and choose the new password:

```bash
oc -n kubebench port-forward svc/kubebench 8080:80   # http://localhost:8080, user admin
```

Then expose it with an edge Route (the Deployment already trusts the
router's forwarded headers):

```bash
oc -n kubebench create route edge kubebench --service=kubebench --insecure-policy=Redirect
echo "https://$(oc -n kubebench get route kubebench -o jsonpath='{.spec.host}')"
```

The host is `kubebench-kubebench.<apps domain>`; add `--hostname
kubebench.example.com` for your own host name, or install with the Helm
chart and `route.enabled=true`.

Releases before 0.11 shipped this Route in `kubebench.yaml`. Applying a
newer file does not delete it, so an existing installation stays reachable.

## Change the image or version

```bash
oc -n kubebench set image deploy/kubebench kubebench=ghcr.io/shavell/kubebench:0.7.1
```

Upgrading is applying the `kubebench-openshift.yaml` of the new release.

## Uninstall

`oc delete -f kubebench.yaml` deletes everything but the Route you created
(`oc -n kubebench delete route kubebench`), **including the
PersistentVolumeClaim with the database**. To keep the data, delete the
other objects only:

```bash
oc -n kubebench delete route,deploy,svc,sa kubebench --ignore-not-found
oc delete clusterrolebinding kubebench
# later, to remove the data too:
oc delete project kubebench
```

## Another namespace

```bash
scripts/render-manifests.sh --variant openshift --namespace tools --output kubebench-tools.yaml
oc apply -f kubebench-tools.yaml
```

## Regenerate

`kubebench.yaml` is generated; change the chart or `values.yaml`, then run
`make manifests` and commit the result. CI fails when the committed file is
stale (`scripts/render-manifests.sh --check`).
