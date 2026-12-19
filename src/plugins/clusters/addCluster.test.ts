import assert from 'node:assert/strict'
import { describe, it } from 'node:test'
import { DEFAULT_IMPERSONATION } from '../../data/rules.ts'
import type { ClusterImpersonation } from '../../data/types.ts'
import { addClusterImpersonationProblems, addClusterPayload } from './addCluster.ts'

const selected: ClusterImpersonation = {
  enabled: true,
  userPrefix: 'corp:',
  externalUserPrefix: 'oidc:',
  groupPrefix: 'grp:',
  roleGroup: true,
  sourceExtra: true,
}

describe('addClusterPayload', () => {
  it('keeps the old Add request when impersonation stays off and default', () => {
    assert.deepEqual(
      addClusterPayload({
        name: ' prod ',
        source: 'content',
        content: 'apiVersion: v1',
        context: ' ctx ',
        credentials: null,
        impersonation: { ...DEFAULT_IMPERSONATION },
      }),
      { name: 'prod', content: 'apiVersion: v1', context: 'ctx' },
    )
  })

  it('carries the selected settings in the same Add request for content and path', () => {
    const content = addClusterPayload({
      name: 'prod',
      source: 'content',
      content: 'apiVersion: v1',
      context: '',
      credentials: null,
      impersonation: selected,
    })
    assert.deepEqual(content, { name: 'prod', content: 'apiVersion: v1', impersonation: selected })
    const path = addClusterPayload({
      name: 'prod',
      source: 'path',
      path: '/etc/kubebench/prod.kubeconfig',
      context: '',
      credentials: null,
      impersonation: selected,
    })
    assert.deepEqual(path, {
      name: 'prod',
      kubeconfigPath: '/etc/kubebench/prod.kubeconfig',
      impersonation: selected,
    })
    assert.notEqual(path.impersonation, selected)
  })

  it('drops hidden invalid prefixes once impersonation is turned off', () => {
    const invalidButOff = { ...selected, enabled: false, userPrefix: 'a b', groupPrefix: 'system:x' }
    assert.deepEqual(addClusterImpersonationProblems('content', invalidButOff), {})
    const payload = addClusterPayload({
      name: 'c',
      source: 'content',
      content: 'k',
      impersonation: invalidButOff,
    })
    assert.deepEqual(payload, { name: 'c', content: 'k' })
    assert.equal('impersonation' in payload, false)
  })

  it('drops impersonation and connection fields when the source is an address', () => {
    const payload = addClusterPayload({
      name: 'bookmark',
      source: 'address',
      address: ' https://api.example.com:6443 ',
      context: 'ctx',
      credentials: { provider: 'aws', profile: 'p' },
      impersonation: selected,
    })
    assert.deepEqual(payload, { name: 'bookmark', address: 'https://api.example.com:6443' })
    for (const key of ['impersonation', 'context', 'credentials', 'content', 'kubeconfigPath']) {
      assert.equal(key in payload, false, key)
    }
  })
})

describe('addClusterImpersonationProblems', () => {
  it('accepts the selected prefixes on content and path', () => {
    assert.deepEqual(addClusterImpersonationProblems('content', selected), {})
    assert.deepEqual(addClusterImpersonationProblems('path', selected), {})
  })

  it('blocks an invalid prefix before the request', () => {
    assert.deepEqual(addClusterImpersonationProblems('content', { ...selected, userPrefix: 'a b' }), {
      userPrefix: 'impersonation.errors.space',
    })
    assert.deepEqual(addClusterImpersonationProblems('path', { ...selected, groupPrefix: 'system:x' }), {
      groupPrefix: 'impersonation.errors.system',
    })
  })

  it('does not validate the hidden settings for an address', () => {
    assert.deepEqual(addClusterImpersonationProblems('address', { ...selected, userPrefix: 'a b' }), {})
  })
})
