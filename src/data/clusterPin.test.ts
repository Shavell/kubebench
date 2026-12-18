import assert from 'node:assert/strict'
import test from 'node:test'
import { clusterPin } from './clusterPin.ts'

test('a later session cannot replace the page cluster', () => {
  assert.equal(clusterPin.observe({ id: 3, name: 'A' }), true)
  assert.equal(clusterPin.observe({ id: 3, name: 'renamed' }), true)
  assert.equal(clusterPin.observe({ id: 7, name: 'B' }), false)
  assert.equal(clusterPin.id(), 3)
  assert.equal(clusterPin.changedTo(), 'B')
})
