import { screen } from '@testing-library/react'
import { describe, expect, it } from 'vitest'
import type { TabDescriptor } from '@/core/plugin/types'
import type { Deployment, FilteredListOptions, K8sNode, Pod, PodListOptions } from '@/data/types'
import { deferred, renderWithApp, type FakeProviders } from '@/test/render'
import { ResourceDetailPage } from './ResourceDetailPage'

const tab = (kind: string, name: string, namespace: string | null): TabDescriptor => ({
  id: `${kind}:${name}`,
  title: name,
  kind: 'resource-detail',
  props: { kind, name, namespace },
})

const deployment = { name: 'api', namespace: 'shop', readyReplicas: 1, replicas: 1, upToDate: 1, available: 1, age: '1d', labels: {}, selector: '' } as Deployment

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

const pod = (name: string, labels: Record<string, string>) =>
  ({ name, namespace: 'kube-system', status: 'Running', readyContainers: 1, totalContainers: 1, restarts: 0, age: '1d', node: 'n1', podIP: '', labels, containers: [] }) as Pod

describe("Deployment detail page's Pods", () => {
  /** Answers like the server: the Pods the label selector matches, all of them without one. */
  const serverPods = (all: Pod[], asked: (PodListOptions | undefined)[]) => (_ns?: string, options?: PodListOptions) => {
    asked.push(options)
    const wanted = Object.fromEntries((options?.labelSelector ?? '').split(',').filter(Boolean).map((r) => r.split('=')))
    return Promise.resolve(all.filter((p) => Object.entries(wanted).every(([k, v]) => p.labels[k] === v)))
  }
  const page = (d: Deployment, all: Pod[], asked: (PodListOptions | undefined)[]) => ({
    ui: <ResourceDetailPage tab={tab('Deployment', d.name, d.namespace)} />,
    providers: {
      cluster: { listDeployments: () => Promise.resolve([d]), listPods: serverPods(all, asked), listEvents: () => Promise.resolve([]) },
    } satisfies FakeProviders,
  })

  it('lists the Pods its selector matches when they carry no app label', async () => {
    const dns = { ...deployment, name: 'coredns', namespace: 'kube-system', labels: { 'k8s-app': 'kube-dns' }, selector: 'k8s-app=kube-dns' }
    const asked: (PodListOptions | undefined)[] = []
    const { ui, providers } = page(dns, [pod('coredns-a', { 'k8s-app': 'kube-dns' }), pod('coredns-b', { 'k8s-app': 'kube-dns' }), pod('proxy', { 'k8s-app': 'kube-proxy' })], asked)
    renderWithApp(ui, { providers })
    expect(await screen.findByText('Pods (2)')).toBeTruthy()
    expect(screen.getByText('coredns-a')).toBeTruthy()
    expect(screen.queryByText('proxy')).toBeNull()
    expect(asked.at(-1)).toEqual({ labelSelector: 'k8s-app=kube-dns' })
  })

  it('leaves out Pods that share its app label but not its selector', async () => {
    const web = { ...deployment, name: 'web', namespace: 'kube-system', labels: { 'app.kubernetes.io/name': 'web', 'app.kubernetes.io/component': 'server' }, selector: 'app.kubernetes.io/name=web,app.kubernetes.io/component=server' }
    const asked: (PodListOptions | undefined)[] = []
    const { ui, providers } = page(web, [
      pod('web-server', { app: 'web', 'app.kubernetes.io/name': 'web', 'app.kubernetes.io/component': 'server' }),
      pod('web-worker', { app: 'web', 'app.kubernetes.io/name': 'web', 'app.kubernetes.io/component': 'worker' }),
    ], asked)
    renderWithApp(ui, { providers })
    expect(await screen.findByText('Pods (1)')).toBeTruthy()
    expect(screen.getByText('web-server')).toBeTruthy()
    expect(screen.queryByText('web-worker')).toBeNull()
  })

  it('shows no Pods and lists none without a selector', async () => {
    const asked: (PodListOptions | undefined)[] = []
    const { ui, providers } = page({ ...deployment, labels: { app: 'api' } }, [pod('api-1', { app: 'api' })], asked)
    renderWithApp(ui, { providers })
    expect(await screen.findByText('Pods (0)')).toBeTruthy()
    expect(asked).toEqual([])
  })
})

describe('detail pages read only their object', () => {
  it.each([
    ['Pod', 'shop', 'listPods'],
    ['Deployment', 'shop', 'listDeployments'],
    ['Service', 'shop', 'listServices'],
    ['Node', null, 'listNodes'],
  ] as const)('a %s page asks for its name', async (kind, namespace, method) => {
    const asked: unknown[][] = []
    const record = (...args: unknown[]) => {
      asked.push(args)
      return Promise.resolve([])
    }
    renderWithApp(<ResourceDetailPage tab={tab(kind, 'web', namespace)} />, {
      providers: { cluster: { [method]: record, listEvents: () => Promise.resolve([]) } } as FakeProviders,
    })
    expect(await screen.findByText(`${kind} web no longer exists`)).toBeTruthy()
    const options = (namespace ? asked[0][1] : asked[0][0]) as FilteredListOptions
    expect(options).toEqual({ name: 'web' })
    if (namespace) expect(asked[0][0]).toBe(namespace)
  })
})
