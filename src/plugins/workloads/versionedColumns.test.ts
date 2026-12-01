import assert from 'node:assert/strict'
import { describe, it } from 'node:test'
import type { KubeObject } from '../../data/types.ts'
import { allocatedDevices, claimConsumers, claimState, type FieldReader, list, requestedClasses, sliceNodes } from './versionedColumns.ts'

// The catalog's field reader: a path into the object, undefined past a non-object.
const fields: FieldReader = {
  get: (o, ...path) => {
    let cur: unknown = o
    for (const p of path) {
      if (cur && typeof cur === 'object') cur = (cur as Record<string, unknown>)[p]
      else return undefined
    }
    return cur
  },
}
const object = (rest: Record<string, unknown>): KubeObject => ({ metadata: { name: 'x' }, ...rest }) as KubeObject
const label = (key: string) => `<${key}>`

describe('list', () => {
  it('a list', () => {
    assert.deepEqual(list([1, 2]), [1, 2])
  })
  it('an object', () => {
    assert.deepEqual(list({ a: 1 }), [])
  })
  it('nothing', () => {
    assert.deepEqual(list(undefined), [])
  })
})

describe('requestedClasses', () => {
  it('a v1beta1 request', () => {
    assert.equal(requestedClasses([{ deviceClassName: 'gpu.example.com' }]), 'gpu.example.com')
  })
  it('a v1 exact request', () => {
    assert.equal(requestedClasses([{ exactly: { deviceClassName: 'gpu.example.com' } }]), 'gpu.example.com')
  })
  it('a v1 request with alternatives', () => {
    const requests = [{ firstAvailable: [{ deviceClassName: 'gpu-large.example.com' }, { deviceClassName: 'gpu.example.com' }] }]
    assert.equal(requestedClasses(requests), 'gpu-large.example.com, gpu.example.com')
  })
  it('requests repeating a class', () => {
    const requests = [{ exactly: { deviceClassName: 'b' } }, { deviceClassName: 'a' }, { exactly: { deviceClassName: 'b' } }]
    assert.equal(requestedClasses(requests), 'b, a')
  })
  it('a request naming no class', () => {
    assert.equal(requestedClasses([{ exactly: {} }]), '—')
  })
  it('no requests', () => {
    assert.equal(requestedClasses(undefined), '—')
  })
})

describe('claimState', () => {
  it('a claim being deleted', () => {
    const claim = object({ metadata: { name: 'x', deletionTimestamp: '2026-12-01T10:00:00Z' }, status: { allocation: {} } })
    assert.deepEqual(claimState(claim, fields), { key: 'deleted', tone: 'neutral' })
  })
  it('a claim without an allocation', () => {
    assert.deepEqual(claimState(object({ status: {} }), fields), { key: 'pending', tone: 'warning' })
  })
  it('an allocated claim nobody uses', () => {
    assert.deepEqual(claimState(object({ status: { allocation: {}, reservedFor: [] } }), fields), { key: 'allocated', tone: 'info' })
  })
  it('an allocated claim reserved for a pod', () => {
    const claim = object({ status: { allocation: {}, reservedFor: [{ resource: 'pods', name: 'p' }] } })
    assert.deepEqual(claimState(claim, fields), { key: 'reserved', tone: 'success' })
  })
})

describe('sliceNodes', () => {
  it('a slice of one node', () => {
    assert.equal(sliceNodes(object({ spec: { nodeName: 'kb-worker-1', allNodes: true } }), fields, label), 'kb-worker-1')
  })
  it('a slice of all nodes', () => {
    assert.equal(sliceNodes(object({ spec: { allNodes: true } }), fields, label), '<allNodes>')
  })
  it('a slice of the nodes a selector picks', () => {
    assert.equal(sliceNodes(object({ spec: { nodeSelector: { nodeSelectorTerms: [] } } }), fields, label), '<nodeSelector>')
  })
  it('a slice with an empty node name', () => {
    assert.equal(sliceNodes(object({ spec: { nodeName: '' } }), fields, label), '—')
  })
  it('a slice that names no nodes', () => {
    assert.equal(sliceNodes(object({ spec: {} }), fields, label), '—')
  })
})

describe('claimConsumers', () => {
  it('two consumers', () => {
    assert.equal(claimConsumers([{ resource: 'pods', name: 'a' }, { resource: 'pods', name: 'b' }]), 'pods/a, pods/b')
  })
  it('a consumer without a resource', () => {
    assert.equal(claimConsumers([{ name: 'a' }]), '/a')
  })
  it('no consumers', () => {
    assert.equal(claimConsumers([]), '—')
  })
})

describe('allocatedDevices', () => {
  it('two devices', () => {
    const results = [
      { driver: 'gpu.example.com', pool: 'kb-worker-1', device: 'gpu-0' },
      { driver: 'gpu.example.com', pool: 'kb-worker-1', device: 'gpu-1' },
    ]
    assert.equal(allocatedDevices(results), 'gpu.example.com/kb-worker-1/gpu-0, gpu.example.com/kb-worker-1/gpu-1')
  })
  it('a device without a pool', () => {
    assert.equal(allocatedDevices([{ driver: 'd', device: 'gpu-0' }]), 'd//gpu-0')
  })
  it('no allocation', () => {
    assert.equal(allocatedDevices(undefined), '—')
  })
})
