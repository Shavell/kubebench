import type { GroupMapping } from '../types'

/**
 * The demo's group mappings (design §3.6), kept in memory. The identity
 * mock manages them; the inventory mock moves them with a renamed cluster
 * and deletes them with a removed one, like the server.
 */
export const mockMappings: Omit<GroupMapping, 'clusterExists'>[] = [
  { id: 1, group: 'platform-admins', source: '', role: 'admin', cluster: '' },
  { id: 2, group: 'sre', source: 'oidc', role: 'operator', cluster: 'prod-eu-west-1' },
  { id: 3, group: 'developers', source: '', role: 'viewer', cluster: 'staging' },
]

/** The groups of `from`'s mappings that mappings of `to` repeat (same group in any case, same source). */
export function mappingClashes(from: string, to: string): string[] {
  const clashes = mockMappings
    .filter((m) => m.cluster === from)
    .filter((m) => mockMappings.some((n) => n.cluster === to && n.source === m.source && n.group.toLowerCase() === m.group.toLowerCase()))
    .map((m) => m.group)
  return [...new Set(clashes)].sort((a, b) => a.toLowerCase().localeCompare(b.toLowerCase()))
}

/** Points the mappings of cluster `from` at `to`. */
export function moveMappings(from: string, to: string): void {
  for (const m of mockMappings) if (m.cluster === from) m.cluster = to
}

/** Deletes the mappings of cluster `name`. */
export function deleteMappingsOf(name: string): void {
  for (let i = mockMappings.length - 1; i >= 0; i--) if (mockMappings[i].cluster === name) mockMappings.splice(i, 1)
}
