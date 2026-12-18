import { screen } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'
import { argoCd } from '../data'
import type { ArgoApplicationDetail, ArgoResource } from '../data/types'
import { renderWithApp } from '@/test/render'
import { SyncDialog } from './SyncDialog'

const resource = (kind: string, name: string): ArgoResource => ({
  group: 'apps',
  version: 'v1',
  kind,
  namespace: 'shop',
  name,
  status: 'OutOfSync',
  health: 'Healthy',
  healthMessage: '',
  hook: false,
  requiresPruning: false,
  catalogKey: '',
})

const application = (resources: ArgoResource[]) =>
  ({
    name: 'shop',
    namespace: 'argocd',
    sourceCount: 1,
    targetRevision: 'HEAD',
    syncPolicy: { syncOptions: [] },
    resources,
  }) as unknown as ArgoApplicationDetail

const api = resource('Deployment', 'api')
const worker = resource('Deployment', 'worker')

async function selectiveDialog() {
  const sync = vi.spyOn(argoCd(), 'syncApplication').mockResolvedValue(undefined as never)
  const view = renderWithApp(<SyncDialog app={application([api, worker])} onClose={() => {}} />)
  await view.user.click(screen.getByRole('checkbox', { name: /Sync only selected resources/ }))
  return { ...view, sync }
}

describe('Argo CD sync dialog', () => {
  it('cannot send when the only selected resource disappears on refresh', async () => {
    const { user, rerender, sync } = await selectiveDialog()
    await user.click(screen.getByRole('checkbox', { name: /api/ }))
    // Only "worker" is selected; the refreshed application no longer has it.
    rerender(<SyncDialog app={application([api])} onClose={() => {}} />)

    expect(screen.getByText('Select at least one resource.')).toBeTruthy()
    const submit = screen.getByRole('button', { name: 'Sync' }) as HTMLButtonElement
    expect(submit.disabled).toBe(true)
    await user.click(submit)
    expect(sync).not.toHaveBeenCalled()
  })

  it('sends only the selected resources that are still in the application', async () => {
    const { user, rerender, sync } = await selectiveDialog()
    // Both are selected; "worker" disappears on refresh.
    rerender(<SyncDialog app={application([api])} onClose={() => {}} />)
    await user.click(screen.getByRole('button', { name: 'Sync' }))

    expect(sync).toHaveBeenCalledTimes(1)
    expect(sync.mock.calls[0][2].resources).toEqual([{ group: 'apps', kind: 'Deployment', namespace: 'shop', name: 'api' }])
  })

  it('does not select a resource that appeared after the dialog opened', async () => {
    const { user, rerender, sync } = await selectiveDialog()
    rerender(<SyncDialog app={application([api, worker, resource('Deployment', 'new')])} onClose={() => {}} />)
    await user.click(screen.getByRole('button', { name: 'Sync' }))

    const sent = sync.mock.calls[0][2].resources?.map((r) => r.name)
    expect(sent).toEqual(['api', 'worker'])
  })
})
