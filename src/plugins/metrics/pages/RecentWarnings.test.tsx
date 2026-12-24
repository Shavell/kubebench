import { screen } from '@testing-library/react'
import { expect, it, vi } from 'vitest'
import type { KubeObject, ListResult } from '@/data/types'
import { renderWithApp } from '@/test/render'
import { RecentWarnings } from './RecentWarnings'

function warning(name: string, age: string): KubeObject {
  return {
    apiVersion: 'v1', kind: 'Event', type: 'Warning', reason: `${name}-reason`, message: `${name} failed`, age,
    metadata: { name, namespace: 'shop' }, involvedObject: { kind: 'Pod', name },
  }
}

it('reads only the newest warnings and counts all of them', async () => {
  const items: ListResult<KubeObject> = [warning('a', '1m'), warning('b', '5m')]
  items.truncated = { remaining: 40 }
  const listRecentEvents = vi.fn(async () => items)
  const listResource = vi.fn(async () => [])
  renderWithApp(<RecentWarnings />, { providers: { cluster: { listRecentEvents, listResource } } })
  expect(await screen.findByText('a failed')).toBeTruthy()
  expect(screen.getByText('b failed')).toBeTruthy()
  expect(listRecentEvents).toHaveBeenCalledWith({ type: 'Warning', limit: 8 })
  expect(listResource).not.toHaveBeenCalled()
  expect(screen.getByText(/42/)).toBeTruthy()
})
