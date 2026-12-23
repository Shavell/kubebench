import { fireEvent, screen, waitFor, within } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'
import type { AuthSettings, ClusterEntry, GroupMapping, MappingsDrift } from '@/data/types'
import { renderWithApp } from '@/test/render'
import { AuthenticationPage } from './AuthenticationPage'

const settings = (mappingsDrift: MappingsDrift | null): AuthSettings => ({
  publicUrl: 'https://kubebench.example.com', publicUrlConfigured: true, requireGroup: false, providers: [], mappingsDrift,
})

function open(drift: MappingsDrift | null) {
  renderWithApp(<AuthenticationPage />, {
    providers: {
      identity: { settings: async () => settings(drift), listMappings: async () => [] },
      inventory: { listClusters: async () => [] },
    },
  })
}

describe('Settings > Authentication: configured group mappings', () => {
  it('warns that a changed KUBEBENCH_AUTH_GROUP_MAPPINGS is ignored and lists what it lacks', async () => {
    open({
      seededAt: '2026-11-14T12:00:00Z', changed: true, configured: 2, stored: 1,
      missing: [{ group: 'auditors', source: 'oidc', role: 'viewer', cluster: 'prod' }],
    })
    const alert = await screen.findByRole('alert')
    expect(alert.textContent).toContain('KUBEBENCH_AUTH_GROUP_MAPPINGS changed after the group mappings were seeded from it on Nov 14, 2026')
    expect(alert.textContent).toContain('Configured: 2, stored: 1.')
    expect(alert.textContent).toContain('Configured but not stored: auditors (Viewer on prod, ')
  })

  it('names only the missing mappings for a database seeded without a fingerprint', async () => {
    open({ seededAt: '2026-11-14T12:00:00Z', changed: false, configured: 1, stored: 0, missing: [{ group: 'kb-admins', source: '', role: 'admin', cluster: '' }] })
    const alert = await screen.findByRole('alert')
    expect(alert.textContent).toContain('names group mappings that are not stored')
    expect(alert.textContent).toContain('kb-admins (Administrator (all clusters), ')
  })

  it('says nothing while the configuration is unchanged', async () => {
    open(null)
    await screen.findByText('No group mappings yet. External users can sign in but see no cluster.')
    expect(screen.queryByRole('alert')).toBeNull()
  })
})

describe('Settings > Authentication: pending group mappings', () => {
  const pending = (id: number, cluster: string, clusterExists: boolean): GroupMapping => ({
    id, group: `group-${id}`, source: '', role: 'viewer', cluster, clusterId: null, pending: true, clusterExists,
  })

  it('binds a pending mapping to the cluster of its name by ID, after confirming', async () => {
    const updateMapping = vi.fn(async () => {})
    renderWithApp(<AuthenticationPage />, {
      providers: {
        identity: {
          settings: async () => settings(null),
          listMappings: async () => [pending(1, 'prod', true), pending(2, 'later', false)],
          updateMapping,
        },
        inventory: { listClusters: async () => [{ id: 7, name: 'prod' } as ClusterEntry] },
      },
    })
    await screen.findByText('pending')
    expect(screen.getByText('unknown cluster')).toBeTruthy()
    // Only the mapping whose name has a cluster can be bound.
    const bind = await screen.findAllByRole('button', { name: 'Bind' })
    expect(bind).toHaveLength(1)
    fireEvent.click(bind[0])
    const dialog = await screen.findByRole('alertdialog')
    expect(dialog.textContent).toContain('Bind the mapping of group-1 to prod?')
    fireEvent.click(within(dialog).getByRole('button', { name: 'Bind' }))
    await waitFor(() =>
      expect(updateMapping).toHaveBeenCalledWith(1, { group: 'group-1', source: '', role: 'viewer', cluster: 'prod', clusterId: 7 }),
    )
  })
})
