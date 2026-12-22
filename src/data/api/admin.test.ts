import assert from 'node:assert/strict'
import { registerHooks } from 'node:module'
import { beforeEach, describe, it } from 'node:test'
import type { ClusterImpersonation } from '../types.ts'

interface Call {
  method: string
  path: string
  body?: unknown
  params?: unknown
}

interface ApiState {
  calls: Call[]
  getResult: unknown
  getError: unknown
  postError: unknown
}

const state: ApiState = { calls: [], getResult: [], getError: null, postError: null }
;(globalThis as unknown as { __kbAdminApiState: ApiState }).__kbAdminApiState = state

const dataUrl = (code: string) => `data:text/javascript,${encodeURIComponent(code)}`
const apiClientUrl = dataUrl(`
const state = globalThis.__kbAdminApiState
export async function apiGet(path) {
  state.calls.push({ method: 'GET', path })
  if (state.getError) throw state.getError
  return state.getResult
}
export async function apiPost(path, body, params) {
  state.calls.push({ method: 'POST', path, body, params })
  if (state.postError) throw state.postError
  return { ok: true }
}
export async function apiPut() {}
export async function apiPatch() {}
export async function apiDelete(path, params) {
  state.calls.push({ method: 'DELETE', path, params })
}
`)

registerHooks({
  resolve(specifier, context, nextResolve) {
    if (context.parentURL?.endsWith('/src/data/api/admin.ts')) {
      if (specifier === '../apiClient') return { url: apiClientUrl, shortCircuit: true }
      if (specifier === './info') {
        return { url: dataUrl('export async function fetchServerInfo() { return {} }'), shortCircuit: true }
      }
      if (specifier === './platform') {
        return { url: dataUrl('export function parsePlatform(platform) { return platform }'), shortCircuit: true }
      }
    }
    return nextResolve(specifier, context)
  },
})

interface InventoryLike {
  addCluster(entry: {
    name: string
    kubeconfigPath?: string
    content?: string
    address?: string
    context?: string
    credentials?: { provider: 'aws'; profile: string }
    impersonation?: ClusterImpersonation
  }): Promise<void>
  listClusters(): Promise<{ impersonation?: ClusterImpersonation }[]>
  removeCluster(id: number): Promise<void>
  activateCluster(id: number): Promise<void>
}

const adminModule = './admin.ts'
const { createApiInventory } = (await import(adminModule)) as {
  createApiInventory: () => InventoryLike
}

const selected: ClusterImpersonation = {
  enabled: true,
  userPrefix: 'corp:',
  externalUserPrefix: 'oidc:',
  groupPrefix: 'grp:',
  roleGroup: true,
  sourceExtra: true,
}

describe('live inventory addCluster', () => {
  beforeEach(() => {
    state.calls.length = 0
    state.getResult = []
    state.getError = null
    state.postError = null
  })

  it('posts the impersonation settings once and reads the same settings back', async () => {
    const inventory = createApiInventory()
    await inventory.addCluster({
      name: 'prod',
      kubeconfigPath: '/etc/kubebench/prod.kubeconfig',
      context: 'ctx',
      impersonation: selected,
    })
    assert.equal(state.calls.length, 1)
    const call = state.calls[0]
    assert.equal(call.method, 'POST')
    assert.equal(call.path, '/clusters')
    assert.equal(call.params, undefined)
    assert.deepEqual(JSON.parse(JSON.stringify(call.body)), {
      name: 'prod',
      path: '/etc/kubebench/prod.kubeconfig',
      context: 'ctx',
      impersonation: selected,
    })

    state.getResult = [
      {
        id: 7,
        name: 'prod',
        source: 'kubeconfig',
        kubeconfigPath: '/etc/kubebench/prod.kubeconfig',
        active: false,
        context: 'ctx',
        environment: '',
        readOnly: false,
        role: 'admin',
        impersonation: selected,
      },
    ]
    const [entry] = await inventory.listClusters()
    assert.deepEqual(entry.impersonation, selected)
  })

  it('leaves impersonation out of an address bookmark request', async () => {
    await createApiInventory().addCluster({ name: 'bookmark', address: 'https://api.example.com:6443' })
    assert.equal(state.calls.length, 1)
    const wire = JSON.parse(JSON.stringify(state.calls[0].body)) as Record<string, unknown>
    assert.equal('impersonation' in wire, false)
    assert.equal(wire.address, 'https://api.example.com:6443')
  })

  it('propagates a refused Add instead of reporting success', async () => {
    const refused = new Error('impersonation.invalid_prefix')
    state.postError = refused
    await assert.rejects(
      createApiInventory().addCluster({ name: 'prod', content: 'apiVersion: v1', impersonation: selected }),
      (err) => err === refused,
    )
    assert.equal(state.calls.length, 1)
  })

  it('keeps a genuinely empty list apart from a refused read', async () => {
    const inventory = createApiInventory()
    assert.deepEqual(await inventory.listClusters(), [])
    const denied = new Error('forbidden')
    state.getError = denied
    await assert.rejects(inventory.listClusters(), (err) => err === denied)
  })
})

describe('live inventory selects clusters by ID', () => {
  beforeEach(() => {
    state.calls.length = 0
  })

  it('removes a cluster by its ID, never by name', async () => {
    await createApiInventory().removeCluster(7)
    assert.deepEqual(state.calls, [{ method: 'DELETE', path: '/clusters/7', params: undefined }])
  })

  it('activates a cluster by its ID', async () => {
    await createApiInventory().activateCluster(7)
    assert.deepEqual(state.calls, [{ method: 'POST', path: '/clusters/activate', body: undefined, params: { id: 7 } }])
  })
})
