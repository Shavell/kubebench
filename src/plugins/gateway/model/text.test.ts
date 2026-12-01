import assert from 'node:assert/strict'
import { test } from 'node:test'
import { backendText, GATEWAY_GROUP, groupKind, matchText, namesGateway, parentText, statusTone, topicOf } from './text.ts'

const gw = { group: GATEWAY_GROUP, kind: 'Gateway', namespace: 'shop', name: 'public', sectionName: '' }

test('parents read as namespace/name with their section or port', () => {
  assert.equal(parentText(gw), 'shop/public')
  assert.equal(parentText({ ...gw, sectionName: 'https' }), 'shop/public:https')
  assert.equal(parentText({ ...gw, port: 8443 }), 'shop/public:8443')
  assert.equal(parentText({ ...gw, group: 'example.com', kind: 'Mesh' }), 'Mesh shop/public')
  assert.ok(namesGateway(gw, 'shop', 'public'))
  assert.ok(!namesGateway({ ...gw, kind: 'Service', group: '' }, 'shop', 'public'))
})

test('backends and matches read like their YAML', () => {
  assert.equal(backendText({ group: '', kind: 'Service', namespace: 'shop', name: 'api', port: 80, service: true, exists: true }), 'shop/api:80')
  assert.equal(backendText({ group: 'x.io', kind: 'Bucket', namespace: 'shop', name: 'b', service: false, exists: null }), 'Bucket shop/b')
  assert.equal(matchText({ path: 'PathPrefix /api', method: 'GET', headers: ['x-env=canary'], queryParams: ['v~^2'] }),
    'PathPrefix /api · GET · header x-env=canary · query v~^2')
  assert.equal(matchText({}), '')
})

test('condition tones, topics and group/kinds', () => {
  assert.deepEqual(['True', 'False', 'Unknown', ''].map((s) => statusTone(s as never)), ['success', 'error', 'warning', 'neutral'])
  assert.equal(topicOf('httproutes'), 'httproutes.gateway.networking.k8s.io')
  assert.equal(groupKind('', 'Service'), 'Service')
  assert.equal(groupKind(GATEWAY_GROUP, 'HTTPRoute'), 'gateway.networking.k8s.io/HTTPRoute')
})
