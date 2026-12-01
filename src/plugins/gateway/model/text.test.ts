import assert from 'node:assert/strict'
import { describe, it } from 'node:test'
import type { RouteBackend } from '../data/types.ts'
import { backendText, GATEWAY_GROUP, groupKind, matchText, namesGateway, parentText, statusTone, topicOf } from './text.ts'

const gw = { group: GATEWAY_GROUP, kind: 'Gateway', namespace: 'shop', name: 'public', sectionName: '' }

describe('topicOf', () => {
  it('a Gateway API resource', () => {
    assert.equal(topicOf('httproutes'), 'httproutes.gateway.networking.k8s.io')
  })
})

describe('parentText', () => {
  it('a Gateway', () => {
    assert.equal(parentText(gw), 'shop/public')
  })

  it('a Gateway listener by section', () => {
    assert.equal(parentText({ ...gw, sectionName: 'https' }), 'shop/public:https')
  })

  it('a Gateway listener by port', () => {
    assert.equal(parentText({ ...gw, port: 8443 }), 'shop/public:8443')
  })

  it('a section and a port', () => {
    assert.equal(parentText({ ...gw, sectionName: 'https', port: 8443 }), 'shop/public:https')
  })

  it('port zero', () => {
    assert.equal(parentText({ ...gw, port: 0 }), 'shop/public')
  })

  it('a parent of another kind and group', () => {
    assert.equal(parentText({ ...gw, group: 'example.com', kind: 'Mesh' }), 'Mesh shop/public')
  })

  it('a kind named Gateway of another group', () => {
    assert.equal(parentText({ ...gw, group: 'example.com' }), 'Gateway shop/public')
  })

  it('a Service of the core group', () => {
    assert.equal(parentText({ ...gw, group: '', kind: 'Service', name: 'api' }), 'Service shop/api')
  })
})

describe('backendText', () => {
  const api: RouteBackend = { group: '', kind: 'Service', namespace: 'shop', name: 'api', port: 80, service: true, exists: true }

  it('a Service with a port', () => {
    assert.equal(backendText(api), 'shop/api:80')
  })

  it('a Service without a port', () => {
    assert.equal(backendText({ ...api, port: undefined }), 'shop/api')
  })

  it('a backend of another kind', () => {
    assert.equal(backendText({ ...api, group: 'x.io', kind: 'Bucket', name: 'b', port: undefined, service: false, exists: null }), 'Bucket shop/b')
  })
})

describe('matchText', () => {
  it('a match with every field set', () => {
    const match = { path: 'PathPrefix /api', method: 'GET', headers: ['x-env=canary', 'x-team=a'], queryParams: ['v~^2'] }
    assert.equal(matchText(match), 'PathPrefix /api · GET · header x-env=canary · header x-team=a · query v~^2')
  })

  it('a path only', () => {
    assert.equal(matchText({ path: 'Exact /login' }), 'Exact /login')
  })

  it('a gRPC method only', () => {
    assert.equal(matchText({ method: 'shop.Cart/Add' }), 'shop.Cart/Add')
  })

  it('an empty match', () => {
    assert.equal(matchText({}), '')
  })
})

describe('namesGateway', () => {
  it('the Gateway', () => {
    assert.equal(namesGateway(gw, 'shop', 'public'), true)
  })

  it('a parent of another kind', () => {
    assert.equal(namesGateway({ ...gw, kind: 'Service', group: '' }, 'shop', 'public'), false)
  })

  it('a Gateway kind of another group', () => {
    assert.equal(namesGateway({ ...gw, group: 'example.com' }, 'shop', 'public'), false)
  })

  it('a Gateway of the same name in another namespace', () => {
    assert.equal(namesGateway(gw, 'infra', 'public'), false)
  })

  it('another Gateway of the namespace', () => {
    assert.equal(namesGateway(gw, 'shop', 'internal'), false)
  })
})

describe('statusTone', () => {
  it('True', () => {
    assert.equal(statusTone('True'), 'success')
  })

  it('False', () => {
    assert.equal(statusTone('False'), 'error')
  })

  it('Unknown', () => {
    assert.equal(statusTone('Unknown'), 'warning')
  })

  it('no status reported', () => {
    assert.equal(statusTone(''), 'neutral')
  })
})

describe('groupKind', () => {
  it('the core group', () => {
    assert.equal(groupKind('', 'Service'), 'Service')
  })

  it('a named group', () => {
    assert.equal(groupKind(GATEWAY_GROUP, 'HTTPRoute'), 'gateway.networking.k8s.io/HTTPRoute')
  })
})
