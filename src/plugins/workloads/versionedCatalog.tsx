import type { KubeObject } from '@/data/types'
import { formatNumber } from '@/i18n/format'
import { Badge } from '@/shared/Badge'
import type { BadgeTone } from '@/shared/badgeTone'
import { tw } from './i18n'
import type { CatalogHelpers } from './openshiftCatalog'
import type { ResourceColumn, ResourceDescriptor } from './resourceCatalog'

/**
 * The built-in kinds of newer Kubernetes releases whose API version
 * depends on the release (design §7.17): dynamic resource allocation
 * (resource.k8s.io: DeviceClass, ResourceClaim, ResourceClaimTemplate,
 * ResourceSlice), VolumeAttributesClass and MutatingAdmissionPolicy with
 * its binding. The server reads them at the newest version the cluster
 * serves and answers capability_unavailable where it serves none, which
 * the list shows as Unavailable with the reason. The columns read the
 * fields that v1, v1beta2 and v1beta1 share, or both spellings.
 */

const list = <T,>(value: unknown): T[] => (Array.isArray(value) ? (value as T[]) : [])
const count = (value: unknown): string => formatNumber(list(value).length)
const keyCount = (value: unknown): string =>
  formatNumber(value && typeof value === 'object' ? Object.keys(value).length : 0)

interface DeviceRequest {
  /** v1beta1 */
  deviceClassName?: string
  /** v1 and v1beta2 */
  exactly?: { deviceClassName?: string }
  firstAvailable?: { deviceClassName?: string }[]
}

/** The device classes a claim's requests ask for, in order and without repeats. */
function requestedClasses(requests: unknown): string {
  const names = list<DeviceRequest>(requests).flatMap((r) => [
    r.deviceClassName,
    r.exactly?.deviceClassName,
    ...(r.firstAvailable ?? []).map((s) => s.deviceClassName),
  ])
  return [...new Set(names.filter(Boolean))].join(', ') || '—'
}

/** A ResourceClaim's state as kubectl shows it: pending, allocated, allocated and reserved (in use). */
function claimState(o: KubeObject, h: CatalogHelpers): { key: string; tone: BadgeTone } {
  if (o.metadata && (o.metadata as { deletionTimestamp?: string }).deletionTimestamp) return { key: 'deleted', tone: 'neutral' }
  if (!h.get(o, 'status', 'allocation')) return { key: 'pending', tone: 'warning' }
  return list(h.get(o, 'status', 'reservedFor')).length ? { key: 'reserved', tone: 'success' } : { key: 'allocated', tone: 'info' }
}

/** Where a ResourceSlice's devices are: one node, all nodes, or the nodes a selector picks. */
function sliceNodes(o: KubeObject, h: CatalogHelpers): string {
  const node = h.get(o, 'spec', 'nodeName')
  if (typeof node === 'string' && node) return node
  if (h.get(o, 'spec', 'allNodes')) return tw('versioned.allNodes')
  if (h.get(o, 'spec', 'nodeSelector')) return tw('versioned.nodeSelector')
  return '—'
}

export function versionedResources(h: CatalogHelpers): ResourceDescriptor[] {
  const stateCol: ResourceColumn = {
    key: 'state',
    render: (o) => {
      const s = claimState(o, h)
      return <Badge tone={s.tone}>{tw(`versioned.claimState.${s.key}`)}</Badge>
    },
    sortValue: (o) => claimState(o, h).key,
  }
  return [
    // Config, after the webhook configurations
    {
      key: 'mutatingadmissionpolicies', kind: 'MutatingAdmissionPolicy', icon: 'law', group: 'config', namespaced: false,
      topic: 'mutatingadmissionpolicies.admissionregistration.k8s.io',
      columns: h.withCommon(false, [
        { key: 'mutations', render: (o) => count(h.get(o, 'spec', 'mutations')), sortValue: (o) => list(h.get(o, 'spec', 'mutations')).length },
        { key: 'failurePolicy', render: (o) => h.str(o, 'spec', 'failurePolicy') },
        { key: 'paramKind', render: (o) => h.str(o, 'spec', 'paramKind', 'kind') },
      ]),
      details: [{ key: 'reinvocationPolicy', render: (o) => h.str(o, 'spec', 'reinvocationPolicy') }],
    },
    {
      key: 'mutatingadmissionpolicybindings', kind: 'MutatingAdmissionPolicyBinding', icon: 'references', group: 'config', namespaced: false,
      topic: 'mutatingadmissionpolicybindings.admissionregistration.k8s.io',
      columns: h.withCommon(false, [
        { key: 'policy', render: (o) => h.str(o, 'spec', 'policyName') },
        { key: 'paramRef', render: (o) => h.str(o, 'spec', 'paramRef', 'name') },
      ]),
    },
    // Storage, after the StorageClasses
    {
      key: 'volumeattributesclasses', kind: 'VolumeAttributesClass', icon: 'symbol-property', group: 'storage', namespaced: false,
      topic: 'volumeattributesclasses.storage.k8s.io',
      columns: h.withCommon(false, [
        { key: 'driver', render: (o) => h.str(o, 'driverName') },
        { key: 'parameters', render: (o) => keyCount(h.get(o, 'parameters')) },
      ]),
    },
    // Dynamic resource allocation
    {
      key: 'deviceclasses', kind: 'DeviceClass', icon: 'circuit-board', group: 'dynamicResources', namespaced: false,
      topic: 'deviceclasses.resource.k8s.io',
      columns: h.withCommon(false, [
        { key: 'selectors', render: (o) => count(h.get(o, 'spec', 'selectors')), sortValue: (o) => list(h.get(o, 'spec', 'selectors')).length },
        { key: 'configs', render: (o) => count(h.get(o, 'spec', 'config')) },
      ]),
      details: [{ key: 'extendedResource', render: (o) => h.str(o, 'spec', 'extendedResourceName') }],
    },
    {
      key: 'resourceclaims', kind: 'ResourceClaim', icon: 'link', group: 'dynamicResources', namespaced: true,
      topic: 'resourceclaims.resource.k8s.io',
      columns: h.withCommon(true, [
        stateCol,
        { key: 'deviceClasses', render: (o) => requestedClasses(h.get(o, 'spec', 'devices', 'requests')) },
        { key: 'allocatedDevices', render: (o) => count(h.get(o, 'status', 'allocation', 'devices', 'results')) },
        {
          key: 'reservedFor',
          render: (o) =>
            list<{ resource?: string; name?: string }>(h.get(o, 'status', 'reservedFor'))
              .map((c) => `${c.resource ?? ''}/${c.name ?? ''}`)
              .join(', ') || '—',
        },
      ]),
      details: [
        {
          key: 'devices',
          render: (o) =>
            list<{ driver?: string; pool?: string; device?: string }>(h.get(o, 'status', 'allocation', 'devices', 'results'))
              .map((r) => `${r.driver ?? ''}/${r.pool ?? ''}/${r.device ?? ''}`)
              .join(', ') || '—',
        },
      ],
    },
    {
      key: 'resourceclaimtemplates', kind: 'ResourceClaimTemplate', icon: 'link', group: 'dynamicResources', namespaced: true,
      topic: 'resourceclaimtemplates.resource.k8s.io',
      columns: h.withCommon(true, [
        { key: 'deviceClasses', render: (o) => requestedClasses(h.get(o, 'spec', 'spec', 'devices', 'requests')) },
        { key: 'requests', render: (o) => count(h.get(o, 'spec', 'spec', 'devices', 'requests')) },
      ]),
    },
    {
      key: 'resourceslices', kind: 'ResourceSlice', icon: 'server', group: 'dynamicResources', namespaced: false,
      topic: 'resourceslices.resource.k8s.io',
      columns: h.withCommon(false, [
        { key: 'driver', render: (o) => h.str(o, 'spec', 'driver') },
        { key: 'node', render: (o) => sliceNodes(o, h) },
        { key: 'pool', render: (o) => h.str(o, 'spec', 'pool', 'name') },
        { key: 'devices', render: (o) => count(h.get(o, 'spec', 'devices')), sortValue: (o) => list(h.get(o, 'spec', 'devices')).length },
      ]),
    },
  ]
}
