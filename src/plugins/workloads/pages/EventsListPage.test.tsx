import { screen } from '@testing-library/react'
import { expect, it, vi } from 'vitest'
import type { KubeObject, ListResult, ResourceListOptions } from '@/data/types'
import { LIST_PAGE } from '@/shared/listLimit'
import { renderWithApp } from '@/test/render'
import { GenericListPage } from './GenericListPage'

function event(name: string, type: 'Normal' | 'Warning'): KubeObject {
  return {
    apiVersion: 'v1', kind: 'Event', type, reason: `${name}-reason`, message: `${name} happened`,
    metadata: { name, namespace: 'shop' }, involvedObject: { kind: 'Pod', name: 'web-1' },
  }
}

function cut(items: KubeObject[], remaining: number | null): ListResult<KubeObject> {
  const out: ListResult<KubeObject> = [...items]
  out.truncated = { remaining }
  return out
}

it('reads the Events list with a limit, shows the truncation notice and loads more', async () => {
  const listResource = vi.fn(async (_key: string, _ns?: string, options?: ResourceListOptions) =>
    (options?.limit ?? 0) > LIST_PAGE ? [event('a', 'Normal'), event('b', 'Warning')] : cut([event('a', 'Normal')], 1),
  )
  const tab = { id: 'events', kind: 'generic-list', title: 'Events', props: { resourceKey: 'events' } }
  const { user } = renderWithApp(<GenericListPage tab={tab} />, { providers: { cluster: { listResource } } })
  expect(await screen.findByText('a happened')).toBeTruthy()
  expect(listResource).toHaveBeenLastCalledWith('events', undefined, { limit: LIST_PAGE })
  expect(screen.getByRole('status').textContent).toContain('1')
  await user.click(screen.getByRole('button', { name: /Load .* more/ }))
  expect(await screen.findByText('b happened')).toBeTruthy()
  expect(listResource).toHaveBeenLastCalledWith('events', undefined, { limit: 2 * LIST_PAGE })
})

it('asks the server for warnings only when the filter is on', async () => {
  const listResource = vi.fn(async (_key: string, _ns?: string, options?: ResourceListOptions) =>
    options?.type === 'Warning' ? [event('b', 'Warning')] : [event('a', 'Normal'), event('b', 'Warning')],
  )
  const tab = { id: 'events', kind: 'generic-list', title: 'Events', props: { resourceKey: 'events', warningsOnly: true } }
  const { user } = renderWithApp(<GenericListPage tab={tab} />, { providers: { cluster: { listResource } } })
  expect(await screen.findByText('b happened')).toBeTruthy()
  expect(listResource).toHaveBeenLastCalledWith('events', undefined, { limit: LIST_PAGE, type: 'Warning' })
  await user.click(screen.getByRole('checkbox', { name: /Warnings only/ }))
  expect(await screen.findByText('a happened')).toBeTruthy()
  expect(listResource).toHaveBeenLastCalledWith('events', undefined, { limit: LIST_PAGE })
})
