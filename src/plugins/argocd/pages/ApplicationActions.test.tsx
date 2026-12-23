import { screen, waitFor, within } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'
import { useLayoutStore } from '@/core/store/layoutStore'
import { ApiError } from '@/data/apiClient'
import { dataMode } from '@/data/mode'
import { notify } from '@/shared/notify'
import { renderWithApp } from '@/test/render'
import { argoCd } from '../data'
import { mockArgoCd } from '../data/mock'
import type { ArgoApplicationDetail } from '../data/types'
import { ApplicationDetailPage } from './ApplicationDetailPage'

// Rollback and delete of an Argo CD application (design §7.5): both ask
// first and send exactly the confirmed action once; delete always asks for
// the namespace and name, and cascades unless the user unticks it.

async function fixture(name: string, change: Partial<ArgoApplicationDetail> = {}) {
  return { ...(await mockArgoCd().getApplication('argocd', name)), ...change }
}

async function open(name: string, options: { role?: 'viewer' | 'operator'; environment?: string; change?: Partial<ArgoApplicationDetail> } = {}) {
  const { role = 'operator', environment = 'production', change } = options
  const app = await fixture(name, change)
  const data = argoCd()
  vi.spyOn(data, 'getApplication').mockResolvedValue(app)
  const rollback = vi.spyOn(data, 'rollbackApplication').mockResolvedValue(app)
  const remove = vi.spyOn(data, 'deleteApplication').mockResolvedValue(undefined)
  const success = vi.spyOn(notify, 'success')
  const tab = { id: `argocd-app-${name}`, title: name, kind: 'argocd-application', props: { namespace: 'argocd', name } }
  useLayoutStore.getState().openTab(tab)
  const view = renderWithApp(<ApplicationDetailPage tab={tab} />, { role })
  // renderWithApp sets the session, which clears the cluster: set it afterwards.
  dataMode.cluster = { id: 1, name: 'test', environment: environment as never, readOnly: false }
  await screen.findByRole('tab', { name: /History/ })
  const tabOpen = () => useLayoutStore.getState().tabs.some((t) => t.id === tab.id)
  return { ...view, app, rollback, remove, success, tabOpen }
}

const dialog = () => screen.getByRole('alertdialog')
const phrase = () => within(dialog()).getByRole('textbox', { name: /To confirm, type the text below/ })
const confirm = (name: string) => within(dialog()).getByRole('button', { name }) as HTMLButtonElement

describe('Argo CD rollback', () => {
  it('rolls back to the chosen deployment once, after the phrase on a production cluster', async () => {
    const { user, app, rollback, success } = await open('guestbook')
    await user.click(screen.getByRole('tab', { name: /History/ }))
    expect(app.history.map((h) => h.id)).toEqual([2, 1, 0])
    const buttons = screen.getAllByRole('button', { name: 'Roll back' })
    expect(buttons).toHaveLength(2) // not the current deployment
    await user.click(buttons[1])
    within(dialog()).getByText('Roll guestbook back to deployment 0?')
    expect(confirm('Roll back').disabled).toBe(true)
    await user.type(phrase(), 'guestbook')
    expect(confirm('Roll back').disabled).toBe(true)
    await user.type(phrase(), '{Control>}a{/Control}argocd/guestbook')
    await user.click(confirm('Roll back'))
    await waitFor(() => expect(success).toHaveBeenCalledWith('Rollback of guestbook to deployment 0 started.'))
    expect(rollback).toHaveBeenCalledTimes(1)
    expect(rollback).toHaveBeenCalledWith('argocd', 'guestbook', 0)
    expect(screen.queryByRole('alertdialog')).toBeNull()
  })

  it('is disabled with the reason while automated sync is on', async () => {
    const { user, rollback } = await open('kustomize-app')
    await user.click(screen.getByRole('tab', { name: /History/ }))
    const button = screen.getByRole('button', { name: 'Roll back' }) as HTMLButtonElement
    expect(button.disabled).toBe(true)
    expect(button.title).toMatch(/cannot roll back while automated sync is enabled/)
    await user.click(button)
    expect(screen.queryByRole('alertdialog')).toBeNull()
    expect(rollback).not.toHaveBeenCalled()
  })

  it('keeps the dialog open with the reason when Argo CD refuses', async () => {
    const { user, rollback, success } = await open('guestbook', { environment: 'development' })
    rollback.mockRejectedValue(new ApiError(409, 'conflict', 'another operation is already in progress'))
    await user.click(screen.getByRole('tab', { name: /History/ }))
    await user.click(screen.getAllByRole('button', { name: 'Roll back' })[0])
    await user.click(confirm('Roll back'))
    expect((await within(dialog()).findByRole('alert')).textContent).toContain('another operation is already in progress')
    expect(success).not.toHaveBeenCalled()
  })
})

describe('Argo CD delete', () => {
  it('asks for the phrase on any cluster and cascades by default', async () => {
    const { user, remove, success, tabOpen } = await open('guestbook', { environment: 'development' })
    await user.click(screen.getByRole('button', { name: 'Delete' }))
    within(dialog()).getByText('Delete application guestbook?')
    expect((within(dialog()).getByRole('checkbox', { name: /cascade/ }) as HTMLInputElement).checked).toBe(true)
    expect(confirm('Delete').disabled).toBe(true)
    await user.type(phrase(), 'argocd/guestbook')
    await user.click(confirm('Delete'))
    await waitFor(() => expect(success).toHaveBeenCalledWith('Application guestbook is being deleted with its resources.'))
    expect(remove).toHaveBeenCalledTimes(1)
    expect(remove).toHaveBeenCalledWith('argocd', 'guestbook', true)
    expect(tabOpen()).toBe(false)
  })

  it('keeps the managed resources when cascade is unticked', async () => {
    const { user, remove, success } = await open('guestbook', { environment: 'development' })
    await user.click(screen.getByRole('button', { name: 'Delete' }))
    await user.click(within(dialog()).getByRole('checkbox', { name: /cascade/ }))
    within(dialog()).getByText(/stay in the cluster, no longer managed/)
    await user.type(phrase(), 'argocd/guestbook')
    await user.click(confirm('Delete'))
    await waitFor(() => expect(success).toHaveBeenCalledWith('Application guestbook deleted; its resources were kept.'))
    expect(remove).toHaveBeenCalledWith('argocd', 'guestbook', false)
  })

  it('opens with cascade ticked again after a cancelled dialog', async () => {
    const { user } = await open('guestbook', { environment: 'development' })
    await user.click(screen.getByRole('button', { name: 'Delete' }))
    await user.click(within(dialog()).getByRole('checkbox', { name: /cascade/ }))
    await user.click(within(dialog()).getByRole('button', { name: 'Cancel' }))
    await user.click(screen.getByRole('button', { name: 'Delete' }))
    expect((within(dialog()).getByRole('checkbox', { name: /cascade/ }) as HTMLInputElement).checked).toBe(true)
  })

  it('stays open with the reason, and the tab with it, when the delete fails', async () => {
    const { user, remove, success, tabOpen } = await open('guestbook', { environment: 'development' })
    remove.mockRejectedValue(new ApiError(403, 'kubernetes', 'applications.argoproj.io "guestbook" is forbidden'))
    await user.click(screen.getByRole('button', { name: 'Delete' }))
    await user.type(phrase(), 'argocd/guestbook')
    await user.click(confirm('Delete'))
    expect((await within(dialog()).findByRole('alert')).textContent).toContain('forbidden')
    expect(success).not.toHaveBeenCalled()
    expect(tabOpen()).toBe(true)
  })

  it('leaves a viewer nothing to click', async () => {
    const { user, remove, rollback } = await open('guestbook', { role: 'viewer' })
    const del = screen.getByRole('button', { name: 'Delete' }) as HTMLButtonElement
    expect(del.disabled).toBe(true)
    await user.click(del)
    await user.click(screen.getByRole('tab', { name: /History/ }))
    for (const b of screen.getAllByRole('button', { name: 'Roll back' })) expect((b as HTMLButtonElement).disabled).toBe(true)
    expect(screen.queryByRole('alertdialog')).toBeNull()
    expect(remove).not.toHaveBeenCalled()
    expect(rollback).not.toHaveBeenCalled()
  })
})
