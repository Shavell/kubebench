import { screen } from '@testing-library/react'
import { expect, it, vi } from 'vitest'
import { renderWithApp } from '@/test/render'
import { storageData } from '../data'
import type { StorageOverview } from '../data/types'
import { OverviewPage } from './OverviewPage'

// The credential may list StorageClasses, volumes and CSI drivers, but not claims.
const partial: StorageOverview = {
  classes: [{
    name: 'standard', provisioner: 'rancher.io/local-path', reclaimPolicy: 'Delete', volumeBindingMode: 'Immediate',
    allowVolumeExpansion: false, isDefault: true, parameters: {}, mountOptions: [], pvcs: null, pvs: 1, requestedBytes: null, age: '1d',
  }],
  defaultClass: 'standard',
  pvcs: null,
  pvs: { total: 1, available: 0, bound: 1, released: 0, failed: 0, pending: 0 },
  capacity: { requestedBytes: null, provisionedBytes: 10 * 2 ** 30, availableBytes: 0 },
  csiDrivers: 0,
  snapshotsAvailable: false,
  errors: [{
    section: 'pvcs', error: 'persistentvolumeclaims is forbidden', errorReason: 'kubernetes.forbidden',
    errorParams: { detail: 'persistentvolumeclaims is forbidden' },
  }],
}

it('shows counts whose list failed as unknown, never as 0', async () => {
  vi.spyOn(storageData(), 'overview').mockResolvedValue(partial)
  vi.spyOn(storageData(), 'listCsiDrivers').mockResolvedValue([])
  renderWithApp(<OverviewPage />)

  // Why the claims are missing (a 403 reads "No permission" everywhere).
  expect(await screen.findByText('persistentvolumeclaims is forbidden')).toBeTruthy()
  const tile = (label: string) => screen.getByText(label, { selector: '.kb-stat *' }).closest('.kb-stat') as HTMLElement
  const claims = tile('PVCs')
  expect(claims.textContent).toContain('Unknown')
  expect(claims.textContent).not.toMatch(/\b0\b/)
  // The class's claim count and requested bytes are unknown; its volumes are counted.
  const row = screen.getByText('standard', { selector: 'td *, td' }).closest('tr') as HTMLElement
  expect(row.textContent).toContain('Unknown')
  // The volumes tile is still counted.
  expect(tile('PVs').textContent).toContain('1 bound')
})
