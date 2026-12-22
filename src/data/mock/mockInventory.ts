import { ApiError } from '../apiClient'
import { reasonError } from '../reasonError'
import { DEFAULT_IMPERSONATION, impersonationPrefixProblem, MAX_ALLOWED_NAMESPACES, normalizeAllowedNamespaces } from '../rules'
import type { InventoryProvider } from '../providers'
import type { CloudCredentialProvider, ClusterEnvironment, ClusterEntry, ClusterImpersonation, ClusterOrigin } from '../types'
import { delay, delayReject } from './delay'
import { deleteMappingsOf, mappingClashes, moveMappings } from './mockGroupMappings'
import { mockPlatform } from './mockPlatforms'

/**
 * Mock cluster inventory, persisted to localStorage so add/remove/activate
 * survive the reload that follows a cluster switch. Activating a cluster
 * only changes which entry is marked active (and thereby the status bar
 * environment); the mock dataset itself is shared by all entries.
 */
const INVENTORY_KEY = 'kubebench.mock.clusters'

interface StoredCluster {
  id: number
  name: string
  kubeconfigPath?: string
  address?: string
  /** How it was added (absent in entries saved by older versions). */
  origin?: ClusterOrigin
  active: boolean
  environment: ClusterEnvironment
  readOnly: boolean
  /** The cloud whose identity signs in (design §7.12) and the stored per-cluster credentials. */
  cloudAuth?: CloudCredentialProvider
  cloudCredentials?: CloudCredentialProvider
  /** Namespaces offered when the credential cannot list them (design §7.16). */
  allowedNamespaces?: string[]
  /** Kubernetes impersonation per user (design §7.20). */
  impersonation?: ClusterImpersonation
}

const DEFAULT_CLUSTERS: StoredCluster[] = [
  {
    id: 1,
    name: 'kind-dev-cluster',
    kubeconfigPath: '~/.kube/config (mock)',
    origin: 'environment',
    active: true,
    environment: 'development',
    readOnly: false,
  },
  {
    id: 2,
    name: 'staging',
    kubeconfigPath: '(stored kubeconfig)',
    origin: 'pasted',
    active: false,
    environment: 'staging',
    readOnly: false,
    cloudAuth: 'azure',
  },
  {
    id: 3,
    name: 'prod-eu-west-1',
    kubeconfigPath: '(stored kubeconfig)',
    origin: 'pasted',
    active: false,
    environment: 'production',
    readOnly: true,
    cloudAuth: 'aws',
    cloudCredentials: 'aws',
  },
  {
    // OpenShift (design §7.15): Routes, Projects, SCCs, builds and image streams.
    id: 4,
    name: 'ocp-lab',
    kubeconfigPath: '(stored kubeconfig)',
    origin: 'pasted',
    active: false,
    environment: 'staging',
    readOnly: false,
  },
]

function normalizeImpersonation(settings: Partial<ClusterImpersonation>): ClusterImpersonation {
  const merged = { ...DEFAULT_IMPERSONATION, ...settings }
  const empty =
    !merged.enabled &&
    !merged.userPrefix &&
    !merged.externalUserPrefix &&
    !merged.groupPrefix &&
    !merged.roleGroup &&
    !merged.sourceExtra
  return empty ? { ...DEFAULT_IMPERSONATION } : merged
}

function impersonationPrefixError(settings: Partial<ClusterImpersonation>): ApiError | null {
  for (const field of ['userPrefix', 'externalUserPrefix', 'groupPrefix'] as const) {
    const value = settings[field]
    if (value !== undefined && impersonationPrefixProblem(value, field === 'groupPrefix')) {
      return reasonError(400, 'bad_request', 'impersonation.invalid_prefix', {
        field,
        value,
        detail: 'it is longer than 64 bytes, contains white space or starts with system: (or, for groups, kubebench:role:)',
      })
    }
  }
  return null
}

function isStoredCluster(value: unknown): value is StoredCluster {
  const c = value as StoredCluster
  return typeof c?.id === 'number' && typeof c.name === 'string' && typeof c.active === 'boolean'
}

function load(): StoredCluster[] {
  try {
    const parsed: unknown = JSON.parse(localStorage.getItem(INVENTORY_KEY) ?? 'null')
    // Entries written by older versions lack ids/flags: start over from the defaults.
    if (Array.isArray(parsed) && parsed.every(isStoredCluster)) return parsed
  } catch {
    /* unreadable storage → defaults */
  }
  return DEFAULT_CLUSTERS.map((c) => ({ ...c }))
}

function save(clusters: StoredCluster[]): void {
  try {
    localStorage.setItem(INVENTORY_KEY, JSON.stringify(clusters))
  } catch {
    /* storage unavailable (private mode): changes last for this page only */
  }
}

function toEntry(c: StoredCluster): ClusterEntry {
  return {
    id: c.id,
    name: c.name,
    source: c.address && !c.kubeconfigPath ? 'address' : 'kubeconfig',
    kubeconfigPath: c.kubeconfigPath,
    address: c.address,
    active: c.active,
    context: c.name,
    server: c.address ?? `https://${c.name}.mock:6443`,
    environment: c.environment,
    readOnly: c.readOnly,
    role: 'admin',
    platform: mockPlatform(c.id),
    cloudAuth: c.cloudAuth,
    cloudCredentials: c.cloudCredentials,
    origin: c.origin ?? (c.address && !c.kubeconfigPath ? 'address' : 'unknown'),
    allowedNamespaces: c.allowedNamespaces ?? [],
    impersonation: { ...DEFAULT_IMPERSONATION, ...c.impersonation },
  }
}

/** The active mock cluster, used at boot for the session facts. */
export function activeMockCluster(): ClusterEntry {
  const clusters = load()
  return toEntry(clusters.find((c) => c.active) ?? clusters[0] ?? DEFAULT_CLUSTERS[0])
}

/** Id → name of every mock cluster (for user assignments and audit rows). */
export function mockClusterNames(): Map<number, string> {
  return new Map(load().map((c) => [c.id, c.name]))
}

export function createMockInventory(): InventoryProvider {
  return {
    listClusters: () => delay(load().map(toEntry)),
    addCluster: (entry) => {
      const clusters = load()
      if (clusters.some((c) => c.name === entry.name)) {
        return delayReject(reasonError(409, 'conflict', 'clusters.exists', { name: entry.name }))
      }
      if (entry.impersonation) {
        const invalid = impersonationPrefixError(entry.impersonation)
        if (invalid) return delayReject(invalid)
      }
      clusters.push({
        id: Math.max(0, ...clusters.map((c) => c.id)) + 1,
        name: entry.name,
        kubeconfigPath: entry.kubeconfigPath ?? (entry.content ? '(stored kubeconfig)' : undefined),
        address: entry.address,
        origin: entry.kubeconfigPath ? 'path' : entry.content ? 'pasted' : 'address',
        active: false,
        environment: '',
        readOnly: false,
        // The mock reads no kubeconfig: credentials imply a matching stanza.
        cloudAuth: entry.credentials?.provider,
        cloudCredentials: entry.credentials?.provider,
        impersonation: entry.impersonation ? normalizeImpersonation(entry.impersonation) : undefined,
      })
      save(clusters)
      return delay(undefined)
    },
    removeCluster: (id) => {
      const clusters = load()
      const target = clusters.find((c) => c.id === id)
      if (!target) return delayReject(reasonError(404, 'not_found', 'clusters.id_not_found', { id }))
      save(clusters.filter((c) => c.id !== id))
      deleteMappingsOf(target.name)
      return delay(undefined)
    },
    activateCluster: (id) => {
      const clusters = load()
      const selected = clusters.find((c) => c.id === id)
      if (!selected) return delayReject(reasonError(404, 'not_found', 'clusters.id_not_found', { id }))
      save(clusters.map((c) => ({ ...c, active: c === selected })))
      return delay(undefined)
    },
    updateCluster: (id, update) => {
      const clusters = load()
      const target = clusters.find((c) => c.id === id)
      if (!target) return delayReject(reasonError(404, 'not_found', 'clusters.id_not_found', { id }))
      if (update.name && clusters.some((c) => c.id !== id && c.name === update.name)) {
        return delayReject(reasonError(409, 'conflict', 'clusters.exists', { name: update.name }))
      }
      const previousName = target.name
      const renamed = update.name !== undefined && update.name !== target.name
      const clashes = renamed ? mappingClashes(target.name, update.name!) : []
      if (clashes.length > 0) {
        return delayReject(
          reasonError(409, 'conflict', 'clusters.rename_mapping_conflict', { name: update.name!, groups: clashes.join(', ') }),
        )
      }
      if (update.credentials && target.cloudAuth !== update.credentials.provider) {
        return delayReject(
          new ApiError(400, 'bad_request', `the kubeconfig does not sign in to ${update.credentials.provider}`),
        )
      }
      Object.assign(target, {
        name: update.name ?? target.name,
        environment: update.environment ?? target.environment,
        readOnly: update.readOnly ?? target.readOnly,
      })
      if (update.credentials !== undefined) target.cloudCredentials = update.credentials?.provider
      if (update.allowedNamespaces !== undefined) {
        const { names, invalid } = normalizeAllowedNamespaces(update.allowedNamespaces)
        if (invalid !== undefined) return delayReject(reasonError(400, 'bad_request', 'field.not_namespace', { value: invalid }))
        if (names.length > MAX_ALLOWED_NAMESPACES) {
          return delayReject(reasonError(400, 'bad_request', 'clusters.too_many_namespaces', { max: MAX_ALLOWED_NAMESPACES }))
        }
        target.allowedNamespaces = names
      }
      if (update.impersonation !== undefined) {
        const invalid = impersonationPrefixError(update.impersonation)
        if (invalid) return delayReject(invalid)
        target.impersonation = normalizeImpersonation({ ...target.impersonation, ...update.impersonation })
      }
      if (renamed) moveMappings(previousName, target.name)
      save(clusters)
      return delay(undefined)
    },
  }
}
