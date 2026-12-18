import { expect, it, vi } from 'vitest'
import { createApiInventory } from './api/admin'
import { fetchServerInfo } from './api/info'
import { apiGet, streamUrl } from './apiClient'

it('pins an empty selection on reads and streams while allowing first activation', async () => {
  const fetch = vi.spyOn(window, 'fetch')
    .mockResolvedValueOnce(Response.json({ user: 'test', permissions: {}, cluster: null }))
    .mockResolvedValueOnce(Response.json([]))
    .mockResolvedValueOnce(Response.json({ ok: true }))
  await fetchServerInfo()
  await apiGet('/plugins/sample/items')
  await createApiInventory().activateCluster('first')
  expect(fetch.mock.calls[2][0]).toBe('/api/clusters/activate?name=first')
  expect.soft(new Headers(fetch.mock.calls[1][1]?.headers).get('X-KubeBench-Cluster')).toBe('none')
  expect(streamUrl('/watch', {})).toBe('/api/watch?cluster=none')
})
