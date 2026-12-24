import { describe, expect, it } from 'vitest'
import { ApiError } from '../apiClient'
import { deployments, pods } from './mockCluster'
import { createMockProviders } from './index'

const { cluster } = createMockProviders()
const names = (items: { name: string }[]) => items.map((i) => i.name).sort()

describe('mock list filters', () => {
  it("lists every mock Deployment's own Pods by its selector", async () => {
    for (const d of deployments) {
      const owned = pods.filter((p) => p.namespace === d.namespace && p.controlledBy === `Deployment/${d.name}`)
      expect(owned.length, d.name).toBeGreaterThan(0)
      expect(names(await cluster.listPods(d.namespace, { labelSelector: d.selector })), d.name).toEqual(names(owned))
    }
  })

  it('selects Pods without an app label (k8s-app) and by app.kubernetes.io labels', async () => {
    const dns = deployments.find((d) => d.name === 'coredns')!
    expect(dns.selector).toBe('k8s-app=kube-dns')
    const dnsPods = await cluster.listPods('kube-system', { labelSelector: dns.selector })
    expect(dnsPods).toHaveLength(2)
    expect(dnsPods.every((p) => p.labels.app === undefined)).toBe(true)

    const server = deployments.find((d) => d.name === 'prometheus-server')!
    expect(names(await cluster.listPods('monitoring', { labelSelector: server.selector }))).toEqual([
      'prometheus-server-6bcb7d6b8f-lv4dk',
    ])
  })

  it('narrows the Pod, Deployment, Service and Node lists to one name', async () => {
    expect(names(await cluster.listPods('shop', { name: 'shop-postgres-0' }))).toEqual(['shop-postgres-0'])
    expect(names(await cluster.listDeployments('shop', { name: 'shop-cart' }))).toEqual(['shop-cart'])
    expect(names(await cluster.listServices('shop', { name: 'shop-cart' }))).toEqual(['shop-cart'])
    expect(names(await cluster.listNodes({ name: 'kb-worker-1' }))).toEqual(['kb-worker-1'])
    expect(await cluster.listPods('shop', { name: 'missing' })).toEqual([])
  })

  it('refuses an invalid label selector as the server does', async () => {
    const refused = await cluster.listPods('shop', { labelSelector: 'app in (' }).catch((e: unknown) => e)
    expect(refused).toBeInstanceOf(ApiError)
    expect((refused as ApiError).status).toBe(400)
  })

  it('lists the events of one type and the newest events as the server does', async () => {
    const all = await cluster.listResource('events')
    const warnings = await cluster.listResource('events', undefined, { type: 'Warning' })
    expect(warnings.length).toBeGreaterThan(0)
    expect(warnings.length).toBeLessThan(all.length)
    expect(warnings.every((e) => e.type === 'Warning')).toBe(true)
    await expect(cluster.listResource('configmaps', undefined, { type: 'Warning' })).rejects.toBeInstanceOf(ApiError)

    const recent = await cluster.listRecentEvents({ type: 'Warning', limit: 2 })
    expect(recent.map((e) => e.reason)).toEqual(['FailedScheduling', 'BackOff'])
    expect(recent.truncated).toEqual({ remaining: warnings.length - 2 })
    expect((await cluster.listRecentEvents({ limit: 100 })).truncated).toBeUndefined()
  })
})
