import { act, fireEvent, screen, within } from '@testing-library/react'
import { afterEach, expect, it, vi } from 'vitest'
import { ApiError } from '@/data/apiClient'
import { registerQuery } from '@/data/invalidation'
import { dataMode } from '@/data/mode'
import type { Deployment } from '@/data/types'
import { ContextMenuHost } from '@/shared/ContextMenuHost'
import { useToastStore } from '@/shared/notify'
import { fakeProviders, renderWithApp } from '@/test/render'
import { DeploymentDetail } from '../pages/detail/DeploymentDetail'
import { deploymentMenu } from '../rowActions'
import { WorkloadOpsDialogs } from './WorkloadOpsDialogs'

const deployment = (replicas: number) => ({ namespace: 'shop', name: 'api', labels: {}, replicas }) as Deployment

function onCluster(environment: '' | 'production') {
  dataMode.cluster = { id: 1, name: 'test', environment, readOnly: false }
}

function detail(replicas: number, scaleWorkload = vi.fn().mockResolvedValue(undefined)) {
  const providers = {
    workloadOps: { scaleWorkload },
    cluster: {
      listPods: async () => [],
      reviewAccess: async () => ({ enforced: false, results: [] }),
    },
  }
  const result = renderWithApp(<DeploymentDetail deployment={deployment(replicas)} onDeleted={vi.fn()} />, { providers })
  onCluster('')
  return { ...result, scaleWorkload }
}

afterEach(() => {
  dataMode.cluster = undefined
})

it('a quick change sends the count it was made from', async () => {
  const { scaleWorkload } = detail(2)
  await act(async () => { fireEvent.click(screen.getByTitle('Scale up')) })
  expect(scaleWorkload).toHaveBeenCalledWith('Deployment', 'shop', 'api', 3, undefined, 2)
  await act(async () => { fireEvent.click(screen.getByTitle('Scale down')) })
  expect(scaleWorkload).toHaveBeenLastCalledWith('Deployment', 'shop', 'api', 1, undefined, 2)
})

it('scaling 1 to 0 opens the Scale dialog instead of scaling', async () => {
  const { scaleWorkload } = detail(1)
  await act(async () => { fireEvent.click(screen.getByTitle('Scale down')) })
  expect(scaleWorkload).not.toHaveBeenCalled()
  const dialog = screen.getByRole('dialog', { name: 'Scale Deployment api' })
  expect(within(dialog).getByRole('spinbutton')).toHaveProperty('value', '0')
  await act(async () => { fireEvent.click(within(dialog).getByRole('button', { name: 'Scale' })) })
  expect(scaleWorkload).toHaveBeenCalledWith('Deployment', 'shop', 'api', 0, undefined, 1)
})

it('on a production cluster every quick change opens the Scale dialog', async () => {
  const { scaleWorkload } = detail(2)
  onCluster('production')
  await act(async () => { fireEvent.click(screen.getByTitle('Scale up')) })
  expect(scaleWorkload).not.toHaveBeenCalled()
  const dialog = screen.getByRole('dialog', { name: 'Scale Deployment api' })
  expect(within(dialog).getByRole('spinbutton')).toHaveProperty('value', '3')
})

it('a count changed meanwhile: says so, refreshes and does not retry', async () => {
  const changed = new ApiError(409, 'conflict', 'Deployment api no longer has 2 replicas', {
    reason: 'workload.scale_changed',
    params: { kind: 'Deployment', name: 'api', expected: 2 },
  })
  const scaleWorkload = vi.fn().mockRejectedValue(changed)
  const providers = fakeProviders({ workloadOps: { scaleWorkload } })
  renderWithApp(
    <>
      <button onContextMenu={(e) => deploymentMenu(e, deployment(2), providers)}>Row</button>
      <ContextMenuHost />
      <WorkloadOpsDialogs />
    </>,
  )
  onCluster('')
  const refreshed = vi.fn()
  const query = registerQuery({}, refreshed)
  try {
    await act(async () => { fireEvent.contextMenu(screen.getByText('Row')) })
    await act(async () => { fireEvent.click(screen.getByRole('menuitem', { name: 'Scale up (2 → 3)' })) })
    expect(scaleWorkload).toHaveBeenCalledTimes(1)
    expect(scaleWorkload).toHaveBeenCalledWith('Deployment', 'shop', 'api', 3, undefined, 2)
    expect(useToastStore.getState().toasts.at(-1)).toMatchObject({ kind: 'error' })
    expect(refreshed).toHaveBeenCalled()
  } finally {
    query.unregister()
  }
})
