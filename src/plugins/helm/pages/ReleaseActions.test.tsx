import { screen, waitFor } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'
import { useLayoutStore } from '@/core/store/layoutStore'
import { ApiError } from '@/data/apiClient'
import { dataMode } from '@/data/mode'
import { notify } from '@/shared/notify'
import { renderWithApp } from '@/test/render'
import { helmData, type HelmRelease } from '../data'
import { ReleaseDetailPage } from './ReleaseDetailPage'

// Rollback and uninstall from a release's page (design §7.4): both ask
// first, with the namespace and name as the phrase on production clusters,
// and send exactly the confirmed action once.

const tab = { id: 'release-web', title: 'web', kind: 'helm-release', props: { namespace: 'shop', name: 'web' } }
const revision = (n: number, status: string) => ({
  revision: n, status, chart: 'web', chartVersion: `1.0.${n}`, appVersion: '1.0', updated: '', description: `revision ${n}`,
})
const release = {
  name: 'web', namespace: 'shop', chart: 'web', chartVersion: '1.0.2', appVersion: '1.0', revision: 2, status: 'deployed',
  updated: '', description: '', firstDeployed: '',
  chartInfo: { name: 'web', version: '1.0.2', appVersion: '1.0', description: '', home: '', icon: '', sources: [], keywords: [], kubeVersion: '', deprecated: false },
  hooks: [],
  history: [revision(2, 'deployed'), revision(1, 'superseded')],
}

function open(role: 'viewer' | 'operator' = 'operator', environment = 'production') {
  const data = helmData()
  vi.spyOn(data, 'getRelease').mockResolvedValue(release as never)
  vi.spyOn(data, 'getValues').mockResolvedValue('replicas: 1\n')
  const rollback = vi.spyOn(data, 'rollback').mockResolvedValue({ ...release, revision: 3 } as unknown as HelmRelease)
  const uninstall = vi.spyOn(data, 'uninstall').mockResolvedValue(undefined)
  const success = vi.spyOn(notify, 'success')
  useLayoutStore.getState().openTab(tab)
  const view = renderWithApp(<ReleaseDetailPage tab={tab} />, { role })
  // renderWithApp sets the session, which clears the cluster: set it afterwards.
  dataMode.cluster = { id: 1, name: 'test', environment: environment as never, readOnly: false }
  return { ...view, rollback, uninstall, success }
}

const phrase = () => screen.getByRole('textbox', { name: /To confirm, type the text below/ })
const dialogButton = (name: string) =>
  screen.getAllByRole('button', { name }).find((b) => b.closest('[role="alertdialog"]')) as HTMLButtonElement
const tabOpen = () => useLayoutStore.getState().tabs.some((t) => t.id === tab.id)

describe('Helm rollback', () => {
  it('offers the older revisions only and rolls back to the confirmed one once', async () => {
    const { user, rollback, success } = open()
    await user.click(await screen.findByRole('tab', { name: /History/ }))
    const buttons = screen.getAllByRole('button', { name: 'Rollback' })
    expect(buttons).toHaveLength(1) // revision 1; the current revision 2 has none
    await user.click(buttons[0])
    screen.getByText('Roll back web to revision 1?')

    expect(dialogButton('Rollback').disabled).toBe(true)
    await user.type(phrase(), 'web')
    expect(dialogButton('Rollback').disabled).toBe(true)
    await user.type(phrase(), '{Control>}a{/Control}shop/web')
    await user.click(dialogButton('Rollback'))
    await waitFor(() => expect(success).toHaveBeenCalledWith('web rolled back to revision 1 (new revision 3).'))
    expect(rollback).toHaveBeenCalledTimes(1)
    expect(rollback).toHaveBeenCalledWith('shop', 'web', 1)
    expect(screen.queryByRole('alertdialog')).toBeNull()
  })

  it('keeps the dialog open with the reason when Helm refuses', async () => {
    const { user, rollback, success } = open('operator', 'development')
    rollback.mockRejectedValue(new ApiError(409, 'conflict', 'another operation (install/upgrade/rollback) is in progress'))
    await user.click(await screen.findByRole('tab', { name: /History/ }))
    await user.click(screen.getByRole('button', { name: 'Rollback' }))
    await user.click(dialogButton('Rollback'))
    expect((await screen.findByRole('alert')).textContent).toContain('another operation')
    screen.getByRole('alertdialog')
    expect(success).not.toHaveBeenCalled()
  })

  it('leaves a viewer nothing to click', async () => {
    const { user, rollback, uninstall } = open('viewer')
    await user.click(await screen.findByRole('tab', { name: /History/ }))
    const button = screen.getByRole('button', { name: 'Rollback' }) as HTMLButtonElement
    expect(button.disabled).toBe(true)
    expect((screen.getByRole('button', { name: 'Uninstall' }) as HTMLButtonElement).disabled).toBe(true)
    await user.click(button)
    expect(screen.queryByRole('alertdialog')).toBeNull()
    expect(rollback).not.toHaveBeenCalled()
    expect(uninstall).not.toHaveBeenCalled()
  })
})

describe('Helm uninstall', () => {
  it('deletes the history by default and closes the release tab', async () => {
    const { user, uninstall, success } = open()
    await user.click(await screen.findByRole('button', { name: 'Uninstall' }))
    screen.getByText('Uninstall release web?')
    expect(dialogButton('Uninstall').disabled).toBe(true)
    // The phrase names the namespace too: release names are unique per namespace only.
    await user.type(phrase(), 'web')
    expect(dialogButton('Uninstall').disabled).toBe(true)
    await user.type(phrase(), '{Control>}a{/Control}shop/web')
    await user.click(dialogButton('Uninstall'))
    await waitFor(() => expect(success).toHaveBeenCalledWith('Release web uninstalled.'))
    expect(uninstall).toHaveBeenCalledTimes(1)
    expect(uninstall).toHaveBeenCalledWith('shop', 'web', false)
    expect(tabOpen()).toBe(false)
  })

  it('keeps the history when asked, and the tab with it', async () => {
    const { user, uninstall, success } = open('operator', 'development')
    await user.click(await screen.findByRole('button', { name: 'Uninstall' }))
    await user.click(screen.getByRole('checkbox', { name: /Keep the release history/ }))
    await user.click(dialogButton('Uninstall'))
    await waitFor(() => expect(success).toHaveBeenCalledWith('Release web uninstalled; its history was kept.'))
    expect(uninstall).toHaveBeenCalledWith('shop', 'web', true)
    expect(tabOpen()).toBe(true)
  })

  it('treats a release that is already gone as uninstalled', async () => {
    const { user, uninstall, success } = open('operator', 'development')
    uninstall.mockRejectedValue(new ApiError(404, 'not_found', 'release: not found'))
    await user.click(await screen.findByRole('button', { name: 'Uninstall' }))
    await user.click(dialogButton('Uninstall'))
    await waitFor(() => expect(success).toHaveBeenCalledWith('Release web uninstalled.'))
    expect(tabOpen()).toBe(false)
  })

  it('stays open with the reason on any other failure', async () => {
    const { user, uninstall, success } = open('operator', 'development')
    uninstall.mockRejectedValue(new ApiError(403, 'kubernetes', 'secrets "sh.helm.release.v1.web.v2" is forbidden'))
    await user.click(await screen.findByRole('button', { name: 'Uninstall' }))
    await user.click(dialogButton('Uninstall'))
    expect((await screen.findByRole('alert')).textContent).toContain('forbidden')
    expect(success).not.toHaveBeenCalled()
    expect(tabOpen()).toBe(true)
  })
})
