import { useEffect, useSyncExternalStore } from 'react'
import { useTranslation } from 'react-i18next'
import { useProviders } from '@/data/DataContext'
import { dataMode, useDataMode } from '@/data/mode'
import type { DataProviders } from '@/data/providers'
import type { AccessCheck } from '@/data/types'
import { reasonText } from './reasons'
import { usePermission, type Permission, type PermissionState } from './permissions'

/**
 * RBAC-aware permissions (docs/design-v0.5.md §7.20). On a cluster that
 * impersonates its users, the cluster's RBAC is a second gate after
 * KubeBench's role: a button whose request the cluster would refuse is
 * disabled with the reason. Answers come from POST /api/access/review
 * (`cluster.reviewAccess`), asked in batches and kept for a minute per
 * cluster and identity. Without impersonation nothing is asked: the
 * cluster then sees KubeBench's own credential (§7.16).
 */

/** How long an answer is reused. */
const ACCESS_TTL_MS = 60_000
/** Checks per request (the server's limit). */
const BATCH_SIZE = 64
/** Answers kept at most; beyond it the oldest go. */
const MAX_ENTRIES = 2048

export type AccessState = 'allowed' | 'denied' | 'unknown'

interface Entry {
  state: AccessState
  at: number
}

const entries = new Map<string, Entry>()
let pending = new Map<string, AccessCheck>()
let flushing = false
let version = 0
const listeners = new Set<() => void>()

function notify(): void {
  version++
  listeners.forEach((listener) => listener())
}

function subscribe(listener: () => void): () => void {
  listeners.add(listener)
  return () => listeners.delete(listener)
}

/** The identity answers belong to: the cluster and whom it impersonates. */
function scope(): string | null {
  const identity = dataMode.impersonation
  if (!identity || !dataMode.cluster) return null
  return `${dataMode.cluster.id}\u0000${identity.user}\u0000${identity.groups.join(',')}`
}

function keyOf(check: AccessCheck, within: string): string {
  return [within, check.verb, check.group ?? '', check.resource, check.subresource ?? '', check.namespace ?? '', check.name ?? ''].join('\u0000')
}

function remember(key: string, state: AccessState): void {
  if (entries.size >= MAX_ENTRIES) {
    const oldest = entries.keys().next().value
    if (oldest !== undefined) entries.delete(oldest)
  }
  entries.delete(key)
  entries.set(key, { state, at: Date.now() })
}

function flush(providers: DataProviders): void {
  if (flushing || pending.size === 0) return
  flushing = true
  const batch = [...pending].slice(0, BATCH_SIZE)
  for (const [key] of batch) pending.delete(key)
  providers.cluster
    .reviewAccess(batch.map(([, check]) => check))
    .then((review) => {
      batch.forEach(([key], i) => {
        const allowed = !review.enforced || review.results[i]?.allowed !== false
        remember(key, allowed ? 'allowed' : 'denied')
      })
    })
    .catch(() => {
      // Unknown: the control stays enabled and the server decides.
      batch.forEach(([key]) => remember(key, 'unknown'))
    })
    .finally(() => {
      flushing = false
      notify()
      flush(providers)
    })
}

function request(check: AccessCheck, key: string, providers: DataProviders): void {
  const entry = entries.get(key)
  if (entry && Date.now() - entry.at < ACCESS_TTL_MS) return
  if (pending.has(key)) return
  pending.set(key, check)
  queueMicrotask(() => flush(providers))
}

/** Forgets every answer, e.g. after the cluster's RBAC was changed from KubeBench. */
export function forgetClusterAccess(): void {
  entries.clear()
  pending = new Map()
  notify()
}

/**
 * Whether the impersonated user may do what `check` describes on the
 * active cluster: `allowed` without impersonation or without a check,
 * `unknown` while asking (and when the question failed).
 */
export function useClusterAccess(check: AccessCheck | null): AccessState {
  const mode = useDataMode()
  const providers = useProviders()
  useSyncExternalStore(subscribe, () => version)
  const within = mode.impersonation ? scope() : null
  const key = check && within ? keyOf(check, within) : null
  useEffect(() => {
    if (check && key) request(check, key, providers)
    // `key` covers every field of the check.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [key, providers])
  if (!key) return 'allowed'
  const entry = entries.get(key)
  return entry ? entry.state : 'unknown'
}

/** The text of a denial: the cluster's "no permission" reason for the impersonated user. */
function denialText(check: AccessCheck): string {
  const resource = (check.subresource ? `${check.resource}/${check.subresource}` : check.resource) + (check.group ? `.${check.group}` : '')
  const user = dataMode.impersonation?.user ?? ''
  return check.namespace
    ? reasonText('kubernetes.forbidden_namespace', { verb: check.verb, resource, namespace: check.namespace, user }, '')
    : reasonText('kubernetes.forbidden_cluster', { verb: check.verb, resource, user }, '')
}

/**
 * `usePermission(permission)` with the cluster's RBAC as a second gate
 * when the cluster impersonates: KubeBench's role decides first; then a
 * `check` the cluster would refuse disables the control with the
 * cluster's reason (code `kubernetes`, which `<Unavailable>` explains as
 * "no permission"). While the answer is pending the control stays enabled.
 */
export function useAccessPermission(permission: Permission, check: AccessCheck | null): PermissionState {
  useTranslation()
  const byRole = usePermission(permission)
  const access = useClusterAccess(byRole.allowed ? check : null)
  if (!byRole.allowed || access !== 'denied' || !check) return byRole
  return { allowed: false, reason: denialText(check), code: 'kubernetes' }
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
