import assert from 'node:assert/strict'
import { describe, it } from 'node:test'
import type { AdmissionBinding } from '../data/types.ts'
import { bindingDisplay } from './bindingDisplay.ts'

const binding = { name: 'limit-prod' } as AdmissionBinding

describe('bindingDisplay', () => {
  it('unknown when the binding count is null', () => {
    assert.deepEqual(bindingDisplay(null, []), { kind: 'unknown', count: null })
  })

  it('empty when the bindings were read and none match', () => {
    assert.deepEqual(bindingDisplay(0, []), { kind: 'empty', count: 0 })
  })

  it('the list when bindings match', () => {
    assert.deepEqual(bindingDisplay(1, [binding]), { kind: 'list', count: 1 })
  })
})
