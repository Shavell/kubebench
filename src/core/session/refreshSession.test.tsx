import { expect, it, vi } from 'vitest'
import { createApiProviders } from '@/data/api'
import { dataMode } from '@/data/mode'
import type { LiveCapabilities, ServerInfo } from '@/data/types'
import { refreshSession } from './refreshSession'

const capabilities = (change: Partial<LiveCapabilities>): LiveCapabilities => ({
  crds: false,
  helm: false,
  exec: true,
  optionalResources: [],
  listNamespaces: true,
  namespaces: [],
  defaultNamespace: '',
  execNamespaces: [],
  helmNamespaces: [],
  probeIncomplete: false,
  ...change,
})

it('updates the capability gates of providers the page already holds', async () => {
  const providers = createApiProviders(capabilities({ crds: false, exec: true }))
  // What components took from the context before the change.
  const { crd, cluster } = providers
  const info = {
    user: 'admin',
    context: 'test',
    permissions: {},
    cluster: { id: 1, name: 'test' },
    capabilities: capabilities({ crds: true, exec: false }),
  } as unknown as ServerInfo
  dataMode.mode = 'live'

  await refreshSession({ ...providers, session: { ...providers.session, info: async () => info } })

  const fetch = vi.spyOn(window, 'fetch').mockResolvedValue(Response.json([]))
  await expect(crd.listCrds()).resolves.toEqual([])
  expect(fetch).toHaveBeenCalled()
  await expect(cluster.execCommand('shop', 'web', 'app', 'ls')).rejects.toMatchObject({ code: 'capability_unavailable' })
  expect(dataMode.capabilities).toMatchObject({ crds: true, exec: false })
})
