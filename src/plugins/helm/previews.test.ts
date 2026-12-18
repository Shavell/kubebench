import assert from 'node:assert/strict'
import { test } from 'node:test'
import { previewFor, sameInputs } from './previews.ts'

test('sameInputs compares deeply and ignores key order and undefined fields', () => {
  assert.equal(sameInputs({ a: 1, b: { c: 'x' } }, { b: { c: 'x' }, a: 1 }), true)
  assert.equal(sameInputs({ a: 1, v: undefined }, { a: 1 }), true)
  assert.equal(sameInputs({ a: 1 }, { a: 2 }), false)
  assert.equal(sameInputs({ values: 'a: 1\n' }, { values: 'a: 1' }), false)
  assert.equal(sameInputs([1, 2], [1, 2]), true)
  assert.equal(sameInputs([1, 2], { 0: 1, 1: 2 }), false)
  assert.equal(sameInputs(null, {}), false)
})

test('previewFor returns a preview only for the inputs it was made for', () => {
  const preview = { inputs: { name: 'a', values: 'x' }, result: 'r' }
  assert.equal(previewFor(preview, { name: 'a', values: 'x' }), preview)
  assert.equal(previewFor(preview, { name: 'b', values: 'x' }), null)
  assert.equal(previewFor(null, { name: 'a', values: 'x' }), null)
})
