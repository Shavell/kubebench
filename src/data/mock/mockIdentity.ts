import { ApiError } from '../apiClient'
import { reasonError } from '../reasonError'
import type { IdentityProvider } from '../providers'
import { USERNAME_PATTERN } from '../rules'
import type { AssignmentRole, AuthSettings, GroupMapping, GroupMappingInput, SignInPreview } from '../types'
import { delay, delayReject } from './delay'
import { mockMappings, type MockMapping } from './mockGroupMappings'
import { mockClusterNames } from './mockInventory'
import { mockAccount } from './mockUsers'

/**
 * External sign-in for the demo (design §3.6): a configured OIDC provider,
 * in-memory group mappings and a preview that resolves them like the
 * server (case-insensitive exact group match, strongest cluster role wins).
 */
const settings: AuthSettings = {
  publicUrl: 'https://kubebench.example.com',
  publicUrlConfigured: true,
  requireGroup: false,
  mappingsDrift: null,
  providers: [
    {
      source: 'oidc',
      name: 'Keycloak',
      status: { ok: true, error: '' },
      settings: [
        { key: 'issuer', value: 'https://sso.example.com/realms/platform' },
        { key: 'clientId', value: 'kubebench' },
        { key: 'clientSecret', value: '', secretSet: true },
        { key: 'redirectUrl', value: 'https://kubebench.example.com/api/auth/oidc/callback' },
        { key: 'scopes', value: 'openid profile email' },
        { key: 'usernameClaim', value: 'preferred_username' },
        { key: 'groupsClaim', value: 'groups' },
        { key: 'allowedDomains', value: 'example.com' },
        { key: 'caFile', value: '' },
      ],
      warnings: [],
    },
    {
      source: 'ldap',
      name: 'Corp AD',
      status: { ok: true, error: '' },
      settings: [
        { key: 'url', value: 'ldaps://dc1.corp.example.com' },
        { key: 'directoryType', value: 'ad' },
        { key: 'startTls', value: 'false' },
        { key: 'caFile', value: '/etc/kubebench/ldap-ca/ca.crt' },
        { key: 'insecureSkipVerify', value: 'false' },
        { key: 'bindDn', value: 'CN=svc-kubebench,OU=Service Accounts,DC=corp,DC=example,DC=com' },
        { key: 'bindPassword', value: '', secretSet: true },
        { key: 'userBaseDn', value: 'DC=corp,DC=example,DC=com' },
        { key: 'userFilter', value: '(|(sAMAccountName=%s)(userPrincipalName=%s))' },
        { key: 'usernameAttribute', value: 'sAMAccountName' },
        { key: 'idAttribute', value: 'objectGUID' },
        { key: 'groupsFrom', value: 'search' },
        { key: 'groupBaseDn', value: 'OU=Groups,DC=corp,DC=example,DC=com' },
        { key: 'groupFilter', value: '(member:1.2.840.113556.1.4.1941:=%d)' },
        { key: 'groupNameAttribute', value: 'cn' },
        { key: 'timeout', value: '10s' },
      ],
      warnings: [],
    },
  ],
}

/**
 * The demo directory: groups by sAMAccountName (nested groups already
 * resolved, as the in-chain search does), and a disabled account.
 */
const directory: Record<string, { groups: string[]; disabled?: boolean }> = {
  'm.rossi': { groups: ['developers', 'everyone'] },
  'k.yilmaz': { groups: ['platform-admins', 'sre', 'everyone'] },
  'old.contractor': { groups: ['developers'], disabled: true },
}

/** The account of a directory login: no DOMAIN\ prefix, lower case, a demo-domain UPN to its sAMAccountName. */
function directoryAccount(login: string): string {
  const name = login.slice(login.lastIndexOf('\\') + 1).toLowerCase()
  return name.endsWith('@corp.example.com') ? name.slice(0, -'@corp.example.com'.length) : name
}

let nextId = 5
const mappings = mockMappings

const notFound = () => reasonError(404, 'not_found', 'api.not_found')

/** The mapping as stored: bound to `clusterId`, or to the cluster of its name, else pending (store.bindCluster). */
function bind(input: GroupMappingInput): MockMapping | ApiError {
  const group = input.group.trim()
  const name = input.cluster.trim()
  const base = { id: 0, group, source: input.source, role: input.role }
  if (input.role === 'admin') return { ...base, clusterId: null, cluster: '' }
  const names = mockClusterNames()
  if (input.clusterId !== undefined) {
    if (!names.has(input.clusterId)) return reasonError(400, 'bad_request', 'mappings.no_such_cluster', { id: input.clusterId })
    return { ...base, clusterId: input.clusterId, cluster: '' }
  }
  const id = [...names].find(([, n]) => n === name)?.[0]
  return id === undefined ? { ...base, clusterId: null, cluster: name } : { ...base, clusterId: id, cluster: '' }
}

/** The server's validation of a mapping (store.GroupMapping.Validate) and its binding. */
function validate(input: GroupMappingInput, exceptId?: number): MockMapping | ApiError {
  const group = input.group.trim()
  const cluster = input.cluster.trim()
  if (!group) return reasonError(400, 'bad_request', 'mappings.group_required')
  if (input.role === 'admin' && (cluster || input.clusterId !== undefined)) return reasonError(400, 'bad_request', 'mappings.admin_cluster')
  if (input.role !== 'admin' && !cluster && input.clusterId === undefined) return reasonError(400, 'bad_request', 'mappings.cluster_required')
  const bound = bind(input)
  if (bound instanceof ApiError) return bound
  const duplicate = mappings.some(
    (m) =>
      m.id !== exceptId &&
      m.group.toLowerCase() === group.toLowerCase() &&
      m.source === bound.source &&
      m.clusterId === bound.clusterId &&
      m.cluster === bound.cluster,
  )
  return duplicate ? reasonError(409, 'conflict', 'mappings.exists', { group }) : bound
}

/** A stored mapping as the server lists it. */
function view(m: MockMapping, names: Map<number, string>): GroupMapping {
  const pending = m.role !== 'admin' && m.clusterId === null
  const cluster = m.clusterId !== null ? (names.get(m.clusterId) ?? '') : m.cluster
  return {
    id: m.id,
    group: m.group,
    source: m.source,
    role: m.role,
    cluster,
    clusterId: m.clusterId,
    pending,
    clusterExists: !pending || [...names.values()].includes(cluster),
  }
}

export function createMockIdentity(): IdentityProvider {
  return {
    settings: () => delay(structuredClone(settings)),
    listMappings: () => {
      const names = mockClusterNames()
      const sorted = [...mappings].sort((a, b) => a.group.localeCompare(b.group))
      return delay(sorted.map((m) => view(m, names)))
    },
    createMapping: (input) => {
      const result = validate(input)
      if (result instanceof ApiError) return delayReject(result)
      mappings.push({ ...result, id: nextId++ })
      return delay(undefined)
    },
    updateMapping: (id, input) => {
      const mapping = mappings.find((m) => m.id === id)
      if (!mapping) return delayReject(notFound())
      const result = validate(input, id)
      if (result instanceof ApiError) return delayReject(result)
      Object.assign(mapping, { ...result, id })
      return delay(undefined)
    },
    deleteMapping: (id) => {
      const index = mappings.findIndex((m) => m.id === id)
      if (index < 0) return delayReject(notFound())
      mappings.splice(index, 1)
      return delay(undefined)
    },
    preview: (source, rawUsername, groups) => {
      const username = source === 'ldap' ? directoryAccount(rawUsername.trim()) : rawUsername.trim()
      const known = mockAccount(username)
      const result: SignInPreview = {
        source,
        username,
        groups: groups ?? (known?.source === source ? known.groups : []),
        groupsFrom: groups ? 'input' : known?.source === source ? 'lastSignIn' : 'none',
        admin: false,
        clusters: [],
        matched: [],
        allowed: true,
        reason: '',
        existingSource: known?.source ?? '',
        lastSignIn: known?.source === source ? known.lastSignIn : null,
      }
      if (source === 'ldap' && !groups) {
        // Like the server, a directory preview looks the user up.
        const entry = directory[username]
        result.groups = entry && !entry.disabled ? entry.groups : []
        result.groupsFrom = 'directory'
        result.lastSignIn = null
        if (!entry) return delay({ ...result, allowed: false, reason: 'invalid_credentials' })
        if (entry.disabled) return delay({ ...result, allowed: false, reason: 'account_disabled' })
      }
      if (!USERNAME_PATTERN.test(username)) return delay({ ...result, allowed: false, reason: 'invalid_username' })
      const names = mockClusterNames()
      // Keyed by cluster ID, or by "?name" for pending mappings.
      const roles = new Map<string, { cluster: string; clusterId: number | null; role: AssignmentRole }>()
      for (const m of mappings) {
        if (m.source && m.source !== source) continue
        if (!result.groups.some((g) => g.toLowerCase() === m.group.toLowerCase())) continue
        result.matched.push(m.id)
        if (m.role === 'admin') {
          result.admin = true
          continue
        }
        const v = view(m, names)
        const key = v.pending ? `?${v.cluster}` : String(v.clusterId)
        if (roles.get(key)?.role !== 'operator') roles.set(key, { cluster: v.cluster, clusterId: v.clusterId, role: m.role })
      }
      result.clusters = [...roles.values()]
        .map((g) => ({ ...g, exists: g.clusterId !== null, pending: g.clusterId === null }))
        .sort((a, b) => a.cluster.localeCompare(b.cluster) || Number(a.pending) - Number(b.pending))
      if (known && known.source !== source) {
        result.allowed = false
        result.reason = 'username_conflict'
      }
      return delay(result)
    },
  }
}
