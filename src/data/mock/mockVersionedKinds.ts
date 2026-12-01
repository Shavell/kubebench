import type { ClusterPlatform, ReasonParams } from '../types.ts'

/**
 * Which catalog kinds of a newer Kubernetes release a mock cluster serves
 * (see mockVersioned.ts): the decision, apart from the error it becomes.
 */

interface Versioned {
  kind: string
  group: string
  versions: string[]
  /** The first Kubernetes minor version (1.x) that serves it by default. */
  since: number
}

const DRA = ['v1', 'v1beta2', 'v1beta1']
export const VERSIONED: Record<string, Versioned> = {
  mutatingadmissionpolicies: { kind: 'MutatingAdmissionPolicy', group: 'admissionregistration.k8s.io', versions: ['v1', 'v1beta1', 'v1alpha1'], since: 36 },
  mutatingadmissionpolicybindings: { kind: 'MutatingAdmissionPolicyBinding', group: 'admissionregistration.k8s.io', versions: ['v1', 'v1beta1', 'v1alpha1'], since: 36 },
  volumeattributesclasses: { kind: 'VolumeAttributesClass', group: 'storage.k8s.io', versions: ['v1', 'v1beta1', 'v1alpha1'], since: 34 },
  deviceclasses: { kind: 'DeviceClass', group: 'resource.k8s.io', versions: DRA, since: 34 },
  resourceclaims: { kind: 'ResourceClaim', group: 'resource.k8s.io', versions: DRA, since: 34 },
  resourceclaimtemplates: { kind: 'ResourceClaimTemplate', group: 'resource.k8s.io', versions: DRA, since: 34 },
  resourceslices: { kind: 'ResourceSlice', group: 'resource.k8s.io', versions: DRA, since: 34 },
}

/** The minor version of a platform's "v1.35.5+k3s1", or null when unknown. */
export function minorOf(platform: ClusterPlatform | null | undefined): number | null {
  const m = /^v?1\.(\d+)/.exec(platform?.version ?? '')
  return m ? Number(m[1]) : null
}

/**
 * The parameters of resource.not_served for a catalog key a mock cluster
 * does not serve in any version, or null. A cluster of unknown version
 * serves everything.
 */
export function notServedParams(key: string, platform: ClusterPlatform | null | undefined): ReasonParams | null {
  const v = VERSIONED[key]
  const minor = minorOf(platform)
  if (!v || minor === null || minor >= v.since) return null
  return {
    kind: v.kind,
    group: v.group,
    versions: v.versions.join(', '),
  }
}
