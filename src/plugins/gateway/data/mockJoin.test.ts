import assert from 'node:assert/strict'
import { describe, it } from 'node:test'
import { GATEWAY_GROUP } from '../model/text.ts'
import { inNamespace, names, resolved } from './mockJoin.ts'
import type { GatewayRoute, RouteBackend, RouteParent } from './types.ts'

const parent: RouteParent = {
  group: GATEWAY_GROUP, kind: 'Gateway', namespace: 'shop', name: 'public', sectionName: '',
  controller: '', accepted: '', resolvedRefs: '', reason: '', message: '',
}

const svc = (name: string): RouteBackend => ({ group: '', kind: 'Service', namespace: 'shop', name, port: 80, service: true, exists: null })

const route = (parents: RouteParent[], backends: RouteBackend[] = []): GatewayRoute => ({
  resource: 'httproutes', kind: 'HTTPRoute', apiVersion: `${GATEWAY_GROUP}/v1`, namespace: 'shop', name: 'web',
  hostnames: [], parents, rules: [{ matches: [], filters: [], backends }], accepted: '', age: '1d',
})

describe('resolved', () => {
  it('a Service that exists and one that does not', () => {
    const r = route([parent], [svc('api'), svc('gone')])
    assert.deepEqual(resolved(r, [{ namespace: 'shop', name: 'api' }]), route([parent], [{ ...svc('api'), exists: true }, { ...svc('gone'), exists: false }]))
  })

  it('a Service of the same name in another namespace', () => {
    const r = route([parent], [svc('api')])
    assert.deepEqual(resolved(r, [{ namespace: 'infra', name: 'api' }]), route([parent], [{ ...svc('api'), exists: false }]))
  })

  it('a backend that is not a Service', () => {
    const bucket: RouteBackend = { group: 'x.io', kind: 'Bucket', namespace: 'shop', name: 'api', service: false, exists: null }
    assert.deepEqual(resolved(route([parent], [bucket]), [{ namespace: 'shop', name: 'api' }]), route([parent], [bucket]))
  })

  it('leaves the route it was given unchanged', () => {
    const r = route([parent], [svc('api')])
    resolved(r, [{ namespace: 'shop', name: 'api' }])
    assert.deepEqual(r, route([parent], [svc('api')]))
  })
})

describe('names', () => {
  it('a route whose second parent is the Gateway', () => {
    assert.equal(names(route([{ ...parent, name: 'internal' }, parent]), 'shop', 'public'), true)
  })

  it('a route of another Gateway', () => {
    assert.equal(names(route([{ ...parent, name: 'internal' }]), 'shop', 'public'), false)
  })

  it('a route without parents', () => {
    assert.equal(names(route([]), 'shop', 'public'), false)
  })
})

describe('inNamespace', () => {
  const items = [{ namespace: 'shop', name: 'a' }, { namespace: 'infra', name: 'b' }]

  it('a namespace', () => {
    assert.deepEqual(inNamespace(items, 'infra'), [{ namespace: 'infra', name: 'b' }])
  })

  it('no namespace', () => {
    assert.deepEqual(inNamespace(items), items)
  })

  it('an empty namespace', () => {
    assert.deepEqual(inNamespace(items, ''), items)
  })
})
