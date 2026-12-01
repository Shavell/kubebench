import type { ApiError } from '../apiClient'
import { reasonError } from '../reasonError'
import type { ClusterPlatform, KubeObject } from '../types'

/**
 * The catalog kinds whose API version depends on the Kubernetes release
 * (backend kube.catalogVersions, design §7.17), as the mock clusters
 * serve them: by the minor version of the mock cluster's platform, as a
 * real cluster with the default feature gates does (DRA and
 * VolumeAttributesClass from 1.34, MutatingAdmissionPolicy from 1.36). A
 * cluster that serves a kind in none of its versions answers like the
 * server: 503 capability_unavailable, reason resource.not_served.
 * Deterministic: synthetic ages, no clock.
 */

interface Versioned {
  kind: string
  group: string
  versions: string[]
  /** The first Kubernetes minor version (1.x) that serves it by default. */
  since: number
}

const DRA = ['v1', 'v1beta2', 'v1beta1']
const VERSIONED: Record<string, Versioned> = {
  mutatingadmissionpolicies: { kind: 'MutatingAdmissionPolicy', group: 'admissionregistration.k8s.io', versions: ['v1', 'v1beta1', 'v1alpha1'], since: 36 },
  mutatingadmissionpolicybindings: { kind: 'MutatingAdmissionPolicyBinding', group: 'admissionregistration.k8s.io', versions: ['v1', 'v1beta1', 'v1alpha1'], since: 36 },
  volumeattributesclasses: { kind: 'VolumeAttributesClass', group: 'storage.k8s.io', versions: ['v1', 'v1beta1', 'v1alpha1'], since: 34 },
  deviceclasses: { kind: 'DeviceClass', group: 'resource.k8s.io', versions: DRA, since: 34 },
  resourceclaims: { kind: 'ResourceClaim', group: 'resource.k8s.io', versions: DRA, since: 34 },
  resourceclaimtemplates: { kind: 'ResourceClaimTemplate', group: 'resource.k8s.io', versions: DRA, since: 34 },
  resourceslices: { kind: 'ResourceSlice', group: 'resource.k8s.io', versions: DRA, since: 34 },
}

/** The minor version of a platform's "v1.35.5+k3s1", or null when unknown. */
function minorOf(platform: ClusterPlatform | null | undefined): number | null {
  const m = /^v?1\.(\d+)/.exec(platform?.version ?? '')
  return m ? Number(m[1]) : null
}

/**
 * The error a mock cluster answers for a catalog key it does not serve in
 * any version, or null. A cluster of unknown version serves everything.
 */
export function mockNotServed(key: string, platform: ClusterPlatform | null | undefined): ApiError | null {
  const v = VERSIONED[key]
  const minor = minorOf(platform)
  if (!v || minor === null || minor >= v.since) return null
  return reasonError(503, 'capability_unavailable', 'resource.not_served', {
    kind: v.kind,
    group: v.group,
    versions: v.versions.join(', '),
  })
}

function obj(key: string, name: string, namespace: string | undefined, age: string, rest: Record<string, unknown>): KubeObject {
  const v = VERSIONED[key]
  return {
    apiVersion: `${v.group}/${v.versions[0]}`,
    kind: v.kind,
    metadata: { name, ...(namespace ? { namespace } : {}), labels: {} },
    age,
    ...rest,
  }
}

const gpuRequest = (name: string, deviceClassName: string) => ({ name, exactly: { deviceClassName, allocationMode: 'ExactCount', count: 1 } })
const gpuResult = (request: string, node: string, device: string) => ({ request, driver: 'gpu.example.com', pool: node, device })

export const versionedMock: Record<string, KubeObject[]> = {
  mutatingadmissionpolicies: [
    obj('mutatingadmissionpolicies', 'add-team-label', undefined, '12d', {
      spec: {
        failurePolicy: 'Fail',
        reinvocationPolicy: 'IfNeeded',
        matchConstraints: { resourceRules: [{ apiGroups: ['apps'], apiVersions: ['v1'], operations: ['CREATE'], resources: ['deployments'] }] },
        mutations: [{ patchType: 'ApplyConfiguration', applyConfiguration: { expression: 'Object{metadata: Object.metadata{labels: {"team": "shop"}}}' } }],
      },
    }),
    obj('mutatingadmissionpolicies', 'sidecar-defaults', undefined, '5d', {
      spec: {
        failurePolicy: 'Ignore',
        paramKind: { apiVersion: 'v1', kind: 'ConfigMap' },
        mutations: [{ patchType: 'JSONPatch' }, { patchType: 'JSONPatch' }],
      },
    }),
  ],
  mutatingadmissionpolicybindings: [
    obj('mutatingadmissionpolicybindings', 'add-team-label-shop', undefined, '12d', { spec: { policyName: 'add-team-label' } }),
    obj('mutatingadmissionpolicybindings', 'sidecar-defaults', undefined, '5d', {
      spec: { policyName: 'sidecar-defaults', paramRef: { name: 'sidecar-defaults', namespace: 'kube-system', parameterNotFoundAction: 'Deny' } },
    }),
  ],
  volumeattributesclasses: [
    obj('volumeattributesclasses', 'fast-iops', undefined, '20d', { driverName: 'csi.example.com', parameters: { iops: '6000', throughput: '250' } }),
    obj('volumeattributesclasses', 'standard', undefined, '20d', { driverName: 'csi.example.com', parameters: { iops: '3000' } }),
  ],
  deviceclasses: [
    obj('deviceclasses', 'gpu.example.com', undefined, '30d', {
      spec: { selectors: [{ cel: { expression: "device.driver == 'gpu.example.com'" } }] },
    }),
    obj('deviceclasses', 'gpu-large.example.com', undefined, '30d', {
      spec: {
        selectors: [
          { cel: { expression: "device.driver == 'gpu.example.com'" } },
          { cel: { expression: "device.capacity['gpu.example.com'].memory.compareTo(quantity('40Gi')) >= 0" } },
        ],
        config: [{ opaque: { driver: 'gpu.example.com', parameters: { sharing: 'TimeSlicing' } } }],
      },
    }),
  ],
  resourceclaims: [
    obj('resourceclaims', 'shop-recommender-gpu', 'shop', '2d', {
      spec: { devices: { requests: [gpuRequest('gpu', 'gpu.example.com')] } },
      status: {
        allocation: { devices: { results: [gpuResult('gpu', 'kb-worker-1', 'gpu-0')] } },
        reservedFor: [{ resource: 'pods', name: 'shop-recommender-0', uid: 'b0c1d2e3-0000-4000-8000-000000000001' }],
      },
    }),
    obj('resourceclaims', 'shop-batch-gpu', 'shop', '1h', {
      spec: { devices: { requests: [gpuRequest('gpu', 'gpu.example.com')] } },
      status: { allocation: { devices: { results: [gpuResult('gpu', 'kb-worker-2', 'gpu-1')] } } },
    }),
    obj('resourceclaims', 'shop-training-gpus', 'shop', '26m', {
      spec: { devices: { requests: [gpuRequest('large', 'gpu-large.example.com'), gpuRequest('small', 'gpu.example.com')] } },
    }),
  ],
  resourceclaimtemplates: [
    obj('resourceclaimtemplates', 'single-gpu', 'shop', '30d', {
      spec: { spec: { devices: { requests: [gpuRequest('gpu', 'gpu.example.com')] } } },
    }),
  ],
  resourceslices: ['kb-worker-1', 'kb-worker-2'].map((node) =>
    obj('resourceslices', `${node}-gpu.example.com-x7k2p`, undefined, '30d', {
      spec: {
        driver: 'gpu.example.com',
        nodeName: node,
        pool: { name: node, generation: 1, resourceSliceCount: 1 },
        devices: [{ name: 'gpu-0' }, { name: 'gpu-1' }],
      },
    }),
  ),
}
