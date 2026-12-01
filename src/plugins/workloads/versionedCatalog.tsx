import { formatNumber } from '@/i18n/format'
import { Badge } from '@/shared/Badge'
import { tw } from './i18n'
import type { CatalogHelpers } from './openshiftCatalog'
import type { ResourceColumn, ResourceDescriptor } from './resourceCatalog'
import { allocatedDevices, claimConsumers, claimState, list, requestedClasses, sliceNodes } from './versionedColumns'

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

const count = (value: unknown): string => formatNumber(list(value).length)
const keyCount = (value: unknown): string =>
  formatNumber(value && typeof value === 'object' ? Object.keys(value).length : 0)
const sliceNodeLabel = (key: 'allNodes' | 'nodeSelector') => tw(`versioned.${key}`)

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
          render: (o) => claimConsumers(h.get(o, 'status', 'reservedFor')),
        },
      ]),
      details: [
        {
          key: 'devices',
          render: (o) => allocatedDevices(h.get(o, 'status', 'allocation', 'devices', 'results')),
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
        { key: 'node', render: (o) => sliceNodes(o, h, sliceNodeLabel) },
        { key: 'pool', render: (o) => h.str(o, 'spec', 'pool', 'name') },
        { key: 'devices', render: (o) => count(h.get(o, 'spec', 'devices')), sortValue: (o) => list(h.get(o, 'spec', 'devices')).length },
      ]),
    },
  ]
}
