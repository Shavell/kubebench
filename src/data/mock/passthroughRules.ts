/**
 * The backend's refusals of /api/k8s passthrough paths (passthrough.go
 * checkPassthrough), for the mock passthrough: Secrets, the other kinds that
 * can hold credentials, the subresources that do not read, and KubeVirt's
 * aggregated API but for a few plain reads.
 */
import { holdsCredentials } from './credentials.ts'

/** Subresources the backend refuses (passthrough.go blockedSubresources). */
const BLOCKED_SUBRESOURCES = new Set([
  'attach',
  'exec',
  'portforward',
  'proxy',
  'console',
  'vnc',
  'usbredir',
  'vsock',
  'userlist',
  'filesystemlist',
  'expand-spec',
])

/**
 * KubeVirt's aggregated API: the backend serves only its discovery
 * documents and these reads below it (passthrough.go kubeVirtSubresourceReads).
 */
const KUBEVIRT_SUBRESOURCES_GROUP = 'subresources.kubevirt.io'
const KUBEVIRT_SUBRESOURCE_READS = new Set(['version', 'guestfs', 'virtualmachineinstances/guestosinfo'])

export interface PassthroughRefusal {
  reason: 'passthrough.no_secrets' | 'passthrough.credentials' | 'passthrough.subresource'
  params?: Record<string, string>
}

/**
 * The backend's refusal of a path for its resource or subresource, or null:
 * [namespaces/{ns}/]{resource}[/{name}[/{subresource}]] after the group version.
 */
export function passthroughRefusal(path: string): PassthroughRefusal | null {
  const segs = path.split('/').filter(Boolean)
  let group = ''
  let rest: string[] = []
  if (segs[0] === 'api' && segs.length > 2) rest = segs.slice(2)
  else if (segs[0] === 'apis' && segs.length > 3) [group, rest] = [segs[1].toLowerCase(), segs.slice(3)]
  if (rest.length >= 3 && rest[0] === 'namespaces' && rest[2] !== 'status' && rest[2] !== 'finalize') rest = rest.slice(2)
  const [resource = '', , subresource = ''] = rest
  if (resource.toLowerCase() === 'secrets') return { reason: 'passthrough.no_secrets' }
  if (holdsCredentials(group, resource)) return { reason: 'passthrough.credentials', params: { resource } }
  if (BLOCKED_SUBRESOURCES.has(subresource.toLowerCase())) return { reason: 'passthrough.subresource', params: { subresource } }
  if (group === KUBEVIRT_SUBRESOURCES_GROUP && resource) {
    const read = (subresource ? `${resource}/${subresource}` : resource).toLowerCase()
    if (!KUBEVIRT_SUBRESOURCE_READS.has(read)) {
      return { reason: 'passthrough.subresource', params: { subresource: subresource || resource } }
    }
  }
  return null
}
