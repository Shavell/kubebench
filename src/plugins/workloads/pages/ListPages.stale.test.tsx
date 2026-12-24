import { act, screen } from '@testing-library/react'
import { expect, it, vi } from 'vitest'
import { ApiError } from '@/data/apiClient'
import { refreshData } from '@/data/DataContext'
import type { KubeObject, ListResult, Pod } from '@/data/types'
import { flush, renderWithApp } from '@/test/render'
import { GenericListPage } from './GenericListPage'
import { ResourceListPage } from './ResourceListPage'

function pod(name: string): Pod {
  return {
    name, namespace: 'shop', status: 'Running', readyContainers: 1, totalContainers: 1, restarts: 0,
    age: '1h', node: 'n1', podIP: '10.0.0.1', labels: {}, containers: [],
  }
}

/** A list method that answers with each of `answers` in turn (an Error rejects). */
function answering<T>(...answers: (T | Error)[]) {
  return vi.fn(async () => {
    const next = answers.length > 1 ? answers.shift() : answers[0]
    if (next instanceof Error) throw next
    return next as T
  })
}

const podsTab = { id: 'pods', kind: 'workloads-list', title: 'Pods', props: { resource: 'Pods' } }

it('keeps the rows with a notice when a refresh fails transiently, and blocks bulk delete', async () => {
  const listPods = answering<ListResult<Pod>>([pod('web-1'), pod('web-2')], new ApiError(503, 'unavailable', 'the cluster connection is being rebuilt'))
  const { user } = renderWithApp(<ResourceListPage tab={podsTab} />, { providers: { cluster: { listPods } } })
  expect(await screen.findByText('web-1')).toBeTruthy()
  await user.click(screen.getByRole('checkbox', { name: /web-1/ }))
  act(() => refreshData())
  await flush()
  expect(listPods).toHaveBeenCalledTimes(2)
  expect(screen.getByText('web-1')).toBeTruthy()
  expect(screen.getByRole('status').textContent).toContain('Could not refresh (the cluster connection is being rebuilt)')
  const remove = screen.getByRole('button', { name: 'Delete (1)' }) as HTMLButtonElement
  expect(remove.disabled).toBe(true)
  expect(remove.title).toContain('could not be refreshed')
})

it('replaces the rows when access is denied', async () => {
  const listPods = answering<ListResult<Pod>>([pod('web-1')], new ApiError(403, 'forbidden', 'pods is forbidden'))
  renderWithApp(<ResourceListPage tab={podsTab} />, { providers: { cluster: { listPods } } })
  expect(await screen.findByText('web-1')).toBeTruthy()
  act(() => refreshData())
  await flush()
  expect(screen.queryByText('web-1')).toBeNull()
  expect(screen.queryByText(/Could not refresh/)).toBeNull()
})

it('offers a retry when nothing could be loaded', async () => {
  const listResource = answering<ListResult<KubeObject>>(
    new ApiError(0, 'network', 'Failed to fetch'),
    [{ apiVersion: 'v1', kind: 'ConfigMap', metadata: { name: 'settings', namespace: 'shop' } }],
  )
  const tab = { id: 'configmaps', kind: 'generic-list', title: 'ConfigMaps', props: { resourceKey: 'configmaps' } }
  const { user } = renderWithApp(<GenericListPage tab={tab} />, { providers: { cluster: { listResource } } })
  await user.click(await screen.findByRole('button', { name: /Retry|Try again/ }))
  expect(await screen.findByText('settings')).toBeTruthy()
})

it('keeps the events with a notice when a refresh fails transiently', async () => {
  const event = {
    apiVersion: 'v1', kind: 'Event', type: 'Warning', reason: 'BackOff', message: 'restarting',
    metadata: { name: 'web-1.1', namespace: 'shop' }, involvedObject: { kind: 'Pod', name: 'web-1' },
  }
  const listRecentEvents = answering<ListResult<KubeObject>>([event], new ApiError(0, 'network', 'Failed to fetch'))
  const tab = { id: 'events', kind: 'generic-list', title: 'Events', props: { resourceKey: 'events' } }
  renderWithApp(<GenericListPage tab={tab} />, { providers: { cluster: { listRecentEvents } } })
  expect(await screen.findByText('restarting')).toBeTruthy()
  act(() => refreshData())
  await flush()
  expect(screen.getByText('restarting')).toBeTruthy()
  expect(screen.getByRole('status').textContent).toContain('Could not refresh')
})
