import assert from 'node:assert/strict'
import { describe, it } from 'node:test'
import { impersonationPrefixProblem } from './rules.ts'

// The impersonation rules of rules.ts, which mirror kube.ValidatePrefix.
describe('impersonationPrefixProblem', () => {
  it('an empty prefix', () => {
    assert.equal(impersonationPrefixProblem(''), null)
  })

  it('a plain prefix', () => {
    assert.equal(impersonationPrefixProblem('kubebench:'), null)
  })

  it('letters outside ASCII', () => {
    assert.equal(impersonationPrefixProblem('kübench:'), null)
  })

  it('a prefix of 64 bytes', () => {
    assert.equal(impersonationPrefixProblem('p'.repeat(64)), null)
  })

  it('a prefix of 65 bytes', () => {
    assert.equal(impersonationPrefixProblem('p'.repeat(65)), 'tooLong')
  })

  it('64 bytes in 32 two-byte letters', () => {
    assert.equal(impersonationPrefixProblem('é'.repeat(32)), null)
  })

  it('65 bytes in 33 letters', () => {
    assert.equal(impersonationPrefixProblem('é'.repeat(32) + 'p'), 'tooLong')
  })

  it('too long and with a space: the length is named', () => {
    assert.equal(impersonationPrefixProblem('p'.repeat(64) + ' '), 'tooLong')
  })

  it('a space', () => {
    assert.equal(impersonationPrefixProblem('a b'), 'space')
  })

  it('a tab', () => {
    assert.equal(impersonationPrefixProblem('tab\t'), 'space')
  })

  it('a control character', () => {
    assert.equal(impersonationPrefixProblem('a\u0001'), 'space')
  })

  it('a non-breaking space', () => {
    assert.equal(impersonationPrefixProblem('a '), 'space')
  })

  it('a zero-width space', () => {
    assert.equal(impersonationPrefixProblem('a​'), 'space')
  })

  it('the system: prefix', () => {
    assert.equal(impersonationPrefixProblem('system:'), 'system')
  })

  it('the system: prefix in capitals', () => {
    assert.equal(impersonationPrefixProblem('System:x'), 'system')
  })

  it('system without a colon', () => {
    assert.equal(impersonationPrefixProblem('systemd-'), null)
  })

  it('system: later in the prefix', () => {
    assert.equal(impersonationPrefixProblem('corp:system:'), null)
  })

  it('the role group prefix, for groups only and in any case', () => {
    assert.equal(impersonationPrefixProblem('kubebench:role:', true), 'roleGroup')
    assert.equal(impersonationPrefixProblem('KubeBench:Role:x', true), 'roleGroup')
    assert.equal(impersonationPrefixProblem('kubebench:role:'), null)
  })

  it('prefixes short of the role group prefix', () => {
    assert.equal(impersonationPrefixProblem('kubebench:', true), null)
    assert.equal(impersonationPrefixProblem('kubebench:ro', true), null)
    assert.equal(impersonationPrefixProblem('kubebench:roles:', true), null)
  })
})
