import assert from 'node:assert/strict'
import { existsSync } from 'node:fs'
import { registerHooks } from 'node:module'
import path from 'node:path'
import { beforeEach, describe, it } from 'node:test'
import { fileURLToPath, pathToFileURL } from 'node:url'
import { DEFAULT_IMPERSONATION } from '../rules.ts'
import type { ClusterImpersonation } from '../types.ts'

const dataUrl = (code: string) => `data:text/javascript,${encodeURIComponent(code)}`
const apiClientUrl = dataUrl(`
export class ApiError extends Error {
  constructor(status, code, message, explanation) {
    super(message)
    this.name = 'ApiError'
    this.status = status
    this.code = code
    this.reason = explanation?.reason
    this.params = explanation?.params
  }
}
`)
const reasonErrorUrl = dataUrl(`
import { ApiError } from ${JSON.stringify(apiClientUrl)}
export function reasonError(status, code, reason, params) {
  return new ApiError(status, code, reason, { reason, params })
}
`)

registerHooks({
  resolve(specifier, context, nextResolve) {
    if (/\/src\/data\/mock\/[^/]+\.ts$/.test(context.parentURL ?? '')) {
      if (specifier === '../apiClient') return { url: apiClientUrl, shortCircuit: true }
      if (specifier === '../reasonError') return { url: reasonErrorUrl, shortCircuit: true }
    }
    if (specifier.startsWith('.') && !path.extname(specifier) && context.parentURL?.startsWith('file:')) {
      const candidate = path.resolve(path.dirname(fileURLToPath(context.parentURL)), `${specifier}.ts`)
      if (existsSync(candidate)) return { url: pathToFileURL(candidate).href, shortCircuit: true }
    }
    return nextResolve(specifier, context)
  },
})

class MemoryStorage {
  private data = new Map<string, string>()
  getItem(key: string): string | null {
    return this.data.get(key) ?? null
  }
  setItem(key: string, value: string): void {
    this.data.set(key, String(value))
  }
  removeItem(key: string): void {
    this.data.delete(key)
  }
  clear(): void {
    this.data.clear()
  }
  key(index: number): string | null {
    return [...this.data.keys()][index] ?? null
  }
  get length(): number {
    return this.data.size
  }
}

const storage = new MemoryStorage()
Object.defineProperty(globalThis, 'localStorage', { value: storage, configurable: true })

interface InventoryLike {
  addCluster(entry: {
    name: string
    kubeconfigPath?: string
    content?: string
    impersonation?: ClusterImpersonation
  }): Promise<void>
  listClusters(): Promise<
    { id: number; name: string; active: boolean; origin?: string; impersonation?: ClusterImpersonation }[]
  >
  updateCluster(id: number, update: { name?: string }): Promise<void>
  removeCluster(id: number): Promise<void>
  activateCluster(id: number): Promise<void>
}

const mockModule = './mockInventory.ts'
const { createMockInventory } = (await import(mockModule)) as {
  createMockInventory: () => InventoryLike
}

const selected: ClusterImpersonation = {
  enabled: true,
  userPrefix: 'corp:',
  externalUserPrefix: 'oidc:',
  groupPrefix: 'grp:',
  roleGroup: true,
  sourceExtra: true,
}
const INVENTORY_KEY = 'kubebench.mock.clusters'

describe('mock inventory addCluster impersonation', () => {
  beforeEach(() => {
    storage.clear()
  })

  it('keeps the default off for the old Add request', async () => {
    const inventory = createMockInventory()
    await inventory.addCluster({ name: 'plain', content: 'apiVersion: v1' })
    const stored = (await inventory.listClusters()).find((c) => c.name === 'plain')
    assert.ok(stored)
    assert.deepEqual(stored.impersonation, DEFAULT_IMPERSONATION)
  })

  it('stores and reads back the selected settings, like the live API', async () => {
    const inventory = createMockInventory()
    await inventory.addCluster({ name: 'imp', content: 'apiVersion: v1', impersonation: selected })
    const reread = (await createMockInventory().listClusters()).find((c) => c.name === 'imp')
    assert.ok(reread)
    assert.deepEqual(reread.impersonation, selected)
    const raw = JSON.parse(storage.getItem(INVENTORY_KEY) ?? '[]') as { name: string; impersonation: ClusterImpersonation }[]
    assert.deepEqual(raw.find((c) => c.name === 'imp')?.impersonation, selected)
  })

  it('also keeps the settings for a kubeconfig path', async () => {
    const inventory = createMockInventory()
    await inventory.addCluster({
      name: 'from-path',
      kubeconfigPath: '/etc/kubebench/prod.kubeconfig',
      impersonation: selected,
    })
    const stored = (await inventory.listClusters()).find((c) => c.name === 'from-path')
    assert.ok(stored)
    assert.equal(stored.origin, 'path')
    assert.deepEqual(stored.impersonation, selected)
  })

  it('reads an all-empty off setting back as the default prefix, like the live backend', async () => {
    const inventory = createMockInventory()
    await inventory.addCluster({
      name: 'cleared',
      content: 'apiVersion: v1',
      impersonation: {
        enabled: false,
        userPrefix: '',
        externalUserPrefix: '',
        groupPrefix: '',
        roleGroup: false,
        sourceExtra: false,
      },
    })
    const reread = (await createMockInventory().listClusters()).find((c) => c.name === 'cleared')
    assert.ok(reread)
    assert.deepEqual(reread.impersonation, DEFAULT_IMPERSONATION)
  })

  it('refuses an invalid prefix on Add and stores nothing', async () => {
    const inventory = createMockInventory()
    await assert.rejects(
      inventory.addCluster({
        name: 'bad',
        content: 'apiVersion: v1',
        impersonation: { ...selected, userPrefix: 'a b' },
      }),
      (err: unknown) => {
        const problem = err as { status?: number; code?: string; reason?: string; params?: { field?: string; value?: string } }
        return (
          problem.status === 400 &&
          problem.code === 'bad_request' &&
          problem.reason === 'impersonation.invalid_prefix' &&
          problem.params?.field === 'userPrefix' &&
          problem.params?.value === 'a b'
        )
      },
    )
    const names = (await inventory.listClusters()).map((c) => c.name)
    assert.equal(names.includes('bad'), false)
  })
})

const mappingsModule = './mockGroupMappings.ts'
const { mockMappings } = (await import(mappingsModule)) as {
  mockMappings: { id: number; group: string; source: string; role: string; clusterId: number | null; cluster: string }[]
}
const identityModule = './mockIdentity.ts'
const { createMockIdentity } = (await import(identityModule)) as {
  createMockIdentity(): {
    listMappings(): Promise<{ id: number; group: string; cluster: string; clusterId: number | null; pending: boolean; clusterExists: boolean }[]>
    createMapping(input: { group: string; source: string; role: string; cluster: string; clusterId?: number }): Promise<void>
    updateMapping(id: number, input: { group: string; source: string; role: string; cluster: string; clusterId?: number }): Promise<void>
  }
}

describe('mock inventory group mappings', () => {
  beforeEach(() => {
    storage.clear()
  })

  const ids = async (name: string) =>
    (await (createMockInventory() as unknown as { listClusters(): Promise<{ id: number; name: string }[]> }).listClusters())
      .find((c) => c.name === name)?.id ?? -1
  type Editable = InventoryLike & {
    addCluster(entry: { name: string; address?: string }): Promise<void>
    updateCluster(id: number, update: { name?: string }): Promise<void>
    removeCluster(id: number): Promise<void>
  }

  it('keeps the mappings of a renamed cluster by ID, like the server', async () => {
    const inventory = createMockInventory() as Editable
    const staging = await ids('staging')
    await inventory.updateCluster(staging, { name: 'staging-2' })
    const developers = (await createMockIdentity().listMappings()).find((m) => m.group === 'developers')
    assert.equal(developers?.cluster, 'staging-2')
    assert.equal(developers?.clusterId, staging)
    await inventory.updateCluster(staging, { name: 'staging' })
  })

  it('deletes the mappings of a removed cluster; a new cluster of its name inherits nothing', async () => {
    const inventory = createMockInventory() as Editable
    const before = mockMappings.length
    const prod = await ids('prod-eu-west-1')
    await inventory.removeCluster(prod)
    assert.equal(mockMappings.length, before - 1)
    assert.ok(!mockMappings.some((m) => m.clusterId === prod))
    await inventory.addCluster({ name: 'prod-eu-west-1', address: 'https://prod.example' })
    const again = await ids('prod-eu-west-1')
    assert.ok(!mockMappings.some((m) => m.clusterId === prod || m.clusterId === again))
  })

  it('binds a mapping by name or ID; an unknown name is pending until bound', async () => {
    const identity = createMockIdentity()
    await identity.createMapping({ group: 'qa', source: '', role: 'viewer', cluster: 'staging' })
    await identity.createMapping({ group: 'qa', source: '', role: 'viewer', cluster: 'later' })
    let qa = (await identity.listMappings()).filter((m) => m.group === 'qa')
    const staging = await ids('staging')
    assert.deepEqual(qa.map((m) => [m.cluster, m.clusterId, m.pending]), [['staging', staging, false], ['later', null, true]])
    const later = qa[1]
    await (createMockInventory() as Editable).addCluster({ name: 'later', address: 'https://later.example' })
    qa = (await identity.listMappings()).filter((m) => m.group === 'qa')
    assert.equal(qa[1].pending, true)
    assert.equal(qa[1].clusterExists, true)
    await identity.updateMapping(later.id, { group: 'qa', source: '', role: 'viewer', cluster: 'later', clusterId: await ids('later') })
    qa = (await identity.listMappings()).filter((m) => m.group === 'qa')
    assert.equal(qa[1].pending, false)
    await assert.rejects(identity.createMapping({ group: 'qa', source: '', role: 'operator', cluster: '', clusterId: 999 }),
      (err: { status: number; reason: string }) => err.status === 400 && err.reason === 'mappings.no_such_cluster')
    for (const m of qa) mockMappings.splice(mockMappings.findIndex((x) => x.id === m.id), 1)
  })
})

describe('mock inventory selects clusters by ID', () => {
  beforeEach(() => {
    storage.clear()
  })

  it('removes the row it was given after two clusters swapped names', async () => {
    const inventory = createMockInventory()
    await inventory.addCluster({ name: 'a', content: 'apiVersion: v1' })
    await inventory.addCluster({ name: 'b', content: 'apiVersion: v1' })
    const byName = async (name: string) => (await inventory.listClusters()).find((c) => c.name === name)!
    const a = await byName('a')
    const b = await byName('b')
    await inventory.updateCluster(a.id, { name: 'swap' })
    await inventory.updateCluster(b.id, { name: 'a' })
    await inventory.updateCluster(a.id, { name: 'b' })

    await inventory.removeCluster(a.id)
    const left = await inventory.listClusters()
    assert.equal(left.some((c) => c.id === a.id), false)
    assert.equal(left.find((c) => c.id === b.id)?.name, 'a')
    await assert.rejects(inventory.removeCluster(a.id), (err: unknown) => (err as { status?: number }).status === 404)
  })

  it('activates by ID and refuses a missing ID', async () => {
    const inventory = createMockInventory()
    await inventory.addCluster({ name: 'target', content: 'apiVersion: v1' })
    const target = (await inventory.listClusters()).find((c) => c.name === 'target')!
    await inventory.activateCluster(target.id)
    assert.equal((await inventory.listClusters()).find((c) => c.active)?.id, target.id)
    await assert.rejects(inventory.activateCluster(9999), (err: unknown) => (err as { status?: number }).status === 404)
  })
})
