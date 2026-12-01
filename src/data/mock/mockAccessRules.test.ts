import assert from 'node:assert/strict'
import { describe, it } from 'node:test'
import { DEFAULT_IMPERSONATION } from '../rules.ts'
import { impersonationFor, mockAllowed, reviewFor } from './mockAccessRules.ts'

describe('impersonationFor', () => {
  it('a cluster without settings', () => {
    assert.equal(impersonationFor(undefined, 'admin'), null)
  })

  it('settings turned off', () => {
    assert.equal(impersonationFor(DEFAULT_IMPERSONATION, 'admin'), null)
  })

  it('settings turned on', () => {
    assert.deepEqual(impersonationFor({ ...DEFAULT_IMPERSONATION, enabled: true }, 'admin'), { user: 'kubebench:admin', groups: [] })
  })

  it('the role group', () => {
    assert.deepEqual(impersonationFor({ ...DEFAULT_IMPERSONATION, enabled: true, roleGroup: true, userPrefix: '' }, 'admin'), {
      user: 'admin',
      groups: ['kubebench:role:admin'],
    })
  })
})

describe('mockAllowed', () => {
  for (const verb of ['get', 'list', 'watch']) {
    it(`${verb} in kube-system`, () => {
      assert.equal(mockAllowed({ verb, resource: 'pods', namespace: 'kube-system' }), true)
    })
  }

  it('delete in kube-system', () => {
    assert.equal(mockAllowed({ verb: 'delete', resource: 'pods', namespace: 'kube-system' }), false)
  })

  it('delete in another namespace', () => {
    assert.equal(mockAllowed({ verb: 'delete', resource: 'pods', namespace: 'shop' }), true)
  })

  it('delete at the cluster scope', () => {
    assert.equal(mockAllowed({ verb: 'delete', resource: 'nodes' }), true)
  })
})

describe('reviewFor', () => {
  const checks = [
    { verb: 'delete', resource: 'pods', namespace: 'kube-system' },
    { verb: 'get', resource: 'pods', namespace: 'kube-system' },
  ]

  it('no impersonation: nothing enforced, everything allowed', () => {
    assert.deepEqual(reviewFor(null, checks), { enforced: false, results: [{ allowed: true }, { allowed: true }] })
  })

  it('an impersonated user: the mock RBAC', () => {
    assert.deepEqual(reviewFor({ user: 'kubebench:admin', groups: [] }, checks), {
      enforced: true,
      user: 'kubebench:admin',
      results: [{ allowed: false }, { allowed: true }],
    })
  })

  it('no checks', () => {
    assert.deepEqual(reviewFor({ user: 'kubebench:admin', groups: [] }, []), { enforced: true, user: 'kubebench:admin', results: [] })
  })
})
