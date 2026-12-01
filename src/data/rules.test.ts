import assert from 'node:assert/strict'
import { describe, it } from 'node:test'
import { isNamespaceName, isServerFile, normalizeAllowedNamespaces } from './rules.ts'

describe('allowed namespaces', () => {
  it('accepts namespace names only', () => {
    assert.equal(isNamespaceName('team-a'), true)
    assert.equal(isNamespaceName('Team_A'), false)
    assert.equal(isNamespaceName('-a'), false)
    assert.equal(isNamespaceName('a'.repeat(64)), false)
  })

  it('drops blanks and duplicates like the server', () => {
    assert.deepEqual(normalizeAllowedNamespaces([' team-a', '', 'team-b', 'team-a']), { names: ['team-a', 'team-b'] })
  })

  it('names the first invalid entry', () => {
    assert.deepEqual(normalizeAllowedNamespaces(['team-a', 'Bad', 'x_y']), { names: ['team-a'], invalid: 'Bad' })
  })
})

describe('isServerFile', () => {
  it('a kubeconfig read from a path', () => {
    assert.equal(isServerFile('path'), true)
  })
  it('a kubeconfig seeded from KUBECONFIG', () => {
    assert.equal(isServerFile('environment'), true)
  })
  it('a pasted kubeconfig', () => {
    assert.equal(isServerFile('pasted'), false)
  })
  it('a kubeconfig of unknown origin', () => {
    assert.equal(isServerFile('unknown'), false)
  })
  it('the in-cluster account', () => {
    assert.equal(isServerFile('incluster'), false)
  })
  it('an address', () => {
    assert.equal(isServerFile('address'), false)
  })
  it('no origin (a viewer\'s list)', () => {
    assert.equal(isServerFile(undefined), false)
  })
})
