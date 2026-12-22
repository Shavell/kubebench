import { useContext, useEffect, useSyncExternalStore } from 'react'
import { useTranslation } from 'react-i18next'
import { QueryActivityContext, useProviders } from '@/data/DataContext'
import { dataMode, useDataMode } from '@/data/mode'
import type { DataProviders } from '@/data/providers'
import type { AccessCheck } from '@/data/types'
import { reasonText } from './reasons'
import { usePermission, type Permission, type PermissionState } from './permissions'
import { answerState, denialReason, keyOf, scopeOf, type AccessState } from './clusterAccessRules'

export { actionChecks, objectCheck, type AccessState } from './clusterAccessRules'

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

interface Entry {
  state: AccessState
  at: number
}

interface Observation {
  check: AccessCheck
  users: number
  providers: DataProviders
  entry?: Entry
}

const entries = new Map<string, Entry>()
const active = new Map<string, Observation>()
let timer: ReturnType<typeof setTimeout> | undefined
let generation = 0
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
  return scopeOf(dataMode.cluster, dataMode.impersonation)
}

function remember(key: string, state: AccessState): void {
  const entry = { state, at: Date.now() }
  // Visible controls keep their answer even if it falls out of the cache.
  const item = active.get(key)
  if (item) item.entry = entry
  entries.delete(key)
  if (entries.size >= MAX_ENTRIES) {
    const oldest = entries.keys().next().value
    if (oldest !== undefined) entries.delete(oldest)
  }
  entries.set(key, entry)
}

// One wake-up for all visible controls. Recompute the next expiry after
// each batch so a slow review cannot overlap another for the same key.
function flush(): void {
  clearTimeout(timer)
  if (flushing || document.visibilityState === 'hidden') return
  const now = Date.now()
  let delay = Infinity
  const batch: { key: string; check: AccessCheck; providers: DataProviders }[] = []
  for (const [key, { check, providers, entry }] of active) {
    const remaining = entry ? entry.at + ACCESS_TTL_MS - now : 0
    if (remaining > 0) delay = Math.min(delay, remaining)
    else batch.push({ key, check, providers })
    if (batch.length === BATCH_SIZE) break
  }
  if (!batch.length) {
    if (delay !== Infinity) timer = setTimeout(flush, delay)
    return
  }
  flushing = true
  const started = generation
  batch[0].providers.cluster.reviewAccess(batch.map(({ check }) => check))
    .then((review) => {
      if (started !== generation) return
      batch.forEach(({ key }, i) => remember(key, answerState(review, i)))
    })
    .catch(() => {
      // Keep a refusal through an outage. Retry the batch at the next expiry.
      if (started !== generation) return
      batch.forEach(({ key }) => {
        const last = active.get(key)?.entry ?? entries.get(key)
        remember(key, last?.state === 'denied' ? 'denied' : 'unknown')
      })
    })
    .finally(() => {
      flushing = false
      notify()
      flush()
    })
}

let scheduled = false
function scheduleFlush() {
  if (scheduled) return
  scheduled = true
  queueMicrotask(() => {
    scheduled = false
    flush()
  })
}

function observe(check: AccessCheck, key: string, providers: DataProviders) {
  if (!active.size) document.addEventListener('visibilitychange', flush)
  const item = active.get(key) ?? { check, providers, users: 0, entry: entries.get(key) }
  item.users++
  active.set(key, item)
  if (item.users === 1) scheduleFlush()
  return () => {
    if (--item.users === 0) active.delete(key)
    if (!active.size) {
      document.removeEventListener('visibilitychange', flush)
      clearTimeout(timer)
    }
  }
}

/** Forgets every answer, e.g. after the cluster's RBAC was changed from KubeBench. */
export function forgetClusterAccess(): void {
  entries.clear()
  for (const item of active.values()) item.entry = undefined
  generation++
  scheduleFlush()
  notify()
}

/**
 * Whether the impersonated user may do what `check` describes on the
 * active cluster: `allowed` without impersonation or without a check,
 * `unknown` while asking (and when the question failed).
 */
export function useClusterAccess(check: AccessCheck | null): AccessState {
  return useReviews(check).state
}

export type AccessChecks = AccessCheck | AccessCheck[] | null

/** All checks must pass. Keep the first refusal for the tooltip. */
function useReviews(input: AccessChecks): { state: AccessState; denied?: AccessCheck } {
  const mode = useDataMode()
  const providers = useProviders()
  const visible = useContext(QueryActivityContext)
  useSyncExternalStore(subscribe, () => version)
  const within = mode.impersonation ? scope() : null
  const checks = !input || !within ? [] : Array.isArray(input) ? input : [input]
  const keys = checks.map((check) => keyOf(check, within ?? ''))
  const signature = JSON.stringify(keys)
  useEffect(() => {
    if (!visible || !keys.length) return
    const stop = keys.map((key, i) => observe(checks[i], key, providers))
    return () => stop.forEach((unsubscribe) => unsubscribe())
    // The signature covers every field, including the cluster and identity.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [signature, providers, visible])
  let state: AccessState = 'allowed'
  for (const [i, key] of keys.entries()) {
    const answer = (active.get(key)?.entry ?? entries.get(key))?.state
    if (answer === 'denied') return { state: answer, denied: checks[i] }
    if (answer !== 'allowed') state = 'unknown'
  }
  return { state }
}

/** The text of a denial: the cluster's "no permission" reason for the impersonated user. */
function denialText(check: AccessCheck): string {
  const denial = denialReason(check, dataMode.impersonation?.user ?? '')
  return reasonText(denial.code, denial.params, '')
}

/**
 * `usePermission(permission)` with the cluster's RBAC as a second gate
 * when the cluster impersonates: KubeBench's role decides first; then a
 * `check` the cluster would refuse disables the control with the
 * cluster's reason (code `kubernetes`, which `<Unavailable>` explains as
 * "no permission"). While the answer is pending the control stays enabled.
 */
export function useAccessPermission(permission: Permission, check: AccessChecks): PermissionState {
  useTranslation()
  const byRole = usePermission(permission)
  const { denied } = useReviews(byRole.allowed ? check : null)
  if (!denied) return byRole
  return { allowed: false, reason: denialText(denied), code: 'kubernetes' }
}
