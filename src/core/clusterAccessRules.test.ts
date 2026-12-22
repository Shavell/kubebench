import assert from 'node:assert/strict'
import { describe, it } from 'node:test'
import { answerState, denialReason, keyOf, objectCheck, scopeOf } from './clusterAccessRules.ts'

describe('scopeOf', () => {
  it('distinguishes a comma in one group from two groups', () => {
    const scope = (groups: string[]) => scopeOf({ id: 1 }, { user: 'u', groups })
    assert.notEqual(scope(['a,b']), scope(['a', 'b']))
  })

  it('no cluster', () => {
    assert.equal(scopeOf(undefined, { user: 'kubebench:admin', groups: [] }), null)
  })

  it('no impersonation', () => {
    assert.equal(scopeOf({ id: 1 }, null), null)
  })

  it('a user without groups', () => {
    assert.equal(scopeOf({ id: 1 }, { user: 'kubebench:admin', groups: [] }), '1\u0000kubebench:admin\u0000[]')
  })

  it('a user with groups', () => {
    assert.equal(scopeOf({ id: 2 }, { user: 'bob', groups: ['oidc:dev', 'oidc:ops'] }), '2\u0000bob\u0000["oidc:dev","oidc:ops"]')
  })
})

describe('keyOf', () => {
  it('a check with the required fields only', () => {
    assert.equal(keyOf({ verb: 'list', resource: 'pods' }, 's'), 's\u0000list\u0000\u0000pods\u0000\u0000\u0000')
  })

  it('a check with every field', () => {
    assert.equal(
      keyOf({ verb: 'create', group: 'apps', resource: 'deployments', subresource: 'scale', namespace: 'shop', name: 'web' }, 's'),
      's\u0000create\u0000apps\u0000deployments\u0000scale\u0000shop\u0000web',
    )
  })

  it('an empty namespace keys like an absent one', () => {
    assert.equal(keyOf({ verb: 'list', resource: 'pods', namespace: '' }, 's'), keyOf({ verb: 'list', resource: 'pods' }, 's'))
  })
})

describe('answerState', () => {
  it('not enforced: allowed whatever the answer', () => {
    assert.equal(answerState({ enforced: false, results: [{ allowed: false }] }, 0), 'allowed')
  })

  it('enforced and allowed', () => {
    assert.equal(answerState({ enforced: true, results: [{ allowed: true }] }, 0), 'allowed')
  })

  it('enforced and refused', () => {
    assert.equal(answerState({ enforced: true, results: [{ allowed: true }, { allowed: false }] }, 1), 'denied')
  })

  it('enforced, no answer for the check', () => {
    assert.equal(answerState({ enforced: true, results: [] }, 0), 'allowed')
  })
})

describe('denialReason', () => {
  it('a check in a namespace', () => {
    assert.deepEqual(denialReason({ verb: 'delete', resource: 'pods', namespace: 'shop' }, 'kubebench:admin'), {
      code: 'kubernetes.forbidden_namespace',
      params: { verb: 'delete', resource: 'pods', namespace: 'shop', user: 'kubebench:admin' },
    })
  })

  it('a check at the cluster scope', () => {
    assert.deepEqual(denialReason({ verb: 'delete', resource: 'nodes' }, 'kubebench:admin'), {
      code: 'kubernetes.forbidden_cluster',
      params: { verb: 'delete', resource: 'nodes', user: 'kubebench:admin' },
    })
  })

  it('a subresource of a resource in an API group', () => {
    assert.deepEqual(denialReason({ verb: 'patch', group: 'apps', resource: 'deployments', subresource: 'scale', namespace: 'shop' }, 'u'), {
      code: 'kubernetes.forbidden_namespace',
      params: { verb: 'patch', resource: 'deployments/scale.apps', namespace: 'shop', user: 'u' },
    })
  })

  it('no impersonated user', () => {
    assert.deepEqual(denialReason({ verb: 'get', resource: 'secrets', namespace: 'shop' }, ''), {
      code: 'kubernetes.forbidden_namespace',
      params: { verb: 'get', resource: 'secrets', namespace: 'shop', user: '' },
    })
  })
})

describe('objectCheck', () => {
  it('a namespaced core kind', () => {
    assert.deepEqual(objectCheck({ kind: 'Pod', namespace: 'shop', name: 'web-1' }, 'delete'), {
      verb: 'delete', group: '', resource: 'pods', subresource: undefined, namespace: 'shop', name: 'web-1',
    })
  })

  it('a kind of an API group, with a subresource', () => {
    assert.deepEqual(objectCheck({ kind: 'Deployment', namespace: 'shop', name: 'web' }, 'patch', 'scale'), {
      verb: 'patch', group: 'apps', resource: 'deployments', subresource: 'scale', namespace: 'shop', name: 'web',
    })
  })

  it('a cluster-scoped kind without a namespace', () => {
    assert.deepEqual(objectCheck({ kind: 'Node', namespace: null, name: 'n1' }, 'patch'), {
      verb: 'patch', group: '', resource: 'nodes', subresource: undefined, namespace: '', name: 'n1',
    })
  })

  it('a kind without a name', () => {
    assert.deepEqual(objectCheck({ kind: 'ConfigMap', namespace: 'shop' }, 'create'), {
      verb: 'create', group: '', resource: 'configmaps', subresource: undefined, namespace: 'shop', name: undefined,
    })
  })

  it('a custom resource kind', () => {
    assert.equal(objectCheck({ kind: 'Rollout', namespace: 'shop', name: 'web' }, 'delete'), null)
  })

  it('a kind spelt in another case', () => {
    assert.equal(objectCheck({ kind: 'pod', namespace: 'shop', name: 'web-1' }, 'delete'), null)
  })
})
