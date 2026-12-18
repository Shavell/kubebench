import assert from 'node:assert/strict'
import { test } from 'node:test'
import { effectiveSelection, resourceKey } from './syncSelection.ts'

const r = (name: string) => ({ group: 'apps', kind: 'Deployment', namespace: 'shop', name })

test('the effective selection keeps only resources still in the application', () => {
  const selected = new Set([resourceKey(r('a')), resourceKey(r('gone'))])
  assert.deepEqual(effectiveSelection([r('a'), r('b')], selected), [r('a')])
})

test('a selection of vanished resources is empty, so nothing can be sent', () => {
  assert.equal(effectiveSelection([r('b')], new Set([resourceKey(r('gone'))])).length, 0)
})

test('new resources are not selected on their own', () => {
  assert.deepEqual(effectiveSelection([r('a'), r('new')], new Set([resourceKey(r('a'))])), [r('a')])
})
