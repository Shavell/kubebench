import assert from 'node:assert/strict'
import { test } from 'node:test'
import { afterApply } from './applyFinish.ts'

test('an applied draft that was not touched meanwhile closes the editor', () => {
  assert.equal(afterApply('a: 1\n', { draft: 'a: 1\n' }, false), 'close')
})

test('a draft changed while the apply ran is kept as an unsaved draft', () => {
  assert.equal(afterApply('a: 1\n', { draft: 'a: 2\n' }, false), 'keep')
})

test('a tab closed meanwhile is ignored, even after a failure', () => {
  assert.equal(afterApply('a: 1\n', undefined, false), 'ignore')
  assert.equal(afterApply('a: 1\n', undefined, true), 'ignore')
})

test('a failed apply keeps the draft and clears the lock', () => {
  assert.equal(afterApply('a: 1\n', { draft: 'a: 2\n' }, true), 'failed')
})
