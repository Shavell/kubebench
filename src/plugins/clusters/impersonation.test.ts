import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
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

  it('a group prefix of the role groups, in any case', () => {
    assert.deepEqual(prefixProblems({ ...DEFAULT_IMPERSONATION, groupPrefix: 'KubeBench:Role:' }), {
      groupPrefix: 'impersonation.errors.roleGroup',
    })
  })

  it('kubebench:role: as a user prefix', () => {
    assert.deepEqual(prefixProblems({ ...DEFAULT_IMPERSONATION, userPrefix: 'kubebench:role:', externalUserPrefix: 'kubebench:role:' }), {})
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

describe('clusters locales', () => {
  const keys = [
    'enabled',
    'enabledHelp',
    'userPrefix',
    'userPrefixHelp',
    'externalUserPrefix',
    'externalUserPrefixHelp',
    'groupPrefix',
    'groupPrefixHelp',
    'roleGroup',
    'roleGroupHelp',
    'sourceExtra',
    'sourceExtraHelp',
    'example',
    'permission',
  ]
  for (const language of ['en', 'tr', 'de']) {
    it(`${language}: the impersonation fields shown on Add are translated`, () => {
      const url = new URL(`./locales/${language}.json`, import.meta.url)
      const bundle = JSON.parse(readFileSync(url, 'utf8')) as {
        impersonation: Record<string, unknown> & { errors: Record<string, unknown> }
      }
      for (const key of keys) {
        assert.equal(typeof bundle.impersonation[key], 'string', `${language}.${key}`)
        assert.ok((bundle.impersonation[key] as string).trim(), `${language}.${key}`)
      }
      for (const key of ['tooLong', 'space', 'system']) {
        assert.equal(typeof bundle.impersonation.errors[key], 'string', `${language}.errors.${key}`)
        assert.ok((bundle.impersonation.errors[key] as string).trim(), `${language}.errors.${key}`)
      }
    })
  }
})
