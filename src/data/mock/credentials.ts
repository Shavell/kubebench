/**
 * The kinds other than Secret that hold credentials in their own fields,
 * as the Go backend's kube/credentials.go knows them: reads show these
 * fields redacted, and no write may store a redaction placeholder there.
 */
import { isObject, isRedacted, LAST_APPLIED, type Manifest } from './manifest.ts'

/** KubeVirt's inline cloud-init data fields of every volume of the volumes list at path. */
const cloudInitFields = (...path: string[]): string[][] =>
  ['userData', 'userDataBase64', 'networkData', 'networkDataBase64'].flatMap((leaf) =>
    ['cloudInitNoCloud', 'cloudInitConfigDrive'].map((member) => [...path, '*', member, leaf]),
  )

/** Paths of the credential fields; '*' stands for every list item. */
const CREDENTIAL_FIELDS: Record<string, string[][]> = {
  'route.openshift.io/Route': [['spec', 'tls', 'key']],
  'build.openshift.io/BuildConfig': ['github', 'generic', 'gitlab', 'bitbucket'].map((m) => ['spec', 'triggers', '*', m, 'secret']),
  'build.openshift.io/Build': ['githubWebHook', 'genericWebHook', 'gitlabWebHook', 'bitbucketWebHook'].map((m) => [
    'spec',
    'triggeredBy',
    '*',
    m,
    'secret',
  ]),
  'kubevirt.io/VirtualMachine': cloudInitFields('spec', 'template', 'spec', 'volumes'),
  'kubevirt.io/VirtualMachineInstance': cloudInitFields('spec', 'volumes'),
  'kubevirt.io/VirtualMachineInstanceReplicaSet': cloudInitFields('spec', 'template', 'spec', 'volumes'),
  'pool.kubevirt.io/VirtualMachinePool': cloudInitFields('spec', 'virtualMachineTemplate', 'spec', 'template', 'spec', 'volumes'),
  'snapshot.kubevirt.io/VirtualMachineSnapshotContent': cloudInitFields(
    'spec',
    'source',
    'virtualMachine',
    'spec',
    'template',
    'spec',
    'volumes',
  ),
  // A patch can replace data with a marker without including any owner or type information.
  'apps/ControllerRevision': [['data']],
}

/**
 * The resources (group/resource) whose objects can hold credentials besides
 * Secrets: the /api/k8s passthrough refuses them (passthrough.credentials).
 */
const CREDENTIAL_RESOURCES = new Set([
  'route.openshift.io/routes',
  'build.openshift.io/buildconfigs',
  'build.openshift.io/builds',
  'kubevirt.io/virtualmachines',
  'kubevirt.io/virtualmachineinstances',
  'kubevirt.io/virtualmachineinstancereplicasets',
  'pool.kubevirt.io/virtualmachinepools',
  'snapshot.kubevirt.io/virtualmachinesnapshotcontents',
  'apps/controllerrevisions',
])

/** Whether objects of resource in group ('' for the core group) can hold credentials other than a Secret's. */
export function holdsCredentials(group: string, resource: string): boolean {
  return CREDENTIAL_RESOURCES.has(`${group.toLowerCase()}/${resource.toLowerCase()}`)
}

const groupOf = (apiVersion: string) => (apiVersion.includes('/') ? apiVersion.slice(0, apiVersion.indexOf('/')) : '')

/** The credential fields of a kind, or undefined for a kind without any. */
export function credentialFields(apiVersion: unknown, kind: unknown): string[][] | undefined {
  if (typeof apiVersion !== 'string' || typeof kind !== 'string') return undefined
  return CREDENTIAL_FIELDS[`${groupOf(apiVersion)}/${kind}`]
}

function kubeVirtObject(value: unknown): boolean {
  if (!isObject(value) || typeof value.apiVersion !== 'string') return false
  const group = groupOf(value.apiVersion).toLowerCase()
  return group === 'kubevirt.io' || group.endsWith('.kubevirt.io')
}

const inlineFields = cloudInitFields('volumes')

// Revisions can contain a full object or just a patch with deeply nested templates.
function revisionField(node: unknown, name: string, matches: (value: unknown) => boolean): string | null {
  if (isObject(node) && Array.isArray(node.volumes)) {
    for (const path of inlineFields) {
      const found = fieldAt(node, path, name, matches)
      if (found) return found
    }
  }
  if (Array.isArray(node) || isObject(node)) {
    for (const [key, child] of Object.entries(node)) {
      const found = revisionField(child, Array.isArray(node) ? `${name}[${key}]` : `${name}.${key}`, matches)
      if (found) return found
    }
  }
  return null
}

/** Redact the YAML copy even after deletion of the owner. */
export function redactRevision(obj: Manifest): void {
  if (obj.kind !== 'ControllerRevision' || typeof obj.apiVersion !== 'string' || groupOf(obj.apiVersion) !== 'apps') return
  const metadata = isObject(obj.metadata) ? obj.metadata : {}
  const refs = metadata.ownerReferences
  if (!(Array.isArray(refs) && refs.some(kubeVirtObject)) && !kubeVirtObject(obj.data) && !revisionField(obj.data, 'data', () => true)) return
  if (obj.data != null) obj.data = '<redacted>'
  if (isObject(metadata.annotations) && LAST_APPLIED in metadata.annotations) metadata.annotations[LAST_APPLIED] = '<redacted>'
}

const marker = (value: unknown) => typeof value === 'string' && isRedacted(value)

/** The first credential field of obj holding a placeholder ("spec.triggers[1].github.secret"), or null. */
export function credentialPlaceholder(fields: string[][], obj: unknown): string | null {
  for (const path of fields) {
    const found = fieldAt(obj, path, '')
    if (found) return found
  }
  if (fields === CREDENTIAL_FIELDS['apps/ControllerRevision'] && isObject(obj)) {
    const found = revisionField(obj.data, 'data', marker)
    if (found) return found
  }
  return embeddedPlaceholder(obj, '')
}

function embeddedPlaceholder(node: unknown, name: string): string | null {
  if (Array.isArray(node)) {
    for (const [i, child] of node.entries()) {
      const found = embeddedPlaceholder(child, `${name}[${i}]`)
      if (found) return found
    }
  } else if (isObject(node)) {
    if (name) {
      const found = fieldAt(node, ['metadata', 'annotations', LAST_APPLIED], name)
      if (found) return found
    }
    for (const [key, child] of Object.entries(node)) {
      const found = embeddedPlaceholder(child, name ? `${name}.${key}` : key)
      if (found) return found
    }
  }
  return null
}

function fieldAt(node: unknown, path: string[], name: string, matches = marker): string | null {
  const [head, ...rest] = path
  if (head === '*') {
    if (!Array.isArray(node)) return null
    for (const [i, item] of node.entries()) {
      const found = fieldAt(item, rest, `${name}[${i}]`, matches)
      if (found) return found
    }
    return null
  }
  if (!isObject(node) || !(head in node)) return null
  const child = name ? `${name}.${head}` : head
  if (rest.length === 0) return matches(node[head]) ? child : null
  return fieldAt(node[head], rest, child, matches)
}
