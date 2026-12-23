import { screen, within } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'
import { argoCd } from '../data'
import type { ArgoApplicationDetail, ArgoResource } from '../data/types'
import { dataMode } from '@/data/mode'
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

const application = (resources: ArgoResource[], syncOptions: string[] = []) =>
  ({
    name: 'shop',
    namespace: 'argocd',
    sourceCount: 1,
    targetRevision: 'HEAD',
    syncPolicy: { syncOptions },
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

  describe('syncs that can delete resources', () => {
    function dialog(syncOptions: string[] = []) {
      const sync = vi.spyOn(argoCd(), 'syncApplication').mockResolvedValue(undefined as never)
      const onClose = vi.fn()
      const view = renderWithApp(<SyncDialog app={application([api, worker], syncOptions)} onClose={onClose} />)
      return { ...view, sync, onClose }
    }
    const confirmation = () => screen.queryByRole('alertdialog')

    it('asks before a prune, also when Enter is pressed in the revision field', async () => {
      const { user, sync, onClose } = dialog()
      await user.click(screen.getByRole('checkbox', { name: /^Prune(?!Last)/ }))
      await user.type(screen.getByRole('textbox', { name: /Revision/ }), 'main{Enter}')

      expect(sync).not.toHaveBeenCalled()
      const confirm = confirmation()!
      expect(confirm.textContent).toContain('no longer in the source are deleted')
      await user.click(within(confirm).getByRole('button', { name: 'Sync' }))
      expect(sync).toHaveBeenCalledTimes(1)
      expect(sync.mock.calls[0][2]).toMatchObject({ revision: 'main', prune: true, dryRun: false })
      expect(onClose).toHaveBeenCalled()
    })

    it('goes back to the sync dialog when the confirmation is cancelled', async () => {
      const { user, sync } = dialog()
      await user.click(screen.getByRole('checkbox', { name: /^Prune(?!Last)/ }))
      await user.click(screen.getByRole('button', { name: 'Sync' }))
      await user.click(within(confirmation()!).getByRole('button', { name: 'Cancel' }))
      expect(confirmation()).toBeNull()
      expect(sync).not.toHaveBeenCalled()
      expect(screen.getByRole('dialog', { name: 'Sync shop' })).toBeTruthy()
    })

    it('asks when Replace=true comes from the application or is chosen', async () => {
      const fromApp = dialog(['Replace=true'])
      await fromApp.user.click(screen.getByRole('button', { name: 'Sync' }))
      expect(confirmation()?.textContent).toContain('Replace=true')
      expect(fromApp.sync).not.toHaveBeenCalled()
      fromApp.unmount()

      const chosen = dialog()
      await chosen.user.click(screen.getByRole('checkbox', { name: 'Replace=true' }))
      await chosen.user.click(screen.getByRole('button', { name: 'Sync' }))
      expect(confirmation()).toBeTruthy()
      expect(chosen.sync).not.toHaveBeenCalled()
    })

    it('does not ask for a plain sync or a dry run', async () => {
      const plain = dialog()
      await plain.user.click(screen.getByRole('button', { name: 'Sync' }))
      expect(confirmation()).toBeNull()
      expect(plain.sync).toHaveBeenCalledTimes(1)
      plain.unmount()

      const dry = dialog(['Replace=true'])
      await dry.user.click(screen.getByRole('checkbox', { name: /^Prune(?!Last)/ }))
      await dry.user.click(screen.getByRole('checkbox', { name: /^Dry run/ }))
      await dry.user.click(screen.getByRole('button', { name: 'Dry run' }))
      expect(confirmation()).toBeNull()
      expect(dry.sync.mock.lastCall?.[2]).toMatchObject({ prune: true, dryRun: true })
    })

    it('needs the application name typed on a production cluster', async () => {
      const { user, sync } = dialog()
      dataMode.cluster = { id: 1, name: 'prod', environment: 'production', readOnly: false }
      await user.click(screen.getByRole('checkbox', { name: /^Prune(?!Last)/ }))
      await user.click(screen.getByRole('button', { name: 'Sync' }))
      const confirm = confirmation()!
      const submit = within(confirm).getByRole('button', { name: 'Sync' }) as HTMLButtonElement
      expect(submit.disabled).toBe(true)
      await user.type(within(confirm).getByRole('textbox'), 'shop{Enter}')
      expect(sync).not.toHaveBeenCalled()
      await user.type(within(confirm).getByRole('textbox'), '{Control>}a{/Control}argocd/shop{Enter}')
      expect(sync).toHaveBeenCalledTimes(1)
    })
  })
})
