import assert from 'node:assert/strict'
import { describe, it } from 'node:test'
import { DEFAULT_IMPERSONATION } from '../../data/rules.ts'
import { changedImpersonation, prefixProblems } from './impersonation.ts'

describe('prefixProblems', () => {
  it('the settings a cluster starts with', () => {
    assert.deepEqual(prefixProblems(DEFAULT_IMPERSONATION), {})
  })

  it('a reserved user prefix', () => {
    assert.deepEqual(prefixProblems({ ...DEFAULT_IMPERSONATION, userPrefix: 'System:' }), { userPrefix: 'impersonation.errors.system' })
  })

  it('an external user prefix that is too long', () => {
    assert.deepEqual(prefixProblems({ ...DEFAULT_IMPERSONATION, externalUserPrefix: 'x'.repeat(65) }), {
      externalUserPrefix: 'impersonation.errors.tooLong',
    })
  })

  it('a group prefix with a space', () => {
    assert.deepEqual(prefixProblems({ ...DEFAULT_IMPERSONATION, groupPrefix: 'a b' }), { groupPrefix: 'impersonation.errors.space' })
  })

  it('every prefix wrong', () => {
    assert.deepEqual(prefixProblems({ ...DEFAULT_IMPERSONATION, userPrefix: 'system:', externalUserPrefix: 'a\tb', groupPrefix: 'é'.repeat(33) }), {
      userPrefix: 'impersonation.errors.system',
      externalUserPrefix: 'impersonation.errors.space',
      groupPrefix: 'impersonation.errors.tooLong',
    })
  })
})

describe('changedImpersonation', () => {
  it('nothing changed', () => {
    assert.equal(changedImpersonation(DEFAULT_IMPERSONATION, { ...DEFAULT_IMPERSONATION }), undefined)
  })

  it('one flag changed', () => {
    assert.deepEqual(changedImpersonation(DEFAULT_IMPERSONATION, { ...DEFAULT_IMPERSONATION, enabled: true }), { enabled: true })
  })

  it('a prefix cleared', () => {
    assert.deepEqual(changedImpersonation(DEFAULT_IMPERSONATION, { ...DEFAULT_IMPERSONATION, userPrefix: '' }), { userPrefix: '' })
  })

  it('every field changed', () => {
    const next = { enabled: true, userPrefix: 'u:', externalUserPrefix: 'e:', groupPrefix: 'g:', roleGroup: true, sourceExtra: true }
    assert.deepEqual(changedImpersonation(DEFAULT_IMPERSONATION, next), next)
  })
})
