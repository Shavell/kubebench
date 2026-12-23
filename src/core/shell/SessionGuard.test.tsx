import { openSession } from '@/core/boot/openSession'
import { DataContext } from '@/data/DataContext'
import userEvent from '@testing-library/user-event'
import { act, render, screen } from '@testing-library/react'
import { expect, it, vi } from 'vitest'
import { installGlobalSdk } from '@/core/plugin/globalSdk'
import { refreshSession } from '@/core/session/refreshSession'
import { clusterPin } from '@/data/clusterPin'
import { createApiInventory, createApiSession } from '@/data/api/admin'
import { fetchServerInfo } from '@/data/api/info'
import { streamUrl } from '@/data/apiClient'
import { dataModeFromInfo, setDataMode } from '@/data/mode'
import { fakeProviders, renderWithApp } from '@/test/render'
import { SessionGuard } from './SessionGuard'
import { ClusterItem } from './status/ClusterItem'

it('pins SDK calls and blocks a stale page until reload or switch back', async () => {
  const info = (id: number, name: string) => Response.json({ user: 'test', permissions: {}, cluster: { id, name } })
  const fetch = vi.spyOn(window, 'fetch')
    .mockResolvedValueOnce(info(1, 'original'))
    .mockResolvedValueOnce(Response.json(
      { code: 'conflict', reason: 'cluster.changed', params: { cluster: 'B' } },
      { status: 409 },
    ))
    .mockResolvedValueOnce(info(3, 'C'))
  const initial = await fetchServerInfo()
  installGlobalSdk(fakeProviders())
  // A refusal during boot must survive until the guard mounts.
  await expect(window.KubeBench.api.pluginApi('sample').post('/items')).rejects.toMatchObject({ status: 409 })
  expect(new Headers(fetch.mock.calls[1][1]?.headers).get('X-KubeBench-Cluster')).toBe('1')
  fetch.mockResolvedValueOnce(Response.json({ code: 'not_found' }, { status: 404 }))
  const { user } = renderWithApp(<><ClusterItem /><SessionGuard /></>, {
    providers: {
      inventory: createApiInventory(),
    },
  })
  act(() => setDataMode(dataModeFromInfo('live', initial)))
  expect(screen.getByRole('alertdialog').textContent).toContain('another window to B')
  await act(async () => {
    await expect(refreshSession({ session: createApiSession() })).rejects.toMatchObject({ reason: 'cluster.changed' })
  })
  expect(screen.getByRole('alertdialog').textContent).toContain('another window to C')
  expect(screen.getByRole('button', { name: 'original' })).toBeTruthy()
  expect(streamUrl('/exec/ws', { pod: 'web' })).toBe('/api/exec/ws?pod=web&cluster=1')
  await user.keyboard('{Escape}')
  expect(screen.getByRole('button', { name: 'Reload' })).toBeTruthy()
  await user.click(screen.getByRole('button', { name: 'Switch back' }))
  expect(fetch.mock.calls[3]?.[0]).toBe('/api/clusters/activate?id=1')
  expect(screen.getByRole('alert').textContent).toContain('no longer available')
  expect(screen.queryByRole('button', { name: 'Switch back' })).toBeNull()
  expect((screen.getByRole('button', { name: 'Reload' }) as HTMLButtonElement).disabled).toBe(false)
})

it('returns to the draft after restoring the pinned cluster without navigation', async () => {
  clusterPin.observe({ id: 1, name: 'original' })
  clusterPin.changed('other')
  vi.spyOn(window, 'fetch').mockResolvedValueOnce(Response.json({
    user: 'test', permissions: {}, cluster: { id: 1, name: 'original' },
  }))
  const activateCluster = vi.fn(async () => {})
  const { user } = renderWithApp(<><textarea defaultValue="draft" /><SessionGuard /></>, {
    providers: {
      inventory: { activateCluster },
      session: createApiSession(),
    },
  })
  await user.click(screen.getByRole('button', { name: 'Switch back' }))
  expect(activateCluster).toHaveBeenCalledWith(1)
  expect(screen.queryByRole('alertdialog')).toBeNull()
  expect((screen.getByRole('textbox') as HTMLTextAreaElement).value).toBe('draft')
})

it('offers only Reload if the original cluster disappears during verification', async () => {
  clusterPin.observe({ id: 1, name: 'original' })
  clusterPin.changed('other')
  vi.spyOn(window, 'fetch').mockResolvedValueOnce(Response.json({
    user: 'test', permissions: {}, cluster: null,
  }))
  const { user } = renderWithApp(<SessionGuard />, {
    providers: { inventory: { activateCluster: async () => {} }, session: createApiSession() },
  })
  await user.click(screen.getByRole('button', { name: 'Switch back' }))
  expect(screen.getByRole('alert').textContent).toContain('no longer available')
  expect(screen.queryByRole('button', { name: 'Switch back' })).toBeNull()
  expect((screen.getByRole('button', { name: 'Reload' }) as HTMLButtonElement).disabled).toBe(false)
})

it('refreshes live capabilities on switch back without losing edits', async () => {
  const info = (crds: boolean) => Response.json({
    user: 'test', permissions: {}, cluster: { id: 1, name: 'original' }, capabilities: { crds },
  })
  vi.spyOn(window, 'fetch')
    .mockResolvedValueOnce(info(false))
    .mockResolvedValueOnce(Response.json({}))
    .mockResolvedValueOnce(info(true))
    .mockResolvedValueOnce(Response.json([]))
  const session = await openSession({ forced: false, fallback: false })
  if (session.kind !== 'ready') throw new Error('Expected a live session')
  const { providers } = session
  clusterPin.restored()
  await expect(providers.crd.listCrds()).rejects.toMatchObject({ code: 'capability_unavailable' })
  const user = userEvent.setup()
  render(
    <DataContext.Provider value={providers}><textarea /><SessionGuard /></DataContext.Provider>,
  )
  await user.type(screen.getByRole('textbox'), 'draft')
  await act(async () => clusterPin.changed('other'))
  await user.click(screen.getByRole('button', { name: 'Switch back' }))
  expect(screen.queryByRole('alertdialog')).toBeNull()
  expect((screen.getByRole('textbox') as HTMLTextAreaElement).value).toBe('draft')
  await expect(providers.crd.listCrds()).resolves.toEqual([])
})
