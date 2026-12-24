import { screen } from '@testing-library/react'
import { expect, it, vi } from 'vitest'
import type { KubeObject, ListResult, RecentEventsOptions } from '@/data/types'
import { LIST_PAGE } from '@/shared/listLimit'
import { renderWithApp } from '@/test/render'
import { GenericListPage } from './GenericListPage'
import { MAX_RECENT_EVENTS } from './EventsListPage'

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

const tab = (props: Record<string, unknown> = {}) => ({
  id: 'events', kind: 'generic-list', title: 'Events', props: { resourceKey: 'events', ...props },
})

it('reads the newest events, shows the truncation notice and loads more', async () => {
  const listRecentEvents = vi.fn(async (options: RecentEventsOptions) =>
    options.limit > LIST_PAGE ? [event('a', 'Normal'), event('b', 'Warning')] : cut([event('a', 'Normal')], 1),
  )
  const listResource = vi.fn(async () => [])
  const { user } = renderWithApp(<GenericListPage tab={tab()} />, { providers: { cluster: { listRecentEvents, listResource } } })
  expect(await screen.findByText('a happened')).toBeTruthy()
  expect(listRecentEvents).toHaveBeenLastCalledWith({ limit: LIST_PAGE, namespace: undefined, type: undefined })
  expect(listResource).not.toHaveBeenCalled()
  expect(screen.getByRole('status').textContent).toContain('1')
  await user.click(screen.getByRole('button', { name: /Load .* more/ }))
  expect(await screen.findByText('b happened')).toBeTruthy()
  expect(listRecentEvents).toHaveBeenLastCalledWith({ limit: 2 * LIST_PAGE, namespace: undefined, type: undefined })
})

it('asks the server for warnings only when the filter is on', async () => {
  const listRecentEvents = vi.fn(async (options: RecentEventsOptions) =>
    options.type === 'Warning' ? [event('b', 'Warning')] : [event('a', 'Normal'), event('b', 'Warning')],
  )
  const { user } = renderWithApp(<GenericListPage tab={tab({ warningsOnly: true })} />, { providers: { cluster: { listRecentEvents } } })
  expect(await screen.findByText('b happened')).toBeTruthy()
  expect(listRecentEvents).toHaveBeenLastCalledWith({ limit: LIST_PAGE, namespace: undefined, type: 'Warning' })
  await user.click(screen.getByRole('checkbox', { name: /Warnings only/ }))
  expect(await screen.findByText('a happened')).toBeTruthy()
  expect(listRecentEvents).toHaveBeenLastCalledWith({ limit: LIST_PAGE, namespace: undefined, type: undefined })
})

it('stops offering more at the largest number of newest events the server keeps', async () => {
  const listRecentEvents = vi.fn(async (options: RecentEventsOptions) => cut([event(`n${options.limit}`, 'Normal')], 5))
  const { user } = renderWithApp(<GenericListPage tab={tab()} />, { providers: { cluster: { listRecentEvents } } })
  for (let limit = LIST_PAGE; limit < MAX_RECENT_EVENTS; limit += LIST_PAGE) {
    expect(await screen.findByText(`n${limit} happened`)).toBeTruthy()
    await user.click(screen.getByRole('button', { name: /Load .* more/ }))
  }
  expect(await screen.findByText(`n${MAX_RECENT_EVENTS} happened`)).toBeTruthy()
  expect(screen.getByRole('status').textContent).toContain('5')
  expect(screen.queryByRole('button', { name: /Load .* more/ })).toBeNull()
  expect(listRecentEvents).toHaveBeenLastCalledWith({ limit: MAX_RECENT_EVENTS, namespace: undefined, type: undefined })
})
