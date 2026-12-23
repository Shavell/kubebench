import assert from 'node:assert/strict'
import { describe, it } from 'node:test'
import { appendEntries, EMPTY_LOG_BUFFER, emptyPending, entryChars, pushPending, takePending, type LogLimits } from './logBuffer.ts'
import type { LogEntry } from './logLine.ts'

let seq = 0
const line = (text: string, extra: Partial<LogEntry> = {}): LogEntry => ({ seq: ++seq, kind: 'line', text, level: null, ...extra })
const seqs = (entries: LogEntry[]) => entries.map((e) => e.seq)

describe('log buffer', () => {
  const limits: LogLimits = { lines: 4, chars: 10 }

  it('counts the text, source and timestamp of an entry', () => {
    assert.equal(entryChars(line('abc', { source: 'p/c', ts: '2026-01-01T00:00:00Z' })), 3 + 3 + 20)
  })

  it('drops the oldest lines beyond the line limit', () => {
    const batch = [line('a'), line('b'), line('c'), line('d'), line('e'), line('f')]
    const buffer = appendEntries(EMPTY_LOG_BUFFER, batch, limits)
    assert.deepEqual(seqs(buffer.entries), seqs(batch.slice(2)))
    assert.equal(buffer.chars, 4)
  })

  it('drops the oldest lines beyond the character budget, across buffer and batch', () => {
    const first = appendEntries(EMPTY_LOG_BUFFER, [line('aaaa'), line('bbbb')], limits)
    assert.equal(first.chars, 8)
    const next = appendEntries(first, [line('cc'), line('ddd')], limits)
    // 4 + 4 + 2 + 3 = 13 > 10: the first line goes.
    assert.deepEqual(next.entries.map((e) => e.text), ['bbbb', 'cc', 'ddd'])
    assert.equal(next.chars, 9)
    assert.equal(first.entries.length, 2, 'the previous buffer is not changed')
  })

  it('keeps the buffer as it is for an empty batch', () => {
    const buffer = appendEntries(EMPTY_LOG_BUFFER, [line('a')], limits)
    assert.equal(appendEntries(buffer, [], limits), buffer)
  })

  it('keeps no line longer than the whole budget', () => {
    const buffer = appendEntries(EMPTY_LOG_BUFFER, [line('a'), line('x'.repeat(11))], limits)
    assert.deepEqual(buffer, { entries: [], chars: 0 })
  })
})

describe('pending log entries', () => {
  const limits: LogLimits = { lines: 3, chars: 6 }

  it('holds the newest entries within the same limits', () => {
    const pending = emptyPending()
    const all = ['a', 'b', 'c', 'd', 'e'].map((t) => line(t))
    for (const e of all) pushPending(pending, e, limits)
    assert.deepEqual(seqs(takePending(pending)), seqs(all.slice(2)))
    for (const e of [line('aaa'), line('bbb'), line('cc')]) pushPending(pending, e, limits)
    assert.deepEqual(takePending(pending).map((e) => e.text), ['bbb', 'cc'])
  })

  it('is empty after it was taken', () => {
    const pending = emptyPending()
    pushPending(pending, line('a'), limits)
    takePending(pending)
    assert.deepEqual(takePending(pending), [])
    assert.equal(pending.chars, 0)
  })

  it('compacts its array while dropping a long backlog', () => {
    const pending = emptyPending()
    for (let i = 0; i < 10_000; i++) pushPending(pending, line('x'), limits)
    assert.ok(pending.items.length < 3000, `array of ${pending.items.length}`)
    assert.equal(takePending(pending).length, 3)
  })
})
