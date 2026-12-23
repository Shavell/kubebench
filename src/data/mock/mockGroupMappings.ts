/**
 * The demo's group mappings (design §3.6), kept in memory. Like the
 * server, a mapping holds its cluster's ID (`clusterId`): it keeps a
 * renamed cluster and goes with a removed one. A pending mapping has no
 * ID, only the cluster name it was given (`cluster`), and grants nothing
 * until an admin binds it. The identity mock manages them; the inventory
 * mock deletes those of a removed cluster.
 */
export interface MockMapping {
  id: number
  group: string
  source: '' | 'oidc' | 'ldap'
  role: 'admin' | 'operator' | 'viewer'
  /** The bound cluster; null for admin and pending mappings. */
  clusterId: number | null
  /** A pending mapping's cluster name; '' otherwise. */
  cluster: string
}

export const mockMappings: MockMapping[] = [
  { id: 1, group: 'platform-admins', source: '', role: 'admin', clusterId: null, cluster: '' },
  { id: 2, group: 'sre', source: 'oidc', role: 'operator', clusterId: 3, cluster: '' },
  { id: 3, group: 'developers', source: '', role: 'viewer', clusterId: 2, cluster: '' },
  { id: 4, group: 'auditors', source: 'ldap', role: 'viewer', clusterId: null, cluster: 'dr-us-east-1' },
]

/** Deletes the mappings bound to cluster `id`. */
export function deleteMappingsOf(id: number): void {
  for (let i = mockMappings.length - 1; i >= 0; i--) if (mockMappings[i].clusterId === id) mockMappings.splice(i, 1)
}
