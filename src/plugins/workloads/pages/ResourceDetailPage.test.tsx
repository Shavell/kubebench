import { screen } from '@testing-library/react'
import { describe, expect, it } from 'vitest'
import type { TabDescriptor } from '@/core/plugin/types'
import type { Deployment, K8sNode } from '@/data/types'
import { deferred, renderWithApp, type FakeProviders } from '@/test/render'
import { ResourceDetailPage } from './ResourceDetailPage'

const tab = (kind: string, name: string, namespace: string | null): TabDescriptor => ({
  id: `${kind}:${name}`,
  title: name,
  kind: 'resource-detail',
  props: { kind, name, namespace },
})

const deployment = { name: 'api', namespace: 'shop', readyReplicas: 1, replicas: 1, upToDate: 1, available: 1, age: '1d', labels: {} } as Deployment

const deploymentPage = (listDeployments: () => Promise<Deployment[]>) => ({
  ui: <ResourceDetailPage tab={tab('Deployment', 'api', 'shop')} />,
  providers: { cluster: { listDeployments, listPods: () => Promise.resolve([]), listEvents: () => Promise.resolve([]) } } satisfies FakeProviders,
})
const nodePage = (listNodes: () => Promise<K8sNode[]>) => ({
  ui: <ResourceDetailPage tab={tab('Node', 'node-1', null)} />,
  providers: { cluster: { listNodes, listPods: () => Promise.resolve([]), listEvents: () => Promise.resolve([]) } } satisfies FakeProviders,
})

describe('Deployment detail page', () => {
  it('shows a loading line until the list answers', async () => {
    const answer = deferred<Deployment[]>()
    const { ui, providers } = deploymentPage(() => answer.promise)
    renderWithApp(ui, { providers })
    expect(screen.getByText('Loading api…')).toBeTruthy()
    expect(screen.queryByText(/no longer exists/)).toBeNull()
  })

  it('says why the list failed instead of claiming the Deployment is gone', async () => {
    const { ui, providers } = deploymentPage(() => Promise.reject(new Error('boom')))
    renderWithApp(ui, { providers })
    expect(await screen.findByText('Could not load api')).toBeTruthy()
    expect(screen.queryByText(/no longer exists/)).toBeNull()
  })

  it('says the Deployment is gone only after a successful list without it', async () => {
    const { ui, providers } = deploymentPage(() => Promise.resolve([]))
    renderWithApp(ui, { providers })
    expect(await screen.findByText('Deployment api no longer exists')).toBeTruthy()
  })

  it('disables Delete with the reason for a viewer', async () => {
    const { ui, providers } = deploymentPage(() => Promise.resolve([deployment]))
    renderWithApp(ui, { providers, role: 'viewer' })
    const remove = (await screen.findByRole('button', { name: 'Delete' })) as HTMLButtonElement
    expect(remove.disabled).toBe(true)
    expect(remove.title).toBe('Your role on this cluster is viewer, which cannot change anything.')
  })

  it('enables Delete for an operator', async () => {
    const { ui, providers } = deploymentPage(() => Promise.resolve([deployment]))
    renderWithApp(ui, { providers, role: 'operator' })
    const remove = (await screen.findByRole('button', { name: 'Delete' })) as HTMLButtonElement
    expect(remove.disabled).toBe(false)
  })
})

describe('Node detail page', () => {
  it('shows a loading line until the list answers', () => {
    const answer = deferred<K8sNode[]>()
    const { ui, providers } = nodePage(() => answer.promise)
    renderWithApp(ui, { providers })
    expect(screen.getByText('Loading node-1…')).toBeTruthy()
  })

  it('says why the list failed instead of claiming the Node is gone', async () => {
    const { ui, providers } = nodePage(() => Promise.reject(new Error('boom')))
    renderWithApp(ui, { providers })
    expect(await screen.findByText('Could not load node-1')).toBeTruthy()
    expect(screen.queryByText(/no longer exists/)).toBeNull()
  })

  it('says the Node is gone only after a successful list without it', async () => {
    const { ui, providers } = nodePage(() => Promise.resolve([]))
    renderWithApp(ui, { providers })
    expect(await screen.findByText('Node node-1 no longer exists')).toBeTruthy()
  })
})
