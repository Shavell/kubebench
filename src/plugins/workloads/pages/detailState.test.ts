import assert from 'node:assert/strict'
import { test } from 'node:test'
import { detailState } from './detailState.ts'

test('an object missing from a loaded list is gone', () => {
  assert.equal(detailState({ data: [] as unknown, loading: false, error: null }, false), 'gone')
})

test('loading, failed and found keep their own states', () => {
  assert.equal(detailState({ data: null, loading: true, error: null }, false), 'loading')
  assert.equal(detailState({ data: [1], loading: true, error: null }, false), 'loading')
  assert.equal(detailState({ data: null, loading: false, error: 'boom' }, false), 'failed')
  assert.equal(detailState({ data: [1], loading: false, error: 'boom' }, false), 'failed')
  assert.equal(detailState({ data: [1], loading: false, error: null }, true), 'found')
})
