import type { KubeObject } from '../../data/types.ts'
import type { BadgeTone } from '../../shared/badgeTone.ts'

/**
 * The column logic of the versioned catalog kinds (versionedCatalog.tsx):
 * what their columns show, apart from how it is rendered. The fields are
 * those v1, v1beta2 and v1beta1 share, or both spellings.
 */

/** Reads a field of an object (CatalogHelpers.get). */
export interface FieldReader {
  get: (o: KubeObject, ...path: string[]) => unknown
}

/** value as a list; anything else as an empty one. */
export const list = <T>(value: unknown): T[] => (Array.isArray(value) ? (value as T[]) : [])

interface DeviceRequest {
  /** v1beta1 */
  deviceClassName?: string
  /** v1 and v1beta2 */
  exactly?: { deviceClassName?: string }
  firstAvailable?: { deviceClassName?: string }[]
}

/** The device classes a claim's requests ask for, in order and without repeats. */
export function requestedClasses(requests: unknown): string {
  const names = list<DeviceRequest>(requests).flatMap((r) => [
    r.deviceClassName,
    r.exactly?.deviceClassName,
    ...(r.firstAvailable ?? []).map((s) => s.deviceClassName),
  ])
  return [...new Set(names.filter(Boolean))].join(', ') || '—'
}

/** A ResourceClaim's state as kubectl shows it: pending, allocated, allocated and reserved (in use). */
export function claimState(o: KubeObject, h: FieldReader): { key: string; tone: BadgeTone } {
  if (o.metadata && (o.metadata as { deletionTimestamp?: string }).deletionTimestamp) return { key: 'deleted', tone: 'neutral' }
  if (!h.get(o, 'status', 'allocation')) return { key: 'pending', tone: 'warning' }
  return list(h.get(o, 'status', 'reservedFor')).length ? { key: 'reserved', tone: 'success' } : { key: 'allocated', tone: 'info' }
}

/** Where a ResourceSlice's devices are: one node, all nodes, or the nodes a selector picks. */
export function sliceNodes(o: KubeObject, h: FieldReader, label: (key: 'allNodes' | 'nodeSelector') => string): string {
  const node = h.get(o, 'spec', 'nodeName')
  if (typeof node === 'string' && node) return node
  if (h.get(o, 'spec', 'allNodes')) return label('allNodes')
  if (h.get(o, 'spec', 'nodeSelector')) return label('nodeSelector')
  return '—'
}

/** The consumers a ResourceClaim is reserved for, as resource/name. */
export function claimConsumers(reservedFor: unknown): string {
  return (
    list<{ resource?: string; name?: string }>(reservedFor)
      .map((c) => `${c.resource ?? ''}/${c.name ?? ''}`)
      .join(', ') || '—'
  )
}

/** The devices allocated to a ResourceClaim, as driver/pool/device. */
export function allocatedDevices(results: unknown): string {
  return (
    list<{ driver?: string; pool?: string; device?: string }>(results)
      .map((r) => `${r.driver ?? ''}/${r.pool ?? ''}/${r.device ?? ''}`)
      .join(', ') || '—'
  )
}
