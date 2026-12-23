// Relative imports with extension: unit-tested with node --test.
import type { AccessCheck, AccessReview, SessionImpersonation } from '../data/types.ts'

/**
 * The pure rules behind src/core/clusterAccess.ts (design §7.20): which
 * identity an answer belongs to, how a check is keyed, what an answer of
 * the server means and how a denial is explained.
 */

export type AccessState = 'allowed' | 'denied' | 'unknown'

/** The identity answers belong to: the cluster and whom it impersonates, or null without impersonation. */
export function scopeOf(cluster: { id: number } | null | undefined, identity: SessionImpersonation | null | undefined): string | null {
  if (!identity || !cluster) return null
  return `${cluster.id}\u0000${identity.user}\u0000${JSON.stringify(identity.groups)}`
}

/** The cache key of `check` within a scope. */
export function keyOf(check: AccessCheck, within: string): string {
  return [within, check.verb, check.group ?? '', check.resource, check.subresource ?? '', check.namespace ?? '', check.name ?? ''].join('\u0000')
}

/** What the server's answer `i` of `review` means: denied only when enforced and refused. */
export function answerState(review: AccessReview, i: number): AccessState {
  const allowed = !review.enforced || review.results[i]?.allowed !== false
  return allowed ? 'allowed' : 'denied'
}

/** The reason (code and parameters) a denial of `check` for `user` is explained with. */
export function denialReason(check: AccessCheck, user: string): { code: string; params: Record<string, string> } {
  const resource = (check.subresource ? `${check.resource}/${check.subresource}` : check.resource) + (check.group ? `.${check.group}` : '')
  return check.namespace
    ? { code: 'kubernetes.forbidden_namespace', params: { verb: check.verb, resource, namespace: check.namespace, user } }
    : { code: 'kubernetes.forbidden_cluster', params: { verb: check.verb, resource, user } }
}

/** Resource and API group of the built-in kinds whose controls are gated by RBAC. */
const BUILTIN_RESOURCES: Record<string, [group: string, resource: string]> = {
  Pod: ['', 'pods'],
  Service: ['', 'services'],
  ConfigMap: ['', 'configmaps'],
  Secret: ['', 'secrets'],
  ServiceAccount: ['', 'serviceaccounts'],
  PersistentVolumeClaim: ['', 'persistentvolumeclaims'],
  PersistentVolume: ['', 'persistentvolumes'],
  Namespace: ['', 'namespaces'],
  Node: ['', 'nodes'],
  Endpoints: ['', 'endpoints'],
  Event: ['', 'events'],
  LimitRange: ['', 'limitranges'],
  ResourceQuota: ['', 'resourcequotas'],
  Deployment: ['apps', 'deployments'],
  StatefulSet: ['apps', 'statefulsets'],
  DaemonSet: ['apps', 'daemonsets'],
  ReplicaSet: ['apps', 'replicasets'],
  Job: ['batch', 'jobs'],
  CronJob: ['batch', 'cronjobs'],
  Ingress: ['networking.k8s.io', 'ingresses'],
  NetworkPolicy: ['networking.k8s.io', 'networkpolicies'],
  HorizontalPodAutoscaler: ['autoscaling', 'horizontalpodautoscalers'],
  PodDisruptionBudget: ['policy', 'poddisruptionbudgets'],
  Role: ['rbac.authorization.k8s.io', 'roles'],
  RoleBinding: ['rbac.authorization.k8s.io', 'rolebindings'],
  ClusterRole: ['rbac.authorization.k8s.io', 'clusterroles'],
  ClusterRoleBinding: ['rbac.authorization.k8s.io', 'clusterrolebindings'],
  StorageClass: ['storage.k8s.io', 'storageclasses'],
}

/**
 * The access check for `verb` on an object of a built-in kind, or null for
 * other kinds (custom resources), whose resource name the UI cannot tell
 * for sure: those controls are not gated and the server's refusal
 * explains itself.
 */
export function objectCheck(
  ref: { kind: string; namespace?: string | null; name?: string },
  verb: string,
  subresource?: string,
): AccessCheck | null {
  const known = BUILTIN_RESOURCES[ref.kind]
  if (!known) return null
  const [group, resource] = known
  return { verb, group, resource, subresource, namespace: ref.namespace ?? '', name: ref.name }
}

type Target = Parameters<typeof objectCheck>[0]
const patch = (ref: Target) => objectCheck(ref, 'patch')
const application = ({ namespace, name }: Target, verb: string): AccessCheck => ({
  verb, group: 'argoproj.io', resource: 'applications', namespace: namespace ?? '', name,
})

/** Kubernetes requests behind the action buttons. Creates have no target name. */
export const actionChecks = {
  restart: patch,
  suspend: patch,
  rollout: patch,
  metadata: patch,
  expand: patch,
  cordon: patch,
  taints: (ref: Target) => objectCheck(ref, 'update'),
  scale: (ref: Target, crd?: { group: string; name: string }): AccessCheck | null =>
    crd
      ? { verb: 'patch', group: crd.group, resource: crd.name.split('.')[0], subresource: 'scale', namespace: ref.namespace ?? '', name: ref.name }
      : objectCheck(ref, 'patch', 'scale'),
  /**
   * A one-step scale (row menu "Scale up", Deployment detail −/+): it sends
   * the count shown, so the server reads the scale subresource before it
   * patches it. The Scale… dialog needs only `scale`.
   */
  quickScale: (ref: Target): AccessCheck[] | null => {
    const read = objectCheck(ref, 'get', 'scale')
    const write = objectCheck(ref, 'patch', 'scale')
    return read && write ? [read, write] : null
  },
  trigger: (ref: Target) => objectCheck({ kind: 'Job', namespace: ref.namespace }, 'create'),
  createNamespace: () => objectCheck({ kind: 'Namespace' }, 'create'),
  delete: (ref: Target) => objectCheck(ref, 'delete'),
  debug: (ref: Target) => objectCheck(ref, 'patch', 'ephemeralcontainers'),
  shell: (ref: Target) => objectCheck(ref, 'create', 'exec'),
  reveal: (ref: Target) => objectCheck(ref, 'get'),
  drain: ({ name }: Target): AccessCheck[] => [
    { verb: 'get', resource: 'nodes', name },
    { verb: 'patch', resource: 'nodes', name },
    { verb: 'list', resource: 'pods' },
    { verb: 'create', resource: 'pods', subresource: 'eviction' },
  ],
  applicationOperation: (ref: Target) => application(ref, 'patch'),
  deleteApplication: (ref: Target) => application(ref, 'delete'),
}
