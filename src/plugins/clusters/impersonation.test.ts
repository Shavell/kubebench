import assert from 'node:assert/strict'
import { describe, it } from 'node:test'
import { DEFAULT_IMPERSONATION } from '../../data/rules.ts'
import { changedImpersonation, prefixProblems } from './impersonation.ts'

describe('impersonation settings form', () => {
  it('refuses the prefixes the server refuses', () => {
    assert.deepEqual(prefixProblems(DEFAULT_IMPERSONATION), {})
    assert.deepEqual(
      prefixProblems({ ...DEFAULT_IMPERSONATION, userPrefix: 'System:', groupPrefix: 'a b', externalUserPrefix: 'x'.repeat(65) }),
      {
        userPrefix: 'impersonation.errors.system',
        groupPrefix: 'impersonation.errors.space',
        externalUserPrefix: 'impersonation.errors.tooLong',
      },
    )
  })

  it('sends only the changed fields', () => {
    assert.equal(changedImpersonation(DEFAULT_IMPERSONATION, { ...DEFAULT_IMPERSONATION }), undefined)
    assert.deepEqual(
      changedImpersonation(DEFAULT_IMPERSONATION, { ...DEFAULT_IMPERSONATION, enabled: true, groupPrefix: 'oidc:' }),
      { enabled: true, groupPrefix: 'oidc:' },
    )
  })
})
